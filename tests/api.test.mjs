import assert from 'node:assert/strict';
import WebSocket from 'ws';

const base = process.env.DOCKWER_URL || 'http://127.0.0.1:9028';
const results = [];
let token = '';
let authHeader = {};

async function api(path, { method = 'GET', body, form, headers = {}, raw = false, expect } = {}) {
  const init = { method, headers: { ...authHeader, ...headers } };
  if (form) init.body = form;
  else if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = typeof body === 'string' ? body : JSON.stringify(body);
  }
  const res = await fetch(base + path, init);
  const out = raw ? Buffer.from(await res.arrayBuffer()) : await res.json().catch(() => null);
  if (expect !== undefined) assert.equal(res.status, expect, `${method} ${path} -> ${res.status}: ${raw ? '' : JSON.stringify(out)}`);
  return { status: res.status, body: out, headers: res.headers, res };
}
async function step(name, fn) {
  const t = Date.now();
  try {
    await fn();
    results.push({ name, ok: true });
    console.log(`  ✔ ${name} (${Date.now() - t}ms)`);
  } catch (err) {
    results.push({ name, ok: false, error: err.message });
    console.error(`  ✘ ${name}: ${err.message}`);
    throw err;
  }
}

async function readStream(path, timeoutMs = 15000, stopOn = '"done"') {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), timeoutMs);
  let text = '';
  try {
    const res = await fetch(base + path, { headers: authHeader, signal: ctrl.signal });
    assert.equal(res.status, 200, `stream ${path} status ${res.status}`);
    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      text += decoder.decode(value, { stream: true });
      if (stopOn && text.includes(stopOn)) { ctrl.abort(); break; }
    }
  } catch (err) {
    if (err.name !== 'AbortError') throw err;
  } finally { clearTimeout(timer); }
  return text;
}

async function awaitTask(path, timeoutMs = 12000) {
  const raw = await readStream(`${path}?token=${encodeURIComponent(token)}`, timeoutMs, '"type":"done"');
  const events = [];
  for (const line of raw.split(/\r?\n/)) {
    if (!line.startsWith('data: ')) continue;
    try { events.push(JSON.parse(line.slice(6))); } catch {}
  }
  const done = events.find((e) => e.type === 'done');
  assert.ok(done, `task stream did not finish: ${raw.slice(-300)}`);
  assert.equal(done.data.status, 'completed', `task failed: ${JSON.stringify(done)}`);
  assert.ok(events.some((e) => e.type === 'log'), 'task emitted no logs');
  return events;
}

function wsCollect(path, { send = [], closeAfter = 3500 } = {}) {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(`ws://127.0.0.1:9028${path}`);
    let output = '';
    const timer = setTimeout(() => { try { ws.close(); } catch {} }, closeAfter);
    ws.on('open', () => {
      send.forEach(({ delay, text }) => setTimeout(() => { if (ws.readyState === WebSocket.OPEN) ws.send(text); }, delay));
    });
    ws.on('message', (d) => { output += d.toString(); });
    ws.on('close', () => { clearTimeout(timer); resolve(output); });
    ws.on('error', (err) => { clearTimeout(timer); reject(err); });
  });
}

console.log(`\nDockWer API test suite → ${base}\n`);

await step('登录：错误密码返回 401，正确密码签发 JWT', async () => {
  const bad = await api('/api/login', { method: 'POST', body: { username: 'admin', password: 'wrong-password' } });
  assert.equal(bad.status, 401);
  const good = await api('/api/login', { method: 'POST', body: { username: 'admin', password: 'password' } });
  assert.equal(good.status, 200);
  assert.equal(good.body.username, 'admin');
  assert.ok(good.body.token.split('.').length === 3);
  token = good.body.token;
  authHeader = { Authorization: `Bearer ${token}` };
  const unauth = await fetch(base + '/api/v1/user/info');
  assert.equal(unauth.status, 401);
  // FastAPI-style multipart login used by the compiled client.
  const form = new FormData(); form.append('username', 'admin'); form.append('password', 'password');
  const login2 = await api('/api/v1/login/access-token', { method: 'POST', form, expect: 200 });
  assert.ok(login2.body.access_token && login2.body.username === 'admin');
});

let containers;
await step('用户 / 主题 / 公共设置', async () => {
  const info = await api('/api/v1/user/info', { expect: 200 });
  assert.equal(info.body.data.username, 'admin');
  assert.ok(['Basic', 'Standard', 'Master', 'Professional'].includes(info.body.data.level));
  const theme = await fetch(base + '/api/v1/system/theme').then((r) => r.json());
  assert.ok(['dark', 'light', 'auto'].includes(theme));
  const page = await fetch(base + '/api/v1/system/settings/page_settings').then((r) => r.json());
  assert.equal(page.page_title, 'DockWer');
  const version = await fetch(base + '/api/v1/system/app_version').then((r) => r.text());
  assert.match(version, /DockWer/);
  const avatar = await fetch(base + '/api/v1/user/avatar', { headers: authHeader });
  assert.equal(avatar.status, 200);
  assert.match(avatar.headers.get('content-type') || '', /image/);
});

