package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type wsConn struct {
	c  *websocket.Conn
	mu sync.Mutex
}

func (w *wsConn) text(s string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.c.WriteMessage(websocket.TextMessage, []byte(s))
}

var upgrader = websocket.Upgrader{
	ReadBufferSize: 4096, WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool { return true },
}

func (a *App) handleWS(w http.ResponseWriter, r *http.Request) {
	if !websocket.IsWebSocketUpgrade(r) {
		http.NotFound(w, r)
		return
	}
	token := r.URL.Query().Get("token")
	if !a.isValidToken(token) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	c, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws := &wsConn{c: c}
	path := r.URL.Path
	if strings.HasPrefix(path, "/api/v1/agents/") {
		a.wsAgentProxy(ws, r, path)
		return
	}
	if strings.HasPrefix(path, "/api/v1/containers/ws/exec/") {
		a.wsContainerExec(ws, r, strings.TrimPrefix(path, "/api/v1/containers/ws/exec/"))
		return
	}
	if strings.HasPrefix(path, "/api/v1/containers/ws/logs/") {
		a.wsContainerLogs(ws, r, strings.TrimPrefix(path, "/api/v1/containers/ws/logs/"))
		return
	}
	if strings.HasPrefix(path, "/api/v1/compose/ws/logs/") {
		a.wsComposeLogs(ws, r, strings.TrimPrefix(path, "/api/v1/compose/ws/logs/"))
		return
	}
	if path == "/api/v1/ssh/terminal" {
		a.wsSSHTerminal(ws, r)
		return
	}
	_ = ws.text(`{"error":"未知的 WebSocket 端点"}`)
	_ = c.Close()
}

func wsShell(ws *wsConn, r *http.Request) []string {
	shell := firstNonEmpty(r.URL.Query().Get("command"), r.URL.Query().Get("shell"), "/bin/sh")
	cmd := tokenizeShell(shell)
	if len(cmd) == 0 {
		cmd = []string{"/bin/sh"}
	}
	return cmd
}

func (a *App) wsContainerExec(ws *wsConn, r *http.Request, rawID string) {
	id, err := url.PathUnescape(rawID)
	if err != nil {
		id = rawID
	}
	fullID, inspect, err := a.resolveContainer(r.Context(), id)
	if err != nil {
		_ = ws.text("\r\n[错误] 容器不存在\r\n")
		_ = ws.c.Close()
		return
	}
	if !inspectRunning(inspect) {
		_ = ws.text("\r\n[错误] 容器未运行，无法连接终端\r\n")
		_ = ws.c.Close()
		return
	}
	execID, err := a.docker.ExecCreate(r.Context(), fullID, wsShell(ws, r))
	if err != nil {
		_ = ws.text("\r\n[错误] " + err.Error() + "\r\n")
		_ = ws.c.Close()
		return
	}
	conn, br, err := a.docker.ExecAttach(r.Context(), execID)
	if err != nil {
		_ = ws.text("\r\n[错误] " + err.Error() + "\r\n")
		_ = ws.c.Close()
		return
	}
	defer conn.Close()
	_ = a.docker.ExecResize(r.Context(), execID, 30, 120)
	go func() {
		buf := make([]byte, 8192)
		for {
			n, err := br.Read(buf)
			if n > 0 {
				if e := ws.text(string(buf[:n])); e != nil {
					_ = conn.Close()
					return
				}
			}
			if err != nil {
				_ = ws.text("\r\n[会话已结束]\r\n")
				_ = ws.c.Close()
				return
			}
		}
	}()
	for {
		_, data, err := ws.c.ReadMessage()
		if err != nil {
			_ = conn.Close()
			return
		}
		text := string(data)
		if strings.HasPrefix(strings.TrimSpace(text), "{") {
			var msg map[string]any
			if json.Unmarshal([]byte(text), &msg) == nil && stringValue(msg["type"]) == "resize" {
				h := int(numberValue(firstNonNil(msg["rows"], msg["height"], 24)))
				w := int(numberValue(firstNonNil(msg["cols"], msg["width"], 80)))
				if h <= 0 {
					h = 24
				}
				if w <= 0 {
					w = 80
				}
				_ = a.docker.ExecResize(r.Context(), execID, h, w)
				continue
			}
		}
		if _, err := conn.Write([]byte(text)); err != nil {
			_ = conn.Close()
			return
		}
	}
}

