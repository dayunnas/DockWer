package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

func loginClientKey(r *http.Request) string {
	if fwd := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0]); fwd != "" {
		return fwd
	}
	if rip := strings.TrimSpace(r.Header.Get("X-Real-IP")); rip != "" {
		return rip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func (a *App) loginRateLimited(key string) bool {
	if a == nil || key == "" {
		return false
	}
	now := time.Now()
	cutoff := now.Add(-2 * time.Minute)
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	if a.loginFailures == nil {
		return false
	}
	list := a.loginFailures[key]
	kept := list[:0]
	for _, t := range list {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(a.loginFailures, key)
		return false
	}
	a.loginFailures[key] = kept
	return len(kept) >= 10
}

func (a *App) recordLoginFailure(key string) {
	if a == nil || key == "" {
		return
	}
	now := time.Now()
	cutoff := now.Add(-2 * time.Minute)
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	if a.loginFailures == nil {
		a.loginFailures = map[string][]time.Time{}
	}
	list := a.loginFailures[key]
	kept := list[:0]
	for _, t := range list {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	a.loginFailures[key] = append(kept, now)
}

func (a *App) clearLoginFailures(key string) {
	if a == nil || key == "" {
		return
	}
	a.loginMu.Lock()
	delete(a.loginFailures, key)
	a.loginMu.Unlock()
}

func (a *App) registerPublic(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		if a.nodeOnlyMode() {
			writeJSON(w, 403, map[string]any{"detail": "远程节点已禁用网页登录", "success": false, "message": "远程节点已禁用网页登录，请通过 API Token 访问"})
			return
		}
		clientKey := loginClientKey(r)
		if a.loginRateLimited(clientKey) {
			writeJSON(w, 429, map[string]any{"detail": "登录尝试过于频繁，请稍后再试", "success": false, "message": "登录尝试过于频繁，请稍后再试"})
			return
		}
		b := readBodyMap(r)
		username, password := stringValue(b["username"]), stringValue(b["password"])
		a.mu.RLock()
		wantUser, level := a.state.Auth.Username, a.state.Auth.Level
		a.mu.RUnlock()
		if username == "" || password == "" || username != wantUser || !a.checkPassword(password) {
			a.recordLoginFailure(clientKey)
			writeJSON(w, 401, map[string]any{"detail": "用户名或密码错误"})
			return
		}
		a.clearLoginFailures(clientKey)
		writeJSON(w, 200, map[string]any{"token": a.signToken(username, level), "username": username})
	})
	mux.HandleFunc("POST /api/v1/login/access-token", func(w http.ResponseWriter, r *http.Request) {
		if a.nodeOnlyMode() {
			writeJSON(w, 403, map[string]any{"detail": "远程节点已禁用网页登录", "success": false, "message": "远程节点已禁用网页登录，请通过 API Token 访问"})
			return
		}
		clientKey := loginClientKey(r)
		if a.loginRateLimited(clientKey) {
			writeJSON(w, 429, map[string]any{"detail": "登录尝试过于频繁，请稍后再试", "success": false, "message": "登录尝试过于频繁，请稍后再试"})
			return
		}
		// The browser sends a multipart FormData login; API clients may send
		// application/x-www-form-urlencoded. ParseForm alone handles only the
		// latter, so accept both encodings.
		_ = r.ParseMultipartForm(1 << 20)
		_ = r.ParseForm()
		username, password := r.FormValue("username"), r.FormValue("password")
		a.mu.RLock()
		wantUser, level := a.state.Auth.Username, a.state.Auth.Level
		a.mu.RUnlock()
		if username == "" || password == "" || username != wantUser || !a.checkPassword(password) {
			a.recordLoginFailure(clientKey)
			writeJSON(w, 401, map[string]any{"detail": "用户名或密码错误"})
			return
		}
		a.clearLoginFailures(clientKey)
		writeJSON(w, 200, map[string]any{"access_token": a.signToken(username, level), "token_type": "bearer", "username": username})
	})
	mux.HandleFunc("GET /api/v1/system/theme", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		theme := firstNonEmpty(stringValue(a.state.Settings["theme"]), "dark")
		a.mu.RUnlock()
		// The DockWer web client expects a bare theme string here. Returning
		// an object causes Vuetify to receive an invalid theme name and can
		// crash Edge/Chromium renderers.
		writeJSON(w, 200, theme)
	})
	mux.HandleFunc("GET /api/v1/system/app_version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, "DockWer "+dockWerVersion+"-go")
	})
	mux.HandleFunc("GET /api/v1/system/settings/page_settings", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		v := cloneAny(a.state.Settings["page_settings"])
		a.mu.RUnlock()
		writeJSON(w, 200, v)
	})
	mux.HandleFunc("GET /api/v1/icons/local/list", func(w http.ResponseWriter, r *http.Request) {
		writeOK(w, map[string]any{"icons": listAssetFiles(a.iconsDir, iconExts, false)}, "获取图标列表成功")
	})
	mux.HandleFunc("GET /api/v1/backgrounds/local/list", func(w http.ResponseWriter, r *http.Request) {
		list := listAssetFiles(a.backgroundsDir, bgExts, true)
		writeOK(w, map[string]any{"backgrounds": list, "files": list}, "获取背景列表成功")
	})
	mux.HandleFunc("GET /api/v1/icons/local/{name}", a.handleLocalIcon)
	mux.HandleFunc("GET /api/v1/icons/builtin/{name}", a.handleLocalIcon)
	mux.HandleFunc("GET /api/v1/backgrounds/local/{name}", a.handleLocalBackground)
}

func (a *App) handleLocalIcon(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.PathValue("name"))
	if name == "" || name == "." || name == ".." || name == "list" {
		http.NotFound(w, r)
		return
	}
	p := filepath.Join(a.iconsDir, name)
	if st, err := os.Stat(p); (err != nil || st.IsDir()) && filepath.Ext(name) == "" {
		if entries, e := os.ReadDir(a.iconsDir); e == nil {
			for _, ent := range entries {
				if !ent.IsDir() && strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name())) == name {
					p = filepath.Join(a.iconsDir, ent.Name())
					break
				}
			}
		}
	}
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		p = filepath.Join(a.iconsDir, "default.svg")
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFile(w, r, p)
}

func (a *App) handleLocalBackground(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.PathValue("name"))
	if name == "" || name == "." || name == ".." || name == "list" {
		http.NotFound(w, r)
		return
	}
	p := filepath.Join(a.backgroundsDir, name)
	if st, err := os.Stat(p); (err != nil || st.IsDir()) && filepath.Ext(name) == "" {
		if entries, e := os.ReadDir(a.backgroundsDir); e == nil {
			for _, ent := range entries {
				if !ent.IsDir() && strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name())) == name {
					p = filepath.Join(a.backgroundsDir, ent.Name())
					break
				}
			}
		}
	}
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFile(w, r, p)
}

