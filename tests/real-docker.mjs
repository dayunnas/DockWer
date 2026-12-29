import assert from 'node:assert/strict';
import WebSocket from 'ws';

const base = process.env.DOCKWER_URL || 'http://127.0.0.1:9028';
const apiBase = base + '/api/v1';
const suffix = Date.now().toString(36).slice(-6);
const nginxRef = process.env.DOCKWER_TEST_NGINX || 'nginx:1.27-alpine';
const alpineRef = process.env.DOCKWER_TEST_ALPINE || 'alpine:3.20';
let token = '';
const authHeaders = () => token ? { Authorization: `Bearer ${token}` } : {};

async function request(path, { method = 'GET', body, form, raw = false, expect, headers = {} } = {}) {
  const init = { method, headers: { ...authHeaders(), ...headers } };
  if (form) init.body = form;
  else if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  const res = await fetch(apiBase + path, { ...init, signal: AbortSignal.timeout(120000) });
  const buf = Buffer.from(await res.arrayBuffer());
  let data = null;
  if (!raw) { try { data = JSON.parse(buf.toString('utf8')); } catch {} }
  if (expect !== undefined) {
    assert.equal(res.status, expect, `${method} ${path}: expected ${expect}, got ${res.status} ${raw ? '' : buf.toString('utf8').slice(0, 500)}`);
  }
  return { status: res.status, body: data, buf, headers: res.headers };
}

const results = [];
async function step(name, fn) {
  const started = Date.now();
  try {
    const value = await fn();
    results.push({ name, ok: true });
    console.log(`PASS ${name} (${Date.now() - started}ms)`);
    return value;
  } catch (err) {
    results.push({ name, ok: false, error: err.message });
    console.error(`FAIL ${name}: ${err.stack || err.message}`);
    throw err;
  }
}

async function waitFor(fn, { timeout = 120000, interval = 800, label = 'condition' } = {}) {
  const deadline = Date.now() + timeout;
  let last;
  while (Date.now() < deadline) {
    last = await fn();
    if (last) return last;
    await new Promise((r) => setTimeout(r, interval));
  }
  throw new Error(`Timed out waiting for ${label}`);
}

async function waitTask(taskId, timeout = 180000) {
  return waitFor(async () => {
    const { body } = await request(`/containers/tasks/${taskId}`, { expect: 200 });
    assert.equal(body.success, true);
    if (body.data.is_done) return body.data;
    return null;
  }, { timeout, interval: 1000, label: `task ${taskId}` });
}

async function getContainers() {
  const { body } = await request('/containers/list?all=true', { expect: 200 });
  assert.equal(body.success, true);
  return body.data;
}

async function getContainerByName(name) {
  return (await getContainers()).find((c) => c.name === name);
}

function wsCollect(path, { send = [], closeAfter = 2500, closeOnText = null } = {}) {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(base.replace(/^http/, 'ws') + path);
    let output = '';
    let buf = '';
    const timer = setTimeout(() => { try { ws.close(); } catch {} }, closeAfter);
    ws.on('open', () => {
      for (const s of send) setTimeout(() => { if (ws.readyState === WebSocket.OPEN) ws.send(s.text); }, s.delay || 300);
    });
    ws.on('message', (d) => {
      const t = d.toString();
      output += t;
      if (closeOnText && output.includes(closeOnText)) { try { ws.close(); } catch {} }
    });
    ws.on('close', () => { clearTimeout(timer); resolve(output); });
    ws.on('error', (err) => { clearTimeout(timer); reject(err); });
  });
}

await step('login and real system stats', async () => {
  const form = new URLSearchParams({ username: 'admin', password: 'password' });
  const { body } = await request('/login/access-token', { method: 'POST', form, expect: 200 });
  token = body.access_token;
  assert.ok(token);
  const info = await request('/user/info', { expect: 200 });
  assert.equal(info.body.data.username, 'admin');
  const stats = await request('/system/stats', { expect: 200 });
  assert.equal(stats.body.success, true);
  assert.ok(stats.body.data.memory_total > 0, 'real memory total');
  assert.ok(stats.body.data.system_name, 'system name');
  assert.ok(stats.body.data.process_count >= 0);
});

