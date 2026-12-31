package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

const zeroTime = "0001-01-01T00:00:00Z"

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func rawContainerName(r RawContainer) string {
	if len(r.Names) > 0 {
		return strings.TrimPrefix(r.Names[0], "/")
	}
	return ""
}

func inspectName(inspect map[string]any) string {
	return strings.TrimPrefix(stringValue(inspect["Name"]), "/")
}

func inspectRunning(inspect map[string]any) bool {
	st := mapValue(inspect["State"])
	return boolValue(st["Running"], false)
}

func mapString(m map[string]any, key string) string { return stringValue(m[key]) }

func humanBytes(n uint64) string {
	if n == 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.2f %s", f, units[i])
}

func (a *App) syncContainers(ctx context.Context) ([]ContainerCard, error) {
	rawList, err := a.docker.ListContainersRaw(ctx, true)
	if err != nil {
		return nil, err
	}
	metricsList := make([]ContainerMetrics, len(rawList))
	var mwg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for idx, r := range rawList {
		if strings.ToLower(r.State) != "running" {
			continue
		}
		mwg.Add(1)
		go func(idx int, id string) {
			defer mwg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			metricsList[idx] = a.getContainerMetricsCached(ctx, id)
		}(idx, r.ID)
	}
	mwg.Wait()
	cards := make([]ContainerCard, 0, len(rawList))
	for idx, r := range rawList {
		id := shortID(r.ID)
		name := rawContainerName(r)
		status := strings.ToLower(r.State)
		inspect, _ := a.docker.InspectContainer(ctx, r.ID)
		started, finished := zeroTime, zeroTime
		exitCode := 0
		if inspect != nil {
			st := mapValue(inspect["State"])
			if s := stringValue(st["StartedAt"]); s != "" {
				started = s
			}
			if s := stringValue(st["FinishedAt"]); s != "" {
				finished = s
			}
			exitCode = int(numberValue(st["ExitCode"]))
		}
		metrics := ContainerMetrics{}
		if status == "running" {
			metrics = metricsList[idx]
		}
		ports := map[string]string{}
		for _, p := range r.Ports {
			if p.PrivatePort > 0 && p.PublicPort > 0 {
				ports[fmt.Sprintf("%d/%s", p.PrivatePort, firstNonEmpty(p.Type, "tcp"))] = strconv.Itoa(p.PublicPort)
			}
		}
		card := ContainerCard{
			ID: id, Name: name, Image: r.Image, Status: status, Ports: ports,
			Created:   time.Unix(r.Created, 0).UTC().Format(time.RFC3339Nano),
			StartedAt: started, FinishedAt: finished,
			Title: name, ShowOnHomepage: true, Priority: 1, OpenInNewTab: true,
			CardType: "container_card", ExitCode: exitCode,
			CPUPercent: metrics.CPUPercent, MemoryUsage: metrics.MemoryUsage,
			MemoryLimit: metrics.MemoryLimit, NetworkRx: metrics.NetworkRx, NetworkTx: metrics.NetworkTx,
		}
		if project := r.Labels["com.docker.compose.project"]; project != "" {
			card.ComposeProject = project
		}
		cards = append(cards, card)
	}
	a.mu.Lock()
	prevByID := make(map[string]ContainerCard, len(a.state.Containers))
	prevByName := make(map[string]ContainerCard, len(a.state.Containers))
	for _, c := range a.state.Containers {
		prevByID[c.ID] = c
		prevByName[c.Name] = c
	}
	var defaultGroup *Group
	var newContainerGroupID *int
	newContainerPosition := "first"
	newContainerShowHome := true
	if dash := mapValue(a.state.Settings["dashboard"]); dash != nil {
		if v, ok := dash["new_container_default_group"]; ok && v != nil && v != "" {
			gid := int(numberValue(v))
			if gid > 0 {
				newContainerGroupID = &gid
			}
		}
		if pos := strings.ToLower(strings.TrimSpace(stringValue(dash["new_container_position"]))); pos == "last" || pos == "first" {
			newContainerPosition = pos
		}
		newContainerShowHome = boolValue(dash["new_container_show_on_homepage"], true)
	}
	if newContainerGroupID != nil {
		for _, g := range a.state.Groups {
			if g.ID == *newContainerGroupID {
				cp := g
				defaultGroup = &cp
				break
			}
		}
	}
	if defaultGroup == nil && len(a.state.Groups) > 0 {
		sorted := append([]Group(nil), a.state.Groups...)
		sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Priority < sorted[j].Priority })
		g := sorted[0]
		defaultGroup = &g
	}
	maxGroupPriority := 0
	for _, c := range a.state.Containers {
		if defaultGroup != nil && c.GroupID != nil && *c.GroupID == defaultGroup.ID && c.Priority > maxGroupPriority {
			maxGroupPriority = c.Priority
		}
	}
	groupName := func(id *int) *string {
		if id == nil {
			return nil
		}
		for _, g := range a.state.Groups {
			if g.ID == *id {
				s := g.GroupName
				return &s
			}
		}
		return nil
	}
	skipSet := parseSkipContainers(mapValue(a.state.Settings["docker_settings"])["skip_update_check_containers"])
	for i := range cards {
		card := &cards[i]
		old, ok := prevByID[card.ID]
		if !ok {
			old, ok = prevByName[card.Name]
		}
		if ok {
			card.AccessURL = old.AccessURL
			card.InternalURL = old.InternalURL
			if old.Title != "" {
				card.Title = old.Title
			}
			card.ShowOnHomepage = old.ShowOnHomepage
			card.Priority = old.Priority
			card.IconURL = old.IconURL
			card.GroupID = old.GroupID
			card.OpenInNewTab = old.OpenInNewTab
			card.HasUpdate = old.HasUpdate
			if skipSet[card.Name] {
				card.HasUpdate = false
			}
			card.GroupName = groupName(card.GroupID)
			if card.GroupName == nil && old.GroupName != nil {
				card.GroupName = old.GroupName
			}
		} else {
			if v, has := a.state.ImageUpgrades[card.Image]; has && !skipSet[card.Name] {
				card.HasUpdate = v
			}
			card.ShowOnHomepage = newContainerShowHome
			if newContainerPosition == "last" {
				maxGroupPriority++
				card.Priority = maxGroupPriority
			}
			if defaultGroup != nil {
				// DockTer assigns fresh containers to the first/default group.
				gid := defaultGroup.ID
				gname := defaultGroup.GroupName
				card.GroupID = &gid
				card.GroupName = &gname
			}
		}
		// Reuse previous stats when a one-shot read failed but container is running.
		if card.Status == "running" && card.MemoryLimit == 0 && ok {
			card.MemoryLimit = old.MemoryLimit
		}
	}
	sort.SliceStable(cards, func(i, j int) bool { return cards[i].Created > cards[j].Created })
	a.state.Containers = cards
	a.mu.Unlock()
	return cards, nil
}

func (a *App) getContainerMetricsCached(ctx context.Context, id string) ContainerMetrics {
	a.metricsMu.Lock()
	if c, ok := a.metricsCache[id]; ok && time.Since(c.At) < 20*time.Second {
		a.metricsMu.Unlock()
		return c.Metric
	}
	a.metricsMu.Unlock()
	m, err := a.docker.StatsContainer(ctx, id)
	if err != nil {
		return ContainerMetrics{}
	}
	a.metricsMu.Lock()
	a.metricsCache[id] = cachedMetric{Metric: m, At: time.Now()}
	a.metricsMu.Unlock()
	return m
}