func (a *App) registerCore(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/system/self-update", a.handleSelfUpdate)
	// ---------------- user ----------------
	mux.HandleFunc("GET /api/v1/user/info", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		u := a.state.Auth
		a.mu.RUnlock()
		avatar := ""
		if u.AvatarPath != nil && *u.AvatarPath != "" {
			avatar = "/api/v1/user/avatar"
		}
		writeOK(w, map[string]any{"avatar": avatar, "id": 1, "level": firstNonEmpty(u.Level, "Standard"), "username": u.Username}, "获取用户信息成功")
	})
	mux.HandleFunc("PUT /api/v1/user/info", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		newUsername := firstNonEmpty(stringValue(b["username"]), stringValue(b["new_username"]))
		newPassword := firstNonEmpty(stringValue(b["password"]), stringValue(b["new_password"]))
		var newHash string
		if newPassword != "" {
			if len(newPassword) < 6 {
				writeFail(w, 400, "密码长度至少为 6 位")
				return
			}
			newHash = hashPassword(newPassword)
		}
		a.mu.Lock()
		if strings.TrimSpace(newUsername) != "" {
			a.state.Auth.Username = strings.TrimSpace(newUsername)
		}
		if newHash != "" {
			a.state.Auth.PasswordHash = newHash
		}
		_ = a.saveLocked()
		u := a.state.Auth.Username
		a.mu.Unlock()
		a.log("INFO", "用户信息已更新")
		writeOK(w, map[string]any{"username": u}, "用户信息更新成功")
	})
	mux.HandleFunc("GET /api/v1/user/avatar", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		ap := a.state.Auth.AvatarPath
		a.mu.RUnlock()
		if ap != nil && *ap != "" {
			p := filepath.Join(a.dataDir, filepath.FromSlash(*ap))
			if _, err := os.Stat(p); err == nil {
				http.ServeFile(w, r, p)
				return
			}
		}
		p := filepath.Join(a.rootDir, "public", "favicon.png")
		if _, err := os.Stat(p); err == nil {
			http.ServeFile(w, r, p)
			return
		}
		writeJSON(w, 404, map[string]any{"detail": "未设置头像"})
	})
	mux.HandleFunc("POST /api/v1/user/avatar/upload", func(w http.ResponseWriter, r *http.Request) {
		fh, err := firstUploadedFile(r)
		if err != nil || fh == nil {
			writeFail(w, 400, "请选择头像文件")
			return
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(fh.Filename), "."))
		if ext == "" {
			ext = strings.TrimPrefix(fileExtFromCT(fh.Header.Get("Content-Type")), ".")
		}
		if ext != "png" && ext != "jpg" && ext != "jpeg" && ext != "webp" {
			writeFail(w, 400, "头像仅支持 PNG、JPG、WEBP 格式")
			return
		}
		if ext == "jpeg" {
			ext = "jpg"
		}
		rel := "uploads/avatar." + ext
		if err := saveUploadedFile(fh, filepath.Join(a.dataDir, "uploads", "avatar."+ext)); err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		a.mu.Lock()
		a.state.Auth.AvatarPath = &rel
		_ = a.saveLocked()
		a.mu.Unlock()
		writeOK(w, map[string]any{"path": rel}, "头像上传成功")
	})

	// ---------------- groups ----------------
	mux.HandleFunc("GET /api/v1/groups/list", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		groups := a.sortedGroups(true)
		a.mu.RUnlock()
		writeOK(w, groups, "获取分组列表成功")
	})
	mux.HandleFunc("GET /api/v1/groups/default", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		var g any
		if len(a.state.Groups) > 0 {
			g = a.state.Groups[0]
		}
		a.mu.RUnlock()
		writeOK(w, g, "获取默认分组成功")
	})
	mux.HandleFunc("POST /api/v1/groups/create", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		name := strings.TrimSpace(stringValue(b["group_name"]))
		if name == "" {
			name = strings.TrimSpace(stringValue(b["name"]))
		}
		if name == "" {
			writeFail(w, 400, "分组名称不能为空")
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, g := range a.state.Groups {
			if g.GroupName == name {
				writeFail(w, 409, "分组名称已存在")
				return
			}
		}
		id, pr := 1, 1
		for _, g := range a.state.Groups {
			if g.ID >= id {
				id = g.ID + 1
			}
			if g.Priority >= pr {
				pr = g.Priority + 1
			}
		}
		g := Group{ID: id, GroupName: name, Priority: pr, Icon: stringValue(b["icon"]), IconColor: stringValue(b["icon_color"]), Hidden: boolValue(b["hidden"], false)}
		a.state.Groups = append(a.state.Groups, g)
		_ = a.saveLocked()
		writeOK(w, g, "创建分组成功")
	})
	mux.HandleFunc("PUT /api/v1/groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		b := readBodyMap(r)
		a.mu.Lock()
		defer a.mu.Unlock()
		g := a.getGroup(id)
		if g == nil {
			writeFail(w, 404, "分组不存在")
			return
		}
		newName := firstNonEmpty(stringValue(b["new_name"]), stringValue(b["group_name"]), stringValue(b["name"]))
		if strings.TrimSpace(newName) == "" {
			newName = g.GroupName
		}
		newName = strings.TrimSpace(newName)
		for _, x := range a.state.Groups {
			if x.ID != id && x.GroupName == newName {
				writeFail(w, 409, "分组名称已存在")
				return
			}
		}
		g.GroupName = newName
		if v, ok := b["icon"]; ok {
			g.Icon = stringValue(v)
		}
		if v, ok := b["icon_color"]; ok {
			g.IconColor = stringValue(v)
		}
		if v, ok := b["hidden"]; ok {
			g.Hidden = boolValue(v, false)
		}
		_ = a.saveLocked()
		writeOK(w, *g, "更新分组成功")
	})
	mux.HandleFunc("DELETE /api/v1/groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.getGroup(id) == nil {
			writeFail(w, 404, "分组不存在")
			return
		}
		if len(a.state.Groups) <= 1 {
			writeFail(w, 400, "至少保留一个分组")
			return
		}
		fallback := 0
		for _, g := range a.state.Groups {
			if g.ID != id {
				fallback = g.ID
				break
			}
		}
		groups := a.state.Groups[:0]
		for _, g := range a.state.Groups {
			if g.ID != id {
				groups = append(groups, g)
			}
		}
		a.state.Groups = groups
		for i := range a.state.Containers {
			if a.state.Containers[i].GroupID != nil && *a.state.Containers[i].GroupID == id {
				a.state.Containers[i].GroupID = intPtr(fallback)
			}
		}
		for i := range a.state.CustomCards {
			if a.state.CustomCards[i].GroupID != nil && *a.state.CustomCards[i].GroupID == id {
				a.state.CustomCards[i].GroupID = intPtr(fallback)
			}
		}
		_ = a.saveLocked()
		writeMsg(w, "删除分组成功")
	})
	mux.HandleFunc("POST /api/v1/groups/priorities/batch", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		a.mu.Lock()
		for _, uv := range anySlice(b["updates"]) {
			u := mapValue(uv)
			id := int(numberValue(firstNonNil(u["group_id"], u["id"])))
			if g := a.getGroup(id); g != nil {
				g.Priority = int(numberValue(u["priority"]))
			}
		}
		_ = a.saveLocked()
		a.mu.Unlock()
		writeMsg(w, "排序已保存")
	})

	// ---------------- metadata / cards / dashboard ----------------
	mux.HandleFunc("GET /api/v1/metadata/list", func(w http.ResponseWriter, r *http.Request) {
		_, _ = a.syncContainers(r.Context())
		items := a.allMetadata()
		if strings.EqualFold(r.URL.Query().Get("all"), "false") {
			filtered := []any{}
			for _, it := range items {
				if m, ok := it.(ContainerCard); ok && !m.ShowOnHomepage {
					continue
				}
				if m, ok := it.(CustomCard); ok && !m.ShowOnHomepage {
					continue
				}
				filtered = append(filtered, it)
			}
			items = filtered
		}
		writeOK(w, items, "获取列表成功")
	})
	mux.HandleFunc("POST /api/v1/metadata/batch", func(w http.ResponseWriter, r *http.Request) {
		_, _ = a.syncContainers(r.Context())
		b := readBodyMap(r)
		success, failed := []map[string]any{}, []map[string]any{}
		a.mu.Lock()
		for _, uv := range anySlice(b["updates"]) {
			u := mapValue(uv)
			id := firstNonEmpty(stringValue(u["container_id"]), stringValue(u["id"]))
			settings := mapValue(u["settings"])
			applied := false
			for i := range a.state.Containers {
				c := &a.state.Containers[i]
				if c.ID == id || c.Name == id {
					applyMetadataToCard(c, settings)
					a.attachGroupName(c)
					applied = true
					break
				}
			}
			if !applied {
				for i := range a.state.CustomCards {
					card := &a.state.CustomCards[i]
					if card.ID == id {
						applyMetadataToCustomCard(card, settings)
						applied = true
						break
					}
				}
			}
			if applied {
				success = append(success, map[string]any{"container_id": id})
			} else {
				failed = append(failed, map[string]any{"container_id": id, "error": "目标不存在"})
			}
		}
		_ = a.saveLocked()
		a.mu.Unlock()
		writeJSON(w, 200, map[string]any{"data": map[string]any{"success": success, "failed": failed}, "message": fmt.Sprintf("成功更新 %d 个项目的设置", len(success)), "success": true})
	})
	mux.HandleFunc("GET /api/v1/dashboard/navigation", func(w http.ResponseWriter, r *http.Request) {
		_, _ = a.syncContainers(r.Context())
		includeHidden := queryBool(r, "include_hidden", false)
		cards := []any{}
		a.mu.RLock()
		groups := a.sortedGroups(includeHidden)
		hiddenGroups := map[int]bool{}
		for _, g := range groups {
			if g.Hidden {
				hiddenGroups[g.ID] = true
			}
		}
		for i := range a.state.Containers {
			c := a.state.Containers[i]
			if !includeHidden && !c.ShowOnHomepage {
				continue
			}
			if g := a.getGroupPtrUnsafe(c.GroupID); g != nil {
				name := g.GroupName
				c.GroupName = &name
			}
			cards = append(cards, c)
		}
		for i := range a.state.CustomCards {
			c := a.state.CustomCards[i]
			if !includeHidden && !c.ShowOnHomepage {
				continue
			}
			if g := a.getGroupPtrUnsafe(c.GroupID); g != nil {
				c.GroupName = g.GroupName
			}
			cards = append(cards, c)
		}
		baseURL := ""
		if ds := mapValue(a.state.Settings["docker_settings"]); ds != nil {
			baseURL = stringValue(ds["container_base_url"])
		}
		a.mu.RUnlock()
		writeOK(w, map[string]any{"groups": groups, "cards": cards, "container_base_url": baseURL, "cache_ready": true}, "获取导航数据成功")
	})
	mux.HandleFunc("POST /api/v1/dashboard_cards/create", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		title := strings.TrimSpace(firstNonEmpty(stringValue(b["title"]), stringValue(b["name"])))
		access := stringValue(b["access_url"])
		if title == "" {
			writeFail(w, 400, "请填写卡片标题")
			return
		}
		if !regexp.MustCompile(`(?i)^https?://`).MatchString(access) {
			writeFail(w, 400, "访问地址必须以 http:// 或 https:// 开头")
			return
		}
		id := "custom_" + randomHex(8)
		if v := stringValue(b["id"]); v != "" {
			id = v
		}
		priority := int(numberValue(b["priority"]))
		if priority <= 0 {
			priority = 1
		}
		card := CustomCard{
			ID: id, CardType: "custom_card", Name: title, Title: title,
			AccessURL: access, InternalURL: stringValue(b["internal_url"]),
			IconType: stringValue(b["icon_type"]), IconValue: stringValue(b["icon_value"]),
			ShowOnHomepage: boolValue(b["show_on_homepage"], true),
			OpenInNewTab:   boolValue(b["open_in_new_tab"], true),
			Priority:       priority, Created: nowISO(), Status: "online",
		}
		if v, ok := b["group_id"]; ok && v != nil && v != "" {
			gid := int(numberValue(v))
			card.GroupID = &gid
		}
		a.mu.Lock()
		applyMetadataToCustomCard(&card, b)
		card.Title, card.Name = title, title
		if g := a.getGroupPtrUnsafe(card.GroupID); g != nil {
			card.GroupName = g.GroupName
		}
		a.state.CustomCards = append(a.state.CustomCards, card)
		_ = a.saveLocked()
		a.mu.Unlock()
		a.log("INFO", "添加自定义卡片 "+card.Title)
		writeOK(w, card, "创建卡片成功")
	})
	mux.HandleFunc("POST /api/v1/dashboard_cards/update/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		b := readBodyMap(r)
		a.mu.Lock()
		defer a.mu.Unlock()
		var found *CustomCard
		for i := range a.state.CustomCards {
			if a.state.CustomCards[i].ID == id {
				found = &a.state.CustomCards[i]
				break
			}
		}
		if found == nil {
			writeFail(w, 404, "卡片不存在")
			return
		}
		if v, ok := b["title"]; ok {
			found.Title, found.Name = stringValue(v), stringValue(v)
		} else if v, ok := b["name"]; ok {
			found.Title, found.Name = stringValue(v), stringValue(v)
		}
		if v, ok := b["icon_type"]; ok {
			found.IconType = stringValue(v)
			found.IconValue = stringValue(b["icon_value"])
		}
		applyMetadataToCustomCard(found, b)
		if g := a.getGroupPtrUnsafe(found.GroupID); g != nil {
			found.GroupName = g.GroupName
		} else {
			found.GroupName = ""
		}
		_ = a.saveLocked()
		writeOK(w, *found, "更新卡片成功")
	})
	mux.HandleFunc("POST /api/v1/dashboard_cards/delete/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		a.mu.Lock()
		defer a.mu.Unlock()
		idx := -1
		for i := range a.state.CustomCards {
			if a.state.CustomCards[i].ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			writeFail(w, 404, "卡片不存在")
			return
		}
		a.state.CustomCards = append(a.state.CustomCards[:idx], a.state.CustomCards[idx+1:]...)
		_ = a.saveLocked()
		writeMsg(w, "删除卡片成功")
	})

	// ---------------- pinned ----------------
	mux.HandleFunc("GET /api/v1/pinned/{kind}", func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		a.mu.RLock()
		defer a.mu.RUnlock()
		list := a.state.PinnedContainers
		if kind == "compose" {
			list = a.state.PinnedCompose
		}
		out := append([]Pinned(nil), list...)
		if out == nil {
			out = []Pinned{}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Order < out[j].Order })
		writeOK(w, out, "获取成功")
	})
	mux.HandleFunc("POST /api/v1/pinned/{kind}", func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		title := strings.TrimSpace(stringValue(readBodyMap(r)["title"]))
		if title == "" {
			writeFail(w, 400, "缺少标题")
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		listPtr := &a.state.PinnedContainers
		if kind == "compose" {
			listPtr = &a.state.PinnedCompose
		}
		exists := false
		for _, p := range *listPtr {
			if p.Title == title {
				exists = true
			}
		}
		if !exists {
			*listPtr = append(*listPtr, Pinned{Title: title, Order: len(*listPtr)})
			_ = a.saveLocked()
		}
		writeOK(w, *listPtr, "置顶成功")
	})
	mux.HandleFunc("DELETE /api/v1/pinned/{kind}/{title}", func(w http.ResponseWriter, r *http.Request) {
		kind, title := r.PathValue("kind"), r.PathValue("title")
		a.mu.Lock()
		defer a.mu.Unlock()
		listPtr := &a.state.PinnedContainers
		if kind == "compose" {
			listPtr = &a.state.PinnedCompose
		}
		out := []Pinned{}
		for _, p := range *listPtr {
			if p.Title != title {
				p.Order = len(out)
				out = append(out, p)
			}
		}
		*listPtr = out
		_ = a.saveLocked()
		writeOK(w, out, "已取消置顶")
	})
	mux.HandleFunc("POST /api/v1/pinned/{kind}/batch-update", func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		b := readBodyMap(r)
		orders := map[string]int{}
		for i, iv := range anySlice(b["items"]) {
			it := mapValue(iv)
			order := int(numberValue(it["order"]))
			if _, ok := it["order"]; !ok {
				order = i
			}
			orders[stringValue(it["title"])] = order
		}
		a.mu.Lock()
		listPtr := &a.state.PinnedContainers
		if kind == "compose" {
			listPtr = &a.state.PinnedCompose
		}
		for i := range *listPtr {
			if o, ok := orders[(*listPtr)[i].Title]; ok {
				(*listPtr)[i].Order = o
			}
		}
		sort.SliceStable(*listPtr, func(i, j int) bool { return (*listPtr)[i].Order < (*listPtr)[j].Order })
		_ = a.saveLocked()
		out := append([]Pinned(nil), *listPtr...)
		a.mu.Unlock()
		writeOK(w, out, "排序保存成功")
	})

	// ---------------- system / network misc ----------------
	mux.HandleFunc("GET /api/v1/system/stats", func(w http.ResponseWriter, r *http.Request) {
		stats := a.systemStats()
		writeOK(w, stats, "获取系统统计信息成功")
	})
	mux.HandleFunc("GET /api/v1/ip", a.handleIP)
	mux.HandleFunc("GET /api/v1/ping", a.handlePing)
	mux.HandleFunc("GET /api/v1/ip/geolocation", a.handleGeolocation)
	mux.HandleFunc("GET /api/v1/search_engines/settings", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		v := a.state.Settings["search_engines_settings"]
		if v == nil {
			v = a.state.Settings["search_engines"]
		}
		v = cloneAny(v)
		a.mu.RUnlock()
		writeJSON(w, 200, v)
	})
	for _, method := range []string{"POST", "PUT"} {
		mux.HandleFunc(method+" /api/v1/search_engines/settings", func(w http.ResponseWriter, r *http.Request) {
			b := readBodyMap(r)
			a.mu.Lock()
			cur := mapValue(a.state.Settings["search_engines_settings"])
			merged := map[string]any{}
			for k, v := range cur {
				merged[k] = cloneAny(v)
			}
			for k, v := range b {
				merged[k] = cloneAny(v)
			}
			a.state.Settings["search_engines_settings"] = merged
			a.state.Settings["search_engines"] = cloneAny(merged)
			_ = a.saveLocked()
			a.mu.Unlock()
			writeJSON(w, 200, map[string]any{"message": "更新成功", "success": true})
		})
	}
	mux.HandleFunc("GET /api/v1/system/settings/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		a.mu.RLock()
		v := cloneAny(a.state.Settings[name])
		a.mu.RUnlock()
		if v == nil {
			v = map[string]any{}
		}
		writeJSON(w, 200, v)
	})
	mux.HandleFunc("GET /api/v1/system/config/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		a.mu.RLock()
		v := cloneAny(a.state.Configs[name])
		a.mu.RUnlock()
		if v == nil {
			v = map[string]any{}
		}
		writeJSON(w, 200, v)
	})
	mux.HandleFunc("POST /api/v1/system/save_settings", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		name := stringValue(b["name"])
		if name == "" || !regexp.MustCompile(`^[a-zA-Z0-9_-]+$`).MatchString(name) {
			writeFail(w, 400, "无效的配置名称")
			return
		}
		settings := b["settings"]
		a.mu.Lock()
		switch name {
		case "notify_config", "docker_bot_settings":
			cur := mapValue(a.state.Settings[name])
			if cur == nil {
				cur = map[string]any{}
			}
			if sm := mapValue(settings); sm != nil {
				deepMergeOverwrite(cur, sm)
			}
			a.state.Settings[name] = cur
		default:
			a.state.Settings[name] = cloneAny(settings)
			if name == "network_detection" {
				a.state.Configs["network_detection"] = cloneAny(settings)
			}
			if name == "search_engines" {
				a.state.Settings["search_engines_settings"] = cloneAny(settings)
			}
			if name == "dashboard" {
				if a.state.CurrentBackground == nil {
					a.state.CurrentBackground = map[string]any{"desktop": nil, "mobile": nil}
				}
				if d := mapValue(settings); d != nil {
					if v, ok := d["pc_background_name"]; ok {
						a.state.CurrentBackground["desktop"] = v
					}
					if v, ok := d["mobile_background_name"]; ok {
						a.state.CurrentBackground["mobile"] = v
					}
				}
			}
		}
		_ = a.saveLocked()
		a.mu.Unlock()
		if name != "theme" {
			a.log("INFO", "系统设置 "+name+" 已保存")
		}
		if name == "notify_config" {
			go a.syncTelegramConfigToAgents()
		}
		writeMsg(w, "设置保存成功")
	})
	mux.HandleFunc("POST /api/v1/system/save_config", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		name := stringValue(b["name"])
		if name == "" || !regexp.MustCompile(`^[a-zA-Z0-9_-]+$`).MatchString(name) {
			writeFail(w, 400, "无效的配置名称")
			return
		}
		a.mu.Lock()
		a.state.Configs[name] = cloneAny(b["settings"])
		if name == "network_detection" {
			a.state.Settings["network_detection"] = cloneAny(b["settings"])
		}
		_ = a.saveLocked()
		a.mu.Unlock()
		writeMsg(w, "配置保存成功")
	})
	mux.HandleFunc("GET /api/v1/docker_daemon/config", a.handleDockerDaemonGet)
	mux.HandleFunc("POST /api/v1/docker_daemon/config", a.handleDockerDaemonSave)
	mux.HandleFunc("POST /api/v1/system/telegram_test", a.handleTelegramTest)
	mux.HandleFunc("POST /api/v1/docker-bot/run-update-notification", a.handleRunUpdateNotification)
	mux.HandleFunc("POST /api/v1/docker-bot/run-auto-update", a.handleRunAutoUpdate)

	// ---------------- icons / backgrounds ----------------
	a.registerAssetRoutes(mux)

	// ---------------- backup / logs ----------------
	mux.HandleFunc("GET /api/v1/system/restart", func(w http.ResponseWriter, r *http.Request) {
		a.log("INFO", "收到重新加载请求，配置与服务已重新载入")
		writeJSON(w, 200, map[string]any{"success": true, "message": "服务已重新加载配置"})
	})
	mux.HandleFunc("GET /api/v1/system/backup", a.handleBackup)
	mux.HandleFunc("POST /api/v1/system/restore", a.handleRestore)
	mux.HandleFunc("POST /api/v1/system/clear_logs", func(w http.ResponseWriter, r *http.Request) {
		a.logMu.Lock()
		a.state.Logs = []string{}
		_ = os.WriteFile(a.logFile, nil, 0o644)
		a.logMu.Unlock()
		a.broadcastClear()
		_ = a.save()
		writeMsg(w, "日志已清空")
	})
	mux.HandleFunc("GET /api/v1/system/logging", a.handleLoggingSSE)
}

