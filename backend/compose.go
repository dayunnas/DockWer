package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type ComposeProject struct {
	Name string
	Dir  string
	File string
}

type ComposeListItem struct {
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	ComposeFile string   `json:"compose_file"`
	Status      string   `json:"status"`
	Services    []string `json:"services"`
	Created     int64    `json:"created"`
	Updated     int64    `json:"updated"`
	StartedAt   string   `json:"started_at,omitempty"`
	FinishedAt  string   `json:"finished_at,omitempty"`
	IconURL     *string  `json:"icon_url,omitempty"`
}

var composeNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}[a-z0-9]$|^[a-z0-9]$`)

func (a *App) composeIcon(name string) *string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	ic, ok := a.state.ComposeIcons[name]
	if !ok {
		return nil
	}
	switch ic.IconType {
	case "remote":
		if ic.IconValue == "" {
			return nil
		}
		s := ic.IconValue
		return &s
	case "local":
		if ic.IconValue == "" {
			return nil
		}
		s := filepath.Base(ic.IconValue)
		return &s
	}
	return nil
}

func (a *App) projectFile(dir, preferred string) string {
	candidates := []string{preferred, "compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}
	seen := map[string]bool{}
	for _, n := range candidates {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		p := filepath.Join(dir, n)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func (a *App) findComposeProject(name string) (*ComposeProject, error) {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return nil, &HTTPError{Status: 404, Message: "项目不存在"}
	}
	for _, root := range a.composeRoots() {
		dir := filepath.Join(root, name)
		st, err := os.Stat(dir)
		if err != nil || !st.IsDir() {
			continue
		}
		file := a.projectFile(dir, a.composeFilename())
		if file != "" {
			return &ComposeProject{Name: name, Dir: dir, File: file}, nil
		}
	}
	return nil, &HTTPError{Status: 404, Message: "项目不存在"}
}

func (a *App) composeRoots() []string {
	roots := []string{a.stackRoot}
	seen := map[string]bool{a.stackRoot: true}
	a.mu.RLock()
	ds := mapValue(a.state.Settings["docker_settings"])
	var extend []any
	if ds != nil {
		extend = anySlice(ds["extend_stack_dirs"])
	}
	a.mu.RUnlock()
	for _, v := range extend {
		s := strings.TrimSpace(stringValue(v))
		if s == "" {
			continue
		}
		if !filepath.IsAbs(s) {
			s = filepath.Join(a.stackRoot, s)
		}
		s = filepath.Clean(s)
		if !seen[s] {
			seen[s] = true
			roots = append(roots, s)
		}
	}
	if raw := os.Getenv("DOCKWER_EXTEND_STACK_DIRS"); raw != "" {
		for _, s := range strings.FieldsFunc(raw, func(r rune) bool { return r == ':' || r == ';' || r == ',' }) {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if !filepath.IsAbs(s) {
				s = filepath.Join(a.stackRoot, s)
			}
			s = filepath.Clean(s)
			if !seen[s] {
				seen[s] = true
				roots = append(roots, s)
			}
		}
	}
	return roots
}

// composeProjectDirArg maps the container project directory back to the host
// path when HOST_STACK_DIR / host_stack_dir is configured. Docker Compose uses
// the project directory to resolve relative bind mounts on the host daemon.
func (a *App) composeProjectDirArg(p *ComposeProject) string {
	hostBase := strings.TrimSpace(os.Getenv("HOST_STACK_DIR"))
	if hostBase == "" {
		a.mu.RLock()
		if ds := mapValue(a.state.Settings["docker_settings"]); ds != nil {
			hostBase = strings.TrimSpace(stringValue(ds["host_stack_dir"]))
		}
		a.mu.RUnlock()
	}
	if hostBase == "" {
		hostBase = strings.TrimSpace(os.Getenv("HOST_STACK_DIR"))
	}
	if hostBase != "" {
		if rel, err := filepath.Rel(a.stackRoot, p.Dir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.Join(hostBase, rel)
		}
	}
	// Extended stack roots can also map container paths back to host paths.
	extRoots := []string{}
	if raw := os.Getenv("DOCKWER_EXTEND_STACK_DIRS"); raw != "" {
		extRoots = strings.FieldsFunc(raw, func(r rune) bool { return r == ':' || r == ';' || r == ',' })
	}
	extHosts := []string{}
	if raw := os.Getenv("DOCKWER_EXTEND_HOST_DIRS"); raw != "" {
		extHosts = strings.FieldsFunc(raw, func(r rune) bool { return r == ':' || r == ';' || r == ',' })
	}
	for i, root := range extRoots {
		root = filepath.Clean(strings.TrimSpace(root))
		if i >= len(extHosts) {
			break
		}
		host := filepath.Clean(strings.TrimSpace(extHosts[i]))
		if host == "" {
			continue
		}
		if rel, err := filepath.Rel(root, p.Dir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.Join(host, rel)
		}
	}
	return p.Dir
}

func (a *App) composeContainsSelf(p *ComposeProject) bool {
	if p == nil {
		return false
	}
	targets := a.selfIdentifiers()
	hasDockwer := false
	for _, t := range targets {
		if t == "dockwer" {
			hasDockwer = true
			break
		}
	}
	if !hasDockwer {
		targets = append(targets, "dockwer")
	}
	for _, t := range targets {
		if p.Name == t {
			return true
		}
	}
	if raw, err := os.ReadFile(p.File); err == nil {
		text := string(raw)
		for _, t := range targets {
			re := regexp.MustCompile(`(?m)^\s*container_name\s*:\s*["']?` + regexp.QuoteMeta(t) + `["']?\s*$`)
			if re.MatchString(text) {
				return true
			}
		}
	}
	return false
}

