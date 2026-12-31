package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

var sharedAgentTransport = &http.Transport{
	MaxIdleConns:        64,
	MaxIdleConnsPerHost: 16,
	IdleConnTimeout:     90 * time.Second,
}

var sharedAgentClient = &http.Client{Transport: sharedAgentTransport}

func (a *App) remoteAgentRequest(ctx context.Context, agent *Agent, method, path string, body []byte, timeout time.Duration) (int, []byte, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	base := strings.TrimRight(agent.RemoteAddress, "/")
	if !strings.HasPrefix(path, "/api/") {
		path = "/api/v1" + path
	}
	var rdr io.Reader
	if body != nil {
		rdr = strings.NewReader(string(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+agent.Token)
	req.Header.Set("X-API-Token", agent.Token)
	resp, err := sharedAgentClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	return resp.StatusCode, raw, nil
}

type agentProbeResult struct {
	Online        bool
	Authenticated bool
	Stats         map[string]any
	Error         string
}

func (a *App) probeAgent(agent *Agent, timeout time.Duration) agentProbeResult {
	if !agent.Enabled {
		return agentProbeResult{Error: "节点已禁用"}
	}
	status, raw, err := a.remoteAgentRequest(context.Background(), agent, "GET", "/system/stats", nil, timeout)
	if err != nil {
		return agentProbeResult{Error: err.Error()}
	}
	if status == 401 || status == 403 {
		return agentProbeResult{Online: true, Error: "Token 认证失败"}
	}
	var j map[string]any
	_ = json.Unmarshal(raw, &j)
	if status == 200 && j != nil && j["success"] != false {
		if data := mapValue(j["data"]); data != nil {
			return agentProbeResult{Online: true, Authenticated: true, Stats: data}
		}
	}
	msg := stringValue(j["message"])
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", status)
	}
	return agentProbeResult{Online: status > 0, Error: msg}
}

func trafficFromStats(stats map[string]any) map[string]any {
	if stats == nil {
		return map[string]any{"upload_bytes": 0, "download_bytes": 0, "upload_gb": 0.0, "download_gb": 0.0, "upload_speed": 0, "download_speed": 0, "total_upload": 0, "total_download": 0}
	}
	up := numberValue(stats["total_upload"])
	down := numberValue(stats["total_download"])
	return map[string]any{
		"upload_bytes": up, "download_bytes": down,
		"upload_gb": up / (1024 * 1024 * 1024), "download_gb": down / (1024 * 1024 * 1024),
		"upload_speed": stats["upload_speed"], "download_speed": stats["download_speed"],
		"total_upload": up, "total_download": down,
	}
}

func agentToMap(ag Agent, online bool, traffic map[string]any, lastErr string) map[string]any {
	return map[string]any{
		"id": ag.ID, "name": ag.Name, "remote_address": ag.RemoteAddress, "homepage": ag.Homepage,
		"token": ag.Token, "enabled": ag.Enabled, "type": ag.Type, "order": ag.Order, "meta": ag.Meta,
		"transport": "http", "online": online, "traffic": traffic, "last_error": lastErr,
	}
}

func normalizeAgentMeta(meta any) string {
	if meta == nil || meta == "" {
		return ""
	}
	switch v := meta.(type) {
	case string:
		var tmp any
		if json.Unmarshal([]byte(v), &tmp) == nil {
			b, _ := json.Marshal(tmp)
			return string(b)
		}
		return ""
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

// startAgentNodeUpdateTask updates the DockWer software running on a remote
// binary node. The remote node downloads the latest release, swaps its binary
// and static assets, then restarts its systemd service. The task polls the
// remote version until the node comes back with the new version.
func (a *App) startAgentNodeUpdateTask(agent *Agent) (*Task, error) {
	if agent == nil {
		return nil, &HTTPError{Status: 404, Message: "Agent 不存在"}
	}
	if !agent.Enabled {
		return nil, &HTTPError{Status: 503, Message: "Agent 已禁用，无法更新"}
	}
	task := a.tasks.Create("agent_node_update", map[string]any{"agent_id": agent.ID, "agent_name": agent.Name})
	agCopy := *agent
	go func() {
		defer func() {
			if r := recover(); r != nil {
				a.tasks.Finish(task.ID, "failed", fmt.Errorf("panic: %v", r), "")
			}
		}()
		a.tasks.Log(task.ID, fmt.Sprintf("开始更新 Agent %s 的 DockWer 节点...", agCopy.Name))
		a.log("INFO", fmt.Sprintf("开始更新 Agent 节点 %s (%s)", agCopy.Name, agCopy.RemoteAddress))
		oldVersion := ""
		vctx, vcancel := context.WithTimeout(context.Background(), 15*time.Second)
		vstatus, vraw, verr := a.remoteAgentRequest(vctx, &agCopy, "GET", "/system/app_version", nil, 15*time.Second)
		vcancel()
		if verr == nil && vstatus == 200 {
			var s string
			if json.Unmarshal(vraw, &s) == nil {
				oldVersion = s
			} else {
				oldVersion = strings.Trim(strings.TrimSpace(string(vraw)), `"`)
			}
			a.tasks.Log(task.ID, "远端当前版本: "+oldVersion)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		status, raw, err := a.remoteAgentRequest(ctx, &agCopy, "POST", "/system/self-update", []byte("{}"), 3*time.Minute)
		if err != nil {
			a.tasks.Finish(task.ID, "failed", fmt.Errorf("无法连接 Agent: %w", err), "")
			return
		}
		var j map[string]any
		_ = json.Unmarshal(raw, &j)
		if status == 404 {
			a.log("WARN", fmt.Sprintf("Agent 节点 %s 更新失败: 远端版本过旧，不支持自动更新", agCopy.Name))
			a.tasks.Finish(task.ID, "failed", errors.New("远端节点版本过旧，不支持自动更新；请先在节点执行一次 install-dockwer-node.sh 升级到 v1.7.2 或更高版本"), "")
			return
		}
		if status < 200 || status >= 300 || (j != nil && j["success"] == false) {
			msg := firstNonEmpty(stringValue(j["message"]), fmt.Sprintf("Agent 返回 HTTP %d", status))
			a.log("WARN", fmt.Sprintf("Agent 节点 %s 更新失败: %s", agCopy.Name, msg))
			a.tasks.Finish(task.ID, "failed", fmt.Errorf("%s", msg), "")
			return
		}
		a.tasks.Log(task.ID, "更新文件已写入，等待节点服务重启...")
		time.Sleep(4 * time.Second)
		deadline := time.Now().Add(2 * time.Minute)
		newVersion := ""
		for time.Now().Before(deadline) {
			pctx, pcancel := context.WithTimeout(context.Background(), 5*time.Second)
			pstatus, praw, perr := a.remoteAgentRequest(pctx, &agCopy, "GET", "/system/app_version", nil, 5*time.Second)
			pcancel()
			if perr != nil || pstatus != 200 {
				time.Sleep(time.Second)
				continue
			}
			var s string
			if json.Unmarshal(praw, &s) == nil {
				newVersion = s
			} else {
				newVersion = strings.Trim(strings.TrimSpace(string(praw)), `"`)
			}
			if newVersion != "" {
				break
			}
			time.Sleep(time.Second)
		}
		if newVersion == "" {
			a.log("WARN", fmt.Sprintf("Agent 节点 %s 更新失败: 重启后未恢复", agCopy.Name))
			a.tasks.Finish(task.ID, "failed", errors.New("节点已提交更新但重启后未恢复"), "")
			return
		}
		if newVersion == oldVersion {
			a.tasks.Log(task.ID, "节点已重启，当前已是最新版本: "+newVersion)
			a.log("INFO", fmt.Sprintf("Agent 节点 %s 已重启，当前已是最新版本: %s", agCopy.Name, newVersion))
			a.tasks.Finish(task.ID, "completed", nil, "节点已是最新版本")
		} else {
			a.tasks.Log(task.ID, "节点已恢复，当前版本: "+newVersion)
			a.log("INFO", fmt.Sprintf("Agent 节点 %s 更新完成: %s -> %s", agCopy.Name, oldVersion, newVersion))
			a.tasks.Finish(task.ID, "completed", nil, "节点更新完成")
		}
	}()
	return task, nil
}

func (a *App) registerAgents(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/agent_management", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		agents := append([]Agent(nil), a.state.Agents...)
		a.mu.RUnlock()
		sort.SliceStable(agents, func(i, j int) bool { return agents[i].Order < agents[j].Order })
		type wrap struct {
			idx int
			ag  Agent
		}
		items := make([]wrap, len(agents))
		for i, ag := range agents {
			items[i] = wrap{i, ag}
		}
		results := make([]map[string]any, len(agents))
		done := make(chan struct{}, len(agents))
		for i, it := range items {
			go func(i int, ag Agent) {
				p := a.probeAgent(&ag, 2*time.Second)
				results[i] = agentToMap(ag, p.Online && p.Authenticated, trafficFromStats(p.Stats), p.Error)
				done <- struct{}{}
			}(i, it.ag)
		}
		for range items {
			<-done
		}
		writeOK(w, results, "获取成功")
	})
	mux.HandleFunc("POST /api/v1/agent_management", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		name := strings.TrimSpace(stringValue(b["name"]))
		remote := strings.TrimRight(strings.TrimSpace(stringValue(b["remote_address"])), "/")
		token := strings.TrimSpace(stringValue(b["token"]))
		if name == "" {
			writeFail(w, 400, "请填写 Agent 名称")
			return
		}
		if !strings.HasPrefix(remote, "http://") && !strings.HasPrefix(remote, "https://") {
			writeFail(w, 400, "远程地址必须以 http:// 或 https:// 开头")
			return
		}
		if token == "" {
			writeFail(w, 400, "请填写 Token")
			return
		}
		id := strings.TrimSpace(stringValue(b["id"]))
		if id == "" {
			id = randomUUID()
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.getAgent(id) != nil {
			writeFail(w, 409, "Agent ID 已存在")
			return
		}
		for _, ag := range a.state.Agents {
			if ag.Name == name {
				writeFail(w, 409, "Agent 名称已存在")
				return
			}
		}
		order := 1
		for _, ag := range a.state.Agents {
			if ag.Order >= order {
				order = ag.Order + 1
			}
		}
		meta := normalizeAgentMeta(b["meta"])
		if meta == "" {
			meta = `{"price":0,"currency":"$","traffic_limit":0,"traffic_limit_type":"sum"}`
		}
		typ := "free"
		if stringValue(b["type"]) == "paid" {
			typ = "paid"
		}
		ag := Agent{
			ID: id, Name: name, RemoteAddress: remote, Homepage: strings.TrimSpace(stringValue(b["homepage"])),
			Token: token, Enabled: boolValue(b["enabled"], true), Type: typ, Order: order, Meta: meta,
		}
		a.state.Agents = append(a.state.Agents, ag)
		_ = a.saveLocked()
		a.log("INFO", fmt.Sprintf("新增 Agent 节点 %s (%s)", name, remote))
		writeOK(w, agentToMap(ag, false, trafficFromStats(nil), ""), "Agent 创建成功")
	})
	mux.HandleFunc("PUT /api/v1/agent_management/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		b := readBodyMap(r)
		a.mu.Lock()
		defer a.mu.Unlock()
		ag := a.getAgent(id)
		if ag == nil {
			writeFail(w, 404, "Agent 不存在")
			return
		}
		if v, ok := b["name"].(string); ok {
			name := strings.TrimSpace(v)
			if name == "" {
				writeFail(w, 400, "名称不能为空")
				return
			}
			for _, other := range a.state.Agents {
				if other.ID != ag.ID && other.Name == name {
					writeFail(w, 409, "Agent 名称已存在")
					return
				}
			}
			ag.Name = name
		}
		if v, ok := b["remote_address"].(string); ok {
			remote := strings.TrimRight(strings.TrimSpace(v), "/")
			if !strings.HasPrefix(remote, "http://") && !strings.HasPrefix(remote, "https://") {
				writeFail(w, 400, "远程地址格式不正确")
				return
			}
			ag.RemoteAddress = remote
		}
		if v, ok := b["homepage"]; ok {
			ag.Homepage = strings.TrimSpace(stringValue(v))
		}
		if v, ok := b["enabled"]; ok {
			ag.Enabled = boolValue(v, false)
		}
		if v, ok := b["type"]; ok {
			ag.Type = "free"
			if stringValue(v) == "paid" {
				ag.Type = "paid"
			}
		}
		if v, ok := b["token"].(string); ok && v != "" {
			ag.Token = strings.TrimSpace(v)
		}
		if v, ok := b["meta"]; ok {
			if m := normalizeAgentMeta(v); m != "" {
				ag.Meta = m
			}
		}
		if v, ok := b["order"]; ok {
			if n := int(numberValue(v)); n != 0 {
				ag.Order = n
			}
		}
		_ = a.saveLocked()
		writeOK(w, agentToMap(*ag, false, trafficFromStats(nil), ""), "Agent 更新成功")
	})
	mux.HandleFunc("DELETE /api/v1/agent_management/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		a.mu.Lock()
		defer a.mu.Unlock()
		idx := -1
		for i := range a.state.Agents {
			if a.state.Agents[i].ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			writeFail(w, 404, "Agent 不存在")
			return
		}
		a.state.Agents = append(a.state.Agents[:idx], a.state.Agents[idx+1:]...)
		_ = a.saveLocked()
		writeMsg(w, "Agent 删除成功")
	})
	mux.HandleFunc("POST /api/v1/agent_management/orders/batch", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		a.mu.Lock()
		for _, uv := range anySlice(b["updates"]) {
			u := mapValue(uv)
			if ag := a.getAgent(stringValue(u["id"])); ag != nil {
				if n := int(numberValue(u["order"])); n != 0 {
					ag.Order = n
				}
			}
		}
		_ = a.saveLocked()
		a.mu.Unlock()
		writeOK(w, map[string]any{"success": true}, "排序已保存")
	})
	mux.HandleFunc("POST /api/v1/agent_management/containers/batch-update", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		ids := stringSlice(b["agent_ids"])
		results := make([]map[string]any, 0, len(ids))
		taskIDs := make([]string, 0, len(ids))
		for _, id := range ids {
			a.mu.RLock()
			ag := a.getAgent(id)
			var agCopy *Agent
			if ag != nil {
				cp := *ag
				agCopy = &cp
			}
			a.mu.RUnlock()
			if agCopy == nil {
				results = append(results, map[string]any{"id": id, "ok": false, "error": "Agent 不存在"})
				continue
			}
			task, err := a.startAgentNodeUpdateTask(agCopy)
			if err != nil {
				results = append(results, map[string]any{"id": id, "ok": false, "error": err.Error()})
				continue
			}
			taskIDs = append(taskIDs, task.ID)
			results = append(results, map[string]any{"id": id, "ok": true, "task_id": task.ID})
		}
		writeOK(w, map[string]any{"results": results, "task_ids": taskIDs, "submitted": len(taskIDs)}, fmt.Sprintf("已提交 %d/%d 个 Agent 的节点更新任务", len(taskIDs), len(ids)))
	})
	mux.HandleFunc("POST /api/v1/agent_management/{id}/containers/update", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		ag := a.getAgent(r.PathValue("id"))
		var copyAg *Agent
		if ag != nil {
			cp := *ag
			copyAg = &cp
		}
		a.mu.RUnlock()
		if copyAg == nil {
			writeFail(w, 404, "Agent 不存在")
			return
		}
		task, err := a.startAgentNodeUpdateTask(copyAg)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"task_id": task.ID, "agent_id": copyAg.ID}, "更新任务已提交")
	})
	mux.HandleFunc("POST /api/v1/agent_management/{id}/test", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		ag := a.getAgent(r.PathValue("id"))
		var copyAg *Agent
		if ag != nil {
			cp := *ag
			copyAg = &cp
		}
		a.mu.RUnlock()
		if copyAg == nil {
			writeFail(w, 404, "Agent 不存在")
			return
		}
		p := a.probeAgent(copyAg, 4*time.Second)
		msg := p.Error
		if p.Online && p.Authenticated {
			msg = fmt.Sprintf("连接成功，Token 认证通过 (%s)", copyAg.RemoteAddress)
		} else if msg == "" {
			msg = "Agent 不可达或认证失败"
		}
		writeOK(w, map[string]any{"reachable": p.Online, "authenticated": p.Authenticated, "message": msg}, msg)
	})
	mux.HandleFunc("GET /api/v1/agent_management/{id}/traffic/stats", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		ag := a.getAgent(r.PathValue("id"))
		var copyAg *Agent
		if ag != nil {
			cp := *ag
			copyAg = &cp
		}
		a.mu.RUnlock()
		if copyAg == nil {
			writeFail(w, 404, "Agent 不存在")
			return
		}
		start, end := parseAgentRange(r.URL.Query().Get("start_date"), r.URL.Query().Get("end_date"))
		a.mu.RLock()
		days := a.state.AgentDailyTraffic[copyAg.ID]
		writeSamples := []AgentTrafficDay{}
		for d, v := range days {
			if d >= start && d <= end {
				writeSamples = append(writeSamples, v)
			}
		}
		a.mu.RUnlock()
		if len(writeSamples) == 0 {
			p := a.probeAgent(copyAg, 4*time.Second)
			if !p.Online {
				writeFail(w, 503, "Agent 离线: "+p.Error)
				return
			}
			if !p.Authenticated {
				writeFail(w, 502, firstNonEmpty(p.Error, "Agent 认证失败"))
				return
			}
			t := trafficFromStats(p.Stats)
			writeOK(w, map[string]any{
				"upload_bytes": t["upload_bytes"], "download_bytes": t["download_bytes"],
				"upload_gb": t["upload_gb"], "download_gb": t["download_gb"],
			}, "获取成功")
			return
		}
		var up, down uint64
		for _, v := range writeSamples {
			up += v.UploadBytes
			down += v.DownloadBytes
		}
		writeOK(w, map[string]any{
			"upload_bytes": up, "download_bytes": down,
			"upload_gb": float64(up) / (1024 * 1024 * 1024), "download_gb": float64(down) / (1024 * 1024 * 1024),
		}, "获取成功")
	})
	mux.HandleFunc("GET /api/v1/agent_management/{id}/traffic/daily", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		start, end := parseAgentRange(r.URL.Query().Get("start_date"), r.URL.Query().Get("end_date"))
		a.mu.RLock()
		days := a.state.AgentDailyTraffic[id]
		keys := make([]string, 0, len(days))
		for d := range days {
			if d >= start && d <= end {
				keys = append(keys, d)
			}
		}
		sort.Strings(keys)
		upload, download := []map[string]any{}, []map[string]any{}
		for _, d := range keys {
			v := days[d]
			upload = append(upload, map[string]any{"date": d, "gb": float64(v.UploadBytes) / (1024 * 1024 * 1024)})
			download = append(download, map[string]any{"date": d, "gb": float64(v.DownloadBytes) / (1024 * 1024 * 1024)})
		}
		a.mu.RUnlock()
		writeOK(w, map[string]any{"upload": upload, "download": download}, "获取成功")
	})

	mux.HandleFunc("/api/v1/agents/{id}/", a.handleAgentProxy)
}

