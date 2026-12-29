//go:build linux

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func readSmall(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func tcpUDPCounts() (int, int) {
	count := func(path string) int {
		lines := strings.Split(strings.TrimSpace(readSmall(path)), "\n")
		if len(lines) <= 1 {
			return 0
		}
		return len(lines) - 1
	}
	return count("/proc/net/tcp") + count("/proc/net/tcp6"), count("/proc/net/udp") + count("/proc/net/udp6")
}

func processCount() int {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range ents {
		if e.IsDir() {
			if _, err := strconv.Atoi(e.Name()); err == nil {
				n++
			}
		}
	}
	return n
}

func systemName() string {
	text := readSmall("/etc/os-release")
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
		}
	}
	return runtime.GOOS
}

func (a *App) systemStats() map[string]any {
	a.sysMu.Lock()
	defer a.sysMu.Unlock()
	var total, idle uint64
	fields := strings.Fields(readSmall("/proc/stat"))
	if len(fields) > 4 {
		// Find the first line starting with cpu and parse its fields.
		for _, line := range strings.Split(readSmall("/proc/stat"), "\n") {
			f := strings.Fields(line)
			if len(f) >= 5 && f[0] == "cpu" {
				var vals []uint64
				for _, s := range f[1:] {
					v, _ := strconv.ParseUint(s, 10, 64)
					vals = append(vals, v)
				}
				for _, v := range vals {
					total += v
				}
				if len(vals) > 4 {
					idle = vals[3] + vals[4]
				}
				break
			}
		}
	}
	cpu := 0.0
	if a.lastCPUTotal > 0 && total > a.lastCPUTotal {
		dt := float64(total - a.lastCPUTotal)
		di := float64(idle - a.lastCPUIdle)
		if dt > 0 {
			cpu = (1 - di/dt) * 100
		}
	}
	a.lastCPUTotal, a.lastCPUIdle = total, idle

	mem := map[string]uint64{}
	for _, line := range strings.Split(readSmall("/proc/meminfo"), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 {
			v, _ := strconv.ParseUint(f[1], 10, 64)
			mem[strings.TrimSuffix(f[0], ":")] = v * 1024
		}
	}
	memTotal := mem["MemTotal"]
	memAvail := mem["MemAvailable"]
	if memAvail == 0 {
		memAvail = mem["MemFree"] + mem["Buffers"] + mem["Cached"]
	}
	memUsed := uint64(0)
	if memTotal > memAvail {
		memUsed = memTotal - memAvail
	}
	swapTotal := mem["SwapTotal"]
	swapUsed := uint64(0)
	if swapTotal > mem["SwapFree"] {
		swapUsed = swapTotal - mem["SwapFree"]
	}
	var diskTotal, diskUsed uint64
	var st syscall.Statfs_t
	if syscall.Statfs(a.fileRoot(), &st) == nil {
		diskTotal = st.Blocks * uint64(st.Bsize)
		diskUsed = (st.Blocks - st.Bavail) * uint64(st.Bsize)
	}
	var rx, tx uint64
	for i, line := range strings.Split(readSmall("/proc/net/dev"), "\n") {
		if i < 2 {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "lo" {
			continue
		}
		f := strings.Fields(parts[1])
		if len(f) >= 9 {
			v, _ := strconv.ParseUint(f[0], 10, 64)
			rx += v
			v2, _ := strconv.ParseUint(f[8], 10, 64)
			tx += v2
		}
	}
	now := time.Now()
	var upSpeed, downSpeed uint64
	if !a.lastNetAt.IsZero() && rx >= a.lastNetRx && tx >= a.lastNetTx {
		elapsed := now.Sub(a.lastNetAt).Seconds()
		if elapsed > 0.001 {
			upSpeed = uint64(float64(tx-a.lastNetTx) / elapsed)
			downSpeed = uint64(float64(rx-a.lastNetRx) / elapsed)
		}
		a.totalRx += rx - a.lastNetRx
		a.totalTx += tx - a.lastNetTx
	}
	a.lastNetRx, a.lastNetTx, a.lastNetAt = rx, tx, now
	load := []float64{0, 0, 0}
	lf := strings.Fields(readSmall("/proc/loadavg"))
	for i := 0; i < 3 && i < len(lf); i++ {
		load[i], _ = strconv.ParseFloat(lf[i], 64)
	}
	uptime := 0.0
	uf := strings.Fields(readSmall("/proc/uptime"))
	if len(uf) > 0 {
		uptime, _ = strconv.ParseFloat(uf[0], 64)
	}
	tcp, udp := tcpUDPCounts()
	pct := func(part, whole uint64) float64 {
		if whole == 0 {
			return 0
		}
		return float64(part) / float64(whole) * 100
	}
	return map[string]any{
		"cpu_percent": cpu, "memory_used": memUsed, "memory_total": memTotal,
		"swap_used": swapUsed, "swap_total": swapTotal, "disk_used": diskUsed, "disk_total": diskTotal,
		"upload_speed": upSpeed, "download_speed": downSpeed,
		"load_1": load[0], "load_5": load[1], "load_15": load[2],
		"tcp_conn_count": tcp, "udp_conn_count": udp, "process_count": processCount(),
		"load_average": strconv.FormatFloat(load[0], 'f', 2, 64), "system_name": systemName(),
		"uptime_seconds": int(uptime), "memory_percent": pct(memUsed, memTotal),
		"disk_percent": pct(diskUsed, diskTotal), "swap_percent": pct(swapUsed, swapTotal),
		"total_upload": a.totalTx, "total_download": a.totalRx,
	}
}

var _ = filepath.Join
