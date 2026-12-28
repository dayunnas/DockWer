import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { EventEmitter } from 'node:events';
import {
  buildInitialState, ensureSeedAssets, writeDefaultLogs, writeProjectFiles,
} from './seed.js';
import {
  containerId, ensureDir, humanBytes, nowISO, sha256, tokenizeShell, uid, uniqueName, uuidv4,
} from './utils.js';

function deepMerge(base, patch) {
  if (Array.isArray(base) || Array.isArray(patch)) return patch ?? base;
  if (patch && typeof patch === 'object' && base && typeof base === 'object') {
    const out = { ...base };
    for (const [k, v] of Object.entries(patch)) out[k] = deepMerge(base[k], v);
    return out;
  }
  return patch === undefined ? base : patch;
}

export class AppStore {
  constructor(rootDir, dataDir) {
    this.rootDir = rootDir;
    this.dataDir = dataDir;
    this.stateFile = path.join(dataDir, 'state.json');
    this.logFile = path.join(dataDir, 'logs', 'dockwer.log');
    ensureDir(dataDir);
    ensureSeedAssets(dataDir);
    const defaults = buildInitialState();
    if (fs.existsSync(this.stateFile)) {
      try {
        const loaded = JSON.parse(fs.readFileSync(this.stateFile, 'utf8'));
        this.state = deepMerge(defaults, loaded);
        // Arrays must come from persisted state rather than merged defaults.
        for (const key of ['containers', 'customCards', 'projects', 'groups', 'images', 'networks', 'volumes', 'agents', 'pinnedContainers', 'pinnedCompose', 'logs']) {
          if (Array.isArray(loaded[key])) this.state[key] = loaded[key];
        }
      } catch (err) {
        console.error('[store] state.json 损坏，使用初始数据重建:', err.message);
        this.state = defaults;
      }
    } else {
      this.state = defaults;
    }
    // Imported older states might miss the search engine map.
    if (!this.state.settings.search_engines) this.state.settings.search_engines = defaults.settings.search_engines;
    this.state.currentBackground ||= { desktop: 'harbor-night', mobile: 'harbor-night' };
    // Icon URLs in stored metadata are bare local filenames; the web client
    // prefixes them with api/v1/icons/local when rendering.
    for (const target of [...this.state.containers, ...this.state.customCards, ...this.state.projects]) {
      if (typeof target.icon_url === 'string' && target.icon_url.includes('/icons/local/')) {
        target.icon_url = decodeURIComponent(target.icon_url.split('/icons/local/').pop().split('?')[0]);
      }
    }
    this.logEmitter = new EventEmitter();
    this.lastCpuSnapshot = this.readCpuSnapshot();
    this.lastNetSnapshot = { rx: 0, tx: 0, time: Date.now() };
    this.save();
    writeDefaultLogs(dataDir, this.state.logs);
    writeProjectFiles(dataDir, this.state.projects, this.composeFilename());
    this.ensureLogFile();
  }

  composeFilename() {
    return this.state.settings?.docker_settings?.compose_filename || 'docker-compose.yml';
  }

  ensureLogFile() {
    ensureDir(path.dirname(this.logFile));
    if (!fs.existsSync(this.logFile)) fs.writeFileSync(this.logFile, this.state.logs.join('\n') + '\n', 'utf8');
  }

  save() {
    ensureDir(this.dataDir);
    const tmp = `${this.stateFile}.${process.pid}.tmp`;
    fs.writeFileSync(tmp, JSON.stringify(this.state, null, 2), 'utf8');
    fs.renameSync(tmp, this.stateFile);
  }

  log(level, message) {
    const stamp = new Date().toLocaleString('zh-CN', { hour12: false }).replaceAll('/', '-');
    const line = `${stamp} [${level}] ${message}`;
    this.state.logs.push(line);
    if (this.state.logs.length > 5000) this.state.logs.splice(0, this.state.logs.length - 5000);
    try {
      ensureDir(path.dirname(this.logFile));
      fs.appendFileSync(this.logFile, line + '\n', 'utf8');
    } catch {}
    this.logEmitter.emit('line', line);
    return line;
  }

