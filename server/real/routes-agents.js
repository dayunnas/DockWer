import { wrap, ok, fail } from '../http.js';
import { uuidv4 } from '../utils.js';

function normalizeMeta(meta) {
  if (meta === undefined || meta === null || meta === '') return undefined;
  if (typeof meta === 'string') {
    try { return JSON.stringify(JSON.parse(meta)); } catch { return undefined; }
  }
  return JSON.stringify(meta);
}
function base(agent) { return String(agent.remote_address || '').replace(/\/+$/, ''); }
async function agentRequest(agent, path, { method = 'GET', body, timeout = 2500 } = {}) {
  const headers = { Authorization: `Bearer ${agent.token}`, 'X-API-Token': agent.token };
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const url = base(agent) + (path.startsWith('/api/') ? path : `/api/v1${path}`);
  const res = await fetch(url, {
    method, headers, body: body === undefined ? undefined : JSON.stringify(body),
    signal: AbortSignal.timeout(timeout),
  });
  let data = null;
  try { data = await res.json(); } catch {}
  return { status: res.status, data };
}
async function probe(agent, timeout = 2000) {
  if (!agent.enabled) return { online: false, authenticated: false, stats: null, error: '节点已禁用' };
  try {
    const r = await agentRequest(agent, '/system/stats', { timeout });
    if (r.status === 200 && r.data?.success !== false && r.data?.data) {
      return { online: true, authenticated: true, stats: r.data.data };
    }
    if (r.status === 401 || r.status === 403) return { online: true, authenticated: false, stats: null, error: 'Token 认证失败' };
    return { online: r.status > 0, authenticated: false, stats: null, error: r.data?.message || `HTTP ${r.status}` };
  } catch (e) {
    return { online: false, authenticated: false, stats: null, error: e.message };
  }
}
function trafficFrom(stats) {
  if (!stats) return { upload_bytes: 0, download_bytes: 0, upload_gb: 0, download_gb: 0, upload_speed: 0, download_speed: 0, total_upload: 0, total_download: 0 };
  const up = Number(stats.total_upload || 0), down = Number(stats.total_download || 0);
  return {
    upload_bytes: up, download_bytes: down,
    upload_gb: Math.round(up / 1024 ** 2) / 1024, download_gb: Math.round(down / 1024 ** 2) / 1024,
    upload_speed: Number(stats.upload_speed || 0), download_speed: Number(stats.download_speed || 0),
    total_upload: up, total_download: down,
  };
}