await step('仪表盘导航返回 groups + cards，并带 container_base_url', async () => {
  const nav = await api('/api/v1/dashboard/navigation?include_hidden=false', { expect: 200 });
  assert.ok(Array.isArray(nav.body.data.groups) && nav.body.data.groups.length >= 8);
  assert.ok(Array.isArray(nav.body.data.cards) && nav.body.data.cards.length >= 10);
  assert.equal(nav.body.data.cache_ready, true);
  assert.ok(nav.body.data.cards.every((c) => c.group_id !== undefined && c.show_on_homepage === true));
  assert.ok(nav.body.data.cards.some((c) => c.card_type === 'custom_card'));
  assert.ok('container_base_url' in nav.body.data);
  const meta = await api('/api/v1/metadata/list?all=true', { expect: 200 });
  assert.ok(meta.body.data.length > nav.body.data.cards.length);
  assert.ok(meta.body.data.some((m) => m.show_on_homepage === false));
});

await step('容器列表、详情、批量统计', async () => {
  const list = await api('/api/v1/containers/list?all=true', { expect: 200 });
  containers = list.body.data;
  assert.ok(containers.length >= 15);
  const jelly = containers.find((c) => c.name === 'jellyfin');
  assert.ok(jelly);
  assert.equal(typeof jelly.cpu_percent, 'number');
  assert.equal(typeof jelly.memory_usage, 'number');
  assert.ok(jelly.icon_url === 'jellyfin.svg', `icon_url should be a bare filename, got ${jelly.icon_url}`);
  const detail = await api(`/api/v1/containers/${jelly.id}`, { expect: 200 });
  assert.ok(detail.body.data.Config.Env.length > 0);
  assert.ok(detail.body.data.HostConfig.Binds.length > 0);
  assert.ok(detail.body.data.Mounts.length > 0);
  assert.ok(detail.body.data.NetworkSettings.Networks.bridge);
  const stats = await api('/api/v1/containers/stats/batch', { method: 'POST', body: { container_ids: [jelly.id] }, expect: 200 });
  assert.equal(typeof stats.body.data[jelly.id].cpu_percent, 'number');
  assert.equal(typeof stats.body.data[jelly.id].memory_usage, 'number');
});

await step('容器启停、置顶、自定义设置、元数据批量更新', async () => {
  const lab = containers.find((c) => c.name === 'certbot');
  let r = await api(`/api/v1/containers/${lab.id}/action`, { method: 'POST', body: { action: 'start' }, expect: 200 });
  assert.equal(r.body.success, true);
  let list = await api('/api/v1/containers/list', { expect: 200 });
  assert.equal(list.body.data.find((c) => c.id === lab.id).status, 'running');
  await api(`/api/v1/containers/by-name/${lab.name}/action`, { method: 'POST', body: { action: 'stop' }, expect: 200 });
  list = await api('/api/v1/containers/list', { expect: 200 });
  assert.equal(list.body.data.find((c) => c.id === lab.id).status, 'exited');
  await api('/api/v1/pinned/containers', { method: 'POST', body: { title: 'grafana' }, expect: 200 });
  let pinned = await api('/api/v1/pinned/containers', { expect: 200 });
  assert.ok(pinned.body.data.some((p) => p.title === 'grafana'));
  await api('/api/v1/pinned/containers/grafana', { method: 'DELETE', expect: 200 });
  const graf = containers.find((c) => c.name === 'grafana');
  const originalTitle = graf.title;
  r = await api(`/api/v1/containers/${graf.id}/settings`, { method: 'POST', body: { title: 'Grafana · 监控中心', access_url: 'http://localhost:3000', icon_type: 'local', icon_value: 'grafana.svg', show_on_homepage: true, open_in_new_tab: true }, expect: 200 });
  assert.equal(r.body.data.new_name, 'grafana');
  list = await api('/api/v1/containers/list', { expect: 200 });
  assert.equal(list.body.data.find((c) => c.id === graf.id).title, 'Grafana · 监控中心');
  assert.equal(list.body.data.find((c) => c.id === graf.id).icon_url, 'grafana.svg');
  await api(`/api/v1/containers/${graf.id}/settings`, { method: 'POST', body: { title: originalTitle, icon_type: 'local', icon_value: 'grafana.svg' }, expect: 200 });
  const md = await api('/api/v1/metadata/batch', { method: 'POST', body: { updates: [{ container_id: graf.id, settings: { priority: 95, icon_type: 'local', icon_value: 'grafana.svg' } }] }, expect: 200 });
  assert.deepEqual(md.body.data.failed, []);
});

