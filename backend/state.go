package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const realSettingsJSON = `{
  "theme":"dark",
  "page_settings":{"page_favicon":null,"page_title":"DockWer"},
  "dashboard":{
    "background_blur":0,"card_background_color":{"a":0.42,"b":42,"g":42,"r":42},"card_blur":20,
    "card_border_width":0,"card_logo_border_radius":12,"card_logo_border_radius_mobile":12,
    "card_logo_shape":"circle","card_logo_shape_mobile":"circle","card_title_color":"#ffffff",
    "card_title_font_weight":"600","card_title_show":true,"current_card_type":"","dockter_host":null,
    "global_title_color":null,"global_title_color_enabled":false,"global_title_color_enabled_mobile":false,
    "global_title_color_mobile":null,"group_card_bottom_margin":25,"group_card_display_mode_mobile":"card",
    "group_title_color":"#ffffff","mobile_background_name":null,"mobile_recent_background_images":[],
    "motto_style":{"color":"#ffffff","fontFamily":"inherit","fontSize":32,"fontWeight":"600","lineHeight":1.4},
    "motto_text":"","motto_text_list":[],"navigation_mode":"sidebar","new_container_default_group":null,
    "new_container_position":"first","new_container_show_on_homepage":true,"new_custom_card_position":"first",
    "page_max_width":1280,"pc_background_name":null,"pc_recent_background_images":[],"scroll_mode":"card",
    "show_container_status":true,"show_motto":true,"show_motto_view":false,"show_system_status":true,
    "show_time":true,"sidebar_auto_hide":false,
    "time_style":{"dateColor":"#ffffff","dateFontFamily":"inherit","dateFontSize":16,"dateFontWeight":"500","showSeconds":false,"timeColor":"#ffffff","timeFontFamily":"monospace","timeFontSize":28,"timeFontWeight":"600"},
    "video_playback_rate":0.5
  },
  "notify_config":{
    "telegram":{"agent_offline_grace_count":3,"agent_status":false,"bot_token":"","chat_id":"","initialize_success":true,"switch":false,"user_id":""},
    "wechat":{"access_token":null,"appid":null,"appsecret":null,"corpid":null,"encoding_aeskey":null,"proxy_url":"https://qyapi.weixin.qq.com","switch":false,"user_id":""}
  },
  "docker_bot_settings":{
    "auto_update_containers":[],"auto_update_cron":"","auto_update_max_polling_count":20,"auto_update_notify":true,
    "auto_update_progress_interval":3,"auto_update_progress_report":true,"container_name_mapping":"",
    "update_notification_containers":[],"update_notification_cron":"","update_notification_enabled":false
  },
  "docker_settings":{
    "compose_filename":"compose.yaml","compose_rebuild_pull_images":false,"container_base_url":"",
    "docker_stack_directory":"","extend_stack_dirs":[],"host_stack_dir":"","self_container":"",
    "skip_update_check_containers":"","update_check_cron":"30 * * * *"
  },
  "agent_settings":{"blur_address":true},
  "favorite_directory":[],
  "file_manager_settings":{"show_hidden_files":false,"default_dir":""},
  "global_settings":{"api_token":"dockter","debug_mode":false,"http_proxy":""},
  "network_detection":{"force_network_mode":"auto","internal_domains":""},
  "search_engines_settings":{"default_search_engine_id":"550e8400-e29b-41d4-a716-446655440001","search_engines":[],"search_open_in_new_tab":false,"show_search_box":true,"show_search_box_in_mobile":false},
  "search_engines":{"default_search_engine_id":"550e8400-e29b-41d4-a716-446655440001","search_engines":[],"search_open_in_new_tab":false,"show_search_box":true,"show_search_box_in_mobile":false},
  "license":""
}`

type AuthState struct {
	Username     string  `json:"username"`
	PasswordHash string  `json:"password_hash"`
	Level        string  `json:"level"`
	AvatarPath   *string `json:"avatar_path"`
}

type Group struct {
	ID        int    `json:"id"`
	GroupName string `json:"group_name"`
	Priority  int    `json:"priority"`
	Icon      string `json:"icon"`
	IconColor string `json:"icon_color"`
	Hidden    bool   `json:"hidden"`
}

