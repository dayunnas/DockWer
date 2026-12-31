package main

import (
	"context"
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
	"unicode/utf8"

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
	token := tokenFromRequest(r)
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

type utf8ChunkBuffer struct {
	carry []byte
}

func (u *utf8ChunkBuffer) push(chunk []byte) string {
	if len(chunk) == 0 {
		return ""
	}
	var buf []byte
	if len(u.carry) > 0 {
		buf = append(make([]byte, 0, len(u.carry)+len(chunk)), u.carry...)
		buf = append(buf, chunk...)
		u.carry = nil
	} else {
		buf = chunk
	}
	cut := len(buf)
	for back := 1; back <= utf8.UTFMax-1 && back <= len(buf); back++ {
		b := buf[len(buf)-back]
		if b < 0x80 {
			break
		}
		if (b & 0xC0) != 0x80 {
			if !utf8.FullRune(buf[len(buf)-back:]) {
				cut = len(buf) - back
			}
			break
		}
	}
	if cut < len(buf) {
		u.carry = append([]byte(nil), buf[cut:]...)
		buf = buf[:cut]
	}
	if len(buf) == 0 {
		return ""
	}
	return strings.ToValidUTF8(string(buf), "\uFFFD")
}

func (u *utf8ChunkBuffer) flush() string {
	if len(u.carry) == 0 {
		return ""
	}
	s := strings.ToValidUTF8(string(u.carry), "\uFFFD")
	u.carry = nil
	return s
}

func streamReaderToWS(rc io.Reader, ws *wsConn) error {
	buf := make([]byte, 8192)
	var decoder utf8ChunkBuffer
	for {
		n, err := rc.Read(buf)
		if n > 0 {
			if text := decoder.push(buf[:n]); text != "" {
				if e := ws.text(text); e != nil {
					return e
				}
			}
		}
		if err != nil {
			if rem := decoder.flush(); rem != "" {
				if e := ws.text(rem); e != nil {
					return e
				}
			}
			return err
		}
	}
}

func parseWSResize(msg map[string]any) (int, int) {
	h := int(numberValue(firstNonNil(msg["rows"], msg["height"], 24)))
	w := int(numberValue(firstNonNil(msg["cols"], msg["width"], 80)))
	if h <= 0 {
		h = 24
	}
	if w <= 0 {
		w = 80
	}
	return h, w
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
		err := streamReaderToWS(br, ws)
		if err != nil && err != io.EOF {
			_ = conn.Close()
		}
		if err != nil {
			_ = ws.text("\r\n[会话已结束]\r\n")
			_ = ws.c.Close()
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
				h, w := parseWSResize(msg)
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

func (a *App) pipeDockerCmdToWS(ctx context.Context, ws *wsConn, args []string, dir string, follow bool) {
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cctx, "docker", args...)
	if dir != "" {
		cmd.Dir = dir
	}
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
		_ = streamReaderToWS(rc, ws)
	}
	wg.Add(2)
	go pipe(out)
	go pipe(errp)
	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		wg.Wait()
		_ = cmd.Wait()
		_ = ws.text(`{"__dockwer_log":1,"type":"control","event":"eof"}`)
		if !follow {
			_ = ws.c.Close()
		}
	}()
	for {
		if _, _, err := ws.c.ReadMessage(); err != nil {
			cancel()
			<-waitDone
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
	a.pipeDockerCmdToWS(r.Context(), ws, args, "", follow)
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
	if service := strings.TrimSpace(r.URL.Query().Get("service")); service != "" {
		if strings.HasPrefix(service, "-") {
			_ = ws.text(`{"error":"无效的服务名称"}`)
			_ = ws.c.Close()
			return
		}
		args = append(args, service)
	}
	a.pipeDockerCmdToWS(r.Context(), ws, args, p.Dir, follow)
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
		if err := streamReaderToWS(sess, ws); err != nil {
			_ = ws.text(`{"__dockwer_log":1,"type":"control","event":"eof"}`)
			_ = ws.c.Close()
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
				h, w := parseWSResize(msg)
				_ = sess.Resize(h, w)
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