await step('容器更新任务（SSE 日志 + 镜像变更）', async () => {
  const jelly = (await api('/api/v1/containers/list', { expect: 200 })).body.data.find((c) => c.name === 'jellyfin');
  const before = jelly.image;
  const target = before.includes('10.10.4') ? 'jellyfin/jellyfin:10.10.3' : 'jellyfin/jellyfin:10.10.4';
  const r = await api(`/api/v1/containers/${jelly.id}/update`, { method: 'POST', body: { pull_image: true, remove_old: true, target_image: target }, expect: 200 });
  assert.ok(r.body.data.task_id);
  await awaitTask(`/api/v1/tasks/${r.body.data.task_id}/stream`);
  const after = (await api('/api/v1/containers/list', { expect: 200 })).body.data.find((c) => c.id === jelly.id);
  assert.equal(after.image, target);
  assert.equal(after.status, 'running');
});

await step('Docker Run：解析并流式创建一个新容器，随后批量删除', async () => {
  const cname = `whoami-api-${Date.now().toString(36)}`;
  const cmd = `docker run -d --name ${cname} -p 8099:80 -e APP_ENV=test traefik/whoami:latest`;
  const r = await api('/api/v1/containers/create-from-docker-run', { method: 'POST', body: { docker_run_command: cmd }, expect: 200 });
  const events = await awaitTask(`/api/v1/containers/tasks/${r.body.data.task_id}/stream`);
  assert.ok(events.some((e) => e.type === 'log' && /创建完成|Created|created/.test(String(e.data || ''))));
  const created = (await api('/api/v1/containers/list', { expect: 200 })).body.data.find((c) => c.name === cname);
  assert.ok(created, 'container not created');
  assert.equal(created.ports['80/tcp'], '8099');
  assert.match(created.env.join(';'), /APP_ENV=test/);
  const detail = await api(`/api/v1/containers/${created.id}`, { expect: 200 });
  assert.equal(detail.body.data.Config.Env.includes('APP_ENV=test'), true);
  await api('/api/v1/containers/batch', { method: 'POST', body: { container_ids: [created.id], action: 'remove', remove_image: false }, expect: 200 });
  const gone = (await api('/api/v1/containers/list', { expect: 200 })).body.data.find((c) => c.id === created.id);
  assert.equal(gone, undefined);
});

await step('容器转 Compose YAML', async () => {
  const jelly = (await api('/api/v1/containers/list', { expect: 200 })).body.data.find((c) => c.name === 'jellyfin');
  const r = await api(`/api/v1/containers/${jelly.id}/to-compose`, { expect: 200 });
  assert.match(r.body.data.compose_content, /services:/);
  assert.match(r.body.data.compose_content, /image: jellyfin\/jellyfin/);
  assert.match(r.body.data.compose_content, /container_name: jellyfin/);
});

let composeName;
await step('Compose：列表 / 详情 / 公共环境变量 / 替换预览（不破坏服务名）', async () => {
  const list = await api('/api/v1/compose/list', { expect: 200 });
  assert.ok(list.body.data.length >= 6);
  const detail = await api('/api/v1/compose/media-stack', { expect: 200 });
  assert.ok(detail.body.data.config.includes('services:'));
  assert.ok(detail.body.data.env_content.includes('JELLYFIN_PORT=8096'));
  const pub = await api('/api/v1/compose/public-env', { expect: 200 });
  assert.ok(pub.body.data.content.includes('MEDIA_ROOT=/volume1/media'));
  const preview = await api('/api/v1/compose/env-replace/preview', { method: 'POST', body: { project_names: ['media-stack', 'immich'] }, expect: 200 });
  const media = preview.body.data.find((p) => p.project_name === 'media-stack');
  assert.ok(media.replacements.some((x) => x.env_key === 'MEDIA_ROOT' && x.new_value === '${MEDIA_ROOT}'));
  for (const p of preview.body.data) for (const rep of p.replacements) {
    assert.notEqual(rep.old_value.toLowerCase(), p.project_name.toLowerCase(), 'must never replace the project name itself');
    assert.notEqual(rep.env_key, 'DB_DATABASE_NAME');
  }
});