func (a *App) pipeCmdToWS(ws *wsConn, cmd *exec.Cmd, follow bool) {
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = ws.text("\r\n[错误] " + err.Error() + "\r\n")
		_ = ws.c.Close()
		return
	}
	errp, err := cmd.StderrPipe()
	if err != nil {
		_ = ws.text("\r\n[错误] " + err.Error() + "\r\n")
		_ = ws.c.Close()
		return
	}
	if err := cmd.Start(); err != nil {
		_ = ws.text("\r\n[错误] " + err.Error() + "\r\n")
		_ = ws.c.Close()
		return
	}
	var wg sync.WaitGroup
	pipe := func(rc io.Reader) {
		defer wg.Done()
		buf := make([]byte, 8192)
		for {
			n, err := rc.Read(buf)
			if n > 0 {
				if e := ws.text(string(buf[:n])); e != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
	wg.Add(2)
	go pipe(out)
	go pipe(errp)
	go func() {
		wg.Wait()
		_ = cmd.Wait()
		_ = ws.text(`{"__dockwer_log":1,"type":"control","event":"eof"}`)
		if !follow {
			_ = ws.c.Close()
		}
	}()
	for {
		if _, _, err := ws.c.ReadMessage(); err != nil {
			_ = cmd.Process.Kill()
			return
		}
	}
}

func (a *App) wsContainerLogs(ws *wsConn, r *http.Request, rawID string) {
	id, _ := url.PathUnescape(rawID)
	_, _, err := a.resolveContainer(r.Context(), id)
	if err != nil {
		_ = ws.text(`{"error":"容器不存在"}`)
		_ = ws.c.Close()
		return
	}
	tail := r.URL.Query().Get("tail")
	if tail == "" {
		tail = "100"
	}
	if n, e := strconv.Atoi(tail); e != nil || n < 1 {
		tail = "100"
	}
	follow := r.URL.Query().Get("follow") != "false"
	args := []string{"logs", "--tail", tail}
	if r.URL.Query().Get("timestamps") == "true" {
		args = append(args, "--timestamps")
	}
	if follow {
		args = append(args, "--follow")
	}
	args = append(args, id)
	cmd := exec.Command("docker", args...)
	a.pipeCmdToWS(ws, cmd, follow)
}

func (a *App) wsComposeLogs(ws *wsConn, r *http.Request, rawName string) {
	name, _ := url.PathUnescape(rawName)
	p, err := a.findComposeProject(name)
	if err != nil {
		_ = ws.text(`{"error":"项目不存在"}`)
		_ = ws.c.Close()
		return
	}
	tail := r.URL.Query().Get("tail")
	if tail == "" {
		tail = "150"
	}
	if n, e := strconv.Atoi(tail); e != nil || n < 1 {
		tail = "150"
	}
	follow := r.URL.Query().Get("follow") != "false"
	args := []string{"compose", "-p", slugProjectName(p.Name), "--project-directory", a.composeProjectDirArg(p), "-f", p.File, "logs", "--tail", tail}
	if r.URL.Query().Get("timestamps") == "true" {
		args = append(args, "--timestamps")
	}
	if follow {
		args = append(args, "--follow")
	}
	if service := r.URL.Query().Get("service"); service != "" {
		args = append(args, service)
	}
	cmd := exec.Command("docker", args...)
	cmd.Dir = p.Dir
	a.pipeCmdToWS(ws, cmd, follow)
}

func (a *App) wsSSHTerminal(ws *wsConn, r *http.Request) {
	cmdArgs := wsShell(ws, r)
	if _, err := os.Stat(cmdArgs[0]); err != nil {
		if _, shErr := os.Stat("/bin/sh"); shErr == nil {
			cmdArgs = []string{"/bin/sh"}
		}
	}
	base := cmdArgs[0]
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	switch base {
	case "bash", "sh", "zsh", "dash", "ash", "ksh", "fish":
		if len(cmdArgs) == 1 {
			cmdArgs = append(cmdArgs, "-i")
		}
	}
	sess, err := startShellSession(cmdArgs, a.stackRoot)
	if err != nil {
		_ = ws.text("\r\n[错误] 无法启动终端: " + err.Error() + "\r\n")
		_ = ws.c.Close()
		return
	}
	defer sess.Close()
	go func() {
		buf := make([]byte, 8192)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				if e := ws.text(string(buf[:n])); e != nil {
					return
				}
			}
			if err != nil {
				_ = ws.text(`{"__dockwer_log":1,"type":"control","event":"eof"}`)
				_ = ws.c.Close()
				return
			}
		}
	}()
	for {
		_, data, err := ws.c.ReadMessage()
		if err != nil {
			return
		}
		text := string(data)
		if strings.HasPrefix(strings.TrimSpace(text), "{") {
			var msg map[string]any
			if json.Unmarshal([]byte(text), &msg) == nil && stringValue(msg["type"]) == "resize" {
				_ = sess.Resize(int(numberValue(msg["rows"])), int(numberValue(msg["cols"])))
				continue
			}
		}
		_, _ = sess.Write([]byte(text))
	}
}

func (a *App) wsAgentProxy(ws *wsConn, r *http.Request, path string) {
	rest := strings.TrimPrefix(path, "/api/v1/agents/")
	slash := strings.Index(rest, "/")
	if slash <= 0 {
		_ = ws.text(`{"error":"未知的 WebSocket 端点"}`)
		_ = ws.c.Close()
		return
	}
	id, suffix := rest[:slash], rest[slash:]
	a.mu.RLock()
	ag := a.getAgent(id)
	var copyAg *Agent
	if ag != nil {
		cp := *ag
		copyAg = &cp
	}
	a.mu.RUnlock()
	if copyAg == nil || !copyAg.Enabled {
		_ = ws.text("\r\n[错误] Agent 不存在或已禁用\r\n")
		_ = ws.c.Close()
		return
	}
	q := r.URL.Query()
	q.Set("token", copyAg.Token)
	remote := strings.TrimRight(copyAg.RemoteAddress, "/")
	remote = strings.Replace(remote, "https://", "wss://", 1)
	remote = strings.Replace(remote, "http://", "ws://", 1)
	target := fmt.Sprintf("%s/api/v1%s?%s", remote, suffix, q.Encode())
	dialer := websocket.Dialer{HandshakeTimeout: 8 * time.Second}
	up, _, err := dialer.Dial(target, nil)
	if err != nil {
		_ = ws.text("\r\n[错误] Agent WebSocket 连接失败: " + err.Error() + "\r\n")
		_ = ws.c.Close()
		return
	}
	defer up.Close()
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			mt, data, err := up.ReadMessage()
			if err != nil {
				return
			}
			ws.mu.Lock()
			e := ws.c.WriteMessage(mt, data)
			ws.mu.Unlock()
			if e != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			mt, data, err := ws.c.ReadMessage()
			if err != nil {
				return
			}
			if err := up.WriteMessage(mt, data); err != nil {
				return
			}
		}
	}()
	<-done
	_ = ws.c.Close()
}
