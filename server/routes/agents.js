import { wrap, ok, fail } from '../http.js';
import { nowISO, uuidv4 } from '../utils.js';

function normalizeMeta(meta) {
  if (meta === undefined || meta === null || meta === '') return undefined;
  if (typeof meta === 'string') {
    try { return JSON.stringify(JSON.parse(meta)); } catch { return undefined; }
  }
  return JSON.stringify(meta);
}

export function registerAgentRoutes(router, ctx) {
  const { store, tasks } = ctx;

  router.get('/agent_management', wrap((req, res) => {
    const data = [...store.state.agents].sort((a, b) => (a.order ?? 9999) - (b.order ?? 9999)).map((a) => {
      const { totals } = store.agentTraffic(a, new Date(Date.now() - 30 * 86400000).toISOString().slice(0, 10), new Date().toISOString().slice(0, 10));
      const online = !!a.enabled;
      return {
        ...a,
        transport: 'http',
        online,
        traffic: {
          ...totals,
          upload_speed: online ? 42_000 + (a.id.length * 3171) : 0,
          download_speed: online ? 186_000 + (a.name.length * 8113) : 0,
          total_upload: totals.upload_bytes + 96 * 1024 ** 3,
          total_download: totals.download_bytes + 274 * 1024 ** 3,
        },
      };
    });
    ok(res, data);
  }));

  router.post('/agent_management', wrap((req, res) => {
    const b = { ...(req.body || {}) };
    const name = String(b.name || '').trim();
    const remote = String(b.remote_address || '').trim();
    if (!name) return fail(res, 400, '请填写 Agent 名称');
    if (!/^https?:\/\//i.test(remote)) return fail(res, 400, '远程地址必须以 http:// 或 https:// 开头');
    if (!b.token || !String(b.token).trim()) return fail(res, 400, '请填写 Token');
    let id = String(b.id || '').trim() || uuidv4();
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
    store.log('INFO', `更新 Agent 节点 ${agent.name}`);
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

  router.post('/agent_management/containers/batch-update', wrap((req, res) => {
    const ids = Array.isArray(req.body?.agent_ids) ? req.body.agent_ids : [];
    const targets = ids.map((id) => store.getAgent(id)).filter(Boolean);
    const task = tasks.create('agent_container_update', `${targets.length} 个 Agent`, { agentIds: ids });
    tasks.runInBackground(task.id, [
      { delay: 200, logs: [`[系统] 开始批量同步 ${targets.length} 个 Agent 的容器列表`], progress: { message: '正在连接节点...', percentage: 10 } },
      { delay: 420, logs: targets.map((a) => ` ✔ ${a.name}: 容器列表同步完成`), progress: { message: '正在同步容器状态...', percentage: 70 } },
      { delay: 280, logs: ['[系统] 所有节点同步完成'], progress: { message: '同步完成', percentage: 100 } },
    ]);
    ok(res, { task_id: task.id }, { message: `已提交 ${targets.length} 个 Agent 的容器更新任务` });
  }));

  router.post('/agent_management/:id/containers/update', wrap((req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    if (!agent.enabled) return fail(res, 503, 'Agent 已禁用，无法更新');
    const task = tasks.create('agent_container_update', agent.name, { agentId: agent.id });
    tasks.runInBackground(task.id, [
      { delay: 220, logs: [`[系统] 正在连接 Agent ${agent.name} (${agent.remote_address})`], progress: { message: '认证 Agent...', percentage: 15 } },
      { delay: 360, logs: [' ✔ Token 认证通过', ' ✔ 拉取容器列表'], progress: { message: '更新容器数据...', percentage: 60 } },
      { delay: 300, logs: ['[系统] 容器列表更新完成'], progress: { message: '完成', percentage: 100 } },
    ]);
    ok(res, { task_id: task.id }, { message: '更新任务已提交' });
  }));

  router.post('/agent_management/:id/test', wrap((req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    if (!agent.enabled) {
      return ok(res, { reachable: false, authenticated: false, message: '节点已禁用或离线，请检查 Agent 服务状态' });
    }
    ok(res, { reachable: true, authenticated: true, message: `连接成功，Token 认证通过 (${agent.remote_address})` });
  }));

  router.get('/agent_management/:id/traffic/stats', wrap((req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    const { totals } = store.agentTraffic(agent, req.query.start_date, req.query.end_date);
    ok(res, totals);
  }));

  router.get('/agent_management/:id/traffic/daily', wrap((req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    const { daily } = store.agentTraffic(agent, req.query.start_date, req.query.end_date);
    ok(res, daily);
  }));

  router.get('/agents/:id/system/stats', wrap((req, res) => {
    const agent = store.getAgent(req.params.id);
    if (!agent) return fail(res, 404, 'Agent 不存在');
    const stats = store.agentStats(agent);
    if (!stats) return fail(res, 503, 'Agent 当前离线');
    ok(res, stats);
  }));
}