  emitLogFile(file, line) {
    this.logEmitter.emit(`file:${file}`, line);
  }

  getGroup(id) {
    return this.state.groups.find((g) => Number(g.id) === Number(id)) || null;
  }

  getContainer(id) {
    return this.state.containers.find((c) => c.id === id || c.name === id) || null;
  }

  getProject(name) {
    return this.state.projects.find((p) => p.name === name) || null;
  }

  getAgent(id) {
    return this.state.agents.find((a) => a.id === id) || null;
  }

  allMetadata() {
    const mapped = this.state.containers.map((c) => ({ ...c, card_type: 'container_card', name: c.name, title: c.title || c.name }));
    return [...mapped, ...this.state.customCards];
  }

  applyMetadata(target, settings = {}) {
    if (!target || !settings) return target;
    if (settings.title !== undefined) target.title = String(settings.title || target.name || '');
    if (settings.access_url !== undefined) target.access_url = String(settings.access_url || '');
    if (settings.internal_url !== undefined) target.internal_url = String(settings.internal_url || '');
    if (settings.show_on_homepage !== undefined) target.show_on_homepage = !!settings.show_on_homepage;
    if (settings.open_in_new_tab !== undefined) target.open_in_new_tab = !!settings.open_in_new_tab;
    if (settings.group_id !== undefined) {
      const gid = settings.group_id === null || settings.group_id === '' ? null : Number(settings.group_id);
      target.group_id = Number.isFinite(gid) ? gid : null;
      target.group_name = target.group_id != null ? (this.getGroup(target.group_id)?.group_name || '') : '';
    }
    if (settings.priority !== undefined && settings.priority !== null) target.priority = Number(settings.priority) || 1;
    if (settings.icon_type !== undefined) {
      const type = settings.icon_type;
      const value = String(settings.icon_value || '').trim();
      if (type === 'none' || !value) target.icon_url = '';
      else if (type === 'remote') target.icon_url = value;
      else if (type === 'local') {
        const base = value.split('/').pop();
        target.icon_url = base;
      }
    } else if (settings.icon_url !== undefined) {
      target.icon_url = String(settings.icon_url || '');
    }
    return target;
  }

  updateContainerMetrics() {
    const now = Date.now();
    for (const c of this.state.containers) {
      if (c.status !== 'running') {
        c.cpu_percent = 0;
        continue;
      }
      c._metrics ||= { cpuBase: c.cpu_percent || 1.5, memBase: c.memory_usage || 64 * 1024 * 1024 };
      const spike = c.name === 'jellyfin' && (now / 1000) % 17 < 4 ? 8 : 0;
      const cpu = Math.max(0.05, c._metrics.cpuBase * (0.72 + Math.random() * 0.56) + spike + Math.random() * 0.8);
      const mem = Math.max(8 * 1024 * 1024, Math.round(c._metrics.memBase * (0.97 + Math.random() * 0.06)));
      c.cpu_percent = Math.round(cpu * 100) / 100;
      c.memory_usage = mem;
      if (!Number.isFinite(c.network_rx)) c.network_rx = 12_000_000 + Math.floor(Math.random() * 5_000_000);
      if (!Number.isFinite(c.network_tx)) c.network_tx = 3_000_000 + Math.floor(Math.random() * 2_000_000);
      c.network_rx += Math.floor(Math.random() * 180_000);
      c.network_tx += Math.floor(Math.random() * 70_000);
      c.health = 'healthy';
    }
  }

  containerStatsFor(id) {
    const c = this.getContainer(id);
    if (!c) return null;
    return {
      cpu_percent: c.status === 'running' ? c.cpu_percent : 0,
      memory_usage: c.status === 'running' ? c.memory_usage : 0,
      memory_limit: c.memory_limit || 0,
      network_rx: c.network_rx || 0,
      network_tx: c.network_tx || 0,
    };
  }