func (g Group) MarshalJSON() ([]byte, error) {
	type groupAlias Group
	return json.Marshal(struct {
		ID string `json:"id"`
		*groupAlias
	}{ID: strconv.Itoa(g.ID), groupAlias: (*groupAlias)(&g)})
}

func (g *Group) UnmarshalJSON(b []byte) error {
	type groupAlias Group
	var aux struct {
		ID json.RawMessage `json:"id"`
		*groupAlias
	}
	aux.groupAlias = (*groupAlias)(g)
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.ID) > 0 {
		g.ID, _ = strconv.Atoi(strings.Trim(string(aux.ID), `"`))
	}
	return nil
}

type Pinned struct {
	Title string `json:"title"`
	Order int    `json:"order"`
}

type IconSetting struct {
	IconType  string `json:"icon_type"`
	IconValue string `json:"icon_value"`
}

type Agent struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	RemoteAddress string `json:"remote_address"`
	Homepage      string `json:"homepage"`
	Token         string `json:"token"`
	Enabled       bool   `json:"enabled"`
	Type          string `json:"type"`
	Order         int    `json:"order"`
	Meta          string `json:"meta"`
}

type AgentTrafficDay struct {
	UploadBytes        uint64 `json:"upload_bytes"`
	DownloadBytes      uint64 `json:"download_bytes"`
	TotalUploadBytes   uint64 `json:"total_upload_bytes"`
	TotalDownloadBytes uint64 `json:"total_download_bytes"`
}

type ContainerCard struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Image          string            `json:"image"`
	Status         string            `json:"status"`
	Ports          map[string]string `json:"ports"`
	Created        string            `json:"created"`
	StartedAt      string            `json:"started_at"`
	FinishedAt     string            `json:"finished_at"`
	AccessURL      *string           `json:"access_url"`
	InternalURL    *string           `json:"internal_url"`
	Title          string            `json:"title"`
	ShowOnHomepage bool              `json:"show_on_homepage"`
	Priority       int               `json:"priority"`
	IconURL        *string           `json:"icon_url"`
	GroupID        *int              `json:"group_id"`
	GroupName      *string           `json:"group_name"`
	OpenInNewTab   bool              `json:"open_in_new_tab"`
	HasUpdate      bool              `json:"has_update"`
	CardType       string            `json:"card_type"`
	ComposeProject string            `json:"compose_project,omitempty"`
	CPUPercent     float64           `json:"cpu_percent"`
	MemoryUsage    uint64            `json:"memory_usage"`
	MemoryLimit    uint64            `json:"memory_limit"`
	NetworkRx      uint64            `json:"network_rx"`
	NetworkTx      uint64            `json:"network_tx"`
	ExitCode       int               `json:"exit_code,omitempty"`
}

type CustomCard struct {
	ID             string  `json:"id"`
	CardType       string  `json:"card_type"`
	Name           string  `json:"name"`
	Title          string  `json:"title"`
	AccessURL      string  `json:"access_url"`
	InternalURL    string  `json:"internal_url"`
	IconType       string  `json:"icon_type"`
	IconValue      string  `json:"icon_value"`
	IconURL        *string `json:"icon_url"`
	ShowOnHomepage bool    `json:"show_on_homepage"`
	OpenInNewTab   bool    `json:"open_in_new_tab"`
	GroupID        *int    `json:"group_id"`
	GroupName      string  `json:"group_name"`
	Priority       int     `json:"priority"`
	Created        string  `json:"created"`
	Status         string  `json:"status,omitempty"`
}