func applyMetadataToCustomCard(card *CustomCard, settings map[string]any) {
	if v, ok := settings["title"]; ok {
		card.Title = stringValue(v)
		card.Name = card.Title
	}
	if v, ok := settings["access_url"]; ok {
		card.AccessURL = stringValue(v)
	}
	if v, ok := settings["internal_url"]; ok {
		card.InternalURL = stringValue(v)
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
		} else {
			gid := int(numberValue(v))
			card.GroupID = &gid
		}
	}
	if v, ok := settings["icon_type"]; ok {
		typ := stringValue(v)
		val := strings.TrimSpace(stringValue(settings["icon_value"]))
		card.IconType = typ
		card.IconValue = val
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

// ---------------- IP / ping ----------------

func (a *App) handleIP(w http.ResponseWriter, r *http.Request) {
	forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0])
	clientIP := forwarded
	if clientIP == "" {
		clientIP = r.Header.Get("X-Real-IP")
	}
	if clientIP == "" {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err == nil {
			clientIP = host
		} else {
			clientIP = r.RemoteAddr
		}
	}
	debugHeaders := map[string]string{
		"cf-connecting-ip": r.Header.Get("CF-Connecting-IP"), "forwarded": r.Header.Get("Forwarded"),
		"remoteAddress": r.RemoteAddr, "x-client-ip": r.Header.Get("X-Client-IP"),
		"x-forwarded-for": r.Header.Get("X-Forwarded-For"), "x-real-ip": r.Header.Get("X-Real-IP"),
	}
	ip, location, source := "", "本地网络", "local"
	// Prefer the same PConline lookup used by DockTer. Its endpoint returns
	// GBK text, so decode it before parsing JSON.
	if preq, err := http.NewRequestWithContext(r.Context(), "GET", "https://whois.pconline.com.cn/ipJson.jsp?json=true", nil); err == nil {
		preq.Header.Set("User-Agent", "Mozilla/5.0 DockWer/1.4")
		if presp, err := a.httpClient.Do(preq); err == nil {
			if presp.StatusCode == 200 {
				var data map[string]any
				dec := json.NewDecoder(transform.NewReader(io.LimitReader(presp.Body, 2<<20), simplifiedchinese.GBK.NewDecoder()))
				if dec.Decode(&data) == nil && stringValue(data["ip"]) != "" {
					ip = stringValue(data["ip"])
					location = firstNonEmpty(stringValue(data["addr"]), stringValue(data["pro"]), stringValue(data["city"]))
					source = "pconline"
				}
			}
			_ = presp.Body.Close()
		}
	}
	if ip == "" {
		req, _ := http.NewRequestWithContext(context.Background(), "GET", "https://ipinfo.io/json", nil)
		req.Header.Set("User-Agent", "DockWer/1.2")
		resp, err := a.httpClient.Do(req)
		if err == nil {
			defer resp.Body.Close()
			var data map[string]any
			if resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data) == nil {
				ip = stringValue(data["ip"])
				parts := []string{}
				for _, k := range []string{"country", "region", "city"} {
					if s := stringValue(data[k]); s != "" {
						parts = append(parts, s)
					}
				}
				location = strings.Join(parts, " ")
				source = "ipinfo"
			}
		}
	}
	src := "socket"
	if forwarded != "" {
		src = "header"
	}
	writeJSON(w, 200, map[string]any{
		"success": true, "ip": ip, "location": location, "source": source, "clientIp": clientIP,
		"clientIpSource": src, "clientIpHeader": map[bool]string{true: "x-forwarded-for", false: ""}[forwarded != ""], "debugHeaders": debugHeaders,
	})
}

