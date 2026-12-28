import { WebSocketServer, WebSocket } from 'ws';
import { spawn } from 'node:child_process';
import { isValidToken } from '../auth.js';
import { tokenizeShell } from '../utils.js';

function safeSend(ws, data) {
  if (ws.readyState === 1) {
    try { ws.send(data); } catch {}
  }
}
function eofControl(ws) {
  safeSend(ws, JSON.stringify({ __dockwer_log: 1, type: 'control', event: 'eof' }));
}
function streamChildToWs(ws, child, { follow = true, onClose } = {}) {
  let closed = false;
  const finish = (reason) => {
    if (closed) return;
    closed = true;
    if (onClose) onClose(reason);
  };
  child.stdout?.on('data', (d) => safeSend(ws, d.toString('utf8')));
  child.stderr?.on('data', (d) => safeSend(ws, d.toString('utf8')));
  child.on('error', (err) => {
    safeSend(ws, `\r\n[错误] ${err.message}\r\n`);
    finish('error');
  });
  child.on('close', (code) => finish({ code }));
  ws.on('close', () => { try { child.kill('SIGTERM'); } catch {} });
  ws.on('error', () => { try { child.kill('SIGTERM'); } catch {} });
  return { kill: () => { try { child.kill('SIGTERM'); } catch {} } };
}

export function setupRealWebSockets(server, ctx) {
  const { store, runtime } = ctx;
  const wss = new WebSocketServer({ noServer: true });

  server.on('upgrade', (req, socket, head) => {
    let url;
    try { url = new URL(req.url, 'http://localhost'); } catch { socket.destroy(); return; }
    const pathname = decodeURIComponent(url.pathname);
    const isWs = (pathname.startsWith('/api/v1/') && pathname.includes('/ws/')) ||
      pathname === '/api/v1/ssh/terminal' || /^\/api\/v1\/agents\/[^/]+\/ssh\/terminal$/.test(pathname) ||
      /^\/api\/v1\/agents\/[^/]+\/(containers\/ws|compose\/ws)\//.test(pathname);
    if (!isWs) { socket.destroy(); return; }
    const token = url.searchParams.get('token');
    if (!isValidToken(store, token)) {
      socket.write('HTTP/1.1 401 Unauthorized\r\nConnection: close\r\n\r\n');
      socket.destroy();
      return;
    }
    wss.handleUpgrade(req, socket, head, (ws) => {
      handleConnection(ws, req, url, pathname, ctx, runtime).catch((err) => {
        console.error('[ws]', err);
        safeSend(ws, `\r\n[错误] ${err?.message || err}\r\n`);
        try { ws.close(1011, 'server error'); } catch {}
      });
    });
  });

  wss.on('connection', (ws) => {
    ws.isAlive = true;
    ws.on('pong', () => { ws.isAlive = true; });
  });
  const heartbeat = setInterval(() => {
    for (const ws of wss.clients) {
      if (ws.isAlive === false) { ws.terminate(); continue; }
      ws.isAlive = false;
      try { ws.ping(); } catch {}
    }
  }, 30000);
  heartbeat.unref?.();
  return wss;
}

async function attachExec(ws, resolved, shell) {
  if (!resolved.inspect.State?.Running) {
    safeSend(ws, '\r\n[错误] 容器未运行，无法连接终端\r\n');
    ws.close(1008, 'not running');
    return;
  }
  let cmd = tokenizeShell(shell || '/bin/sh');
  if (!cmd.length) cmd = ['/bin/sh'];
  const exec = await resolved.container.exec({
    Cmd: cmd, AttachStdin: true, AttachStdout: true, AttachStderr: true, Tty: true,
  });
  const stream = await new Promise((resolve, reject) => {
    exec.start({ hijack: true, stdin: true, Tty: true }, (err, data) => err ? reject(err) : resolve(data));
  });
  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    try { stream.end?.(); } catch {}
    try { stream.destroy?.(); } catch {}
  };
  stream.on('data', (chunk) => safeSend(ws, chunk.toString('utf8')));
  stream.on('end', () => { safeSend(ws, '\r\n[会话已结束]\r\n'); close(); try { ws.close(1000, 'exec ended'); } catch {} });
  stream.on('error', (err) => { safeSend(ws, `\r\n[错误] ${err.message}\r\n`); close(); try { ws.close(1011, 'exec error'); } catch {} });
  ws.on('message', (raw) => {
    const text = raw.toString('utf8');
    if (text.startsWith('{')) {
      try {
        const msg = JSON.parse(text);
        if (msg && msg.type === 'resize') {
          const h = Number(msg.rows ?? msg.height ?? 24) || 24;
          const w = Number(msg.cols ?? msg.width ?? 80) || 80;
          exec.resize({ h, w }).catch(() => {});
          return;
        }
      } catch {}
    }
    try { stream.write(text); } catch {}
  });
  ws.on('close', close);
  ws.on('error', close);
  exec.resize({ h: 30, w: 120 }).catch(() => {});
}