await step('Compose：创建 / 编辑配置与环境变量 / 图标 / 启停任务 / 批量 / 删除', async () => {
  composeName = `api-demo-${Date.now().toString(36)}`;
  const yaml = `name: ${composeName}\nservices:\n  app:\n    image: nginx:1.27-alpine\n    container_name: ${composeName}-app\n    ports:\n      - "8188:80"\n`;
  let r = await api('/api/v1/compose/create', { method: 'POST', body: { name: composeName, content: yaml, environment: { TZ: 'Asia/Shanghai', DEMO_FLAG: 'yes' } }, expect: 200 });
  assert.equal(r.body.success, true);
  let list = await api('/api/v1/compose/list', { expect: 200 });
  assert.ok(list.body.data.some((p) => p.name === composeName));
  await api(`/api/v1/compose/${composeName}/config`, { method: 'POST', body: { name: composeName, path: `/opt/compose/${composeName}`, content: yaml + '    restart: unless-stopped\n' }, expect: 200 });
  await api(`/api/v1/compose/${composeName}/env`, { method: 'POST', body: { env_content: 'TZ=Asia/Shanghai\nDEMO_FLAG=yes\n' }, expect: 200 });
  await api(`/api/v1/compose/${composeName}/settings`, { method: 'POST', body: { icon_type: 'local', icon_value: 'compose.svg' }, expect: 200 });
  const detail = await api(`/api/v1/compose/${composeName}`, { expect: 200 });
  assert.equal(detail.body.data.icon_url, 'compose.svg');
  assert.match(detail.body.data.config, /restart: unless-stopped/);
  r = await api(`/api/v1/compose/${composeName}/start`, { method: 'POST', expect: 200 });
  await awaitTask(`/api/v1/tasks/${r.body.data.task_id}/stream`);
  let list2 = await api('/api/v1/compose/list', { expect: 200 });
  assert.equal(list2.body.data.find((p) => p.name === composeName).status, 'running');
  r = await api(`/api/v1/compose/${composeName}/restart`, { method: 'POST', expect: 200 });
  await awaitTask(`/api/v1/tasks/${r.body.data.task_id}/stream`);
  r = await api(`/api/v1/compose/${composeName}/stop`, { method: 'POST', expect: 200 });
  await awaitTask(`/api/v1/tasks/${r.body.data.task_id}/stream`);
  let list3 = await api('/api/v1/compose/list', { expect: 200 });
  assert.equal(list3.body.data.find((p) => p.name === composeName).status, 'stopped');
  await api('/api/v1/compose/batch', { method: 'POST', body: { project_names: [composeName], action: 'start' }, expect: 200 });
  let list4 = await api('/api/v1/compose/list', { expect: 200 });
  assert.equal(list4.body.data.find((p) => p.name === composeName).status, 'running');
  await api(`/api/v1/compose/${composeName}`, { method: 'DELETE', params: '', expect: 200 });
  const list5 = await api('/api/v1/compose/list', { expect: 200 });
  assert.ok(!list5.body.data.some((p) => p.name === composeName));
  const containersAfter = await api('/api/v1/containers/list', { expect: 200 });
  assert.ok(!containersAfter.body.data.some((c) => c.compose_project === composeName));
});

await step('Compose 备份 ZIP 与公共环境变量保存', async () => {
  const original = (await api('/api/v1/compose/public-env', { expect: 200 })).body.data.content;
  await api('/api/v1/compose/public-env', { method: 'POST', body: { content: original + '\nDOCKWER_TEST_MARK=1\n' }, expect: 200 });
  const pub = await api('/api/v1/compose/public-env', { expect: 200 });
  assert.ok(pub.body.data.content.includes('DOCKWER_TEST_MARK=1'));
  await api('/api/v1/compose/public-env', { method: 'POST', body: { content: original }, expect: 200 });
  const r = await api('/api/v1/compose/backup', { raw: true, expect: 200 });
  assert.ok(r.body.length > 500);
  assert.equal(r.body[0], 0x50); assert.equal(r.body[1], 0x4b); // ZIP magic
});

await step('镜像：拉取任务 / 列表 / 批量删除 / 清理', async () => {
  const ref = `dockwer-api-test-${Date.now()}:latest`;
  let r = await api('/api/v1/images/pull', { method: 'POST', body: { image_ref: ref }, expect: 200 });
  await awaitTask(`/api/v1/tasks/${r.body.data.task_id}/stream`);
  let imgs = await api('/api/v1/images/list', { expect: 200 });
  const created = imgs.body.data.find((im) => im.name === ref.split(':')[0]);
  assert.ok(created);
  r = await api('/api/v1/images/batch-delete?force=false', { method: 'POST', body: [created.id], expect: 200 });
  assert.equal(r.body.data.success_count, 1);
  r = await api('/api/v1/images/prune?prune_type=dangling', { method: 'POST', body: {}, expect: 200 });
  assert.equal(r.body.success, true);
});

let networkId, volumeName;
await step('网络：创建 / 详情 / 删除', async () => {
  networkId = `dockwer-test-${Date.now().toString(36)}`;
  await api('/api/v1/networks/create', { method: 'POST', body: { name: networkId, driver: 'bridge', subnet: '172.28.0.0/16', gateway: '172.28.0.1' }, expect: 200 });
  const detail = await api(`/api/v1/networks/${networkId}`, { expect: 200 });
  assert.equal(detail.body.data.Name, networkId);
  assert.equal(detail.body.data.IPAM.Config[0].Subnet, '172.28.0.0/16');
  const list = await api('/api/v1/networks/list', { expect: 200 });
  assert.ok(list.body.data.some((n) => n.name === networkId));
  await api(`/api/v1/networks/${networkId}`, { method: 'DELETE', expect: 200 });
});

await step('存储卷：创建 / 详情 / 批量清理', async () => {
  volumeName = `dockwer_test_vol_${Date.now().toString(36)}`;
  await api('/api/v1/volumes/create', { method: 'POST', body: { name: volumeName, driver: 'local', labels: { app: 'dockwer-test' } }, expect: 200 });
  const detail = await api(`/api/v1/volumes/${volumeName}`, { expect: 200 });
  assert.equal(detail.body.data.Mountpoint, `/var/lib/docker/volumes/${volumeName}/_data`);
  await api('/api/v1/volumes/batch', { method: 'POST', body: { volume_ids: [volumeName], action: 'remove' }, expect: 200 });
  const list = await api('/api/v1/volumes/list', { expect: 200 });
  assert.ok(!list.body.data.some((v) => v.name === volumeName));
  const prune = await api('/api/v1/volumes/prune', { method: 'POST', expect: 200 });
  assert.equal(prune.body.success, true);
});

