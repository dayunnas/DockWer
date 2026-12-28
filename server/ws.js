import { WebSocketServer } from 'ws';
import { verifyToken } from './auth.js';
import { getComposeLogs, getContainerLogs, nextComposeLine, nextLogLine } from './logs.js';

function parsePath(rawUrl) {
  const url = new URL(rawUrl, 'http://localhost');
  let pathname = decodeURIComponent(url.pathname);
  // Agent-scoped routes are served by the same local demo runtime.
  pathname = pathname.replace(/^\/api\/v1\/agents\/[^/]+(?=\/)/, '/api/v1');
  return { url, pathname };
}

class LineShell {
  constructor(ws, hostname, banner) {
    this.ws = ws;
    this.hostname = hostname;
    this.buffer = '';
    this.prompt = `root@${hostname}:/# `;
    this.send(banner);
    this.send(this.prompt);
  }

  send(text) {
    if (this.ws.readyState === 1) this.ws.send(text);
  }

  input(raw) {
    const text = String(raw);
    if (text.startsWith('{')) {
      try {
        const msg = JSON.parse(text);
        if (msg && msg.type === 'resize') return;
      } catch {}
    }
    for (let i = 0; i < text.length; i++) {
      const ch = text[i];
      const code = ch.charCodeAt(0);
      if (ch === '\x1b') {
        // Swallow common ANSI escape sequences (arrows, function keys).
        if (text[i + 1] === '[') {
          i += 2;
          while (i < text.length && !/[A-Za-z~]/.test(text[i])) i++;
        } else if (text[i + 1] === 'O') i += 2;
        continue;
      }
      if (ch === '\r' || ch === '\n') {
        this.send('\r\n');
        const cmd = this.buffer.trim();
        this.buffer = '';
        if (cmd === 'exit' || cmd === 'logout') {
          this.send('logout\r\n');
          this.ws.close(1000, 'logout');
          return;
        }
        this.execute(cmd);
        this.send(this.prompt);
        continue;
      }
      if (ch === '\x7f' || ch === '\b') {
        if (this.buffer.length > 0) {
          this.buffer = this.buffer.slice(0, -1);
          this.send('\b \b');
        }
        continue;
      }
      if (ch === '\x03') {
        this.buffer = '';
        this.send('^C\r\n' + this.prompt);
        continue;
      }
      if (ch === '\x04') {
        if (!this.buffer) this.ws.close(1000, 'eof');
        continue;
      }
      if (ch === '\t') {
        const completions = ['help', 'ls', 'pwd', 'whoami', 'hostname', 'uname -a', 'cat /etc/os-release', 'env', 'ps', 'df -h', 'free -m', 'clear', 'exit'];
        const matches = completions.filter((c) => c.startsWith(this.buffer));
        if (matches.length === 1) {
          const extra = matches[0].slice(this.buffer.length);
          this.buffer = matches[0];
          this.send(extra);
        }
        continue;
      }
      if (code >= 0x20 && code !== 0x7f) {
        // Allow UTF-8 printable characters.
        this.buffer += ch;
        this.send(ch);
      }
    }
  }

