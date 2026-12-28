import { EventEmitter } from 'node:events';
import { nowISO, sleep, uid } from './utils.js';

export class TaskManager {
  constructor() {
    this.tasks = new Map();
    this.emitter = new EventEmitter();
    this.emitter.setMaxListeners(100);
  }

  create(type, name, meta = {}) {
    const id = `task_${Date.now().toString(36)}_${uid(4)}`;
    const task = {
      id, type, name, agentId: meta.agentId || null,
      status: 'running', progress: { message: '任务已创建', percentage: 0 },
      logs: [], seq: 0, createdAt: nowISO(), updatedAt: nowISO(), error: null,
      ...meta,
    };
    this.tasks.set(id, task);
    this.emitter.emit(`task:${id}`, { type: 'progress', data: { message: '任务已创建', percentage: 0 }, seq: task.seq++ });
    return task;
  }

  get(id) { return this.tasks.get(id) || null; }

  log(id, data, stream = 'stdout') {
    const task = this.tasks.get(id);
    if (!task) return;
    const text = String(data ?? '').replace(/\r$/, '');
    for (const line of text.split('\n')) {
      if (!line.trim()) continue;
      task.logs.push(line);
      if (task.logs.length > 1200) task.logs.splice(0, task.logs.length - 1200);
      task.updatedAt = nowISO();
      this.emitter.emit(`task:${id}`, { type: 'log', data: line, seq: task.seq++ });
    }
  }

  progress(id, message, percentage) {
    const task = this.tasks.get(id);
    if (!task) return;
    task.progress = { message, percentage: Math.max(0, Math.min(100, Math.round(Number(percentage) || 0))) };
    task.updatedAt = nowISO();
    this.emitter.emit(`task:${id}`, { type: 'progress', data: task.progress, seq: task.seq++ });
  }

  finish(id, status = 'completed', error = null) {
    const task = this.tasks.get(id);
    if (!task || task.status !== 'running') return;
    task.status = status === 'failed' ? 'failed' : 'completed';
    task.error = error;
    task.updatedAt = nowISO();
    if (error) task.logs.push(`[ERROR] ${error}`);
    const payload = {
      type: 'done',
      data: {
        status: task.status, message: error || (task.status === 'completed' ? '任务完成' : '任务失败'),
        percentage: task.status === 'completed' ? 100 : task.progress.percentage,
        error: error || undefined,
        task_id: id,
      },
      seq: task.seq++,
    };
    task.progress = { message: payload.data.message, percentage: payload.data.percentage };
    this.emitter.emit(`task:${id}`, payload);
    task.finishedAt = nowISO();
    this.cleanupLater();
  }

  cleanupLater() {
    const timer = setTimeout(() => {
      const cutoff = Date.now() - 30 * 60 * 1000;
      for (const [id, task] of this.tasks) {
        if (task.status !== 'running' && task.finishedAt && new Date(task.finishedAt).getTime() < cutoff) this.tasks.delete(id);
      }
    }, 30 * 60 * 1000 + 5000);
    timer.unref?.();
  }

  async run(id, steps) {
    const task = this.tasks.get(id);
    if (!task) return;
    try {
      for (const step of steps) {
        if (step.delay) await sleep(step.delay);
        if (task.status !== 'running') return;
        if (step.logs) {
          for (const line of Array.isArray(step.logs) ? step.logs : [step.logs]) this.log(id, line, step.stream || 'stdout');
        }
        if (step.progress) this.progress(id, step.progress.message || step.progress.text || '进行中...', step.progress.percentage);
        if (step.apply) await step.apply(task);
      }
      const last = steps[steps.length - 1];
      if (task.status === 'running') {
        this.finish(id, last?.fail ? 'failed' : 'completed', last?.fail || null);
      }
    } catch (err) {
      console.error(`[task ${id}]`, err);
      this.log(id, `错误: ${err?.message || err}`, 'stderr');
      this.finish(id, 'failed', err?.message || String(err));
    }
  }

  runInBackground(id, steps) {
    this.run(id, steps).catch((err) => this.finish(id, 'failed', err?.message || String(err)));
  }

  publicTask(task) {
    return {
      id: task.id, type: task.type, name: task.name, status: task.status,
      logs: task.logs, progress: task.progress, error: task.error,
      created_at: task.createdAt, updated_at: task.updatedAt,
      is_done: task.status !== 'running',
    };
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
      res.write(`data: ${JSON.stringify({ type: 'error', message: '任务不存在或已过期' })}\n\n`);
      return res.end();
    }
    let lastSeq = -1;
    const send = (event) => {
      if (res.writableEnded) return;
      if (event.seq !== undefined) {
        if (event.seq <= lastSeq) return;
        lastSeq = event.seq;
      }
      res.write(`data: ${JSON.stringify(event)}\n\n`);
    };
    const listener = (event) => {
      send(event);
      if (event.type === 'done') {
        cleanup();
        res.end();
      }
    };
    const heartbeat = setInterval(() => {
      if (!res.writableEnded) res.write(': keep-alive\n\n');
    }, 15000);
    const cleanup = () => {
      clearInterval(heartbeat);
      this.emitter.off(`task:${id}`, listener);
    };
    this.emitter.on(`task:${id}`, listener);
    req.on('close', cleanup);
    // Replay history synchronously.
    for (const line of task.logs) send({ type: 'log', data: line, _replay: true });
    if (task.progress) send({ type: 'progress', data: task.progress, _replay: true });
    if (task.status !== 'running') {
      send({ type: 'done', data: { status: task.status, message: task.error || (task.status === 'completed' ? '任务完成' : '任务失败'), percentage: task.status === 'completed' ? 100 : task.progress.percentage, error: task.error || undefined, task_id: id } });
      cleanup();
      res.end();
    } else {
      send({ type: 'log', data: `[系统] 已连接到任务 ${id} 的日志流`, seq: -1 });
    }
  }
}
