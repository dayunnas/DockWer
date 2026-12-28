import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import express from 'express';
import { AppStore } from './store.js';
import { TaskManager } from './tasks.js';
import { ensureSecret, authenticate } from './auth.js';
import { upload } from './http.js';
import { registerPublicRoutes, registerCoreRoutes } from './routes/core.js';
import { registerDockerRoutes } from './routes/docker.js';
import { registerAgentRoutes } from './routes/agents.js';
import { registerFileRoutes } from './routes/files.js';
import { setupWebSockets } from './ws.js';
import { ensureDir } from './utils.js';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
export const ROOT_DIR = path.resolve(__dirname, '..');

export function createApp(options = {}) {
  const rootDir = options.rootDir || ROOT_DIR;
  const dataDir = options.dataDir || process.env.DOCKWER_DATA_DIR || path.join(rootDir, 'data');
  const publicDir = path.join(rootDir, 'public');
  const siteDir = path.join(rootDir, 'site');
  const agentDir = path.join(rootDir, 'agent');
  ensureDir(dataDir);
  ensureDir(path.join(dataDir, 'uploads'));
  ensureDir(path.join(dataDir, 'icons'));
  ensureDir(path.join(dataDir, 'backgrounds'));
  ensureDir(path.join(dataDir, 'files'));
  ensureDir(path.join(dataDir, 'logs'));

  const store = new AppStore(rootDir, dataDir);
  ensureSecret(store);
  const tasks = new TaskManager();
  const ctx = {
    store, tasks, dataDir, rootDir,
    iconsDir: path.join(dataDir, 'icons'),
    backgroundsDir: path.join(dataDir, 'backgrounds'),
    uploadsDir: path.join(dataDir, 'uploads'),
    upload,
  };

  const app = express();
  app.disable('x-powered-by');
  app.set('trust proxy', true);
  app.use(express.json({ limit: '30mb' }));
  app.use(express.urlencoded({ extended: true, limit: '10mb' }));

  registerPublicRoutes(app, ctx);

  // When an Agent node is selected, the web client prefixes API calls with
  // /agents/:id. In the local runtime these calls are transparently served
  // by the same demo datasets (system stats keep their dedicated handler).
  app.use('/api/v1', (req, res, next) => {
    const match = req.path.match(/^\/agents\/[^/]+(\/.*)?$/);
    if (match && match[1] && !match[1].startsWith('/system/stats') && !match[1].startsWith('/ssh/')) {
      req.url = match[1] + (req.url.includes('?') ? req.url.slice(req.url.indexOf('?')) : '');
    }
    next();
  });

  // Everything under /api/v1 beyond the public auth/theme/static routes needs a token.
  app.use('/api/v1', authenticate(store));

  const api = express.Router();
  registerCoreRoutes(api, ctx);
  registerDockerRoutes(api, ctx);
  registerAgentRoutes(api, ctx);
  registerFileRoutes(api, ctx);
  app.use('/api/v1', api);

  app.use('/api', (req, res) => res.status(404).json({ success: false, message: '接口不存在', detail: 'Not Found' }));

  // Bundled installers for DockWer Agent nodes.
  if (fs.existsSync(agentDir)) app.use('/agent', express.static(agentDir, { fallthrough: true }));

  // Landing page & docs (separate editorial pages, still served by the same app).
  if (fs.existsSync(siteDir)) {
    app.use('/site', express.static(siteDir, { extensions: ['html'] }));
    app.get('/home', (req, res) => res.sendFile(path.join(siteDir, 'index.html')));
    app.get('/landing', (req, res) => res.sendFile(path.join(siteDir, 'index.html')));
    app.get('/docs', (req, res) => {
      const docs = path.join(siteDir, 'docs.html');
      if (fs.existsSync(docs)) return res.sendFile(docs);
      res.redirect('/home#docs');
    });
  }

  app.use(express.static(publicDir, { index: false, etag: false, lastModified: false, maxAge: 0 }));

  // Vue Router history fallback for the DockWer web client.
  app.get('*', (req, res, next) => {
    if (req.path.startsWith('/api/') || path.extname(req.path)) return next();
    res.setHeader('Cache-Control', 'no-cache, no-store, must-revalidate');
    res.sendFile(path.join(publicDir, 'index.html'));
  });

  app.use((req, res) => res.status(404).send('Not Found'));

  // Central error handler — keeps the API envelope the web client expects.
  app.use((err, req, res, next) => {
    if (res.headersSent) return next(err);
    console.error('[error]', req.method, req.originalUrl, err.message);
    if (err?.code === 'LIMIT_FILE_SIZE') return res.status(413).json({ success: false, message: '上传文件过大（上限 512MB）', detail: 'File too large' });
    const status = err?.status || (err?.name === 'MulterError' ? 400 : 500);
    res.status(status).json({ success: false, message: err?.message || '服务器内部错误', detail: err?.message || 'Internal Server Error' });
  });

  return { app, store, tasks, ctx };
}

export function startServer(options = {}) {
  const port = Number(options.port || process.env.DOCKWER_PORT || 9028);
  const host = options.host || process.env.DOCKWER_HOST || '0.0.0.0';
  const { app, store, tasks, ctx } = createApp(options);
  const server = http.createServer(app);
  setupWebSockets(server, ctx);
  server.listen(port, host, () => {
    const line = `DockWer 已启动: http://localhost:${port}  (模式: demo${options.quiet ? '' : ', 数据目录: ' + ctx.dataDir})`;
    console.log(line);
    if (!store.state._startupLogged) {
      store.log('INFO', line);
      store.state._startupLogged = true;
      store.save();
    }
  });
  return { server, app, store, tasks, ctx, port, host };
}

if (process.argv[1] && path.resolve(process.argv[1]) === __filename) {
  startServer();
}
