import fs from 'node:fs';
import path from 'node:path';
import AdmZip from 'adm-zip';
import { wrap, fail } from '../http.js';
import { humanBytes } from '../utils.js';

function okData(res, data, message) {
  return res.json({ data, message, success: true });
}

function parseBool(v, fallback = false) {
  if (v === undefined || v === null || v === '') return fallback;
  return ['true', '1', 'yes', 'on'].includes(String(v).toLowerCase());
}

function sendError(res, err) {
  const status = Number(err?.statusCode) || 500;
  const message = err?.json?.message || err?.message || '操作失败';
  return res.status(status >= 400 && status < 600 ? status : 500).json({ data: null, message, success: false });
}

export function registerRealDockerRoutes(router, ctx) {
  const { store, tasks, runtime } = ctx;
  const rt = runtime;

  // ================================================================ Containers
  router.get('/containers/list', wrap(async (req, res) => {
    const data = await rt.listContainers(String(req.query.all) !== 'false');
    okData(res, data, '获取容器列表成功');
  }));

  router.post('/containers/stats/batch', wrap(async (req, res) => {
    const ids = Array.isArray(req.body?.container_ids) ? req.body.container_ids : [];
    const data = await rt.statsBatch(ids);
    okData(res, data, '获取统计信息成功');
  }));

  const getTask = (req, res) => {
    const task = tasks.get(req.params.id);
    if (!task) return res.status(404).json({ data: null, message: '任务不存在', success: false });
    return res.json({ data: tasks.publicTask(task), message: task.message, success: true });
  };
  router.get('/containers/tasks/:id', wrap(getTask));
  router.get('/containers/tasks/:id/stream', (req, res) => tasks.streamSSE(req, res, req.params.id));
  router.get('/tasks/:id/stream', (req, res) => tasks.streamSSE(req, res, req.params.id));
  router.get('/tasks/:id', wrap(getTask));

  router.post('/containers/batch', wrap(async (req, res) => {
    const ids = Array.isArray(req.body?.container_ids) ? req.body.container_ids : [];
    const action = String(req.body?.action || '');
    const removeImage = !!req.body?.remove_image;
    if (!ids.length) return fail(res, 400, '请先选择容器');
    if (!['start', 'stop', 'restart', 'pause', 'unpause', 'kill', 'remove', 'delete'].includes(action)) {
      return fail(res, 400, `不支持的操作: ${action}`);
    }
    const success = [], failed = [];
    for (const id of ids) {
      try {
        if (action === 'remove' || action === 'delete') await rt.removeContainer(id, { removeImage });
        else await rt.containerAction(id, action);
        success.push({ id });
      } catch (e) { failed.push({ id, error: e.message }); }
    }
    await rt.syncStore().catch(() => {});
    const verb = { start: '启动', stop: '停止', restart: '重启', pause: '暂停', unpause: '恢复', kill: '终止', remove: '删除', delete: '删除' }[action] || action;
    const completed = action === 'remove' || action === 'delete';
    const message = success.length ? `成功${verb} ${success.length} 个容器` : `操作失败，所有容器${verb}均失败`;
    res.json({ data: { success, failed, total: ids.length }, message, success: success.length > 0 });
  }));

  router.post('/containers/by-name/:name/action', wrap(async (req, res) => {
    const name = decodeURIComponent(req.params.name).replace(/^\//, '');
    const action = String(req.body?.action || '');
    await rt.containerAction(name, action);
    const verb = { start: '启动', stop: '停止', restart: '重启', pause: '暂停', unpause: '恢复', kill: '终止' }[action] || action;
    res.json({ data: {}, message: `容器${verb}成功`, success: true });
  }));

  router.post('/containers/create-from-docker-run', wrap(async (req, res) => {
    const task = await rt.startDockerRunTask(req.body?.docker_run_command);
    okData(res, { task_id: task.id }, '容器创建任务已提交');
  }));

  router.post('/containers', wrap(async (req, res) => {
    const card = await rt.createContainerFromSpec(req.body || {});
    res.json({ data: card, message: '容器创建成功', success: true });
  }));

  router.post('/containers/:id/action', wrap(async (req, res) => {
    const action = String(req.body?.action || '');
    await rt.containerAction(req.params.id, action);
    res.json({ data: {}, message: `容器${action}成功`, success: true });
  }));

  router.post('/containers/:id/update', wrap(async (req, res) => {
    const task = await rt.startContainerUpdateTask(req.params.id, req.body || {});
    okData(res, { task_id: task.id }, '更新任务已提交');
  }));

  router.post('/containers/:id/settings', wrap(async (req, res) => {
    const result = await rt.updateContainerSettings(req.params.id, req.body || {});
    okData(res, result, '设置保存成功');
  }));

  router.get('/containers/:id/to-compose', wrap(async (req, res) => {
    const inspect = await rt.inspectContainer(req.params.id);
    okData(res, rt.toCompose(inspect), '转换成功');
  }));

  router.get('/containers/:id', wrap(async (req, res) => {
    const inspect = await rt.inspectContainer(req.params.id);
    okData(res, inspect, '获取容器详情成功');
  }));

  router.delete('/containers/:id', wrap(async (req, res) => {
    await rt.removeContainer(req.params.id, {
      force: parseBool(req.query.force, true),
      removeImage: parseBool(req.query.remove_image, false),
    });
    res.json({ data: {}, message: '容器删除成功', success: true });
  }));

  // ================================================================ Compose
  router.get('/compose/list', wrap(async (req, res) => {
    okData(res, await rt.composeList(), '获取 Compose 项目列表成功');
  }));

  router.get('/compose/backup', wrap(async (req, res) => {
    const zip = new AdmZip();
    const walk = (dir, rel = '') => {
      if (!fs.existsSync(dir)) return;
      for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
        const full = path.join(dir, ent.name);
        const relPath = rel ? `${rel}/${ent.name}` : ent.name;
        if (ent.isDirectory()) walk(full, relPath);
        else if (ent.isFile()) zip.addFile(relPath, fs.readFileSync(full));
      }
    };
    walk(rt.stackRoot);
    const buf = zip.toBuffer();
    res.setHeader('Content-Type', 'application/zip');
    res.setHeader('Content-Disposition', `attachment; filename="dockwer_compose_backup_${Date.now()}.zip"`);
    res.send(buf);
  }));

  router.get('/compose/public-env', wrap(async (req, res) => {
    okData(res, { content: rt.getPublicEnv() }, '获取公共环境变量成功');
  }));
  router.post('/compose/public-env', wrap(async (req, res) => {
    rt.setPublicEnv(req.body?.content ?? '');
    res.json({ data: {}, message: '公共环境变量文件更新成功', success: true });
  }));

  router.post('/compose/env-replace/preview', wrap(async (req, res) => {
    const names = Array.isArray(req.body?.project_names) ? req.body.project_names : [];
    const data = await rt.envReplacePreview(names);
    res.json({ data, message: data.length ? `成功找到 ${data.length} 个可替换的项目` : '没有找到可替换的内容', success: true });
  }));

  router.post('/compose/env-replace/execute', wrap(async (req, res) => {
    const names = Array.isArray(req.body?.project_names) ? req.body.project_names : [];
    const r = await rt.envReplaceExecute(names);
    res.json({ data: null, message: `成功替换 ${r.projects} 个项目的环境变量`, success: true });
  }));

  router.post('/compose/create', wrap(async (req, res) => {
    const data = await rt.createComposeProject(req.body || {});
    const { defaulted, ...pub } = data;
    okData(res, pub, '项目创建成功');
  }));

  router.post('/compose/batch', wrap(async (req, res) => {
    const names = Array.isArray(req.body?.project_names) ? req.body.project_names : [];
    const action = String(req.body?.action || '');
    const deleteFolder = !!req.body?.delete_project_folder;
    if (!names.length) return fail(res, 400, '请先选择项目');
    const success = [], failed = [], taskIds = [];
    if (action === 'delete') {
      for (const name of names) {
        try { await rt.removeComposeProject(name, deleteFolder); success.push({ name }); }
        catch (e) { failed.push({ name, error: e.message }); }
      }
      await rt.syncStore().catch(() => {});
      return res.json({
        data: { success, failed, total: names.length },
        message: success.length ? `成功删除 ${success.length} 个项目` : '操作失败，所有项目删除均失败',
        success: success.length > 0,
      });
    }
    if (!['start', 'stop', 'restart', 'update'].includes(action)) return fail(res, 400, `不支持的操作: ${action}`);
    for (const name of names) {
      try {
        const task = await rt.enqueueComposeTask(name, action);
        success.push({ name, task_id: task.id });
        taskIds.push(task.id);
      } catch (e) { failed.push({ name, error: e.message }); }
    }
    const verb = { start: '启动', stop: '停止', restart: '重启', update: '更新' }[action];
    res.json({
      data: { success, failed, task_ids: taskIds, total: names.length },
      message: success.length ? `成功${verb} ${success.length} 个项目` : `操作失败，所有项目${verb}均失败`,
      success: success.length > 0,
    });
  }));

  for (const action of ['start', 'stop', 'restart', 'update']) {
    router.post(`/compose/:name/${action}`, wrap(async (req, res) => {
      const name = decodeURIComponent(req.params.name);
      const task = await rt.enqueueComposeTask(name, action, {
        forceRebuild: parseBool(req.query.force_rebuild, false),
      });
      okData(res, { task_id: task.id }, '任务已提交');
    }));
  }

  router.post('/compose/:name/config', wrap(async (req, res) => {
    const result = await rt.updateComposeConfig(decodeURIComponent(req.params.name), req.body || {});
    okData(res, result, '配置更新成功');
  }));

  router.post('/compose/:name/env', wrap(async (req, res) => {
    const result = await rt.updateComposeEnv(decodeURIComponent(req.params.name), req.body?.env_content ?? '');
    okData(res, result, '环境变量更新成功');
  }));

  router.post('/compose/:name/settings', wrap(async (req, res) => {
    await rt.setComposeIcon(decodeURIComponent(req.params.name), req.body || {});
    res.json({ data: {}, message: '图标设置更新成功', success: true });
  }));

  router.get('/compose/:name/env-variables', wrap(async (req, res) => {
    const variables = await rt.composeEnvVariables(decodeURIComponent(req.params.name));
    okData(res, { variables }, '获取环境变量成功');
  }));

  router.get('/compose/:name', wrap(async (req, res) => {
    const data = await rt.composeDetail(decodeURIComponent(req.params.name));
    okData(res, data, '获取项目详情成功');
  }));

  router.delete('/compose/:name', wrap(async (req, res) => {
    await rt.removeComposeProject(decodeURIComponent(req.params.name), parseBool(req.query.delete_project_folder, false));
    await rt.syncStore().catch(() => {});
    res.json({ data: {}, message: '项目删除成功', success: true });
  }));

  // ================================================================ Images
  router.get('/images/list', wrap(async (req, res) => {
    okData(res, await rt.listImages(), '获取镜像列表成功');
  }));

  router.post('/images/pull', wrap(async (req, res) => {
    const task = await rt.startImagePullTask(req.body?.image_ref);
    okData(res, { task_id: task.id }, '开始拉取镜像');
  }));

  router.post('/images/batch-delete', wrap(async (req, res) => {
    const ids = Array.isArray(req.body) ? req.body : (Array.isArray(req.body?.image_ids) ? req.body.image_ids : (Array.isArray(req.body?.ids) ? req.body.ids : []));
    const force = parseBool(req.query.force, false);
    let successCount = 0;
    const failedImages = [];
    for (const id of ids) {
      try {
        const r = await rt.removeImage(id, force);
        if (r.ok) successCount++;
        else failedImages.push({ id, error: r.message });
      } catch (e) { failedImages.push({ id, error: e.message }); }
    }
    res.json({
      data: { fail_count: failedImages.length, failed_images: failedImages, success_count: successCount },
      message: successCount ? `成功删除 ${successCount} 个镜像` : (failedImages[0]?.error || '未删除任何镜像'),
      success: successCount > 0 && failedImages.length === 0 ? true : successCount > 0,
    });
  }));

  router.post('/images/prune', wrap(async (req, res) => {
    const all = String(req.query.prune_type || 'all') === 'all';
    const data = await rt.pruneImages(all);
    res.json({
      data,
      message: `清理成功，删除了 ${data.deleted_count} 个镜像，释放了 ${humanBytes(data.space_reclaimed)} 空间`,
      success: true,
    });
  }));

  router.delete('/images/:id', wrap(async (req, res) => {
    const r = await rt.removeImage(req.params.id, parseBool(req.query.force, false));
    if (!r.ok) return res.json({ data: {}, message: r.message, success: false });
    res.json({ data: {}, message: '镜像删除成功', success: true });
  }));

  // ================================================================ Networks
  router.get('/networks/list', wrap(async (req, res) => {
    okData(res, await rt.listNetworks(), '获取网络列表成功');
  }));

  router.post('/networks/create', wrap(async (req, res) => {
    const data = await rt.createNetwork(req.body || {});
    okData(res, data, '网络创建成功');
  }));

  router.post('/networks/batch', wrap(async (req, res) => {
    const ids = Array.isArray(req.body?.network_ids) ? req.body.network_ids : [];
    const action = String(req.body?.action || '');
    if (!ids.length) return fail(res, 400, '请先选择网络');
    const success = [], failed = [];
    for (const id of ids) {
      try {
        if (action === 'delete' || action === 'remove') await rt.removeNetwork(id);
        else throw new Error(`不支持的操作: ${action}`);
        success.push(id);
      } catch (e) { failed.push({ id, error: e.message }); }
    }
    res.json({
      data: { failed, success, total: ids.length },
      message: success.length ? `成功删除 ${success.length} 个网络` : '操作失败，所有网络操作均失败',
      success: success.length > 0,
    });
  }));

  router.get('/networks/:id', wrap(async (req, res) => {
    okData(res, await rt.inspectNetwork(decodeURIComponent(req.params.id)), '获取网络详情成功');
  }));

  router.delete('/networks/:id', wrap(async (req, res) => {
    await rt.removeNetwork(decodeURIComponent(req.params.id));
    res.json({ data: {}, message: '网络删除成功', success: true });
  }));

  // ================================================================ Volumes
  router.get('/volumes/list', wrap(async (req, res) => {
    okData(res, await rt.listVolumes(), '获取卷列表成功');
  }));

  router.post('/volumes/create', wrap(async (req, res) => {
    try {
      const data = await rt.createVolume(req.body || {});
      return okData(res, data, '卷创建成功');
    } catch (e) {
      return res.json({ data: null, message: `创建卷失败: 创建卷失败: ${e.message}`, success: false });
    }
  }));

  router.post('/volumes/batch', wrap(async (req, res) => {
    const ids = Array.isArray(req.body?.volume_ids) ? req.body.volume_ids : [];
    const action = String(req.body?.action || '');
    const force = parseBool(req.body?.force, false);
    if (!ids.length) return fail(res, 400, '请先选择卷');
    const success = [], failed = [];
    for (const id of ids) {
      try {
        if (action === 'delete' || action === 'remove') await rt.removeVolume(id, force);
        else throw new Error(`不支持的操作: ${action}`);
        success.push(id);
      } catch (e) { failed.push({ id, error: e.message }); }
    }
    res.json({
      data: { failed, success, total: ids.length },
      message: success.length ? `成功删除 ${success.length} 个卷` : '操作失败，所有卷操作均失败',
      success: success.length > 0,
    });
  }));

  router.post('/volumes/prune', wrap(async (req, res) => {
    const data = await rt.pruneVolumes();
    res.json({
      data,
      message: `成功清理 ${data.volumes_deleted} 个未使用的卷，回收空间 ${data.space_reclaimed} 字节`,
      success: true,
    });
  }));

  router.get('/volumes/:id', wrap(async (req, res) => {
    okData(res, await rt.inspectVolume(decodeURIComponent(req.params.id)), '获取卷详情成功');
  }));

  router.delete('/volumes/:id', wrap(async (req, res) => {
    await rt.removeVolume(decodeURIComponent(req.params.id), parseBool(req.query.force, false));
    res.json({ data: {}, message: '卷删除成功', success: true });
  }));
}