type State struct {
	Version             int                                   `json:"version"`
	Auth                AuthState                             `json:"auth"`
	JWTSecret           string                                `json:"jwt_secret"`
	Groups              []Group                               `json:"groups"`
	Containers          []ContainerCard                       `json:"containers"`
	CustomCards         []CustomCard                          `json:"customCards"`
	Projects            []map[string]any                      `json:"projects"`
	Images              []map[string]any                      `json:"images"`
	Networks            []map[string]any                      `json:"networks"`
	Volumes             []map[string]any                      `json:"volumes"`
	Agents              []Agent                               `json:"agents"`
	PinnedContainers    []Pinned                              `json:"pinnedContainers"`
	PinnedCompose       []Pinned                              `json:"pinnedCompose"`
	Settings            map[string]any                        `json:"settings"`
	Configs             map[string]any                        `json:"configs"`
	CurrentBackground   map[string]any                        `json:"currentBackground"`
	Logs                []string                              `json:"logs"`
	ComposeIcons        map[string]IconSetting                `json:"composeIcons"`
	PublicEnv           string                                `json:"publicEnv"`
	Runtime             string                                `json:"_runtime"`
	ImportedFromDockter bool                                  `json:"_importedFromDockter,omitempty"`
	AgentDailyTraffic   map[string]map[string]AgentTrafficDay `json:"agent_daily_traffic,omitempty"`
	ImageUpgrades       map[string]bool                       `json:"image_upgrades,omitempty"`
	UpdateNotified      map[string]bool                       `json:"update_notified,omitempty"`
	ThemeNormalized     bool                                  `json:"_themeNormalized,omitempty"`
}

type App struct {
	mu             sync.RWMutex
	saveMu         sync.Mutex
	logMu          sync.Mutex
	loginMu        sync.Mutex
	loginFailures  map[string][]time.Time
	state          *State
	rootDir        string
	dataDir        string
	iconsDir       string
	backgroundsDir string
	uploadsDir     string
	logFile        string
	logSubs        map[chan string]struct{}
	jwtSecret      string
	docker         *DockerClient
	tasks          *TaskManager
	stackRoot      string
	selfContainer  string
	httpClient     *HTTPClient
	sysMu          sync.Mutex
	lastCPUTotal   uint64
	lastCPUIdle    uint64
	lastNetRx      uint64
	lastNetTx      uint64
	lastNetAt      time.Time
	totalRx        uint64
	totalTx        uint64
	metricsMu      sync.Mutex
	metricsCache   map[string]cachedMetric
}

func (a *App) httpProxyURL(req *http.Request) (*url.URL, error) {
	if a != nil && a.state != nil {
		a.mu.RLock()
		gs := mapValue(a.state.Settings["global_settings"])
		raw := ""
		if gs != nil {
			raw = strings.TrimSpace(stringValue(gs["http_proxy"]))
		}
		a.mu.RUnlock()
		if raw != "" {
			if u, err := url.Parse(raw); err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "socks5") && u.Host != "" {
				return u, nil
			}
		}
	}
	return http.ProxyFromEnvironment(req)
}

type cachedMetric struct {
	Metric ContainerMetrics
	At     time.Time
}

func envOr(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func deepMergeDefaults(dst, src map[string]any) {
	for k, sv := range src {
		dv, ok := dst[k]
		if !ok {
			dst[k] = deepCopyValue(sv)
			continue
		}
		dm, dok := dv.(map[string]any)
		sm, sok := sv.(map[string]any)
		if dok && sok {
			deepMergeDefaults(dm, sm)
		}
	}
}

// deepMergeOverwrite applies a user-supplied settings patch recursively:
// nested maps are merged and scalar/list values from src replace dst.
func deepMergeOverwrite(dst, src map[string]any) {
	for k, sv := range src {
		if sm, ok := sv.(map[string]any); ok {
			if dm, dok := dst[k].(map[string]any); dok {
				deepMergeOverwrite(dm, sm)
				continue
			}
		}
		dst[k] = deepCopyValue(sv)
	}
}

func deepCopyValue(v any) any {
	switch v.(type) {
	case map[string]any, []any, []string, map[string]string, []map[string]any:
		return cloneAny(v)
	}
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

func cloneAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		if x == nil {
			return nil
		}
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = cloneAny(val)
		}
		return out
	case []string:
		if x == nil {
			return nil
		}
		return append([]string(nil), x...)
	case map[string]string:
		if x == nil {
			return nil
		}
		out := make(map[string]string, len(x))
		for k, val := range x {
			out[k] = val
		}
		return out
	case []map[string]any:
		if x == nil {
			return nil
		}
		out := make([]map[string]any, len(x))
		for i, val := range x {
			out[i] = cloneMap(val)
		}
		return out
	default:
		return v
	}
}

