//go:build !linux

package main

import (
	"os"
	"runtime"
	"time"
)

func (a *App) systemStats() map[string]any {
	host, _ := os.Hostname()
	return map[string]any{
		"cpu_percent": 0, "memory_used": 0, "memory_total": 0, "swap_used": 0, "swap_total": 0,
		"disk_used": 0, "disk_total": 0, "upload_speed": 0, "download_speed": 0,
		"load_1": 0, "load_5": 0, "load_15": 0, "tcp_conn_count": 0, "udp_conn_count": 0,
		"process_count": 1, "load_average": "0.00", "system_name": runtime.GOOS + " " + host,
		"uptime_seconds": int(time.Since(startedAt).Seconds()), "memory_percent": 0, "disk_percent": 0,
		"swap_percent": 0, "total_upload": 0, "total_download": 0,
	}
}

var startedAt = time.Now()