const nginxName = `it-nginx-${suffix}`;
let nginxId = '';

await step('Docker Run creates a real container; task + SSE + stats', async () => {
  const { body } = await request('/containers/create-from-docker-run', {
    method: 'POST', body: { docker_run_command: `docker run -d --name ${nginxName} -p 18091:80 -e IT_FLAG=real ${nginxRef}` }, expect: 200,
  });
  assert.equal(body.success, true);
  assert.ok(body.data.task_id);
  const task = await waitTask(body.data.task_id);
  assert.equal(task.status, 'completed', JSON.stringify(task));
  assert.equal(task.type, 'docker_run_create');
  assert.equal(task.is_done, true);
  assert.equal(task.progress, 100);
  assert.ok(task.logs_count > 0);
  const sse = await fetch(`${apiBase}/containers/tasks/${task.id}/stream?token=${encodeURIComponent(token)}`, { signal: AbortSignal.timeout(10000) });
  const text = await sse.text();
  assert.ok(text.includes('"type":"done"'), 'SSE done event');
  assert.ok(text.includes('"status":"completed"'), 'SSE completed task');
  const c = await waitFor(() => getContainerByName(nginxName), { label: 'nginx container' });
  nginxId = c.id;
  assert.equal(c.status, 'running');
  assert.equal(c.ports['80/tcp'], '18091');
  assert.equal(c.title, nginxName);
  const detail = await request(`/containers/${c.id}`, { expect: 200 });
  assert.equal(detail.body.data.State.Running, true);
  assert.ok(detail.body.data.Config.Image.includes('nginx'));
  const stats = await request('/containers/stats/batch', { method: 'POST', body: { container_ids: [c.id] }, expect: 200 });
  assert.ok(stats.body.data[c.id].memory_limit > 0, 'stats batch limit');
  const toCompose = await request(`/containers/${c.id}/to-compose`, { expect: 200 });
  assert.ok(toCompose.body.data.compose_content.includes(nginxName));
  assert.ok(toCompose.body.data.compose_content.includes('nginx'));
});

await step('container log WebSocket and exec WebSocket', async () => {
  const logs = await wsCollect(`/api/v1/containers/ws/logs/${nginxId}?token=${encodeURIComponent(token)}&tail=30&follow=true`, { closeAfter: 2200 });
  assert.ok(logs.length > 0, 'container logs non-empty');
  const execOut = await wsCollect(`/api/v1/containers/ws/exec/${nginxId}?token=${encodeURIComponent(token)}&command=${encodeURIComponent('/bin/sh')}`, {
    closeAfter: 3000,
    send: [{ delay: 450, text: 'echo DW_REAL_OK; pwd; exit\n' }],
    closeOnText: 'DW_REAL_OK',
  });
  assert.ok(execOut.includes('DW_REAL_OK'), `exec output missing marker: ${execOut.slice(0, 300)}`);
});

await step('container actions stop/start/restart through real Docker', async () => {
  await request(`/containers/${nginxId}/action`, { method: 'POST', body: { action: 'stop' }, expect: 200 });
  await waitFor(async () => (await getContainerByName(nginxName))?.status === 'exited', { label: 'container stopped', timeout: 30000 });
  await request(`/containers/by-name/${encodeURIComponent(nginxName)}/action`, { method: 'POST', body: { action: 'start' }, expect: 200 });
  await waitFor(async () => (await getContainerByName(nginxName))?.status === 'running', { label: 'container started', timeout: 30000 });
  await request(`/containers/${nginxId}/action`, { method: 'POST', body: { action: 'restart' }, expect: 200 });
  await waitFor(async () => (await getContainerByName(nginxName))?.status === 'running', { label: 'container restarted', timeout: 30000 });
});