async function handleConnection(ws, req, url, pathname, ctx, runtime) {
  const agentMatch = pathname.match(/^\/api\/v1\/agents\/([^/]+)(\/.*)?$/);
  if (agentMatch) {
    const agentId = decodeURIComponent(agentMatch[1]);
    const rest = agentMatch[2] || '/';
    const agent = ctx.store.getAgent(agentId);
    if (!agent || !agent.enabled) {
      safeSend(ws, `\r\n[错误] Agent 不存在或已禁用: ${agentId}\r\n`);
      ws.close(1008, 'agent unavailable');
      return;
    }
    const params = new URLSearchParams(url.searchParams);
    params.set('token', agent.token);
    const remote = String(agent.remote_address || '').replace(/\/+$/, '').replace(/^http/i, 'ws');
    const target = `${remote}/api/v1${rest}?${params.toString()}`;
    let upstream;
    try { upstream = new WebSocket(target, { handshakeTimeout: 8000 }); }
    catch (e) { safeSend(ws, `\r\n[错误] 无法连接 Agent: ${e.message}\r\n`); ws.close(1011, 'agent connect failed'); return; }
    const queued = [];
    upstream.on('open', () => {
      for (const item of queued.splice(0)) { try { upstream.send(item.data, { binary: item.isBinary }); } catch {} }
    });
    upstream.on('message', (data, isBinary) => safeSend(ws, isBinary ? data : data.toString('utf8')));
    upstream.on('close', (code, reason) => {
      try { ws.close(code && code !== 1006 ? code : 1000, String(reason || '').slice(0, 120) || 'agent closed'); } catch {}
    });
    upstream.on('error', (err) => {
      safeSend(ws, `\r\n[错误] Agent WebSocket 连接失败: ${err.message}\r\n`);
      try { ws.close(1011, 'agent error'); } catch {}
    });
    ws.on('message', (data, isBinary) => {
      if (upstream.readyState === WebSocket.OPEN) { try { upstream.send(data, { binary: isBinary }); } catch {} }
      else if (upstream.readyState === WebSocket.CONNECTING) queued.push({ data, isBinary });
    });
    ws.on('close', () => { try { upstream.close(); } catch {} });
    ws.on('error', () => { try { upstream.close(); } catch {} });
    return;
  }

  // Container interactive terminal
  let m = pathname.match(/^\/api\/v1\/containers\/ws\/exec\/([^/]+)$/);
  if (m) {
    const id = decodeURIComponent(m[1]);
    const shell = url.searchParams.get('command') || url.searchParams.get('shell') || '/bin/sh';
    const resolved = await runtime.resolveContainer(id);
    await attachExec(ws, resolved, shell);
    return;
  }

  // Container logs stream (real docker logs)
  m = pathname.match(/^\/api\/v1\/containers\/ws\/logs\/([^/]+)$/);
  if (m) {
    const id = decodeURIComponent(m[1]);
    const resolved = await runtime.resolveContainer(id);
    const tail = Math.max(1, Number(url.searchParams.get('tail') || 100));
    const timestamps = url.searchParams.get('timestamps') === 'true';
    const follow = url.searchParams.get('follow') !== 'false';
    const args = ['logs', '--tail', String(tail)];
    if (timestamps) args.push('--timestamps');
    if (follow) args.push('--follow');
    args.push(resolved.shortId);
    const child = spawn('docker', args, { env: process.env, windowsHide: true });
    streamChildToWs(ws, child, {
      follow,
      onClose: () => {
        if (follow) eofControl(ws);
        else { try { ws.close(1000, 'done'); } catch {} }
      },
    });
    return;
  }

  // Compose logs stream (real docker compose logs)
  m = pathname.match(/^\/api\/v1\/compose\/ws\/logs\/([^/]+)$/);
  if (m) {
    const name = decodeURIComponent(m[1]);
    const project = await runtime.findComposeProject(name);
    if (!project) {
      safeSend(ws, JSON.stringify({ error: '项目不存在' }));
      ws.close(1008, 'not found');
      return;
    }
    const tail = Math.max(1, Number(url.searchParams.get('tail') || 150));
    const timestamps = url.searchParams.get('timestamps') === 'true';
    const follow = url.searchParams.get('follow') !== 'false';
    const service = url.searchParams.get('service') || '';
    const args = ['compose', '-p', project.name, '--project-directory', project.dir, '-f', project.file, 'logs', '--tail', String(tail)];
    if (timestamps) args.push('--timestamps');
    if (follow) args.push('--follow');
    if (service) args.push(service);
    const child = spawn('docker', args, { cwd: project.dir, env: process.env, windowsHide: true });
    streamChildToWs(ws, child, {
      follow,
      onClose: () => {
        safeSend(ws, JSON.stringify({ __dockwer_log: 1, type: 'control', event: 'eof' }));
        if (!follow) { try { ws.close(1000, 'done'); } catch {} }
      },
    });
    return;
  }

  // Local host/container shell (for the node terminal page)
  if (pathname === '/api/v1/ssh/terminal') {
    const shell = url.searchParams.get('shell') || '/bin/sh';
    const cmd = tokenizeShell(shell);
    const exe = cmd[0] || '/bin/sh';
    const args = cmd.slice(1);
    let child;
    try {
      child = spawn(exe, args, { cwd: ctx.runtime?.stackRoot || ctx.rootDir, env: { ...process.env, TERM: 'xterm-256color' }, stdio: ['pipe', 'pipe', 'pipe'] });
    } catch (e) {
      safeSend(ws, `\r\n[错误] 无法启动终端: ${e.message}\r\n`);
      ws.close(1011, 'spawn failed');
      return;
    }
    streamChildToWs(ws, child, { follow: true, onClose: () => { eofControl(ws); try { ws.close(1000, 'shell exited'); } catch {} } });
    ws.on('message', (raw) => {
      const text = raw.toString('utf8');
      if (text.startsWith('{')) {
        try { const msg = JSON.parse(text); if (msg?.type === 'resize') return; } catch {}
      }
      try { child.stdin?.write(text); } catch {}
    });
    return;
  }

  safeSend(ws, JSON.stringify({ error: '未知的 WebSocket 端点' }));
  ws.close(1008, 'unknown endpoint');
}
