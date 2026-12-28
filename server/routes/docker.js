import fs from 'node:fs';
import path from 'node:path';
import AdmZip from 'adm-zip';
import { wrap, ok, fail } from '../http.js';
import { sha256, nowISO, sleep, splitEnv, envObjectToContent, uid, humanBytes, safeFilePart } from '../utils.js';
import { writeProjectFiles } from '../seed.js';

function applyContainerAction(c, action) {
  const now = nowISO();
  if (action === 'start') {
    c.status = 'running'; c.started_at = now; c.finished_at = null; c.exit_code = 0; c.health = 'healthy';
  } else if (action === 'stop') {
    c.status = 'exited'; c.finished_at = now; c.health = 'none';
  } else if (action === 'restart') {
    c.status = 'running'; c.started_at = now; c.finished_at = null; c.exit_code = 0; c.health = 'healthy';
  } else if (action === 'pause') {
    c.status = 'paused';
  } else if (action === 'unpause' || action === 'resume') {
    c.status = 'running'; c.started_at ||= now;
  } else if (action === 'kill') {
    c.status = 'exited'; c.exit_code = 137; c.finished_at = now; c.health = 'none';
  } else {
    throw new Error(`不支持的操作: ${action}`);
  }
}

function composeContentForContainer(c) {
  const ports = Object.entries(c.ports || {}).map(([cp, hp]) => `      - "${hp}:${cp.split('/')[0]}"`);
  const volumes = (c.mounts || []).map((m) => `      - "${m.source}:${m.destination}${m.mode === 'ro' ? ':ro' : ''}"`);
  const envs = (c.env || []).map((e) => `      - "${String(e).replaceAll('"', '\\"')}"`);
  const arr = [
    `name: ${c.name}`,
    'services:',
    `  ${c.name}:`,
    `    image: ${c.image}`,
    `    container_name: ${c.name}`,
    `    restart: ${c.restart_policy || 'unless-stopped'}`,
  ];
  if (ports.length) arr.push('    ports:', ...ports);
  if (volumes.length) arr.push('    volumes:', ...volumes);
  if (envs.length) arr.push('    environment:', ...envs);
  if (c.command) arr.push(`    command: ${JSON.stringify(c.command)}`);
  if (c.privileged) arr.push('    privileged: true');
  if (c.networks?.length) arr.push('    networks:', ...c.networks.map((n) => `      - ${n}`));
  return arr.join('\n') + '\n';
}

function parseImageForService(config, service) {
  const lines = String(config || '').split(/\r?\n/);
  let inService = false, baseIndent = 0;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const m = line.match(/^(\s*)([A-Za-z0-9_.-]+)\s*:\s*$/);
    if (m && m[2] === service) { inService = true; baseIndent = m[1].length; continue; }
    if (inService) {
      const indent = line.match(/^\s*/)[0].length;
      if (line.trim() && indent <= baseIndent && !line.trim().startsWith('#')) { inService = false; continue; }
      const im = line.match(/^\s*image\s*:\s*['"]?([^'"#\s]+)['"]?/);
      if (im) return im[1];
      const cn = line.match(/^\s*container_name\s*:\s*['"]?([^'"#\s]+)['"]?/);
      if (cn) return null;
    }
  }
  return null;
}

function createProjectContainer(store, project, service, image) {
  const now = new Date().toISOString();
  const c = {
    id: sha256(`${project.name}/${service}/${Date.now()}/${uid(3)}`),
    name: service, title: service, image: image || 'nginx:1.27-alpine', status: 'exited', exit_code: 0, has_update: false,
    created: now, started_at: null, finished_at: null, ports: {}, group_id: null, group_name: '', priority: 1,
    show_on_homepage: false, open_in_new_tab: true, access_url: '', internal_url: '', icon_url: '', card_type: 'container_card',
    compose_project: project.name, command: '', env: ['TZ=Asia/Shanghai'], mounts: [], networks: ['bridge'],
    privileged: false, cpu_weight: 0, memory_limit_mb: 0, memory_limit: 0, cpu_percent: 0, memory_usage: 0,
    network_rx: 0, network_tx: 0, health: 'none', _metrics: { cpuBase: 0.4, memBase: 20 * 1024 * 1024 },
  };
  store.state.containers.push(c);
  return c;
}

