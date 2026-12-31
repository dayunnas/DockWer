package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

type TaskEvent struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

type Task struct {
	ID          string
	Type        string
	Status      string
	IsDone      bool
	Progress    int
	Percentage  int
	Message     string
	Error       *string
	LogsCount   int
	CreatedAt   string
	StartedAt   *string
	CompletedAt *string
	Logs        []string
	Meta        map[string]any
	subs        map[chan TaskEvent]struct{}
}

type TaskManager struct {
	mu    sync.Mutex
	tasks map[string]*Task
}

func NewTaskManager() *TaskManager {
	return &TaskManager{tasks: map[string]*Task{}}
}

func nowISO() string { return time.Now().Format(time.RFC3339Nano) }

func (tm *TaskManager) Create(typ string, meta map[string]any) *Task {
	id := randomUUID()
	msg := "任务已创建"
	if meta != nil {
		if s, ok := meta["message"].(string); ok && s != "" {
			msg = s
		}
	}
	t := &Task{
		ID: id, Type: typ, Status: "running", Message: msg,
		CreatedAt: nowISO(), Meta: meta, subs: map[chan TaskEvent]struct{}{},
	}
	tm.mu.Lock()
	tm.tasks[id] = t
	tm.mu.Unlock()
	return t
}

func (tm *TaskManager) Get(id string) *Task {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.tasks[id]
}

func (t *Task) publicLocked() map[string]any {
	var started, completed any
	if t.StartedAt != nil {
		started = *t.StartedAt
	}
	if t.CompletedAt != nil {
		completed = *t.CompletedAt
	}
	var errVal any
	if t.Error != nil {
		errVal = *t.Error
	}
	return map[string]any{
		"id": t.ID, "type": t.Type, "status": t.Status, "is_done": t.IsDone,
		"progress": t.Progress, "percentage": t.Percentage, "message": t.Message,
		"error": errVal, "logs_count": t.LogsCount,
		"created_at": t.CreatedAt, "started_at": started, "completed_at": completed,
	}
}

func (tm *TaskManager) Public(id string) (map[string]any, bool) {
	tm.mu.Lock()
	t := tm.tasks[id]
	if t == nil {
		tm.mu.Unlock()
		return nil, false
	}
	pub := t.publicLocked()
	tm.mu.Unlock()
	return pub, true
}

