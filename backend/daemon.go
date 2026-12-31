package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

var dockerDaemonJSON = "/etc/docker/daemon.json"

var reloadDockerDaemon = func() bool {
	if path, err := exec.LookPath("systemctl"); err == nil {
		if exec.Command(path, "reload", "docker").Run() == nil {
			return true
		}
	}
	if path, err := exec.LookPath("pkill"); err == nil {
		if exec.Command(path, "-HUP", "dockerd").Run() == nil {
			return true
		}
	}
	return false
}

func readDaemonConfig() (map[string]any, error) {
	cfg := map[string]any{}
	raw, err := os.ReadFile(dockerDaemonJSON)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return nil, err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return cfg, nil
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	return cfg, nil
}

func writeDaemonConfigAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".daemon.json.*.tmp")
	if err == nil {
		tmp := f.Name()
		_, werr := f.Write(data)
		cerr := f.Close()
		_ = os.Chmod(tmp, 0o644)
		if werr == nil && cerr == nil {
			if rerr := os.Rename(tmp, path); rerr == nil {
				return nil
			}
		}
		_ = os.Remove(tmp)
	}
	return os.WriteFile(path, data, 0o644)
}

func (a *App) handleDockerDaemonGet(w http.ResponseWriter, r *http.Request) {
	cfg, err := readDaemonConfig()
	if err != nil {
		writeFail(w, 500, "读取 Docker daemon 配置失败: "+err.Error())
		return
	}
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
	cfg, err := readDaemonConfig()
	if err != nil {
		writeFail(w, 400, "现有 Docker daemon.json 解析失败，已中止覆盖保存: "+err.Error())
		return
	}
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
	if err := writeDaemonConfigAtomic(dockerDaemonJSON, append(raw, '\n')); err != nil {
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
	} else if runtime.GOOS == "darwin" {
		msg = "配置已保存，Mac Docker Desktop 需要手动重启应用以生效"
		restartFailed = true
	} else {
		if !reloadDockerDaemon() {
			msg = "配置已保存，但未能自动重载 Docker 服务，请手动重载或重启 Docker"
			restartFailed = true
		}
	}
	writeJSON(w, 200, map[string]any{
		"data":    map[string]any{"is_macos": runtime.GOOS == "darwin", "is_in_container": inContainer, "restart_failed": restartFailed},
		"message": msg, "success": true,
	})
}

var _ = fmt.Sprintf