func parseAgentRange(startRaw, endRaw string) (string, string) {
	end := time.Now()
	start := end.AddDate(0, 0, -7)
	if t, err := time.Parse("2006-01-02", strings.TrimSpace(startRaw)); err == nil {
		start = t
	}
	if t, err := time.Parse("2006-01-02", strings.TrimSpace(endRaw)); err == nil {
		end = t
	}
	if start.After(end) {
		start, end = end, start
	}
	return start.Format("2006-01-02"), end.Format("2006-01-02")
}

func (a *App) collectAgentTraffic() {
	a.mu.RLock()
	agents := append([]Agent(nil), a.state.Agents...)
	a.mu.RUnlock()
	now := time.Now()
	today := now.Format("2006-01-02")
	cutoff := now.AddDate(0, 0, -90).Format("2006-01-02")
	type sample struct {
		id   string
		up   uint64
		down uint64
	}
	var results []sample
	var rmu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, ag := range agents {
		if !ag.Enabled {
			continue
		}
		ag := ag
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			p := a.probeAgent(&ag, 3*time.Second)
			if !p.Online || !p.Authenticated || p.Stats == nil {
				return
			}
			up := uint64(numberValue(p.Stats["total_upload"]))
			down := uint64(numberValue(p.Stats["total_download"]))
			rmu.Lock()
			results = append(results, sample{id: ag.ID, up: up, down: down})
			rmu.Unlock()
		}()
	}
	wg.Wait()
	if len(results) == 0 {
		return
	}
	a.mu.Lock()
	if a.state.AgentDailyTraffic == nil {
		a.state.AgentDailyTraffic = map[string]map[string]AgentTrafficDay{}
	}
	for _, res := range results {
		if a.state.AgentDailyTraffic[res.id] == nil {
			a.state.AgentDailyTraffic[res.id] = map[string]AgentTrafficDay{}
		}
		days := a.state.AgentDailyTraffic[res.id]
		day := days[today]
		// Use the previous day's cumulative counters as the delta baseline
		// when this is the first sample of the day.
		prevUp, prevDown := day.TotalUploadBytes, day.TotalDownloadBytes
		if prevUp == 0 && prevDown == 0 {
			dates := make([]string, 0, len(days))
			for d := range days {
				dates = append(dates, d)
			}
			if len(dates) > 0 {
				sort.Strings(dates)
				last := days[dates[len(dates)-1]]
				prevUp, prevDown = last.TotalUploadBytes, last.TotalDownloadBytes
			}
		}
		if res.up >= prevUp {
			day.UploadBytes += res.up - prevUp
		} else {
			day.UploadBytes += res.up
		}
		if res.down >= prevDown {
			day.DownloadBytes += res.down - prevDown
		} else {
			day.DownloadBytes += res.down
		}
		day.TotalUploadBytes = res.up
		day.TotalDownloadBytes = res.down
		days[today] = day
		for d := range days {
			if d < cutoff {
				delete(days, d)
			}
		}
	}
	_ = a.saveLocked()
	a.mu.Unlock()
}