await step('container metadata settings and runtime recreate (env/resource)', async () => {
  const meta = await request(`/containers/${nginxId}/settings`, {
    method: 'POST', body: { title: 'IT Nginx', access_url: 'http://example.test', group_id: 1, show_on_homepage: true, priority: 2 }, expect: 200,
  });
  assert.equal(meta.body.success, true);
  let c = await getContainerByName(nginxName);
  assert.equal(c.title, 'IT Nginx');
  assert.equal(c.access_url, 'http://example.test');
  assert.ok(String(c.group_id) === '1');
  assert.equal(c.group_name, '默认分组');
  const changed = await request(`/containers/${nginxId}/settings`, {
    method: 'POST', body: { auto_start: false, environment: [{ key: 'IT_NEW', value: 'changed' }, { key: 'IT_SECOND', value: '2' }] }, expect: 200,
  });
  assert.equal(changed.body.success, true, JSON.stringify(changed.body));
  const newId = changed.body.data.new_id;
  assert.ok(newId);
  await waitFor(async () => (await getContainerByName(nginxName))?.id === newId, { label: 'recreated container id', timeout: 30000 });
  nginxId = newId;
  c = await getContainerByName(nginxName);
  assert.equal(c.status, 'running');
  assert.equal(c.title, 'IT Nginx', 'metadata survives recreate');
  const detail = await request(`/containers/${nginxId}`, { expect: 200 });
  assert.ok(detail.body.data.Config.Env.includes('IT_NEW=changed'));
  assert.equal(detail.body.data.HostConfig.RestartPolicy.Name, 'no');
});

await step('container image update task and delete', async () => {
  const start = await request(`/containers/${nginxId}/update`, { method: 'POST', body: { pull_image: false, remove_old: true, target_image: nginxRef }, expect: 200 });
  const task = await waitTask(start.body.data.task_id);
  assert.equal(task.status, 'completed', JSON.stringify(task));
  const c = await getContainerByName(nginxName);
  assert.ok(c, 'container exists after update');
  assert.equal(c.status, 'running');
  const del = await request(`/containers/${c.id}?force=true&remove_image=false`, { method: 'DELETE', expect: 200 });
  assert.equal(del.body.success, true);
  await waitFor(async () => !(await getContainerByName(nginxName)), { label: 'container deleted', timeout: 20000 });
});

await step('create container from spec and batch actions', async () => {
  const specName = `it-spec-${suffix}`;
  const created = await request('/containers', {
    method: 'POST', body: { container_name: specName, image_name: alpineRef, command: 'sleep 300' }, expect: 200,
  });
  assert.equal(created.body.success, true, JSON.stringify(created.body));
  const c = await waitFor(() => getContainerByName(specName), { label: 'spec container' });
  assert.equal(c.status, 'running');
  const batchStop = await request('/containers/batch', { method: 'POST', body: { container_ids: [c.id], action: 'stop' }, expect: 200 });
  assert.equal(batchStop.body.success, true);
  await waitFor(async () => (await getContainerByName(specName))?.status === 'exited', { label: 'batch stopped', timeout: 30000 });
  const batchDel = await request('/containers/batch', { method: 'POST', body: { container_ids: [c.id], action: 'remove', remove_image: false }, expect: 200 });
  assert.equal(batchDel.body.success, true);
  await waitFor(async () => !(await getContainerByName(specName)), { label: 'batch removed' });
});

const projectName = `itproj-${suffix}`;
const composeContainer = `itcompose-${suffix}-web`;