let agentId;
await step('Agent：列表 / 创建 / 测试 / 修改 / 排序 / 流量 / 系统监控 / 删除', async () => {
  let list = await api('/api/v1/agent_management', { expect: 200 });
  assert.ok(list.body.data.length >= 3);
  agentId = `agent-api-${Date.now().toString(36)}`;
  await api('/api/v1/agent_management', { method: 'POST', body: { id: agentId, name: 'API 测试节点', remote_address: 'http://10.0.0.9:19029', homepage: '', token: 'secret-token', enabled: true, type: 'paid', meta: JSON.stringify({ price: 5, currency: '$', billing_cycle: 30, traffic_limit: 21 * 1024 ** 3, traffic_limit_type: 'sum' }) }, expect: 200 });
  const test = await api(`/api/v1/agent_management/${agentId}/test`, { method: 'POST', expect: 200 });
  assert.equal(test.body.data.reachable, true); assert.equal(test.body.data.authenticated, true);
  await api(`/api/v1/agent_management/${agentId}`, { method: 'PUT', body: { name: 'API 测试节点（已更新）', remote_address: 'http://10.0.0.10:19029', enabled: true, type: 'free', meta: JSON.stringify({ price: 0 }) }, expect: 200 });
  await api('/api/v1/agent_management/orders/batch', { method: 'POST', body: { updates: [{ id: agentId, order: 9 }] }, expect: 200 });
  const list2 = await api('/api/v1/agent_management', { expect: 200 });
  const created = list2.body.data.find((a) => a.id === agentId);
  assert.equal(created.name, 'API 测试节点（已更新）'); assert.equal(created.order, 9);
  const today = new Date().toISOString().slice(0, 10);
  const stats = await api(`/api/v1/agent_management/${agentId}/traffic/stats?start_date=${today}&end_date=${today}`, { expect: 200 });
  assert.ok(stats.body.data.download_bytes > 0);
  const daily = await api(`/api/v1/agent_management/${agentId}/traffic/daily?start_date=${today}&end_date=${today}`, { expect: 200 });
  assert.equal(daily.body.data.upload.length, 1);
  const sys = await api(`/api/v1/agents/${agentId}/system/stats`, { expect: 200 });
  assert.ok(sys.body.data.cpu_percent > 0 && sys.body.data.memory_total > 0);
  const upd = await api(`/api/v1/agent_management/${agentId}/containers/update`, { method: 'POST', expect: 200 });
  assert.ok(upd.body.data.task_id);
  const batch = await api('/api/v1/agent_management/containers/batch-update', { method: 'POST', body: { agent_ids: [agentId] }, expect: 200 });
  assert.ok(batch.body.data.task_id);
  await api(`/api/v1/agent_management/${agentId}`, { method: 'DELETE', expect: 200 });
});

await step('分组 CRUD 与优先级', async () => {
  const created = await api('/api/v1/groups/create', { method: 'POST', body: { group_name: `测试分组-${Date.now()}`, icon: 'mdi-test-tube', icon_color: 'info', hidden: false }, expect: 200 });
  const gid = created.body.data.id;
  await api(`/api/v1/groups/${gid}`, { method: 'PUT', body: { new_name: `测试分组-已改-${gid}`, new_color: '', icon_color: 'success', hidden: true }, expect: 200 });
  await api('/api/v1/groups/priorities/batch', { method: 'POST', body: { updates: [{ group_id: gid, priority: 8 }] }, expect: 200 });
  const list = await api('/api/v1/groups/list', { expect: 200 });
  const g = list.body.data.find((x) => x.id === gid);
  assert.equal(g.priority, 8); assert.equal(g.hidden, true);
  await api(`/api/v1/groups/${gid}`, { method: 'DELETE', expect: 200 });
});

await step('自定义卡片 CRUD（仪表盘）', async () => {
  const title = `测试卡片-${Date.now()}`;
  const created = await api('/api/v1/dashboard_cards/create', { method: 'POST', body: { title, access_url: 'http://localhost:65530', internal_url: 'http://127.0.0.1:65530', show_on_homepage: true, open_in_new_tab: true, icon_type: 'local', icon_value: 'default.svg', group_id: 7, priority: 77 }, expect: 200 });
  const id = created.body.data.id;
  assert.ok(id.startsWith('custom_'));
  const nav = await api('/api/v1/dashboard/navigation?include_hidden=false', { expect: 200 });
  assert.ok(nav.body.data.cards.some((c) => c.id === id && c.title === title));
  await api(`/api/v1/dashboard_cards/update/${id}`, { method: 'POST', body: { title: title + '-更新', access_url: 'http://localhost:65531', icon_type: 'local', icon_value: 'default.svg', show_on_homepage: false, priority: 78 }, expect: 200 });
  const nav2 = await api('/api/v1/dashboard/navigation?include_hidden=false', { expect: 200 });
  assert.ok(!nav2.body.data.cards.some((c) => c.id === id));
  await api(`/api/v1/dashboard_cards/delete/${id}`, { method: 'POST', expect: 200 });
});