func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAny(v)
	}
	return out
}

func defaultSettings() map[string]any {
	var m map[string]any
	_ = json.Unmarshal([]byte(realSettingsJSON), &m)
	return m
}

func NewApp() (*App, error) {
	cwd, _ := os.Getwd()
	rootDir := envOr("DOCKWER_ROOT_DIR", cwd)
	dataDir := envOr("DOCKWER_DATA_DIR", filepath.Join(rootDir, "data"))
	for _, d := range []string{dataDir, filepath.Join(dataDir, "icons"), filepath.Join(dataDir, "backgrounds"), filepath.Join(dataDir, "uploads"), filepath.Join(dataDir, "logs")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	app := &App{
		rootDir: rootDir, dataDir: dataDir,
		iconsDir:       filepath.Join(dataDir, "icons"),
		backgroundsDir: filepath.Join(dataDir, "backgrounds"),
		uploadsDir:     filepath.Join(dataDir, "uploads"),
		logFile:        filepath.Join(dataDir, "logs", "dockwer.log"),
		logSubs:        map[chan string]struct{}{},
		tasks:          NewTaskManager(),
		selfContainer:  envOr("DOCKWER_SELF_CONTAINER", "dockwer"),
		loginFailures:  map[string][]time.Time{},
		metricsCache:   map[string]cachedMetric{},
	}
	app.httpClient = NewHTTPClientWithProxy(app.httpProxyURL)
	app.jwtSecret = ""
	state, err := app.loadOrInitState()
	if err != nil {
		return nil, err
	}
	app.state = state
	if dir := strings.TrimSpace(os.Getenv("DOCKWER_IMPORT_DOCKTER_DIR")); dir != "" && !state.ImportedFromDockter {
		if err := app.ImportDockter(dir); err != nil {
			app.log("WARN", "DockTer 数据导入失败: "+err.Error())
		} else {
			app.log("INFO", "已从 DockTer 数据目录导入配置与元数据: "+dir)
		}
	}
	app.seedIcons()
	app.docker = NewDockerClient()
	app.stackRoot = app.resolveStackRoot()
	if err := os.MkdirAll(app.stackRoot, 0o755); err != nil {
		return nil, err
	}
	if err := app.save(); err != nil {
		return nil, err
	}
	if _, err := os.Stat(app.logFile); errors.Is(err, os.ErrNotExist) {
		_ = os.WriteFile(app.logFile, []byte(strings.Join(state.Logs, "\n")+"\n"), 0o644)
	}
	return app, nil
}

func (a *App) loadOrInitState() (*State, error) {
	stateFile := filepath.Join(a.dataDir, "state.json")
	st := &State{}
	data, err := os.ReadFile(stateFile)
	loaded := err == nil && json.Unmarshal(data, st) == nil
	if !loaded || st.Runtime != "real" {
		st = &State{
			Version:           1,
			Auth:              AuthState{Username: "admin", PasswordHash: legacySHA256("password"), Level: "Standard"},
			Groups:            []Group{{ID: 1, GroupName: "默认分组", Priority: 1}},
			Settings:          defaultSettings(),
			Configs:           map[string]any{},
			CurrentBackground: map[string]any{"desktop": nil, "mobile": nil},
			ComposeIcons:      map[string]IconSetting{},
			Runtime:           "real",
		}
	}
	st.ComposeIcons = map[string]IconSetting{}
	// ComposeIcons may exist in JSON even when empty map was reset above; reload it.
	if loaded && st.Runtime == "real" {
		var tmp map[string]json.RawMessage
		if json.Unmarshal(data, &tmp) == nil {
			if raw, ok := tmp["composeIcons"]; ok {
				_ = json.Unmarshal(raw, &st.ComposeIcons)
			}
		}
	}
	a.normalizeState(st)
	a.jwtSecret = st.JWTSecret
	return st, nil
}

func (a *App) normalizeState(st *State) {
	if st.Version == 0 {
		st.Version = 1
	}
	if strings.TrimSpace(st.Auth.Username) == "" {
		st.Auth.Username = "admin"
	}
	if st.Auth.PasswordHash == "" {
		st.Auth.PasswordHash = legacySHA256("password")
	}
	if st.Auth.Level == "" {
		st.Auth.Level = "Standard"
	}
	if st.Settings == nil {
		st.Settings = defaultSettings()
	} else {
		deepMergeDefaults(st.Settings, defaultSettings())
	}
	if se, ok := st.Settings["search_engines_settings"]; ok {
		st.Settings["search_engines"] = cloneAny(se)
	}
	if st.Configs == nil {
		st.Configs = map[string]any{}
	}
	if st.CurrentBackground == nil {
		st.CurrentBackground = map[string]any{"desktop": nil, "mobile": nil}
	}
	if st.ComposeIcons == nil {
		st.ComposeIcons = map[string]IconSetting{}
	}
	st.Runtime = "real"
	if len(st.Groups) == 0 {
		st.Groups = []Group{{ID: 1, GroupName: "默认分组", Priority: 1}}
	}
	if st.ImportedFromDockter && (st.Auth.Level == "" || st.Auth.Level == "Professional") {
		st.Auth.Level = "Standard"
	}
	// DockTer's web client effectively falls back to the light theme for its
	// object-shaped /system/theme response. Normalize an imported "dark" value
	// once so DockWer's default appearance matches the live DockTer UI.
	if st.ImportedFromDockter && !st.ThemeNormalized {
		if stringValue(st.Settings["theme"]) == "dark" {
			st.Settings["theme"] = "light"
		}
		st.ThemeNormalized = true
	}
	if st.PinnedContainers == nil {
		st.PinnedContainers = []Pinned{}
	}
	if st.PinnedCompose == nil {
		st.PinnedCompose = []Pinned{}
	}
	if st.CustomCards == nil {
		st.CustomCards = []CustomCard{}
	}
	if st.Containers == nil {
		st.Containers = []ContainerCard{}
	}
	if st.Agents == nil {
		st.Agents = []Agent{}
	}
	if st.Logs == nil {
		st.Logs = []string{}
	}
	if st.AgentDailyTraffic == nil {
		st.AgentDailyTraffic = map[string]map[string]AgentTrafficDay{}
	}
	if st.ImageUpgrades == nil {
		st.ImageUpgrades = map[string]bool{}
	}
	if st.UpdateNotified == nil {
		st.UpdateNotified = map[string]bool{}
	}
	if st.JWTSecret == "" {
		st.JWTSecret = randomHex(48)
	}
	// Default directory for the real filesystem.
	fileRoot := a.fileRoot()
	ds, _ := st.Settings["file_manager_settings"].(map[string]any)
	if ds == nil {
		ds = map[string]any{"show_hidden_files": false, "default_dir": filepath.ToSlash(fileRoot)}
		st.Settings["file_manager_settings"] = ds
	}
	if s, _ := ds["default_dir"].(string); s == "" {
		ds["default_dir"] = filepath.ToSlash(fileRoot)
	}
}

func legacySHA256(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (a *App) fileRoot() string {
	if v := strings.TrimSpace(os.Getenv("DOCKWER_FILE_ROOT")); v != "" {
		return filepath.Clean(v)
	}
	if _, err := os.Stat("/app"); err == nil && a.rootDir == "/app" {
		return "/app"
	}
	return a.rootDir
}

func (a *App) resolveStackRoot() string {
	if v := strings.TrimSpace(os.Getenv("DOCKWER_STACK_DIR")); v != "" {
		return filepath.Clean(v)
	}
	if v := strings.TrimSpace(os.Getenv("DOCKTER_STACK_DIR")); v != "" {
		return filepath.Clean(v)
	}
	if a.state != nil {
		if ds := mapValue(a.state.Settings["docker_settings"]); ds != nil {
			if v := strings.TrimSpace(stringValue(ds["docker_stack_directory"])); v != "" {
				return filepath.Clean(v)
			}
		}
	}
	return filepath.Join(a.dataDir, "compose")
}

func (a *App) composeFilename() string {
	if v := strings.TrimSpace(os.Getenv("DOCKWER_COMPOSE_FILENAME")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("DOCKTER_COMPOSE_FILENAME")); v != "" {
		return v
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if s, ok := a.state.Settings["docker_settings"].(map[string]any); ok {
		if v, _ := s["compose_filename"].(string); v != "" {
			return v
		}
	}
	return "compose.yaml"
}

func (a *App) statePath() string { return filepath.Join(a.dataDir, "state.json") }

func (a *App) marshalStateLocked() ([]byte, error) {
	// log() appends to state.Logs under logMu without holding mu.
	a.logMu.Lock()
	defer a.logMu.Unlock()
	return json.MarshalIndent(a.state, "", "  ")
}

func (a *App) saveLocked() error {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	b, err := a.marshalStateLocked()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(a.dataDir, "state-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	_ = f.Chmod(0o600)
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, a.statePath()); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (a *App) save() error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.saveLocked()
}

func (a *App) seedIcons() {
	defaults := map[string]string{
		"default.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="96" height="96" viewBox="0 0 96 96"><rect width="96" height="96" rx="22" fill="#0f766e"/><path d="M20 70V26h10l18 26 18-26h10v44H66V42L49 66 31 42v28z" fill="#fff"/></svg>`,
		"compose.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="96" height="96" viewBox="0 0 96 96"><rect width="96" height="96" rx="22" fill="#1d4ed8"/><path d="M20 36h56v12H20zM20 54h56v12H20z" fill="#fff"/><circle cx="48" cy="30" r="6" fill="#fff"/></svg>`,
		"nginx.svg":   `<svg xmlns="http://www.w3.org/2000/svg" width="96" height="96" viewBox="0 0 96 96"><rect width="96" height="96" rx="22" fill="#16a34a"/><path d="M26 70V26h8l28 32V26h8v44h-8L34 38v32z" fill="#fff"/></svg>`,
	}
	for name, content := range defaults {
		p := filepath.Join(a.iconsDir, name)
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			_ = os.WriteFile(p, []byte(content), 0o644)
		}
	}
}

func (a *App) log(level, message string) string {
	now := time.Now().Format("2006-01-02 15:04:05")
	line := fmt.Sprintf("%s [%s] %s", now, level, message)
	a.logMu.Lock()
	defer a.logMu.Unlock()
	a.state.Logs = append(a.state.Logs, line)
	if len(a.state.Logs) > 5000 {
		a.state.Logs = a.state.Logs[len(a.state.Logs)-5000:]
	}
	f, err := os.OpenFile(a.logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		_, _ = f.WriteString(line + "\n")
		_ = f.Close()
	}
	for ch := range a.logSubs {
		select {
		case ch <- line:
		default:
		}
	}
	return line
}

func (a *App) subscribeLogs() chan string {
	ch := make(chan string, 128)
	a.logMu.Lock()
	a.logSubs[ch] = struct{}{}
	a.logMu.Unlock()
	return ch
}

func (a *App) unsubscribeLogs(ch chan string) {
	a.logMu.Lock()
	delete(a.logSubs, ch)
	a.logMu.Unlock()
}

func (a *App) broadcastClear() {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	for ch := range a.logSubs {
		select {
		case ch <- "__CLEAR__":
		default:
		}
	}
}

func (a *App) getGroup(id int) *Group {
	for i := range a.state.Groups {
		if a.state.Groups[i].ID == id {
			return &a.state.Groups[i]
		}
	}
	return nil
}

func (a *App) getAgent(id string) *Agent {
	for i := range a.state.Agents {
		if a.state.Agents[i].ID == id {
			return &a.state.Agents[i]
		}
	}
	return nil
}

func (a *App) sortedGroups(includeHidden bool) []Group {
	out := make([]Group, 0, len(a.state.Groups))
	for _, g := range a.state.Groups {
		if includeHidden || !g.Hidden {
			out = append(out, g)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out
}

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }

func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func boolValue(v any, fallback bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return fallback
}

func numberValue(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case uint64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		s := strings.TrimSpace(n)
		if s != "" {
			if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				return f
			}
		}
	}
	return 0
}

func mapValue(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func anySlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

func stringSlice(v any) []string {
	if ss, ok := v.([]string); ok {
		out := make([]string, len(ss))
		copy(out, ss)
		return out
	}
	arr := anySlice(v)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
