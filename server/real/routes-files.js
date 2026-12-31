import fs from 'node:fs';
import path from 'node:path';
import AdmZip from 'adm-zip';
import mime from 'mime-types';
import { wrap, ok, fail } from '../http.js';
import { uniqueName } from '../utils.js';

function extOf(name = '') { return path.extname(name).slice(1).toLowerCase(); }
function truthy(v) { return ['true', '1', 'yes', 'on'].includes(String(v).toLowerCase()); }
function apiPath(p) { return String(p).replace(/\\/g, '/'); }
function decodePath(v) {
  return String(v || '');
}
function safeRelZip(rel) {
  const cleaned = String(rel || '').replace(/\\/g, '/').replace(/^\/+/, '');
  if (!cleaned || /^[a-zA-Z]:/.test(cleaned)) return null;
  const norm = path.posix.normalize(cleaned);
  if (!norm || norm === '.' || norm === '..' || norm.startsWith('../')) return null;
  return norm;
}

export function registerRealFileRoutes(router, ctx) {
  const { store, upload, runtime } = ctx;
  const root = path.resolve(
    process.env.DOCKWER_FILE_ROOT ||
    (fs.existsSync('/app') && ctx.rootDir === '/app' ? '/app' : ctx.rootDir),
  );
  fs.mkdirSync(root, { recursive: true });
  const uploadMw = upload.any();

  const fmSettings = () => {
    store.state.settings.file_manager_settings ||= { show_hidden_files: false, default_dir: apiPath(root) };
    return store.state.settings.file_manager_settings;
  };
  // In real mode the default directory is the real filesystem root we serve.
  if (!fmSettings().default_dir || !path.isAbsolute(fmSettings().default_dir)) fmSettings().default_dir = apiPath(root);

  const resolvePath = (input) => {
    let raw = decodePath(input || root);
    if (!raw) raw = root;
    if (raw.includes('\0')) throw Object.assign(new Error('无效路径'), { statusCode: 400 });
    const full = path.isAbsolute(raw) ? path.resolve(raw) : path.resolve(root, raw);
    return full;
  };
  const itemOf = (full, name) => {
    let st;
    try { st = fs.statSync(full); } catch { st = fs.lstatSync(full); }
    const isDir = st.isDirectory();
    return {
      name,
      path: apiPath(full),
      type: isDir ? 'dir' : 'file',
      size: isDir ? 0 : st.size,
      extension: isDir ? '' : extOf(name),
      mtime: Math.floor(st.mtimeMs / 1000),
    };
  };
  const listDir = (full, showHidden) => fs.readdirSync(full, { withFileTypes: true })
    .filter((e) => showHidden || !e.name.startsWith('.'))
    .map((e) => itemOf(path.join(full, e.name), e.name))
    .sort((a, b) => {
      if (a.type !== b.type) return a.type === 'dir' ? -1 : 1;
      return a.name.localeCompare(b.name, 'zh-Hans-CN', { numeric: true, sensitivity: 'base' });
    });
  const includeHidden = (req) => {
    if (req.query.show_hidden !== undefined) return truthy(req.query.show_hidden);
    return !!fmSettings().show_hidden_files;
  };
  const addPathToZip = (zip, full, base) => {
    const st = fs.statSync(full);
    if (st.isFile()) { zip.addFile(base, fs.readFileSync(full)); return; }
    const walk = (dir, rel) => {
      const entries = fs.readdirSync(dir, { withFileTypes: true }).filter((e) => !e.name.startsWith('.'));
      if (!entries.length) zip.addFile(`${base}/${rel ? rel + '/' : ''}.keep`, Buffer.alloc(0));
      for (const e of entries) {
        const child = path.join(dir, e.name);
        const childRel = rel ? `${rel}/${e.name}` : e.name;
        const cst = fs.statSync(child);
        if (cst.isDirectory()) walk(child, childRel);
        else if (cst.isFile()) zip.addFile(`${base}/${childRel}`, fs.readFileSync(child));
      }
    };
    walk(full, '');
  };

  router.get('/finder/initial_dirs', wrap((req, res) => {
    let files = [];
    try { files = listDir(root, includeHidden(req)); } catch {}
    res.json({ data: { files, segments: [{ name: '根目录', path: '/' }] }, success: true });
  }));

  router.get('/finder/listfile', wrap((req, res) => {
    let full;
    try { full = resolvePath(req.query.path || root); } catch (e) { return fail(res, 400, e.message); }
    if (!fs.existsSync(full)) return fail(res, 404, '路径不存在');
    if (!fs.statSync(full).isDirectory()) return fail(res, 400, '目标不是文件夹');
    res.json(listDir(full, includeHidden(req)));
  }));

  router.get('/finder/settings', wrap((req, res) => {
    ok(res, { show_hidden_files: !!fmSettings().show_hidden_files }, { message: '获取成功' });
  }));
  router.post('/finder/settings', wrap((req, res) => {
    const b = req.body || {};
    if (b.show_hidden_files !== undefined) fmSettings().show_hidden_files = !!b.show_hidden_files;
    store.save();
    res.json({ message: '保存成功', success: true });
  }));

  router.get('/finder/default_dir', wrap((req, res) => {
    ok(res, { default_dir: fmSettings().default_dir || apiPath(root) });
  }));
  router.post('/finder/default_dir', wrap((req, res) => {
    const dir = decodePath(req.body?.default_dir || '');
    if (!dir) return fail(res, 400, '目录不能为空');
    const full = path.isAbsolute(dir) ? path.resolve(dir) : path.resolve(root, dir);
    if (!fs.existsSync(full) || !fs.statSync(full).isDirectory()) return fail(res, 400, '目录不存在');
    fmSettings().default_dir = apiPath(full);
    store.save();
    res.json({ message: '配置保存成功', success: true });
  }));

  router.get('/finder/mkdir', wrap(async (req, res) => {
    const full = resolvePath(req.query.path || req.body?.path);
    fs.mkdirSync(full, { recursive: true });
    res.json({ message: '创建成功', success: true });
  }));

  const handleUpload = wrap(async (req, res) => {
    const file = (req.files || []).find((f) => f.fieldname === 'file') || (req.files || [])[0];
    if (!file) return fail(res, 400, '请选择要上传的文件');
    let target = decodePath(req.body?.target_path || req.body?.path || root);
    let full = path.isAbsolute(target) ? path.resolve(target) : path.resolve(root, target);
    if (fs.existsSync(full) && fs.statSync(full).isDirectory()) full = path.join(full, path.basename(file.originalname));
    else if (target.endsWith('/') || target.endsWith('\\')) {
      fs.mkdirSync(full, { recursive: true });
      full = path.join(full, path.basename(file.originalname));
    }
    fs.mkdirSync(path.dirname(full), { recursive: true });
    fs.writeFileSync(full, file.buffer);
    ok(res, { path: apiPath(full), size: file.buffer.length }, { message: '上传成功' });
  });
  router.post('/finder/upload', uploadMw, handleUpload);

  router.post('/finder/upload-folder-package', uploadMw, wrap(async (req, res) => {
    const file = (req.files || []).find((f) => f.fieldname === 'file') || (req.files || [])[0];
    if (!file) return fail(res, 400, '请选择要上传的文件夹压缩包');
    const target = resolvePath(req.body?.target_path || root);
    const folderName = String(req.body?.folder_name || file.originalname.replace(/\.(zip|tar|gz)$/i, '') || 'folder').replace(/[\\/]/g, '_') || 'folder';
    const dest = path.join(target, folderName);
    fs.mkdirSync(dest, { recursive: true });
    const isZip = file.buffer.length > 4 && file.buffer[0] === 0x50 && file.buffer[1] === 0x4b;
    if (!isZip) {
      const f = path.join(dest, path.basename(file.originalname));
      fs.writeFileSync(f, file.buffer);
      return ok(res, { path: apiPath(f), size: file.buffer.length }, { message: '上传成功' });
    }
    let zip;
    try { zip = new AdmZip(file.buffer); } catch (e) { return fail(res, 400, `压缩包无法解析: ${e.message}`); }
    let count = 0;
    for (const entry of zip.getEntries()) {
      const rel = safeRelZip(entry.entryName);
      if (!rel) continue;
      const out = path.join(dest, ...rel.split('/'));
      if (!out.startsWith(dest + path.sep) && out !== dest) continue;
      if (entry.isDirectory) { fs.mkdirSync(out, { recursive: true }); continue; }
      fs.mkdirSync(path.dirname(out), { recursive: true });
      fs.writeFileSync(out, entry.getData());
      count++;
    }
    ok(res, { path: apiPath(dest), files: count }, { message: '上传成功' });
  }));

  router.get('/finder/readfile', wrap((req, res) => {
    const full = resolvePath(req.query.path);
    if (!fs.existsSync(full) || !fs.statSync(full).isFile()) return res.status(404).json({ message: '文件不存在', success: false });
    const st = fs.statSync(full);
    if (st.size > 32 * 1024 * 1024) return res.status(413).json({ message: '文件过大，无法在线编辑', success: false });
    res.json({ content: fs.readFileSync(full, 'utf8') });
  }));

  router.post('/finder/writefile', wrap((req, res) => {
    const full = resolvePath(req.body?.path);
    fs.mkdirSync(path.dirname(full), { recursive: true });
    fs.writeFileSync(full, String(req.body?.content ?? ''), 'utf8');
    res.json({ message: '保存成功', success: true });
  }));

  router.get('/finder/preview', wrap((req, res) => {
    const full = resolvePath(req.query.path);
    if (!fs.existsSync(full) || !fs.statSync(full).isFile()) return res.status(404).end();
    res.setHeader('Content-Type', mime.lookup(full) || 'application/octet-stream');
    res.setHeader('Cache-Control', 'private, max-age=60');
    res.sendFile(full);
  }));

  router.get('/finder/download', wrap((req, res) => {
    const full = resolvePath(req.query.path);
    if (!fs.existsSync(full)) return res.status(404).json({ message: '路径不存在', success: false });
    const base = path.basename(full);
    if (fs.statSync(full).isFile()) {
      res.download(full, base);
    } else {
      const zip = new AdmZip();
      addPathToZip(zip, full, base);
      res.setHeader('Content-Type', 'application/zip');
      res.setHeader('Content-Disposition', `attachment; filename="${encodeURIComponent(base)}.zip"`);
      res.send(zip.toBuffer());
    }
  }));

  router.post('/finder/download-batch', wrap((req, res) => {
    const paths = Array.isArray(req.body?.paths) ? req.body.paths : (Array.isArray(req.body) ? req.body : []);
    if (!paths.length) return fail(res, 400, '请选择要下载的文件');
    const zip = new AdmZip();
    const used = new Set();
    for (const p of paths) {
      const full = resolvePath(p);
      if (!fs.existsSync(full)) continue;
      let base = path.basename(full) || 'file';
      let candidate = base, i = 1;
      while (used.has(candidate)) candidate = `${base}-${i++}`;
      used.add(candidate);
      addPathToZip(zip, full, candidate);
    }
    res.setHeader('Content-Type', 'application/zip');
    res.setHeader('Content-Disposition', `attachment; filename="dockwer_files_${Date.now()}.zip"`);
    res.send(zip.toBuffer());
  }));

  router.get('/finder/rename', wrap((req, res) => {
    const full = resolvePath(req.query.path);
    const newName = String(req.query.new_name || '').trim();
    if (!newName || newName === '.' || newName === '..' || /[\\/]/.test(newName)) return fail(res, 400, '无效的新名称');
    if (!fs.existsSync(full)) return fail(res, 404, '路径不存在');
    const dest = path.join(path.dirname(full), newName);
    if (fs.existsSync(dest)) return fail(res, 409, '目标名称已存在');
    fs.renameSync(full, dest);
    res.json({ message: '重命名成功', success: true });
  }));

  router.get('/finder/delete', wrap((req, res) => {
    const full = resolvePath(req.query.path);
    if (full === root || path.dirname(full) === full) return fail(res, 400, '不能删除根目录');
    if (!fs.existsSync(full)) return fail(res, 404, '路径不存在');
    fs.rmSync(full, { recursive: true, force: true });
    res.json({ message: '删除成功', success: true });
  }));

  router.post('/finder/paste', wrap((req, res) => {
    const src = resolvePath(req.body?.source_path);
    let target = resolvePath(req.body?.target_path);
    const op = String(req.body?.operation || 'copy').toLowerCase();
    if (!fs.existsSync(src)) return fail(res, 404, '源路径不存在');
    const srcStat = fs.statSync(src);
    const rawTarget = String(req.body?.target_path || '');
    const isDirTarget = (fs.existsSync(target) && fs.statSync(target).isDirectory()) || rawTarget.endsWith('/') || rawTarget.endsWith('\\');
    const destDir = isDirTarget ? target : path.dirname(target);
    if (isDirTarget) {
      target = path.join(target, path.basename(src));
    }
    if (srcStat.isDirectory()) {
      const rel = path.relative(src, destDir);
      if (rel === '' || (!rel.startsWith('..') && !path.isAbsolute(rel))) {
        return fail(res, 400, '不能将文件夹粘贴到自身或其子目录中');
      }
    }
    if (isDirTarget && !fs.existsSync(destDir)) {
      fs.mkdirSync(destDir, { recursive: true });
    }
    if (target === src) {
      if (op === 'cut' || op === 'move') return fail(res, 400, '源路径和目标路径相同');
    }
    if (fs.existsSync(target)) {
      if (op === 'cut' || op === 'move') return fail(res, 409, '目标路径已存在');
      // Copying into the same directory behaves like a file manager: pick a
      // non-conflicting sibling name instead of overwriting the source.
      target = path.join(destDir, uniqueName(fs.readdirSync(destDir), path.basename(target)));
    }
    fs.mkdirSync(path.dirname(target), { recursive: true });
    if (op === 'cut' || op === 'move') {
      try { fs.renameSync(src, target); }
      catch (e) {
        if (e.code !== 'EXDEV') throw e;
        fs.cpSync(src, target, { recursive: true });
        fs.rmSync(src, { recursive: true, force: true });
      }
    } else {
      fs.cpSync(src, target, { recursive: true, errorOnExist: true });
    }
    res.json({ message: '操作成功', success: true });
  }));
}
