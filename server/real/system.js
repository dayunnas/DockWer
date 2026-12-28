import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const readText = (file, fallback = '') => {
  try { return fs.readFileSync(file, 'utf8'); } catch { return fallback; }
};

/**
 * Real host/container statistics sourced from /proc and os.  The demo store
 * keeps synthetic numbers; this class never invents load, memory or traffic.
 */
export class RealSystemStats {
  constructor(probeDir) {
    this.probeDir = probeDir || '/';
    this.lastCpu = this.cpuSnapshot();
    this.lastNet = this.netSnapshot();
    this.startedAt = Date.now();
    this.totalRx = 0;
    this.totalTx = 0;
  }

  cpuSnapshot() {
    const line = readText('/proc/stat').split(/\r?\n/).find((l) => l.startsWith('cpu '));
    if (!line) return null;
    const v = line.trim().split(/\s+/).slice(1).map(Number);
    const idle = (v[3] || 0) + (v[4] || 0);
    const total = v.reduce((a, b) => a + (Number.isFinite(b) ? b : 0), 0);
    return { idle, total };
  }

  netSnapshot() {
    const out = { rx: 0, tx: 0, at: Date.now() };
    const text = readText('/proc/net/dev');
    for (const line of text.split(/\r?\n/).slice(2)) {
      const m = line.trim().match(/^([^:]+):\s*(.*)$/);
      if (!m) continue;
      const name = m[1].trim();
      if (name === 'lo') continue;
      const cols = m[2].trim().split(/\s+/).map(Number);
      out.rx += cols[0] || 0;
      out.tx += cols[8] || 0;
    }
    return out;
  }

  memInfo() {
    const out = {};
    for (const line of readText('/proc/meminfo').split(/\r?\n/)) {
      const m = line.match(/^([^:]+):\s+(\d+)/);
      if (m) out[m[1]] = Number(m[2]) * 1024;
    }
    return out;
  }

  countLines(file) {
    const lines = readText(file).split(/\r?\n/).filter(Boolean);
    return Math.max(0, lines.length - 1);
  }

  processCount() {
    try { return fs.readdirSync('/proc').filter((n) => /^\d+$/.test(n)).length; } catch { return 0; }
  }

  systemName() {
    const text = readText('/etc/os-release');
    const m = text.match(/^PRETTY_NAME="?([^"\n]+)"?/m);
    return m ? m[1] : `${os.type()} ${os.release()}`;
  }

  stats() {
    const cur = this.cpuSnapshot();
    let cpu = 0;
    if (cur && this.lastCpu) {
      const idle = cur.idle - this.lastCpu.idle;
      const total = cur.total - this.lastCpu.total;
      if (total > 0) cpu = Math.max(0, Math.min(100, (1 - idle / total) * 100));
    }
    this.lastCpu = cur || this.lastCpu;

    const mi = this.memInfo();
    const memTotal = mi.MemTotal || os.totalmem();
    const memAvail = mi.MemAvailable ?? os.freemem();
    const memUsed = Math.max(0, memTotal - memAvail);
    const swapTotal = mi.SwapTotal || 0;
    const swapUsed = Math.max(0, swapTotal - (mi.SwapFree || 0));

    let diskTotal = 0, diskUsed = 0;
    try {
      const st = fs.statfsSync(this.probeDir);
      diskTotal = Number(st.blocks) * Number(st.bsize);
      diskUsed = (Number(st.blocks) - Number(st.bavail)) * Number(st.bsize);
    } catch {}

    const now = Date.now();
    const net = this.netSnapshot();
    const elapsed = Math.max(0.001, (now - this.lastNet.at) / 1000);
    const rxDelta = Math.max(0, net.rx - this.lastNet.rx);
    const txDelta = Math.max(0, net.tx - this.lastNet.tx);
    this.totalRx += rxDelta;
    this.totalTx += txDelta;
    this.lastNet = net;

    const load = os.loadavg ? os.loadavg() : [0, 0, 0];
    return {
      cpu_percent: Math.round(cpu * 100) / 100,
      memory_used: memUsed,
      memory_total: memTotal,
      swap_used: swapUsed,
      swap_total: swapTotal,
      disk_used: diskUsed,
      disk_total: diskTotal,
      upload_speed: Math.round(txDelta / elapsed),
      download_speed: Math.round(rxDelta / elapsed),
      load_1: Math.round((load[0] || 0) * 100) / 100,
      load_5: Math.round((load[1] || 0) * 100) / 100,
      load_15: Math.round((load[2] || 0) * 100) / 100,
      tcp_conn_count: this.countLines('/proc/net/tcp') + this.countLines('/proc/net/tcp6'),
      udp_conn_count: this.countLines('/proc/net/udp') + this.countLines('/proc/net/udp6'),
      process_count: this.processCount(),
      load_average: (load[0] || 0).toFixed(2),
      system_name: this.systemName(),
      uptime_seconds: Math.floor(os.uptime() || 0),
      memory_percent: memTotal ? (memUsed / memTotal) * 100 : 0,
      disk_percent: diskTotal ? (diskUsed / diskTotal) * 100 : 0,
      swap_percent: swapTotal ? (swapUsed / swapTotal) * 100 : 0,
      total_upload: this.totalTx,
      total_download: this.totalRx,
    };
  }
}