await step('Compose create, env replace, config, icon and start/logs/stop/delete', async () => {
  const yaml = [
    'services:',
    '  web:',
    `    image: ${nginxRef}`,
    `    container_name: ${composeContainer}`,
    '    ports:',
    '      - "18092:80"',
    '    environment:',
    '      - IT_COMPOSE=literalvalue',
    '',
  ].join('\n');
  const created = await request('/compose/create', {
    method: 'POST', body: { name: projectName, content: yaml, environment: { IT_COMPOSE: 'literalvalue', OTHER_KEY: 'other' } }, expect: 200,
  });
  assert.equal(created.body.success, true);
  assert.equal(created.body.data.name, projectName);
  assert.ok(created.body.data.compose_file.endsWith('/compose.yaml'));
  assert.equal(created.body.data.name_from_yaml, false);
  let list = await request('/compose/list', { expect: 200 });
  let project = list.body.data.find((p) => p.name === projectName);
  assert.ok(project);
  assert.equal(project.status, '未启动');
  assert.deepEqual(project.services, ['web']);
  const detail = await request(`/compose/${projectName}`, { expect: 200 });
  assert.ok(detail.body.data.config.includes('IT_COMPOSE=literalvalue'));
  assert.ok(detail.body.data.env_content.includes('OTHER_KEY=other'));
  const envVars = await request(`/compose/${projectName}/env-variables`, { expect: 200 });
  assert.equal(envVars.body.data.variables.IT_COMPOSE, 'literalvalue');
  const preview = await request('/compose/env-replace/preview', { method: 'POST', body: { project_names: [projectName] }, expect: 200 });
  assert.equal(preview.body.data.length, 1);
  assert.equal(preview.body.data[0].replacements[0].env_key, 'IT_COMPOSE');
  assert.ok(preview.body.data[0].preview_content.includes('${IT_COMPOSE}'));
  assert.ok(preview.body.data[0].original_content.includes('IT_COMPOSE=literalvalue'));
  await request('/compose/env-replace/execute', { method: 'POST', body: { project_names: [projectName] }, expect: 200 });
  const afterReplace = await request(`/compose/${projectName}`, { expect: 200 });
  assert.ok(afterReplace.body.data.config.includes('${IT_COMPOSE}'));
  const cfg = await request(`/compose/${projectName}/config`, {
    method: 'POST', body: { name: projectName, content: afterReplace.body.data.config + '    restart: unless-stopped\n' }, expect: 200,
  });
  assert.equal(cfg.body.data.name_changed, false);
  assert.equal(cfg.body.data.should_rebuild, true);
  await request(`/compose/${projectName}/env`, { method: 'POST', body: { env_content: 'IT_COMPOSE=updatedvalue\nOTHER_KEY=other\n' }, expect: 200 });
  await request(`/compose/${projectName}/settings`, { method: 'POST', body: { icon_type: 'local', icon_value: 'compose.svg' }, expect: 200 });
  list = await request('/compose/list', { expect: 200 });
  project = list.body.data.find((p) => p.name === projectName);
  assert.equal(project.icon_url, 'compose.svg');
  const start = await request(`/compose/${projectName}/start`, { method: 'POST', body: {}, expect: 200 });
  const task = await waitTask(start.body.data.task_id);
  assert.equal(task.status, 'completed', JSON.stringify(task));
  assert.equal(task.type, 'compose_up');
  await waitFor(async () => (await request('/compose/list', { expect: 200 })).body.data.find((p) => p.name === projectName)?.status === '已启动', { label: 'compose running', timeout: 30000 });
  const c = await waitFor(() => getContainerByName(composeContainer), { label: 'compose container' });
  assert.equal(c.compose_project, projectName);
  const cDetail = await request(`/containers/${c.id}`, { expect: 200 });
  assert.ok(cDetail.body.data.Config.Env.includes('IT_COMPOSE=updatedvalue'));
  try { await fetch('http://127.0.0.1:18092/', { signal: AbortSignal.timeout(8000) }); } catch {}
  const logs = await wsCollect(`/api/v1/compose/ws/logs/${projectName}?token=${encodeURIComponent(token)}&tail=50&follow=true`, { closeAfter: 2200 });
  assert.ok(logs.length > 0, 'compose logs output');
  const stop = await request(`/compose/${projectName}/stop`, { method: 'POST', body: {}, expect: 200 });
  const stopTask = await waitTask(stop.body.data.task_id);
  assert.equal(stopTask.status, 'completed', JSON.stringify(stopTask));
  await waitFor(async () => (await request('/compose/list', { expect: 200 })).body.data.find((p) => p.name === projectName)?.status === '已退出', { label: 'compose stopped', timeout: 30000 });
  const del = await request(`/compose/${projectName}?delete_project_folder=true`, { method: 'DELETE', expect: 200 });
  assert.equal(del.body.success, true);
  list = await request('/compose/list', { expect: 200 });
  assert.ok(!list.body.data.some((p) => p.name === projectName));
  await waitFor(async () => !(await getContainerByName(composeContainer)), { label: 'compose container removed', timeout: 30000 });
});