function composeTaskSteps(store, project, action, forceRebuild = false) {
  const names = store.projectContainerNames(project);
  const lines = [];
  if (action === 'start' || action === 'rebuild') {
    lines.push(`[+] Compose ${forceRebuild || action === 'rebuild' ? '重新构建并启动' : '启动'}: ${project.name}`);
    lines.push(`[+] 网络 ${project.name}_default 就绪`);
    for (const n of names) lines.push(` ✔ Container ${n} ${action === 'rebuild' || forceRebuild ? 'Recreated' : 'Started'}`);
  } else if (action === 'stop') {
    lines.push(`[+] Stopping project ${project.name}`);
    for (const n of names) lines.push(` ✔ Container ${n} Stopped`);
  } else if (action === 'restart') {
    for (const n of names) lines.push(` ✔ Container ${n} Restarted`);
  } else if (action === 'update') {
    lines.push(`[+] Updating project ${project.name}`);
    for (const n of names) lines.push(` ✔ Container ${n} Pulled and recreated`);
  }
  return [
    { delay: 220, logs: lines.slice(0, 1), progress: { message: '正在准备项目环境...', percentage: 12 } },
    { delay: 420, logs: lines.slice(1, Math.max(2, Math.ceil(lines.length / 2))), progress: { message: '正在执行 Compose 操作...', percentage: 46 } },
    {
      delay: 480,
      logs: lines.slice(Math.max(2, Math.ceil(lines.length / 2))),
      progress: { message: '正在应用容器状态...', percentage: 82 },
      apply: () => {
        const now = nowISO();
        const targets = store.state.containers.filter((c) => c.compose_project === project.name);
        if (action === 'start' || action === 'rebuild' || action === 'restart' || action === 'update') {
          for (const c of targets) {
            c.status = 'running'; c.started_at = now; c.finished_at = null; c.exit_code = 0; c.health = 'healthy';
            if (action === 'update' || action === 'rebuild') c.has_update = false;
          }
          project.status = 'running'; project.started_at ||= now; project.finished_at = null;
        } else if (action === 'stop') {
          for (const c of targets) { c.status = 'exited'; c.finished_at = now; c.health = 'none'; }
          project.status = 'stopped'; project.finished_at = now;
        }
        project.updated = now;
        store.log('INFO', `Compose 项目 ${project.name} 执行 ${action} 完成`);
      },
    },
  ];
}