func (a *App) listContainers(ctx context.Context, all bool) ([]ContainerCard, error) {
	if _, err := a.syncContainers(ctx); err != nil {
		return nil, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]ContainerCard, 0, len(a.state.Containers))
	for _, c := range a.state.Containers {
		if all || c.Status == "running" {
			out = append(out, c)
		}
	}
	return out, nil
}

func (a *App) findCard(idOrName string) *ContainerCard {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for i := range a.state.Containers {
		c := &a.state.Containers[i]
		if c.ID == idOrName || c.Name == idOrName || strings.HasPrefix(strings.TrimPrefix(strings.TrimPrefix(c.ID, "sha256:"), ""), idOrName) {
			cp := *c
			return &cp
		}
	}
	return nil
}

func (a *App) resolveContainer(ctx context.Context, idOrName string) (string, map[string]any, error) {
	inspect, err := a.docker.InspectContainer(ctx, idOrName)
	if err == nil {
		return stringValue(inspect["Id"]), inspect, nil
	}
	rawList, lerr := a.docker.ListContainersRaw(ctx, true)
	if lerr == nil {
		for _, r := range rawList {
			if r.ID == idOrName || rawContainerName(r) == idOrName || strings.HasPrefix(r.ID, idOrName) {
				in, err2 := a.docker.InspectContainer(ctx, r.ID)
				if err2 == nil {
					return r.ID, in, nil
				}
			}
		}
	}
	return "", nil, err
}

func (a *App) statsBatch(ctx context.Context, ids []string) map[string]ContainerMetrics {
	out := map[string]ContainerMetrics{}
	rawList, _ := a.docker.ListContainersRaw(ctx, true)
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for _, r := range rawList {
		sid := shortID(r.ID)
		name := rawContainerName(r)
		if !want[sid] && !want[name] {
			continue
		}
		if strings.ToLower(r.State) != "running" {
			continue
		}
		m := a.getContainerMetricsCached(ctx, r.ID)
		if m.MemoryLimit > 0 || m.MemoryUsage > 0 {
			m.ContainerID = sid
			out[sid] = m
		}
	}
	return out
}

func (a *App) selfIdentifiers() []string {
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		v = strings.TrimPrefix(strings.TrimSpace(v), "/")
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	if a != nil {
		add(a.selfContainer)
		if a.state != nil {
			a.mu.RLock()
			if ds := mapValue(a.state.Settings["docker_settings"]); ds != nil {
				add(stringValue(ds["self_container"]))
			}
			a.mu.RUnlock()
		}
	}
	add(os.Getenv("DOCKWER_SELF_CONTAINER"))
	add(os.Getenv("DOCKWER_SELF_ID"))
	if _, err := os.Stat("/.dockerenv"); err == nil {
		if host, err := os.Hostname(); err == nil {
			add(host)
		}
	}
	return out
}

func (a *App) isSelfContainerIdentity(idOrName, fullID, name string) bool {
	idOrName = strings.TrimPrefix(strings.TrimSpace(idOrName), "/")
	fullID = strings.TrimPrefix(strings.TrimSpace(fullID), "sha256:")
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	sid := shortID(fullID)
	for _, t := range a.selfIdentifiers() {
		if (name != "" && t == name) || (idOrName != "" && t == idOrName) || (fullID != "" && (t == fullID || t == sid)) {
			return true
		}
		if len(t) >= 12 {
			tsid := shortID(t)
			if (sid != "" && tsid == sid) || (len(idOrName) >= 12 && tsid == shortID(idOrName)) {
				return true
			}
		}
	}
	return false
}

func (a *App) selfProtected(inspect map[string]any, fullID string) bool {
	return a.isSelfContainerIdentity("", fullID, inspectName(inspect))
}

func (a *App) isSelfCard(c ContainerCard) bool {
	return a.isSelfContainerIdentity(c.ID, c.ID, c.Name)
}

func (a *App) isSelfContainer(ctx context.Context, idOrName string) bool {
	if a.isSelfContainerIdentity(idOrName, "", "") {
		return true
	}
	if a != nil && a.docker != nil {
		if fullID, inspect, err := a.resolveContainer(ctx, idOrName); err == nil {
			return a.selfProtected(inspect, fullID)
		}
	}
	return false
}

func (a *App) containerAction(ctx context.Context, idOrName, action string) error {
	switch action {
	case "stop", "kill", "pause":
		if a.isSelfContainer(ctx, idOrName) {
			return &HTTPError{Status: 400, Message: "不能停止、暂停或终止 DockWer 自身容器，请在宿主机上操作"}
		}
	case "start", "restart", "unpause":
	default:
		return &HTTPError{Status: 400, Message: "不支持的操作: " + action}
	}
	return a.docker.ContainerAction(ctx, idOrName, action)
}

func (a *App) removeContainer(ctx context.Context, idOrName string, force, removeImage bool) (string, error) {
	fullID, inspect, err := a.resolveContainer(ctx, idOrName)
	if err != nil {
		return "", err
	}
	if a.selfProtected(inspect, fullID) {
		return "", &HTTPError{Status: 400, Message: "不能删除 DockWer 自身容器，请在宿主机上操作"}
	}
	name := inspectName(inspect)
	imageID := stringValue(inspect["Image"])
	if err := a.docker.RemoveContainer(ctx, fullID, force); err != nil {
		return "", err
	}
	if removeImage && imageID != "" {
		if rawList, err := a.docker.ListContainersRaw(ctx, true); err == nil {
			used := false
			for _, r := range rawList {
				if r.ImageID == imageID {
					used = true
					break
				}
			}
			if !used {
				_ = a.docker.RemoveImage(ctx, imageID, true)
			}
		}
	}
	a.mu.Lock()
	pins := a.state.PinnedContainers[:0]
	for _, p := range a.state.PinnedContainers {
		if p.Title != name && p.Title != shortID(fullID) {
			pins = append(pins, p)
		}
	}
	a.state.PinnedContainers = pins
	_ = a.saveLocked()
	a.mu.Unlock()
	return name, nil
}

func tokenizeShell(input string) []string {
	var tokens []string
	var cur strings.Builder
	var quote rune
	escaped := false
	for _, ch := range input {
		if escaped {
			cur.WriteRune(ch)
			escaped = false
			continue
		}
		if ch == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				cur.WriteRune(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(ch)
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func (a *App) runCLI(ctx context.Context, name string, args ...string) (int, string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		code = -1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	return code, string(out), err
}

func (a *App) ensureImage(ctx context.Context, image string) error {
	if err := a.docker.do(ctx, "GET", "/images/"+urlPathEscape(image)+"/json", nil, nil); err == nil {
		return nil
	}
	code, out, err := a.runCLI(ctx, "docker", "pull", image)
	if code != 0 {
		if err != nil {
			return fmt.Errorf("拉取镜像失败: %s", strings.TrimSpace(out))
		}
		return fmt.Errorf("拉取镜像失败: %s", image)
	}
	a.log("INFO", fmt.Sprintf("[pull %s] %s", image, strings.TrimSpace(out)))
	return nil
}

func urlPathEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "/", "%2F"), ":", "%3A")
}

