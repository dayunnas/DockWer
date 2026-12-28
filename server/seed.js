import fs from 'node:fs';
import path from 'node:path';
import { containerId, ensureDir, sha256, uid } from './utils.js';

const ICON_COLORS = {
  dockwer: ['#062033', '#0E7490', 'W'], nginx: ['#064E3B', '#10B981', 'N'],
  jellyfin: ['#312E81', '#8B5CF6', '▶'], qbittorrent: ['#1D4ED8', '#38BDF8', 'qb'],
  sonarr: ['#0E7490', '#67E8F9', 'S'], postgres: ['#1E3A8A', '#60A5FA', 'Pg'],
  redis: ['#7F1D1D', '#EF4444', 'R'], grafana: ['#7C2D12', '#F97316', 'G'],
  prometheus: ['#7F1D1D', '#FB923C', 'P'], immich: ['#831843', '#38BDF8', 'I'],
  paperless: ['#14532D', '#4ADE80', '▤'], homeassistant: ['#0C4A6E', '#38BDF8', '⌂'],
  portainer: ['#172554', '#3B82F6', '◈'], router: ['#1E293B', '#2DD4BF', '≋'],
  nas: ['#134E4A', '#5EEAD4', '▣'], code: ['#1E1B4B', '#818CF8', '</>'],
  compose: ['#0B3B53', '#22D3EE', '≡'], default: ['#334155', '#94A3B8', '◇'],
};