func (a *App) handlePing(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimPrefix(strings.TrimPrefix(r.URL.Query().Get("target"), "http://"), "https://")
	target = strings.Split(target, "/")[0]
	if target == "" {
		target = "223.5.5.5"
	}
	host, port := target, r.URL.Query().Get("port")
	if h, p, err := net.SplitHostPort(target); err == nil {
		host, port = h, p
	}
	if port != "" {
		if pn, err := strconv.Atoi(port); err != nil || pn < 1 || pn > 65535 {
			writeJSON(w, 400, map[string]any{"success": false, "latency": "Invalid Port", "target": target})
			return
		}
	}
	try := func(p string) (bool, int) {
		start := time.Now()
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, p), 1800*time.Millisecond)
		ms := int(time.Since(start).Milliseconds())
		if ms < 1 {
			ms = 1
		}
		if err != nil {
			return false, 0
		}
		_ = conn.Close()
		return true, ms
	}
	ok, ms := false, 0
	if port != "" {
		ok, ms = try(port)
	} else {
		ok, ms = try("80")
		if !ok {
			ok, ms = try("443")
		}
	}
	if ok {
		writeJSON(w, 200, map[string]any{"success": true, "latency": fmt.Sprintf("%dms", ms), "target": target})
	} else {
		writeJSON(w, 200, map[string]any{"success": false, "latency": "Timeout", "target": target})
	}
}

