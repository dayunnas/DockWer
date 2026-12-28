const TEMPLATES = {
  nginx: ['GET /health 200 1ms', 'GET /api/v1/dashboard/navigation 200 4ms', 'upstream keepalive reused', 'SSL certificate verified, 62 days remaining', 'GET /assets/index-uT1pONUy.js 200 2ms'],
  jellyfin: ['[INF] Playback progress: media="港湾日记 S01E03" position=00:12:41', '[INF] Transcoder: direct play (H.264 / AAC)', '[DBG] Metadata refresh completed for library 影音库', '[INF] Client connected: DockWer Web Player'],
  qbittorrent: ['[INFO] Peer list updated: 18 seeds, 42 peers', '[INFO] Torrent state changed to downloading', '[INFO] Disk cache flushed', '[WARN] Listen port check: NAT-PMP mapped'],
  postgres: ['LOG: checkpoint complete: wrote 18 buffers (0.1%)', 'LOG: automatic vacuum of table "public.assets"', 'LOG: database system is ready to accept connections', 'LOG: connection received: host=immich-server'],
  redis: ['1:M 28 Dec 2026 15:00:01.221 * Background saving started by pid 42', '1:M 28 Dec 2026 15:00:01.449 * DB saved on disk', '1:M 28 Dec 2026 15:00:01.450 * RDB memory usage: 1.42M'],
  grafana: ['logger=provisioning t=info msg="finished to provision dashboards"', 'logger=cleanup t=info msg="Completed cleanup jobs"', 'logger=http.server t=info msg="request completed" status=200 path=/api/health'],
  prometheus: ['time=2026-12-28T15:00:00Z level=INFO msg="Server is ready to receive web requests."', 'time=2026-12-28T15:00:15Z level=INFO msg="TSDB head compaction completed" duration=142ms'],
  default: ['starting service...', 'configuration loaded successfully', 'health check passed', 'ready to accept connections'],
};

function templateFor(name) {
  if (name.includes('nginx')) return TEMPLATES.nginx;
  if (name.includes('jellyfin')) return TEMPLATES.jellyfin;
  if (name.includes('qbit')) return TEMPLATES.qbittorrent;
  if (name.includes('postgres')) return TEMPLATES.postgres;
  if (name.includes('redis')) return TEMPLATES.redis;
  if (name.includes('grafana')) return TEMPLATES.grafana;
  if (name.includes('prometheus')) return TEMPLATES.prometheus;
  return TEMPLATES.default;
}

const logCache = new Map();
const stamp = (ms) => new Date(ms).toISOString().replace('T', ' ').replace('Z', '');

function baseLines(c) {
  const tpl = templateFor(c.name);
  const start = new Date(c.started_at || c.created).getTime();
  const count = c.status === 'running' ? 14 : 8;
  const lines = [];
  lines.push(`[INFO] ${stamp(start)} 容器 ${c.name} 启动，镜像 ${c.image}`);
  for (let i = 0; i < count; i++) {
    lines.push(`[INFO] ${stamp(start + (i + 1) * 1700)} ${tpl[i % tpl.length]}`);
  }
  if (c.status !== 'running') lines.push(`[INFO] ${stamp(new Date(c.finished_at || Date.now()).getTime())} 容器 ${c.name} 已停止 (exit code ${c.exit_code ?? 0})`);
  else lines.push(`[INFO] ${stamp(Date.now())} 健康检查通过 (healthy)`);
  return lines;
}

export function getContainerLogs(store, c) {
  if (!logCache.has(c.id)) logCache.set(c.id, baseLines(c));
  return logCache.get(c.id);
}

export function nextLogLine(c) {
  const tpl = templateFor(c.name);
  let idx = logCache.get(`${c.id}:idx`) || 0;
  logCache.set(`${c.id}:idx`, idx + 1);
  return `[INFO] ${stamp(Date.now())} ${tpl[idx % tpl.length]}`;
}

export function getComposeLogs(store, project, service) {
  const targets = store.state.containers.filter((c) => c.compose_project === project.name && (!service || c.name === service));
  if (!targets.length) {
    return [`[INFO] ${stamp(Date.now())} project ${project.name} 暂无运行日志`];
  }
  const lines = [];
  for (const c of targets) {
    for (const line of getContainerLogs(store, c).slice(-12)) lines.push(`${c.name} | ${line}`);
  }
  return lines.sort();
}

export function nextComposeLine(store, project, service) {
  const targets = store.state.containers.filter((c) => c.compose_project === project.name && (!service || c.name === service));
  if (!targets.length) return null;
  const c = targets[Math.floor(Math.random() * targets.length)];
  return `${c.name} | ${nextLogLine(c)}`;
}