function iconSvg(key) {
  const [c1, c2, glyph] = ICON_COLORS[key] || ICON_COLORS.default;
  const size = glyph.length > 2 ? 40 : glyph.length === 2 ? 48 : 62;
  const safe = glyph.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 128 128" width="128" height="128">
  <defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="${c1}"/><stop offset="1" stop-color="${c2}"/></linearGradient></defs>
  <rect x="6" y="6" width="116" height="116" rx="30" fill="url(#g)"/>
  <rect x="9" y="9" width="110" height="110" rx="27" fill="none" stroke="#fff" stroke-opacity=".22" stroke-width="2"/>
  <circle cx="96" cy="31" r="15" fill="#fff" fill-opacity=".09"/>
  <text x="64" y="66" text-anchor="middle" dominant-baseline="central" font-family="Segoe UI, Arial, sans-serif" font-weight="700" font-size="${size}" fill="#fff">${safe}</text>
  </svg>`;
}

const ICON_KEYS = Object.keys(ICON_COLORS);

function iconUrl(name) {
  return `${name}.svg`;
}

function lines(...xs) { return xs.join('\n'); }

function mkContainer(o) {
  const from = new Date(o.createdAt || '2026-12-20T08:00:00+08:00').getTime();
  const started = o.status === 'running' ? new Date(o.startedAt || from + 45_000).toISOString() : null;
  const finished = o.status === 'running' ? null : new Date(o.finishedAt || from + 900_000).toISOString();
  return {
    id: containerId(o.name),
    name: o.name,
    title: o.title || o.name,
    image: o.image,
    status: o.status,
    exit_code: o.status === 'running' ? 0 : (o.exitCode ?? 0),
    has_update: !!o.hasUpdate,
    created: new Date(from).toISOString(),
    started_at: started,
    finished_at: finished,
    ports: o.ports || {},
    group_id: o.groupId ?? null,
    group_name: o.groupName || '',
    priority: o.priority ?? 50,
    show_on_homepage: o.showOnHomepage ?? true,
    open_in_new_tab: o.openInNewTab ?? true,
    access_url: o.accessUrl || '',
    internal_url: o.internalUrl || '',
    icon_url: o.icon ? iconUrl(o.icon) : '',
    card_type: 'container_card',
    compose_project: o.compose || null,
    command: o.command || '',
    env: o.env || ['TZ=Asia/Shanghai'],
    mounts: o.mounts || [],
    networks: o.networks || ['bridge'],
    privileged: !!o.privileged,
    cpu_weight: o.cpuWeight ?? 0,
    memory_limit_mb: o.memoryLimitMb ?? o.memLimit ?? 0,
    memory_limit: (o.memoryLimitMb ?? o.memLimit ?? 0) * 1024 * 1024,
    cpu_percent: o.cpu ?? 0,
    memory_usage: o.mem ?? 32 * 1024 * 1024,
    network_rx: 0,
    network_tx: 0,
    health: o.status === 'running' ? 'healthy' : 'none',
    _metrics: {
      cpuBase: o.cpu ?? 0,
      memBase: o.mem ?? 32 * 1024 * 1024,
    },
  };
}

export function buildInitialState() {
  const groups = [
    { id: 1, group_name: '影音娱乐', priority: 1, icon: 'mdi-play-box-multiple-outline', icon_color: '#F59E0B', hidden: false },
    { id: 2, group_name: '家庭云', priority: 2, icon: 'mdi-cloud-outline', icon_color: '#38BDF8', hidden: false },
    { id: 3, group_name: '运维监控', priority: 3, icon: 'mdi-chart-timeline-variant', icon_color: 'success', hidden: false },
    { id: 4, group_name: '基础设施', priority: 4, icon: 'mdi-server-outline', icon_color: 'primary', hidden: false },
    { id: 5, group_name: '家庭办公', priority: 5, icon: 'mdi-briefcase-outline', icon_color: 'info', hidden: false },
    { id: 6, group_name: '智能家居', priority: 6, icon: 'mdi-home-automation', icon_color: '#A78BFA', hidden: false },
    { id: 7, group_name: '系统服务', priority: 7, icon: 'mdi-cog-outline', icon_color: 'warning', hidden: false },
    { id: 8, group_name: '网络设备', priority: 8, icon: 'mdi-router-wireless', icon_color: 'secondary', hidden: false },
    { id: 9, group_name: '开发工具', priority: 9, icon: 'mdi-code-tags', icon_color: '#34D399', hidden: false },
  ];
  const groupByName = Object.fromEntries(groups.map((g) => [g.group_name, g]));
  const g = (name) => groupByName[name].id;

  const containers = [
    mkContainer({ name: 'dockwer', title: 'DockWer 控制台', image: 'dockwer/dockwer:latest', status: 'running', ports: { '9028/tcp': '9028' }, groupId: g('系统服务'), groupName: '系统服务', priority: 100, accessUrl: 'http://localhost:9028', icon: 'dockwer', compose: null, cpu: 1.8, mem: 94 * 1024 * 1024, createdAt: '2026-12-24T09:20:00+08:00', mounts: [{ source: '/var/run/docker.sock', destination: '/var/run/docker.sock', mode: 'ro', rw: false }], env: ['TZ=Asia/Shanghai', 'DOCKWER_MODE=demo', 'PORT=9028'] }),
    mkContainer({ name: 'nginx-proxy', title: 'Nginx 网关', image: 'nginx:1.27-alpine', status: 'running', ports: { '80/tcp': '80', '443/tcp': '443' }, groupId: g('基础设施'), groupName: '基础设施', priority: 100, accessUrl: 'http://localhost', icon: 'nginx', compose: 'edge-gateway', cpu: 0.6, mem: 28 * 1024 * 1024, createdAt: '2026-12-18T10:12:00+08:00', mounts: [{ source: '/volume1/docker/nginx/conf.d', destination: '/etc/nginx/conf.d', mode: 'ro', rw: false }], env: ['TZ=Asia/Shanghai'] }),
    mkContainer({ name: 'certbot', title: '证书自动续期', image: 'certbot/certbot:latest', status: 'exited', ports: {}, groupId: g('基础设施'), groupName: '基础设施', priority: 80, showOnHomepage: false, icon: 'nginx', compose: 'edge-gateway', createdAt: '2026-12-18T10:13:00+08:00', env: ['TZ=Asia/Shanghai'] }),
    mkContainer({ name: 'jellyfin', title: 'Jellyfin 影音库', image: 'jellyfin/jellyfin:10.10.3', status: 'running', ports: { '8096/tcp': '8096' }, groupId: g('影音娱乐'), groupName: '影音娱乐', priority: 100, accessUrl: 'http://localhost:8096', icon: 'jellyfin', compose: 'media-stack', hasUpdate: true, cpu: 12.4, mem: 486 * 1024 * 1024, memLimit: 2048, createdAt: '2026-12-10T19:30:00+08:00', mounts: [{ source: '/volume1/media', destination: '/media', mode: 'ro', rw: false }, { source: '/volume1/docker/jellyfin/config', destination: '/config', mode: 'rw', rw: true }], env: ['TZ=Asia/Shanghai', 'JELLYFIN_PublishedServerUrl=http://localhost:8096'] }),
    mkContainer({ name: 'qbittorrent', title: 'qBittorrent 下载', image: 'lscr.io/linuxserver/qbittorrent:latest', status: 'running', ports: { '8080/tcp': '8081', '6881/tcp': '6881' }, groupId: g('影音娱乐'), groupName: '影音娱乐', priority: 90, accessUrl: 'http://localhost:8081', icon: 'qbittorrent', compose: 'media-stack', cpu: 4.7, mem: 162 * 1024 * 1024, memLimit: 1024, createdAt: '2026-12-10T19:31:00+08:00', mounts: [{ source: '/volume1/downloads', destination: '/downloads', mode: 'rw', rw: true }], env: ['TZ=Asia/Shanghai', 'WEBUI_PORT=8080', 'PUID=1000', 'PGID=1000'] }),
    mkContainer({ name: 'sonarr', title: 'Sonarr 剧集管理', image: 'lscr.io/linuxserver/sonarr:latest', status: 'running', ports: { '8989/tcp': '8989' }, groupId: g('影音娱乐'), groupName: '影音娱乐', priority: 80, showOnHomepage: false, accessUrl: 'http://localhost:8989', icon: 'sonarr', compose: 'media-stack', cpu: 1.9, mem: 138 * 1024 * 1024, createdAt: '2026-12-10T19:32:00+08:00', env: ['TZ=Asia/Shanghai', 'PUID=1000', 'PGID=1000'] }),
    mkContainer({ name: 'immich-server', title: 'Immich 相册', image: 'ghcr.io/immich-app/immich-server:v1.123.0', status: 'running', ports: { '2283/tcp': '2283' }, groupId: g('家庭云'), groupName: '家庭云', priority: 100, accessUrl: 'http://localhost:2283', icon: 'immich', compose: 'immich', hasUpdate: true, cpu: 6.3, mem: 412 * 1024 * 1024, memLimit: 2048, createdAt: '2026-12-12T14:20:00+08:00', mounts: [{ source: '/volume1/photos', destination: '/usr/src/app/upload', mode: 'rw', rw: true }], env: ['TZ=Asia/Shanghai', 'DB_HOSTNAME=immich-postgres', 'REDIS_HOSTNAME=immich-redis'] }),
    mkContainer({ name: 'immich-postgres', title: 'Immich PostgreSQL', image: 'pgvector/pgvector:pg16', status: 'running', ports: { '5432/tcp': '5432' }, groupId: g('家庭云'), groupName: '家庭云', priority: 90, showOnHomepage: false, icon: 'postgres', compose: 'immich', cpu: 2.2, mem: 246 * 1024 * 1024, memLimit: 1024, createdAt: '2026-12-12T14:20:00+08:00', env: ['TZ=Asia/Shanghai', 'POSTGRES_DB=immich', 'POSTGRES_USER=postgres'] }),
    mkContainer({ name: 'immich-redis', title: 'Immich Redis', image: 'redis:7-alpine', status: 'running', ports: { '6379/tcp': '6379' }, groupId: g('家庭云'), groupName: '家庭云', priority: 80, showOnHomepage: false, icon: 'redis', compose: 'immich', cpu: 0.3, mem: 42 * 1024 * 1024, createdAt: '2026-12-12T14:20:00+08:00', env: ['TZ=Asia/Shanghai'] }),
    mkContainer({ name: 'grafana', title: 'Grafana 仪表盘', image: 'grafana/grafana:11.4.0', status: 'running', ports: { '3000/tcp': '3000' }, groupId: g('运维监控'), groupName: '运维监控', priority: 100, accessUrl: 'http://localhost:3000', icon: 'grafana', compose: 'monitoring', cpu: 3.6, mem: 192 * 1024 * 1024, createdAt: '2026-12-08T09:10:00+08:00', env: ['TZ=Asia/Shanghai', 'GF_SECURITY_ADMIN_USER=admin'] }),
    mkContainer({ name: 'prometheus', title: 'Prometheus 指标库', image: 'prom/prometheus:v3.1.0', status: 'running', ports: { '9090/tcp': '9090' }, groupId: g('运维监控'), groupName: '运维监控', priority: 90, showOnHomepage: false, accessUrl: 'http://localhost:9090', icon: 'prometheus', compose: 'monitoring', cpu: 5.2, mem: 338 * 1024 * 1024, memLimit: 1024, createdAt: '2026-12-08T09:10:00+08:00', env: ['TZ=Asia/Shanghai'] }),
    mkContainer({ name: 'node-exporter', title: 'Node Exporter', image: 'prom/node-exporter:v1.8.2', status: 'running', ports: { '9100/tcp': '9100' }, groupId: g('运维监控'), groupName: '运维监控', priority: 80, showOnHomepage: false, icon: 'prometheus', compose: 'monitoring', cpu: 0.2, mem: 18 * 1024 * 1024, createdAt: '2026-12-08T09:10:00+08:00', env: ['TZ=Asia/Shanghai'] }),
    mkContainer({ name: 'paperless-ngx', title: 'Paperless 文档库', image: 'ghcr.io/paperless-ngx/paperless-ngx:2.14.0', status: 'exited', ports: { '8000/tcp': '8000' }, groupId: g('家庭办公'), groupName: '家庭办公', priority: 100, accessUrl: 'http://localhost:8000', icon: 'paperless', compose: 'paperless', hasUpdate: true, memLimit: 1024, createdAt: '2026-12-14T16:40:00+08:00', mounts: [{ source: '/volume1/docker/paperless/data', destination: '/usr/src/paperless/data', mode: 'rw', rw: true }], env: ['TZ=Asia/Shanghai', 'PAPERLESS_URL=http://localhost:8000'] }),
    mkContainer({ name: 'homeassistant', title: 'Home Assistant', image: 'ghcr.io/home-assistant/home-assistant:stable', status: 'exited', ports: { '8123/tcp': '8123' }, groupId: g('智能家居'), groupName: '智能家居', priority: 100, accessUrl: 'http://localhost:8123', icon: 'homeassistant', compose: 'smart-home', cpu: 0, mem: 0, memLimit: 1024, createdAt: '2026-12-15T11:05:00+08:00', mounts: [{ source: '/volume1/docker/homeassistant/config', destination: '/config', mode: 'rw', rw: true }], env: ['TZ=Asia/Shanghai'] }),
    mkContainer({ name: 'code-server', title: 'Code Server 云端 IDE', image: 'lscr.io/linuxserver/code-server:latest', status: 'running', ports: { '8443/tcp': '8443' }, groupId: g('开发工具'), groupName: '开发工具', priority: 100, accessUrl: 'http://localhost:8443', icon: 'code', compose: null, cpu: 2.1, mem: 268 * 1024 * 1024, memLimit: 1024, createdAt: '2026-12-19T13:15:00+08:00', env: ['TZ=Asia/Shanghai', 'PUID=1000', 'PGID=1000', 'PASSWORD=dockwer'] }),
  ];

  const customCards = [
    { id: 'custom_' + uid(4), card_type: 'custom_card', name: '主路由管理', title: '主路由管理', access_url: 'http://192.168.1.1', internal_url: 'http://192.168.1.1', icon_url: iconUrl('router'), show_on_homepage: true, open_in_new_tab: true, group_id: g('网络设备'), group_name: '网络设备', priority: 100, created: '2026-12-20T10:00:00+08:00', status: 'online' },
    { id: 'custom_' + uid(4), card_type: 'custom_card', name: '群晖 NAS', title: '群晖 NAS', access_url: 'http://192.168.1.10:5000', internal_url: 'http://192.168.1.10:5000', icon_url: iconUrl('nas'), show_on_homepage: true, open_in_new_tab: true, group_id: g('网络设备'), group_name: '网络设备', priority: 90, created: '2026-12-20T10:05:00+08:00', status: 'online' },
    { id: 'custom_' + uid(4), card_type: 'custom_card', name: 'DockWer 文档', title: 'DockWer 文档', access_url: 'http://localhost:9028/docs', internal_url: 'http://localhost:9028/docs', icon_url: iconUrl('dockwer'), show_on_homepage: true, open_in_new_tab: true, group_id: g('系统服务'), group_name: '系统服务', priority: 85, created: '2026-12-20T10:10:00+08:00', status: 'online' },
  ];

  const publicEnv = lines(
    'TZ=Asia/Shanghai',
    'PUID=1000',
    'PGID=1000',
    'MEDIA_ROOT=/volume1/media',
    'JELLYFIN_PORT=8096',
    'GRAFANA_ADMIN_PASSWORD=dockwer-demo',
  );

  const mediaYaml = lines(
    'name: media-stack',
    'services:',
    '  jellyfin:',
    '    image: jellyfin/jellyfin:10.10.3',
    '    container_name: jellyfin',
    '    restart: unless-stopped',
    '    ports:',
    '      - "8096:8096"',
    '    volumes:',
    '      - /volume1/media:/media:ro',
    '      - ./jellyfin/config:/config',
    '    environment:',
    '      - TZ=${TZ}',
    '      - JELLYFIN_PublishedServerUrl=http://localhost:8096',
    '  qbittorrent:',
    '    image: lscr.io/linuxserver/qbittorrent:latest',
    '    container_name: qbittorrent',
    '    restart: unless-stopped',
    '    ports:',
    '      - "8081:8080"',
    '      - "6881:6881"',
    '    volumes:',
    '      - /volume1/downloads:/downloads',
    '    environment:',
    '      - TZ=${TZ}',
    '      - PUID=${PUID}',
    '      - PGID=${PGID}',
    '  sonarr:',
    '    image: lscr.io/linuxserver/sonarr:latest',
    '    container_name: sonarr',
    '    restart: unless-stopped',
    '    ports:',
    '      - "8989:8989"',
    '    environment:',
    '      - TZ=${TZ}',
    '      - PUID=${PUID}',
    '      - PGID=${PGID}',
  );
  const projects = [
    {
      name: 'edge-gateway', path: '/opt/compose/edge-gateway', status: 'running', services: ['nginx-proxy', 'certbot'],
      created: '2026-12-18T10:10:00+08:00', updated: '2026-12-26T11:00:00+08:00', started_at: '2026-12-18T10:12:00+08:00', finished_at: null,
      icon_url: iconUrl('nginx'), env_content: lines('NGINX_HTTP_PORT=80', 'NGINX_HTTPS_PORT=443', 'TZ=Asia/Shanghai'),
      config: lines(
        'name: edge-gateway', 'services:', '  nginx-proxy:', '    image: nginx:1.27-alpine', '    container_name: nginx-proxy',
        '    restart: unless-stopped', '    ports:', '      - "80:80"', '      - "443:443"',
        '    volumes:', '      - ./nginx/conf.d:/etc/nginx/conf.d:ro', '  certbot:', '    image: certbot/certbot:latest',
        '    container_name: certbot', '    restart: "no"', '    volumes:', '      - ./certbot/conf:/etc/letsencrypt',
      ),
    },
    {
      name: 'immich', path: '/opt/compose/immich', status: 'running', services: ['immich-server', 'immich-postgres', 'immich-redis'],
      created: '2026-12-12T14:15:00+08:00', updated: '2026-12-27T08:30:00+08:00', started_at: '2026-12-12T14:20:00+08:00', finished_at: null,
      icon_url: iconUrl('immich'), env_content: lines('TZ=Asia/Shanghai', 'IMMICH_VERSION=v1.123.0', 'DB_PASSWORD=change-me-in-production', 'DB_USERNAME=postgres', 'DB_DATABASE_NAME=immich'),
      config: lines(
        'name: immich', 'services:', '  immich-server:', '    image: ghcr.io/immich-app/immich-server:v1.123.0', '    container_name: immich-server',
        '    restart: unless-stopped', '    ports:', '      - "2283:2283"', '    environment:', '      - DB_HOSTNAME=immich-postgres',
        '      - REDIS_HOSTNAME=immich-redis', '  immich-postgres:', '    image: pgvector/pgvector:pg16', '    container_name: immich-postgres',
        '    restart: unless-stopped', '    environment:', '      - POSTGRES_DB=immich', '      - POSTGRES_USER=postgres',
        '  immich-redis:', '    image: redis:7-alpine', '    container_name: immich-redis', '    restart: unless-stopped',
      ),
    },
    {
      name: 'monitoring', path: '/opt/compose/monitoring', status: 'running', services: ['grafana', 'prometheus', 'node-exporter'],
      created: '2026-12-08T09:05:00+08:00', updated: '2026-12-25T21:10:00+08:00', started_at: '2026-12-08T09:10:00+08:00', finished_at: null,
      icon_url: iconUrl('grafana'), env_content: lines('TZ=Asia/Shanghai', 'GRAFANA_ADMIN_PASSWORD=dockwer-demo', 'GRAFANA_PORT=3000'),
      config: lines(
        'name: monitoring', 'services:', '  grafana:', '    image: grafana/grafana:11.4.0', '    container_name: grafana',
        '    restart: unless-stopped', '    ports:', '      - "3000:3000"', '    environment:', '      - GF_SECURITY_ADMIN_USER=admin',
        '      - GF_SECURITY_ADMIN_PASSWORD=dockwer-demo', '  prometheus:', '    image: prom/prometheus:v3.1.0', '    container_name: prometheus',
        '    restart: unless-stopped', '    ports:', '      - "9090:9090"', '  node-exporter:', '    image: prom/node-exporter:v1.8.2',
        '    container_name: node-exporter', '    restart: unless-stopped', '    ports:', '      - "9100:9100"',
      ),
    },
    {
      name: 'paperless', path: '/opt/compose/paperless', status: 'stopped', services: ['paperless-ngx'],
      created: '2026-12-14T16:30:00+08:00', updated: '2026-12-26T18:00:00+08:00', started_at: '2026-12-14T16:40:00+08:00', finished_at: '2026-12-26T20:15:00+08:00',
      icon_url: iconUrl('paperless'), env_content: lines('TZ=Asia/Shanghai', 'PAPERLESS_PORT=8000', 'PAPERLESS_URL=http://localhost:8000'),
      config: lines(
        'name: paperless', 'services:', '  paperless-ngx:', '    image: ghcr.io/paperless-ngx/paperless-ngx:2.14.0', '    container_name: paperless-ngx',
        '    restart: unless-stopped', '    ports:', '      - "8000:8000"', '    environment:', '      - PAPERLESS_URL=http://localhost:8000',
      ),
    },
    {
      name: 'smart-home', path: '/opt/compose/smart-home', status: 'stopped', services: ['homeassistant'],
      created: '2026-12-15T11:00:00+08:00', updated: '2026-12-23T22:40:00+08:00', started_at: '2026-12-15T11:05:00+08:00', finished_at: '2026-12-23T22:45:00+08:00',
      icon_url: iconUrl('homeassistant'), env_content: lines('TZ=Asia/Shanghai', 'HA_PORT=8123'),
      config: lines(
        'name: smart-home', 'services:', '  homeassistant:', '    image: ghcr.io/home-assistant/home-assistant:stable', '    container_name: homeassistant',
        '    restart: unless-stopped', '    ports:', '      - "8123:8123"', '    volumes:', '      - ./homeassistant/config:/config',
      ),
    },
    {
      name: 'media-stack', path: '/opt/compose/media-stack', status: 'running', services: ['jellyfin', 'qbittorrent', 'sonarr'],
      created: '2026-12-10T19:25:00+08:00', updated: '2026-12-27T12:05:00+08:00', started_at: '2026-12-10T19:30:00+08:00', finished_at: null,
      icon_url: iconUrl('jellyfin'), env_content: lines('TZ=Asia/Shanghai', 'PUID=1000', 'PGID=1000', 'MEDIA_ROOT=/volume1/media', 'JELLYFIN_PORT=8096'), config: mediaYaml,
    },
  ];

  const images = [
    ['dockwer/dockwer', 'latest', 186_200_000, true, '2026-12-26T15:57:00+08:00'],
    ['nginx', '1.27-alpine', 48_300_000, true, '2026-12-20T09:15:00+08:00'],
    ['jellyfin/jellyfin', '10.10.3', 798_000_000, true, '2026-12-10T19:20:00+08:00'],
    ['jellyfin/jellyfin', '10.10.4', 812_000_000, false, '2026-12-27T03:22:00+08:00'],
    ['lscr.io/linuxserver/qbittorrent', 'latest', 216_000_000, true, '2026-12-10T19:20:00+08:00'],
    ['lscr.io/linuxserver/sonarr', 'latest', 241_000_000, true, '2026-12-10T19:21:00+08:00'],
    ['ghcr.io/immich-app/immich-server', 'v1.123.0', 1_284_000_000, true, '2026-12-12T14:10:00+08:00'],
    ['ghcr.io/immich-app/immich-server', 'v1.124.0', 1_301_000_000, false, '2026-12-27T06:12:00+08:00'],
    ['pgvector/pgvector', 'pg16', 442_000_000, true, '2026-12-12T14:10:00+08:00'],
    ['redis', '7-alpine', 42_400_000, true, '2026-12-12T14:10:00+08:00'],
    ['grafana/grafana', '11.4.0', 458_000_000, true, '2026-12-08T08:50:00+08:00'],
    ['prom/prometheus', 'v3.1.0', 296_000_000, true, '2026-12-08T08:50:00+08:00'],
    ['prom/node-exporter', 'v1.8.2', 24_500_000, true, '2026-12-08T08:50:00+08:00'],
    ['ghcr.io/paperless-ngx/paperless-ngx', '2.14.0', 682_000_000, true, '2026-12-14T16:10:00+08:00'],
    ['ghcr.io/home-assistant/home-assistant', 'stable', 964_000_000, true, '2026-12-15T10:50:00+08:00'],
    ['lscr.io/linuxserver/code-server', 'latest', 388_000_000, true, '2026-12-19T13:05:00+08:00'],
    ['certbot/certbot', 'latest', 156_000_000, true, '2026-12-18T10:00:00+08:00'],
    ['alpine/git', 'latest', 28_600_000, false, '2026-12-05T11:00:00+08:00'],
    ['hello-world', 'latest', 13_300, false, '2026-12-01T08:00:00+08:00'],
  ].map(([name, tag, size, inUse, created], i) => ({
    id: sha256(`${name}:${tag}`).slice(0, 12), name, tag, tags: [`${name}:${tag}`], size, in_use: inUse, created,
    repository: name, digest: `sha256:${sha256(`${name}:${tag}`)}`,
  }));

  const networks = [
    { id: '14c9a34f0d82', name: 'bridge', driver: 'bridge', subnet: '172.17.0.0/16', gateway: '172.17.0.1', containers_count: 0, created: '2026-12-01T09:00:00+08:00', scope: 'local', internal: false, ipv6: false, labels: {}, options: {} },
    { id: '8f09c2a2f3f1', name: 'dockwer_backend', driver: 'bridge', subnet: '172.22.0.0/16', gateway: '172.22.0.1', containers_count: 11, created: '2026-12-12T14:15:00+08:00', scope: 'local', internal: false, ipv6: false, labels: { 'com.docker.compose.network': 'backend' }, options: {} },
    { id: 'c908f5c1714e', name: 'host', driver: 'host', subnet: '-', gateway: '-', containers_count: 0, created: '2026-12-01T09:00:00+08:00', scope: 'local', internal: false, ipv6: false, labels: {}, options: {} },
    { id: 'a214642a7c39', name: 'none', driver: 'null', subnet: '-', gateway: '-', containers_count: 0, created: '2026-12-01T09:00:00+08:00', scope: 'local', internal: false, ipv6: false, labels: {}, options: {} },
  ];

  const volumes = [
    { id: 'dockwer_grafana_data', name: 'dockwer_grafana_data', driver: 'local', mountpoint: '/var/lib/docker/volumes/dockwer_grafana_data/_data', created: '2026-12-08T09:10:00+08:00', containers: [containerId('grafana')], size: 48_200_000, labels: {}, options: {} },
    { id: 'dockwer_prometheus_data', name: 'dockwer_prometheus_data', driver: 'local', mountpoint: '/var/lib/docker/volumes/dockwer_prometheus_data/_data', created: '2026-12-08T09:10:00+08:00', containers: [containerId('prometheus')], size: 126_500_000, labels: {}, options: {} },
    { id: 'immich_pgdata', name: 'immich_pgdata', driver: 'local', mountpoint: '/var/lib/docker/volumes/immich_pgdata/_data', created: '2026-12-12T14:20:00+08:00', containers: [containerId('immich-postgres')], size: 384_000_000, labels: {}, options: {} },
    { id: 'media_cache', name: 'media_cache', driver: 'local', mountpoint: '/var/lib/docker/volumes/media_cache/_data', created: '2026-12-10T19:30:00+08:00', containers: [], size: 12_800_000, labels: {}, options: {} },
    { id: 'old_backup_volume', name: 'old_backup_volume', driver: 'local', mountpoint: '/var/lib/docker/volumes/old_backup_volume/_data', created: '2026-11-02T10:00:00+08:00', containers: [], size: 6_400_000, labels: {}, options: {} },
  ];

  const agents = [
    { id: 'hk-media-01', name: '香港 · 媒体节点', remote_address: 'http://192.168.1.20:19029', homepage: 'http://192.168.1.20:19029', token: 'dw_demo_hk_7f3a91', enabled: true, type: 'paid', order: 1, meta: JSON.stringify({ price: 15, currency: '$', billing_cycle: 30, expired_at: '2027-03-18T00:00:00.000Z', auto_renewal: true, traffic_limit: 107374182400, traffic_limit_type: 'sum', traffic_reset_day: 1, bandwidth_limit: 500, default_upload_bytes: 5368709120, default_download_bytes: 21474836480 }) },
    { id: 'sh-home-02', name: '上海 · 家庭 NAS', remote_address: 'http://192.168.1.10:19029', homepage: 'http://192.168.1.10:5000', token: 'dw_demo_sh_2b96c4', enabled: true, type: 'free', order: 2, meta: JSON.stringify({ price: 0, currency: '¥', traffic_limit: 0, traffic_limit_type: 'sum', traffic_reset_day: 1, bandwidth_limit: 0 }) },
    { id: 'tyo-backup-03', name: '东京 · 备份节点', remote_address: 'http://10.0.0.8:19029', homepage: '', token: 'dw_demo_ty_b08e5d', enabled: false, type: 'paid', order: 3, meta: JSON.stringify({ price: 8, currency: '$', billing_cycle: 30, expired_at: '2027-01-22T00:00:00.000Z', auto_renewal: false, traffic_limit: 53687091200, traffic_limit_type: 'max', traffic_reset_day: 15, bandwidth_limit: 200 }) },
  ];

  const searchEngines = [
    { id: '550e8400-e29b-41d4-a716-446655440001', title: '谷歌', icon_url: '', url: 'https://www.google.com/search?q=' },
    { id: '550e8400-e29b-41d4-a716-446655440002', title: 'Bing', icon_url: '', url: 'https://www.bing.com/search?q=' },
    { id: '550e8400-e29b-41d4-a716-446655440003', title: '百度', icon_url: '', url: 'https://www.baidu.com/s?wd=' },
  ];

  const settings = {
    theme: 'dark',
    page_settings: { page_title: 'DockWer', page_favicon: null },
    dashboard: {
      show_motto_view: false,
      current_card_type: '',
      motto_text: '把复杂留给系统，把简单留给你。',
      motto_text_list: ['把复杂留给系统，把简单留给你。', '每一台 NAS，都值得一个从容的控制台。', '容器有序，数据无忧。'],
      motto_style: { color: '#f8fafc', fontFamily: 'Segoe UI, sans-serif', fontSize: 46, fontWeight: 'bold', lineHeight: 1.25 },
      motto_style_mobile: { color: '#f8fafc', fontFamily: 'Segoe UI, sans-serif', fontSize: 32, fontWeight: 'bold', lineHeight: 1.25 },
      time_style: { timeColor: '#f8fafc', timeFontFamily: 'Consolas, monospace', timeFontSize: 72, timeFontWeight: 'bold', dateColor: 'rgba(248,250,252,0.92)', dateFontFamily: 'Segoe UI, sans-serif', dateFontSize: 24, dateFontWeight: '500', showSeconds: true },
      time_style_mobile: { timeColor: '#f8fafc', timeFontFamily: 'Consolas, monospace', timeFontSize: 48, timeFontWeight: 'bold', dateColor: 'rgba(248,250,252,0.92)', dateFontFamily: 'Segoe UI, sans-serif', dateFontSize: 18, dateFontWeight: '500', showSeconds: false },
      card_logo_shape: 'circle', card_logo_shape_mobile: 'circle', card_logo_border_radius: 12, card_logo_border_radius_mobile: 12,
      card_background_color: { r: 10, g: 30, b: 46, a: 0.5 }, card_background_color_mobile: { r: 10, g: 30, b: 46, a: 0.55 },
      card_title_font_size: 18, card_title_font_weight: '600', card_title_color: '#FFFFFF', card_title_color_mobile: '#FFFFFF',
      group_title_color: '#E2E8F0', group_title_color_mobile: '#E2E8F0', global_title_color: null, global_title_color_enabled: false, global_title_color_mobile: null, global_title_color_enabled_mobile: false,
      pc_background_name: 'harbor-night', mobile_background_name: 'harbor-night', background_blur: 2, video_playback_rate: 0.5, page_max_width: 1440,
      navigation_mode: 'sidebar', sidebar_auto_hide: false, show_container_status: true, show_system_status: true, show_motto: true, show_time: true,
      new_container_show_on_homepage: true, new_container_default_group: null, new_container_position: 'last', new_custom_card_position: 'first',
      pc_recent_background_images: [], mobile_recent_background_images: [], group_card_bottom_margin: 25, scroll_mode: 'card', group_card_display_mode: 'card', group_card_display_mode_mobile: 'card', icon_show_title: true, icon_show_title_mobile: true, icon_size: 64,
    },
    notify_config: {
      telegram: { switch: false, bot_token: '', chat_id: '', user_id: '', initialize_success: true, agent_status: true, agent_offline_grace_count: 3 },
      wechat: { switch: false, access_token: '', corpid: '', appsecret: '', appid: '', proxy_url: 'https://qyapi.weixin.qq.com', encoding_aeskey: '', user_id: '', container_action: false, compose_action: false, image_action: false, network_action: false, system_event: false },
    },
    docker_bot_settings: { switch: false, telegram_switch: false, wechat_switch: false, notify_on_update: true, notify_on_agent_offline: true, auto_update: false, check_interval: 360, aliases: '' },
    docker_settings: {
      docker_stack_directory: '/opt/compose', update_check_cron: '0 4 * * *', compose_rebuild_pull_images: true, clean_images_after_update: false,
      container_base_url: 'http://localhost', compose_filename: 'docker-compose.yml', skip_update_check_containers: 'dockwer\ncertbot',
    },
    agent_settings: { blur_address: false },
    favorite_directory: [{ name: 'compose', path: '/compose' }, { name: 'documents', path: '/documents' }],
    file_manager_settings: { show_hidden_files: false, default_dir: '/' },
    search_engines: { search_open_in_new_tab: true, show_search_box: true, show_search_box_in_mobile: true, default_search_engine_id: searchEngines[0].id, search_engines: searchEngines },
  };

  const configs = {
    network_detection: { internal_domains: 'localhost\n127.0.0.1\n192.168.0.0/16', force_network_mode: 'auto' },
  };

  return {
    version: 1,
    auth: { username: 'admin', password_hash: sha256('password'), level: 'Professional', avatar_path: null },
    groups, containers, customCards, projects, publicEnv,
    pinnedContainers: [{ title: 'dockwer', order: 0 }, { title: 'jellyfin', order: 1 }, { title: 'immich-server', order: 2 }],
    pinnedCompose: [{ title: 'media-stack', order: 0 }, { title: 'immich', order: 1 }],
    images, networks, volumes, agents,
    settings, configs,
    currentBackground: { desktop: 'harbor-night', mobile: 'harbor-night' },
    logs: [],
  };
}

function fileTimestamp(daysAgo, hoursAgo = 0) {
  return new Date(Date.now() - daysAgo * 86400000 - hoursAgo * 3600000);
}

export function ensureSeedAssets(dataDir) {
  const iconsDir = path.join(dataDir, 'icons');
  const backgroundsDir = path.join(dataDir, 'backgrounds');
  const filesDir = path.join(dataDir, 'files');
  const composeDir = path.join(dataDir, 'compose');
  const uploadsDir = path.join(dataDir, 'uploads');
  for (const d of [iconsDir, backgroundsDir, filesDir, composeDir, uploadsDir]) ensureDir(d);

  for (const key of ICON_KEYS) {
    const file = path.join(iconsDir, `${key}.svg`);
    if (!fs.existsSync(file)) fs.writeFileSync(file, iconSvg(key), 'utf8');
  }

  // Rich abstract gradients used as bundled wallpaper choices.
  const wallpaper = (name, a, b, c, accent) => `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" width="1920" height="1080" viewBox="0 0 1920 1080">
  <defs>
    <linearGradient id="bg" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="${a}"/><stop offset=".52" stop-color="${b}"/><stop offset="1" stop-color="${c}"/></linearGradient>
    <radialGradient id="glow" cx=".72" cy=".24" r=".62"><stop offset="0" stop-color="${accent}" stop-opacity=".65"/><stop offset="1" stop-color="${accent}" stop-opacity="0"/></radialGradient>
    <linearGradient id="wave" x1="0" y1="0" x2="1" y2="0"><stop offset="0" stop-color="#5EEAD4" stop-opacity="0"/><stop offset=".5" stop-color="#5EEAD4" stop-opacity=".38"/><stop offset="1" stop-color="#38BDF8" stop-opacity="0"/></linearGradient>
  </defs>
  <rect width="1920" height="1080" fill="url(#bg)"/>
  <rect width="1920" height="1080" fill="url(#glow)"/>
  <circle cx="1510" cy="215" r="310" fill="none" stroke="#99F6E4" stroke-opacity=".12" stroke-width="2"/>
  <circle cx="1510" cy="215" r="220" fill="none" stroke="#99F6E4" stroke-opacity=".10" stroke-width="2"/>
  <path d="M-100 780 C 260 640 510 870 840 730 S 1440 600 2030 760 L 2030 1100 L -100 1100 Z" fill="#020617" fill-opacity=".28"/>
  <path d="M-80 870 C 300 760 560 950 900 830 S 1500 720 2020 860" fill="none" stroke="url(#wave)" stroke-width="4"/>
  <path d="M-80 940 C 330 850 600 1010 950 900 S 1500 810 2020 930" fill="none" stroke="url(#wave)" stroke-width="2" opacity=".7"/>
  <g fill="#FDE68A" fill-opacity=".55"><circle cx="260" cy="180" r="2"/><circle cx="410" cy="260" r="1.5"/><circle cx="650" cy="130" r="1.5"/><circle cx="930" cy="230" r="2"/><circle cx="1180" cy="160" r="1.5"/><circle cx="1710" cy="340" r="2"/></g>
</svg>`;
  const bgSeeds = {
    'harbor-night': wallpaper('harbor-night', '#020617', '#082F49', '#0F172A', '#0EA5E9'),
    'harbor-dawn': wallpaper('harbor-dawn', '#0F172A', '#164E63', '#3B1D2B', '#F59E0B'),
    'forest-mist': wallpaper('forest-mist', '#052E2B', '#064E3B', '#0B3B53', '#34D399'),
  };
  for (const [name, svg] of Object.entries(bgSeeds)) {
    const file = path.join(backgroundsDir, `${name}.svg`);
    if (!fs.existsSync(file)) fs.writeFileSync(file, svg, 'utf8');
  }

  // Seed the virtual file manager root (lazily, only on first run).
  const marker = path.join(filesDir, '.seeded');
  if (!fs.existsSync(marker)) {
    ensureDir(path.join(filesDir, 'documents'));
    ensureDir(path.join(filesDir, 'downloads'));
    ensureDir(path.join(filesDir, 'media', 'movies'));
    ensureDir(path.join(filesDir, 'media', 'photos'));
    ensureDir(path.join(filesDir, 'configs', 'nginx'));
    ensureDir(path.join(filesDir, 'compose'));
    ensureDir(path.join(filesDir, 'scripts'));
    fs.writeFileSync(path.join(filesDir, 'documents', 'welcome.md'), '# 欢迎使用 DockWer\n\n这是你的私人 NAS 文件空间。\n\n- 支持多标签页浏览\n- 文本文件直接编辑\n- 图片文件即时预览\n- 支持上传、下载、复制、移动、重命名\n- 支持整文件夹打包上传\n\n> 提示：在左侧收藏夹中固定常用目录，访问会更快。\n', 'utf8');
    fs.writeFileSync(path.join(filesDir, 'documents', 'homelab-checklist.txt'), 'DockWer 家庭实验室检查清单\n============================\n[ ] 定期备份 compose 与 .env 文件\n[ ] 为关键容器配置健康检查\n[ ] 监控磁盘使用率并设置告警\n[ ] 及时更新镜像并清理悬空资源\n[ ] 为远程 Agent 使用强随机 Token\n', 'utf8');
    fs.writeFileSync(path.join(filesDir, 'configs', 'nginx', 'default.conf'), 'server {\n    listen 80;\n    server_name localhost;\n\n    location / {\n        proxy_pass http://127.0.0.1:9028;\n        proxy_set_header Host $host;\n        proxy_set_header X-Real-IP $remote_addr;\n    }\n}\n', 'utf8');
    fs.writeFileSync(path.join(filesDir, 'configs', 'app.env'), 'TZ=Asia/Shanghai\nDOCKWER_PORT=9028\nDATA_DIR=./data\nDEMO_MODE=true\n', 'utf8');
    fs.writeFileSync(path.join(filesDir, 'downloads', 'release-notes-1.0.md'), '# DockWer 1.0 发布说明\n\n- 全新 DockWer 品牌与灯塔 W 标志\n- 导航页、容器、Compose、Agent、文件与图标管理全模块\n- 内置本地演示运行时，无 Docker 环境也能完整体验\n- 支持真实 Docker CLI 适配开关（DOCKWER_REAL_DOCKER=1）\n', 'utf8');
    fs.writeFileSync(path.join(filesDir, 'scripts', 'backup.sh'), '#!/usr/bin/env bash\nset -euo pipefail\nBACKUP_DIR="${1:-./backups}"\nmkdir -p "$BACKUP_DIR"\ntar -czf "$BACKUP_DIR/dockwer-backup-$(date +%Y%m%d-%H%M%S).tar.gz" ./data\n', 'utf8');
    fs.writeFileSync(path.join(filesDir, 'README.txt'), 'DockWer 虚拟文件空间\n\n根目录映射到本应用的 data/files 目录，所有操作都会持久化保存。\n', 'utf8');
    const old = fileTimestamp(4, 2);
    fs.utimesSync(path.join(filesDir, 'documents', 'welcome.md'), old, old);
    fs.writeFileSync(marker, new Date().toISOString(), 'utf8');
  }
}

export function writeProjectFiles(dataDir, projects, filename = 'docker-compose.yml') {
  const composeDir = path.join(dataDir, 'compose');
  const filesComposeDir = path.join(dataDir, 'files', 'compose');
  for (const project of projects) {
    const dir = path.join(composeDir, project.name);
    ensureDir(dir);
    fs.writeFileSync(path.join(dir, filename), project.config || '', 'utf8');
    fs.writeFileSync(path.join(dir, '.env'), project.env_content || '', 'utf8');
    ensureDir(path.join(filesComposeDir, project.name));
    fs.writeFileSync(path.join(filesComposeDir, project.name, filename), project.config || '', 'utf8');
    fs.writeFileSync(path.join(filesComposeDir, project.name, '.env'), project.env_content || '', 'utf8');
  }
}

export function writeDefaultLogs(dataDir, logs) {
  const logDir = path.join(dataDir, 'logs');
  ensureDir(logDir);
  const file = path.join(logDir, 'dockwer.log');
  if (!fs.existsSync(file)) {
    const now = new Date();
    const base = now.getTime() - 20 * 60 * 1000;
    const stamp = (ms) => new Date(ms).toLocaleString('zh-CN', { hour12: false }).replaceAll('/', '-');
    const lines = [
      `${stamp(base)} [INFO] DockWer 1.0.0 启动，运行模式: demo`,
      `${stamp(base + 1500)} [INFO] 正在加载本地配置与演示数据...`,
      `${stamp(base + 3200)} [INFO] 已发现 15 个容器、6 个 Compose 项目、3 个 Agent 节点`,
      `${stamp(base + 5200)} [INFO] HTTP 服务监听 0.0.0.0:9028`,
      `${stamp(base + 6500)} [INFO] WebSocket 日志/终端与 SSE 任务通道已就绪`,
      `${stamp(base + 9000)} [INFO] 导航页数据同步完成`,
      `${stamp(base + 15000)} [INFO] 调度器: 更新检查任务已排队 (0 4 * * *)`,
      `${stamp(base + 24000)} [INFO] Agent 心跳: 香港 · 媒体节点 (12ms)`,
      `${stamp(base + 25000)} [INFO] Agent 心跳: 上海 · 家庭 NAS (8ms)`,
      `${stamp(base + 26000)} [WARN] Agent 离线: 东京 · 备份节点`,
    ];
    fs.writeFileSync(file, lines.join('\n') + '\n', 'utf8');
    if (!logs.length) logs.push(...lines);
  }
}
