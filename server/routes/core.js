import fs from 'node:fs';
import path from 'node:path';
import dns from 'node:dns/promises';
import net from 'node:net';
import AdmZip from 'adm-zip';
import mime from 'mime-types';
import { authenticate, checkPassword, setPassword, signToken, verifyToken } from '../auth.js';
import { uploadNone, uploadAny, wrap, ok, fail, fileFrom, filesFrom } from '../http.js';
import { ensureDir, nowISO, safeFilePart, sha256, uid, uniqueName } from '../utils.js';
import { writeProjectFiles } from '../seed.js';

const ICON_EXT = new Set(['png', 'jpg', 'jpeg', 'gif', 'svg', 'webp', 'ico']);
const BG_EXT = new Set(['png', 'jpg', 'jpeg', 'gif', 'svg', 'webp', 'bmp', 'mp4', 'webm', 'mov']);

function extOf(name = '') { return path.extname(name).slice(1).toLowerCase(); }

function iconList(iconsDir) {
  return fs.readdirSync(iconsDir, { withFileTypes: true }).filter((e) => e.isFile() && ICON_EXT.has(extOf(e.name))).map((e) => {
    const st = fs.statSync(path.join(iconsDir, e.name));
    return { name: e.name, display_name: e.name, size: st.size, modified: Math.floor(st.mtimeMs / 1000) };
  }).sort((a, b) => a.name.localeCompare(b.name));
}

function bgList(bgDir) {
  return fs.readdirSync(bgDir, { withFileTypes: true }).filter((e) => e.isFile() && BG_EXT.has(extOf(e.name))).map((e) => {
    const st = fs.statSync(path.join(bgDir, e.name));
    const base = e.name.replace(/\.[^.]+$/, '');
    return { name: base, filename: e.name, display_name: base, size: st.size, modified: Math.floor(st.mtimeMs / 1000) };
  }).sort((a, b) => a.name.localeCompare(b.name));
}

function resolveBgFile(bgDir, name) {
  const safe = path.basename(decodeURIComponent(name));
  const direct = path.join(bgDir, safe);
  if (fs.existsSync(direct) && fs.statSync(direct).isFile()) return direct;
  for (const entry of fs.readdirSync(bgDir)) {
    if (entry.replace(/\.[^.]+$/, '') === safe && BG_EXT.has(extOf(entry))) return path.join(bgDir, entry);
  }
  return null;
}

async function fetchBuffer(url, maxBytes = 12 * 1024 * 1024) {
  const parsed = new URL(url);
  if (!['http:', 'https:'].includes(parsed.protocol)) throw new Error('仅支持 http:// 或 https:// 链接');
  const response = await fetch(parsed, { redirect: 'follow', signal: AbortSignal.timeout(15000), headers: { 'User-Agent': 'DockWer/1.0 Icon Fetcher' } });
  if (!response.ok) throw new Error(`下载失败: HTTP ${response.status}`);
  const len = Number(response.headers.get('content-length') || 0);
  if (len && len > maxBytes) throw new Error('文件过大');
  const buf = Buffer.from(await response.arrayBuffer());
  if (buf.length > maxBytes) throw new Error('文件过大');
  return { buffer: buf, contentType: response.headers.get('content-type') || '' };
}

function extFromContentType(ct = '') {
  const type = ct.split(';')[0].trim().toLowerCase();
  return {
    'image/png': 'png', 'image/jpeg': 'jpg', 'image/gif': 'gif', 'image/svg+xml': 'svg', 'image/webp': 'webp', 'image/x-icon': 'ico', 'image/vnd.microsoft.icon': 'ico',
    'video/mp4': 'mp4', 'video/webm': 'webm',
  }[type] || '';
}

function normalizeIconKey(value = '') {
  return path.basename(String(value)).replace(/\.[^.]+$/, '').toLowerCase().replace(/[^a-z0-9]+/g, '');
}

export function registerPublicRoutes(app, ctx) {
  const { store, iconsDir, backgroundsDir } = ctx;

  app.post('/api/login', wrap((req, res) => {
    const { username, password } = req.body || {};
    if (!username || !password || String(username) !== store.state.auth.username || !checkPassword(store, String(password))) {
      return res.status(401).json({ detail: '用户名或密码错误' });
    }
    const token = signToken(store, { username: store.state.auth.username, level: store.state.auth.level });
    res.json({ token, username: store.state.auth.username });
  }));

  app.post('/api/v1/login/access-token', uploadNone, wrap((req, res) => {
    const { username, password } = req.body || {};
    if (!username || !password || String(username) !== store.state.auth.username || !checkPassword(store, String(password))) {
      return res.status(401).json({ detail: '用户名或密码错误' });
    }
    const token = signToken(store, { username: store.state.auth.username, level: store.state.auth.level });
    res.json({ access_token: token, token_type: 'bearer', username: store.state.auth.username });
  }));

  app.get('/api/v1/system/theme', (req, res) => res.json(store.state.settings.theme || 'dark'));
  app.get('/api/v1/system/app_version', (req, res) => res.json('DockWer 1.0.0'));
  // Read by the global page-settings boot hook before a session exists.
  app.get('/api/v1/system/settings/page_settings', (req, res) => res.json(store.getSettings('page_settings')));

  app.get('/api/v1/icons/local/:name', (req, res, next) => {
    const name = path.basename(decodeURIComponent(req.params.name));
    if (name === 'list') return next();
    let file = path.join(iconsDir, name);
    if (!ICON_EXT.has(extOf(name))) {
      const found = fs.readdirSync(iconsDir).find((f) => f.replace(/\.[^.]+$/, '') === name && ICON_EXT.has(extOf(f)));
      if (found) file = path.join(iconsDir, found);
    }
    if (!fs.existsSync(file)) file = path.join(iconsDir, 'default.svg');
    if (!fs.existsSync(file)) return res.status(404).end();
    res.setHeader('Content-Type', mime.lookup(file) || 'application/octet-stream');
    res.setHeader('Cache-Control', 'public, max-age=3600');
    res.sendFile(file);
  });
  app.get('/api/v1/icons/builtin/:name', (req, res) => {
    req.params.name = req.params.name || 'default.svg';
    const name = path.basename(decodeURIComponent(req.params.name));
    let file = path.join(iconsDir, name);
    if (!fs.existsSync(file)) file = path.join(iconsDir, 'default.svg');
    if (!fs.existsSync(file)) return res.status(404).end();
    res.setHeader('Content-Type', mime.lookup(file) || 'image/svg+xml');
    res.sendFile(file);
  });
  app.get('/api/v1/backgrounds/local/:name', (req, res, next) => {
    if (path.basename(decodeURIComponent(req.params.name)) === 'list') return next();
    const file = resolveBgFile(backgroundsDir, req.params.name);
    if (!file) return res.status(404).end();
    res.setHeader('Content-Type', mime.lookup(file) || 'application/octet-stream');
    res.setHeader('Cache-Control', 'public, max-age=3600');
    res.sendFile(file);
  });
}