  containerDetail(c) {
    const idx = Math.max(0, this.state.containers.findIndex((x) => x.id === c.id));
    const netName = c.networks?.[0] || 'bridge';
    const baseNet = netName === 'host' ? '172.17.0.1' : `172.22.0.${(idx % 200) + 2}`;
    const binds = (c.mounts || []).map((m) => `${m.source}:${m.destination}:${m.mode || 'rw'}`);
    const mounts = (c.mounts || []).map((m) => ({
      Type: 'bind', Source: m.source, Destination: m.destination,
      Mode: m.mode || 'rw', RW: m.rw !== false && m.mode !== 'ro' && m.mode !== '只读',
      Propagation: m.propagation || '',
    }));
    return {
      Id: c.id,
      Name: `/${c.name}`,
      Created: c.created,
      Image: c.image,
      State: {
        Status: c.status, Running: c.status === 'running', Paused: c.status === 'paused',
        Restarting: c.status === 'restarting', StartedAt: c.started_at || '0001-01-01T00:00:00Z',
        FinishedAt: c.finished_at || '0001-01-01T00:00:00Z', ExitCode: c.exit_code ?? 0,
        Health: { Status: c.status === 'running' ? 'healthy' : 'none' },
      },
      Config: {
        Image: c.image, Hostname: c.id.slice(0, 12),
        Env: c.env || [], Cmd: c.command ? tokenizeShell(c.command) : [],
        Labels: c.compose_project ? {
          'com.docker.compose.project': c.compose_project,
          'com.docker.compose.service': c.name,
        } : {},
      },
      HostConfig: {
        Binds: binds,
        Memory: (c.memory_limit_mb || 0) * 1024 * 1024,
        CpuShares: c.cpu_weight || 0,
        Privileged: !!c.privileged,
        NetworkMode: netName,
        RestartPolicy: { Name: c.auto_start === false ? 'no' : (c.restart_policy || 'always') },
        PortBindings: Object.fromEntries(Object.entries(c.ports || {}).map(([cp, hp]) => {
          const [port, proto = 'tcp'] = cp.split('/');
          return [`${port}/${proto}`, [{ HostIp: '0.0.0.0', HostPort: String(hp) }]];
        })),
      },
      Mounts: mounts,
      NetworkSettings: {
        Networks: {
          [netName]: {
            IPAddress: baseNet, IPPrefixLen: 16, Gateway: netName === 'host' ? '0.0.0.0' : '172.22.0.1',
            EnableIPv6: false, MacAddress: `02:42:ac:16:00:${(idx + 2).toString(16).padStart(2, '0')}`,
          },
        },
      },
      access_url: c.access_url || '',
      internal_url: c.internal_url || '',
      title: c.title || c.name,
      _meta: {
        id: c.id, name: c.name, title: c.title, access_url: c.access_url, internal_url: c.internal_url,
        icon_url: c.icon_url, show_on_homepage: c.show_on_homepage, open_in_new_tab: c.open_in_new_tab,
        group_id: c.group_id, priority: c.priority,
      },
    };
  }