func buildCreateBodyFromSpec(spec map[string]any) (string, string, map[string]any, error) {
	name := firstNonEmpty(stringValue(spec["container_name"]), stringValue(spec["name"]))
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", nil, &HTTPError{Status: 400, Message: "容器名称不能为空"}
	}
	for _, ch := range name {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '.' || ch == '-') {
			return "", "", nil, &HTTPError{Status: 400, Message: "容器名称只能包含字母、数字、下划线、点和连字符"}
		}
	}
	image := firstNonEmpty(stringValue(spec["image_name"]), stringValue(spec["image"]))
	image = strings.TrimSpace(image)
	if image == "" {
		return "", "", nil, &HTTPError{Status: 400, Message: "镜像名称不能为空"}
	}
	portBindings := map[string]any{}
	exposed := map[string]any{}
	for _, pv := range anySlice(spec["ports"]) {
		p := mapValue(pv)
		hp := strconv.Itoa(int(numberValue(firstNonNil(p["host_port"], p["hostPort"]))))
		if numberValue(firstNonNil(p["host_port"], p["hostPort"])) == 0 {
			hp = stringValue(firstNonNil(p["host_port"], p["hostPort"]))
		}
		cp := strconv.Itoa(int(numberValue(firstNonNil(p["container_port"], p["containerPort"]))))
		if numberValue(firstNonNil(p["container_port"], p["containerPort"])) == 0 {
			cp = stringValue(firstNonNil(p["container_port"], p["containerPort"]))
		}
		if cp == "" {
			continue
		}
		proto := strings.ToLower(firstNonEmpty(stringValue(p["protocol"]), "tcp"))
		key := cp + "/" + proto
		exposed[key] = map[string]any{}
		if hp != "" && hp != "0" {
			portBindings[key] = []any{map[string]any{"HostIp": "0.0.0.0", "HostPort": hp}}
		}
	}
	var binds []string
	for _, vv := range anySlice(spec["volumes"]) {
		v := mapValue(vv)
		src := firstNonEmpty(stringValue(v["host_path"]), stringValue(v["hostPath"]), stringValue(v["source"]))
		dst := firstNonEmpty(stringValue(v["container_path"]), stringValue(v["containerPath"]), stringValue(v["destination"]))
		if src == "" || dst == "" {
			continue
		}
		mode := "rw"
		perm := stringValue(v["permission"])
		if perm == "只读" || perm == "ro" || perm == "readonly" || boolValue(v["read_only"], false) || boolValue(v["readOnly"], false) {
			mode = "ro"
		}
		binds = append(binds, src+":"+dst+":"+mode)
	}
	var env []string
	if arr, ok := spec["environment"].([]any); ok {
		for _, ev := range arr {
			if s, ok := ev.(string); ok {
				env = append(env, s)
			} else if em, ok := ev.(map[string]any); ok {
				if k := stringValue(em["key"]); k != "" {
					env = append(env, k+"="+stringValue(em["value"]))
				}
			}
		}
	}
	res := mapValue(spec["resource_limit"])
	if res == nil {
		res = mapValue(spec["resources"])
	}
	memMb := numberValue(firstNonNil(res["memory_limit"], res["memory"], spec["memory_limit"]))
	memory := uint64(0)
	if memMb > 0 {
		memory = uint64(memMb * 1024 * 1024)
	}
	cpuShares := int64(numberValue(firstNonNil(res["cpu_weight"], spec["cpu_weight"])))
	autoStart := true
	if v, ok := spec["auto_start"].(bool); ok && !v {
		autoStart = false
	}
	restartName := firstNonEmpty(stringValue(spec["restart_policy"]), "always")
	if !autoStart && stringValue(spec["restart_policy"]) == "" {
		restartName = "no"
	}
	if restartName == "false" {
		restartName = "no"
	}
	netMode := "bridge"
	if nets := stringSlice(spec["networks"]); len(nets) > 0 {
		netMode = nets[0]
	} else if n := stringValue(spec["network"]); n != "" {
		netMode = n
	}
	hostConfig := map[string]any{
		"PortBindings": portBindings, "Binds": binds, "RestartPolicy": map[string]any{"Name": restartName},
		"Privileged": boolValue(spec["privileged"], false), "NetworkMode": netMode,
		"Memory": memory, "CpuShares": cpuShares,
	}
	if memory > 0 {
		hostConfig["MemorySwap"] = -1
	}
	body := map[string]any{"Image": image, "Env": env, "HostConfig": hostConfig}
	if len(exposed) > 0 {
		body["ExposedPorts"] = exposed
	}
	if c := stringValue(spec["command"]); c != "" {
		body["Cmd"] = tokenizeShell(c)
	}
	if wd := stringValue(spec["working_dir"]); wd != "" {
		body["WorkingDir"] = wd
	}
	if h := stringValue(spec["hostname"]); h != "" {
		body["Hostname"] = h
	}
	if u := stringValue(spec["user"]); u != "" {
		body["User"] = u
	}
	if cp := stringValue(spec["compose_project"]); cp != "" {
		body["Labels"] = map[string]string{"com.dockwer.project": cp}
	}
	return name, image, body, nil
}

func firstNonNil(vals ...any) any {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

func (a *App) createContainerFromSpec(ctx context.Context, spec map[string]any) (ContainerCard, error) {
	name, image, body, err := buildCreateBodyFromSpec(spec)
	if err != nil {
		return ContainerCard{}, err
	}
	if err := a.ensureImage(ctx, image); err != nil {
		return ContainerCard{}, err
	}
	id, err := a.docker.CreateContainer(ctx, name, body)
	if err != nil {
		return ContainerCard{}, err
	}
	if err := a.docker.ContainerAction(ctx, id, "start"); err != nil {
		_ = a.docker.RemoveContainer(ctx, id, true)
		return ContainerCard{}, err
	}
	cards, err := a.syncContainers(ctx)
	if err != nil {
		return ContainerCard{}, err
	}
	var found *ContainerCard
	for i := range cards {
		if cards[i].ID == shortID(id) || cards[i].Name == name {
			cp := cards[i]
			found = &cp
			break
		}
	}
	if found == nil {
		found = &ContainerCard{ID: shortID(id), Name: name, Image: image}
	}
	a.mu.Lock()
	for i := range a.state.Containers {
		if a.state.Containers[i].ID == shortID(id) || a.state.Containers[i].Name == name {
			applyMetadataToCard(&a.state.Containers[i], spec)
			*found = a.state.Containers[i]
			break
		}
	}
	_ = a.saveLocked()
	a.mu.Unlock()
	return *found, nil
}

func applyMetadataToCard(card *ContainerCard, settings map[string]any) {
	if v, ok := settings["title"]; ok {
		card.Title = stringValue(v)
		if card.Title == "" {
			card.Title = card.Name
		}
	}
	if v, ok := settings["access_url"]; ok {
		s := stringValue(v)
		card.AccessURL = &s
	}
	if v, ok := settings["internal_url"]; ok {
		s := stringValue(v)
		card.InternalURL = &s
	}
	if v, ok := settings["show_on_homepage"]; ok {
		card.ShowOnHomepage = boolValue(v, true)
	}
	if v, ok := settings["open_in_new_tab"]; ok {
		card.OpenInNewTab = boolValue(v, true)
	}
	if v, ok := settings["priority"]; ok {
		if n := int(numberValue(v)); n > 0 {
			card.Priority = n
		}
	}
	if v, ok := settings["group_id"]; ok {
		if v == nil || v == "" {
			card.GroupID = nil
			card.GroupName = nil
		} else {
			id := int(numberValue(v))
			card.GroupID = &id
		}
	}
	if v, ok := settings["icon_type"]; ok {
		typ := stringValue(v)
		val := strings.TrimSpace(stringValue(settings["icon_value"]))
		if typ == "none" || val == "" {
			card.IconURL = nil
		} else if typ == "remote" {
			card.IconURL = &val
		} else if typ == "local" {
			base := filepath.Base(val)
			card.IconURL = &base
		}
	} else if v, ok := settings["icon_url"]; ok {
		if v == nil {
			card.IconURL = nil
		} else {
			s := stringValue(v)
			card.IconURL = &s
		}
	}
}

func (a *App) attachGroupName(card *ContainerCard) {
	if card.GroupID == nil {
		card.GroupName = nil
		return
	}
	if g := a.getGroup(*card.GroupID); g != nil {
		s := g.GroupName
		card.GroupName = &s
	}
}

func (a *App) allMetadata() []any {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]any, 0, len(a.state.Containers)+len(a.state.CustomCards))
	for _, c := range a.state.Containers {
		cc := c
		if g := a.getGroupPtrUnsafe(cc.GroupID); g != nil {
			s := g.GroupName
			cc.GroupName = &s
		}
		out = append(out, cc)
	}
	for _, c := range a.state.CustomCards {
		if g := a.getGroupPtrUnsafe(c.GroupID); g != nil {
			c.GroupName = g.GroupName
		}
		out = append(out, c)
	}
	return out
}