func (a *App) handleGeolocation(w http.ResponseWriter, r *http.Request) {
	ip := strings.TrimSpace(r.URL.Query().Get("ip"))
	if ip == "" {
		writeJSON(w, 400, map[string]any{"data": map[string]any{"status": "fail"}, "message": "IP 参数不能为空", "success": false})
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), "GET", "https://ipinfo.io/"+url.PathEscape(ip)+"/json", nil)
	req.Header.Set("User-Agent", "DockWer/1.2")
	resp, err := a.httpClient.Do(req)
	if err != nil {
		writeJSON(w, 200, map[string]any{"data": map[string]any{"status": "fail"}, "message": "", "success": false})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		writeJSON(w, 200, map[string]any{"data": map[string]any{"status": "fail"}, "message": "", "success": false})
		return
	}
	var j map[string]any
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&j)
	if boolValue(j["bogon"], false) || stringValue(j["country"]) == "" {
		writeJSON(w, 200, map[string]any{"data": map[string]any{"status": "fail"}, "message": "", "success": false})
		return
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{
		"status": "success", "countryCode": stringValue(j["country"]), "query": firstNonEmpty(stringValue(j["ip"]), ip),
		"city": stringValue(j["city"]), "region": stringValue(j["region"]), "country": stringValue(j["country"]),
	}, "message": "", "success": true})
}

