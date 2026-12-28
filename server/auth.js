import crypto from 'node:crypto';
import bcrypt from 'bcryptjs';
import { sha256 } from './utils.js';

const secretFile = (store) => store.state.jwt_secret;

export function ensureSecret(store) {
  if (!store.state.jwt_secret) {
    store.state.jwt_secret = crypto.randomBytes(48).toString('hex');
    store.save();
  }
  return store.state.jwt_secret;
}

const b64u = (input) => Buffer.from(input).toString('base64url');

export function signToken(store, user) {
  const secret = ensureSecret(store);
  const header = b64u(JSON.stringify({ alg: 'HS256', typ: 'JWT' }));
  const now = Math.floor(Date.now() / 1000);
  const payload = b64u(JSON.stringify({ sub: user.username, username: user.username, level: user.level, iat: now, exp: now + 7 * 86400 }));
  const sig = crypto.createHmac('sha256', secret).update(`${header}.${payload}`).digest('base64url');
  return `${header}.${payload}.${sig}`;
}

export function verifyToken(store, token) {
  if (!token || typeof token !== 'string') return null;
  const parts = token.split('.');
  if (parts.length !== 3) return null;
  const secret = ensureSecret(store);
  const expected = crypto.createHmac('sha256', secret).update(`${parts[0]}.${parts[1]}`).digest('base64url');
  const a = Buffer.from(parts[2]);
  const b = Buffer.from(expected);
  if (a.length !== b.length || !crypto.timingSafeEqual(a, b)) return null;
  try {
    const payload = JSON.parse(Buffer.from(parts[1], 'base64url').toString('utf8'));
    if (payload.exp && payload.exp < Math.floor(Date.now() / 1000)) return null;
    return payload;
  } catch {
    return null;
  }
}

export function tokenFromRequest(req) {
  const header = req.headers?.authorization || '';
  if (header.toLowerCase().startsWith('bearer ')) return header.slice(7).trim();
  if (req.query?.token) return String(req.query.token);
  if (req.query?.access_token) return String(req.query.access_token);
  return null;
}

export function isMachineToken(store, token) {
  if (!token) return false;
  const configured = process.env.DOCKWER_API_TOKEN ||
    (() => {
      const t = store.state.settings?.global_settings?.api_token;
      return t && !['dockter', 'dockwer', 'api_token'].includes(String(t).toLowerCase()) ? String(t) : '';
    })();
  if (!configured) return false;
  const a = Buffer.from(String(token));
  const b = Buffer.from(configured);
  return a.length === b.length && crypto.timingSafeEqual(a, b);
}

export function isValidToken(store, token) {
  return !!verifyToken(store, token) || isMachineToken(store, token);
}

export function authenticate(store) {
  return (req, res, next) => {
    const token = tokenFromRequest(req);
    // Machine-to-machine tokens for another DockWer instance acting as an
    // Agent node. Never accept the built-in placeholder value.
    if (isMachineToken(store, token)) {
      req.user = { username: 'dockwer-node', level: 'API', machine: true };
      return next();
    }
    const payload = verifyToken(store, token);
    if (!payload) return res.status(401).json({ detail: 'Not authenticated', success: false, message: '未登录或登录已过期' });
    req.user = payload;
    next();
  };
}

export function checkPassword(store, password) {
  const stored = String(store.state.auth.password_hash || '');
  if (/^\$2[aby]\$/.test(stored)) {
    try { return bcrypt.compareSync(String(password), stored); } catch { return false; }
  }
  // Backward compatible with states created by DockWer 1.0.0 (sha256).
  return sha256(password) === stored;
}

export function setPassword(store, password) {
  store.state.auth.password_hash = bcrypt.hashSync(String(password), 10);
}