function envReplacementsFor(store, project) {
  const publicVars = splitEnv(store.state.publicEnv || '');
  const projectVars = splitEnv(project.env_content || '');
  const vars = { ...publicVars, ...projectVars };
  const reservedNames = new Set([project.name, ...(project.services || [])].map((n) => String(n).toLowerCase()));
  const candidates = Object.entries(vars)
    .filter(([key, value]) => {
      const v = String(value);
      if (!key || v.length < 3 || /^(true|false|null)$/i.test(v)) return false;
      if (reservedNames.has(v.toLowerCase())) return false;
      return true;
    })
    .sort((a, b) => String(b[1]).length - String(a[1]).length);
  let config = project.config || '';
  const replacements = [];
  for (const [key, rawValue] of candidates) {
    const value = String(rawValue);
    const reference = `\${${key}}`;
    if (!config.includes(value)) continue;
    let count = 0;
    const isPath = value.startsWith('/');
    const isPort = /^\d{2,5}$/.test(value);
    const isVersion = /(VERSION|TAG)$/i.test(key);
    const isUrl = /^https?:\/\//i.test(value);
    config = config.split('\n').map((line) => {
      const trimmed = line.trim();
      if (!trimmed || trimmed.startsWith('#')) return line;
      const hasValue = line.includes(value);
      if (!hasValue) return line;
      if (/^(name|container_name|services)\s*:/.test(trimmed) || /^[A-Za-z0-9_.-]+:\s*$/.test(trimmed)) return line;
      if (/^image\s*:/.test(trimmed)) {
        if (!isVersion) return line;
        const next = line.replaceAll(value, reference);
        if (next !== line) count += (line.split(value).length - 1);
        return next;
      }
      // Port mappings such as - "8096:8096" or - 8096:8096/tcp.
      if (isPort && /^\s*-\s*["']?\d+:\d+(?:\/(?:tcp|udp))?["']?\s*$/i.test(line)) {
        const occurrences = line.split(value).length - 1;
        if (occurrences) { count += occurrences; return line.replaceAll(value, reference); }
        return line;
      }
      // Volume mapping lines (absolute host paths).
      if (isPath && trimmed.startsWith('-')) {
        const next = line.replaceAll(value, reference);
        if (next !== line) count += (line.split(value).length - 1);
        return next;
      }
      // Literal environment lines: "- KEY=value" or "KEY=value".
      if (trimmed.startsWith('-') && trimmed.includes('=') || /^[A-Za-z_][A-Za-z0-9_]*\s*=/.test(trimmed)) {
        const eq = line.indexOf('=');
        const literal = eq >= 0 ? line.slice(eq + 1).trim().replace(/^["']|["']$/g, '') : '';
        if (eq >= 0 && literal === value) {
          const before = line.slice(0, eq + 1);
          const after = line.slice(eq + 1);
          count += 1;
          return before + after.replace(value, reference);
        }
      }
      return line;
    }).join('\n');
    if (count) replacements.push({ env_key: key, old_value: value, new_value: reference, count });
  }
  return { replacements, config };
}

export function registerDockerRoutes(router, ctx) {
  const { store, tasks, dataDir } = ctx;

  // ============================== Containers ==============================
  router.get('/containers/list', wrap((req, res) => {
    store.updateContainerMetrics();
    let data = store.state.containers;
    if (String(req.query.all) === 'false') data = data.filter((c) => c.status === 'running');
    ok(res, data);
  }));

  router.post('/containers/stats/batch', wrap((req, res) => {
    store.updateContainerMetrics();
    const ids = Array.isArray(req.body?.container_ids) ? req.body.container_ids : [];
    const data = {};
    for (const id of ids) {
      const s = store.containerStatsFor(id);
      if (s) data[id] = s;
    }
    ok(res, data);
  }));

  router.get('/containers/tasks/:id', wrap((req, res) => {
    const task = tasks.get(req.params.id);
    if (!task) return fail(res, 404, '任务不存在或已过期');
    res.json({ success: true, data: tasks.publicTask(task) });
  }));

  router.get('/containers/tasks/:id/stream', (req, res) => tasks.streamSSE(req, res, req.params.id));
  router.get('/tasks/:id/stream', (req, res) => tasks.streamSSE(req, res, req.params.id));

  router.post('/containers/batch', wrap((req, res) => {
    const { container_ids: ids = [], action, remove_image: removeImage = false } = req.body || {};
    if (!Array.isArray(ids) || !ids.length) return fail(res, 400, '请先选择容器');
    const targets = store.state.containers.filter((c) => ids.includes(c.id));
    if (action === 'remove') {
      for (const c of targets) {
        if (removeImage) {
          const stillUsed = store.state.containers.some((x) => x.id !== c.id && x.image === c.image);
          if (!stillUsed) store.state.images = store.state.images.filter((im) => `${im.name}:${im.tag}` !== c.image);
        }
        store.state.containers = store.state.containers.filter((x) => x.id !== c.id);
        store.state.pinnedContainers = store.state.pinnedContainers.filter((p) => p.title !== c.name);
      }
      store.log('INFO', `批量删除 ${targets.length} 个容器`);
      store.save();
      return ok(res, null, { message: `成功删除 ${targets.length} 个容器` });
    }
    for (const c of targets) applyContainerAction(c, action);
    store.log('INFO', `批量${action} ${targets.length} 个容器`);
    store.save();
    const verb = { start: '启动', stop: '停止', restart: '重启' }[action] || action;
    ok(res, null, { message: `成功${verb} ${targets.length} 个容器` });
  }));

  router.post('/containers/by-name/:name/action', wrap((req, res) => {
    const name = decodeURIComponent(req.params.name).replace(/^\//, '');
    const c = store.state.containers.find((x) => x.name === name);
    if (!c) return fail(res, 404, `容器 ${name} 不存在`);
    applyContainerAction(c, req.body?.action);
    store.log('INFO', `容器 ${c.name} 执行 ${req.body?.action}`);
    store.save();
    ok(res, null, { message: `容器${req.body?.action === 'start' ? '启动' : req.body?.action === 'stop' ? '停止' : '重启'}成功` });
  }));

  router.post('/containers/create-from-docker-run', wrap((req, res) => {
    const command = String(req.body?.docker_run_command || '').trim();
    if (!command) return fail(res, 400, '请输入 Docker Run 命令');
    let spec;
    try { spec = store.parseDockerRun(command); } catch (e) { return fail(res, 400, e.message); }
    const task = tasks.create('docker_run', spec.container_name, { spec });
    tasks.runInBackground(task.id, [
      { delay: 180, logs: [`[系统] 解析命令成功，目标镜像 ${spec.image_name}，容器名称 ${spec.container_name}`], progress: { message: '正在解析命令...', percentage: 10 } },
      { delay: 420, logs: [`Unable to find image '${spec.image_name}' locally`, `Pulling from ${spec.image_name}`, 'Already exists'], progress: { message: '准备镜像...', percentage: 35 } },
      { delay: 520, logs: [`Creating container ${spec.container_name}`, 'Container created successfully'], progress: { message: '正在创建容器...', percentage: 70 } },
      { delay: 320, logs: [`Starting container ${spec.container_name}`], progress: { message: '正在启动容器...', percentage: 92 }, apply: () => {
        const existing = store.state.images.find((im) => `${im.name}:${im.tag}` === spec.image_name || im.name === spec.image_name);
        if (!existing) {
          const [name, tag = 'latest'] = spec.image_name.includes(':') ? spec.image_name.split(':') : [spec.image_name, 'latest'];
          store.state.images.unshift({ id: sha256(spec.image_name).slice(0, 12), name, tag, tags: [`${name}:${tag}`], size: 64 * 1024 * 1024, in_use: true, created: nowISO() });
        }
        store.createContainerFromSpec(spec);
        store.save();
      } },
      { delay: 200, logs: [`[系统] 容器 ${spec.container_name} 创建完成`] },
    ]);
    ok(res, { task_id: task.id }, { message: 'Docker Run 任务已创建' });
  }));

  router.post('/containers', wrap((req, res) => {
    try {
      const c = store.createContainerFromSpec(req.body || {});
      store.save();
      ok(res, c, { message: '容器创建成功' });
    } catch (e) { fail(res, 400, e.message); }
  }));

  router.post('/containers/:id/action', wrap((req, res) => {
    const c = store.getContainer(req.params.id);
    if (!c) return fail(res, 404, '容器不存在');
    const action = req.body?.action;
    try { applyContainerAction(c, action); } catch (e) { return fail(res, 400, e.message); }
    store.log('INFO', `容器 ${c.name} 执行 ${action}`);
    store.save();
    ok(res, null, { message: `容器${action === 'start' ? '启动' : action === 'stop' ? '停止' : action === 'restart' ? '重启' : '操作'}成功` });
  }));

  router.post('/containers/:id/update', wrap((req, res) => {
    const c = store.getContainer(req.params.id);
    if (!c) return fail(res, 404, '容器不存在');
    const targetImage = String(req.body?.target_image || c.image).trim() || c.image;
    const task = tasks.create('container_update', c.name, { containerId: c.id });
    tasks.runInBackground(task.id, [
      { delay: 200, logs: [`开始更新容器 ${c.name}`, `当前镜像: ${c.image}`], progress: { message: '准备更新...', percentage: 8 } },
      { delay: 450, logs: [`Pulling ${targetImage}`, 'Pulling fs layer', 'Downloading', 'Verifying Checksum', 'Pull complete'], progress: { message: '正在拉取镜像...', percentage: 38 } },
      { delay: 520, logs: [`Stopping container ${c.name}`, 'Container stopped'], progress: { message: '正在停止旧容器...', percentage: 62 } },
      { delay: 480, logs: [`Removing old container`, `Creating container ${c.name} with image ${targetImage}`], progress: { message: '正在重建容器...', percentage: 84 }, apply: () => {
        c.image = targetImage; c.has_update = false; c.status = 'running'; c.exit_code = 0; c.finished_at = null; c.started_at = nowISO();
        const [name, tag = 'latest'] = targetImage.includes(':') ? targetImage.split(':') : [targetImage, 'latest'];
        if (!store.state.images.some((im) => `${im.name}:${im.tag}` === `${name}:${tag}`)) {
          store.state.images.unshift({ id: sha256(targetImage).slice(0, 12), name, tag, tags: [`${name}:${tag}`], size: 128 * 1024 * 1024, in_use: true, created: nowISO() });
        }
        store.log('INFO', `容器 ${c.name} 已更新到 ${targetImage}`);
        store.save();
      } },
      { delay: 200, logs: [`Container ${c.name} started successfully`] },
    ]);
    ok(res, { task_id: task.id }, { message: '更新任务已提交' });
  }));

  router.post('/containers/:id/settings', wrap((req, res) => {
    const c = store.getContainer(req.params.id);
    if (!c) return fail(res, 404, '容器不存在');
    const b = req.body || {};
    if (b.container_name && b.container_name !== c.name) {
      const newName = String(b.container_name).trim();
      if (!newName) return fail(res, 400, '容器名称不能为空');
      if (store.state.containers.some((x) => x.id !== c.id && x.name === newName)) return fail(res, 409, '容器名称已存在');
      store.state.pinnedContainers.forEach((p) => { if (p.title === c.name) p.title = newName; });
      store.log('INFO', `容器重命名: ${c.name} -> ${newName}`);
      c.name = newName;
    }
    if (b.auto_start !== undefined) { c.auto_start = !!b.auto_start; c.restart_policy = b.auto_start ? 'always' : 'no'; }
    if (b.resource_limit && typeof b.resource_limit === 'object') {
      c.cpu_weight = Number(b.resource_limit.cpu_weight || 0);
      c.memory_limit_mb = Number(b.resource_limit.memory_limit || 0);
      c.memory_limit = c.memory_limit_mb * 1024 * 1024;
    }
    if (Array.isArray(b.ports)) {
      const ports = {};
      for (const p of b.ports) {
        if (p.host_port && p.container_port) ports[`${p.container_port}/${String(p.protocol || 'tcp').toLowerCase()}`] = String(p.host_port);
      }
      c.ports = ports;
    }
    if (Array.isArray(b.volumes)) {
      c.mounts = b.volumes.filter((v) => v.host_path && v.container_path).map((v) => ({
        source: v.host_path, destination: v.container_path,
        mode: ['只读', 'ro'].includes(v.permission) ? 'ro' : (v.permission || 'rw'),
        rw: !['只读', 'ro'].includes(v.permission),
      }));
    }
    if (Array.isArray(b.environment)) c.env = b.environment.filter((e) => e.key).map((e) => `${e.key}=${e.value ?? ''}`);
    if (b.privileged !== undefined) c.privileged = !!b.privileged;
    if (Array.isArray(b.networks) && b.networks.length) c.networks = b.networks;
    else if (b.network) c.networks = [b.network];
    if (b.command !== undefined) c.command = String(b.command || '');
    const previousGroup = c.group_id;
    store.applyMetadata(c, b);
    if (b.group_id !== undefined && Number(previousGroup) !== Number(c.group_id)) c.priority = 1;
    store.log('INFO', `容器 ${c.name} 配置已更新`);
    store.save();
    ok(res, { new_id: c.id, new_name: c.name }, { message: '设置保存成功' });
  }));

  router.get('/containers/:id/to-compose', wrap((req, res) => {
    const c = store.getContainer(req.params.id);
    if (!c) return fail(res, 404, '容器不存在');
    ok(res, { compose_content: composeContentForContainer(c), name: c.name });
  }));

  router.get('/containers/:id', wrap((req, res) => {
    const c = store.getContainer(req.params.id);
    if (!c) return fail(res, 404, '容器不存在');
    ok(res, store.containerDetail(c));
  }));

  router.delete('/containers/:id', wrap((req, res) => {
    const c = store.getContainer(req.params.id);
    if (!c) return fail(res, 404, '容器不存在');
    const removeImage = ['true', '1'].includes(String(req.query.remove_image));
    store.state.containers = store.state.containers.filter((x) => x.id !== c.id);
    store.state.pinnedContainers = store.state.pinnedContainers.filter((p) => p.title !== c.name);
    if (removeImage) {
      const stillUsed = store.state.containers.some((x) => x.image === c.image);
      if (!stillUsed) store.state.images = store.state.images.filter((im) => `${im.name}:${im.tag}` !== c.image);
    }
    store.log('INFO', `删除容器 ${c.name}`);
    store.save();
    ok(res, null, { message: '容器删除成功' });
  }));

  // ============================== Compose ==============================
  router.get('/compose/list', wrap((req, res) => ok(res, store.composeList())));

  router.get('/compose/backup', wrap((req, res) => {
    const zip = new AdmZip();
    for (const p of store.state.projects) {
      zip.addFile(`${p.name}/config.yaml`, Buffer.from(p.config || '', 'utf8'));
      zip.addFile(`${p.name}/.env`, Buffer.from(p.env_content || '', 'utf8'));
      zip.addFile(`${p.name}/meta.json`, Buffer.from(JSON.stringify({ name: p.name, services: p.services, icon_url: p.icon_url, status: p.status }, null, 2), 'utf8'));
    }
    zip.addFile('public.env', Buffer.from(store.state.publicEnv || '', 'utf8'));
    const buf = zip.toBuffer();
    res.setHeader('Content-Type', 'application/zip');
    res.setHeader('Content-Disposition', `attachment; filename="dockwer_compose_backup_${Date.now()}.zip"`);
    res.send(buf);
  }));

  router.get('/compose/public-env', wrap((req, res) => ok(res, { content: store.state.publicEnv || '' })));
  router.post('/compose/public-env', wrap((req, res) => {
    store.state.publicEnv = String(req.body?.content ?? '');
    store.log('INFO', '公共环境变量已更新');
    store.save();
    ok(res, null, { message: '公共环境变量保存成功' });
  }));

  router.post('/compose/env-replace/preview', wrap((req, res) => {
    const names = Array.isArray(req.body?.project_names) ? req.body.project_names : [];
    const data = [];
    for (const name of names) {
      const p = store.getProject(name);
      if (!p) continue;
      const { replacements } = envReplacementsFor(store, p);
      if (replacements.length) data.push({ project_name: name, replacements });
    }
    ok(res, data);
  }));

  router.post('/compose/env-replace/execute', wrap((req, res) => {
    const names = Array.isArray(req.body?.project_names) ? req.body.project_names : [];
    let total = 0, projects = 0;
    for (const name of names) {
      const p = store.getProject(name);
      if (!p) continue;
      const { replacements: reps, config } = envReplacementsFor(store, p);
      if (!reps.length) continue;
      p.config = config; p.updated = nowISO(); total += reps.reduce((a, r) => a + r.count, 0); projects++;
    }
    writeProjectFiles(dataDir, store.state.projects, store.composeFilename());
    store.save();
    ok(res, { replacements: total, projects }, { message: `环境变量替换成功，共处理 ${total} 处` });
  }));

  router.post('/compose/create', wrap((req, res) => {
    const b = req.body || {};
    const name = String(b.name || '').trim().toLowerCase();
    if (!/^[a-z0-9][a-z0-9_-]{0,63}[a-z0-9]$|^[a-z0-9]$/.test(name)) return fail(res, 400, '项目名称只能包含小写字母、数字、连字符和下划线，且以字母或数字开头结尾');
    if (store.getProject(name)) return fail(res, 409, '项目名称已存在');
    let config = String(b.content || '').trim();
    if (!config) {
      config = `name: ${name}\nservices:\n  ${name}:\n    image: nginx:1.27-alpine\n    container_name: ${name}\n    restart: unless-stopped\n    ports:\n      - "8088:80"\n`;
    }
    const envContent = b.environment && typeof b.environment === 'object' ? envObjectToContent(b.environment) : String(b.environment_text || '');
    const services = store.projectNamesFromYaml(config);
    const now = nowISO();
    const project = {
      name, path: `/opt/compose/${name}`, status: 'stopped', services, created: now, updated: now,
      started_at: null, finished_at: null, icon_url: '', config, env_content: envContent,
    };
    store.state.projects.push(project);
    for (const service of services) createProjectContainer(store, project, service, parseImageForService(config, service));
    project.services = store.state.containers.filter((c) => c.compose_project === name).map((c) => c.name);
    writeProjectFiles(dataDir, store.state.projects, store.composeFilename());
    store.log('INFO', `创建 Compose 项目 ${name}`);
    store.save();
    ok(res, { name }, { message: '项目创建成功' });
  }));

  router.post('/compose/batch', wrap((req, res) => {
    const { project_names: names = [], action, delete_project_folder: deleteFolder = false } = req.body || {};
    if (!Array.isArray(names) || !names.length) return fail(res, 400, '请先选择项目');
    let done = 0;
    for (const name of names) {
      const p = store.getProject(name);
      if (!p) continue;
      if (action === 'delete') {
        store.state.projects = store.state.projects.filter((x) => x.name !== name);
        store.state.containers = store.state.containers.filter((c) => c.compose_project !== name);
        store.state.pinnedCompose = store.state.pinnedCompose.filter((x) => x.title !== name);
        if (deleteFolder) fs.rmSync(path.join(dataDir, 'compose', name), { recursive: true, force: true });
        done++;
      } else {
        const now = nowISO();
        const targets = store.state.containers.filter((c) => c.compose_project === name);
        if (action === 'stop') {
          targets.forEach((c) => { c.status = 'exited'; c.finished_at = now; c.health = 'none'; });
          p.status = 'stopped'; p.finished_at = now;
        } else if (['start', 'restart', 'update', 'rebuild'].includes(action)) {
          targets.forEach((c) => { c.status = 'running'; c.started_at = now; c.finished_at = null; c.exit_code = 0; c.health = 'healthy'; if (action === 'update' || action === 'rebuild') c.has_update = false; });
          p.status = 'running'; p.started_at ||= now; p.finished_at = null;
        }
        p.updated = now; done++;
      }
    }
    store.save();
    const verb = { start: '启动', stop: '停止', restart: '重启', update: '更新', rebuild: '构建', delete: '删除' }[action] || action;
    ok(res, null, { message: `成功${verb} ${done} 个项目` });
  }));

  router.post('/compose/:name/start', wrap((req, res) => {
    const p = store.getProject(decodeURIComponent(req.params.name));
    if (!p) return fail(res, 404, '项目不存在');
    const force = ['true', '1'].includes(String(req.query.force_rebuild));
    const task = tasks.create(force ? 'compose_rebuild' : 'compose_start', p.name);
    tasks.runInBackground(task.id, composeTaskSteps(store, p, force ? 'rebuild' : 'start', force));
    ok(res, { task_id: task.id });
  }));

  router.post('/compose/:name/stop', wrap((req, res) => {
    const p = store.getProject(decodeURIComponent(req.params.name));
    if (!p) return fail(res, 404, '项目不存在');
    const task = tasks.create('compose_stop', p.name);
    tasks.runInBackground(task.id, composeTaskSteps(store, p, 'stop'));
    ok(res, { task_id: task.id });
  }));

  router.post('/compose/:name/restart', wrap((req, res) => {
    const p = store.getProject(decodeURIComponent(req.params.name));
    if (!p) return fail(res, 404, '项目不存在');
    const task = tasks.create('compose_restart', p.name);
    tasks.runInBackground(task.id, composeTaskSteps(store, p, 'restart'));
    ok(res, { task_id: task.id });
  }));

  router.post('/compose/:name/update', wrap((req, res) => {
    const p = store.getProject(decodeURIComponent(req.params.name));
    if (!p) return fail(res, 404, '项目不存在');
    const task = tasks.create('compose_update', p.name);
    tasks.runInBackground(task.id, composeTaskSteps(store, p, 'update'));
    ok(res, { task_id: task.id });
  }));

  router.post('/compose/:name/config', wrap((req, res) => {
    const name = decodeURIComponent(req.params.name);
    const p = store.getProject(name);
    if (!p) return fail(res, 404, '项目不存在');
    p.config = String(req.body?.content ?? p.config ?? '');
    p.updated = nowISO();
    const existingNames = new Set(store.projectContainerNames(p));
    const parsed = store.projectNamesFromYaml(p.config);
    p.services = Array.from(new Set([...existingNames, ...parsed]));
    writeProjectFiles(dataDir, store.state.projects, store.composeFilename());
    store.log('INFO', `项目 ${name} YAML 配置已保存`);
    store.save();
    ok(res, null, { message: '配置保存成功' });
  }));

  router.post('/compose/:name/env', wrap((req, res) => {
    const p = store.getProject(decodeURIComponent(req.params.name));
    if (!p) return fail(res, 404, '项目不存在');
    p.env_content = String(req.body?.env_content ?? '');
    p.updated = nowISO();
    writeProjectFiles(dataDir, store.state.projects, store.composeFilename());
    store.save();
    ok(res, null, { message: '环境变量保存成功' });
  }));

  router.post('/compose/:name/settings', wrap((req, res) => {
    const p = store.getProject(decodeURIComponent(req.params.name));
    if (!p) return fail(res, 404, '项目不存在');
    store.applyMetadata(p, req.body || {});
    store.save();
    ok(res, null, { message: '图标设置保存成功' });
  }));

  router.get('/compose/:name/env-variables', wrap((req, res) => {
    const p = store.getProject(decodeURIComponent(req.params.name));
    if (!p) return fail(res, 404, '项目不存在');
    const all = { ...splitEnv(store.state.publicEnv || ''), ...splitEnv(p.env_content || '') };
    ok(res, Object.entries(all).map(([key, value]) => ({ key, value, env_key: key, env_value: value })));
  }));

  router.get('/compose/:name', wrap((req, res) => {
    const p = store.getProject(decodeURIComponent(req.params.name));
    if (!p) return fail(res, 404, '项目不存在');
    store.refreshProjectStatus(p);
    ok(res, { ...p, config: p.config || '', env_content: p.env_content || '' });
  }));

  router.delete('/compose/:name', wrap((req, res) => {
    const name = decodeURIComponent(req.params.name);
    const p = store.getProject(name);
    if (!p) return fail(res, 404, '项目不存在');
    store.state.projects = store.state.projects.filter((x) => x.name !== name);
    store.state.containers = store.state.containers.filter((c) => c.compose_project !== name);
    store.state.pinnedCompose = store.state.pinnedCompose.filter((x) => x.title !== name);
    if (['true', '1'].includes(String(req.query.delete_project_folder))) fs.rmSync(path.join(dataDir, 'compose', name), { recursive: true, force: true });
    store.log('INFO', `删除 Compose 项目 ${name}`);
    store.save();
    ok(res, null, { message: '项目删除成功' });
  }));

  // ============================== Images ==============================
  router.get('/images/list', wrap((req, res) => ok(res, store.state.images)));
  router.post('/images/pull', wrap((req, res) => {
    const imageRef = String(req.body?.image_ref || '').trim();
    if (!imageRef) return fail(res, 400, '请输入镜像名称');
    const task = tasks.create('image_pull', imageRef, { imageRef });
    const layer = uid(6);
    tasks.runInBackground(task.id, [
      { delay: 180, logs: [`Pulling ${imageRef}`, `${layer}: Pulling fs layer`], progress: { message: '正在连接镜像仓库...', percentage: 10 } },
      { delay: 480, logs: [`${layer}: Downloading [==>   ] 24%`, `${layer}: Downloading [======> ] 61%`], progress: { message: '正在下载镜像层...', percentage: 40 } },
      { delay: 520, logs: [`${layer}: Extracting [=========> ] 72%`, `${layer}: Pull complete`], progress: { message: '正在解压镜像层...', percentage: 75 } },
      { delay: 300, logs: [`Digest: sha256:${sha256(imageRef + Date.now())}`, `Status: Downloaded newer image for ${imageRef}`], progress: { message: '正在写入本地镜像库...', percentage: 94 }, apply: () => {
        const lastSlash = imageRef.lastIndexOf('/'); const colon = imageRef.lastIndexOf(':');
        let name = imageRef, tag = 'latest';
        if (colon > lastSlash) { name = imageRef.slice(0, colon); tag = imageRef.slice(colon + 1); }
        const existing = store.state.images.find((im) => im.name === name && im.tag === tag);
        if (existing) existing.in_use = true;
        else store.state.images.unshift({ id: sha256(imageRef).slice(0, 12), name, tag, tags: [`${name}:${tag}`], size: 96 * 1024 * 1024, in_use: false, created: nowISO() });
        store.log('INFO', `镜像 ${imageRef} 拉取完成`);
        store.save();
      } },
      { delay: 180, logs: [`Image ${imageRef} pulled successfully`] },
    ]);
    ok(res, { task_id: task.id });
  }));
  router.post('/images/batch-delete', wrap((req, res) => {
    const ids = Array.isArray(req.body) ? req.body : (Array.isArray(req.body?.image_ids) ? req.body.image_ids : []);
    const force = ['true', '1'].includes(String(req.query.force));
    let successCount = 0, failCount = 0;
    for (const id of ids) {
      const im = store.state.images.find((x) => x.id === id || x.tags?.includes(id));
      if (!im || (im.in_use && !force)) { failCount++; continue; }
      store.state.images = store.state.images.filter((x) => x !== im); successCount++;
    }
    store.save();
    ok(res, { success_count: successCount, fail_count: failCount });
  }));
  router.post('/images/prune', wrap((req, res) => {
    const type = String(req.query.prune_type || req.body?.prune_type || 'dangling');
    const before = store.state.images.length;
    let removed = 0;
    store.state.images = store.state.images.filter((im) => {
      const dangling = !im.tag || im.tag === 'none';
      const unused = im.in_use === false;
      const drop = type === 'all' ? unused : type === 'unused' ? unused : dangling && unused;
      if (drop) removed++;
      return !drop;
    });
    store.log('INFO', `清理镜像 (${type})，删除 ${removed} 个`);
    store.save();
    ok(res, { images_deleted: removed, space_reclaimed: removed * 64 * 1024 * 1024 }, { message: `清理完成，删除 ${removed} 个镜像` });
  }));
  router.delete('/images/:id', wrap((req, res) => {
    const key = decodeURIComponent(req.params.id);
    const im = store.state.images.find((x) => x.id === key || x.tags?.includes(key) || `${x.name}:${x.tag}` === key);
    if (!im) return fail(res, 404, '镜像不存在');
    store.state.images = store.state.images.filter((x) => x !== im);
    store.save();
    ok(res, null, { message: '镜像删除成功' });
  }));

  // ============================== Networks ==============================
  router.get('/networks/list', wrap((req, res) => {
    const data = store.state.networks.map((n) => ({
      ...n,
      containers_count: store.state.containers.filter((c) => (c.networks || ['bridge']).includes(n.name)).length,
    }));
    ok(res, data);
  }));
  router.post('/networks/create', wrap((req, res) => {
    const b = req.body || {};
    const name = String(b.name || '').trim();
    if (!name) return fail(res, 400, '请输入网络名称');
    if (store.state.networks.some((n) => n.name === name)) return fail(res, 409, '网络名称已存在');
    const driver = b.driver || 'bridge';
    let subnet = String(b.subnet || '').trim();
    let gateway = String(b.gateway || '').trim();
    if (!subnet && driver === 'bridge') {
      const used = store.state.networks.map((n) => n.subnet);
      let third = 24;
      while (used.includes(`172.${third}.0.0/16`)) third++;
      subnet = `172.${third}.0.0/16`; gateway ||= `172.${third}.0.1`;
    }
    const network = {
      id: uid(6), name, driver, subnet: subnet || '-', gateway: gateway || '-', containers_count: 0, created: nowISO(),
      scope: driver === 'overlay' ? 'swarm' : 'local', internal: !!b.internal, ipv6: !!b.ipv6,
      labels: b.labels || {}, options: b.options || {},
    };
    store.state.networks.push(network);
    store.log('INFO', `创建网络 ${name} (${driver})`);
    store.save();
    ok(res, network, { message: '网络创建成功' });
  }));
  router.post('/networks/batch', wrap((req, res) => {
    const { network_ids: ids = [], action = 'delete' } = req.body || {};
    let count = 0;
    for (const id of ids) {
      const n = store.state.networks.find((x) => x.id === id || x.name === id);
      if (!n) continue;
      if (['bridge', 'host', 'none'].includes(n.name)) continue;
      store.state.networks = store.state.networks.filter((x) => x !== n);
      count++;
    }
    store.save();
    ok(res, null, { message: `成功删除 ${count} 个网络` });
  }));
  router.get('/networks/:id', wrap((req, res) => {
    const key = decodeURIComponent(req.params.id);
    const n = store.state.networks.find((x) => x.id === key || x.name === key);
    if (!n) return fail(res, 404, '网络不存在');
    const attached = store.state.containers.filter((c) => (c.networks || ['bridge']).includes(n.name));
    const detail = {
      Name: n.name, Id: n.id, Created: n.created, Scope: n.scope || 'local', Driver: n.driver, EnableIPv6: !!n.ipv6,
      Internal: !!n.internal, Attachable: false, Ingress: false,
      IPAM: { Driver: 'default', Options: {}, Config: n.subnet !== '-' ? [{ Subnet: n.subnet, Gateway: n.gateway }] : [] },
      Labels: n.labels || {}, Options: n.options || {},
      Containers: Object.fromEntries(attached.map((c, i) => [c.id, { Name: c.name, EndpointID: n.id, MacAddress: `02:42:ac:16:00:${(i + 2).toString(16).padStart(2, '0')}`, IPv4Address: `172.22.0.${i + 2}/16`, IPv6Address: '' }])),
      ...n,
    };
    ok(res, detail);
  }));
  router.delete('/networks/:id', wrap((req, res) => {
    const key = decodeURIComponent(req.params.id);
    const n = store.state.networks.find((x) => x.id === key || x.name === key);
    if (!n) return fail(res, 404, '网络不存在');
    if (['bridge', 'host', 'none'].includes(n.name)) return fail(res, 400, '内置网络不可删除');
    store.state.networks = store.state.networks.filter((x) => x !== n);
    store.save();
    ok(res, null, { message: '网络删除成功' });
  }));

  // ============================== Volumes ==============================
  router.get('/volumes/list', wrap((req, res) => {
    const data = store.state.volumes.map((v) => ({
      ...v,
      containers: (v.containers || []).filter((id) => store.getContainer(id)),
    }));
    ok(res, data);
  }));
  router.post('/volumes/create', wrap((req, res) => {
    const b = req.body || {};
    const name = String(b.name || '').trim();
    if (!name) return fail(res, 400, '请输入卷名称');
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/.test(name)) return fail(res, 400, '卷名称包含非法字符');
    if (store.state.volumes.some((v) => v.name === name)) return fail(res, 409, '卷名称已存在');
    const vol = {
      id: name, name, driver: b.driver || 'local', mountpoint: `/var/lib/docker/volumes/${name}/_data`, created: nowISO(),
      containers: [], size: 0, labels: b.labels || {}, options: b.options || {},
    };
    store.state.volumes.push(vol);
    store.log('INFO', `创建卷 ${name}`);
    store.save();
    ok(res, vol, { message: '卷创建成功' });
  }));
  router.post('/volumes/batch', wrap((req, res) => {
    const { volume_ids: ids = [], action = 'remove' } = req.body || {};
    let count = 0;
    for (const id of ids) {
      const v = store.state.volumes.find((x) => x.id === id || x.name === id);
      if (!v || (v.containers || []).length) continue;
      store.state.volumes = store.state.volumes.filter((x) => x !== v); count++;
    }
    store.save();
    ok(res, null, { message: `成功删除 ${count} 个卷` });
  }));
  router.post('/volumes/prune', wrap((req, res) => {
    const unused = store.state.volumes.filter((v) => !(v.containers || []).length);
    const space = unused.reduce((a, v) => a + (v.size || 0), 0);
    store.state.volumes = store.state.volumes.filter((v) => (v.containers || []).length);
    store.log('INFO', `清理未使用卷 ${unused.length} 个，回收 ${humanBytes(space)}`);
    store.save();
    ok(res, { volumes_deleted: unused.length, space_reclaimed: space }, { message: '清理卷成功' });
  }));
  router.get('/volumes/:id', wrap((req, res) => {
    const key = decodeURIComponent(req.params.id);
    const v = store.state.volumes.find((x) => x.id === key || x.name === key);
    if (!v) return fail(res, 404, '卷不存在');
    const attached = (v.containers || []).map((id) => store.getContainer(id)).filter(Boolean);
    ok(res, {
      ...v, Name: v.name, Driver: v.driver, Mountpoint: v.mountpoint, CreatedAt: v.created, Scope: 'local',
      containers: v.containers || [], container_names: attached.map((c) => c.name),
    });
  }));
  router.delete('/volumes/:id', wrap((req, res) => {
    const key = decodeURIComponent(req.params.id);
    const v = store.state.volumes.find((x) => x.id === key || x.name === key);
    if (!v) return fail(res, 404, '卷不存在');
    if ((v.containers || []).length) return fail(res, 409, '卷正在被容器使用，无法删除');
    store.state.volumes = store.state.volumes.filter((x) => x !== v);
    store.save();
    ok(res, null, { message: '卷删除成功' });
  }));
}
