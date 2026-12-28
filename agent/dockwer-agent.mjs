#!/usr/bin/env node
/**
 * DockWer Agent — lightweight remote Docker node service.
 * Requires Node.js 18+ and an accessible Docker CLI.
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
async function listContainers() {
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
  }).filter(Boolean).filter((c) => c.name !== SELF_CONTAINER);
}
const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, `http://${req.headers.host || 'localhost'}`);
  const pathname = decodeURIComponent(url.pathname).replace(/^\/api\/v1(?=\/|$)/, '') || '/';
  if (pathname === '/health' || pathname === '/') return json(res, 200, { status: 'ok', service: 'dockwer-agent', version: VERSION });
  if (!auth(req, url)) return json(res, 401, { success: false, message: 'Unauthorized: invalid DockWer API token' });
  try {
    if (pathname === '/system/stats' && req.method === 'GET') return json(res, 200, { success: true, data: systemStats() });
    if (pathname === '/containers/list' && req.method === 'GET') return json(res, 200, { success: true, data: await listContainers() });
    let m = pathname.match(/^\/containers\/([a-zA-Z0-9_.-]+)\/action$/);
    if (m && req.method === 'POST') {
      const body = JSON.parse((await readBody(req)) || '{}');
      const action = String(body.action || '');
      const map = { start: ['start', [m[1]]], stop: ['stop', [m[1]]], restart: ['restart', [m[1]]] };
      if (!map[action]) return json(res, 400, { success: false, message: 'Unsupported action' });
      const r = await run('docker', [map[action][0], ...map[action][1]], 120000);
      return json(res, r.ok ? 200 : 500, { success: r.ok, message: r.ok ? `容器${action}成功` : r.stderr.trim() });
    }
    if (pathname === '/compose/list' && req.method === 'GET') {
      const projects = [];
      if (fs.existsSync(STACK_DIR)) {
        for (const name of fs.readdirSync(STACK_DIR)) {
          const dir = path.join(STACK_DIR, name);
          if (!fs.statSync(dir).isDirectory()) continue;
          const file = ['compose.yaml', 'compose.yml', 'docker-compose.yaml', 'docker-compose.yml'].map((f) => path.join(dir, f)).find((f) => fs.existsSync(f));
          if (!file) continue;
          projects.push({ name, path: dir, status: 'stopped', services: [], created: fs.statSync(file).birthtime.toISOString(), updated: fs.statSync(file).mtime.toISOString() });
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
