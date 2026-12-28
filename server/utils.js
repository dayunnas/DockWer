import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

export const nowISO = () => new Date().toISOString();
export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export function uid(size = 12) {
  return crypto.randomBytes(size).toString('hex');
}

export function containerId(seed = '') {
  if (seed) return crypto.createHash('sha256').update(String(seed)).digest('hex');
  return uid(32);
}

export function uuidv4() {
  return crypto.randomUUID();
}

export function sha256(value) {
  return crypto.createHash('sha256').update(String(value)).digest('hex');
}

export function safeFilePart(value, fallback = 'file') {
  let out = String(value ?? '').trim().replace(/[<>:"/\\|?*\x00-\x1f]/g, '_');
  out = out.replace(/^\.+/, '').replace(/[. ]+$/g, '');
  if (!out) out = fallback;
  return out.slice(0, 180);
}

export function uniqueName(existing, desired) {
  const set = new Set(existing);
  if (!set.has(desired)) return desired;
  const ext = path.extname(desired);
  const base = ext ? desired.slice(0, -ext.length) : desired;
  for (let i = 1; i < 10000; i++) {
    const candidate = `${base} (${i})${ext}`;
    if (!set.has(candidate)) return candidate;
  }
  return `${base}-${uid(4)}${ext}`;
}

export function splitEnv(content = '') {
  const out = {};
  for (const raw of String(content).split(/\r?\n/)) {
    const line = raw.trim();
    if (!line || line.startsWith('#')) continue;
    const pos = line.indexOf('=');
    if (pos < 1) continue;
    out[line.slice(0, pos).trim()] = line.slice(pos + 1).trim();
  }
  return out;
}

export function envObjectToContent(env = {}) {
  return Object.entries(env).map(([k, v]) => `${k}=${v ?? ''}`).join('\n');
}

export function humanBytes(n) {
  if (!n) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const idx = Math.min(units.length - 1, Math.floor(Math.log(n) / Math.log(1024)));
  return `${(n / 1024 ** idx).toFixed(idx ? 1 : 0)} ${units[idx]}`;
}

export function ensureDir(dir) {
  fs.mkdirSync(dir, { recursive: true });
}

export function jsonError(res, status, message, extra = {}) {
  return res.status(status).json({ success: false, message, detail: message, ...extra });
}

export function normPath(p) {
  const raw = String(p || '/').replaceAll('\\', '/');
  const normalized = path.posix.normalize('/' + raw).replace(/\/+$/, '') || '/';
  return normalized;
}

export function joinVirtual(dir, name) {
  return normPath(`${dir}/${name}`);
}

export function stripExt(name) {
  const i = name.lastIndexOf('.');
  return i > 0 ? name.slice(0, i) : name;
}

export function tokenizeShell(input) {
  const tokens = [];
  let cur = '';
  let quote = '';
  let escaped = false;
  for (const ch of String(input)) {
    if (escaped) { cur += ch; escaped = false; continue; }
    if (ch === '\\' && quote !== "'") { escaped = true; continue; }
    if (quote) {
      if (ch === quote) quote = '';
      else cur += ch;
      continue;
    }
    if (ch === '"' || ch === "'") { quote = ch; continue; }
    if (/\s/.test(ch)) {
      if (cur) { tokens.push(cur); cur = ''; }
    } else cur += ch;
  }
  if (cur) tokens.push(cur);
  return tokens;
}