func parseComposeServices(content string) []string {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return []string{}
	}
	services := mapValue(doc["services"])
	out := make([]string, 0, len(services))
	for k := range services {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (a *App) composeCards(project string) []ContainerCard {
	a.mu.RLock()
	defer a.mu.RUnlock()
	slug := slugProjectName(project)
	var out []ContainerCard
	for _, c := range a.state.Containers {
		if c.ComposeProject == project || (slug != "" && c.ComposeProject == slug) {
			out = append(out, c)
		}
	}
	return out
}

func composeStatus(cards []ContainerCard) string {
	if len(cards) == 0 {
		return "未启动"
	}
	for _, c := range cards {
		if c.Status == "running" {
			return "已启动"
		}
	}
	return "已退出"
}

func (a *App) composeListItem(name, dir, file string) ComposeListItem {
	raw, _ := os.ReadFile(file)
	services := parseComposeServices(string(raw))
	stFile, _ := os.Stat(file)
	stDir, _ := os.Stat(dir)
	created := int64(0)
	if stDir != nil {
		created = stDir.ModTime().Unix()
	}
	updated := int64(0)
	if stFile != nil {
		updated = stFile.ModTime().Unix()
		if created == 0 {
			created = updated
		}
	}
	cards := a.composeCards(name)
	item := ComposeListItem{
		Name: name, Path: filepath.ToSlash(dir), ComposeFile: filepath.ToSlash(file),
		Status: composeStatus(cards), Services: services, Created: created, Updated: updated,
		IconURL: a.composeIcon(name),
	}
	var started, finished string
	for _, c := range cards {
		if c.StartedAt != "" && c.StartedAt != zeroTime && c.StartedAt > started {
			started = c.StartedAt
		}
		if c.FinishedAt != "" && c.FinishedAt != zeroTime && c.FinishedAt > finished {
			finished = c.FinishedAt
		}
	}
	if started != "" {
		item.StartedAt = started
	}
	if finished != "" {
		item.FinishedAt = finished
	}
	return item
}

func (a *App) composeList(ctx context.Context) ([]ComposeListItem, error) {
	rawList, err := a.docker.ListContainersRaw(ctx, true)
	if err != nil {
		return nil, err
	}
	rawCount := map[string]int{}
	rawRunning := map[string]bool{}
	for _, r := range rawList {
		if p := r.Labels["com.docker.compose.project"]; p != "" {
			rawCount[p]++
			if strings.ToLower(r.State) == "running" {
				rawRunning[p] = true
			}
		}
	}
	out := []ComposeListItem{}
	seen := map[string]bool{}
	for _, root := range a.composeRoots() {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") || seen[ent.Name()] {
				continue
			}
			dir := filepath.Join(root, ent.Name())
			file := a.projectFile(dir, a.composeFilename())
			if file == "" {
				continue
			}
			seen[ent.Name()] = true
			item := a.composeListItem(ent.Name(), dir, file)
			slug := slugProjectName(ent.Name())
			cnt := rawCount[ent.Name()]
			running := rawRunning[ent.Name()]
			if slug != ent.Name() {
				cnt += rawCount[slug]
				running = running || rawRunning[slug]
			}
			if cnt > 0 {
				if running {
					item.Status = "已启动"
				} else {
					item.Status = "已退出"
				}
			} else {
				item.Status = "未启动"
			}
			out = append(out, item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Created != out[j].Created {
			return out[i].Created > out[j].Created
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (a *App) composeDetail(name string) (map[string]any, error) {
	p, err := a.findComposeProject(name)
	if err != nil {
		return nil, err
	}
	raw, _ := os.ReadFile(p.File)
	envRaw, _ := os.ReadFile(filepath.Join(p.Dir, ".env"))
	var icon any
	if ic := a.composeIcon(p.Name); ic != nil {
		icon = *ic
	}
	return map[string]any{
		"name": p.Name, "path": filepath.ToSlash(p.Dir), "config": string(raw),
		"services": parseComposeServices(string(raw)), "compose_file": filepath.ToSlash(p.File),
		"env_content": string(envRaw), "icon_url": icon,
	}, nil
}

func (a *App) createComposeProject(body map[string]any) (map[string]any, error) {
	name := strings.TrimSpace(stringValue(body["name"]))
	if !composeNameRe.MatchString(name) {
		return nil, &HTTPError{Status: 400, Message: "项目名称只能包含小写字母、数字、连字符和下划线，且以字母或数字开头结尾"}
	}
	if _, err := a.findComposeProject(name); err == nil {
		return nil, &HTTPError{Status: 409, Message: "项目名称已存在"}
	}
	dir := filepath.Join(a.stackRoot, name)
	if _, err := os.Stat(dir); err == nil {
		return nil, &HTTPError{Status: 409, Message: "项目名称已存在"}
	}
	content := strings.TrimSpace(stringValue(body["content"]))
	if content == "" {
		content = fmt.Sprintf("services:\n  %s:\n    image: nginx:1.27-alpine\n    container_name: %s\n    restart: unless-stopped\n    ports:\n      - \"8088:80\"\n", name, name)
	}
	var doc any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, &HTTPError{Status: 400, Message: "YAML 格式错误: " + err.Error()}
	}
	envContent := ""
	if envMap, ok := body["environment"].(map[string]any); ok {
		keys := make([]string, 0, len(envMap))
		for k := range envMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var lines []string
		for _, k := range keys {
			lines = append(lines, fmt.Sprintf("%s=%v", k, envMap[k]))
		}
		if len(lines) > 0 {
			envContent = strings.Join(lines, "\n") + "\n"
		}
	} else if s, ok := body["env_content"].(string); ok {
		envContent = s
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, a.composeFilename())
	envFile := filepath.Join(dir, ".env")
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(envFile, []byte(envContent), 0o644); err != nil {
		return nil, err
	}
	return map[string]any{
		"name": name, "path": filepath.ToSlash(dir), "compose_file": filepath.ToSlash(file),
		"env_file": filepath.ToSlash(envFile), "folder_name": name, "name_from_yaml": false,
	}, nil
}

func (a *App) updateComposeConfig(name string, body map[string]any) (map[string]any, error) {
	p, err := a.findComposeProject(name)
	if err != nil {
		return nil, err
	}
	content := stringValue(body["content"])
	if strings.TrimSpace(content) == "" {
		return nil, &HTTPError{Status: 400, Message: "Compose 配置不能为空"}
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, &HTTPError{Status: 400, Message: "YAML 格式错误: " + err.Error()}
	}
	if len(doc) == 0 {
		return nil, &HTTPError{Status: 400, Message: "Compose 配置无效"}
	}
	old, _ := os.ReadFile(p.File)
	newName := p.Name
	if n := strings.TrimSpace(stringValue(body["name"])); n != "" && n != p.Name {
		if !composeNameRe.MatchString(n) {
			return nil, &HTTPError{Status: 400, Message: "项目名称格式不正确"}
		}
		if _, err := a.findComposeProject(n); err == nil {
			return nil, &HTTPError{Status: 409, Message: "目标项目名称已存在"}
		}
		newDir := filepath.Join(filepath.Dir(p.Dir), n)
		if _, err := os.Stat(newDir); err == nil {
			return nil, &HTTPError{Status: 409, Message: "目标项目名称已存在"}
		}
		if err := os.Rename(p.Dir, newDir); err != nil {
			return nil, err
		}
		newName = n
		p.Dir = newDir
		p.File = filepath.Join(newDir, filepath.Base(p.File))
		a.mu.Lock()
		if ic, ok := a.state.ComposeIcons[p.Name]; ok {
			a.state.ComposeIcons[newName] = ic
			delete(a.state.ComposeIcons, p.Name)
		}
		for i := range a.state.PinnedCompose {
			if a.state.PinnedCompose[i].Title == name {
				a.state.PinnedCompose[i].Title = newName
			}
		}
		_ = a.saveLocked()
		a.mu.Unlock()
	}
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := os.WriteFile(p.File, []byte(content), 0o644); err != nil {
		return nil, err
	}
	return map[string]any{"name_changed": newName != name, "name": newName, "path": filepath.ToSlash(p.File), "should_rebuild": string(old) != content}, nil
}

func (a *App) updateComposeEnv(name, envContent string) (map[string]any, error) {
	p, err := a.findComposeProject(name)
	if err != nil {
		return nil, err
	}
	envFile := filepath.Join(p.Dir, ".env")
	if err := os.WriteFile(envFile, []byte(envContent), 0o644); err != nil {
		return nil, err
	}
	return map[string]any{"path": filepath.ToSlash(envFile)}, nil
}

func (a *App) composePublicEnvPath() string { return filepath.Join(a.stackRoot, "public.env") }

func (a *App) getPublicEnv() string {
	b, _ := os.ReadFile(a.composePublicEnvPath())
	return string(b)
}

func parseEnvContent(content string) map[string]string {
	out := map[string]string{}
	for _, raw := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.Index(line, "=")
		if i <= 0 {
			continue
		}
		key := strings.TrimSpace(strings.TrimPrefix(line[:i], "export "))
		val := strings.TrimSpace(line[i+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		out[key] = val
	}
	return out
}

func (a *App) composeEnvVariables(name string) (map[string]string, error) {
	d, err := a.composeDetail(name)
	if err != nil {
		return nil, err
	}
	out := parseEnvContent(a.getPublicEnv())
	for k, v := range parseEnvContent(stringValue(d["env_content"])) {
		out[k] = v
	}
	return out, nil
}

func regexpEscape(s string) string { return regexp.QuoteMeta(s) }

func envReplacementsFor(content string, env map[string]string) (string, []map[string]any) {
	next := content
	reps := []map[string]any{}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		val := env[key]
		if val == "" {
			continue
		}
		count := 0
		ek, ev := regexpEscape(key), regexpEscape(val)
		listRe := regexp.MustCompile(`(?m)^([ \t]*-[ \t]*["']?)` + ek + `=` + ev + `(["']?[ \t]*)$`)
		next = listRe.ReplaceAllStringFunc(next, func(m string) string {
			count++
			sub := listRe.FindStringSubmatch(m)
			return sub[1] + key + "=${" + key + "}" + sub[2]
		})
		mapRe := regexp.MustCompile(`(?m)^([ \t]+` + ek + `[ \t]*:[ \t]*)["']?` + ev + `["']?([ \t]*)$`)
		next = mapRe.ReplaceAllStringFunc(next, func(m string) string {
			count++
			sub := mapRe.FindStringSubmatch(m)
			return sub[1] + `"${` + key + `}"` + sub[2]
		})
		if count > 0 {
			reps = append(reps, map[string]any{
				"env_key": key, "env_value": val, "old_value": val, "new_value": "${" + key + "}", "count": count,
			})
		}
	}
	return next, reps
}

func (a *App) envReplacePreview(names []string) ([]map[string]any, error) {
	out := []map[string]any{}
	for _, name := range names {
		p, err := a.findComposeProject(name)
		if err != nil {
			continue
		}
		raw, _ := os.ReadFile(p.File)
		envRaw, _ := os.ReadFile(filepath.Join(p.Dir, ".env"))
		env := parseEnvContent(a.getPublicEnv())
		for k, v := range parseEnvContent(string(envRaw)) {
			env[k] = v
		}
		next, reps := envReplacementsFor(string(raw), env)
		if len(reps) > 0 {
			out = append(out, map[string]any{
				"project_name": p.Name, "original_content": string(raw), "preview_content": next, "replacements": reps,
			})
		}
	}
	return out, nil
}

func (a *App) envReplaceExecute(names []string) (int, int, error) {
	preview, err := a.envReplacePreview(names)
	if err != nil {
		return 0, 0, err
	}
	projects, total := 0, 0
	for _, item := range preview {
		p, err := a.findComposeProject(stringValue(item["project_name"]))
		if err != nil {
			continue
		}
		if err := os.WriteFile(p.File, []byte(stringValue(item["preview_content"])), 0o644); err != nil {
			return projects, total, err
		}
		projects++
		for _, rv := range anySlice(item["replacements"]) {
			total += int(numberValue(mapValue(rv)["count"]))
		}
	}
	return projects, total, nil
}

func (a *App) setComposeIcon(name string, body map[string]any) error {
	p, err := a.findComposeProject(name)
	if err != nil {
		return err
	}
	typ := firstNonEmpty(stringValue(body["icon_type"]), stringValue(body["type"]))
	val := firstNonEmpty(stringValue(body["icon_value"]), stringValue(body["value"]))
	a.mu.Lock()
	if typ == "" || typ == "none" || val == "" {
		delete(a.state.ComposeIcons, p.Name)
	} else {
		a.state.ComposeIcons[p.Name] = IconSetting{IconType: typ, IconValue: val}
	}
	_ = a.saveLocked()
	a.mu.Unlock()
	return nil
}

func slugProjectName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	return b.String()
}

func (a *App) enqueueComposeTask(name, action string, forceRebuild bool) (*Task, error) {
	p, err := a.findComposeProject(name)
	if err != nil {
		return nil, err
	}
	if a.composeContainsSelf(p) {
		return nil, &HTTPError{Status: 400, Message: "不能通过 DockWer 管理自身所在的 Compose 项目，请使用宿主机 docker compose 命令操作"}
	}
	typ := "compose_" + action
	if action == "start" {
		typ = "compose_up"
	} else if action == "stop" {
		typ = "compose_down"
	}
	task := a.tasks.Create(typ, map[string]any{"project": name})
	go func() {
		defer func() {
			if r := recover(); r != nil {
				a.tasks.Finish(task.ID, "failed", fmt.Errorf("panic: %v", r), "")
			}
		}()
		a.tasks.Log(task.ID, "任务开始执行...")
		a.tasks.Log(task.ID, "项目名称: "+name)
		a.tasks.Log(task.ID, "工作目录: "+filepath.ToSlash(p.Dir))
		base := []string{"compose", "-p", slugProjectName(name), "--project-directory", a.composeProjectDirArg(p), "-f", p.File}
		run := func(sub []string, label string) error {
			a.tasks.Log(task.ID, "执行命令: docker "+strings.Join(append(append([]string{}, base...), sub...), " "))
			res := a.tasks.Spawn(task.ID, "docker", append(append([]string{}, base...), sub...), p.Dir, nil, nil, nil)
			if res.Code != 0 {
				if res.Err != nil {
					return fmt.Errorf("%s 失败: %v", label, res.Err)
				}
				return fmt.Errorf("%s 失败", label)
			}
			return nil
		}
		var runErr error
		switch action {
		case "start":
			sub := []string{"up", "-d", "--remove-orphans"}
			if forceRebuild {
				sub = append(sub, "--build")
			} else {
				a.mu.RLock()
				rebuildPull := false
				if ds := mapValue(a.state.Settings["docker_settings"]); ds != nil {
					rebuildPull = boolValue(ds["compose_rebuild_pull_images"], false)
				}
				a.mu.RUnlock()
				if rebuildPull {
					sub = append(sub, "--pull", "missing")
				}
			}
			runErr = run(sub, "启动")
			if runErr == nil {
				a.tasks.Progress(task.ID, 95, "正在启动容器...")
			}
		case "stop":
			runErr = run([]string{"stop"}, "停止")
		case "restart":
			runErr = run([]string{"restart"}, "重启")
		case "update":
			if runErr = run([]string{"pull"}, "拉取镜像"); runErr == nil {
				runErr = run([]string{"up", "-d", "--remove-orphans"}, "更新")
			}
		default:
			runErr = fmt.Errorf("不支持的操作: %s", action)
		}
		if runErr != nil {
			a.tasks.Finish(task.ID, "failed", runErr, "")
		} else {
			msgs := map[string]string{"start": "容器启动成功", "stop": "容器停止成功", "restart": "容器重启成功", "update": "容器更新成功"}
			a.tasks.Finish(task.ID, "completed", nil, msgs[action])
		}
		_, _ = a.syncContainers(context.Background())
	}()
	return task, nil
}

func (a *App) removeComposeProject(ctx context.Context, name string, deleteFolder bool) error {
	p, err := a.findComposeProject(name)
	if err != nil {
		return err
	}
	if a.composeContainsSelf(p) {
		return &HTTPError{Status: 400, Message: "不能删除 DockWer 自身所在的 Compose 项目，请使用宿主机 docker compose 命令操作"}
	}
	slug := slugProjectName(p.Name)
	code, out, _ := a.runCLI(ctx, "docker", "compose", "-p", slug, "--project-directory", a.composeProjectDirArg(p), "-f", p.File, "down", "--remove-orphans")
	if code != 0 {
		if rawList, lerr := a.docker.ListContainersRaw(ctx, true); lerr == nil {
			for _, r := range rawList {
				proj := r.Labels["com.docker.compose.project"]
				if proj == p.Name || proj == slug {
					return &HTTPError{Status: 500, Message: "停止并移除 Compose 容器失败，已保留项目目录: " + firstNonEmpty(strings.TrimSpace(out), "docker compose down failed")}
				}
			}
		}
	}
	if deleteFolder {
		if err := os.RemoveAll(p.Dir); err != nil {
			return err
		}
		a.mu.Lock()
		delete(a.state.ComposeIcons, p.Name)
		pins := a.state.PinnedCompose[:0]
		for _, pin := range a.state.PinnedCompose {
			if pin.Title != p.Name {
				pins = append(pins, pin)
			}
		}
		a.state.PinnedCompose = pins
		_ = a.saveLocked()
		a.mu.Unlock()
	}
	return nil
}

var _ = errors.New
var _ = time.Now