let testIcon;
await step('图标：列表 / 上传 / URL 下载 / 匹配 / 抓取网页图标 / 删除', async () => {
  const list = await api('/api/v1/icons/local/list', { expect: 200 });
  assert.ok(list.body.data.icons.length >= 18);
  const svg = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#0d9488"/><text x="32" y="42" font-size="32" text-anchor="middle" fill="white">T</text></svg>';
  const form = new FormData(); form.append('file', new Blob([svg], { type: 'image/svg+xml' }), 'api-test-icon.svg');
  const up = await api('/api/v1/icons/local/upload', { method: 'POST', form, expect: 200 });
  testIcon = up.body.data.filename; assert.match(testIcon, /^api-test-icon.*\.svg$/);
  const pub = await fetch(base + `/api/v1/icons/local/${testIcon}`);
  assert.equal(pub.status, 200); assert.match(pub.headers.get('content-type') || '', /svg/);
  const dl = await api('/api/v1/icons/download-from-url', { method: 'POST', body: { url: `${base}/favicon.png` }, expect: 200 });
  assert.ok(dl.body.data.filename.endsWith('.png'));
  const fetched = await api('/api/v1/icons/fetch-from-url', { method: 'POST', body: { url: `${base}/favicon.png` }, expect: 200 });
  assert.equal(fetched.body.data.icons.length, 1);
  const match = await api('/api/v1/icons/match', { method: 'POST', body: ['jellyfin', 'grafana', 'something-unmatched-xyz'], expect: 200 });
  assert.equal(match.body.data.matches.find((m) => m.container_name === 'jellyfin').matched_icon.name, 'jellyfin.svg');
  assert.equal(match.body.data.matches.find((m) => m.container_name === 'something-unmatched-xyz').matched_icon, null);
  const del = await api('/api/v1/icons/local/batch-delete', { method: 'POST', body: { icon_names: [testIcon, dl.body.data.filename] }, expect: 200 });
  assert.equal(del.body.data.deleted.length, 2);
});

let testBg;
await step('背景：列表 / 当前背景 / 上传 / 切换 / 删除 / 恢复', async () => {
  const list = await api('/api/v1/backgrounds/local/list', { expect: 200 });
  assert.ok(list.body.data.backgrounds.length >= 3);
  const before = await api('/api/v1/backgrounds/current?is_mobile=false', { expect: 200 });
  const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="64" height="36"><rect width="64" height="36" fill="#123456"/></svg>';
  const form = new FormData(); form.append('files', new Blob([svg], { type: 'image/svg+xml' }), 'api-bg-test.svg');
  const up = await api('/api/v1/backgrounds/local/batch-upload', { method: 'POST', form, expect: 200 });
  testBg = up.body.data.uploaded[0]; assert.ok(testBg);
  const bg = await fetch(base + `/api/v1/backgrounds/local/${testBg}`);
  assert.equal(bg.status, 200);
  await api('/api/v1/backgrounds/current', { method: 'POST', body: { background_name: testBg, is_mobile: false }, expect: 200 });
  let cur = await api('/api/v1/backgrounds/current?is_mobile=false', { expect: 200 });
  assert.equal(cur.body.data.background_name, testBg);
  await api('/api/v1/backgrounds/current', { method: 'POST', body: { background_name: before.body.data.background_name, is_mobile: false }, expect: 200 });
  await api('/api/v1/backgrounds/local/batch-delete', { method: 'POST', body: [testBg], expect: 200 });
  cur = await api('/api/v1/backgrounds/current?is_mobile=false', { expect: 200 });
  assert.equal(cur.body.data.background_name, before.body.data.background_name);
});

