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
import { RealTaskManager } from './real/tasks.js';
import { DockerRuntime } from './real/docker.js';
import { RealSystemStats } from './real/system.js';
import { initializeRealState } from './real/defaults.js';
import { registerRealDockerRoutes } from './real/routes-docker.js';
import { registerRealAgentRoutes } from './real/routes-agents.js';
import { registerRealFileRoutes } from './real/routes-files.js';
import { setupRealWebSockets } from './real/ws.js';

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

  const requestedRuntime = options.runtime || process.env.DOCKWER_RUNTIME || 'auto';
  const real = requestedRuntime === 'real' ||
    (requestedRuntime === 'auto' && (!!process.env.DOCKER_HOST || fs.existsSync(process.env.DOCKER_SOCKET || '/var/run/docker.sock')));
  const store = new AppStore(rootDir, dataDir);
  ensureSecret(store);
  const tasks = real ? new RealTaskManager() : new TaskManager();
  const ctx = {
    store, tasks, dataDir, rootDir,
    runtimeMode: real ? 'real' : 'demo',
    iconsDir: path.join(dataDir, 'icons'),
    backgroundsDir: path.join(dataDir, 'backgrounds'),
    uploadsDir: path.join(dataDir, 'uploads'),
    upload,
  };
  if (real) {
    const fileRoot = path.resolve(process.env.DOCKWER_FILE_ROOT || rootDir);
    initializeRealState(store, { fileRoot });
    const systemStats = new RealSystemStats(fileRoot);
    store.systemStats = () => systemStats.stats();
    const runtime = new DockerRuntime(ctx);
    ctx.runtime = runtime;
    ctx.systemStats = systemStats;
    ctx.fileRoot = fileRoot;
  }

  const app = express();
  app.disable('x-powered-by');
  app.set('trust proxy', true);
  const jsonParser = express.json({ limit: '30mb' });
  const urlencodedParser = express.urlencoded({ extended: true, limit: '10mb' });
  const isAgentProxyReq = (req) => real && /^\/api\/v1\/agents\/[^/]+\//.test(req.path);
  app.use((req, res, next) => (isAgentProxyReq(req) ? next() : jsonParser(req, res, next)));
  app.use((req, res, next) => (isAgentProxyReq(req) ? next() : urlencodedParser(req, res, next)));

  registerPublicRoutes(app, ctx);

  // Everything under /api/v1 beyond the public auth/theme/static routes needs a token.
  app.use('/api/v1', authenticate(store));

  const api = express.Router();
  registerCoreRoutes(api, ctx);
  if (real) {
    // Agent-scoped HTTP calls are forwarded to the real remote Agent endpoint.
    app.use('/api/v1/agents/:id', (req, res, next) => {
      Promise.resolve().then(async () => {
        const agent = store.getAgent(req.params.id);
        if (!agent) return res.status(404).json({ success: false, message: 'Agent 不存在' });
        if (!agent.enabled) return res.status(503).json({ success: false, message: 'Agent 已禁用或离线' });
        if (req.path === '/ssh/terminal') return res.status(400).json({ success: false, message: '终端请使用 WebSocket 连接' });
        const headers = { Authorization: `Bearer ${agent.token}`, 'X-API-Token': agent.token };
        if (req.headers['content-type']) headers['Content-Type'] = req.headers['content-type'];
        if (req.headers['content-length']) headers['Content-Length'] = req.headers['content-length'];
        if (req.headers.range) headers.Range = req.headers.range;
        const hasBody = !['GET', 'HEAD'].includes(req.method);
        // Forward to the remote DockWer-compatible API. The bundled lightweight
        // agent also accepts the /api/v1 prefix for its basic endpoints.
        const url = String(agent.remote_address).replace(/\/+$/, '') + '/api/v1' + req.url;
        const fetchInit = { method: req.method, headers, signal: AbortSignal.timeout(120000) };
        if (hasBody) {
          fetchInit.body = req;
          fetchInit.duplex = 'half';
        }
        const r = await fetch(url, fetchInit);
        res.status(r.status);
        for (const h of ['content-type', 'content-disposition', 'content-length', 'cache-control', 'accept-ranges', 'content-range']) {
          const v = r.headers.get(h);
          if (v) res.setHeader(h, v);
        }
        if (!r.body) return res.end();
        const { Readable } = await import('node:stream');
        Readable.fromWeb(r.body).pipe(res);
      }).catch((e) => {
        if (!res.headersSent) res.status(502).json({ success: false, message: `无法连接 Agent: ${e.message}` });
      });
    });
    registerRealDockerRoutes(api, ctx);
    registerRealAgentRoutes(api, ctx);
    registerRealFileRoutes(api, ctx);
  } else {
    registerDockerRoutes(api, ctx);
    registerAgentRoutes(api, ctx);
    registerFileRoutes(api, ctx);
  }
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

  return { app, store, tasks, ctx, real };
}

export function startServer(options = {}) {
  const port = Number(options.port || process.env.DOCKWER_PORT || 9028);
  const host = options.host || process.env.DOCKWER_HOST || '0.0.0.0';
  const { app, store, tasks, ctx, real } = createApp(options);
  const server = http.createServer(app);
  if (real) setupRealWebSockets(server, ctx); else setupWebSockets(server, ctx);
  server.listen(port, host, () => {
    const line = `DockWer 已启动: http://localhost:${port}  (模式: ${real ? 'real' : 'demo'}${options.quiet ? '' : ', 数据目录: ' + ctx.dataDir})`;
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