  execute(cmd) {
    if (!cmd) return;
    const [name, ...args] = cmd.split(/\s+/);
    const arg = args.join(' ');
    const out = [];
    switch (name) {
      case 'help':
        out.push('DockWer 演示终端 · 支持命令:');
        out.push('  help                显示帮助');
        out.push('  ls [-la] [path]     列出文件 (示例环境)');
        out.push('  pwd                 显示当前目录');
        out.push('  whoami / id         当前用户');
        out.push('  hostname            主机名');
        out.push('  uname -a            系统信息');
        out.push('  cat /etc/os-release 系统版本');
        out.push('  env                 显示环境变量');
        out.push('  ps                  进程列表');
        out.push('  df -h / free -m     磁盘与内存');
        out.push('  clear               清屏');
        out.push('  exit                退出终端');
        out.push('提示: 演示终端不会在宿主机执行命令。');
        break;
      case 'ls': {
        out.push('bin   dev   etc   home  media  opt   proc  root  run   srv   tmp   usr   var');
        if (args.some((a) => a.startsWith('-') && !a.includes('path'))) out.push('drwxr-xr-x  1 root root 4096 Dec 28 15:00 .');
        break;
      }
      case 'pwd': out.push('/'); break;
      case 'whoami': out.push('root'); break;
      case 'id': out.push('uid=0(root) gid=0(root) groups=0(root)'); break;
      case 'hostname': out.push(this.hostname); break;
      case 'uname':
      case 'uname -a':
        out.push(`Linux ${this.hostname} 6.8.0-dockwer #1 SMP PREEMPT_DYNAMIC x86_64 GNU/Linux`); break;
      case 'cat':
        if (arg === '/etc/os-release' || arg === '/etc/os_release') out.push('PRETTY_NAME="DockWer Container Base (Debian GNU/Linux 12 bookworm)"', 'NAME="Debian GNU/Linux"', 'VERSION_ID="12"', 'VERSION_CODENAME=bookworm', 'ID=debian');
        else if (arg === '/etc/hostname') out.push(this.hostname);
        else if (arg) out.push(`cat: ${arg}: No such file or directory`);
        else out.push('usage: cat <file>');
        break;
      case 'echo': out.push(args.join(' ')); break;
      case 'env':
        out.push('PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin', 'HOSTNAME=' + this.hostname, 'HOME=/root', 'TZ=Asia/Shanghai', 'LANG=C.UTF-8', 'TERM=xterm-256color', 'DOCKWER_DEMO=1');
        break;
      case 'ps':
      case 'ps aux':
        out.push('PID   USER     TIME  COMMAND', '    1 root      0:01 /init', '   18 nginx     0:00 nginx: master process', '   42 root      0:00 /bin/sh', '   88 root      0:00 ps aux');
        break;
      case 'df':
        out.push('Filesystem      Size  Used Avail Use% Mounted on', '/dev/sda1       1.8T  512G  1.2T  30% /', 'tmpfs            16G   12M   16G   1% /dev/shm');
        break;
      case 'free':
      case 'free -m':
        out.push('               total        used        free      shared  buff/cache   available', 'Mem:           16384        6432        4120         128        5832        9420', 'Swap:           2048         128        1920');
        break;
      case 'ip':
      case 'ipaddr':
        out.push('1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536', '    inet 127.0.0.1/8 scope host lo', '2: eth0@if42: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500', '    inet 172.22.0.8/16 brd 172.22.255.255 scope global eth0');
        break;
      case 'clear': this.send('\x1b[2J\x1b[H'); return;
      case 'date': out.push(new Date().toString()); break;
      case 'top': out.push('top - 15:00:00 up 12 days,  4:21,  0 users,  load average: 0.42, 0.36, 0.31', 'Tasks: 5 total, 1 running, 4 sleeping'); break;
      case 'sudo':
      case 'su': out.push('演示终端已以 root 身份运行'); break;
      default:
        out.push(`sh: 1: ${name}: not found`);
    }
    if (out.length) this.send(out.join('\r\n') + '\r\n');
  }
}

export function setupWebSockets(server, ctx) {
  const { store } = ctx;
  const wss = new WebSocketServer({ noServer: true });

  server.on('upgrade', (req, socket, head) => {
    let parsed;
    try { parsed = parsePath(req.url); } catch { socket.destroy(); return; }
    const { url, pathname } = parsed;
    const isWs = pathname.startsWith('/api/v1/') && pathname.includes('/ws/') || pathname === '/api/v1/ssh/terminal';
    if (!isWs) { socket.destroy(); return; }
    const token = url.searchParams.get('token');
    if (!verifyToken(store, token)) {
      socket.write('HTTP/1.1 401 Unauthorized\r\nConnection: close\r\n\r\n');
      socket.destroy();
      return;
    }
    wss.handleUpgrade(req, socket, head, (ws) => {
      try { handleConnection(ws, req, url, pathname, ctx); }
      catch (err) { console.error('[ws]', err); try { ws.close(1011, 'server error'); } catch {} }
    });
  });

  wss.on('connection', (ws) => {
    ws.isAlive = true;
    ws.on('pong', () => { ws.isAlive = true; });
  });
  const heartbeat = setInterval(() => {
    for (const ws of wss.clients) {
      if (ws.isAlive === false) { ws.terminate(); continue; }
      ws.isAlive = false; try { ws.ping(); } catch {}
    }
  }, 30000);
  heartbeat.unref?.();
  return wss;
}

function safeSend(ws, data) {
  if (ws.readyState === 1) ws.send(data);
}