await step('Compose batch create/start/stop/delete and backup zip', async () => {
  const name = `itbatch-${suffix}`;
  const yaml = `services:\n  app:\n    image: ${alpineRef}\n    container_name: itbatch-${suffix}-app\n    command: sleep 300\n`;
  await request('/compose/create', { method: 'POST', body: { name, content: yaml, environment: {} }, expect: 200 });
  const start = await request('/compose/batch', { method: 'POST', body: { project_names: [name], action: 'start' }, expect: 200 });
  assert.equal(start.body.success, true);
  assert.equal(start.body.data.task_ids.length, 1);
  const task = await waitTask(start.body.data.task_ids[0]);
  assert.equal(task.status, 'completed', JSON.stringify(task));
  assert.ok(await getContainerByName(`itbatch-${suffix}-app`));
  const stop = await request('/compose/batch', { method: 'POST', body: { project_names: [name], action: 'stop' }, expect: 200 });
  assert.equal((await waitTask(stop.body.data.task_ids[0])).status, 'completed');
  const del = await request('/compose/batch', { method: 'POST', body: { project_names: [name], action: 'delete', delete_project_folder: true }, expect: 200 });
  assert.equal(del.body.success, true);
  const backup = await request('/compose/backup', { raw: true, expect: 200 });
  assert.equal(backup.buf.subarray(0, 2).toString(), 'PK');
});

await step('Images pull/list/delete/batch-delete/prune', async () => {
  const pull = await request('/images/pull', { method: 'POST', body: { image_ref: 'busybox:1.36' }, expect: 200 });
  assert.ok(pull.body.data.task_id);
  const task = await waitTask(pull.body.data.task_id);
  assert.equal(task.status, 'completed', JSON.stringify(task));
  assert.equal(task.type, 'image_pull');
  let images = await request('/images/list', { expect: 200 });
  assert.ok(Array.isArray(images.body.data));
  const busy = images.body.data.find((i) => i.tags.some((t) => t === 'busybox:1.36'));
  assert.ok(busy, 'busybox image listed');
  assert.ok(busy.size > 0);
  const batch = await request('/images/batch-delete?force=true', { method: 'POST', body: [busy.id], expect: 200 });
  assert.equal(batch.body.data.success_count, 1);
  assert.equal(batch.body.data.fail_count, 0);
  images = await request('/images/list', { expect: 200 });
  assert.ok(!images.body.data.some((i) => i.full_id === busy.full_id || i.id === busy.id));
  const prune = await request('/images/prune?prune_type=dangling', { method: 'POST', body: {}, expect: 200 });
  assert.equal(prune.body.success, true);
  assert.ok(typeof prune.body.data.deleted_count === 'number');
});