await step('文件管理：列表 / 设置 / 默认目录 / 收藏夹 / 目录与文件 CRUD', async () => {
  await api('/api/v1/finder/settings', { method: 'POST', body: { show_hidden_files: false }, expect: 200 });
  assert.equal((await api('/api/v1/finder/settings', { expect: 200 })).body.data.show_hidden_files, false);
  await api('/api/v1/finder/default_dir', { method: 'POST', body: { default_dir: '/documents' }, expect: 200 });
  assert.equal((await api('/api/v1/finder/default_dir', { expect: 200 })).body.data.default_dir, '/documents');
  await api('/api/v1/finder/default_dir', { method: 'POST', body: { default_dir: '' }, expect: 200 });
  await api('/api/v1/system/save_settings', { method: 'POST', body: { name: 'favorite_directory', settings: [{ name: 'documents', path: '/documents' }] }, expect: 200 });
  const fav = await api('/api/v1/system/settings/favorite_directory', { expect: 200 });
  assert.equal(fav.body[0].path, '/documents');
  const root = await api('/api/v1/finder/listfile?path=/&show_hidden=false', { expect: 200 });
  assert.ok(Array.isArray(root.body) && root.body.some((f) => f.name === 'documents'));
  const initial = await api('/api/v1/finder/initial_dirs?show_hidden=false', { expect: 200 });
  assert.ok(initial.body.data.files.length > 0 && initial.body.data.segments[0].path === '/');
  const dir = `/api-file-test-${Date.now()}`;
  await api(`/api/v1/finder/mkdir?path=${encodeURIComponent(dir)}`, { expect: 200 });
  const content = '# DockWer API 测试\n\n内容写入测试。\n';
  await api(`/api/v1/finder/writefile`, { method: 'POST', body: { path: dir + '/note.md', content }, expect: 200 }).catch(async () => {
    // writefile requires an existing file; create via upload first.
    const form = new FormData(); form.append('file', new Blob([content], { type: 'text/markdown' }), 'note.md'); form.append('target_path', dir);
    await api('/api/v1/finder/upload', { method: 'POST', form, expect: 200 });
  });
  const rd = await api(`/api/v1/finder/readfile?path=${encodeURIComponent(dir + '/note.md')}`, { expect: 200 });
  assert.ok((rd.body.content || rd.body.data || '').includes('DockWer API 测试'));
  const updated = '# 已更新\n';
  await api('/api/v1/finder/writefile', { method: 'POST', body: { path: dir + '/note.md', content: updated }, expect: 200 });
  const rd2 = await api(`/api/v1/finder/readfile?path=${encodeURIComponent(dir + '/note.md')}`, { expect: 200 });
  assert.equal(rd2.body.content, updated);
  // Upload a second file for copy/move/rename/zip tests.
  const form = new FormData(); form.append('file', new Blob(['binary-data'], { type: 'application/octet-stream' }), 'sample.bin'); form.append('target_path', dir);
  await api('/api/v1/finder/upload', { method: 'POST', form, expect: 200 });
  await api(`/api/v1/finder/rename?path=${encodeURIComponent(dir + '/sample.bin')}&new_name=sample-renamed.bin`, { expect: 200 });
  await api('/api/v1/finder/paste', { method: 'POST', body: { source_path: dir + '/note.md', target_path: '/documents', operation: 'copy' }, expect: 200 });
  const dl = await api(`/api/v1/finder/download?path=${encodeURIComponent(dir + '/note.md')}&token=${encodeURIComponent(token)}`, { raw: true, expect: 200 });
  assert.equal(dl.body.toString(), updated);
  const zip = await api('/api/v1/finder/download-batch?token=' + encodeURIComponent(token), { method: 'POST', body: { paths: [dir] }, raw: true, expect: 200 });
  assert.equal(zip.body[0], 0x50); assert.equal(zip.body[1], 0x4b);
  const img = await fetch(base + `/api/v1/finder/preview?path=${encodeURIComponent('/does/not/exist.png')}`, { headers: authHeader });
  assert.equal(img.status, 404);
  await api(`/api/v1/finder/delete?path=${encodeURIComponent(dir)}`, { expect: 200 });
  const gone = await api(`/api/v1/finder/listfile?path=${encodeURIComponent(dir)}`, { expect: 404 });
  assert.equal(gone.status, 404);
  // Clean up the copied note in documents.
  await api(`/api/v1/finder/delete?path=${encodeURIComponent('/documents/note.md')}`, { expect: 200 });
});

await step('文件管理：预览真实 PNG 并验证路径越界防护', async () => {
  const form = new FormData(); form.append('file', new Blob([Buffer.from([0x89,0x50,0x4e,0x47,0x0d,0x0a,0x1a,0x0a])], { type: 'image/png' }), 'tiny.png'); form.append('target_path', '/documents');
  await api('/api/v1/finder/upload', { method: 'POST', form, expect: 200 });
  const res = await fetch(base + '/api/v1/finder/preview?path=' + encodeURIComponent('/documents/tiny.png'), { headers: authHeader });
  assert.equal(res.status, 200); assert.match(res.headers.get('content-type') || '', /png/);
  await api('/api/v1/finder/delete?path=' + encodeURIComponent('/documents/tiny.png'), { expect: 200 });
  const bad = await api('/api/v1/finder/listfile?path=' + encodeURIComponent('/../../etc'));
  assert.ok([400, 404].includes(bad.status), 'traversal path must not resolve outside the virtual root');
  assert.ok(!JSON.stringify(bad.body).includes('passwd'));
});

