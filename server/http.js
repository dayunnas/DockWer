import multer from 'multer';
import { jsonError } from './utils.js';

export const upload = multer({
  storage: multer.memoryStorage(),
  limits: { fileSize: 512 * 1024 * 1024, files: 200 },
});

export const uploadAny = upload.any();
export const uploadNone = upload.none();

export function wrap(handler) {
  return (req, res, next) => {
    Promise.resolve(handler(req, res, next)).catch(next);
  };
}

export function ok(res, data = null, extra = {}) {
  return res.json({ success: true, data, ...extra });
}

export function fail(res, status, message, extra = {}) {
  return jsonError(res, status, message, extra);
}

export function fileFrom(req, field) {
  if (!req.files) return null;
  return req.files.find((f) => f.fieldname === field) || null;
}

export function filesFrom(req, field) {
  if (!req.files) return [];
  return req.files.filter((f) => f.fieldname === field);
}