// ---------------- Telegram / bot ----------------

func splitTelegramMessage(text string, maxRunes int) []string {
	runes := []rune(text)
	if maxRunes <= 0 || len(runes) <= maxRunes {
		return []string{text}
	}
	var chunks []string
	lines := strings.Split(text, "\n")
	var cur strings.Builder
	curRunes := 0
	flush := func() {
		if cur.Len() > 0 {
			chunks = append(chunks, strings.TrimRight(cur.String(), "\n"))
			cur.Reset()
			curRunes = 0
		}
	}
	for _, line := range lines {
		lr := len([]rune(line))
		if lr > maxRunes {
			flush()
			rs := []rune(line)
			for len(rs) > 0 {
				n := maxRunes
				if len(rs) < n {
					n = len(rs)
				}
				chunks = append(chunks, string(rs[:n]))
				rs = rs[n:]
			}
			continue
		}
		addLen := lr
		if curRunes > 0 {
			addLen++
		}
		if curRunes+addLen > maxRunes {
			flush()
		}
		if curRunes > 0 {
			cur.WriteByte('\n')
			curRunes++
		}
		cur.WriteString(line)
		curRunes += lr
	}
	flush()
	return chunks
}

func (a *App) sendTelegram(ctx context.Context, token, chatID, text string) error {
	if token == "" || chatID == "" {
		return &HTTPError{Status: 400, Message: "请先填写 Bot Token 与 Chat ID"}
	}
	for _, chunk := range splitTelegramMessage(text, 4000) {
		body, _ := json.Marshal(map[string]any{"chat_id": chatID, "text": chunk})
		req, _ := http.NewRequestWithContext(ctx, "POST", "https://api.telegram.org/bot"+url.PathEscape(token)+"/sendMessage", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := a.httpClient.Do(req)
		if err != nil {
			return &HTTPError{Status: 502, Message: "Telegram 测试失败: " + err.Error()}
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		var j map[string]any
		_ = json.Unmarshal(raw, &j)
		if resp.StatusCode >= 400 || (j != nil && j["ok"] == false) {
			msg := stringValue(j["description"])
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
			return &HTTPError{Status: 400, Message: "Telegram 测试失败: " + msg}
		}
	}
	return nil
}

func (a *App) handleTelegramTest(w http.ResponseWriter, r *http.Request) {
	b := readBodyMap(r)
	a.mu.RLock()
	tg := mapValue(mapValue(a.state.Settings["notify_config"])["telegram"])
	savedToken := stringValue(tg["bot_token"])
	savedChatID := stringValue(tg["chat_id"])
	savedUserID := stringValue(tg["user_id"])
	a.mu.RUnlock()
	token := firstNonEmpty(stringValue(b["bot_token"]), savedToken)
	chatID := firstNonEmpty(stringValue(b["chat_id"]), savedChatID)
	userID := firstNonEmpty(stringValue(b["user_id"]), savedUserID)
	if token == "" {
		writeFail(w, 400, "请先填写 Bot Token")
		return
	}
	if chatID == "" {
		writeFail(w, 400, "请先填写 Chat ID")
		return
	}
	chatID = resolveTelegramChatID(token, chatID, userID)
	if err := a.sendTelegram(r.Context(), token, chatID, "DockWer 测试消息 · "+time.Now().Format("2006-01-02 15:04:05")); err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w, nil, "测试消息发送成功")
}

func (a *App) handleRunUpdateNotification(w http.ResponseWriter, r *http.Request) {
	res := a.runUpdateNotification(r.Context(), false, true)
	writeOK(w, map[string]any{"checked": res.Checked, "updates": res.Updates, "sent": res.Sent, "notify_error": res.NotifyError}, fmt.Sprintf("更新检查完成，检查 %d 个容器，发现 %d 个更新", res.Checked, res.Updates))
}

func (a *App) handleRunAutoUpdate(w http.ResponseWriter, r *http.Request) {
	targets, autoNotify, selectedCount := a.autoUpdateCandidates(r.Context())
	if selectedCount == 0 {
		writeOK(w, map[string]any{"updated": 0, "task_ids": []string{}}, "未选择自动更新容器")
		return
	}
	taskIDs := []string{}
	for _, c := range targets {
		if task, err := a.startContainerUpdateTask(r.Context(), c.ID, map[string]any{"pull_image": true, "remove_old": true, "notify": autoNotify}); err == nil {
			taskIDs = append(taskIDs, task.ID)
		}
	}
	writeOK(w, map[string]any{"updated": len(taskIDs), "task_ids": taskIDs}, fmt.Sprintf("已提交 %d 个容器更新任务", len(taskIDs)))
}

// ---------------- assets ----------------

var iconExts = map[string]bool{"png": true, "jpg": true, "jpeg": true, "gif": true, "svg": true, "webp": true, "ico": true}
var bgExts = map[string]bool{"png": true, "jpg": true, "jpeg": true, "gif": true, "svg": true, "webp": true, "bmp": true, "mp4": true, "webm": true, "mov": true}

func fileExtFromCT(ct string) string {
	ct = strings.ToLower(strings.Split(ct, ";")[0])
	switch strings.TrimSpace(ct) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	case "image/webp":
		return ".webp"
	case "image/x-icon", "image/vnd.microsoft.icon":
		return ".ico"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	}
	return ""
}

func listAssetFiles(dir string, exts map[string]bool, asBackground bool) []map[string]any {
	out := []map[string]any{}
	entries, _ := os.ReadDir(dir)
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(ent.Name()), "."))
		if !exts[ext] {
			continue
		}
		info, _ := ent.Info()
		base := ent.Name()
		if asBackground {
			base = strings.TrimSuffix(base, filepath.Ext(base))
		}
		mod := int64(0)
		size := int64(0)
		if info != nil {
			mod = info.ModTime().Unix()
			size = info.Size()
		}
		if asBackground {
			out = append(out, map[string]any{"name": base, "filename": ent.Name(), "display_name": base, "size": size, "modified": mod})
		} else {
			out = append(out, map[string]any{"name": ent.Name(), "display_name": ent.Name(), "size": size, "modified": mod})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return stringValue(out[i]["name"]) < stringValue(out[j]["name"]) })
	return out
}