export function registerRealAgentRoutes(router, ctx) {
  const { store } = ctx;

  router.get('/agent_management', wrap(async (req, res) => {
    const agents = [...store.state.agents].sort((a, b) => (a.order ?? 999999) - (b.order ?? 999999));
    const data = await Promise.all(agents.map(async (a) => {
      const p = await probe(a);
      return { ...a, transport: 'http', online: p.online && p.authenticated, traffic: trafficFrom(p.stats), last_error: p.error || null };
    }));
    ok(res, data);
  }));

  router.post('/agent_management', wrap((req, res) => {
    const b = { ...(req.body || {}) };
    const name = String(b.name || '').trim();
    const remote = String(b.remote_address || '').trim();
    if (!name) return fail(res, 400, '请填写 Agent 名称');
    if (!/^https?:\/\//i.test(remote)) return fail(res, 400, '远程地址必须以 http:// 或 https:// 开头');
    if (!b.token || !String(b.token).trim()) return fail(res, 400, '请填写 Token');
    const id = String(b.id || '').trim() || uuidv4();
    if (store.getAgent(id)) return fail(res, 409, 'Agent ID 已存在');
    if (store.state.agents.some((a) => a.name === name)) return fail(res, 409, 'Agent 名称已存在');
    const agent = {
      id, name, remote_address: remote.replace(/\/+$/, ''), homepage: String(b.homepage || '').trim(),
      token: String(b.token).trim(), enabled: b.enabled !== false, type: b.type === 'paid' ? 'paid' : 'free',
      order: store.state.agents.length ? Math.max(...store.state.agents.map((a) => a.order ?? 0)) + 1 : 1,
      meta: normalizeMeta(b.meta) || JSON.stringify({ price: 0, currency: '$', traffic_limit: 0, traffic_limit_type: 'sum' }),
    };
    store.state.agents.push(agent);
    store.log('INFO', `新增 Agent 节点 ${name} (${remote})`);
    store.save();
    ok(res, agent, { message: 'Agent 创建成功' });
  }));

  router.put('/agent_management/:id', wrap((req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    const b = req.body || {};
    if (b.name !== undefined) {
      const name = String(b.name).trim();
      if (!name) return fail(res, 400, '名称不能为空');
      if (store.state.agents.some((a) => a.id !== agent.id && a.name === name)) return fail(res, 409, 'Agent 名称已存在');
      agent.name = name;
    }
    if (b.remote_address !== undefined) {
      if (!/^https?:\/\//i.test(String(b.remote_address))) return fail(res, 400, '远程地址格式不正确');
      agent.remote_address = String(b.remote_address).trim().replace(/\/+$/, '');
    }
    if (b.homepage !== undefined) agent.homepage = String(b.homepage || '').trim();
    if (b.enabled !== undefined) agent.enabled = !!b.enabled;
    if (b.type !== undefined) agent.type = b.type === 'paid' ? 'paid' : 'free';
    if (b.token) agent.token = String(b.token).trim();
    if (b.meta !== undefined) agent.meta = normalizeMeta(b.meta) || agent.meta;
    if (b.order !== undefined) agent.order = Number(b.order) || agent.order;
    store.save();
    ok(res, agent, { message: 'Agent 更新成功' });
  }));

  router.delete('/agent_management/:id', wrap((req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    store.state.agents = store.state.agents.filter((a) => a.id !== agent.id);
    store.save();
    ok(res, null, { message: 'Agent 删除成功' });
  }));

  router.post('/agent_management/orders/batch', wrap((req, res) => {
    const updates = Array.isArray(req.body?.updates) ? req.body.updates : [];
    for (const u of updates) {
      const agent = store.getAgent(u.id);
      if (agent) agent.order = Number(u.order) || agent.order;
    }
    store.save();
    ok(res, { success: true }, { message: '排序已保存' });
  }));

  router.post('/agent_management/containers/batch-update', wrap(async (req, res) => {
    const ids = Array.isArray(req.body?.agent_ids) ? req.body.agent_ids : [];
    const result = await Promise.all(ids.map(async (id) => {
      const agent = store.getAgent(id);
      if (!agent) return { id, ok: false, error: 'Agent 不存在' };
      try {
        const r = await agentRequest(agent, '/containers/list', { timeout: 5000 });
        return { id, ok: r.status === 200, count: r.data?.data?.length || 0, error: r.status === 200 ? undefined : (r.data?.message || `HTTP ${r.status}`) };
      } catch (e) { return { id, ok: false, error: e.message }; }
    }));
    ok(res, { results: result }, { message: `已同步 ${result.filter((r) => r.ok).length}/${ids.length} 个 Agent 的容器列表` });
  }));

  router.post('/agent_management/:id/containers/update', wrap(async (req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    if (!agent.enabled) return fail(res, 503, 'Agent 已禁用，无法更新');
    try {
      const r = await agentRequest(agent, '/containers/list', { timeout: 5000 });
      if (r.status !== 200) return fail(res, 502, r.data?.message || `Agent 返回 HTTP ${r.status}`);
      ok(res, { containers: r.data?.data || [], count: r.data?.data?.length || 0 }, { message: '容器列表已更新' });
    } catch (e) { fail(res, 502, `无法连接 Agent: ${e.message}`); }
  }));

  router.post('/agent_management/:id/test', wrap(async (req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    const p = await probe(agent, 4000);
    ok(res, {
      reachable: p.online, authenticated: p.authenticated,
      message: p.online && p.authenticated ? `连接成功，Token 认证通过 (${agent.remote_address})` : (p.error || 'Agent 不可达或认证失败'),
    });
  }));

  async function fetchStats(agent) {
    const p = await probe(agent, 4000);
    if (!p.online) throw Object.assign(new Error(`Agent 离线: ${p.error || ''}`), { statusCode: 503 });
    if (!p.authenticated) throw Object.assign(new Error(p.error || 'Agent 认证失败'), { statusCode: 502 });
    return p.stats;
  }

  router.get('/agent_management/:id/traffic/stats', wrap(async (req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    try { ok(res, trafficFrom(await fetchStats(agent))); }
    catch (e) { fail(res, e.statusCode || 502, e.message); }
  }));

  router.get('/agent_management/:id/traffic/daily', wrap(async (req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    const today = new Date().toISOString().slice(0, 10);
    ok(res, { upload: [{ date: today, gb: 0 }], download: [{ date: today, gb: 0 }] });
  }));

  router.get('/agents/:id/system/stats', wrap(async (req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    try { ok(res, await fetchStats(agent), { message: '获取系统统计信息成功' }); }
    catch (e) { fail(res, e.statusCode || 502, e.message); }
  }));
}
