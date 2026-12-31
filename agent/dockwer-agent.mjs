#!/usr/bin/env node
/**
 * DockWer Agent — lightweight remote Docker node service.
 * Requires Node.js 18+ and Docker socket (/var/run/docker.sock) or Docker CLI.
 * Configure with: DOCKWER_API_TOKEN, DOCKWER_API_PORT (19029), DOCKWER_STACK_DIR.
 */
import http from 'node:http';
import os from 'node:os';
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { execFile } from 'node:child_process';

const VERSION = '1.0.0';
const PORT = Number(process.env.DOCKWER_API_PORT || 19029);
const HOST = process.env.DOCKWER_API_HOST || '0.0.0.0';
const TOKEN = process.env.DOCKWER_API_TOKEN || '';
const STACK_DIR = process.env.DOCKWER_STACK_DIR || '/opt/docker-compose';
const SELF_CONTAINER = process.env.DOCKWER_SELF_CONTAINER || 'dockwer-agent';
if (!TOKEN) { console.error('DOCKWER_API_TOKEN is required'); process.exit(1); }

function run(cmd, args, timeout = 30000) {
  return new Promise((resolve) => {
    execFile(cmd, args, { timeout, maxBuffer: 16 * 1024 * 1024 }, (error, stdout, stderr) => {
      resolve({ ok: !error, stdout: String(stdout || ''), stderr: String(stderr || ''), error });
    });
  });
}
function dockerSocketPath() {
  const host = String(process.env.DOCKER_HOST || '').trim();
  if (host.startsWith('unix://')) return host.slice('unix://'.length);
  if (host && !host.startsWith('unix://')) return '';
  const sock = String(process.env.DOCKER_SOCKET || '/var/run/docker.sock').trim();
  return fs.existsSync(sock) ? sock : '';
}
function dockerAPI(method, reqPath, timeout = 30000) {
  const socketPath = dockerSocketPath();
  if (!socketPath) return null;
  return new Promise((resolve) => {
    const req = http.request({ socketPath, path: reqPath, method, timeout }, (res) => {
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => {
        const body = Buffer.concat(chunks).toString('utf8');
        resolve({ usedSocket: true, status: res.statusCode || 500, body });
      });
    });
    req.on('timeout', () => { req.destroy(new Error('Docker socket timeout')); });
    req.on('error', (err) => { resolve({ usedSocket: true, status: 500, body: err.message, error: err }); });
    req.end();
  });
}
function parseSocketError(body, fallback) {
  try {
    const j = JSON.parse(body);
    if (j && j.message) return String(j.message);
  } catch {}
  return String(body || fallback).trim() || fallback;
}
function safeEqual(a, b) {
  const aa = Buffer.from(String(a)); const bb = Buffer.from(String(b));
  return aa.length === bb.length && crypto.timingSafeEqual(aa, bb);
}
function auth(req, url) {
  const header = req.headers.authorization || '';
  const bearer = header.toLowerCase().startsWith('bearer ') ? header.slice(7).trim() : '';
  const candidate = bearer || req.headers['x-api-token'] || url.searchParams.get('token') || '';
  return safeEqual(candidate, TOKEN);
}
function json(res, status, body) {
  const data = Buffer.from(JSON.stringify(body));
  res.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8', 'Content-Length': data.length, 'Cache-Control': 'no-store' });
  res.end(data);
}
function readBody(req, limit = 4 * 1024 * 1024) {
  return new Promise((resolve, reject) => {
    const chunks = []; let size = 0;
    req.on('data', (c) => { size += c.length; if (size > limit) { req.destroy(); reject(new Error('body too large')); } else chunks.push(c); });
    req.on('end', () => resolve(Buffer.concat(chunks).toString('utf8')));
    req.on('error', reject);
  });
}
function systemStats() {
  const memTotal = os.totalmem(); const memFree = os.freemem(); const used = memTotal - memFree;
  const load = os.loadavg();
  let diskTotal = 0, diskUsed = 0;
  try { const st = fs.statfsSync(STACK_DIR); diskTotal = Number(st.blocks) * Number(st.bsize); diskUsed = (Number(st.blocks) - Number(st.bavail)) * Number(st.bsize); } catch {}
  return {
    system_name: os.hostname(), uptime_seconds: Math.floor(os.uptime()),
    cpu_percent: Math.min(100, Math.max(0, load[0] / Math.max(1, os.cpus().length) * 100)),
    memory_percent: memTotal ? used / memTotal * 100 : 0, memory_used: used, memory_total: memTotal,
    swap_used: 0, swap_total: 0, swap_percent: 0,
    disk_percent: diskTotal ? diskUsed / diskTotal * 100 : 0, disk_used: diskUsed, disk_total: diskTotal,
    upload_speed: 0, download_speed: 0, total_upload: 0, total_download: 0,
    load_1: load[0], load_5: load[1], load_15: load[2], load_average: load[0].toFixed(2),
    tcp_conn_count: 0, udp_conn_count: 0, process_count: 0,
  };
}
function parsePorts(portString = '') {
  const out = {};
  for (const part of String(portString).split(',')) {
    const m = part.trim().match(/(?:[\d.:\[\]]*:)?(\d+)(?:->(\d+)\/(tcp|udp))?/i);
    if (m && m[2]) out[`${m[2]}/${(m[3] || 'tcp').toLowerCase()}`] = m[1];
  }
  return out;
}
function isSelfTarget(idOrName) {
  const v = String(idOrName || '').replace(/^\/+/, '');
  return v !== '' && (v === SELF_CONTAINER || v === os.hostname());
}
function mapSocketContainer(c) {
  const name = Array.isArray(c.Names) && c.Names[0] ? String(c.Names[0]).replace(/^\/+/, '') : '';
  const ports = {};
  for (const p of Array.isArray(c.Ports) ? c.Ports : []) {
    if (p.PrivatePort > 0 && p.PublicPort > 0) {
      ports[`${p.PrivatePort}/${String(p.Type || 'tcp').toLowerCase()}`] = String(p.PublicPort);
    }
  }
  return {
    id: c.Id, name, title: name, image: c.Image, status: String(c.State || '').toLowerCase(), state: c.State,
    ports, created: c.Created ? new Date(Number(c.Created) * 1000).toISOString() : '',
    started_at: null, finished_at: null,
    compose_project: (c.Labels && c.Labels['com.docker.compose.project']) || null,
    has_update: false, icon_url: '', card_type: 'container_card', show_on_homepage: false, priority: 1,
  };
}
async function listContainers() {
  const sockRes = await dockerAPI('GET', '/containers/json?all=1');
  if (sockRes) {
    if (sockRes.error || sockRes.status >= 400) {
      throw new Error(parseSocketError(sockRes.body, 'Docker daemon unavailable'));
    }
    const list = JSON.parse(sockRes.body || '[]');
    return (Array.isArray(list) ? list : []).map(mapSocketContainer).filter((c) => !isSelfTarget(c.name) && !isSelfTarget(c.id));
  }
  const r = await run('docker', ['ps', '-a', '--no-trunc', '--format', '{{json .}}']);
  if (!r.ok) throw new Error(r.stderr.trim() || 'Docker daemon unavailable');
  return r.stdout.trim().split(/\r?\n/).filter(Boolean).map((line) => {
    try {
      const x = JSON.parse(line);
      return {
        id: x.ID, name: x.Names, title: x.Names, image: x.Image, status: (x.State || '').toLowerCase(), state: x.State,
        ports: parsePorts(x.Ports), created: x.CreatedAt, started_at: null, finished_at: null,
        compose_project: (x.Labels || '').match(/com.docker.compose.project=([^,]+)/)?.[1] || null,
        has_update: false, icon_url: '', card_type: 'container_card', show_on_homepage: false, priority: 1,
      };
    } catch { return null; }
  }).filter(Boolean).filter((c) => !isSelfTarget(c.name) && !isSelfTarget(c.id));
}
async function containerAction(id, action) {
  if (['stop', 'kill', 'pause'].includes(action)) {
    if (isSelfTarget(id)) {
      return { status: 400, ok: false, message: 'Cannot stop, pause, or kill DockWer Agent itself' };
    }
    const inspect = await dockerAPI('GET', `/containers/${encodeURIComponent(id)}/json`, 10000);
    if (inspect && !inspect.error && inspect.status < 400) {
      try {
        const info = JSON.parse(inspect.body);
        if (isSelfTarget(info.Name) || isSelfTarget(info.Id)) {
          return { status: 400, ok: false, message: 'Cannot stop, pause, or kill DockWer Agent itself' };
        }
      } catch {}
    } else if (!inspect) {
      const cliInspect = await run('docker', ['inspect', '--format', '{{.Id}}\n{{.Name}}', id], 5000);
      if (cliInspect.ok && cliInspect.stdout.split(/\r?\n/).some((line) => isSelfTarget(line.trim()))) {
        return { status: 400, ok: false, message: 'Cannot stop, pause, or kill DockWer Agent itself' };
      }
    }
  }
  const sockRes = await dockerAPI('POST', `/containers/${encodeURIComponent(id)}/${action}`, 120000);
  if (sockRes) {
    const ok = !sockRes.error && sockRes.status < 400;
    return {
      status: ok ? 200 : (sockRes.status === 404 ? 404 : 500),
      ok,
      message: ok ? `容器${action}成功` : parseSocketError(sockRes.body, 'Docker action failed'),
    };
  }
  const r = await run('docker', [action, id], 120000);
  return { status: r.ok ? 200 : 500, ok: r.ok, message: r.ok ? `容器${action}成功` : r.stderr.trim() };
}
const server = http.createServer(async (req, res) => {
  let url;
  let pathname;
  try {
    url = new URL(req.url || '/', 'http://localhost');
    pathname = decodeURIComponent(url.pathname).replace(/^\/api\/v1(?=\/|$)/, '') || '/';
  } catch {
    return json(res, 400, { success: false, message: 'Invalid request URL' });
  }
  if (pathname === '/health' || pathname === '/') return json(res, 200, { status: 'ok', service: 'dockwer-agent', version: VERSION });
  if (!auth(req, url)) return json(res, 401, { success: false, message: 'Unauthorized: invalid DockWer API token' });
  try {
    if (pathname === '/system/stats' && req.method === 'GET') return json(res, 200, { success: true, data: systemStats() });
    if (pathname === '/containers/list' && req.method === 'GET') return json(res, 200, { success: true, data: await listContainers() });
    let m = pathname.match(/^\/containers\/([a-zA-Z0-9_.-]+)\/action$/);
    if (m && req.method === 'POST') {
      let body;
      try { body = JSON.parse((await readBody(req)) || '{}'); }
      catch { return json(res, 400, { success: false, message: 'Invalid JSON body' }); }
      const action = String(body.action || '');
      if (!['start', 'stop', 'restart', 'pause', 'unpause', 'kill'].includes(action)) {
        return json(res, 400, { success: false, message: 'Unsupported action' });
      }
      const r = await containerAction(m[1], action);
      return json(res, r.status, { success: r.ok, message: r.message });
    }
    if (pathname === '/compose/list' && req.method === 'GET') {
      const projects = [];
      if (fs.existsSync(STACK_DIR)) {
        for (const name of fs.readdirSync(STACK_DIR)) {
          const dir = path.join(STACK_DIR, name);
          try {
            if (!fs.statSync(dir).isDirectory()) continue;
            const file = ['compose.yaml', 'compose.yml', 'docker-compose.yaml', 'docker-compose.yml'].map((f) => path.join(dir, f)).find((f) => fs.existsSync(f));
            if (!file) continue;
            const fst = fs.statSync(file);
            projects.push({ name, path: dir, status: 'stopped', services: [], created: fst.birthtime.toISOString(), updated: fst.mtime.toISOString() });
          } catch {}
        }
      }
      return json(res, 200, { success: true, data: projects });
    }
    m = pathname.match(/^\/system\/logging$/);
    if (m && req.method === 'GET') {
      res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache', Connection: 'keep-alive' });
      res.write(`data: DockWer Agent ${VERSION} on ${os.hostname()}\n\n`);
      const timer = setInterval(() => res.write(': keep-alive\n\n'), 15000);
      req.on('close', () => clearInterval(timer));
      return;
    }
    return json(res, 404, { success: false, message: 'Endpoint not found' });
  } catch (err) {
    return json(res, 500, { success: false, message: err.message || 'Agent internal error' });
  }
});
server.listen(PORT, HOST, () => {
  console.log(`DockWer Agent ${VERSION} listening on http://${HOST}:${PORT}`);
  console.log(`Compose directory: ${STACK_DIR}`);
});