func safeAssetBase(name, fallback string) string {
	name = strings.TrimSuffix(filepath.Base(name), filepath.Ext(filepath.Base(name)))
	var b strings.Builder
	for _, r := range name {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			b.WriteRune('_')
		} else {
			b.WriteRune(r)
		}
	}
	s := strings.TrimLeft(b.String(), ".")
	if strings.TrimSpace(s) == "" {
		s = fallback
	}
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

func saveUploadedFile(fh *multipartFileHeader, dest string) error { return fh.save(dest) }

func (a *App) registerAssetRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/icons/local/list", func(w http.ResponseWriter, r *http.Request) {
		writeOK(w, map[string]any{"icons": listAssetFiles(a.iconsDir, iconExts, false)}, "获取图标列表成功")
	})
	mux.HandleFunc("POST /api/v1/icons/local/upload", func(w http.ResponseWriter, r *http.Request) {
		fh, err := firstUploadedFile(r)
		if err != nil || fh == nil {
			writeFail(w, 400, "请选择图标文件")
			return
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(fh.Filename), "."))
		if ext == "" {
			ext = strings.TrimPrefix(fileExtFromCT(fh.Header.Get("Content-Type")), ".")
		}
		if !iconExts[ext] {
			writeFail(w, 400, "不支持的图标格式")
			return
		}
		base := safeAssetBase(fh.Filename, "icon")
		name := base + "." + ext
		if _, err := os.Stat(filepath.Join(a.iconsDir, name)); err == nil {
			name = base + "-" + randomHex(2) + "." + ext
		}
		if err := saveUploadedFile(fh, filepath.Join(a.iconsDir, name)); err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		writeOK(w, map[string]any{"filename": name}, "图标上传成功")
	})
	mux.HandleFunc("POST /api/v1/icons/local/batch-upload", func(w http.ResponseWriter, r *http.Request) {
		files, err := allUploadedFiles(r)
		if err != nil || len(files) == 0 {
			writeFail(w, 400, "请选择图标文件")
			return
		}
		uploaded := []string{}
		for _, fh := range files {
			ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(fh.Filename), "."))
			if ext == "" {
				ext = strings.TrimPrefix(fileExtFromCT(fh.Header.Get("Content-Type")), ".")
			}
			if !iconExts[ext] {
				continue
			}
			base := safeAssetBase(fh.Filename, "icon")
			name := base + "." + ext
			if _, err := os.Stat(filepath.Join(a.iconsDir, name)); err == nil {
				name = base + "-" + randomHex(2) + "." + ext
			}
			if saveUploadedFile(fh, filepath.Join(a.iconsDir, name)) == nil {
				uploaded = append(uploaded, name)
			}
		}
		if len(uploaded) == 0 {
			writeFail(w, 400, "未找到支持的图标文件")
			return
		}
		writeOK(w, map[string]any{"uploaded": uploaded, "icons": listAssetFiles(a.iconsDir, iconExts, false)}, "图标上传成功")
	})
	mux.HandleFunc("DELETE /api/v1/icons/local/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.PathValue("name"))
		if name == "" || name == "." || name == ".." {
			writeFail(w, 400, "无效的图标名称")
			return
		}
		if err := os.Remove(filepath.Join(a.iconsDir, name)); err != nil {
			writeFail(w, 404, "图标不存在")
			return
		}
		writeMsg(w, "图标删除成功")
	})
	mux.HandleFunc("POST /api/v1/icons/local/batch-delete", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		names := stringSlice(b["icon_names"])
		if len(names) == 0 {
			names = stringSlice(b["names"])
		}
		deleted, failed := []string{}, []string{}
		for _, n := range names {
			n = filepath.Base(n)
			if n == "" || n == "." || n == ".." {
				failed = append(failed, n)
				continue
			}
			if err := os.Remove(filepath.Join(a.iconsDir, n)); err == nil {
				deleted = append(deleted, n)
			} else {
				failed = append(failed, n)
			}
		}
		writeOK(w, map[string]any{"deleted": deleted, "failed": failed}, fmt.Sprintf("成功删除 %d 个图标", len(deleted)))
	})
	mux.HandleFunc("POST /api/v1/icons/download-from-url", a.handleIconFromURL("icon"))
	mux.HandleFunc("POST /api/v1/icons/upload-from-url", a.handleIconFromURL("icon"))
	mux.HandleFunc("POST /api/v1/icons/fetch-from-url", a.handleFetchIconsFromPage)
	mux.HandleFunc("POST /api/v1/icons/match", a.handleIconMatch)

	mux.HandleFunc("GET /api/v1/backgrounds/local/list", func(w http.ResponseWriter, r *http.Request) {
		list := listAssetFiles(a.backgroundsDir, bgExts, true)
		writeOK(w, map[string]any{"backgrounds": list, "files": list}, "获取背景列表成功")
	})
	mux.HandleFunc("GET /api/v1/backgrounds/current", func(w http.ResponseWriter, r *http.Request) {
		slot := "desktop"
		if queryBool(r, "is_mobile", false) {
			slot = "mobile"
		}
		a.mu.RLock()
		v := a.state.CurrentBackground[slot]
		a.mu.RUnlock()
		writeOK(w, map[string]any{"background_name": v}, "获取当前背景成功")
	})
	mux.HandleFunc("POST /api/v1/backgrounds/current", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		slot := "desktop"
		if boolValue(b["is_mobile"], false) {
			slot = "mobile"
		}
		var name any
		if v, ok := b["background_name"]; ok && stringValue(v) != "" {
			name = v
		}
		a.mu.Lock()
		if a.state.CurrentBackground == nil {
			a.state.CurrentBackground = map[string]any{"desktop": nil, "mobile": nil}
		}
		a.state.CurrentBackground[slot] = name
		if d := mapValue(a.state.Settings["dashboard"]); d != nil {
			if slot == "mobile" {
				d["mobile_background_name"] = name
			} else {
				d["pc_background_name"] = name
			}
		}
		_ = a.saveLocked()
		a.mu.Unlock()
		writeMsg(w, "背景设置成功")
	})
	mux.HandleFunc("POST /api/v1/backgrounds/local/batch-upload", func(w http.ResponseWriter, r *http.Request) {
		files, err := allUploadedFiles(r)
		if err != nil || len(files) == 0 {
			writeFail(w, 400, "请选择背景文件")
			return
		}
		hasBackgroundStem := func(stem string) bool {
			if entries, e := os.ReadDir(a.backgroundsDir); e == nil {
				for _, ent := range entries {
					if !ent.IsDir() && strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name())) == stem {
						return true
					}
				}
			}
			return false
		}
		uploaded := []string{}
		for _, fh := range files {
			ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(fh.Filename), "."))
			if ext == "" {
				ext = strings.TrimPrefix(fileExtFromCT(fh.Header.Get("Content-Type")), ".")
			}
			if !bgExts[ext] {
				continue
			}
			base := safeAssetBase(fh.Filename, "background")
			name := base + "." + ext
			if _, err := os.Stat(filepath.Join(a.backgroundsDir, name)); err == nil || hasBackgroundStem(base) {
				name = base + "-" + randomHex(2) + "." + ext
			}
			if saveUploadedFile(fh, filepath.Join(a.backgroundsDir, name)) == nil {
				uploaded = append(uploaded, strings.TrimSuffix(name, filepath.Ext(name)))
			}
		}
		if len(uploaded) == 0 {
			writeFail(w, 400, "未找到支持的图片或视频文件")
			return
		}
		writeOK(w, map[string]any{"uploaded": uploaded}, "背景上传成功")
	})
	mux.HandleFunc("DELETE /api/v1/backgrounds/local/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.PathValue("name"))
		if name == "" || name == "." || name == ".." {
			writeFail(w, 400, "无效的背景名称")
			return
		}
		p := filepath.Join(a.backgroundsDir, name)
		if st, err := os.Stat(p); (err != nil || st.IsDir()) && filepath.Ext(name) == "" {
			found := ""
			if entries, e := os.ReadDir(a.backgroundsDir); e == nil {
				for _, ent := range entries {
					if !ent.IsDir() && strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name())) == name {
						found = filepath.Join(a.backgroundsDir, ent.Name())
						break
					}
				}
			}
			p = found
		}
		if p == "" || os.Remove(p) != nil {
			writeFail(w, 404, "背景不存在")
			return
		}
		writeMsg(w, "背景删除成功")
	})
	mux.HandleFunc("POST /api/v1/backgrounds/local/batch-delete", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		names := stringSlice(b["names"])
		if len(names) == 0 {
			if arr, ok := b["names"].([]any); ok {
				for _, v := range arr {
					names = append(names, stringValue(v))
				}
			}
		}
		deleted, failed := []string{}, []string{}
		for _, n := range names {
			removed := false
			if entries, e := os.ReadDir(a.backgroundsDir); e == nil {
				for _, ent := range entries {
					if ent.Name() == n || strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name())) == n {
						if os.Remove(filepath.Join(a.backgroundsDir, ent.Name())) == nil {
							removed = true
						}
						break
					}
				}
			}
			if removed {
				deleted = append(deleted, n)
			} else {
				failed = append(failed, n)
			}
		}
		writeOK(w, map[string]any{"deleted": deleted, "failed": failed}, fmt.Sprintf("成功删除 %d 个背景", len(deleted)))
	})
	mux.HandleFunc("POST /api/v1/backgrounds/local/download-from-urls", a.handleBackgroundsFromURLs)
}

