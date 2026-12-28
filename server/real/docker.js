import fs from 'node:fs';
import path from 'node:path';
import Docker from 'dockerode';
import yaml from 'js-yaml';
import { EventEmitter } from 'node:events';
import { spawn } from 'node:child_process';
import { tokenizeShell, humanBytes } from '../utils.js';

const ZERO_TIME = '0001-01-01T00:00:00Z';

function dockerError(err) {
  const msg = err?.json?.message || err?.message || String(err);
  if (/no such container/i.test(msg)) return Object.assign(new Error('容器不存在'), { statusCode: 404 });
  if (/no such image/i.test(msg)) return Object.assign(new Error('镜像不存在'), { statusCode: 404 });
  if (/no such network/i.test(msg)) return Object.assign(new Error('网络不存在'), { statusCode: 404 });
  if (/no such volume/i.test(msg)) return Object.assign(new Error('卷不存在'), { statusCode: 404 });
  if (/is already in use|being used by/i.test(msg)) return Object.assign(new Error(msg), { statusCode: 409 });
  if (/conflict/i.test(msg)) return Object.assign(new Error(msg), { statusCode: 409 });
  return Object.assign(new Error(msg), { statusCode: err?.statusCode || 500 });
}

function shortId(id = '') { return String(id).replace(/^sha256:/, '').slice(0, 12); }
function containerName(raw) { return String(raw?.Names?.[0] || raw?.Name || '').replace(/^\//, ''); }
function pickHostConfig(hc = {}) {
  const keys = [
    'Binds', 'NetworkMode', 'RestartPolicy', 'Privileged', 'Memory', 'MemorySwap', 'CpuShares',
    'NanoCpus', 'CpuPeriod', 'CpuQuota', 'CpusetCpus', 'CpusetMems', 'Devices', 'Dns', 'DnsOptions',
    'DnsSearch', 'ExtraHosts', 'CapAdd', 'CapDrop', 'SecurityOpt', 'ReadonlyRootfs', 'ShmSize', 'Tmpfs',
    'Ulimits', 'LogConfig', 'PortBindings', 'AutoRemove', 'Init', 'PidMode', 'IpcMode', 'UTSMode',
    'UsernsMode', 'Runtime', 'Sysctls', 'Mounts', 'VolumesFrom', 'GroupAdd', 'OomKillDisable',
    'OomScoreAdj', 'PidsLimit', 'StorageOpt', 'CgroupParent', 'CgroupnsMode', 'Isolation',
  ];
  const out = {};
  for (const k of keys) if (hc[k] !== undefined && hc[k] !== null && hc[k] !== '') out[k] = hc[k];
  return out;
}
function imageParts(ref = '') {
  const lastSlash = ref.lastIndexOf('/');
  const lastColon = ref.lastIndexOf(':');
  let name = ref, tag = 'latest';
  if (lastColon > lastSlash) { name = ref.slice(0, lastColon); tag = ref.slice(lastColon + 1); }
  return { name: name || '<none>', tag: tag || '<none>' };
}

export class DockerRuntime extends EventEmitter {
  constructor(ctx) {
    super();
    this.ctx = ctx;
    this.store = ctx.store;
    this.tasks = ctx.tasks;
    this.dataDir = ctx.dataDir;
    const dockerHost = process.env.DOCKER_HOST || '';
    if (dockerHost.startsWith('tcp://')) {
      const u = new URL(dockerHost);
      this.docker = new Docker({ host: u.hostname, port: Number(u.port || 2375), protocol: 'http' });
    } else if (dockerHost.startsWith('unix://')) {
      this.docker = new Docker({ socketPath: dockerHost.slice('unix://'.length) });
    } else {
      this.docker = new Docker({ socketPath: process.env.DOCKER_SOCKET || '/var/run/docker.sock' });
    }
    this.stackRoot = path.resolve(
      process.env.DOCKWER_STACK_DIR || process.env.DOCKTER_STACK_DIR ||
      path.join(this.dataDir, 'compose'),
    );
    fs.mkdirSync(this.stackRoot, { recursive: true });
    this.selfContainer = process.env.DOCKWER_SELF_CONTAINER || 'dockwer';
    this.inspectCache = new Map();
    this.metricsCache = new Map();
  }

  composeFilename() {
    return process.env.DOCKWER_COMPOSE_FILENAME || process.env.DOCKTER_COMPOSE_FILENAME ||
      this.store.state.settings?.docker_settings?.compose_filename || 'compose.yaml';
  }

  async ping() { await this.docker.ping(); return true; }

  // ------------------------------------------------------------------ containers
  async _inspectBrief(id, status) {
    const cached = this.inspectCache.get(id);
    if (cached && cached.status === status) return cached;
    const inspect = await this.docker.getContainer(id).inspect();
    const state = inspect.State || {};
    const info = {
      status: (state.Status || status || '').toLowerCase(),
      started_at: state.StartedAt || ZERO_TIME,
      finished_at: state.FinishedAt || ZERO_TIME,
      exit_code: state.ExitCode ?? 0,
      inspect,
    };
    this.inspectCache.set(id, info);
    if (this.inspectCache.size > 500) {
      const first = this.inspectCache.keys().next().value;
      this.inspectCache.delete(first);
    }
    return info;
  }

  async containerMetrics(id) {
    const container = this.docker.getContainer(id);
    const s = await container.stats({ stream: false });
    const cs = s.cpu_stats || {};
    const pcs = s.precpu_stats || {};
    const cpuDelta = (cs.cpu_usage?.total_usage || 0) - (pcs.cpu_usage?.total_usage || 0);
    const sysDelta = (cs.system_cpu_usage || 0) - (pcs.system_cpu_usage || 0);
    const online = cs.online_cpus || cs.cpu_usage?.percpu_usage?.length || 1;
    const cpu = sysDelta > 0 && cpuDelta > 0 ? (cpuDelta / sysDelta) * online * 100 : 0;
    const memUsage = s.memory_stats?.usage ?? s.memory_stats?.stats?.usage ?? 0;
    const memLimit = s.memory_stats?.limit ?? 0;
    let rx = 0, tx = 0;
    for (const net of Object.values(s.networks || {})) {
      rx += net.rx_bytes || 0;
      tx += net.tx_bytes || 0;
    }
    if (!s.networks && s.network) {
      rx = s.network.rx_bytes || 0;
      tx = s.network.tx_bytes || 0;
    }
    return {
      cpu_percent: Math.round(cpu * 100) / 100,
      memory_usage: memUsage,
      memory_limit: memLimit,
      network_rx: rx,
      network_tx: tx,
    };
  }

  async listContainersLive() {
    const raw = await this.docker.listContainers({ all: true }).catch((e) => { throw dockerError(e); });
    const prev = new Map((this.store.state.containers || []).map((c) => [c.id, c]));
    const zero = { cpu_percent: 0, memory_usage: 0, memory_limit: 0, network_rx: 0, network_tx: 0 };
    const records = await Promise.all(raw.map(async (r) => {
      const id = shortId(r.Id);
      const name = containerName(r);
      const status = String(r.State || 'unknown').toLowerCase();
      const old = prev.get(id);
      let info;
      try { info = await this._inspectBrief(r.Id, status); } catch { info = null; }
      let metrics = { ...zero };
      if (status === 'running') {
        try { metrics = await this.containerMetrics(r.Id); } catch {}
      }
      const ports = {};
      for (const p of r.Ports || []) {
        if (!p.PublicPort || !p.PrivatePort) continue;
        ports[`${p.PrivatePort}/${p.Type || 'tcp'}`] = String(p.PublicPort);
      }
      const rec = {
        id, name, image: r.Image || info?.inspect?.Config?.Image || '',
        status,
        ports,
        created: r.Created || ZERO_TIME,
        started_at: info?.started_at || ZERO_TIME,
        finished_at: info?.finished_at || ZERO_TIME,
        access_url: old?.access_url ?? null,
        internal_url: old?.internal_url ?? null,
        title: old?.title ?? name,
        show_on_homepage: old?.show_on_homepage ?? true,
        priority: old?.priority ?? 1,
        icon_url: old?.icon_url ?? null,
        group_id: old?.group_id ?? null,
        group_name: old?.group_id != null ? (this.store.getGroup(old.group_id)?.group_name || old.group_name || null) : (old?.group_name ?? null),
        open_in_new_tab: old?.open_in_new_tab ?? true,
        has_update: old?.has_update ?? false,
        card_type: 'container_card',
        ...metrics,
        exit_code: info?.exit_code ?? 0,
      };
      const project = r.Labels?.['com.docker.compose.project'];
      if (project) rec.compose_project = project;
      return rec;
    }));
    records.sort((a, b) => String(b.created).localeCompare(String(a.created)));
    this.store.state.containers = records;
    return records;
  }

  async syncStore() {
    return this.listContainersLive();
  }

  async listContainers(all = true) {
    const list = await this.listContainersLive();
    return all ? list : list.filter((c) => c.status === 'running');
  }

  async statsBatch(ids = []) {
    let cards = this.store.state.containers || [];
    const wanted = new Set(ids);
    const out = {};
    for (const card of cards) {
      if (!wanted.has(card.id) && !wanted.has(card.name)) continue;
      const full = (await this.findContainerRaw(card.id, card.name))?.Id;
      if (!full) continue;
      const inspect = await this.docker.getContainer(full).inspect().catch(() => null);
      if (!inspect?.State?.Running) continue;
      try {
        const m = await this.containerMetrics(full);
        out[card.id] = { container_id: card.id, ...m };
      } catch {}
    }
    // Also allow ids that were not in the cached store yet.
    if (Object.keys(out).length < ids.length) {
      try {
        const live = await this.docker.listContainers({ all: false });
        for (const r of live) {
          const sid = shortId(r.Id);
          const name = containerName(r);
          if (!wanted.has(sid) && !wanted.has(name) || out[sid]) continue;
          try {
            const m = await this.containerMetrics(r.Id);
            out[sid] = { container_id: sid, ...m };
          } catch {}
        }
      } catch {}
    }
    return out;
  }

  async findContainerRaw(idOrName) {
    try {
      const list = await this.docker.listContainers({ all: true });
      const key = String(idOrName);
      const found = list.find((r) => r.Id === key || r.Id.startsWith(key) || containerName(r) === key);
      if (found) return found;
    } catch {}
    return null;
  }

  async resolveContainer(idOrName) {
    const key = String(idOrName);
    const container = this.docker.getContainer(key);
    try {
      const inspect = await container.inspect();
      return { container, inspect, id: inspect.Id, shortId: shortId(inspect.Id), name: String(inspect.Name || '').replace(/^\//, '') };
    } catch (err) {
      const raw = await this.findContainerRaw(key);
      if (raw) {
        const c = this.docker.getContainer(raw.Id);
        const inspect = await c.inspect();
        return { container: c, inspect, id: inspect.Id, shortId: shortId(inspect.Id), name: String(inspect.Name || '').replace(/^\//, '') };
      }
      throw dockerError(err);
    }
  }

  async inspectContainer(idOrName) {
    return (await this.resolveContainer(idOrName)).inspect;
  }

  _protectSelf(resolved) {
    const targets = [this.selfContainer, process.env.DOCKWER_SELF_ID].filter(Boolean);
    const image = resolved.inspect?.Config?.Image || '';
    if (targets.includes(resolved.shortId) || targets.includes(resolved.name) || targets.includes(resolved.id)) {
      throw Object.assign(new Error('不能删除 DockWer 自身容器，请在宿主机上操作'), { statusCode: 400 });
    }
    return image;
  }

  async containerAction(idOrName, action) {
    const r = await this.resolveContainer(idOrName);
    const map = { start: 'start', stop: 'stop', restart: 'restart', pause: 'pause', unpause: 'unpause', kill: 'kill' };
    const method = map[action];
    if (!method) throw Object.assign(new Error(`不支持的操作: ${action}`), { statusCode: 400 });
    try { await r.container[method](); } catch (e) { throw dockerError(e); }
    this.inspectCache.delete(r.id);
    this.emit('changed');
    return r;
  }

  async removeContainer(idOrName, { force = false, removeImage = false } = {}) {
    const r = await this.resolveContainer(idOrName);
    this._protectSelf(r);
    const imageId = r.inspect.Image;
    const imageRef = r.inspect.Config?.Image;
    try { await r.container.remove({ force }); } catch (e) { throw dockerError(e); }
    this.inspectCache.delete(r.id);
    if (removeImage && imageId) {
      try {
        const still = await this.docker.listContainers({ all: true });
        if (!still.some((c) => c.ImageID === imageId)) await this.docker.getImage(imageId).remove({ force: true });
      } catch {}
    }
    this.store.state.pinnedContainers = (this.store.state.pinnedContainers || []).filter((p) => p.title !== r.name && p.title !== r.shortId);
    this.store.save();
    this.emit('changed');
    return { name: r.name, image: imageRef };
  }

  async pullImageSync(ref, log) {
    const args = ['pull', ref];
    const code = await new Promise((resolve) => {
      const child = spawn('docker', args, { env: process.env, windowsHide: true });
      child.stdout.on('data', (d) => log?.(d.toString()));
      child.stderr.on('data', (d) => log?.(d.toString()));
      child.on('error', (e) => { log?.(e.message); resolve(-1); });
      child.on('close', (c) => resolve(c ?? -1));
    });
    if (code !== 0) throw new Error(`拉取镜像失败: ${ref}`);
  }

  _createOptionsFromSpec(spec) {
    const name = String(spec.container_name || spec.name || '').trim();
    if (!name) throw new Error('容器名称不能为空');
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/.test(name)) throw new Error('容器名称只能包含字母、数字、下划线、点和连字符');
    const image = String(spec.image_name || spec.image || '').trim();
    if (!image) throw new Error('镜像名称不能为空');
    const ports = {};
    const exposed = {};
    for (const p of spec.ports || []) {
      const hp = String(p.host_port ?? p.hostPort ?? '').trim();
      const cp = String(p.container_port ?? p.containerPort ?? '').trim();
      if (!cp) continue;
      const proto = String(p.protocol || 'tcp').toLowerCase();
      const key = `${cp}/${proto}`;
      exposed[key] = {};
      if (hp) ports[key] = [{ HostIp: p.host_ip || p.hostIp || '0.0.0.0', HostPort: hp }];
    }
    const binds = [];
    for (const v of spec.volumes || []) {
      const src = v.host_path ?? v.hostPath ?? v.source ?? '';
      const dst = v.container_path ?? v.containerPath ?? v.destination ?? '';
      if (!src || !dst) continue;
      const mode = ['只读', 'ro', 'readonly'].includes(v.permission) || v.read_only || v.readOnly ? 'ro' : 'rw';
      binds.push(`${src}:${dst}:${mode}`);
    }
    const env = [];
    for (const e of spec.environment || spec.env || []) {
      if (typeof e === 'string') env.push(e);
      else if (e && e.key) env.push(`${e.key}=${e.value ?? ''}`);
    }
    const res = spec.resource_limit || spec.resources || {};
    const memMb = Number(res.memory_limit ?? res.memory ?? spec.memory_limit ?? 0);
    const memory = memMb > 0 ? Math.round(memMb * 1024 * 1024) : 0;
    const cpuWeight = Number(res.cpu_weight ?? spec.cpu_weight ?? 0);
    const restartName = spec.auto_start === false ? (spec.restart_policy || 'no') : (spec.restart_policy || 'always');
    const hostConfig = {
      PortBindings: ports,
      Binds: binds,
      RestartPolicy: { Name: restartName === 'false' ? 'no' : restartName },
      Privileged: !!(spec.privileged),
      NetworkMode: (spec.networks && spec.networks[0]) || spec.network || 'bridge',
      Memory: memory,
      CpuShares: cpuWeight > 0 ? cpuWeight : 0,
    };
    if (memory > 0) hostConfig.MemorySwap = -1;
    const options = {
      name,
      Image: image,
      Env: env,
      HostConfig: hostConfig,
    };
    if (Object.keys(exposed).length) options.ExposedPorts = exposed;
    if (spec.command) options.Cmd = tokenizeShell(String(spec.command));
    if (spec.working_dir) options.WorkingDir = String(spec.working_dir);
    if (spec.hostname) options.Hostname = String(spec.hostname);
    if (spec.user) options.User = String(spec.user);
    const labels = {};
    if (spec.compose_project) labels['com.dockwer.project'] = String(spec.compose_project);
    if (Object.keys(labels).length) options.Labels = labels;
    return { name, image, options };
  }

  async createContainerFromSpec(spec) {
    const { name, image, options } = this._createOptionsFromSpec(spec);
    try {
      await this.docker.getImage(image).inspect();
    } catch {
      await this.pullImageSync(image, (line) => this.store.log('INFO', `[pull ${image}] ${line.trim()}`));
    }
    let container;
    try { container = await this.docker.createContainer(options); } catch (e) { throw dockerError(e); }
    try { await container.start(); } catch (e) {
      try { await container.remove({ force: true }); } catch {}
      throw dockerError(e);
    }
    this.inspectCache.delete(container.id);
    this.emit('changed');
    await this.syncStore();
    const card = this.store.state.containers.find((c) => c.id === shortId(container.id) || c.name === name);
    if (card) {
      if (spec.group_id !== undefined) this.store.applyMetadata(card, { group_id: spec.group_id });
      if (spec.title) card.title = spec.title;
      this.store.save();
    }
    return card || { id: shortId(container.id), name, image };
  }

  _buildRecreateOptions(inspect, changes = {}, newImage, targetName) {
    const cfg = inspect.Config || {};
    const hc = inspect.HostConfig || {};
    const hostConfig = pickHostConfig(hc);
    const env = changes.env !== undefined ? changes.env : (cfg.Env || []);
    const binds = changes.binds !== undefined ? changes.binds : (hc.Binds || []);
    const portBindings = changes.portBindings !== undefined ? changes.portBindings : (hc.PortBindings || {});
    const networkMode = changes.networkMode || hc.NetworkMode || 'bridge';
    hostConfig.Env = env;
    hostConfig.Binds = binds;
    hostConfig.PortBindings = portBindings;
    hostConfig.NetworkMode = networkMode;
    if (changes.restartPolicy) hostConfig.RestartPolicy = changes.restartPolicy;
    if (changes.privileged !== undefined) hostConfig.Privileged = !!changes.privileged;
    if (changes.memory !== undefined) {
      hostConfig.Memory = changes.memory;
      hostConfig.MemorySwap = changes.memory > 0 ? -1 : 0;
    } else if (hostConfig.Memory > 0) hostConfig.MemorySwap = -1;
    if (changes.cpuShares !== undefined) hostConfig.CpuShares = changes.cpuShares;
    if (changes.nanoCpus !== undefined) hostConfig.NanoCpus = changes.nanoCpus;
    const exposed = {};
    for (const key of Object.keys(portBindings || {})) exposed[key] = {};
    const options = {
      name: targetName,
      Image: newImage || cfg.Image,
      Cmd: changes.cmd !== undefined ? changes.cmd : cfg.Cmd,
      Entrypoint: cfg.Entrypoint,
      Env: env,
      HostConfig: hostConfig,
      WorkingDir: cfg.WorkingDir || '',
      User: cfg.User || '',
      Hostname: cfg.Hostname || '',
      Domainname: cfg.Domainname || '',
      Tty: !!cfg.Tty,
      OpenStdin: !!cfg.OpenStdin,
      AttachStdin: !!cfg.AttachStdin,
      AttachStdout: cfg.AttachStdout !== undefined ? !!cfg.AttachStdout : true,
      AttachStderr: cfg.AttachStderr !== undefined ? !!cfg.AttachStderr : true,
      StopSignal: cfg.StopSignal || undefined,
      StopTimeout: cfg.StopTimeout ?? undefined,
      Labels: cfg.Labels || {},
      ExposedPorts: Object.keys(exposed).length ? exposed : (cfg.ExposedPorts || {}),
    };
    if (cfg.Healthcheck) options.Healthcheck = cfg.Healthcheck;
    if (cfg.Volumes) options.Volumes = cfg.Volumes;
    for (const k of Object.keys(options)) if (options[k] === undefined) delete options[k];
    return options;
  }

  async _recreate(resolved, changes = {}, { newImage, targetName, keepOld = false } = {}) {
    const { container: oldContainer, inspect, name: oldName } = resolved;
    const target = targetName || oldName;
    const wasRunning = !!inspect.State?.Running;
    const options = this._buildRecreateOptions(inspect, changes, newImage, target);
    const stamp = Date.now().toString(36).slice(-6);
    const backupName = `${oldName}-dw-old-${stamp}`.slice(0, 63);
    if (wasRunning) {
      try { await oldContainer.stop({ t: 10 }); } catch (e) { throw dockerError(e); }
    }
    try { await oldContainer.rename({ name: backupName }); } catch (e) { throw dockerError(e); }
    let created = null;
    try {
      created = await this.docker.createContainer(options);
      if (wasRunning) await created.start();
      if (!keepOld) {
        try { await oldContainer.remove({ force: true }); } catch {}
      }
      this.inspectCache.delete(inspect.Id);
      this.emit('changed');
      return { container: created, id: shortId(created.id), name: target, wasRunning };
    } catch (err) {
      if (created) { try { await created.remove({ force: true }); } catch {} }
      try {
        await oldContainer.rename({ name: oldName });
        if (wasRunning) await oldContainer.start();
      } catch {}
      throw dockerError(err);
    }
  }

  _portsToBindings(ports = []) {
    const out = {};
    for (const p of ports) {
      if (!p) continue;
      const hp = String(p.host_port ?? p.hostPort ?? '').trim();
      const cp = String(p.container_port ?? p.containerPort ?? '').trim();
      if (!cp) continue;
      const key = `${cp}/${String(p.protocol || 'tcp').toLowerCase()}`;
      out[key] = hp ? [{ HostIp: p.host_ip || p.hostIp || '0.0.0.0', HostPort: hp }] : [];
    }
    return out;
  }

  _volumesToBinds(volumes = []) {
    const out = [];
    for (const v of volumes) {
      const src = v.host_path ?? v.hostPath ?? v.source ?? '';
      const dst = v.container_path ?? v.containerPath ?? v.destination ?? '';
      if (!src || !dst) continue;
      const ro = ['只读', 'ro', 'readonly'].includes(v.permission) || v.read_only || v.readOnly;
      out.push(`${src}:${dst}:${ro ? 'ro' : 'rw'}`);
    }
    return out;
  }

  _envInputToArray(input) {
    const out = [];
    for (const e of input || []) {
      if (typeof e === 'string') out.push(e);
      else if (e && (e.key || e.name)) out.push(`${e.key ?? e.name}=${e.value ?? ''}`);
    }
    return out;
  }

  async updateContainerSettings(idOrName, body = {}) {
    const resolved = await this.resolveContainer(idOrName);
    const b = body || {};
    const oldName = resolved.name;
    const oldCard = (this.store.state.containers || []).find((c) => c.id === resolved.shortId || c.id === shortId(resolved.id) || c.name === oldName);
    const savedMeta = {};
    if (oldCard) {
      for (const k of ['title', 'access_url', 'internal_url', 'show_on_homepage', 'priority', 'icon_url', 'group_id', 'group_name', 'open_in_new_tab', 'has_update']) {
        savedMeta[k] = oldCard[k];
      }
    }
    const newName = b.container_name !== undefined ? String(b.container_name).trim() : (b.new_name !== undefined ? String(b.new_name).trim() : oldName);
    if (newName && !/^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/.test(newName)) throw Object.assign(new Error('容器名称格式不正确'), { statusCode: 400 });
    if (newName && newName !== oldName) {
      const existing = (await this.docker.listContainers({ all: true })).find((c) => containerName(c) === newName);
      if (existing) throw Object.assign(new Error('容器名称已存在'), { statusCode: 409 });
    }
    const runtimeKeys = ['container_name', 'auto_start', 'restart_policy', 'resource_limit', 'ports', 'volumes', 'environment', 'privileged', 'networks', 'network', 'command'];
    const runtimeChange = runtimeKeys.some((k) => b[k] !== undefined);
    if (runtimeChange) {
      const changes = {};
      if (b.auto_start !== undefined) changes.restartPolicy = { Name: b.auto_start ? 'always' : 'no' };
      if (b.restart_policy !== undefined) changes.restartPolicy = { Name: String(b.restart_policy) };
      if (b.resource_limit && typeof b.resource_limit === 'object') {
        const r = b.resource_limit;
        if (r.memory_limit !== undefined) {
          const mb = Number(r.memory_limit) || 0;
          changes.memory = mb > 0 ? Math.round(mb * 1024 * 1024) : 0;
        }
        if (r.cpu_weight !== undefined) changes.cpuShares = Number(r.cpu_weight) || 0;
        if (r.cpu_limit !== undefined) changes.nanoCpus = Math.round(Number(r.cpu_limit) * 1e9) || 0;
      }
      if (Array.isArray(b.ports)) changes.portBindings = this._portsToBindings(b.ports);
      if (Array.isArray(b.volumes)) changes.binds = this._volumesToBinds(b.volumes);
      if (Array.isArray(b.environment)) changes.env = this._envInputToArray(b.environment);
      if (b.privileged !== undefined) changes.privileged = !!b.privileged;
      if (Array.isArray(b.networks) && b.networks.length) changes.networkMode = String(b.networks[0]);
      else if (b.network) changes.networkMode = String(b.network);
      if (b.command !== undefined) {
        const cmd = String(b.command || '').trim();
        changes.cmd = cmd ? tokenizeShell(cmd) : null;
      }
      const recreated = await this._recreate(resolved, changes, { targetName: newName || oldName });
      await this.syncStore();
      const card = this.store.state.containers.find((c) => c.id === recreated.id || c.name === newName);
      if (card) {
        for (const [k, v] of Object.entries(savedMeta)) if (v !== undefined) card[k] = v;
        const prevGroup = card.group_id;
        this.store.applyMetadata(card, b);
        if (b.group_id !== undefined && Number(prevGroup) !== Number(card.group_id)) card.priority = 1;
        if (newName && newName !== oldName && card.title === oldName) card.title = newName;
      }
      if (newName && newName !== oldName) {
        for (const p of this.store.state.pinnedContainers || []) if (p.title === oldName) p.title = newName;
      }
      this.store.save();
      return { new_id: recreated.id, new_name: newName };
    }
    await this.syncStore();
    const card = this.store.state.containers.find((c) => c.id === resolved.shortId || c.id === shortId(resolved.id) || c.name === oldName);
    if (card) {
      const prevGroup = card.group_id;
      this.store.applyMetadata(card, b);
      if (b.group_id !== undefined && Number(prevGroup) !== Number(card.group_id)) card.priority = 1;
      if (newName && newName !== oldName) card.title = card.title === oldName ? newName : card.title;
    }
    if (newName && newName !== oldName) {
      try { await resolved.container.rename({ name: newName }); } catch (e) { throw dockerError(e); }
      for (const p of this.store.state.pinnedContainers || []) if (p.title === oldName) p.title = newName;
    }
    this.store.log('INFO', `容器 ${newName || oldName} 配置已更新`);
    this.store.save();
    this.emit('changed');
    return { new_id: shortId(resolved.id), new_name: newName || oldName };
  }

  async startContainerUpdateTask(idOrName, body = {}) {
    const resolved = await this.resolveContainer(idOrName);
    const targetImage = String(body.target_image || resolved.inspect.Config?.Image || '').trim();
    if (!targetImage) throw Object.assign(new Error('缺少目标镜像'), { statusCode: 400 });
    const pullImage = body.pull_image !== false;
    const keepOld = body.remove_old === false;
    const task = this.tasks.create('container_update', { containerId: resolved.shortId });
    (async () => {
      try {
        if (pullImage) {
          this.tasks.log(task.id, `开始拉取镜像: ${targetImage}`);
          const r = await this.tasks.spawn(task.id, 'docker', ['pull', targetImage]);
          if (r.code !== 0) { this.tasks.finish(task.id, 'failed', r.error?.message || '拉取镜像失败'); return; }
        }
        this.tasks.progress(task.id, 65, '正在重建容器...');
        this.tasks.log(task.id, `更新容器 ${resolved.name}: ${resolved.inspect.Config?.Image} -> ${targetImage}`);
        await this._recreate(resolved, {}, { newImage: targetImage, keepOld });
        this.tasks.log(task.id, '容器更新完成');
        this.tasks.finish(task.id, 'completed', null, '容器更新完成');
      } catch (err) {
        this.tasks.finish(task.id, 'failed', dockerError(err).message);
      }
    })();
    return task;
  }

  toCompose(inspect) {
    const cfg = inspect.Config || {};
    const hc = inspect.HostConfig || {};
    const name = String(inspect.Name || '').replace(/^\//, '') || shortId(inspect.Id);
    const serviceName = name.replace(/[^a-zA-Z0-9_.-]/g, '_').replace(/^[^a-zA-Z0-9]+/, '') || 'service';
    const env = {};
    for (const item of cfg.Env || []) {
      const i = item.indexOf('=');
      if (i > 0) env[item.slice(0, i)] = item.slice(i + 1);
    }
    const sortedEnv = {};
    for (const k of Object.keys(env).sort()) sortedEnv[k] = env[k];
    const ports = [];
    for (const [containerPort, bindings] of Object.entries(hc.PortBindings || {})) {
      for (const b of bindings || []) {
        if (b.HostPort) ports.push(`${b.HostIp && b.HostIp !== '0.0.0.0' && b.HostIp !== '::' ? b.HostIp + ':' : ''}${b.HostPort}:${containerPort}`);
      }
    }
    const service = { image: cfg.Image || '', container_name: name };
    if (cfg.Entrypoint?.length) service.entrypoint = cfg.Entrypoint;
    if (cfg.Cmd?.length) service.command = cfg.Cmd;
    if (Object.keys(sortedEnv).length) service.environment = sortedEnv;
    if (ports.length) service.ports = ports;
    if (hc.Binds?.length) service.volumes = [...hc.Binds];
    service.restart = hc.RestartPolicy?.Name || 'no';
    const content = yaml.dump({ services: { [serviceName]: service } }, { lineWidth: -1, noRefs: true, quotingType: '"' });
    return { compose_content: content, container_id: shortId(inspect.Id), name };
  }

  async startDockerRunTask(command) {
    const original = String(command || '').trim();
    if (!original) throw Object.assign(new Error('请输入 Docker Run 命令'), { statusCode: 400 });
    let tokens = tokenizeShell(original);
    if (tokens[0] === 'docker') tokens.shift();
    if (tokens[0] === 'container') tokens.shift();
    if (tokens[0] !== 'run') throw Object.assign(new Error('命令格式不正确，应以 "docker run" 开头'), { statusCode: 400 });
    tokens.shift();
    const args = tokens.filter((t) => !['-it', '-ti', '-i', '-t', '--interactive', '--tty'].includes(t));
    if (!args.some((t) => t === '-d' || t === '--detach' || t.startsWith('--detach='))) args.unshift('-d');
    if (!args.some((t) => !t.startsWith('-'))) throw Object.assign(new Error('未找到镜像名称'), { statusCode: 400 });
    const task = this.tasks.create('docker_run_create', { command: original });
    (async () => {
      try {
        this.tasks.log(task.id, '任务开始执行...');
        this.tasks.log(task.id, `开始执行命令: ${original}`);
        this.tasks.progress(task.id, 10, '正在执行命令...');
        const r = await this.tasks.spawn(task.id, 'docker', ['run', ...args]);
        if (r.code === 0) {
          this.tasks.log(task.id, '任务执行完成');
          await this.syncStore().catch(() => {});
          this.emit('changed');
          this.tasks.finish(task.id, 'completed', null, '命令执行完成');
        } else {
          this.tasks.finish(task.id, 'failed', r.error?.message || '命令执行失败');
        }
      } catch (e) { this.tasks.finish(task.id, 'failed', e.message); }
    })();
    return task;
  }

  // ------------------------------------------------------------------ images
  async listImages() {
    const [images, containers] = await Promise.all([
      this.docker.listImages({ all: false }).catch((e) => { throw dockerError(e); }),
      this.docker.listContainers({ all: true }).catch(() => []),
    ]);
    const used = new Set(containers.map((c) => c.ImageID));
    return images.map((im) => {
      const tags = (im.RepoTags || []).filter((t) => t && t !== '<none>:<none>');
      const primary = tags[0] || '<none>:<none>';
      const { name, tag } = imageParts(primary);
      return {
        id: shortId(im.Id),
        full_id: im.Id,
        name, tag, tags,
        size: im.Size || 0,
        in_use: used.has(im.Id),
        created: new Date((im.Created || 0) * 1000).toISOString().replace('T', ' ').slice(0, 19),
        size_format: humanBytes(im.Size || 0),
      };
    }).sort((a, b) => String(b.created).localeCompare(String(a.created)));
  }

  async startImagePullTask(ref) {
    const imageRef = String(ref || '').trim();
    if (!imageRef) throw Object.assign(new Error('请输入镜像名称'), { statusCode: 400 });
    const task = this.tasks.create('image_pull', { imageRef });
    (async () => {
      try {
        this.tasks.log(task.id, '任务开始执行...');
        this.tasks.log(task.id, `开始拉取镜像: ${imageRef}`);
        this.tasks.progress(task.id, 10, '正在连接 Docker Registry...');
        const r = await this.tasks.spawn(task.id, 'docker', ['pull', imageRef]);
        if (r.code === 0) {
          this.tasks.log(task.id, '镜像拉取成功');
          this.tasks.log(task.id, '任务执行完成');
          this.emit('changed');
          this.tasks.finish(task.id, 'completed', null, '镜像拉取完成');
        } else {
          this.tasks.finish(task.id, 'failed', r.error?.message || '镜像拉取失败');
        }
      } catch (e) { this.tasks.finish(task.id, 'failed', e.message); }
    })();
    return task;
  }

  async removeImage(id, force = false) {
    try {
      const res = await this.docker.getImage(id).remove({ force });
      return { ok: true, res };
    } catch (e) {
      const err = dockerError(e);
      if (e?.statusCode === 409 && !force) {
        return { ok: false, inUse: true, message: '镜像正在被容器使用，无法删除。如需强制删除，请勾选强制删除选项。' };
      }
      throw err;
    }
  }

  async pruneImages(all = true) {
    const filters = all ? { dangling: ['false'] } : {};
    let res;
    try {
      res = await this.docker.pruneImages({ filters: JSON.stringify(filters) });
    } catch {
      res = await this.docker.pruneImages({ filters });
    }
    const deleted = res.ImagesDeleted || [];
    const reclaimed = res.SpaceReclaimed || 0;
    return { ImagesDeleted: deleted, deleted_count: deleted.length, space_reclaimed: reclaimed };
  }

  // ------------------------------------------------------------------ networks
  _networkShape(n) {
    const ipam = n.IPAM?.Config?.[0] || {};
    const containers = Object.values(n.Containers || {}).map((c) => c.Id || c.Name).filter(Boolean);
    return {
      id: n.Id,
      name: n.Name,
      driver: n.Driver,
      scope: n.Scope || 'local',
      subnet: ipam.Subnet || '-',
      gateway: ipam.Gateway || '-',
      ipv6: !!n.EnableIPv6,
      internal: !!n.Internal,
      containers_count: containers.length,
      containers,
      labels: n.Labels || {},
      created: n.Created || ZERO_TIME,
      options: n.Options || {},
    };
  }

  async listNetworks() {
    const list = await this.docker.listNetworks().catch((e) => { throw dockerError(e); });
    return Promise.all(list.map(async (n) => {
      let full = n;
      if (!n.Created) {
        try { full = await this.docker.getNetwork(n.Id).inspect(); } catch {}
      }
      return this._networkShape({ ...n, ...full });
    }));
  }

  async inspectNetwork(idOrName) {
    try { return this._networkShape(await this.docker.getNetwork(idOrName).inspect()); }
    catch (e) { throw dockerError(e); }
  }

  async createNetwork(b = {}) {
    const name = String(b.name || '').trim();
    if (!name) throw Object.assign(new Error('请输入网络名称'), { statusCode: 400 });
    const opts = {
      Name: name,
      Driver: b.driver || 'bridge',
      CheckDuplicate: true,
      Internal: !!b.internal,
      Attachable: b.attachable !== false,
      Labels: b.labels || {},
      Options: b.options || {},
    };
    if (b.ipv6) opts.EnableIPv6 = true;
    if (b.subnet || b.gateway) {
      const cfg = {};
      if (b.subnet) cfg.Subnet = String(b.subnet);
      if (b.gateway) cfg.Gateway = String(b.gateway);
      opts.IPAM = { Driver: 'default', Config: [cfg] };
    }
    try {
      const res = await this.docker.createNetwork(opts);
      return { id: res.id || res.Id };
    } catch (e) { throw dockerError(e); }
  }

  async removeNetwork(idOrName) {
    const net = await this.inspectNetwork(idOrName);
    if (['bridge', 'host', 'none'].includes(net.name)) throw Object.assign(new Error(`不能删除 Docker 内置网络 ${net.name}`), { statusCode: 400 });
    try { await this.docker.getNetwork(net.id).remove(); } catch (e) { throw dockerError(e); }
    return net;
  }

  // ------------------------------------------------------------------ volumes
  async _volumeContainers() {
    const containers = await this.docker.listContainers({ all: true }).catch(() => []);
    const map = new Map();
    await Promise.all(containers.map(async (c) => {
      try {
        const inspect = await this.docker.getContainer(c.Id).inspect();
        for (const m of inspect.Mounts || []) {
          if (m.Type !== 'volume' || !m.Name) continue;
          if (!map.has(m.Name)) map.set(m.Name, []);
          map.get(m.Name).push({ id: c.Id, name: containerName(c) });
        }
      } catch {}
    }));
    return map;
  }

  async listVolumes() {
    const [res, cMap] = await Promise.all([
      this.docker.listVolumes().catch((e) => { throw dockerError(e); }),
      this._volumeContainers(),
    ]);
    return (res.Volumes || []).map((v) => ({
      id: v.Name, name: v.Name, driver: v.Driver, mountpoint: v.Mountpoint,
      created: v.CreatedAt || ZERO_TIME, labels: v.Labels ?? null, options: v.Options ?? null,
      scope: v.Scope || 'local', size: 0, containers: cMap.get(v.Name) || [],
    }));
  }

  async inspectVolume(name) {
    try {
      const [v, cMap] = await Promise.all([this.docker.getVolume(name).inspect(), this._volumeContainers()]);
      return {
        id: v.Name, name: v.Name, driver: v.Driver, mountpoint: v.Mountpoint,
        created: v.CreatedAt || ZERO_TIME, labels: v.Labels ?? null, options: v.Options ?? null,
        scope: v.Scope || 'local', containers: cMap.get(v.Name) || [],
      };
    } catch (e) { throw dockerError(e); }
  }

  async createVolume(b = {}) {
    const name = String(b.name || '').trim();
    if (!name) throw Object.assign(new Error('请输入卷名称'), { statusCode: 400 });
    try {
      const res = await this.docker.createVolume({
        name, driver: b.driver || 'local',
        driverOpts: b.options || b.driverOpts || undefined,
        labels: b.labels || undefined,
      });
      return { id: res.Name, name: res.Name, driver: res.Driver, mountpoint: res.Mountpoint };
    } catch (e) { throw dockerError(e); }
  }

  async removeVolume(name, force = false) {
    try { await this.docker.getVolume(name).remove({ force }); }
    catch (e) { throw dockerError(e); }
    return name;
  }

  async pruneVolumes() {
    let deleted = [];
    let reclaimed = 0;
    try {
      // `all` removes every unused volume, including named ones, which is what
      // the NAS cleanup action promises. Older daemons may reject the filter;
      // the explicit unused sweep below still removes named unused volumes.
      const res = await this.docker.pruneVolumes({ filters: JSON.stringify({ all: ['true'] }) }).catch(() => null);
      if (res) {
        deleted = res.VolumesDeleted || [];
        reclaimed = res.SpaceReclaimed || 0;
      }
    } catch {}
    try {
      const [vols, cMap] = await Promise.all([this.docker.listVolumes(), this._volumeContainers()]);
      for (const v of vols.Volumes || []) {
        if (cMap.has(v.Name)) continue;
        if (deleted.includes(v.Name)) continue;
        try {
          await this.docker.getVolume(v.Name).remove();
          deleted.push(v.Name);
        } catch {}
      }
    } catch (e) { if (!deleted.length) throw dockerError(e); }
    return { space_reclaimed: reclaimed, volumes_deleted: deleted.length, VolumesDeleted: deleted };
  }

  // ------------------------------------------------------------------ compose
  _projectFile(dir, preferred) {
    const names = [preferred, 'compose.yaml', 'compose.yml', 'docker-compose.yml', 'docker-compose.yaml'];
    for (const n of [...new Set(names)]) {
      const f = path.join(dir, n);
      if (fs.existsSync(f)) return f;
    }
    return null;
  }

  _projectYaml(file) {
    try {
      const doc = yaml.load(fs.readFileSync(file, 'utf8'));
      return { doc: doc && typeof doc === 'object' ? doc : {}, raw: fs.readFileSync(file, 'utf8') };
    } catch (e) {
      return { doc: {}, raw: fs.existsSync(file) ? fs.readFileSync(file, 'utf8') : '', parseError: e.message };
    }
  }

  _projectContainers(name) {
    return (this.store.state.containers || []).filter((c) => c.compose_project === name);
  }

  _projectStatus(cards) {
    if (cards.some((c) => c.status === 'running')) return '已启动';
    return cards.length ? '已退出' : '未启动';
  }

  _iconFor(name) {
    const icons = this.store.state.composeIcons || {};
    const info = icons[name];
    if (!info) return null;
    if (info.icon_type === 'remote') return info.icon_value || null;
    if (info.icon_type === 'local') return info.icon_value ? path.basename(info.icon_value) : null;
    return null;
  }

  _composeProjectInfo(name, dir, file, cards) {
    const stFile = fs.statSync(file);
    const stDir = fs.statSync(dir);
    const { doc } = this._projectYaml(file);
    const services = Object.keys(doc?.services || {});
    const started = cards.map((c) => c.started_at).filter((t) => t && t !== ZERO_TIME).sort().pop() || undefined;
    const finished = cards.map((c) => c.finished_at).filter((t) => t && t !== ZERO_TIME).sort().pop() || undefined;
    const info = {
      name,
      path: dir,
      compose_file: file,
      status: this._projectStatus(cards),
      services,
      created: Math.floor((stDir.birthtimeMs || stFile.birthtimeMs || stDir.mtimeMs) / 1000),
      updated: Math.floor(stFile.mtimeMs / 1000),
    };
    if (started) info.started_at = started;
    if (finished) info.finished_at = finished;
    const icon = this._iconFor(name);
    if (icon) info.icon_url = icon;
    return info;
  }

  async refreshComposeContainers() {
    try { await this.syncStore(); } catch {}
  }

  async findComposeProject(name) {
    const safe = path.basename(String(name || ''));
    if (safe !== String(name || '') || !safe || safe === '.' || safe === '..') return null;
    const dir = path.join(this.stackRoot, safe);
    if (!fs.existsSync(dir) || !fs.statSync(dir).isDirectory()) return null;
    const file = this._projectFile(dir, this.composeFilename());
    if (!file) return null;
    return { name: safe, dir, file };
  }

  async composeList() {
    await this.refreshComposeContainers();
    const out = [];
    for (const entry of fs.readdirSync(this.stackRoot, { withFileTypes: true })) {
      if (!entry.isDirectory() || entry.name.startsWith('.')) continue;
      const dir = path.join(this.stackRoot, entry.name);
      const file = this._projectFile(dir, this.composeFilename());
      if (!file) continue;
      out.push(this._composeProjectInfo(entry.name, dir, file, this._projectContainers(entry.name)));
    }
    out.sort((a, b) => (b.created || 0) - (a.created || 0) || a.name.localeCompare(b.name));
    return out;
  }

  async composeDetail(name) {
    const p = await this.findComposeProject(name);
    if (!p) throw Object.assign(new Error('项目不存在'), { statusCode: 404 });
    const { doc, raw } = this._projectYaml(p.file);
    const envFile = path.join(p.dir, '.env');
    return {
      name: p.name,
      path: p.dir,
      config: raw,
      services: Object.keys(doc?.services || {}),
      compose_file: p.file,
      env_content: fs.existsSync(envFile) ? fs.readFileSync(envFile, 'utf8') : '',
      icon_url: this._iconFor(p.name),
    };
  }

  async createComposeProject(b = {}) {
    const name = String(b.name || '').trim();
    if (!/^[a-z0-9][a-z0-9_-]{0,63}[a-z0-9]$|^[a-z0-9]$/.test(name)) throw Object.assign(new Error('项目名称只能包含小写字母、数字、连字符和下划线，且以字母或数字开头结尾'), { statusCode: 400 });
    const dir = path.join(this.stackRoot, name);
    if (fs.existsSync(dir)) throw Object.assign(new Error('项目名称已存在'), { statusCode: 409 });
    let content = String(b.content || '').trim();
    const defaulted = !content;
    if (!content) {
      content = `services:\n  ${name}:\n    image: nginx:1.27-alpine\n    container_name: ${name}\n    restart: unless-stopped\n    ports:\n      - "8088:80"\n`;
    }
    try { yaml.load(content); } catch (e) { throw Object.assign(new Error(`YAML 格式错误: ${e.message}`), { statusCode: 400 }); }
    let envContent = '';
    if (b.environment && typeof b.environment === 'object' && !Array.isArray(b.environment)) {
      envContent = Object.entries(b.environment).map(([k, v]) => `${k}=${v ?? ''}`).join('\n');
      if (envContent) envContent += '\n';
    } else if (typeof b.env_content === 'string') envContent = b.env_content;
    fs.mkdirSync(dir, { recursive: true });
    const file = path.join(dir, this.composeFilename());
    const envFile = path.join(dir, '.env');
    fs.writeFileSync(file, content.endsWith('\n') ? content : content + '\n', 'utf8');
    fs.writeFileSync(envFile, envContent, 'utf8');
    return {
      name, path: dir, compose_file: file, env_file: envFile,
      folder_name: name, name_from_yaml: false, defaulted,
    };
  }

  async updateComposeConfig(name, b = {}) {
    const p = await this.findComposeProject(name);
    if (!p) throw Object.assign(new Error('项目不存在'), { statusCode: 404 });
    const content = String(b.content ?? '');
    try { yaml.load(content); } catch (e) { throw Object.assign(new Error(`YAML 格式错误: ${e.message}`), { statusCode: 400 }); }
    const oldContent = fs.readFileSync(p.file, 'utf8');
    let nameChanged = false;
    let newName = p.name;
    let newDir = p.dir;
    let newFile = p.file;
    if (b.name && String(b.name).trim() && String(b.name).trim() !== p.name) {
      newName = String(b.name).trim();
      if (!/^[a-z0-9][a-z0-9_-]{0,63}[a-z0-9]$|^[a-z0-9]$/.test(newName)) throw Object.assign(new Error('项目名称格式不正确'), { statusCode: 400 });
      newDir = path.join(this.stackRoot, newName);
      if (fs.existsSync(newDir)) throw Object.assign(new Error('目标项目名称已存在'), { statusCode: 409 });
      fs.renameSync(p.dir, newDir);
      const preferred = this.composeFilename();
      const existingName = path.basename(p.file);
      newFile = path.join(newDir, existingName === preferred ? preferred : existingName);
      nameChanged = true;
      if (this.store.state.composeIcons?.[p.name]) {
        this.store.state.composeIcons[newName] = this.store.state.composeIcons[p.name];
        delete this.store.state.composeIcons[p.name];
      }
      for (const pin of this.store.state.pinnedCompose || []) if (pin.title === p.name) pin.title = newName;
    }
    fs.writeFileSync(newFile, content.endsWith('\n') ? content : content + '\n', 'utf8');
    this.store.save();
    return { name_changed: nameChanged, name: newName, path: newFile, should_rebuild: oldContent !== content };
  }

  async updateComposeEnv(name, envContent) {
    const p = await this.findComposeProject(name);
    if (!p) throw Object.assign(new Error('项目不存在'), { statusCode: 404 });
    const envFile = path.join(p.dir, '.env');
    fs.writeFileSync(envFile, String(envContent ?? ''), 'utf8');
    return { path: envFile };
  }

  composePublicEnvPath() { return path.join(this.stackRoot, 'public.env'); }
  getPublicEnv() {
    try { return fs.readFileSync(this.composePublicEnvPath(), 'utf8'); } catch { return ''; }
  }
  setPublicEnv(content) {
    fs.mkdirSync(this.stackRoot, { recursive: true });
    fs.writeFileSync(this.composePublicEnvPath(), String(content ?? ''), 'utf8');
  }

  parseEnv(content = '') {
    const out = {};
    for (const raw of String(content).split(/\r?\n/)) {
      const line = raw.trim();
      if (!line || line.startsWith('#')) continue;
      const i = line.indexOf('=');
      if (i <= 0) continue;
      let key = line.slice(0, i).trim().replace(/^export\s+/, '');
      let val = line.slice(i + 1).trim();
      if ((val.startsWith('"') && val.endsWith('"')) || (val.startsWith("'") && val.endsWith("'"))) val = val.slice(1, -1);
      out[key] = val;
    }
    return out;
  }

  async composeEnvVariables(name) {
    const d = await this.composeDetail(name);
    return { ...this.parseEnv(this.getPublicEnv()), ...this.parseEnv(d.env_content) };
  }

  _envReplacementsFor(content, env) {
    let next = String(content || '');
    const replacements = [];
    for (const [key, value] of Object.entries(env)) {
      if (!value || String(value).length < 1) continue;
      let count = 0;
      const escKey = key.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      const escVal = String(value).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      // list form: - KEY=value (whole assignment only)
      const listRe = new RegExp(`(^[ \\t]*-[ \\t]*["']?)${escKey}=${escVal}(["']?[ \\t]*)$`, 'gm');
      next = next.replace(listRe, (m, pre, post) => { count++; return `${pre}${key}=\${${key}}${post}`; });
      // map form: KEY: value (whole value)
      const mapRe = new RegExp(`(^[ \\t]+${escKey}[ \\t]*:[ \\t]*)["']?${escVal}["']?([ \\t]*)$`, 'gm');
      next = next.replace(mapRe, (m, pre, post) => { count++; return `${pre}"\${${key}}"${post}`; });
      if (count) replacements.push({ env_key: key, env_value: String(value), old_value: String(value), new_value: `\${${key}}`, count });
    }
    return { content: next, replacements };
  }

  async envReplacePreview(names = []) {
    const out = [];
    for (const name of names) {
      const p = await this.findComposeProject(name);
      if (!p) continue;
      const raw = fs.readFileSync(p.file, 'utf8');
      const env = { ...this.parseEnv(this.getPublicEnv()), ...this.parseEnv(path.join(p.dir, '.env') && (fs.existsSync(path.join(p.dir, '.env')) ? fs.readFileSync(path.join(p.dir, '.env'), 'utf8') : '')) };
      const { content, replacements } = this._envReplacementsFor(raw, env);
      if (replacements.length) out.push({ project_name: p.name, original_content: raw, preview_content: content, replacements });
    }
    return out;
  }

  async envReplaceExecute(names = []) {
    const preview = await this.envReplacePreview(names);
    let projects = 0, total = 0;
    for (const item of preview) {
      const p = await this.findComposeProject(item.project_name);
      if (!p) continue;
      fs.writeFileSync(p.file, item.preview_content, 'utf8');
      projects++;
      total += item.replacements.reduce((a, r) => a + r.count, 0);
    }
    return { projects, replacements: total };
  }

  async setComposeIcon(name, body = {}) {
    const p = await this.findComposeProject(name);
    if (!p) throw Object.assign(new Error('项目不存在'), { statusCode: 404 });
    this.store.state.composeIcons ||= {};
    const type = body.icon_type ?? body.type ?? '';
    const value = body.icon_value ?? body.value ?? '';
    if (!type || type === 'none' || !value) delete this.store.state.composeIcons[p.name];
    else this.store.state.composeIcons[p.name] = { icon_type: type, icon_value: String(value) };
    this.store.save();
    return this._iconFor(p.name);
  }

  startComposeTask(name, action, { forceRebuild = false } = {}) {
    const p = this.findComposeProject(name);
    // findComposeProject is async; callers await a promise below.
    return p;
  }

  async enqueueComposeTask(name, action, { forceRebuild = false } = {}) {
    const p = await this.findComposeProject(name);
    if (!p) throw Object.assign(new Error('项目不存在'), { statusCode: 404 });
    const safe = String(name).replace(/[^a-zA-Z0-9_-]/g, '_');
    const type = `compose_${action === 'start' ? 'up' : action === 'stop' ? 'down' : action}`;
    const task = this.tasks.create(type, { project: name });
    (async () => {
      try {
        this.tasks.log(task.id, '任务开始执行...');
        this.tasks.log(task.id, `项目名称: ${name}`);
        this.tasks.log(task.id, `工作目录: ${p.dir}`);
        const dockerArgs = ['compose', '-p', safe, '--project-directory', p.dir, '-f', p.file];
        const run = async (subArgs, label) => {
          this.tasks.log(task.id, `执行命令: docker ${dockerArgs.concat(subArgs).join(' ')}`);
          const r = await this.tasks.spawn(task.id, 'docker', [...dockerArgs, ...subArgs], { cwd: p.dir });
          if (r.code !== 0) throw new Error(r.error?.message || `${label} 失败`);
          return r;
        };
        if (action === 'start') {
          const args = ['up', '-d', '--remove-orphans'];
          if (forceRebuild) args.push('--build');
          else if (this.store.state.settings?.docker_settings?.compose_rebuild_pull_images) args.push('--pull', 'missing');
          await run(args, '启动');
          this.tasks.progress(task.id, 95, '正在启动容器...');
          this.tasks.finish(task.id, 'completed', null, '容器启动成功');
        } else if (action === 'stop') {
          await run(['stop'], '停止');
          this.tasks.finish(task.id, 'completed', null, '容器停止成功');
        } else if (action === 'restart') {
          await run(['restart'], '重启');
          this.tasks.finish(task.id, 'completed', null, '容器重启成功');
        } else if (action === 'update') {
          await run(['pull'], '拉取镜像');
          await run(['up', '-d', '--remove-orphans'], '更新');
          this.tasks.finish(task.id, 'completed', null, '容器更新成功');
        } else if (action === 'down') {
          await run(['down', '--remove-orphans'], '停止');
          this.tasks.finish(task.id, 'completed', null, '项目已停止');
        } else {
          throw new Error(`不支持的操作: ${action}`);
        }
      } catch (e) {
        this.tasks.finish(task.id, 'failed', e.message);
      } finally {
        this.emit('changed');
      }
    })();
    return task;
  }

  async removeComposeProject(name, deleteFolder = false) {
    const p = await this.findComposeProject(name);
    if (!p) throw Object.assign(new Error('项目不存在'), { statusCode: 404 });
    await new Promise((resolve) => {
      const child = spawn('docker', ['compose', '-p', p.name, '--project-directory', p.dir, '-f', p.file, 'down', '--remove-orphans'], { cwd: p.dir, env: process.env, windowsHide: true });
      let out = '';
      child.stdout.on('data', (d) => { out += d.toString(); });
      child.stderr.on('data', (d) => { out += d.toString(); });
      child.on('error', () => resolve({ code: -1, out }));
      child.on('close', (code) => resolve({ code: code ?? -1, out }));
    });
    if (deleteFolder) {
      fs.rmSync(p.dir, { recursive: true, force: true });
      if (this.store.state.composeIcons) delete this.store.state.composeIcons[p.name];
      this.store.state.pinnedCompose = (this.store.state.pinnedCompose || []).filter((x) => x.title !== p.name);
      this.store.save();
    }
    this.emit('changed');
    return p.name;
  }
}