func (a *App) startAgentTrafficLoop() {
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			a.collectAgentTraffic()
			<-ticker.C
		}
	}()
}

func (a *App) localTelegramConfig() (map[string]any, bool) {
	a.mu.RLock()
	nc := mapValue(a.state.Settings["notify_config"])
	tg := mapValue(nc["telegram"])
	var cp map[string]any
	if tg == nil {
		a.mu.RUnlock()
		return nil, false
	}
	cp, _ = deepCopyValue(tg).(map[string]any)
	a.mu.RUnlock()
	if cp == nil {
		return nil, false
	}
	if strings.TrimSpace(stringValue(cp["bot_token"])) == "" && strings.TrimSpace(stringValue(cp["chat_id"])) == "" {
		return nil, false
	}
	return cp, true
}

func (a *App) syncTelegramConfigToAgent(agent *Agent, tg map[string]any) {
	if agent == nil || !agent.Enabled || tg == nil {
		return
	}
	payload, _ := json.Marshal(map[string]any{
		"name":     "notify_config",
		"settings": map[string]any{"telegram": tg},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	status, _, err := a.remoteAgentRequest(ctx, agent, "POST", "/system/save_settings", payload, 15*time.Second)
	if err != nil {
		a.log("WARN", fmt.Sprintf("同步本地 Telegram 设置到 Agent %s 失败: %s", agent.Name, err.Error()))
	} else if status < 200 || status >= 300 {
		a.log("WARN", fmt.Sprintf("同步本地 Telegram 设置到 Agent %s 失败: HTTP %d", agent.Name, status))
	}
}

func (a *App) syncTelegramConfigToAgents() {
	tg, ok := a.localTelegramConfig()
	if !ok {
		return
	}
	a.mu.RLock()
	agents := make([]Agent, len(a.state.Agents))
	copy(agents, a.state.Agents)
	a.mu.RUnlock()
	for i := range agents {
		if agents[i].Enabled {
			a.syncTelegramConfigToAgent(&agents[i], tg)
		}
	}
}

func (a *App) handleAgentProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.mu.RLock()
	ag := a.getAgent(id)
	var copyAg *Agent
	if ag != nil {
		cp := *ag
		copyAg = &cp
	}
	a.mu.RUnlock()
	if copyAg == nil {
		writeFail(w, 404, "Agent 不存在")
		return
	}
	if !copyAg.Enabled {
		writeFail(w, 503, "Agent 已禁用或离线")
		return
	}
	prefix := "/api/v1/agents/" + id
	suffix := strings.TrimPrefix(r.URL.Path, prefix)
	if suffix == "/ssh/terminal" {
		writeFail(w, 400, "终端请使用 WebSocket 连接")
		return
	}
	// Agent nodes inherit the main DockWer Telegram configuration. Return the
	// local settings so the node notification page shows the working bot, and
	// push them to the remote node so background notifications use them too.
	if r.Method == http.MethodGet && suffix == "/system/settings/notify_config" {
		status, raw, err := a.remoteAgentRequest(r.Context(), copyAg, "GET", "/system/settings/notify_config", nil, 15*time.Second)
		if err != nil {
			writeFail(w, 502, "无法连接 Agent: "+err.Error())
			return
		}
		var cfg map[string]any
		if status >= 200 && status < 300 && json.Unmarshal(raw, &cfg) == nil {
			if tg, ok := a.localTelegramConfig(); ok {
				cfg["telegram"] = tg
				go a.syncTelegramConfigToAgent(copyAg, tg)
			}
			writeJSON(w, status, cfg)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write(raw)
		return
	}
	target := strings.TrimRight(copyAg.RemoteAddress, "/") + "/api/v1" + suffix
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	var body io.Reader
	if r.Method != "GET" && r.Method != "HEAD" {
		body = r.Body
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, body)
	if err != nil {
		writeFail(w, 502, "无法连接 Agent: "+err.Error())
		return
	}
	if r.ContentLength >= 0 {
		req.ContentLength = r.ContentLength
	}
	req.Header.Set("Authorization", "Bearer "+copyAg.Token)
	req.Header.Set("X-API-Token", copyAg.Token)
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := sharedAgentClient.Do(req)
	if err != nil {
		writeFail(w, 502, "无法连接 Agent: "+err.Error())
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Content-Disposition", "Content-Length", "Cache-Control", "Accept-Ranges", "Content-Range"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		flusher, _ := w.(http.Flusher)
		buf := make([]byte, 4096)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				_, _ = w.Write(buf[:n])
				if flusher != nil {
					flusher.Flush()
				}
			}
			if err != nil {
				return
			}
		}
	}
	_, _ = io.Copy(w, resp.Body)
}