await step('Networks create/list/detail/delete and batch delete', async () => {
  const n1 = `itnet-${suffix}`;
  const created = await request('/networks/create', { method: 'POST', body: { name: n1, driver: 'bridge', subnet: '172.31.0.0/24', gateway: '172.31.0.1' }, expect: 200 });
  const id = created.body.data.id;
  assert.ok(id && id.length > 20);
  let list = await request('/networks/list', { expect: 200 });
  let net = list.body.data.find((n) => n.id === id);
  assert.ok(net);
  assert.equal(net.name, n1);
  assert.equal(net.subnet, '172.31.0.0/24');
  assert.equal(net.gateway, '172.31.0.1');
  assert.ok(Array.isArray(net.containers));
  const detail = await request(`/networks/${id}`, { expect: 200 });
  assert.equal(detail.body.data.name, n1);
  await request(`/networks/${id}`, { method: 'DELETE', expect: 200 });
  list = await request('/networks/list', { expect: 200 });
  assert.ok(!list.body.data.some((n) => n.id === id));
  const n2 = `itnetb-${suffix}`;
  const created2 = await request('/networks/create', { method: 'POST', body: { name: n2, driver: 'bridge' }, expect: 200 });
  const batch = await request('/networks/batch', { method: 'POST', body: { network_ids: [created2.body.data.id], action: 'delete' }, expect: 200 });
  assert.equal(batch.body.success, true);
  assert.equal(batch.body.data.success.length, 1);
});

await step('Volumes create/list/detail/delete/prune', async () => {
  const v1 = `itvol-${suffix}`;
  const created = await request('/volumes/create', { method: 'POST', body: { name: v1, driver: 'local' }, expect: 200 });
  assert.equal(created.body.success, true, JSON.stringify(created.body));
  let list = await request('/volumes/list', { expect: 200 });
  assert.ok(list.body.data.some((v) => v.name === v1));
  const detail = await request(`/volumes/${v1}`, { expect: 200 });
  assert.equal(detail.body.data.name, v1);
  const batch = await request('/volumes/batch', { method: 'POST', body: { volume_ids: [v1], action: 'remove' }, expect: 200 });
  assert.equal(batch.body.success, true);
  list = await request('/volumes/list', { expect: 200 });
  assert.ok(!list.body.data.some((v) => v.name === v1));
  const v2 = `itvolprune-${suffix}`;
  await request('/volumes/create', { method: 'POST', body: { name: v2 }, expect: 200 });
  const prune = await request('/volumes/prune', { method: 'POST', body: {}, expect: 200 });
  assert.equal(prune.body.success, true);
  assert.ok(prune.body.data.volumes_deleted >= 1);
});

await step('File manager real filesystem upload/read/write/rename/download/zip/copy/delete', async () => {
  const dir = `/app/itfiles-${suffix}`;
  const initial = await request('/finder/initial_dirs', { expect: 200 });
  assert.ok(Array.isArray(initial.body.data.files));
  assert.equal(initial.body.data.segments[0].path, '/');
  await request(`/finder/mkdir?path=${encodeURIComponent(dir)}`, { expect: 200 });
  const form = new FormData();
  form.append('file', new Blob(['hello real file\n'], { type: 'text/plain' }), 'probe.txt');
  form.append('target_path', dir);
  const up = await request('/finder/upload', { method: 'POST', form, expect: 200 });
  assert.equal(up.body.data.path, `${dir}/probe.txt`);
  let list = await request(`/finder/listfile?path=${encodeURIComponent(dir)}`, { expect: 200 });
  assert.equal(list.body[0].name, 'probe.txt');
  assert.equal(list.body[0].extension, 'txt');
  const read = await request(`/finder/readfile?path=${encodeURIComponent(dir + '/probe.txt')}`, { expect: 200 });
  assert.equal(read.body.content, 'hello real file\n');
  await request('/finder/writefile', { method: 'POST', body: { path: `${dir}/probe.txt`, content: 'updated content\n' }, expect: 200 });
  assert.equal((await request(`/finder/readfile?path=${encodeURIComponent(dir + '/probe.txt')}`, { expect: 200 })).body.content, 'updated content\n');
  await request(`/finder/rename?path=${encodeURIComponent(dir + '/probe.txt')}&new_name=renamed.txt`, { expect: 200 });
  const dl = await request(`/finder/download?path=${encodeURIComponent(dir + '/renamed.txt')}`, { raw: true, expect: 200 });
  assert.equal(dl.buf.toString(), 'updated content\n');
  const dlb = await request('/finder/download-batch', { method: 'POST', body: { paths: [`${dir}/renamed.txt`] }, raw: true, expect: 200 });
  assert.equal(dlb.buf.subarray(0, 2).toString(), 'PK');
  await request('/finder/paste', { method: 'POST', body: { source_path: `${dir}/renamed.txt`, target_path: dir, operation: 'copy' }, expect: 200 });
  list = await request(`/finder/listfile?path=${encodeURIComponent(dir)}`, { expect: 200 });
  assert.equal(list.body.length, 2, 'copy in same directory creates a sibling copy');
  await request(`/finder/delete?path=${encodeURIComponent(dir + '/renamed.txt')}`, { expect: 200 });
  list = await request(`/finder/listfile?path=${encodeURIComponent(dir)}`, { expect: 200 });
  assert.equal(list.body.length, 1);
  await request(`/finder/delete?path=${encodeURIComponent(dir)}`, { expect: 200 });
});