// ---------------- backup / restore / logging ----------------

func addDirToZip(zw *zip.Writer, dir, prefix string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() || strings.HasSuffix(ent.Name(), ".tmp") {
			continue
		}
		p := filepath.Join(dir, ent.Name())
		if f, err := os.Open(p); err == nil {
			if w, err := zw.Create(prefix + ent.Name()); err == nil {
				_, _ = io.Copy(w, f)
			}
			_ = f.Close()
		}
	}
}

func (a *App) handleBackup(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	stateJSON, _ := a.marshalStateLocked()
	a.mu.RUnlock()
	stamp := time.Now().Format("20060102150405")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="dockwer_backup_%s.zip"`, stamp))
	w.WriteHeader(200)
	zw := zip.NewWriter(w)
	if f, err := zw.Create("state.json"); err == nil {
		_, _ = f.Write(stateJSON)
	}
	addDirToZip(zw, a.iconsDir, "icons/")
	addDirToZip(zw, a.backgroundsDir, "backgrounds/")
	addDirToZip(zw, a.uploadsDir, "uploads/")
	addDirToZip(zw, filepath.Join(a.dataDir, "logs"), "logs/")
	_ = zw.Close()
}

func (a *App) handleRestore(w http.ResponseWriter, r *http.Request) {
	fh, err := firstUploadedFile(r)
	if err != nil || fh == nil {
		writeFail(w, 400, "请选择备份文件")
		return
	}
	data, err := fh.readAll()
	if err != nil {
		writeFail(w, 400, "读取上传文件失败")
		return
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		writeFail(w, 400, "备份文件不是有效的 ZIP 压缩包")
		return
	}
	var restored *State
	for _, f := range zr.File {
		if f.Name == "state.json" {
			rc, e := f.Open()
			if e == nil {
				var st State
				if json.NewDecoder(rc).Decode(&st) == nil {
					restored = &st
				}
				_ = rc.Close()
			}
			break
		}
	}
	if restored == nil {
		writeFail(w, 400, "备份的 state.json 无法解析")
		return
	}
	a.mu.Lock()
	secret := a.state.JWTSecret
	restored.JWTSecret = secret
	a.normalizeState(restored)
	a.logMu.Lock()
	*a.state = *restored
	a.logMu.Unlock()
	_ = a.saveLocked()
	a.mu.Unlock()
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		n := strings.ReplaceAll(f.Name, "\\", "/")
		if n == "" || strings.HasPrefix(n, "/") || strings.Contains(n, "..") {
			continue
		}
		if strings.HasPrefix(n, "icons/") || strings.HasPrefix(n, "backgrounds/") || strings.HasPrefix(n, "uploads/") {
			dst := filepath.Join(a.dataDir, filepath.FromSlash(n))
			if !isSubpathOrSame(a.dataDir, dst) {
				continue
			}
			_ = os.MkdirAll(filepath.Dir(dst), 0o755)
			if rc, e := f.Open(); e == nil {
				if out, e := os.Create(dst); e == nil {
					_, _ = io.Copy(out, io.LimitReader(rc, 64<<20))
					_ = out.Close()
				}
				_ = rc.Close()
			}
		}
	}
	a.log("INFO", "已从备份恢复配置")
	writeMsg(w, "配置恢复成功")
}

func (a *App) handleLoggingSSE(w http.ResponseWriter, r *http.Request) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	_, _ = io.WriteString(w, "retry: 3000\n\n")
	n, _ := strconv.Atoi(r.URL.Query().Get("length"))
	if n <= 0 {
		n = 300
	}
	a.logMu.Lock()
	logs := append([]string(nil), a.state.Logs...)
	a.logMu.Unlock()
	if len(logs) > n {
		logs = logs[len(logs)-n:]
	}
	send := func(line string) {
		_, _ = fmt.Fprintf(w, "data: %s\n\n", strings.ReplaceAll(strings.ReplaceAll(line, "\r", " "), "\n", " "))
		if flusher != nil {
			flusher.Flush()
		}
	}
	for _, line := range logs {
		send(line)
	}
	ch := a.subscribeLogs()
	defer a.unsubscribeLogs(ch)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case line := <-ch:
			if line == "__CLEAR__" {
				_, _ = io.WriteString(w, "event: clear\ndata: cleared\n\n")
				if flusher != nil {
					flusher.Flush()
				}
			} else {
				send(line)
			}
		case <-ticker.C:
			_, _ = io.WriteString(w, ": keep-alive\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

// placeholder to keep base64 imported for future favicon helpers
var _ = base64.StdEncoding
var _ = mime.TypeByExtension
