package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	_ "modernc.org/sqlite"
)

func scalarString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return fmt.Sprintf("%d", x)
	case float64:
		return fmt.Sprintf("%g", x)
	case bool:
		if x {
			return "1"
		}
		return "0"
	}
	return fmt.Sprint(v)
}

func scalarInt(v any) int {
	switch x := v.(type) {
	case int64:
		return int(x)
	case float64:
		return int(x)
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		var n int
		_, _ = fmt.Sscanf(x, "%d", &n)
		return n
	}
	return 0
}

func scalarBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x == "1" || strings.EqualFold(x, "true")
	}
	return false
}

func sqliteTableExists(db *sql.DB, name string) bool {
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n)
	return n > 0
}

// ImportDockter imports a mounted DockTer config directory (config.json and
// dockter.db) into DockWer state. It is intentionally one-shot per state file.
func (a *App) ImportDockter(dir string) error {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("DockTer 数据目录不存在: %s", dir)
	}
	importedSettings := defaultSettings()
	if raw, err := os.ReadFile(filepath.Join(dir, "config.json")); err == nil {
		var cfg map[string]any
		if json.Unmarshal(raw, &cfg) == nil {
			for k, v := range cfg {
				if k == "license" {
					continue
				}
				importedSettings[k] = v
			}
			if ps := mapValue(importedSettings["page_settings"]); ps != nil {
				if strings.EqualFold(stringValue(ps["page_title"]), "Dockter") {
					ps["page_title"] = "DockWer"
				}
			}
			importedSettings["license"] = ""
			deepMergeDefaults(importedSettings, defaultSettings())
			if se, ok := importedSettings["search_engines_settings"]; ok {
				importedSettings["search_engines"] = se
			}
		}
	}
	var db *sql.DB
	dbPath := filepath.Join(dir, "dockter.db")
	if _, err := os.Stat(dbPath); err == nil {
		db, err = sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_pragma=busy_timeout(3000)")
		if err != nil {
			return err
		}
		defer db.Close()
	}
	var (
		groups           []Group
		containers       []ContainerCard
		customCards      []CustomCard
		agents           []Agent
		pinnedContainers []Pinned
		pinnedCompose    []Pinned
		composeIcons     = map[string]IconSetting{}
		auth             = a.state.Auth
	)
	auth.Level = "Standard"
	if db != nil {
		if sqliteTableExists(db, "users") {
			rows, err := db.Query(`SELECT username,password,avatar FROM users ORDER BY id LIMIT 1`)
			if err == nil {
				for rows.Next() {
					var username, password, avatar any
					if rows.Scan(&username, &password, &avatar) == nil {
						if s := scalarString(username); s != "" {
							auth.Username = s
						}
						if s := scalarString(password); s != "" {
							auth.PasswordHash = s
						}
						if s := scalarString(avatar); s != "" {
							auth.AvatarPath = &s
						}
					}
				}
				_ = rows.Close()
			}
		}
		if sqliteTableExists(db, "groups") {
			rows, err := db.Query(`SELECT id,name,priority,icon,icon_color,hidden FROM groups ORDER BY priority`)
			if err == nil {
				for rows.Next() {
					var id, name, priority, icon, color, hidden any
					if rows.Scan(&id, &name, &priority, &icon, &color, &hidden) == nil {
						groups = append(groups, Group{
							ID: scalarInt(id), GroupName: scalarString(name), Priority: scalarInt(priority),
							Icon: scalarString(icon), IconColor: scalarString(color), Hidden: scalarBool(hidden),
						})
					}
				}
				_ = rows.Close()
			}
		}
		if sqliteTableExists(db, "dashboard_cards") {
			rows, err := db.Query(`SELECT id,type,title,subtitle,icon_type,icon_value,group_id,priority,show_on_homepage,access_url,internal_url,open_in_new_tab,meta FROM dashboard_cards ORDER BY priority,id`)
			if err == nil {
				for rows.Next() {
					var id, typ, title, subtitle, iconType, iconValue, groupID, priority, showHome, accessURL, internalURL, openNew, meta any
					if rows.Scan(&id, &typ, &title, &subtitle, &iconType, &iconValue, &groupID, &priority, &showHome, &accessURL, &internalURL, &openNew, &meta) != nil {
						continue
					}
					cardID := scalarString(id)
					cardType := scalarString(typ)
					cardTitle := firstNonEmpty(scalarString(title), scalarString(subtitle), cardID)
					cardName := cardTitle
					if metaStr := strings.TrimSpace(scalarString(meta)); metaStr != "" {
						var metaObj map[string]any
						if json.Unmarshal([]byte(metaStr), &metaObj) == nil && metaObj != nil {
							cardName = firstNonEmpty(stringValue(metaObj["name"]), stringValue(metaObj["container_name"]), cardName)
						}
					}
					var gid *int
					if n := scalarInt(groupID); n > 0 {
						x := n
						gid = &x
					}
					iconURL := (*string)(nil)
					iv := strings.TrimSpace(scalarString(iconValue))
					switch scalarString(iconType) {
					case "remote":
						if iv != "" {
							x := iv
							iconURL = &x
						}
					case "local":
						if iv != "" {
							x := filepath.Base(iv)
							iconURL = &x
						}
					}
					if cardType == "custom_card" {
						customCards = append(customCards, CustomCard{
							ID: cardID, CardType: "custom_card", Name: cardTitle, Title: cardTitle,
							AccessURL: scalarString(accessURL), InternalURL: scalarString(internalURL),
							IconType: scalarString(iconType), IconValue: iv, IconURL: iconURL,
							ShowOnHomepage: scalarBool(showHome), OpenInNewTab: scalarBool(openNew),
							GroupID: gid, Priority: scalarInt(priority), Status: "online",
						})
					} else if cardID != "" {
						var au, iu *string
						if s := scalarString(accessURL); s != "" {
							au = &s
						}
						if s := scalarString(internalURL); s != "" {
							iu = &s
						}
						containers = append(containers, ContainerCard{
							ID: cardID, Name: cardName, Title: cardTitle, AccessURL: au, InternalURL: iu,
							IconURL: iconURL, GroupID: gid, Priority: scalarInt(priority),
							ShowOnHomepage: scalarBool(showHome), OpenInNewTab: scalarBool(openNew),
							CardType: "container_card",
						})
					}
				}
				_ = rows.Close()
			} else {
				a.log("WARN", "DockTer dashboard_cards 读取失败: "+err.Error())
			}
		}
		if sqliteTableExists(db, "agents") {
			rows, err := db.Query(`SELECT id,name,remote_address,token,enabled,COALESCE("order",999999),type,meta,homepage FROM agents ORDER BY "order"`)
			if err == nil {
				for rows.Next() {
					var id, name, remote, token, enabled, order, typ, meta, homepage any
					if rows.Scan(&id, &name, &remote, &token, &enabled, &order, &typ, &meta, &homepage) == nil {
						agents = append(agents, Agent{
							ID: scalarString(id), Name: scalarString(name), RemoteAddress: scalarString(remote),
							Token: scalarString(token), Enabled: scalarBool(enabled), Order: scalarInt(order),
							Type: firstNonEmpty(scalarString(typ), "free"), Meta: normalizeAgentMeta(scalarString(meta)),
							Homepage: scalarString(homepage),
						})
					}
				}
				_ = rows.Close()
			}
		}
		if sqliteTableExists(db, "compose_icons") {
			rows, err := db.Query(`SELECT project_name,icon_type,icon_value FROM compose_icons`)
			if err == nil {
				for rows.Next() {
					var name, typ, value any
					if rows.Scan(&name, &typ, &value) == nil {
						composeIcons[scalarString(name)] = IconSetting{IconType: scalarString(typ), IconValue: scalarString(value)}
					}
				}
				_ = rows.Close()
			}
		}
		if sqliteTableExists(db, "pinned_containers") {
			rows, err := db.Query(`SELECT title,COALESCE("order",0) FROM pinned_containers ORDER BY "order"`)
			if err == nil {
				for rows.Next() {
					var title, order any
					if rows.Scan(&title, &order) == nil {
						pinnedContainers = append(pinnedContainers, Pinned{Title: scalarString(title), Order: scalarInt(order)})
					}
				}
				_ = rows.Close()
			}
		}
		if sqliteTableExists(db, "pinned_compose") {
			rows, err := db.Query(`SELECT title,COALESCE("order",0) FROM pinned_compose ORDER BY "order"`)
			if err == nil {
				for rows.Next() {
					var title, order any
					if rows.Scan(&title, &order) == nil {
						pinnedCompose = append(pinnedCompose, Pinned{Title: scalarString(title), Order: scalarInt(order)})
					}
				}
				_ = rows.Close()
			}
		}
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Priority < groups[j].Priority })
	if len(groups) == 0 {
		groups = a.state.Groups
	}
	if len(groups) == 0 {
		groups = []Group{{ID: 1, GroupName: "默认分组", Priority: 1}}
	}
	// Copy matching asset folders if present.
	for _, sub := range []string{"icons", "backgrounds", "uploads"} {
		src := filepath.Join(dir, sub)
		entries, err := os.ReadDir(src)
		if err != nil {
			continue
		}
		dst := filepath.Join(a.dataDir, sub)
		_ = os.MkdirAll(dst, 0o755)
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			if data, err := os.ReadFile(filepath.Join(src, ent.Name())); err == nil {
				_ = os.WriteFile(filepath.Join(dst, ent.Name()), data, 0o644)
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.state.Settings = importedSettings
	a.state.Configs = map[string]any{"network_detection": deepCopyValue(importedSettings["network_detection"])}
	a.state.Auth = auth
	a.state.Groups = groups
	if len(containers) > 0 {
		a.state.Containers = containers
	}
	a.state.CustomCards = customCards
	a.state.Agents = agents
	a.state.ComposeIcons = composeIcons
	if pinnedContainers == nil {
		pinnedContainers = []Pinned{}
	}
	if pinnedCompose == nil {
		pinnedCompose = []Pinned{}
	}
	a.state.PinnedContainers = pinnedContainers
	a.state.PinnedCompose = pinnedCompose
	a.state.ImportedFromDockter = true
	a.state.ThemeNormalized = true
	if stringValue(a.state.Settings["theme"]) == "dark" {
		a.state.Settings["theme"] = "light"
	}
	a.normalizeState(a.state)
	return a.saveLocked()
}