export function registerCoreRoutes(router, ctx) {
  const { store, tasks, dataDir, iconsDir, backgroundsDir, uploadsDir } = ctx;

  // ============================== User ==============================
  router.get('/user/info', wrap((req, res) => {
    ok(res, {
      avatar: store.state.auth.avatar_path ? '/api/v1/user/avatar' : '',
      id: 1, level: store.state.auth.level || 'Professional',
      username: store.state.auth.username, is_admin: true,
    });
  }));
  router.put('/user/info', wrap((req, res) => {
    const b = req.body || {};
    if (b.username && !String(b.username).trim()) return fail(res, 400, '用户名不能为空');
    if (b.username) store.state.auth.username = String(b.username).trim();
    if (b.password) {
      if (String(b.password).length < 6) return fail(res, 400, '密码长度至少为 6 位');
      setPassword(store, String(b.password));
    }
    store.log('INFO', '用户信息已更新');
    store.save();
    ok(res, { username: store.state.auth.username }, { message: '用户信息更新成功' });
  }));
  router.get('/user/avatar', wrap((req, res) => {
    const p = store.state.auth.avatar_path ? path.join(dataDir, store.state.auth.avatar_path) : null;
    if (p && fs.existsSync(p)) {
      res.setHeader('Content-Type', mime.lookup(p) || 'image/png');
      return res.sendFile(p);
    }
    const fallback = path.join(ctx.rootDir, 'public', 'favicon.png');
    if (fs.existsSync(fallback)) {
      res.setHeader('Content-Type', 'image/png');
      return res.sendFile(fallback);
    }
    res.status(404).json({ detail: '未设置头像' });
  }));
  router.post('/user/avatar/upload', uploadAny, wrap((req, res) => {
    const file = fileFrom(req, 'avatar') || (req.files && req.files[0]);
    if (!file) return fail(res, 400, '请选择头像文件');
    const ext = extOf(file.originalname) || extFromContentType(file.mimetype) || 'png';
    if (!['png', 'jpg', 'jpeg', 'webp'].includes(ext)) return fail(res, 400, '头像仅支持 PNG、JPG、WEBP 格式');
    ensureDir(uploadsDir);
    const rel = `uploads/avatar.${ext === 'jpeg' ? 'jpg' : ext}`;
    fs.writeFileSync(path.join(dataDir, rel), file.buffer);
    store.state.auth.avatar_path = rel;
    store.save();
    ok(res, { path: rel }, { message: '头像上传成功' });
  }));

  // ============================== Groups ==============================
  router.get('/groups/list', wrap((req, res) => ok(res, [...store.state.groups].sort((a, b) => (a.priority ?? 0) - (b.priority ?? 0)))));
  router.get('/groups/default', wrap((req, res) => ok(res, store.state.groups[0] || null)));
  router.post('/groups/create', wrap((req, res) => {
    const b = req.body || {};
    const name = String(b.group_name || '').trim();
    if (!name) return fail(res, 400, '分组名称不能为空');
    if (store.state.groups.some((g) => g.group_name === name)) return fail(res, 409, '分组名称已存在');
    const id = Math.max(0, ...store.state.groups.map((g) => Number(g.id) || 0)) + 1;
    const group = { id, group_name: name, priority: Math.max(0, ...store.state.groups.map((g) => Number(g.priority) || 0)) + 1, icon: b.icon || '', icon_color: b.icon_color || '', hidden: !!b.hidden };
    store.state.groups.push(group);
    store.log('INFO', `创建分组 ${name}`);
    store.save();
    ok(res, group, { message: '创建分组成功' });
  }));
  router.put('/groups/:id', wrap((req, res) => {
    const g = store.getGroup(req.params.id);
    if (!g) return fail(res, 404, '分组不存在');
    const b = req.body || {};
    const oldName = g.group_name;
    const newName = String(b.new_name ?? b.group_name ?? b.name ?? g.group_name).trim();
    if (!newName) return fail(res, 400, '分组名称不能为空');
    if (store.state.groups.some((x) => x.id !== g.id && x.group_name === newName)) return fail(res, 409, '分组名称已存在');
    g.group_name = newName;
    if (b.icon !== undefined) g.icon = b.icon || '';
    if (b.icon_color !== undefined) g.icon_color = b.icon_color || '';
    if (b.hidden !== undefined) g.hidden = !!b.hidden;
    if (oldName !== newName) {
      for (const c of [...store.state.containers, ...store.state.customCards]) if (c.group_id === g.id) c.group_name = newName;
    }
    store.save();
    ok(res, g, { message: '更新分组成功' });
  }));
  router.delete('/groups/:id', wrap((req, res) => {
    const g = store.getGroup(req.params.id);
    if (!g) return fail(res, 404, '分组不存在');
    if (store.state.groups.length <= 1) return fail(res, 400, '至少保留一个分组');
    const fallback = store.state.groups.find((x) => x.id !== g.id);
    for (const c of [...store.state.containers, ...store.state.customCards]) {
      if (c.group_id === g.id) { c.group_id = fallback.id; c.group_name = fallback.group_name; }
    }
    store.state.groups = store.state.groups.filter((x) => x.id !== g.id);
    store.save();
    ok(res, null, { message: '删除分组成功' });
  }));
  router.post('/groups/priorities/batch', wrap((req, res) => {
    const updates = Array.isArray(req.body?.updates) ? req.body.updates : [];
    for (const u of updates) {
      const g = store.getGroup(u.group_id);
      if (g) g.priority = Number(u.priority) || 1;
    }
    store.save();
    ok(res, null, { message: '排序已保存' });
  }));

  // ============================== Metadata & dashboard cards ==============================
  router.get('/metadata/list', wrap(async (req, res) => {
    if (ctx.runtime) await ctx.runtime.syncStore().catch(() => {});
    let items = store.allMetadata();
    if (String(req.query.all) === 'false') items = items.filter((x) => x.show_on_homepage !== false);
    ok(res, items);
  }));
  router.post('/metadata/batch', wrap(async (req, res) => {
    if (ctx.runtime) await ctx.runtime.syncStore().catch(() => {});
    const updates = Array.isArray(req.body?.updates) ? req.body.updates : [];
    const success = [], failed = [];
    for (const u of updates) {
      const id = u.container_id ?? u.id;
      const target = store.state.containers.find((c) => c.id === id || c.name === id) || store.state.customCards.find((c) => c.id === id);
      if (!target) { failed.push({ container_id: id, error: '目标不存在' }); continue; }
      store.applyMetadata(target, u.settings || {});
      success.push({ container_id: id });
    }
    store.save();
    res.json({ data: { success, failed }, message: `成功更新 ${success.length} 个项目的设置`, success: true });
  }));
  router.get('/dashboard/navigation', wrap(async (req, res) => {
    if (ctx.runtime) await ctx.runtime.syncStore().catch(() => {});
    const includeHidden = ['true', '1'].includes(String(req.query.include_hidden));
    const groups = store.state.groups.filter((g) => includeHidden || !g.hidden).sort((a, b) => a.priority - b.priority);
    const hiddenGroupIds = new Set(store.state.groups.filter((g) => g.hidden).map((g) => g.id));
    const cards = store.allMetadata().filter((x) => (includeHidden || x.show_on_homepage === true) && (includeHidden || !hiddenGroupIds.has(x.group_id)));
    ok(res, {
      groups, cards,
      container_base_url: store.state.settings.docker_settings?.container_base_url || '',
      cache_ready: true,
    });
  }));
  router.post('/dashboard_cards/create', wrap((req, res) => {
    const b = req.body || {};
    const title = String(b.title ?? b.name ?? '').trim();
    if (!title) return fail(res, 400, '请填写卡片标题');
    if (!b.access_url || !/^https?:\/\//i.test(String(b.access_url))) return fail(res, 400, '访问地址必须以 http:// 或 https:// 开头');
    const id = b.id && typeof b.id === 'string' ? b.id : `custom_${uid(16)}`;
    const card = {
      id, card_type: 'custom_card', name: title, title,
      access_url: '', internal_url: '', icon_url: '', icon_type: b.icon_type || '', icon_value: b.icon_value || '',
      show_on_homepage: b.show_on_homepage !== false, open_in_new_tab: b.open_in_new_tab !== false,
      group_id: null, group_name: '', priority: b.priority ?? 1, created: nowISO(), status: 'online',
    };
    store.applyMetadata(card, { ...b, priority: b.priority ?? 1 });
    store.state.customCards.push(card);
    store.log('INFO', `添加自定义卡片 ${card.title}`);
    store.save();
    ok(res, card, { message: '创建卡片成功' });
  }));
  router.post('/dashboard_cards/update/:id', wrap((req, res) => {
    const card = store.state.customCards.find((c) => c.id === req.params.id);
    if (!card) return fail(res, 404, '卡片不存在');
    const b = req.body || {};
    if (b.title !== undefined || b.name !== undefined) { card.title = String(b.title ?? b.name); card.name = card.title; }
    if (b.icon_type !== undefined) { card.icon_type = b.icon_type || ''; card.icon_value = b.icon_value || ''; }
    store.applyMetadata(card, b);
    store.save();
    ok(res, card, { message: '更新卡片成功' });
  }));
  router.post('/dashboard_cards/delete/:id', wrap((req, res) => {
    const exists = store.state.customCards.some((c) => c.id === req.params.id);
    if (!exists) return fail(res, 404, '卡片不存在');
    store.state.customCards = store.state.customCards.filter((c) => c.id !== req.params.id);
    store.save();
    ok(res, null, { message: '删除卡片成功' });
  }));

  // ============================== Pinned ==============================
  for (const kind of ['containers', 'compose']) {
    router.get(`/pinned/${kind}`, wrap((req, res) => {
      const key = kind === 'compose' ? 'pinnedCompose' : 'pinnedContainers';
      ok(res, [...store.state[key]].sort((a, b) => a.order - b.order));
    }));
    router.post(`/pinned/${kind}`, wrap((req, res) => {
      const title = String(req.body?.title || '').trim();
      if (!title) return fail(res, 400, '缺少标题');
      ok(res, store.togglePinned(kind, title, true), { message: '置顶成功' });
    }));
    router.delete(`/pinned/${kind}/:title`, wrap((req, res) => {
      ok(res, store.togglePinned(kind, decodeURIComponent(req.params.title), false), { message: '已取消置顶' });
    }));
    router.post(`/pinned/${kind}/batch-update`, wrap((req, res) => {
      const key = kind === 'compose' ? 'pinnedCompose' : 'pinnedContainers';
      const items = Array.isArray(req.body?.items) ? req.body.items : [];
      const map = new Map(items.map((it, idx) => [it.title, Number.isFinite(Number(it.order)) ? Number(it.order) : idx]));
      store.state[key] = store.state[key].map((it) => ({ ...it, order: map.has(it.title) ? map.get(it.title) : it.order })).sort((a, b) => a.order - b.order);
      store.save();
      ok(res, store.state[key], { message: '排序保存成功' });
    }));
  }

  // ============================== Dashboard misc ==============================
  router.get('/system/stats', wrap((req, res) => {
    const stats = store.systemStats();
    if (ctx.runtime) return res.json({ data: stats, message: '获取系统统计信息成功', success: true });
    res.json(stats);
  }));
  router.get('/ip', wrap(async (req, res) => {
    const forwarded = String(req.headers['x-forwarded-for'] || '').split(',')[0].trim();
    const clientIp = forwarded || req.headers['x-real-ip'] || req.socket.remoteAddress?.replace(/^::ffff:/, '') || '127.0.0.1';
    const debugHeaders = {
      'cf-connecting-ip': req.headers['cf-connecting-ip'] || '',
      forwarded: req.headers.forwarded || '',
      remoteAddress: req.socket.remoteAddress || '',
      'x-client-ip': req.headers['x-client-ip'] || '',
      'x-forwarded-for': req.headers['x-forwarded-for'] || '',
      'x-real-ip': req.headers['x-real-ip'] || '',
    };
    let data = null;
    if (ctx.runtime) {
      try {
        const r = await fetch('https://ipinfo.io/json', { signal: AbortSignal.timeout(2500), headers: { 'User-Agent': 'DockWer/1.0' } });
        if (r.ok) data = await r.json();
      } catch {}
    }
    res.json({
      success: true,
      ip: data?.ip || (ctx.runtime
        ? (net.isIP(clientIp) && !/^(127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(clientIp) ? clientIp : '')
        : '203.0.113.28'),
      location: data ? [data.country, data.region, data.city].filter(Boolean).join(' ') : (ctx.runtime ? '本地网络' : 'DockWer 本地演示网络'),
      source: data ? 'ipinfo' : (ctx.runtime ? 'local' : 'demo'),
      clientIp, clientIpSource: forwarded ? 'header' : 'socket', clientIpHeader: forwarded ? 'x-forwarded-for' : '',
      debugHeaders,
    });
  }));
  router.get('/ping', async (req, res) => {
    const target = String(req.query.target || '223.5.5.5').replace(/^https?:\/\//, '').split('/')[0];
    let host = target, port = Number(req.query.port || 0);
    const m = target.match(/^\[?([^\]]+?)\]?:(\d+)$/);
    if (m) { host = m[1]; port = Number(m[2]); }
    const tryPort = (p) => new Promise((resolve) => {
      const start = performance.now();
      const sock = new net.Socket();
      let done = false;
      const finish = (ok) => {
        if (done) return; done = true;
        try { sock.destroy(); } catch {}
        resolve({ ok, ms: Math.max(1, Math.round(performance.now() - start)) });
      };
      sock.setTimeout(1800, () => finish(false));
      sock.once('error', () => finish(false));
      sock.once('connect', () => finish(true));
      sock.connect(p, host);
    });
    let result = { ok: false, ms: 0 };
    if (ctx.runtime) {
      if (port) result = await tryPort(port);
      else { result = await tryPort(80); if (!result.ok) result = await tryPort(443); }
      res.json({ success: result.ok, latency: result.ok ? `${result.ms}ms` : 'Timeout', target });
    } else {
      let latency = '18ms';
      if (net.isIP(target)) {
        const start = performance.now();
        try { await Promise.race([dns.lookup(target), new Promise((_, reject) => setTimeout(() => reject(new Error('timeout')), 1500))]); latency = `${Math.max(1, Math.round(performance.now() - start))}ms`; }
        catch { latency = 'Timeout'; }
      }
      res.json({ success: latency !== 'Timeout' && latency !== 'Error', latency, target });
    }
  });
  router.get('/ip/geolocation', wrap(async (req, res) => {
    const ip = String(req.query.ip || '').trim();
    if (ctx.runtime) {
      try {
        const r = await fetch(`https://ipinfo.io/${encodeURIComponent(ip)}/json`, { signal: AbortSignal.timeout(3000), headers: { 'User-Agent': 'DockWer/1.0' } });
        if (!r.ok) throw new Error(`HTTP ${r.status}`);
        const j = await r.json();
        if (j.bogon || (!j.ip && !j.country)) throw new Error('not found');
        return res.json({ data: { status: 'success', countryCode: j.country || '', query: j.ip || ip, city: j.city || '', region: j.region || '', country: j.country || '' }, message: '', success: true });
      } catch (e) {
        return res.json({ data: { status: 'fail' }, message: '', success: false });
      }
    }
    const countryCode = ip.startsWith('192.168.') || ip.startsWith('10.') || ip.startsWith('127.') || ip === 'localhost' ? 'CN' : (ip.startsWith('8.8.') ? 'US' : 'CN');
    res.json({ status: 'success', countryCode, query: ip });
  }));
  router.get('/search_engines/settings', wrap((req, res) => {
    res.json(store.state.settings.search_engines_settings || store.state.settings.search_engines || {});
  }));
  router.post('/search_engines/settings', wrap((req, res) => {
    const b = req.body || {};
    const merged = {
      search_open_in_new_tab: b.search_open_in_new_tab ?? true,
      show_search_box: b.show_search_box ?? true,
      show_search_box_in_mobile: b.show_search_box_in_mobile ?? true,
      default_search_engine_id: b.default_search_engine_id || '',
      search_engines: Array.isArray(b.search_engines) ? b.search_engines : store.state.settings.search_engines.search_engines,
    };
    store.state.settings.search_engines_settings = merged;
    store.state.settings.search_engines = merged;
    store.save();
    res.json({ message: '更新成功', success: true });
  }));
  router.put('/search_engines/settings', wrap((req, res) => {
    const b = req.body || {};
    const merged = { ...(store.state.settings.search_engines_settings || store.state.settings.search_engines || {}), ...b };
    store.state.settings.search_engines_settings = merged;
    store.state.settings.search_engines = merged;
    store.save();
    res.json({ message: '更新成功', success: true });
  }));

  // ============================== Generic settings/config ==============================
  router.get('/system/settings/:name', wrap((req, res) => {
    const value = store.getSettings(req.params.name);
    res.json(value);
  }));
  router.get('/system/config/:name', wrap((req, res) => res.json(store.getConfig(req.params.name))));
  router.post('/system/save_settings', wrap((req, res) => {
    const { name, settings } = req.body || {};
    if (!name || !/^[a-zA-Z0-9_-]+$/.test(String(name))) return fail(res, 400, '无效的配置名称');
    store.saveSettings(name, settings ?? {});
    store.save();
    if (name !== 'theme') store.log('INFO', `系统设置 ${name} 已保存`);
    ok(res, null, { message: '设置保存成功' });
  }));
  router.post('/system/save_config', wrap((req, res) => {
    const { name, settings } = req.body || {};
    if (!name || !/^[a-zA-Z0-9_-]+$/.test(String(name))) return fail(res, 400, '无效的配置名称');
    store.saveConfig(name, settings ?? {});
    store.save();
    ok(res, null, { message: '配置保存成功' });
  }));
  router.get('/docker_daemon/config', (req, res) => res.json(store.getConfig('docker_daemon') || {}));
  router.post('/docker_daemon/config', (req, res) => {
    store.saveConfig('docker_daemon', req.body || {});
    store.save();
    ok(res, null, { message: 'Docker 守护进程配置已保存' });
  });

  // ============================== Telegram / bot notifications ==============================
  async function sendTelegram(token, chatId, text) {
    if (!token || !chatId) throw new Error('请先填写 Bot Token 与 Chat ID');
    const r = await fetch(`https://api.telegram.org/bot${encodeURIComponent(token)}/sendMessage`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ chat_id: chatId, text }),
      signal: AbortSignal.timeout(8000),
    });
    let j = null;
    try { j = await r.json(); } catch {}
    if (!r.ok || j?.ok === false) throw new Error(j?.description || `Telegram API 返回 HTTP ${r.status}`);
    return j;
  }
  router.post('/system/telegram_test', wrap(async (req, res) => {
    const tg = store.state.settings.notify_config?.telegram || {};
    const token = req.body?.bot_token || tg.bot_token;
    const chatId = req.body?.chat_id || tg.chat_id;
    if (!token) return fail(res, 400, '请先填写 Bot Token');
    if (!ctx.runtime) return ok(res, null, { message: '测试消息已提交（演示模式）' });
    if (!chatId) return fail(res, 400, '请先填写 Chat ID');
    try {
      await sendTelegram(token, chatId, `DockWer 测试消息 · ${new Date().toLocaleString('zh-CN', { hour12: false })}`);
      ok(res, null, { message: '测试消息发送成功' });
    } catch (e) {
      const status = /api\.telegram\.org|fetch failed|timeout/i.test(e.message) ? 502 : 400;
      fail(res, status, `Telegram 测试失败: ${e.message}`);
    }
  }));
  router.post('/docker-bot/run-update-notification', wrap(async (req, res) => {
    if (ctx.runtime) await ctx.runtime.syncStore().catch(() => {});
    const targets = store.state.containers.filter((c) => c.has_update);
    const tg = store.state.settings.notify_config?.telegram || {};
    let sent = false, notifyError = null;
    if (targets.length && tg.switch && tg.bot_token && tg.chat_id) {
      try {
        await sendTelegram(tg.bot_token, tg.chat_id, `DockWer 发现 ${targets.length} 个容器有可用更新:\n${targets.map((c) => `- ${c.name}: ${c.image}`).join('\n')}`);
        sent = true;
      } catch (e) { notifyError = e.message; }
    }
    ok(res, { checked: store.state.containers.length, updates: targets.length, sent, notify_error: notifyError }, { message: `更新检查完成，检查 ${store.state.containers.length} 个容器，发现 ${targets.length} 个更新` });
  }));
  router.post('/docker-bot/run-auto-update', wrap(async (req, res) => {
    if (!ctx.runtime) {
      const targets = store.state.containers.filter((c) => c.has_update);
      for (const c of targets) { c.image = c.image.replace(/10\.10\.3/g, '10.10.4').replace(/v1\.123\.0/g, 'v1.124.0'); c.has_update = false; }
      store.save();
      return ok(res, { updated: targets.length }, { message: `已处理 ${targets.length} 个容器更新` });
    }
    await ctx.runtime.syncStore().catch(() => {});
    const targets = store.state.containers.filter((c) => c.has_update);
    const taskIds = [];
    for (const c of targets) {
      try { const task = await ctx.runtime.startContainerUpdateTask(c.id, { pull_image: true }); taskIds.push(task.id); } catch {}
    }
    ok(res, { updated: targets.length, task_ids: taskIds }, { message: `已提交 ${targets.length} 个容器更新任务` });
  }));

  // ============================== Icons ==============================
  router.get('/icons/local/list', wrap((req, res) => ok(res, { icons: iconList(iconsDir) })));
  router.post('/icons/local/upload', uploadAny, wrap((req, res) => {
    const file = fileFrom(req, 'file') || (req.files && req.files[0]);
    if (!file) return fail(res, 400, '请选择图标文件');
    const ext = extOf(file.originalname) || extFromContentType(file.mimetype);
    if (!ICON_EXT.has(ext)) return fail(res, 400, '不支持的图标格式');
    const base = safeFilePart(file.originalname.replace(/\.[^.]+$/, ''), 'icon');
    let name = `${base}.${ext}`;
    if (fs.existsSync(path.join(iconsDir, name))) name = `${base}-${uid(2)}.${ext}`;
    fs.writeFileSync(path.join(iconsDir, name), file.buffer);
    ok(res, { filename: name }, { message: '图标上传成功' });
  }));
  router.post('/icons/local/batch-upload', uploadAny, wrap((req, res) => {
    const files = filesFrom(req, 'files').length ? filesFrom(req, 'files') : (req.files || []);
    if (!files.length) return fail(res, 400, '请选择要上传的图标');
    const uploaded = [], failed = [];
    for (const file of files) {
      const ext = extOf(file.originalname) || extFromContentType(file.mimetype);
      if (!ICON_EXT.has(ext)) { failed.push({ name: file.originalname, error: '不支持的格式' }); continue; }
      const base = safeFilePart(file.originalname.replace(/\.[^.]+$/, ''), 'icon');
      let name = `${base}.${ext}`;
      if (fs.existsSync(path.join(iconsDir, name))) name = `${base}-${uid(2)}.${ext}`;
      fs.writeFileSync(path.join(iconsDir, name), file.buffer);
      uploaded.push(name);
    }
    ok(res, { uploaded, failed }, { message: `成功上传 ${uploaded.length} 个图标` });
  }));
  router.delete('/icons/local/:name', wrap((req, res) => {
    const name = path.basename(decodeURIComponent(req.params.name));
    const file = path.join(iconsDir, name);
    if (!fs.existsSync(file)) return fail(res, 404, '图标不存在');
    fs.unlinkSync(file);
    ok(res, null, { message: '图标删除成功' });
  }));
  router.post('/icons/local/batch-delete', wrap((req, res) => {
    const names = Array.isArray(req.body?.icon_names) ? req.body.icon_names : (Array.isArray(req.body) ? req.body : []);
    const deleted = [], failed = [];
    for (const n of names) {
      const name = path.basename(String(n));
      const file = path.join(iconsDir, name);
      if (fs.existsSync(file)) { fs.unlinkSync(file); deleted.push(name); } else failed.push(name);
    }
    ok(res, { deleted, failed }, { message: `成功删除 ${deleted.length} 个图标` });
  }));
  async function saveIconFromUrl(url, desiredName) {
    let buffer, contentType;
    if (String(url).startsWith('data:image/')) {
      const m = String(url).match(/^data:([^;]+);base64,(.*)$/s);
      if (!m) throw new Error('无效的 data URL');
      buffer = Buffer.from(m[2], 'base64'); contentType = m[1];
    } else {
      const r = await fetchBuffer(url, 10 * 1024 * 1024); buffer = r.buffer; contentType = r.contentType;
    }
    let ext = extOf(desiredName) || extOf(new URL(url, 'http://x').pathname) || extFromContentType(contentType) || 'png';
    if (!ICON_EXT.has(ext)) ext = extFromContentType(contentType) || 'png';
    if (!ICON_EXT.has(ext)) throw new Error('远程资源不是有效的图标图片');
    let base = safeFilePart((desiredName || '').replace(/\.[^.]+$/, '') || 'icon', 'icon');
    let name = `${base}.${ext}`;
    if (fs.existsSync(path.join(iconsDir, name))) name = `${base}-${sha256(url).slice(0, 6)}.${ext}`;
    fs.writeFileSync(path.join(iconsDir, name), buffer);
    return name;
  }
  router.post('/icons/download-from-url', wrap(async (req, res) => {
    const url = String(req.body?.url || '').trim();
    if (!url) return fail(res, 400, '请输入图标 URL');
    const filename = await saveIconFromUrl(url);
    ok(res, { filename }, { message: '图标下载成功' });
  }));
  router.post('/icons/upload-from-url', wrap(async (req, res) => {
    const url = String(req.body?.url || req.body?.data || '').trim();
    if (!url) return fail(res, 400, '缺少图标地址');
    const filename = await saveIconFromUrl(url, req.body?.filename || '');
    ok(res, { filename }, { message: '图标上传成功' });
  }));
  router.post('/icons/fetch-from-url', wrap(async (req, res) => {
    const url = String(req.body?.url || '').trim();
    if (!/^https?:\/\//i.test(url)) return fail(res, 400, '请输入有效的 http/https 地址');
    const fetched = await fetchBuffer(url, 2 * 1024 * 1024);
    const ct = fetched.contentType.toLowerCase();
    if (ct.startsWith('image/')) {
      const name = path.basename(new URL(url).pathname) || 'favicon';
      return ok(res, { icons: [{ url, name, type: ct, data: `data:${ct.split(';')[0]};base64,${fetched.buffer.toString('base64')}` }] });
    }
    const html = fetched.buffer.toString('utf8');
    const icons = [];
    const seen = new Set();
    const linkRe = /<link\b[^>]*>/gi;
    for (const tag of html.match(linkRe) || []) {
      if (!/rel\s*=\s*["'][^"']*(?:icon|apple-touch-icon)[^"']*["']/i.test(tag)) continue;
      const href = (tag.match(/href\s*=\s*["']([^"']+)["']/i) || [])[1];
      if (!href) continue;
      try {
        const abs = new URL(href, url).toString();
        if (seen.has(abs)) continue; seen.add(abs);
        const name = path.basename(new URL(abs).pathname) || 'favicon.ico';
        icons.push({ url: abs, name, type: 'image/*', data: '' });
      } catch {}
      if (icons.length >= 8) break;
    }
    if (!icons.length) {
      const abs = new URL('/favicon.ico', url).toString();
      icons.push({ url: abs, name: 'favicon.ico', type: 'image/x-icon', data: '' });
    }
    ok(res, { icons });
  }));
  router.post('/icons/match', wrap((req, res) => {
    const names = Array.isArray(req.body) ? req.body : (Array.isArray(req.body?.names) ? req.body.names : []);
    const icons = iconList(iconsDir);
    const parsed = icons.map((ic) => ({ ...ic, key: normalizeIconKey(ic.name) }));
    const matches = names.map((raw) => {
      const name = String(raw || '');
      const key = normalizeIconKey(name);
      let best = null, bestScore = 0, bestType = 'auto';
      for (const ic of parsed) {
        let score = 0, type = 'similarity';
        if (key === ic.key) { score = 100; type = 'exact'; }
        else if (key && ic.key && (key.includes(ic.key) || ic.key.includes(key))) {
          const shorter = Math.min(key.length, ic.key.length), longer = Math.max(key.length, ic.key.length);
          score = 60 + Math.round((shorter / longer) * 25);
        } else {
          const parts = key.split(/(?=[a-z])|[0-9]+/).filter((x) => x.length >= 4);
          if (parts.some((p) => ic.key.includes(p))) { score = 62; type = 'keyword'; }
        }
        if (score > bestScore) { bestScore = score; best = ic; bestType = type; }
      }
      return bestScore >= 60 && best ? {
        container_name: name, name, match_type: bestType,
        matched_icon: { name: best.name, display_name: best.display_name, url: '' },
      } : { container_name: name, name, match_type: 'none', matched_icon: null };
    });
    ok(res, { matches });
  }));

  // ============================== Backgrounds ==============================
  router.get('/backgrounds/local/list', wrap((req, res) => ok(res, { backgrounds: bgList(backgroundsDir), files: bgList(backgroundsDir) })));
  router.get('/backgrounds/current', wrap((req, res) => {
    const mobile = ['true', '1'].includes(String(req.query.is_mobile));
    ok(res, { background_name: mobile ? store.state.currentBackground.mobile : store.state.currentBackground.desktop });
  }));
  router.post('/backgrounds/current', wrap((req, res) => {
    const b = req.body || {};
    const slot = b.is_mobile ? 'mobile' : 'desktop';
    const name = b.background_name || null;
    store.state.currentBackground[slot] = name;
    const d = store.state.settings.dashboard;
    if (slot === 'mobile') d.mobile_background_name = name; else d.pc_background_name = name;
    store.save();
    ok(res, null, { message: '背景设置成功' });
  }));
  router.post('/backgrounds/local/batch-upload', uploadAny, wrap((req, res) => {
    const files = filesFrom(req, 'files').length ? filesFrom(req, 'files') : (req.files || []);
    if (!files.length) return fail(res, 400, '请选择背景文件');
    const uploaded = [];
    for (const file of files) {
      const ext = extOf(file.originalname) || extFromContentType(file.mimetype);
      if (!BG_EXT.has(ext)) continue;
      const base = safeFilePart(file.originalname.replace(/\.[^.]+$/, ''), 'background');
      let filename = `${base}.${ext}`;
      if (fs.existsSync(path.join(backgroundsDir, filename))) filename = `${base}-${uid(2)}.${ext}`;
      fs.writeFileSync(path.join(backgroundsDir, filename), file.buffer);
      uploaded.push(filename.replace(/\.[^.]+$/, ''));
    }
    if (!uploaded.length) return fail(res, 400, '未找到支持的图片或视频文件');
    ok(res, { uploaded }, { message: '背景上传成功' });
  }));
  router.delete('/backgrounds/local/:name', wrap((req, res) => {
    const file = resolveBgFile(backgroundsDir, req.params.name);
    if (!file) return fail(res, 404, '背景不存在');
    fs.unlinkSync(file);
    ok(res, null, { message: '背景删除成功' });
  }));
  router.post('/backgrounds/local/batch-delete', wrap((req, res) => {
    const names = Array.isArray(req.body) ? req.body : (Array.isArray(req.body?.names) ? req.body.names : []);
    const deleted = [], failed = [];
    for (const n of names) {
      const file = resolveBgFile(backgroundsDir, String(n));
      if (file) { fs.unlinkSync(file); deleted.push(n); } else failed.push(n);
    }
    ok(res, { deleted, failed }, { message: `成功删除 ${deleted.length} 个背景` });
  }));
  router.post('/backgrounds/local/download-from-urls', wrap(async (req, res) => {
    const urls = Array.isArray(req.body?.urls) ? req.body.urls : [];
    const downloaded = [], failed = [];
    for (const raw of urls) {
      try {
        const u = new URL(String(raw));
        const r = await fetchBuffer(u.toString(), 60 * 1024 * 1024);
        let ext = extOf(u.pathname) || extFromContentType(r.contentType) || 'jpg';
        if (!BG_EXT.has(ext)) ext = extFromContentType(r.contentType) || 'jpg';
        if (!BG_EXT.has(ext)) throw new Error('不支持的远程文件类型');
        const base = safeFilePart(u.pathname.split('/').pop()?.replace(/\.[^.]+$/, '') || `remote-${downloaded.length + 1}`, 'background');
        let filename = `${base}.${ext}`;
        if (fs.existsSync(path.join(backgroundsDir, filename))) filename = `${base}-${uid(2)}.${ext}`;
        fs.writeFileSync(path.join(backgroundsDir, filename), r.buffer);
        downloaded.push({ url: u.toString(), name: filename.replace(/\.[^.]+$/, '') });
      } catch (e) { failed.push({ url: raw, error: e.message }); }
    }
    ok(res, { downloaded, failed });
  }));

  // ============================== System / backup / logging ==============================
  router.get('/system/restart', (req, res) => {
    store.log('INFO', '收到重新加载请求，配置与服务已重新载入');
    res.json({ success: true, message: '服务已重新加载配置' });
  });
  router.get('/system/backup', wrap((req, res) => {
    const zip = new AdmZip();
    zip.addFile('state.json', Buffer.from(JSON.stringify(store.state, null, 2), 'utf8'));
    const addDir = (dir, prefix) => {
      if (!fs.existsSync(dir)) return;
      for (const name of fs.readdirSync(dir)) {
        const full = path.join(dir, name);
        if (fs.statSync(full).isFile()) zip.addLocalFile(full, prefix);
      }
    };
    addDir(iconsDir, 'icons');
    addDir(backgroundsDir, 'backgrounds');
    for (const p of store.state.projects) {
      zip.addFile(`compose/${p.name}/${store.composeFilename()}`, Buffer.from(p.config || '', 'utf8'));
      zip.addFile(`compose/${p.name}/.env`, Buffer.from(p.env_content || '', 'utf8'));
    }
    addDir(path.dirname(store.logFile), 'logs');
    const stamp = new Date().toISOString().replace(/[:.\-T]/g, '').slice(0, 14);
    res.setHeader('Content-Type', 'application/zip');
    res.setHeader('Content-Disposition', `attachment; filename="dockwer_backup_${stamp}.zip"`);
    res.send(zip.toBuffer());
  }));
  router.post('/system/restore', uploadAny, wrap((req, res) => {
    const file = (req.files && req.files[0]) || null;
    if (!file) return fail(res, 400, '请选择备份文件');
    let zip;
    try { zip = new AdmZip(file.buffer); } catch { return fail(res, 400, '备份文件不是有效的 ZIP 压缩包'); }
    const stateEntry = zip.getEntry('state.json');
    if (!stateEntry) return fail(res, 400, '备份文件缺少 state.json');
    let restored;
    try { restored = JSON.parse(stateEntry.getData().toString('utf8')); } catch { return fail(res, 400, '备份的 state.json 无法解析'); }
    const jwtSecret = store.state.jwt_secret;
    for (const key of ['auth', 'groups', 'containers', 'customCards', 'projects', 'publicEnv', 'pinnedContainers', 'pinnedCompose', 'images', 'networks', 'volumes', 'agents', 'settings', 'configs', 'currentBackground']) {
      if (restored[key] !== undefined) store.state[key] = restored[key];
    }
    store.state.jwt_secret = jwtSecret;
    for (const entry of zip.getEntries()) {
      const n = entry.entryName.replaceAll('\\', '/');
      if (entry.isDirectory || n.includes('..')) continue;
      if (n.startsWith('icons/') || n.startsWith('backgrounds/')) {
        const target = path.join(dataDir, n);
        ensureDir(path.dirname(target));
        fs.writeFileSync(target, entry.getData());
      }
    }
    writeProjectFiles(dataDir, store.state.projects, store.composeFilename());
    store.log('INFO', '已从备份恢复配置');
    store.save();
    ok(res, null, { message: '配置恢复成功' });
  }));
  router.post('/system/clear_logs', wrap((req, res) => {
    store.state.logs = [];
    try { fs.writeFileSync(store.logFile, '', 'utf8'); } catch {}
    store.logEmitter.emit('clear');
    store.save();
    ok(res, null, { message: '日志已清空' });
  }));
  router.get('/system/logging', (req, res) => {
    if (!verifyToken(store, req.query.token)) return res.status(401).json({ detail: 'Not authenticated' });
    res.writeHead(200, { 'Content-Type': 'text/event-stream; charset=utf-8', 'Cache-Control': 'no-cache, no-transform', Connection: 'keep-alive', 'X-Accel-Buffering': 'no' });
    res.write('retry: 3000\n\n');
    const logfile = String(req.query.logfile || 'dockwer.log');
    const lengthRaw = Number(req.query.length || 300);
    let lines = [...store.state.logs];
    if (Number.isFinite(lengthRaw) && lengthRaw > 0) lines = lines.slice(-lengthRaw);
    const sendLine = (line) => { if (!res.writableEnded) res.write(`data: ${String(line).replace(/\r?\n/g, ' ')}\n\n`); };
    for (const line of lines) sendLine(line);
    const onLine = (line) => sendLine(line);
    const onClear = () => { if (!res.writableEnded) res.write('event: clear\ndata: cleared\n\n'); };
    store.logEmitter.on('line', onLine);
    store.logEmitter.on('clear', onClear);
    const hb = setInterval(() => { if (!res.writableEnded) res.write(': keep-alive\n\n'); }, 15000);
    req.on('close', () => { clearInterval(hb); store.logEmitter.off('line', onLine); store.logEmitter.off('clear', onClear); });
  });
}
