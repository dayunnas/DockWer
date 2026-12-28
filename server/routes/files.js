import fs from 'node:fs';
import path from 'node:path';
import AdmZip from 'adm-zip';
import mime from 'mime-types';
import { wrap, ok, fail, fileFrom } from '../http.js';
import { ensureDir, normPath, uniqueName } from '../utils.js';

const TEXT_LIMIT = 12 * 1024 * 1024;
const IMAGE_EXT = new Set(['jpg', 'jpeg', 'png', 'gif', 'webp', 'svg', 'bmp', 'ico']);

function extOf(name = '') { return path.extname(name).slice(1).toLowerCase(); }

export function registerFileRoutes(router, ctx) {
  const { store, dataDir, upload } = ctx;
  const filesRoot = path.join(dataDir, 'files');
  ensureDir(filesRoot);
  const uploadMw = upload.any();

  const fullPath = (virtual) => {
    const norm = normPath(decodeURIComponent(String(virtual || '/')));
    if (norm.includes('\0')) throw new Error('无效路径');
    const full = path.resolve(filesRoot, `.${norm}`);
    if (full !== filesRoot && !full.startsWith(filesRoot + path.sep)) throw new Error('路径越界');
    return { norm, full };
  };
  const virtualOf = (full) => '/' + path.relative(filesRoot, full).replaceAll(path.sep, '/');
  const itemOf = (full, name) => {
    const st = fs.lstatSync(full);
    const isDir = st.isDirectory();
    return {
      name, path: virtualOf(full), type: isDir ? 'dir' : 'file',
      extension: isDir ? '' : extOf(name), size: isDir ? 0 : st.size,
      mtime: Math.floor(st.mtimeMs / 1000), modified: Math.floor(st.mtimeMs / 1000),
    };
  };
  const listDir = (full, showHidden = false) => {
    const entries = fs.readdirSync(full, { withFileTypes: true }).filter((e) => showHidden || !e.name.startsWith('.'));
    return entries.map((e) => itemOf(path.join(full, e.name), e.name)).sort((a, b) => {
      if (a.type !== b.type) return a.type === 'dir' ? -1 : 1;
      return a.name.localeCompare(b.name, 'zh-Hans-CN', { numeric: true, sensitivity: 'base' });
    });
  };
  const truthy = (v) => ['true', '1', 'yes'].includes(String(v));
  const zipFolder = (zip, full, zipBase) => {
    const st = fs.statSync(full);
    if (st.isFile()) { zip.addLocalFile(full, path.posix.dirname(zipBase) === '.' ? '' : path.posix.dirname(zipBase), path.basename(zipBase)); return; }
    const walk = (dir, rel) => {
      for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
        const child = path.join(dir, e.name);
        const childRel = rel ? `${rel}/${e.name}` : e.name;
        if (e.isDirectory()) walk(child, childRel);
        else if (e.isFile()) zip.addFile(`${zipBase}/${childRel}`, fs.readFileSync(child));
      }
    };
    walk(full, '');
    if (!fs.readdirSync(full).length) zip.addFile(`${zipBase}/.keep`, Buffer.from(''));
  };

  router.get('/finder/initial_dirs', wrap((req, res) => {
    const showHidden = truthy(req.query.show_hidden);
    ok(res, { files: listDir(filesRoot, showHidden), segments: [{ name: '根目录', path: '/' }] });
  }));
  router.get('/finder/listfile', wrap((req, res) => {
    let entity;
    try { entity = fullPath(req.query.path || '/'); } catch (e) { return fail(res, 400, e.message); }
    if (!fs.existsSync(entity.full)) return fail(res, 404, '路径不存在');
    if (!fs.statSync(entity.full).isDirectory()) return fail(res, 400, '目标不是文件夹');
    res.json(listDir(entity.full, truthy(req.query.show_hidden)));
  }));
  router.get('/finder/settings', wrap((req, res) => {
    const s = store.state.settings.file_manager_settings || { show_hidden_files: false };
    ok(res, { show_hidden_files: !!s.show_hidden_files });
  }));
  router.post('/finder/settings', wrap((req, res) => {
    store.state.settings.file_manager_settings = {
      ...(store.state.settings.file_manager_settings || {}),
      show_hidden_files: !!req.body?.show_hidden_files,
    };
    store.save();
    ok(res, null, { message: '设置已保存' });
  }));
  router.get('/finder/default_dir', wrap((req, res) => {
    const s = store.state.settings.file_manager_settings || {};
    ok(res, { default_dir: s.default_dir || '' });
  }));
  router.post('/finder/default_dir', wrap((req, res) => {
    const dir = String(req.body?.default_dir || '').trim();
    if (dir) {
      try {
        const e = fullPath(dir);
        if (!fs.existsSync(e.full) || !fs.statSync(e.full).isDirectory()) return fail(res, 400, '默认目录不存在或不是文件夹');
      } catch { return fail(res, 400, '默认目录路径无效'); }
    }
    store.state.settings.file_manager_settings = {
      ...(store.state.settings.file_manager_settings || {}),
      default_dir: dir,
    };
    store.save();
    ok(res, null, { message: '默认目录已保存' });
  }));

  router.get('/finder/delete', wrap((req, res) => {
    let e; try { e = fullPath(req.query.path); } catch (err) { return fail(res, 400, err.message); }
    if (e.norm === '/') return fail(res, 400, '不能删除根目录');
    if (!fs.existsSync(e.full)) return fail(res, 404, '文件或文件夹不存在');
    fs.rmSync(e.full, { recursive: true, force: true });
    store.log('INFO', `文件管理: 删除 ${e.norm}`);
    ok(res, null, { message: '删除成功' });
  }));
  router.get('/finder/mkdir', wrap((req, res) => {
    let e; try { e = fullPath(req.query.path); } catch (err) { return fail(res, 400, err.message); }
    if (fs.existsSync(e.full)) return fail(res, 409, '目标文件夹已存在');
    fs.mkdirSync(e.full, { recursive: true });
    ok(res, null, { message: '创建成功' });
  }));
  router.get('/finder/rename', wrap((req, res) => {
    let e; try { e = fullPath(req.query.path); } catch (err) { return fail(res, 400, err.message); }
    if (!fs.existsSync(e.full)) return fail(res, 404, '文件或文件夹不存在');
    const newName = String(req.query.new_name || '').trim();
    if (!newName || /[\\/]/.test(newName) || newName === '.' || newName === '..') return fail(res, 400, '请输入有效的新名称');
    const dest = path.join(path.dirname(e.full), newName);
    if (dest !== e.full && fs.existsSync(dest)) return fail(res, 409, '同名文件或文件夹已存在');
    fs.renameSync(e.full, dest);
    ok(res, { path: virtualOf(dest) }, { message: '重命名成功' });
  }));
  router.get('/finder/readfile', wrap((req, res) => {
    let e; try { e = fullPath(req.query.path); } catch (err) { return fail(res, 400, err.message); }
    if (!fs.existsSync(e.full) || !fs.statSync(e.full).isFile()) return fail(res, 404, '文件不存在');
    const st = fs.statSync(e.full);
    if (st.size > TEXT_LIMIT) return fail(res, 413, '文件过大，无法在线编辑（上限 12MB）');
    const content = fs.readFileSync(e.full, 'utf8');
    ok(res, content, { content, path: e.norm });
  }));
  router.post('/finder/writefile', wrap((req, res) => {
    let e; try { e = fullPath(req.body?.path); } catch (err) { return fail(res, 400, err.message); }
    if (!fs.existsSync(e.full) || !fs.statSync(e.full).isFile()) return fail(res, 404, '文件不存在');
    fs.writeFileSync(e.full, String(req.body?.content ?? ''), 'utf8');
    ok(res, null, { message: '保存成功' });
  }));
  router.get('/finder/preview', wrap((req, res) => {
    let e; try { e = fullPath(req.query.path); } catch (err) { return res.status(400).end(); }
    if (!fs.existsSync(e.full) || !fs.statSync(e.full).isFile()) return res.status(404).end();
    if (!IMAGE_EXT.has(extOf(e.name || path.basename(e.full)))) return res.status(415).end();
    res.setHeader('Content-Type', mime.lookup(e.full) || 'application/octet-stream');
    res.sendFile(e.full);
  }));
  router.get('/finder/download', wrap((req, res) => {
    let e; try { e = fullPath(req.query.path); } catch (err) { return fail(res, 400, err.message); }
    if (!fs.existsSync(e.full)) return fail(res, 404, '文件不存在');
    if (fs.statSync(e.full).isFile()) {
      res.download(e.full, path.basename(e.full));
    } else {
      const zip = new AdmZip();
      zipFolder(zip, e.full, path.basename(e.full));
      res.setHeader('Content-Type', 'application/zip');
      res.setHeader('Content-Disposition', `attachment; filename="${encodeURIComponent(path.basename(e.full))}.zip"`);
      res.send(zip.toBuffer());
    }
  }));
  router.post('/finder/download-batch', wrap((req, res) => {
    const paths = Array.isArray(req.body?.paths) ? req.body.paths : [];
    if (!paths.length) return fail(res, 400, '请选择要下载的文件或文件夹');
    const zip = new AdmZip();
    const used = new Set();
    for (const vp of paths) {
      let e; try { e = fullPath(vp); } catch { continue; }
      if (!fs.existsSync(e.full)) continue;
      let base = path.basename(e.full);
      if (used.has(base)) base = uniqueName([...used], base);
      used.add(base);
      zipFolder(zip, e.full, base);
    }
    const stamp = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19);
    res.setHeader('Content-Type', 'application/zip');
    res.setHeader('Content-Disposition', `attachment; filename="download_${stamp}.zip"`);
    res.setHeader('Content-Length', String(zip.toBuffer().length));
    res.send(zip.toBuffer());
  }));
  router.post('/finder/upload', uploadMw, wrap((req, res) => {
    const file = fileFrom(req, 'file') || (req.files && req.files[0]);
    if (!file) return fail(res, 400, '未收到上传文件');
    let target; try { target = fullPath(req.body?.target_path || '/'); } catch (err) { return fail(res, 400, err.message); }
    if (!fs.existsSync(target.full) || !fs.statSync(target.full).isDirectory()) return fail(res, 404, '目标文件夹不存在');
    const existing = fs.readdirSync(target.full);
    const name = uniqueName(existing, path.basename(file.originalname || 'upload.bin'));
    fs.writeFileSync(path.join(target.full, name), file.buffer);
    store.log('INFO', `文件管理: 上传 ${target.norm.replace(/\/$/, '')}/${name}`);
    ok(res, { filename: name, path: virtualOf(path.join(target.full, name)) }, { message: '上传成功' });
  }));
  router.post('/finder/upload-folder-package', uploadMw, wrap((req, res) => {
    const file = fileFrom(req, 'file') || (req.files && req.files[0]);
    if (!file) return fail(res, 400, '未收到文件夹压缩包');
    let target; try { target = fullPath(req.body?.target_path || '/'); } catch (err) { return fail(res, 400, err.message); }
    if (!fs.existsSync(target.full) || !fs.statSync(target.full).isDirectory()) return fail(res, 404, '目标文件夹不存在');
    const folderName = String(req.body?.folder_name || 'folder').replace(/[\\/]/g, '_').replace(/^\.+/, '') || 'folder';
    let zip;
    try { zip = new AdmZip(file.buffer); } catch { return fail(res, 400, '文件夹压缩包无效'); }
    const destRoot = path.join(target.full, folderName);
    fs.mkdirSync(destRoot, { recursive: true });
    let count = 0;
    for (const entry of zip.getEntries()) {
      if (entry.isDirectory) continue;
      const rel = entry.entryName.replaceAll('\\', '/').replace(/^\/+/, '');
      if (!rel || rel.split('/').includes('..')) continue;
      const full = path.resolve(destRoot, rel);
      if (!full.startsWith(destRoot + path.sep) && full !== destRoot) continue;
      ensureDir(path.dirname(full));
      fs.writeFileSync(full, entry.getData());
      count++;
    }
    ok(res, { folder: folderName, files: count }, { message: `文件夹 "${folderName}" 上传成功` });
  }));
  router.post('/finder/paste', wrap((req, res) => {
    const { source_path: sourceVirtual, target_path: targetVirtual, operation } = req.body || {};
    let src, dstDir;
    try { src = fullPath(sourceVirtual); dstDir = fullPath(targetVirtual); } catch (err) { return fail(res, 400, err.message); }
    if (src.norm === '/') return fail(res, 400, '不能复制或移动根目录');
    if (!fs.existsSync(src.full)) return fail(res, 404, '源文件不存在');
    if (!fs.existsSync(dstDir.full) || !fs.statSync(dstDir.full).isDirectory()) return fail(res, 404, '目标文件夹不存在');
    if (dstDir.norm === src.norm || dstDir.norm.startsWith(src.norm === '/' ? '/' : src.norm + '/')) return fail(res, 400, '不能复制或移动到自身或其子目录');
    const destName = uniqueName(fs.readdirSync(dstDir.full), path.basename(src.full));
    const dest = path.join(dstDir.full, destName);
    if (operation === 'cut') {
      try { fs.renameSync(src.full, dest); }
      catch { fs.cpSync(src.full, dest, { recursive: true }); fs.rmSync(src.full, { recursive: true, force: true }); }
    } else {
      fs.cpSync(src.full, dest, { recursive: true, errorOnExist: true });
    }
    ok(res, { path: virtualOf(dest) }, { message: operation === 'cut' ? '移动成功' : '复制成功' });
  }));
}