function handleConnection(ws, req, url, pathname, ctx) {
  const { store } = ctx;

  // Container interactive terminal
  let m = pathname.match(/^\/api\/v1\/containers\/ws\/exec\/([^/]+)$/);
  if (m) {
    const id = decodeURIComponent(m[1]);
    const c = store.getContainer(id);
    if (!c) { safeSend(ws, JSON.stringify({ error: '容器不存在' })); return ws.close(1008, 'not found'); }
    if (c.status !== 'running') { safeSend(ws, JSON.stringify({ error: '容器未运行，无法连接终端' })); return ws.close(1008, 'not running'); }
    const shell = new LineShell(ws, c.name, `\r\n\x1b[1;36mDockWer 容器终端\x1b[0m · ${c.name}\r\n镜像: ${c.image}\r\n输入 help 查看可用命令，输入 exit 退出。\r\n\r\n`);
    ws.on('message', (data) => shell.input(data.toString('utf8')));
    return;
  }

  // System / agent SSH terminal
  if (pathname === '/api/v1/ssh/terminal') {
    const agent = store.getAgent(url.searchParams.get('agent_id') || '');
    const host = agent?.name ? agent.name.replace(/\s+/g, '-').replace(/[^\w.-]/g, '') : 'dockwer-node';
    const shell = new LineShell(ws, host, `\r\n\x1b[1;36mDockWer 节点终端\x1b[0m · ${agent?.name || '本地节点'}\r\n输入 help 查看可用命令，输入 exit 退出。\r\n\r\n`);
    ws.on('message', (data) => shell.input(data.toString('utf8')));
    return;
  }

  // Container logs stream
  m = pathname.match(/^\/api\/v1\/containers\/ws\/logs\/([^/]+)$/);
  if (m) {
    const id = decodeURIComponent(m[1]);
    const c = store.getContainer(id);
    if (!c) { safeSend(ws, JSON.stringify({ error: '容器不存在' })); return ws.close(1008, 'not found'); }
    const tail = Math.max(1, Number(url.searchParams.get('tail') || 100));
    const timestamps = url.searchParams.get('timestamps') === 'true';
    const follow = url.searchParams.get('follow') !== 'false';
    const lines = getContainerLogs(store, c).slice(-tail);
    for (const line of lines) {
      const text = timestamps ? `${new Date(c.started_at || c.created).toISOString()} ${line}` : line;
      safeSend(ws, text + '\n');
    }
    if (!follow) return ws.close(1000, 'done');
    if (c.status !== 'running') {
      safeSend(ws, JSON.stringify({ __dockwer_log: 1, type: 'control', event: 'eof' }));
      return;
    }
    const timer = setInterval(() => {
      const fresh = store.getContainer(id);
      if (!fresh) { clearInterval(timer); return ws.close(1000, 'container removed'); }
      if (fresh.status !== 'running') {
        clearInterval(timer);
        safeSend(ws, JSON.stringify({ __dockwer_log: 1, type: 'control', event: 'eof' }));
        return;
      }
      const line = nextLogLine(fresh);
      safeSend(ws, (timestamps ? `${new Date().toISOString()} ${line}` : line) + '\n');
    }, 1700);
    ws.on('close', () => clearInterval(timer));
    return;
  }

  // Compose logs stream
  m = pathname.match(/^\/api\/v1\/compose\/ws\/logs\/([^/]+)$/);
  if (m) {
    const name = decodeURIComponent(m[1]);
    const project = store.getProject(name);
    if (!project) { safeSend(ws, JSON.stringify({ error: '项目不存在' })); return ws.close(1008, 'not found'); }
    const service = url.searchParams.get('service') || '';
    const tail = Math.max(1, Number(url.searchParams.get('tail') || 150));
    const timestamps = url.searchParams.get('timestamps') === 'true';
    const follow = url.searchParams.get('follow') !== 'false';
    const lines = getComposeLogs(store, project, service).slice(-tail);
    for (const line of lines) safeSend(ws, (timestamps ? `${new Date().toISOString()} ` : '') + line + '\n');
    if (!follow) return ws.close(1000, 'done');
    if (project.status !== 'running' && !store.state.containers.some((c) => c.compose_project === name && c.status === 'running')) {
      safeSend(ws, JSON.stringify({ __dockwer_log: 1, type: 'control', event: 'eof' }));
      return;
    }
    const timer = setInterval(() => {
      const fresh = store.getProject(name);
      if (!fresh) { clearInterval(timer); return ws.close(1000, 'project removed'); }
      const running = store.state.containers.some((c) => c.compose_project === name && c.status === 'running');
      if (!running) {
        clearInterval(timer);
        safeSend(ws, JSON.stringify({ __dockwer_log: 1, type: 'control', event: 'eof' }));
        return;
      }
      const line = nextComposeLine(store, fresh, service);
      if (line) safeSend(ws, (timestamps ? `${new Date().toISOString()} ` : '') + line + '\n');
    }, 1900);
    ws.on('close', () => clearInterval(timer));
    return;
  }

  safeSend(ws, JSON.stringify({ error: '未知的 WebSocket 端点' }));
  ws.close(1008, 'unknown endpoint');
}