func (a *App) getGroupPtrUnsafe(id *int) *Group {
	if id == nil {
		return nil
	}
	for i := range a.state.Groups {
		if a.state.Groups[i].ID == *id {
			return &a.state.Groups[i]
		}
	}
	return nil
}

// ------------------------- image / network / volume runtime -------------------------

type ImageItem struct {
	ID         string   `json:"id"`
	FullID     string   `json:"full_id"`
	Name       string   `json:"name"`
	Tag        string   `json:"tag"`
	Tags       []string `json:"tags"`
	Size       int64    `json:"size"`
	InUse      bool     `json:"in_use"`
	Created    string   `json:"created"`
	SizeFormat string   `json:"size_format"`
}

func imageParts(ref string) (string, string) {
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon > lastSlash {
		return ref[:lastColon], ref[lastColon+1:]
	}
	return ref, "latest"
}

func (a *App) listImages(ctx context.Context) ([]ImageItem, error) {
	imgs, err := a.docker.ListImages(ctx)
	if err != nil {
		return nil, err
	}
	rawContainers, _ := a.docker.ListContainersRaw(ctx, true)
	used := map[string]bool{}
	for _, c := range rawContainers {
		used[c.ImageID] = true
	}
	out := make([]ImageItem, 0, len(imgs))
	for _, im := range imgs {
		tags := []string{}
		for _, t := range im.RepoTags {
			if t != "" && t != "<none>:<none>" {
				tags = append(tags, t)
			}
		}
		primary := "<none>:<none>"
		if len(tags) > 0 {
			primary = tags[0]
		}
		name, tag := imageParts(primary)
		sizeFormat := humanBytes(uint64(im.Size))
		if im.Size >= 1024*1024 {
			sizeFormat = fmt.Sprintf("%d Mb", im.Size/(1024*1024))
		}
		out = append(out, ImageItem{
			ID: shortID(im.ID), FullID: im.ID, Name: name, Tag: tag, Tags: tags,
			Size: im.Size, InUse: used[im.ID],
			Created:    time.Unix(im.Created, 0).UTC().Format("2006-01-02 15:04:05"),
			SizeFormat: sizeFormat,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out, nil
}

func (a *App) removeImage(ctx context.Context, id string, force bool) (bool, error) {
	err := a.docker.RemoveImage(ctx, id, force)
	if err != nil {
		if he, ok := err.(*HTTPError); ok && he.Status == 409 && !force {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

type NetworkItem struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Driver        string            `json:"driver"`
	Scope         string            `json:"scope"`
	Subnet        string            `json:"subnet"`
	Gateway       string            `json:"gateway"`
	IPv6          bool              `json:"ipv6"`
	Internal      bool              `json:"internal"`
	ContainersCnt int               `json:"containers_count"`
	Containers    []string          `json:"containers"`
	Labels        map[string]string `json:"labels"`
	Created       string            `json:"created"`
	Options       map[string]string `json:"options,omitempty"`
}

func networkShape(n Network) NetworkItem {
	subnet, gateway := "-", "-"
	if len(n.IPAM.Config) > 0 {
		if n.IPAM.Config[0].Subnet != "" {
			subnet = n.IPAM.Config[0].Subnet
		}
		if n.IPAM.Config[0].Gateway != "" {
			gateway = n.IPAM.Config[0].Gateway
		}
	}
	containers := []string{}
	for _, c := range n.Containers {
		id := c.ID
		if id == "" {
			id = c.Name
		}
		if id != "" {
			containers = append(containers, id)
		}
	}
	created := n.Created
	if created == "" {
		created = zeroTime
	}
	labels := n.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	return NetworkItem{
		ID: n.ID, Name: n.Name, Driver: n.Driver, Scope: firstNonEmpty(n.Scope, "local"),
		Subnet: subnet, Gateway: gateway, IPv6: n.EnableIPv6, Internal: n.Internal,
		ContainersCnt: len(containers), Containers: containers, Labels: labels,
		Created: created, Options: n.Options,
	}
}

func (a *App) listNetworks(ctx context.Context) ([]NetworkItem, error) {
	nets, err := a.docker.ListNetworks(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]NetworkItem, 0, len(nets))
	for _, n := range nets {
		if n.Created == "" {
			if full, err := a.docker.InspectNetwork(ctx, n.ID); err == nil {
				n = full
			}
		}
		out = append(out, networkShape(n))
	}
	return out, nil
}

func (a *App) removeNetwork(ctx context.Context, idOrName string) error {
	n, err := a.docker.InspectNetwork(ctx, idOrName)
	if err != nil {
		return err
	}
	if n.Name == "bridge" || n.Name == "host" || n.Name == "none" {
		return &HTTPError{Status: 400, Message: "不能删除 Docker 内置网络 " + n.Name}
	}
	return a.docker.RemoveNetwork(ctx, n.ID)
}

type VolumeContainer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type VolumeItem struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Mountpoint string            `json:"mountpoint"`
	Created    string            `json:"created"`
	Labels     map[string]string `json:"labels"`
	Options    map[string]string `json:"options"`
	Scope      string            `json:"scope"`
	Size       uint64            `json:"size"`
	Containers []VolumeContainer `json:"containers"`
}

func (a *App) volumeContainers(ctx context.Context) map[string][]VolumeContainer {
	out := map[string][]VolumeContainer{}
	rawList, err := a.docker.ListContainersRaw(ctx, true)
	if err != nil {
		return out
	}
	for _, r := range rawList {
		in, err := a.docker.InspectContainer(ctx, r.ID)
		if err != nil {
			continue
		}
		for _, mv := range anySlice(in["Mounts"]) {
			m := mapValue(mv)
			if stringValue(m["Type"]) != "volume" {
				continue
			}
			name := stringValue(m["Name"])
			if name == "" {
				continue
			}
			out[name] = append(out[name], VolumeContainer{ID: r.ID, Name: rawContainerName(r)})
		}
	}
	return out
}

func volumeItem(v Volume, containers []VolumeContainer, includeSize bool) VolumeItem {
	item := VolumeItem{
		ID: v.Name, Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint,
		Created: firstNonEmpty(v.CreatedAt, zeroTime), Labels: v.Labels, Options: v.Options,
		Scope: firstNonEmpty(v.Scope, "local"), Containers: containers,
	}
	if includeSize {
		item.Size = 0
	}
	if item.Containers == nil {
		item.Containers = []VolumeContainer{}
	}
	return item
}

func (a *App) listVolumes(ctx context.Context) ([]VolumeItem, error) {
	vols, err := a.docker.ListVolumes(ctx)
	if err != nil {
		return nil, err
	}
	cMap := a.volumeContainers(ctx)
	out := make([]VolumeItem, 0, len(vols))
	for _, v := range vols {
		out = append(out, volumeItem(v, cMap[v.Name], true))
	}
	return out, nil
}

func (a *App) inspectVolume(ctx context.Context, name string) (VolumeItem, error) {
	v, err := a.docker.InspectVolume(ctx, name)
	if err != nil {
		return VolumeItem{}, err
	}
	cMap := a.volumeContainers(ctx)
	return volumeItem(v, cMap[v.Name], false), nil
}

func (a *App) pruneVolumes(ctx context.Context) (int, uint64, error) {
	deleted, reclaimed, err := a.docker.PruneVolumes(ctx)
	if err != nil && len(deleted) == 0 {
		return 0, 0, err
	}
	deletedSet := map[string]bool{}
	for _, n := range deleted {
		deletedSet[n] = true
	}
	vols, _ := a.docker.ListVolumes(ctx)
	cMap := a.volumeContainers(ctx)
	count := len(deleted)
	for _, v := range vols {
		if deletedSet[v.Name] || len(cMap[v.Name]) > 0 {
			continue
		}
		if err := a.docker.RemoveVolume(ctx, v.Name, false); err == nil {
			count++
		}
	}
	return count, reclaimed, nil
}

// ------------------------- recreate / settings / tasks -------------------------

var hostConfigKeys = []string{
	"Binds", "NetworkMode", "RestartPolicy", "Privileged", "Memory", "MemorySwap", "CpuShares",
	"NanoCpus", "CpuPeriod", "CpuQuota", "CpusetCpus", "CpusetMems", "Devices", "Dns", "DnsOptions",
	"DnsSearch", "ExtraHosts", "CapAdd", "CapDrop", "SecurityOpt", "ReadonlyRootfs", "ShmSize", "Tmpfs",
	"Ulimits", "LogConfig", "PortBindings", "AutoRemove", "Init", "PidMode", "IpcMode", "UTSMode",
	"UsernsMode", "Runtime", "Sysctls", "Mounts", "VolumesFrom", "GroupAdd", "OomKillDisable",
	"OomScoreAdj", "PidsLimit", "StorageOpt", "CgroupParent", "CgroupnsMode", "Isolation",
}

func buildCreateBodyFromInspect(inspect map[string]any, changes map[string]any, newImage, targetName string) map[string]any {
	cfg := mapValue(inspect["Config"])
	if cfg == nil {
		cfg = map[string]any{}
	}
	hc := mapValue(inspect["HostConfig"])
	if hc == nil {
		hc = map[string]any{}
	}
	hostConfig := map[string]any{}
	for _, k := range hostConfigKeys {
		if v, ok := hc[k]; ok && v != nil && v != "" {
			hostConfig[k] = v
		}
	}
	env := anySlice(cfg["Env"])
	if v, ok := changes["env"]; ok {
		env = anySlice(v)
	}
	binds := anySlice(hc["Binds"])
	if v, ok := changes["binds"]; ok {
		binds = anySlice(v)
		delete(hostConfig, "Mounts")
	}
	portBindings := mapValue(hc["PortBindings"])
	if pb, ok := changes["portBindings"].(map[string]any); ok {
		portBindings = pb
	}
	if portBindings == nil {
		portBindings = map[string]any{}
	}
	networkMode := firstNonEmpty(stringValue(hc["NetworkMode"]), "bridge")
	if v := stringValue(changes["networkMode"]); v != "" {
		networkMode = v
	}
	hostConfig["Binds"] = binds
	hostConfig["PortBindings"] = portBindings
	hostConfig["NetworkMode"] = networkMode
	var networkingConfig map[string]any
	if _, netChanged := changes["networkMode"]; !netChanged && networkMode != "host" && networkMode != "none" && !strings.HasPrefix(networkMode, "container:") {
		if nets := mapValue(mapValue(inspect["NetworkSettings"])["Networks"]); len(nets) > 0 {
			primary := networkMode
			if primary == "default" {
				primary = "bridge"
			}
			if ep := mapValue(nets[primary]); ep != nil {
				epCfg := endpointConfigFromInspect(ep, shortID(stringValue(inspect["Id"])))
				networkingConfig = map[string]any{
					"EndpointsConfig": map[string]any{primary: epCfg},
				}
			}
		}
	}
	if v, ok := changes["restartPolicy"]; ok {
		hostConfig["RestartPolicy"] = v
	}
	if v, ok := changes["privileged"]; ok {
		hostConfig["Privileged"] = v
	}
	if v, ok := changes["memory"]; ok {
		hostConfig["Memory"] = v
		if numberValue(v) > 0 {
			hostConfig["MemorySwap"] = -1
		} else {
			hostConfig["MemorySwap"] = 0
		}
	} else if numberValue(hostConfig["Memory"]) > 0 {
		hostConfig["MemorySwap"] = -1
	}
	if v, ok := changes["cpuShares"]; ok {
		hostConfig["CpuShares"] = v
	}
	if v, ok := changes["nanoCpus"]; ok {
		hostConfig["NanoCpus"] = v
	}
	exposed := map[string]any{}
	for k := range portBindings {
		exposed[k] = map[string]any{}
	}
	if len(exposed) == 0 {
		if e, ok := cfg["ExposedPorts"].(map[string]any); ok {
			exposed = e
		}
	}
	image := newImage
	if image == "" {
		image = stringValue(cfg["Image"])
	}
	body := map[string]any{
		"Image": image, "Env": env, "HostConfig": hostConfig,
	}
	if targetName != "" {
		body["__name"] = targetName
	}
	for _, k := range []string{"Cmd", "Entrypoint", "WorkingDir", "User", "Hostname", "Domainname", "Tty", "OpenStdin", "AttachStdin", "AttachStdout", "AttachStderr", "StopSignal", "StopTimeout", "Labels", "Healthcheck", "Volumes"} {
		if v, ok := cfg[k]; ok && v != nil {
			body[k] = v
		}
	}
	if v, ok := changes["cmd"]; ok {
		if v == nil {
			delete(body, "Cmd")
		} else {
			body["Cmd"] = v
		}
	}
	if len(exposed) > 0 {
		body["ExposedPorts"] = exposed
	}
	if len(networkingConfig) > 0 {
		body["NetworkingConfig"] = networkingConfig
	}
	return body
}

func endpointConfigFromInspect(ep map[string]any, oldShortID string) map[string]any {
	cfg := map[string]any{}
	if ipam := mapValue(ep["IPAMConfig"]); len(ipam) > 0 {
		cfg["IPAMConfig"] = cloneMap(ipam)
	}
	if aliases := stringSlice(ep["Aliases"]); len(aliases) > 0 {
		filtered := make([]string, 0, len(aliases))
		for _, a := range aliases {
			if a != "" && a != oldShortID {
				filtered = append(filtered, a)
			}
		}
		if len(filtered) > 0 {
			cfg["Aliases"] = filtered
		}
	}
	if links := stringSlice(ep["Links"]); len(links) > 0 {
		cfg["Links"] = links
	}
	return cfg
}

func (a *App) recreateContainer(ctx context.Context, inspect map[string]any, changes map[string]any, newImage, targetName string, keepOld bool) (string, error) {
	oldName := inspectName(inspect)
	if targetName == "" {
		targetName = oldName
	}
	fullID := stringValue(inspect["Id"])
	wasRunning := inspectRunning(inspect)
	body := buildCreateBodyFromInspect(inspect, changes, newImage, targetName)
	delete(body, "__name")
	stamp := strconv.FormatInt(time.Now().UnixNano(), 36)
	backupName := oldName + "-dw-old-" + stamp[len(stamp)-6:]
	if len(backupName) > 63 {
		backupName = backupName[:63]
	}
	if wasRunning {
		if err := a.docker.ContainerAction(ctx, fullID, "stop"); err != nil {
			return "", err
		}
	}
	if err := a.docker.RenameContainer(ctx, fullID, backupName); err != nil {
		if wasRunning {
			_ = a.docker.ContainerAction(ctx, fullID, "start")
		}
		return "", err
	}
	newID, err := a.docker.CreateContainer(ctx, targetName, body)
	if err != nil {
		_ = a.docker.RenameContainer(ctx, fullID, oldName)
		if wasRunning {
			_ = a.docker.ContainerAction(ctx, fullID, "start")
		}
		return "", err
	}
	if extraNets, ok := changes["networks"].([]string); ok && len(extraNets) > 1 {
		for _, netName := range extraNets[1:] {
			if netName != "" && netName != extraNets[0] && netName != "host" && netName != "none" {
				_ = a.docker.ConnectNetwork(ctx, netName, newID, nil)
			}
		}
	} else if _, netChanged := changes["networkMode"]; !netChanged {
		primary := firstNonEmpty(stringValue(mapValue(inspect["HostConfig"])["NetworkMode"]), "bridge")
		if primary == "default" {
			primary = "bridge"
		}
		if primary != "host" && primary != "none" && !strings.HasPrefix(primary, "container:") {
			if nets := mapValue(mapValue(inspect["NetworkSettings"])["Networks"]); len(nets) > 1 {
				for netName, rawEP := range nets {
					if netName == primary || netName == "host" || netName == "none" {
						continue
					}
					if ep := mapValue(rawEP); ep != nil {
						_ = a.docker.ConnectNetwork(ctx, netName, newID, endpointConfigFromInspect(ep, shortID(fullID)))
					}
				}
			}
		}
	}
	if wasRunning {
		if err := a.docker.ContainerAction(ctx, newID, "start"); err != nil {
			_ = a.docker.RemoveContainer(ctx, newID, true)
			_ = a.docker.RenameContainer(ctx, fullID, oldName)
			if wasRunning {
				_ = a.docker.ContainerAction(ctx, fullID, "start")
			}
			return "", err
		}
	}
	if !keepOld {
		_ = a.docker.RemoveContainer(ctx, fullID, true)
	}
	return shortID(newID), nil
}

func (a *App) updateContainerSettings(ctx context.Context, idOrName string, b map[string]any) (map[string]any, error) {
	fullID, inspect, err := a.resolveContainer(ctx, idOrName)
	if err != nil {
		return nil, err
	}
	oldName := inspectName(inspect)
	oldCard := a.findCard(oldName)
	var saved *ContainerCard
	if oldCard != nil {
		cp := *oldCard
		saved = &cp
	}
	newName := oldName
	if v, ok := b["container_name"]; ok {
		newName = strings.TrimSpace(stringValue(v))
	} else if v, ok := b["new_name"]; ok {
		newName = strings.TrimSpace(stringValue(v))
	}
	if newName != oldName && newName != "" {
		rawList, _ := a.docker.ListContainersRaw(ctx, true)
		for _, r := range rawList {
			if rawContainerName(r) == newName {
				return nil, &HTTPError{Status: 409, Message: "容器名称已存在"}
			}
		}
	}
	runtimeKeys := []string{"container_name", "auto_start", "restart_policy", "resource_limit", "ports", "volumes", "environment", "privileged", "networks", "network", "command"}
	runtimeChange := false
	for _, k := range runtimeKeys {
		if _, ok := b[k]; ok {
			runtimeChange = true
			break
		}
	}
	if (runtimeChange || (newName != "" && newName != oldName)) && a.selfProtected(inspect, fullID) {
		return nil, &HTTPError{Status: 400, Message: "不能在面板内重建或修改 DockWer 自身容器的运行配置，请在宿主机上操作"}
	}
	applyMetaToState := func(newID string) {
		a.mu.Lock()
		defer a.mu.Unlock()
		for i := range a.state.Containers {
			c := &a.state.Containers[i]
			if (newID != "" && c.ID == newID) || c.Name == newName {
				if saved != nil {
					c.AccessURL, c.InternalURL, c.IconURL, c.GroupID, c.GroupName, c.HasUpdate = saved.AccessURL, saved.InternalURL, saved.IconURL, saved.GroupID, saved.GroupName, saved.HasUpdate
					if saved.Title != "" {
						c.Title = saved.Title
					}
					c.ShowOnHomepage, c.OpenInNewTab, c.Priority = saved.ShowOnHomepage, saved.OpenInNewTab, saved.Priority
				}
				prevGroup := c.GroupID
				applyMetadataToCard(c, b)
				a.attachGroupName(c)
				if _, ok := b["group_id"]; ok && (prevGroup == nil || c.GroupID == nil || *prevGroup != *c.GroupID) {
					c.Priority = 1
				}
				if newName != oldName && oldCard != nil && c.Title == oldName {
					c.Title = newName
				}
				break
			}
		}
		if newName != oldName {
			for i := range a.state.PinnedContainers {
				if a.state.PinnedContainers[i].Title == oldName {
					a.state.PinnedContainers[i].Title = newName
				}
			}
		}
		_ = a.saveLocked()
	}
	if runtimeChange {
		changes := map[string]any{}
		if v, ok := b["auto_start"]; ok {
			name := "no"
			if boolValue(v, false) {
				name = "always"
			}
			changes["restartPolicy"] = map[string]any{"Name": name}
		}
		if v, ok := b["restart_policy"]; ok {
			changes["restartPolicy"] = map[string]any{"Name": stringValue(v)}
		}
		if rv, ok := b["resource_limit"].(map[string]any); ok {
			if v, ok := rv["memory_limit"]; ok {
				if n := numberValue(v); n >= 0 {
					changes["memory"] = uint64(n * 1024 * 1024)
				}
			}
			if v, ok := rv["cpu_weight"]; ok {
				if n := numberValue(v); n >= 0 {
					changes["cpuShares"] = int64(n)
				}
			}
			if v, ok := rv["cpu_limit"]; ok {
				if n := numberValue(v); n >= 0 {
					changes["nanoCpus"] = int64(n * 1e9)
				}
			}
		}
		if pv, ok := b["ports"].([]any); ok {
			existingPB := mapValue(mapValue(inspect["HostConfig"])["PortBindings"])
			pb := map[string]any{}
			for _, x := range pv {
				p := mapValue(x)
				cp := strconv.Itoa(int(numberValue(firstNonNil(p["container_port"], p["containerPort"]))))
				if numberValue(firstNonNil(p["container_port"], p["containerPort"])) == 0 {
					cp = stringValue(firstNonNil(p["container_port"], p["containerPort"]))
				}
				if cp == "" {
					continue
				}
				hp := strconv.Itoa(int(numberValue(firstNonNil(p["host_port"], p["hostPort"]))))
				if numberValue(firstNonNil(p["host_port"], p["hostPort"])) == 0 {
					hp = stringValue(firstNonNil(p["host_port"], p["hostPort"]))
				}
				key := cp + "/" + strings.ToLower(firstNonEmpty(stringValue(p["protocol"]), "tcp"))
				if hp != "" && hp != "0" {
					hostIP := strings.TrimSpace(firstNonEmpty(stringValue(p["host_ip"]), stringValue(p["hostIp"]), stringValue(p["ip"])))
					if hostIP == "" && existingPB != nil {
						if curBindings := anySlice(existingPB[key]); len(curBindings) > 0 {
							hostIP = strings.TrimSpace(stringValue(mapValue(curBindings[0])["HostIp"]))
						}
					}
					if hostIP == "" {
						hostIP = "0.0.0.0"
					}
					pb[key] = []any{map[string]any{"HostIp": hostIP, "HostPort": hp}}
				} else {
					pb[key] = []any{}
				}
			}
			changes["portBindings"] = pb
		}
		if vv, ok := b["volumes"].([]any); ok {
			binds := make([]any, 0, len(vv))
			for _, x := range vv {
				v := mapValue(x)
				src := firstNonEmpty(stringValue(v["host_path"]), stringValue(v["hostPath"]), stringValue(v["source"]))
				dst := firstNonEmpty(stringValue(v["container_path"]), stringValue(v["containerPath"]), stringValue(v["destination"]))
				if src == "" || dst == "" {
					continue
				}
				perm := stringValue(v["permission"])
				mode := "rw"
				if perm == "只读" || perm == "ro" || boolValue(v["read_only"], false) || boolValue(v["readOnly"], false) {
					mode = "ro"
				}
				binds = append(binds, src+":"+dst+":"+mode)
			}
			changes["binds"] = binds
		}
		if ev, ok := b["environment"].([]any); ok {
			env := make([]any, 0, len(ev))
			for _, x := range ev {
				if s, ok := x.(string); ok {
					env = append(env, s)
				} else if em := mapValue(x); em != nil {
					if k := stringValue(em["key"]); k != "" {
						env = append(env, k+"="+stringValue(em["value"]))
					}
				}
			}
			changes["env"] = env
		}
		if v, ok := b["privileged"]; ok {
			changes["privileged"] = boolValue(v, false)
		}
		if nets := stringSlice(b["networks"]); len(nets) > 0 {
			changes["networkMode"] = nets[0]
			changes["networks"] = nets
		} else if n := stringValue(b["network"]); n != "" {
			changes["networkMode"] = n
		}
		if v, ok := b["command"]; ok {
			cmd := strings.TrimSpace(stringValue(v))
			if cmd == "" {
				changes["cmd"] = nil
			} else {
				arr := tokenizeShell(cmd)
				anyArr := make([]any, len(arr))
				for i := range arr {
					anyArr[i] = arr[i]
				}
				changes["cmd"] = anyArr
			}
		}
		newID, err := a.recreateContainer(ctx, inspect, changes, "", newName, false)
		if err != nil {
			return nil, err
		}
		if _, err := a.syncContainers(ctx); err != nil {
			return nil, err
		}
		applyMetaToState(newID)
		return map[string]any{"new_id": newID, "new_name": newName}, nil
	}
	if newName != oldName && newName != "" {
		if err := a.docker.RenameContainer(ctx, fullID, newName); err != nil {
			return nil, err
		}
	}
	applyMetaToState(shortID(fullID))
	return map[string]any{"new_id": shortID(fullID), "new_name": newName}, nil
}

func (a *App) startDockerRunTask(command string) (*Task, error) {
	original := strings.TrimSpace(command)
	if original == "" {
		return nil, &HTTPError{Status: 400, Message: "请输入 Docker Run 命令"}
	}
	tokens := tokenizeShell(original)
	if len(tokens) > 0 && tokens[0] == "docker" {
		tokens = tokens[1:]
	}
	if len(tokens) > 0 && tokens[0] == "container" {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 || tokens[0] != "run" {
		return nil, &HTTPError{Status: 400, Message: `命令格式不正确，应以 "docker run" 开头`}
	}
	tokens = tokens[1:]
	args := []string{"run"}
	hasDetach := false
	hasImage := false
	valueOpts := map[string]bool{
		"-p": true, "--publish": true, "-v": true, "--volume": true, "--mount": true,
		"-e": true, "--env": true, "--env-file": true, "--name": true, "--restart": true,
		"--network": true, "--net": true, "--hostname": true, "-h": true, "-u": true, "--user": true,
		"-w": true, "--workdir": true, "-m": true, "--memory": true, "--memory-swap": true,
		"--memory-reservation": true, "--cpus": true, "--cpu-shares": true, "-c": true,
		"--cpu-quota": true, "--cpu-period": true, "--cpuset-cpus": true, "-l": true, "--label": true,
		"--label-file": true, "--entrypoint": true, "--cap-add": true, "--cap-drop": true,
		"--device": true, "--dns": true, "--dns-search": true, "--dns-option": true,
		"--add-host": true, "--log-driver": true, "--log-opt": true, "--pull": true,
		"--platform": true, "--pid": true, "--ipc": true, "--uts": true, "--userns": true,
		"--cgroupns": true, "--shm-size": true, "--tmpfs": true, "--ulimit": true,
		"--security-opt": true, "--sysctl": true, "--volumes-from": true, "--group-add": true,
		"--stop-signal": true, "--stop-timeout": true, "--health-cmd": true,
		"--health-interval": true, "--health-timeout": true, "--health-retries": true,
		"--health-start-period": true, "--runtime": true, "--gpus": true, "--pids-limit": true,
		"--mac-address": true, "--ip": true, "--ip6": true, "--link": true, "--expose": true,
		"--cidfile": true, "--domainname": true, "--isolation": true, "-a": true, "--attach": true,
	}
	skipNext := false
	for _, t := range tokens {
		if !hasImage && skipNext {
			skipNext = false
			args = append(args, t)
			continue
		}
		if !hasImage {
			if t == "-it" || t == "-ti" || t == "-i" || t == "-t" || t == "--interactive" || t == "--tty" {
				continue
			}
			if t == "-d" || t == "--detach" || strings.HasPrefix(t, "--detach=") {
				hasDetach = true
				args = append(args, t)
				continue
			}
			if valueOpts[t] {
				args = append(args, t)
				skipNext = true
				continue
			}
			if strings.HasPrefix(t, "-") {
				args = append(args, t)
				continue
			}
			hasImage = true
			args = append(args, t)
			continue
		}
		args = append(args, t)
	}
	if !hasImage {
		return nil, &HTTPError{Status: 400, Message: "未找到镜像名称"}
	}
	if !hasDetach {
		args = append([]string{"run", "-d"}, args[1:]...)
	}
	task := a.tasks.Create("docker_run_create", map[string]any{"command": original})
	go func() {
		defer func() {
			if r := recover(); r != nil {
				a.tasks.Finish(task.ID, "failed", fmt.Errorf("panic: %v", r), "")
			}
		}()
		a.tasks.Log(task.ID, "任务开始执行...")
		a.tasks.Log(task.ID, "开始执行命令: "+original)
		a.tasks.Progress(task.ID, 10, "正在执行命令...")
		res := a.tasks.Spawn(task.ID, "docker", args, "", nil, nil, nil)
		if res.Code == 0 {
			a.tasks.Log(task.ID, "任务执行完成")
			_, _ = a.syncContainers(context.Background())
			a.tasks.Finish(task.ID, "completed", nil, "命令执行完成")
		} else {
			msg := "命令执行失败"
			if res.Err != nil {
				msg = res.Err.Error()
			}
			a.tasks.Finish(task.ID, "failed", errors.New(msg), "")
		}
	}()
	return task, nil
}

func (a *App) startImagePullTask(ref string) (*Task, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, &HTTPError{Status: 400, Message: "请输入镜像名称"}
	}
	task := a.tasks.Create("image_pull", map[string]any{"imageRef": ref})
	go func() {
		defer func() {
			if r := recover(); r != nil {
				a.tasks.Finish(task.ID, "failed", fmt.Errorf("panic: %v", r), "")
			}
		}()
		a.tasks.Log(task.ID, "任务开始执行...")
		a.tasks.Log(task.ID, "开始拉取镜像: "+ref)
		a.tasks.Progress(task.ID, 10, "正在连接 Docker Registry...")
		res := a.tasks.Spawn(task.ID, "docker", []string{"pull", ref}, "", nil, nil, nil)
		if res.Code == 0 {
			a.tasks.Log(task.ID, "镜像拉取成功")
			a.tasks.Log(task.ID, "任务执行完成")
			a.tasks.Finish(task.ID, "completed", nil, "镜像拉取完成")
		} else {
			msg := "镜像拉取失败"
			if res.Err != nil {
				msg = res.Err.Error()
			}
			a.tasks.Finish(task.ID, "failed", errors.New(msg), "")
		}
	}()
	return task, nil
}

func (a *App) startContainerUpdateTask(ctx context.Context, idOrName string, body map[string]any) (*Task, error) {
	_, inspect, err := a.resolveContainer(ctx, idOrName)
	if err != nil {
		return nil, err
	}
	if a.selfProtected(inspect, stringValue(inspect["Id"])) {
		return nil, &HTTPError{Status: 400, Message: "不能通过网页更新 DockWer 自身容器，请在宿主机或 Compose 页面外部命令更新"}
	}
	targetImage := strings.TrimSpace(stringValue(body["target_image"]))
	if targetImage == "" {
		targetImage = stringValue(mapValue(inspect["Config"])["Image"])
	}
	if targetImage == "" {
		return nil, &HTTPError{Status: 400, Message: "缺少目标镜像"}
	}
	pull := true
	if v, ok := body["pull_image"].(bool); ok && !v {
		pull = false
	}
	keepOld := false
	if v, ok := body["remove_old"].(bool); ok && !v {
		keepOld = true
	}
	notify := true
	if v, ok := body["notify"].(bool); ok {
		notify = v
	}
	task := a.tasks.Create("container_update", nil)
	containerName := inspectName(inspect)
	oldImageID := stringValue(inspect["Image"])
	a.mu.RLock()
	cleanOldImages := boolValue(mapValue(a.state.Settings["docker_settings"])["clean_images_after_update"], false)
	a.mu.RUnlock()
	if notify {
		go a.notifyTelegram(fmt.Sprintf("🔄 开始更新容器 %s\n镜像: %s", containerName, targetImage))
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				a.tasks.Finish(task.ID, "failed", fmt.Errorf("panic: %v", r), "")
			}
		}()
		if pull {
			a.tasks.Log(task.ID, "开始拉取镜像: "+targetImage)
			res := a.tasks.Spawn(task.ID, "docker", []string{"pull", targetImage}, "", nil, nil, nil)
			if res.Code != 0 {
				msg := "拉取镜像失败"
				if res.Err != nil {
					msg = res.Err.Error()
				}
				a.tasks.Finish(task.ID, "failed", errors.New(msg), "")
				if notify {
					go a.notifyTelegram(fmt.Sprintf("❌ 容器更新失败: %s\n错误: %s", containerName, msg))
				}
				return
			}
		}
		a.tasks.Progress(task.ID, 65, "正在重建容器...")
		a.tasks.Log(task.ID, fmt.Sprintf("更新容器 %s: %s -> %s", containerName, stringValue(mapValue(inspect["Config"])["Image"]), targetImage))
		// The HTTP request context is canceled as soon as the task id is
		// returned; background work must outlive that request.
		newID, err := a.recreateContainer(context.Background(), inspect, map[string]any{}, targetImage, "", keepOld)
		if err != nil {
			a.tasks.Finish(task.ID, "failed", err, "")
			if notify {
				go a.notifyTelegram(fmt.Sprintf("❌ 容器更新失败: %s\n错误: %s", containerName, err.Error()))
			}
			return
		}
		a.tasks.Log(task.ID, "容器更新完成")
		_, _ = a.syncContainers(context.Background())
		a.clearContainerUpdateFlag(containerName, newID, targetImage)
		if cleanOldImages && oldImageID != "" {
			if newInspect, ierr := a.docker.InspectContainer(context.Background(), newID); ierr == nil {
				if newImageID := stringValue(newInspect["Image"]); newImageID != "" && newImageID != oldImageID {
					if rerr := a.docker.RemoveImage(context.Background(), oldImageID, false); rerr == nil {
						a.tasks.Log(task.ID, "已清理旧镜像: "+shortID(oldImageID))
					}
				}
			}
		}
		a.tasks.Finish(task.ID, "completed", nil, "容器更新完成")
		if notify {
			go a.notifyTelegram(fmt.Sprintf("✅ 容器更新成功: %s\n镜像: %s", containerName, targetImage))
		}
	}()
	return task, nil
}

func (a *App) containerToCompose(inspect map[string]any) map[string]any {
	cfg := mapValue(inspect["Config"])
	hc := mapValue(inspect["HostConfig"])
	name := inspectName(inspect)
	serviceName := strings.TrimLeft(name, "-.")
	var b strings.Builder
	for _, ch := range serviceName {
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '.' || ch == '-' {
			b.WriteRune(ch)
		} else {
			b.WriteRune('_')
		}
	}
	if b.Len() == 0 {
		b.WriteString("service")
	}
	service := map[string]any{"image": stringValue(cfg["Image"]), "container_name": name}
	if ep := anySlice(cfg["Entrypoint"]); len(ep) > 0 {
		service["entrypoint"] = ep
	}
	if cmd := anySlice(cfg["Cmd"]); len(cmd) > 0 {
		service["command"] = cmd
	}
	envMap := map[string]string{}
	for _, ev := range anySlice(cfg["Env"]) {
		s := stringValue(ev)
		if i := strings.Index(s, "="); i > 0 {
			envMap[s[:i]] = s[i+1:]
		}
	}
	if len(envMap) > 0 {
		service["environment"] = envMap
	}
	var ports []string
	if pb := mapValue(hc["PortBindings"]); pb != nil {
		for cport, vals := range pb {
			for _, vv := range anySlice(vals) {
				v := mapValue(vv)
				hp := stringValue(v["HostPort"])
				if hp == "" {
					continue
				}
				ip := stringValue(v["HostIp"])
				prefix := ""
				if ip != "" && ip != "0.0.0.0" && ip != "::" {
					prefix = ip + ":"
				}
				ports = append(ports, prefix+hp+":"+cport)
			}
		}
	}
	sort.Strings(ports)
	if len(ports) > 0 {
		service["ports"] = ports
	}
	if binds := stringSlice(hc["Binds"]); len(binds) > 0 {
		service["volumes"] = binds
	}
	restart := "no"
	if rp := mapValue(hc["RestartPolicy"]); rp != nil {
		restart = firstNonEmpty(stringValue(rp["Name"]), "no")
	}
	service["restart"] = restart
	doc := map[string]any{"services": map[string]any{b.String(): service}}
	raw, _ := yaml.Marshal(doc)
	// yaml.v3 emits `restart: "no"` when needed.
	return map[string]any{"compose_content": string(raw), "container_id": shortID(stringValue(inspect["Id"])), "name": name}
}

// Keep runtime imported for OS-specific portability checks in future helpers.
var _ = runtime.GOOS
var _ = json.Marshal