await step('Groups, metadata, custom cards, pinned and settings parity', async () => {
  const gcreate = await request('/groups/create', { method: 'POST', body: { group_name: `IT Group ${suffix}`, icon: 'mdi-flask', icon_color: 'info', hidden: false }, expect: 200 });
  assert.equal(gcreate.body.success, true);
  let groups = await request('/groups/list', { expect: 200 });
  const g = groups.body.data.find((x) => x.group_name === `IT Group ${suffix}`);
  assert.ok(g);
  await request(`/groups/${g.id}`, { method: 'PUT', body: { group_name: `IT Group2 ${suffix}`, icon: 'mdi-check', icon_color: 'success', hidden: false }, expect: 200 });
  groups = await request('/groups/list', { expect: 200 });
  assert.ok(groups.body.data.some((x) => x.group_name === `IT Group2 ${suffix}`));
  const card = await request('/dashboard_cards/create', { method: 'POST', body: { title: `IT Card ${suffix}`, access_url: 'https://example.com', internal_url: 'http://192.168.1.10:8080', icon_type: 'remote', icon_value: 'https://example.com/icon.png', group_id: g.id, priority: 15, show_on_homepage: true, open_in_new_tab: true }, expect: 200 });
  assert.equal(card.body.success, true);
  const cardId = card.body.data.id;
  assert.ok(card.body.data.group_id !== null, 'card group persisted');
  const meta = await request('/metadata/list?all=true', { expect: 200 });
  assert.ok(meta.body.data.some((x) => x.id === cardId));
  const nav = await request('/dashboard/navigation?include_hidden=false', { expect: 200 });
  assert.equal(nav.body.data.cache_ready, true);
  assert.ok(nav.body.data.cards.some((x) => x.id === cardId));
  await request(`/dashboard_cards/update/${cardId}`, { method: 'POST', body: { title: `IT Card2 ${suffix}`, access_url: 'https://example.org', icon_type: 'local', icon_value: 'default.svg', open_in_new_tab: false, priority: 16 }, expect: 200 });
  await request('/pinned/containers', { method: 'POST', body: { title: `pin-${suffix}` }, expect: 200 });
  let pins = await request('/pinned/containers', { expect: 200 });
  assert.ok(pins.body.data.some((x) => x.title === `pin-${suffix}`));
  await request(`/pinned/containers/${encodeURIComponent('pin-' + suffix)}`, { method: 'DELETE', expect: 200 });
  await request(`/dashboard_cards/delete/${cardId}`, { method: 'POST', expect: 200 });
  await request(`/groups/${g.id}`, { method: 'DELETE', expect: 200 });
  const dashboard = await request('/system/settings/dashboard', { expect: 200 });
  assert.ok(dashboard.body.page_max_width === 1280 || dashboard.body.data?.page_max_width === 1280);
  const page = await request('/system/settings/page_settings', { expect: 200 });
  assert.equal((page.body.data || page.body).page_title, 'DockWer');
  const backup = await request('/system/backup', { raw: true, expect: 200 });
  assert.equal(backup.buf.subarray(0, 2).toString(), 'PK');
});