await step('Docker 设置 / 通知设置 / 主题 / 搜索设置 / 网络配置', async () => {
  let s = await api('/api/v1/system/settings/docker_settings', { expect: 200 });
  const original = { ...s.body };
  await api('/api/v1/system/save_settings', { method: 'POST', body: { name: 'docker_settings', settings: { ...original, container_base_url: 'http://localhost:9028' } }, expect: 200 });
  s = await api('/api/v1/system/settings/docker_settings', { expect: 200 });
  assert.equal(s.body.container_base_url, 'http://localhost:9028');
  await api('/api/v1/system/save_settings', { method: 'POST', body: { name: 'docker_settings', settings: original }, expect: 200 });
  const notify = await api('/api/v1/system/settings/notify_config', { expect: 200 });
  assert.ok(notify.body.telegram && notify.body.wechat);
  const test = await api('/api/v1/system/telegram_test', { method: 'POST', body: { bot_token: '123456:TEST-TOKEN' }, expect: 200 });
  assert.equal(test.body.success, true);
  await api('/api/v1/system/save_settings', { method: 'POST', body: { name: 'theme', settings: 'dark' }, expect: 200 });
  const se = await api('/api/v1/search_engines/settings', { expect: 200 });
  assert.ok(se.body.search_engines.length >= 3);
  await api('/api/v1/search_engines/settings', { method: 'PUT', body: { show_search_box: true }, expect: 200 });
  await api('/api/v1/system/save_config', { method: 'POST', body: { name: 'network_detection', settings: { internal_domains: 'localhost\n192.168.0.0/16', force_network_mode: 'auto' } }, expect: 200 });
  const nc = await api('/api/v1/system/config/network_detection', { expect: 200 });
  assert.equal(nc.body.force_network_mode, 'auto');
});

await step('系统统计 / IP / 延迟 / 版本 / 重启', async () => {
  const stats = await api('/api/v1/system/stats', { expect: 200 });
  assert.ok(stats.body.cpu_percent >= 0 && stats.body.memory_total > 0 && stats.body.disk_total > 0);
  const ip = await api('/api/v1/ip', { expect: 200 });
  assert.equal(ip.body.success, true); assert.ok(ip.body.ip);
  const ping = await api('/api/v1/ping?target=127.0.0.1', { expect: 200 });
  assert.equal(ping.body.success, true);
  const geo = await api('/api/v1/ip/geolocation?ip=192.168.1.20', { expect: 200 });
  assert.equal(geo.body.countryCode, 'CN');
  const restart = await api('/api/v1/system/restart', { expect: 200 });
  assert.equal(restart.body.success, true);
});

await step('日志 SSE、清空日志、备份与恢复', async () => {
  const stream = await readStream(`/api/v1/system/logging?token=${encodeURIComponent(token)}&logfile=dockwer.log&length=20`, 2000, '收到重新加载请求');
  assert.match(stream, /data: .*\[INFO\]/);
  assert.match(stream, /收到重新加载请求|配置保存/);
  const backup = await api('/api/v1/system/backup', { raw: true, expect: 200 });
  assert.ok(backup.body.length > 2000 && backup.body[0] === 0x50 && backup.body[1] === 0x4b);
  const form = new FormData(); form.append('file', new Blob([backup.body], { type: 'application/zip' }), 'dockwer-backup.zip');
  const restore = await api('/api/v1/system/restore', { method: 'POST', form, expect: 200 });
  assert.equal(restore.body.success, true);
  await api('/api/v1/system/clear_logs', { method: 'POST', body: {}, expect: 200 });
  const after = (await api('/api/v1/system/settings/theme', { expect: 200 })).body;
  assert.ok(['dark', 'light', 'auto'].includes(after));
});

await step('WebSocket：容器日志、容器终端、Compose 日志、Agent 终端', async () => {
  const jelly = (await api('/api/v1/containers/list', { expect: 200 })).body.data.find((c) => c.name === 'jellyfin');
  let out = await wsCollect(`/api/v1/containers/ws/logs/${jelly.id}?token=${encodeURIComponent(token)}&tail=5&follow=false`);
  assert.ok(out.includes('[INFO]'));
  out = await wsCollect(`/api/v1/containers/ws/exec/${jelly.id}?token=${encodeURIComponent(token)}&command=%2Fbin%2Fsh`, { send: [{ delay: 250, text: 'whoami\r' }, { delay: 500, text: 'exit\r' }] });
  assert.ok(out.includes('DockWer 容器终端') && out.includes('root'));
  out = await wsCollect(`/api/v1/compose/ws/logs/media-stack?token=${encodeURIComponent(token)}&tail=5&follow=false`);
  assert.ok(out.includes('jellyfin') || out.includes('qbittorrent') || out.includes('sonarr'));
  const stopped = (await api('/api/v1/containers/list', { expect: 200 })).body.data.find((c) => c.status !== 'running');
  if (stopped) {
    out = await wsCollect(`/api/v1/containers/ws/logs/${stopped.id}?token=${encodeURIComponent(token)}&tail=3&follow=true`, { closeAfter: 700 });
    assert.ok(out.includes('__dockwer_log') && out.includes('"eof"'), 'stopped log stream must emit DockWer EOF control frame');
  }
  out = await wsCollect(`/api/v1/ssh/terminal?token=${encodeURIComponent(token)}&shell=%2Fbin%2Fbash`, { send: [{ delay: 250, text: 'hostname\r' }, { delay: 500, text: 'exit\r' }] });
  assert.ok(out.includes('DockWer 节点终端') && out.includes('dockwer-node'));
});

const failed = results.filter((r) => !r.ok);
console.log(`\n${results.length - failed.length}/${results.length} test groups passed.`);
if (failed.length) process.exit(1);