func (tm *TaskManager) emitLocked(t *Task, ev TaskEvent) {
	for ch := range t.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (tm *TaskManager) Start(id string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if t := tm.tasks[id]; t != nil && t.StartedAt == nil {
		now := nowISO()
		t.StartedAt = &now
	}
}

func (tm *TaskManager) Log(id, chunk string) {
	chunk = ansiRe.ReplaceAllString(chunk, "")
	chunk = strings.ReplaceAll(chunk, "\r\n", "\n")
	lines := strings.FieldsFunc(chunk, func(r rune) bool { return r == '\n' || r == '\r' })
	tm.mu.Lock()
	defer tm.mu.Unlock()
	t := tm.tasks[id]
	if t == nil {
		return
	}
	for _, raw := range lines {
		line := strings.TrimRight(raw, " \t")
		if strings.TrimSpace(line) == "" {
			continue
		}
		t.Logs = append(t.Logs, line)
		if len(t.Logs) > 4000 {
			t.Logs = t.Logs[len(t.Logs)-4000:]
		}
		t.LogsCount++
		tm.emitLocked(t, TaskEvent{Type: "log", Data: line})
	}
}

func (tm *TaskManager) Progress(id string, progress int, message string) {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	tm.mu.Lock()
	defer tm.mu.Unlock()
	t := tm.tasks[id]
	if t == nil || t.IsDone {
		return
	}
	t.Progress = progress
	t.Percentage = progress
	if message != "" {
		t.Message = message
	}
	tm.emitLocked(t, TaskEvent{Type: "progress", Data: map[string]any{
		"message": t.Message, "progress": t.Progress, "percentage": t.Percentage, "text": t.Message,
	}})
}

func (tm *TaskManager) Finish(id, status string, err error, message string) {
	tm.mu.Lock()
	t := tm.tasks[id]
	if t == nil || t.IsDone {
		tm.mu.Unlock()
		return
	}
	completed := status == "completed"
	if completed {
		t.Status = "completed"
		t.Progress = 100
		t.Percentage = 100
		t.Error = nil
	} else {
		t.Status = "failed"
		t.Error = nil
		if err != nil {
			s := err.Error()
			t.Error = &s
		}
	}
	t.IsDone = true
	now := nowISO()
	t.CompletedAt = &now
	if t.StartedAt == nil {
		started := t.CreatedAt
		t.StartedAt = &started
	}
	if message != "" {
		t.Message = message
	} else if completed {
		t.Message = "任务完成"
	} else if t.Error != nil {
		t.Message = *t.Error
	} else {
		t.Message = "任务失败"
	}
	if !completed && t.Error != nil {
		line := "[ERROR] " + *t.Error
		t.Logs = append(t.Logs, line)
		t.LogsCount++
		tm.emitLocked(t, TaskEvent{Type: "log", Data: line})
	}
	tm.emitLocked(t, TaskEvent{Type: "done", Data: t.publicLocked()})
	subs := t.subs
	t.subs = map[chan TaskEvent]struct{}{}
	for ch := range subs {
		close(ch)
	}
	tm.mu.Unlock()
	go func() {
		time.Sleep(60 * time.Minute)
		tm.mu.Lock()
		if old := tm.tasks[id]; old != nil && old.IsDone {
			delete(tm.tasks, id)
		}
		tm.mu.Unlock()
	}()
}

func (tm *TaskManager) StreamSSE(w http.ResponseWriter, r *http.Request, id string) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	_, _ = io.WriteString(w, "retry: 3000\n\n")
	if flusher != nil {
		flusher.Flush()
	}
	tm.mu.Lock()
	t := tm.tasks[id]
	if t == nil {
		tm.mu.Unlock()
		_, _ = io.WriteString(w, "data: {\"type\":\"error\",\"data\":{\"message\":\"任务不存在或已过期\"}}\n\n")
		return
	}
	logs := append([]string(nil), t.Logs...)
	progress := map[string]any{"message": t.Message, "progress": t.Progress, "percentage": t.Percentage, "text": t.Message}
	done := t.IsDone
	pub := t.publicLocked()
	var ch chan TaskEvent
	if !done {
		ch = make(chan TaskEvent, 1024)
		t.subs[ch] = struct{}{}
	}
	tm.mu.Unlock()

	send := func(ev TaskEvent) {
		b, _ := json.Marshal(map[string]any{"type": ev.Type, "data": ev.Data})
		_, _ = fmt.Fprintf(w, "event:message\ndata:%s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	for _, line := range logs {
		send(TaskEvent{Type: "log", Data: line})
	}
	if !done {
		send(TaskEvent{Type: "progress", Data: progress})
	}
	if done {
		send(TaskEvent{Type: "done", Data: pub})
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			tm.mu.Lock()
			if cur := tm.tasks[id]; cur != nil {
				delete(cur.subs, ch)
			}
			tm.mu.Unlock()
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			send(ev)
			if ev.Type == "done" {
				return
			}
		case <-ticker.C:
			_, _ = io.WriteString(w, ": keep-alive\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

type SpawnResult struct {
	Code int
	Err  error
}

func (tm *TaskManager) Spawn(id, command string, args []string, cwd string, env []string, onOutput func(string), onLine func(string)) SpawnResult {
	return tm.SpawnContext(context.Background(), id, command, args, cwd, env, onOutput, onLine)
}

func splitCRorLF(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			return i + 2, data[0:i], nil
		}
		return i + 1, data[0:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func (tm *TaskManager) SpawnContext(ctx context.Context, id, command string, args []string, cwd string, env []string, onOutput func(string), onLine func(string)) SpawnResult {
	tm.Start(id)
	tm.Progress(id, 5, "正在执行...")
	cmd := exec.CommandContext(ctx, command, args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = append(cmd.Environ(), env...)
	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		return SpawnResult{Code: -1, Err: err}
	}
	errPipe, err := cmd.StderrPipe()
	if err != nil {
		return SpawnResult{Code: -1, Err: err}
	}
	if err := cmd.Start(); err != nil {
		return SpawnResult{Code: -1, Err: err}
	}
	var wg sync.WaitGroup
	readPipe := func(rc io.Reader, stream string) {
		defer wg.Done()
		sc := bufio.NewScanner(rc)
		sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
		sc.Split(splitCRorLF)
		for sc.Scan() {
			line := sc.Text()
			tm.Log(id, line+"\n")
			if onOutput != nil {
				onOutput(line + "\n")
			}
			if onLine != nil {
				onLine(strings.TrimSpace(line))
			}
		}
	}
	wg.Add(2)
	go readPipe(outPipe, "stdout")
	go readPipe(errPipe, "stderr")
	wg.Wait()
	err = cmd.Wait()
	if err == nil {
		return SpawnResult{Code: 0}
	}
	code := -1
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	}
	return SpawnResult{Code: code, Err: err}
}