await step('Docker daemon config and theme contract parity', async () => {
  const theme = await request('/system/theme', { expect: 200 });
  assert.equal(theme.body, 'dark');
  const daemon = await request('/docker_daemon/config', { expect: 200 });
  assert.equal(daemon.body.success, true);
  assert.ok(Array.isArray(daemon.body.data.registry_mirrors));
  const saved = await request('/docker_daemon/config', {
    method: 'POST',
    body: { registry_mirrors: [{ url: 'https://mirror.example.test' }], proxy: { enabled: false } },
    expect: 200,
  });
  assert.equal(saved.body.success, true);
  const after = await request('/docker_daemon/config', { expect: 200 });
  assert.equal(after.body.data.registry_mirrors[0].url, 'https://mirror.example.test');
  const savedNotify = await request('/system/save_settings', {
    method: 'POST',
    body: { name: 'notify_config', settings: { telegram: { bot_token: '123456:TEST-TOKEN', chat_id: '424242', switch: true, user_id: '424242' } } },
    expect: 200,
  });
  assert.equal(savedNotify.body.success, true);
  const notify = await request('/system/settings/notify_config', { expect: 200 });
  assert.equal(notify.body.telegram.bot_token, '123456:TEST-TOKEN');
  assert.equal(notify.body.telegram.chat_id, '424242');
});

if (process.env.DOCKWER_NODE_URL && process.env.DOCKWER_NODE_TOKEN) {
  await step('Agent full remote node: token auth, HTTP proxy and WebSocket terminal proxy', async () => {
    const created = await request('/agent_management', {
      method: 'POST',
      body: { name: `IT Node ${suffix}`, remote_address: process.env.DOCKWER_NODE_URL, token: process.env.DOCKWER_NODE_TOKEN, enabled: true, type: 'free' },
      expect: 200,
    });
    assert.equal(created.body.success, true);
    const agentId = created.body.data.id;
    const list = await request('/agent_management', { expect: 200 });
    const node = list.body.data.find((a) => a.id === agentId);
    assert.ok(node);
    assert.equal(node.online, true, `node should be online: ${JSON.stringify(node)}`);
    const tested = await request(`/agent_management/${agentId}/test`, { method: 'POST', body: {}, expect: 200 });
    assert.equal(tested.body.data.reachable, true);
    assert.equal(tested.body.data.authenticated, true);
    const stats = await request(`/agents/${agentId}/system/stats`, { expect: 200 });
    assert.equal(stats.body.success, true);
    assert.ok(stats.body.data.memory_total > 0);
    const containers = await request(`/agents/${agentId}/containers/list?all=true`, { expect: 200 });
    assert.equal(containers.body.success, true);
    assert.ok(Array.isArray(containers.body.data));
    const dashboard = await request(`/agents/${agentId}/system/settings/dashboard`, { expect: 200 });
    assert.equal((dashboard.body.data || dashboard.body).page_max_width, 1280);
    const term = await wsCollect(`/api/v1/agents/${agentId}/ssh/terminal?token=${encodeURIComponent(token)}&shell=${encodeURIComponent('/bin/sh')}`, {
      closeAfter: 4500,
      send: [{ delay: 700, text: 'echo NODE_WS_OK; exit\n' }],
      closeOnText: 'NODE_WS_OK',
    });
    assert.ok(term.includes('NODE_WS_OK'), `remote agent terminal output: ${term.slice(0, 400)}`);
    const del = await request(`/agent_management/${agentId}`, { method: 'DELETE', expect: 200 });
    assert.equal(del.body.success, true);
  });
}

console.log(`\n${results.filter((r) => r.ok).length}/${results.length} real-Docker steps passed`);
