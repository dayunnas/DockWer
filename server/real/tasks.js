import { EventEmitter } from 'node:events';
import { spawn as spawnChild } from 'node:child_process';
import crypto from 'node:crypto';

const nowISO = () => new Date().toISOString();
const ANSI = /\x1b\[[0-9;?]*[ -/]*[@-~]/g;

/**
 * Task manager matching DockWer's task envelope and SSE protocol.
 * Events are `{type:"log"|"progress"|"done", data:...}`.  A done event's
 * data is the complete public task object.
 */
export class RealTaskManager {
  constructor() {
    this.tasks = new Map();
    this.emitter = new EventEmitter();
    this.emitter.setMaxListeners(300);
  }

  create(type, meta = {}) {
    const id = crypto.randomUUID();
    const created = nowISO();
    const task = {
      id, type, status: 'running', is_done: false,
      progress: 0, percentage: 0, message: meta.message || '任务已创建',
      error: null, logs_count: 0,
      created_at: created, started_at: null, completed_at: null,
      logs: [], seq: 0, finishedAt: 0, _meta: { ...meta },
    };
    this.tasks.set(id, task);
    return task;
  }

  get(id) { return this.tasks.get(id) || null; }

  publicTask(task) {
    return {
      id: task.id,
      type: task.type,
      status: task.status,
      is_done: task.is_done,
      progress: task.progress,
      percentage: task.percentage,
      message: task.message,
      error: task.error,
      logs_count: task.logs_count,
      created_at: task.created_at,
      started_at: task.started_at,
      completed_at: task.completed_at,
    };
  }

  _emit(task, type, data) {
    const event = { type, data, seq: task.seq++ };
    this.emitter.emit(`task:${task.id}`, event);
    return event;
  }

  start(id) {
    const task = this.tasks.get(id);
    if (!task) return;
    task.started_at ||= nowISO();
    task.message ||= '任务开始执行...';
  }

  log(id, chunk) {
    const task = this.tasks.get(id);
    if (!task) return;
    const text = String(chunk ?? '').replace(ANSI, '');
    for (const raw of text.split(/\r\n|\n|\r/)) {
      const line = raw.replace(/\s+$/, '');
      if (!line.trim()) continue;
      task.logs.push(line);
      if (task.logs.length > 4000) task.logs.splice(0, task.logs.length - 4000);
      task.logs_count += 1;
      this._emit(task, 'log', line);
    }
  }

  progress(id, progress, message = '') {
    const task = this.tasks.get(id);
    if (!task || task.is_done) return;
    const p = Math.max(0, Math.min(100, Math.round(Number(progress) || 0)));
    task.progress = p;
    task.percentage = p;
    if (message) task.message = message;
    this._emit(task, 'progress', { message: task.message, progress: p, percentage: p, text: task.message });
  }

  finish(id, status = 'completed', error = null, message = '') {
    const task = this.tasks.get(id);
    if (!task || task.is_done) return;
    const completed = status === 'completed';
    task.status = completed ? 'completed' : 'failed';
    task.is_done = true;
    task.completed_at = nowISO();
    task.started_at ||= task.created_at;
    task.finishedAt = Date.now();
    task.error = error ? String(error) : null;
    task.progress = completed ? 100 : task.progress;
    task.percentage = completed ? 100 : task.percentage;
    task.message = message || (completed ? '任务完成' : (task.error || '任务失败'));
    if (!completed && task.error) {
      task.logs.push(`[ERROR] ${task.error}`);
      task.logs_count += 1;
      this._emit(task, 'log', `[ERROR] ${task.error}`);
    }
    const pub = this.publicTask(task);
    this._emit(task, 'done', pub);
    this._cleanupLater();
  }

  _cleanupLater() {
    const timer = setTimeout(() => {
      const cutoff = Date.now() - 60 * 60 * 1000;
      for (const [id, task] of this.tasks) {
        if (task.is_done && task.finishedAt && task.finishedAt < cutoff) this.tasks.delete(id);
      }
    }, 10 * 60 * 1000);
    timer.unref?.();
  }

  /**
   * Spawn a real command and stream stdout/stderr into a task.  The command is
   * always executed with an argv array (never through a shell).
   */
  spawn(id, command, args = [], options = {}) {
    const task = this.tasks.get(id);
    if (!task) return Promise.resolve({ code: -1, error: new Error('task not found') });
    this.start(id);
    task.progress = 5;
    task.percentage = 5;
    this.progress(id, 5, options.startMessage || '正在执行...');
    return new Promise((resolve) => {
      let child;
      try {
        child = spawnChild(command, args, {
          cwd: options.cwd,
          env: { ...process.env, ...(options.env || {}) },
          stdio: ['ignore', 'pipe', 'pipe'],
          windowsHide: true,
        });
      } catch (err) {
        resolve({ code: -1, error: err });
        return;
      }
      const onData = (chunk, stream) => {
        const text = chunk.toString('utf8');
        this.log(id, text);
        if (options.onOutput) {
          try { options.onOutput(text, stream); } catch {}
        }
        if (options.onLine) {
          for (const line of text.split(/\r?\n/)) if (line.trim()) {
            try { options.onLine(line.trim()); } catch {}
          }
        }
      };
      child.stdout?.on('data', (c) => onData(c, 'stdout'));
      child.stderr?.on('data', (c) => onData(c, 'stderr'));
      child.on('error', (err) => resolve({ code: -1, error: err }));
      child.on('close', (code, signal) => resolve({ code: code ?? -1, signal, error: code === 0 ? null : new Error(`命令退出码 ${code}`) }));
      if (options.input !== undefined) {
        child.stdin?.end(options.input);
      }
      if (options.onChild) { try { options.onChild(child); } catch {} }
    });
  }

  streamSSE(req, res, id) {
    const task = this.tasks.get(id);
    res.writeHead(200, {
      'Content-Type': 'text/event-stream; charset=utf-8',
      'Cache-Control': 'no-cache, no-transform',
      Connection: 'keep-alive',
      'X-Accel-Buffering': 'no',
    });
    res.write('retry: 3000\n\n');
    if (!task) {
      res.write(`data: ${JSON.stringify({ type: 'error', data: { message: '任务不存在或已过期' } })}\n\n`);
      res.end();
      return;
    }
    let ended = false;
    const writeEvent = (event) => {
      if (ended || res.writableEnded) return;
      res.write(`event:message\ndata:${JSON.stringify({ type: event.type, data: event.data })}\n\n`);
    };
    const listener = (event) => {
      writeEvent(event);
      if (event.type === 'done') {
        cleanup();
        ended = true;
        res.end();
      }
    };
    const heartbeat = setInterval(() => {
      if (!ended && !res.writableEnded) res.write(': keep-alive\n\n');
    }, 15000);
    const cleanup = () => {
      clearInterval(heartbeat);
      this.emitter.off(`task:${id}`, listener);
    };
    this.emitter.on(`task:${id}`, listener);
    req.on('close', () => { ended = true; cleanup(); });
    for (const line of task.logs) writeEvent({ type: 'log', data: line });
    writeEvent({ type: 'progress', data: { message: task.message, progress: task.progress, percentage: task.percentage, text: task.message } });
    if (task.is_done) {
      writeEvent({ type: 'done', data: this.publicTask(task) });
      cleanup();
      ended = true;
      res.end();
    }
  }
}
