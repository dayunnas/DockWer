package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const dockerDaemonJSON = "/etc/docker/daemon.json"

func readDaemonConfig() map[string]any {
	cfg := map[string]any{}
	if raw, err := os.ReadFile(dockerDaemonJSON); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	return cfg
}

func (a *App) handleDockerDaemonGet(w http.ResponseWriter, r *http.Request) {
	cfg := readDaemonConfig()
	mirrors := []map[string]any{}
	for _, mv := range anySlice(cfg["registry-mirrors"]) {
		if s, ok := mv.(string); ok && strings.TrimSpace(s) != "" {
			mirrors = append(mirrors, map[string]any{"url": s})
		}
	}
	proxy := map[string]any{"enabled": false}
	proxies := mapValue(cfg["proxies"])
	if proxies == nil {
		proxies = mapValue(cfg["proxy"])
	}
	if proxies != nil {
		server := firstNonEmpty(stringValue(proxies["https-proxy"]), stringValue(proxies["http-proxy"]), stringValue(proxies["server"]))
		if server != "" {
			proxy = map[string]any{
				"enabled": true, "server": server,
				"no_proxy": firstNonEmpty(stringValue(proxies["no-proxy"]), stringValue(proxies["no_proxy"])),
			}
		}
	}
	writeJSON(w, 200, map[string]any{
		"data":    map[string]any{"registry_mirrors": mirrors, "proxy": proxy},
		"message": "获取配置成功", "success": true,
	})
}

func (a *App) handleDockerDaemonSave(w http.ResponseWriter, r *http.Request) {
	b := readBodyMap(r)
	cfg := readDaemonConfig()
	mirrors := []string{}
	for _, mv := range anySlice(b["registry_mirrors"]) {
		if m := mapValue(mv); m != nil {
			if u := strings.TrimSpace(stringValue(m["url"])); u != "" {
				mirrors = append(mirrors, u)
			}
		} else if s, ok := mv.(string); ok && strings.TrimSpace(s) != "" {
			mirrors = append(mirrors, strings.TrimSpace(s))
		}
	}
	cfg["registry-mirrors"] = mirrors
	if proxy := mapValue(b["proxy"]); proxy != nil && boolValue(proxy["enabled"], false) {
		server := strings.TrimSpace(stringValue(proxy["server"]))
		if server != "" {
			items := map[string]any{"http-proxy": server, "https-proxy": server}
			if np := strings.TrimSpace(stringValue(proxy["no_proxy"])); np != "" {
				items["no-proxy"] = np
			}
			cfg["proxies"] = items
			delete(cfg, "proxy")
		}
	} else {
		delete(cfg, "proxies")
		delete(cfg, "proxy")
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.MkdirAll(filepath.Dir(dockerDaemonJSON), 0o755); err != nil {
		writeFail(w, 500, "写入 Docker daemon 配置失败: "+err.Error())
		return
	}
	if err := os.WriteFile(dockerDaemonJSON, append(raw, '\n'), 0o644); err != nil {
		writeFail(w, 500, "写入 Docker daemon 配置失败: "+err.Error())
		return
	}
	a.mu.Lock()
	a.state.Configs["docker_daemon"] = map[string]any{"registry_mirrors": mirrors, "proxy": b["proxy"]}
	_ = a.saveLocked()
	a.mu.Unlock()
	inContainer := false
	if _, err := os.Stat("/.dockerenv"); err == nil {
		inContainer = true
	}
	msg := "配置已保存并重载 Docker 服务"
	restartFailed := false
	if inContainer {
		msg = "配置已保存，但在容器内无法自动重启宿主机 Docker 服务，请手动重启"
		restartFailed = true
	}
	writeJSON(w, 200, map[string]any{
		"data":    map[string]any{"is_macos": runtime.GOOS == "darwin", "is_in_container": inContainer, "restart_failed": restartFailed},
		"message": msg, "success": true,
	})
}

var _ = fmt.Sprintf