  createContainerFromSpec(spec = {}) {
    const name = String(spec.container_name || spec.name || '').trim();
    if (!name) throw new Error('容器名称不能为空');
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/.test(name)) throw new Error('容器名称只能包含字母、数字、下划线、点和连字符');
    if (this.state.containers.some((c) => c.name === name)) throw new Error(`容器名称 ${name} 已存在`);
    const image = String(spec.image_name || spec.image || '').trim();
    if (!image) throw new Error('镜像名称不能为空');
    const group = this.state.groups.find((g) => g.group_name === '未分组') || this.state.groups[this.state.groups.length - 1];
    const ports = {};
    for (const p of spec.ports || []) {
      const hp = String(p.host_port ?? p.hostPort ?? '').trim();
      const cp = String(p.container_port ?? p.containerPort ?? '').trim();
      if (!hp || !cp) continue;
      ports[`${cp}/${String(p.protocol || 'tcp').toLowerCase()}`] = hp;
    }
    const mounts = (spec.volumes || []).map((v) => ({
      source: v.host_path ?? v.hostPath ?? '',
      destination: v.container_path ?? v.containerPath ?? '',
      mode: ['只读', 'ro'].includes(v.permission) ? 'ro' : (v.permission || 'rw'),
      rw: !['只读', 'ro'].includes(v.permission),
    })).filter((m) => m.source && m.destination);
    const env = (spec.environment || []).map((e) => typeof e === 'string' ? e : `${e.key}=${e.value ?? ''}`).filter(Boolean);
    if (!env.some((e) => e.startsWith('TZ='))) env.unshift('TZ=Asia/Shanghai');
    const resources = spec.resource_limit || {};
    const now = Date.now();
    const c = {
      id: containerId(`${name}:${now}:${uid(4)}`),
      name, title: spec.title || name, image,
      status: 'running',
      exit_code: 0, has_update: false,
      created: new Date(now).toISOString(), started_at: new Date(now).toISOString(), finished_at: null,
      ports, group_id: spec.group_id ?? group?.id ?? null, group_name: this.getGroup(spec.group_id)?.group_name || group?.group_name || '',
      priority: spec.priority ?? 1,
      show_on_homepage: true, open_in_new_tab: true,
      access_url: '', internal_url: '', icon_url: '', card_type: 'container_card', compose_project: spec.compose_project || null,
      command: spec.command || '', env, mounts, networks: spec.networks?.length ? spec.networks : ['bridge'],
      privileged: !!spec.privileged, cpu_weight: Number(resources.cpu_weight || 0),
      memory_limit_mb: Number(resources.memory_limit || 0), memory_limit: Number(resources.memory_limit || 0) * 1024 * 1024,
      cpu_percent: 0.4, memory_usage: 24 * 1024 * 1024, network_rx: 0, network_tx: 0, health: 'healthy',
      auto_start: spec.auto_start !== false, restart_policy: spec.restart_policy || (spec.auto_start ? 'always' : 'no'),
      _metrics: { cpuBase: 0.6, memBase: 24 * 1024 * 1024 },
    };
    this.state.containers.push(c);
    this.log('INFO', `已创建容器 ${name} (${image})`);
    return c;
  }

  parseDockerRun(command) {
    const tokens = tokenizeShell(command);
    if (!tokens.length) throw new Error('命令不能为空');
    if (tokens[0] === 'docker') tokens.shift();
    if (tokens[0] !== 'run') throw new Error('命令格式不正确，应以 "docker run" 开头');
    tokens.shift();
    const spec = { ports: [], volumes: [], environment: [], auto_start: false };
    const valueOpts = new Set(['-p', '--publish', '-v', '--volume', '-e', '--env', '--name', '--restart', '--network', '--hostname', '--user', '-u', '--workdir', '-w', '--memory', '-m', '--cpus', '--label', '-l']);
    for (let i = 0; i < tokens.length; i++) {
      const t = tokens[i];
      if (t === '-d' || t === '--detach') { spec.auto_start = true; continue; }
      if (t === '--privileged') { spec.privileged = true; continue; }
      if (t.startsWith('--env=')) {
        const [k, ...v] = t.slice(6).split('='); spec.environment.push({ key: k, value: v.join('=') }); continue;
      }
      if (t.startsWith('--name=')) { spec.container_name = t.slice(7); continue; }
      if (t.startsWith('--restart=')) { spec.restart_policy = t.slice(10); continue; }
      if (t.startsWith('--network=')) { spec.network = t.slice(10); continue; }
      if (t.startsWith('-p') && t.length > 2) { tokens.splice(i + 1, 0, t.slice(2)); tokens[i] = '-p'; }
      if (t === '-p' || t === '--publish') {
        const v = tokens[++i] || '';
        const m = v.match(/^(\d+(?:\.\d+)?(?:\.\d+)?(?:\.\d+)?):(\d+)(?:\/(tcp|udp))?$/i);
        if (m) spec.ports.push({ host_port: m[1], container_port: m[2], protocol: (m[3] || 'tcp').toUpperCase() });
        continue;
      }
      if (t === '--name') { spec.container_name = tokens[++i] || ''; continue; }
      if (t === '--restart') { spec.restart_policy = tokens[++i] || ''; continue; }
      if (t === '--network') { spec.network = tokens[++i] || ''; continue; }
      if (t === '-v' || t === '--volume') {
        const v = tokens[++i] || ''; const [host_path, container_path, perm] = v.split(':');
        if (host_path && container_path) spec.volumes.push({ host_path, container_path, permission: perm === 'ro' ? '只读' : '读写' });
        continue;
      }
      if (t === '-e' || t === '--env') {
        const v = tokens[++i] || ''; const [key, ...rest] = v.split('=');
        if (key) spec.environment.push({ key, value: rest.join('=') });
        continue;
      }
      if (t.startsWith('-')) {
        if (valueOpts.has(t)) i++;
        continue;
      }
      spec.image_name = t;
      const rest = tokens.slice(i + 1);
      if (rest.length) spec.command = rest.join(' ');
      break;
    }
    if (!spec.image_name) throw new Error('未找到镜像名称');
    spec.container_name ||= spec.image_name.split('/').pop().split(':')[0] || 'container';
    if (spec.auto_start === false && spec.restart_policy === 'always') spec.auto_start = true;
    if (spec.network) spec.networks = [spec.network];
    return spec;
  }

  projectNamesFromYaml(config = '') {
    const names = [];
    let inServices = false;
    let serviceIndent = null;
    for (const raw of String(config).split(/\r?\n/)) {
      if (/^\s*#/.test(raw) || !raw.trim()) continue;
      const indent = raw.match(/^\s*/)[0].length;
      if (/^\s*services\s*:\s*$/.test(raw)) { inServices = true; serviceIndent = null; continue; }
      if (!inServices) continue;
      if (/^\S/.test(raw)) { inServices = false; continue; }
      const m = raw.match(/^(\s+)([A-Za-z0-9_.-]+)\s*:\s*(?:#.*)?$/);
      if (m) {
        if (serviceIndent === null) serviceIndent = m[1].length;
        if (m[1].length === serviceIndent) names.push(m[2]);
      }
    }
    if (!names.length) {
      const matches = [...String(config).matchAll(/container_name\s*:\s*([A-Za-z0-9_.-]+)/g)];
      return matches.map((m) => m[1]);
    }
    return names;
  }

  projectContainerNames(project) {
    const names = this.state.containers.filter((c) => c.compose_project === project.name).map((c) => c.name);
    return names.length ? names : (project.services || []);
  }

  refreshProjectStatus(project) {
    const containers = this.state.containers.filter((c) => c.compose_project === project.name);
    if (!containers.length) return;
    const anyRunning = containers.some((c) => c.status === 'running');
    project.status = anyRunning ? 'running' : 'stopped';
    project.services = containers.map((c) => c.name);
  }

  composeList() {
    for (const p of this.state.projects) this.refreshProjectStatus(p);
    return this.state.projects.map(({ config, env_content, ...rest }) => ({
      ...rest,
      service_count: rest.services?.length || 0,
      container_count: (rest.services || []).length,
    }));
  }

  readCpuSnapshot() {
    let idle = 0, total = 0;
    for (const cpu of os.cpus()) {
      for (const v of Object.values(cpu.times)) total += v;
      idle += cpu.times.idle;
    }
    return { idle, total, at: Date.now() };
  }

  systemStats() {
    const prev = this.lastCpuSnapshot;
    const cur = this.readCpuSnapshot();
    const idleDiff = cur.idle - prev.idle;
    const totalDiff = cur.total - prev.total;
    const rawCpu = totalDiff > 0 ? (1 - idleDiff / totalDiff) * 100 : 6.4;
    const cpuTarget = Math.max(3.5, Math.min(85, rawCpu));
    if (this._displayCpu == null) this._displayCpu = Math.max(9, Math.min(36, cpuTarget));
    else this._displayCpu = Math.max(3.5, Math.min(85, this._displayCpu * 0.86 + cpuTarget * 0.14));
    const cpu = this._displayCpu;
    this.lastCpuSnapshot = cur;
    const memTotal = os.totalmem();
    const memUsed = memTotal - os.freemem();
    let diskTotal = 1024 ** 4, diskUsed = 480 * 1024 ** 3;
    try {
      const df = fs.statfsSync ? fs.statfsSync(this.dataDir) : null;
      if (df?.blocks && df?.bsize) {
        diskTotal = Number(df.blocks) * Number(df.bsize);
        diskUsed = (Number(df.blocks) - Number(df.bavail)) * Number(df.bsize);
      }
    } catch {}
    const load = os.loadavg ? os.loadavg() : [0, 0, 0];
    const now = Date.now();
    const cpuCount = os.cpus().length || 4;
    // Oxidised demo traffic counters keep network widgets alive.
    const rx = Math.floor((now / 1000) % 100000) + 5400;
    const tx = Math.floor((now / 1200) % 40000) + 1800;
    const elapsed = Math.max(0.5, (now - this.lastNetSnapshot.time) / 1000);
    const uploadSpeed = (rx - this.lastNetSnapshot.rx) / elapsed;
    const downloadSpeed = (tx - this.lastNetSnapshot.tx) / elapsed;
    this.lastNetSnapshot = { rx, tx, time: now };
    return {
      cpu_percent: Math.round(cpu * 10) / 10,
      memory_used: memUsed, memory_total: memTotal,
      swap_used: 0, swap_total: 0,
      load_1: Math.round(load[0] * 100) / 100, load_5: Math.round(load[1] * 100) / 100, load_15: Math.round(load[2] * 100) / 100,
      load_average: (load[0] || cpu / 100 * cpuCount * 0.3).toFixed(2),
      upload_speed: uploadSpeed > 0 && uploadSpeed < 50_000_000 ? Math.floor(uploadSpeed) : 82_000,
      download_speed: downloadSpeed > 0 && downloadSpeed < 50_000_000 ? Math.floor(downloadSpeed) : 164_000,
      tcp_conn_count: 42, udp_conn_count: 8, process_count: 186,
      disk_used: diskUsed, disk_total: diskTotal,
    };
  }

  agentStats(agent) {
    if (!agent || !agent.enabled) return null;
    const seed = [...agent.id].reduce((a, ch) => a + ch.charCodeAt(0), 0);
    const t = Date.now() / 1000;
    const cpu = 8 + (seed % 13) + Math.sin(t / 9 + seed) * 3;
    const memTotal = 8 * 1024 ** 3;
    const memUsed = (2.6 + (seed % 7) * 0.22 + Math.sin(t / 23) * 0.08) * 1024 ** 3;
    return {
      system_name: agent.name,
      uptime_seconds: Math.floor((seed % 30 + 14) * 86400 + (t % 86400)),
      cpu_percent: Math.round(cpu * 100) / 100,
      memory_percent: Math.round((memUsed / memTotal) * 10000) / 100,
      memory_used: Math.round(memUsed), memory_total: memTotal,
      swap_used: 128 * 1024 ** 2, swap_total: 2 * 1024 ** 3, swap_percent: 6.25,
      disk_percent: 38 + (seed % 30), disk_used: 384 * 1024 ** 3, disk_total: 1024 * 1024 ** 3,
      upload_speed: 42_000 + (seed % 5) * 16_000 + Math.sin(t / 4) * 8_000,
      download_speed: 186_000 + (seed % 7) * 22_000 + Math.cos(t / 5) * 12_000,
      total_upload: 146 * 1024 ** 3, total_download: 512 * 1024 ** 3,
      load_1: 0.42, load_5: 0.36, load_15: 0.31, load_average: '0.42',
      tcp_conn_count: 38 + (seed % 12), udp_conn_count: 6, process_count: 142,
    };
  }

  agentTraffic(agent, startDate, endDate) {
    const seed = [...agent.id].reduce((a, ch) => a + ch.charCodeAt(0), 0);
    let start = new Date(startDate || (Date.now() - 7 * 86400000));
    let end = new Date(endDate || Date.now());
    if (Number.isNaN(start.getTime()) || Number.isNaN(end.getTime())) { end = new Date(); start = new Date(Date.now() - 7 * 86400000); }
    if (start > end) [start, end] = [end, start];
    const days = Math.min(90, Math.max(1, Math.round((end - start) / 86400000) + 1));
    const upload = [], download = [];
    let uploadBytes = 0, downloadBytes = 0;
    const quotaExceeded = agent.id === 'hk-media-01';
    for (let i = 0; i < days; i++) {
      const d = new Date(start.getTime() + i * 86400000);
      const date = d.toISOString().slice(0, 10);
      const wave = 0.74 + 0.24 * Math.sin((i + seed) * 0.8) + ((i * 7 + seed) % 5) * 0.026;
      const upGB = Math.max(0.08, (quotaExceeded ? 0.86 : 0.42) * wave + ((i + seed) % 4) * 0.043);
      const downGB = Math.max(0.2, (quotaExceeded ? 2.72 : 1.35) * wave + ((i * 3 + seed) % 6) * 0.091);
      upload.push({ date, gb: Math.round(upGB * 100) / 100 });
      download.push({ date, gb: Math.round(downGB * 100) / 100 });
      uploadBytes += upGB * 1024 ** 3;
      downloadBytes += downGB * 1024 ** 3;
    }
    return {
      totals: {
        upload_bytes: Math.round(uploadBytes), download_bytes: Math.round(downloadBytes),
        upload_gb: Math.round(uploadBytes / 1024 ** 2) / 1024, download_gb: Math.round(downloadBytes / 1024 ** 2) / 1024,
      },
      daily: { upload, download },
    };
  }

  // ---------- settings / configuration ----------
  getSettings(name) {
    return this.state.settings[name] ?? {};
  }

  saveSettings(name, settings) {
    if (name === 'search_engines') {
      this.state.settings.search_engines = { ...(this.state.settings.search_engines || {}), ...settings };
      return;
    }
    if (name === 'notify_config' || name === 'docker_bot_settings') {
      this.state.settings[name] = deepMerge(this.state.settings[name] || {}, settings);
      return;
    }
    this.state.settings[name] = settings;
    if (name === 'dashboard') {
      const s = settings;
      if (s.pc_background_name !== undefined) this.state.currentBackground.desktop = s.pc_background_name;
      if (s.mobile_background_name !== undefined) this.state.currentBackground.mobile = s.mobile_background_name;
    }
  }

  getConfig(name) {
    return this.state.configs[name] ?? {};
  }

  saveConfig(name, settings) {
    this.state.configs[name] = settings;
  }

  // ---------- pinned ----------
  togglePinned(kind, title, add) {
    const key = kind === 'compose' ? 'pinnedCompose' : 'pinnedContainers';
    const list = this.state[key];
    const idx = list.findIndex((x) => x.title === title);
    if (add) {
      if (idx === -1) list.push({ title, order: list.length });
    } else if (idx !== -1) {
      list.splice(idx, 1);
      list.forEach((x, i) => { x.order = i; });
    }
    return [...list].sort((a, b) => a.order - b.order);
  }
}
