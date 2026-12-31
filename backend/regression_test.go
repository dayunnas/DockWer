package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestApp(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	t.Setenv("DOCKWER_ROOT_DIR", root)
	t.Setenv("DOCKWER_DATA_DIR", filepath.Join(root, "data"))
	t.Setenv("DOCKWER_STACK_DIR", filepath.Join(root, "compose"))
	t.Setenv("DOCKWER_FILE_ROOT", filepath.Join(root, "files"))
	if err := os.MkdirAll(filepath.Join(root, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	return app
}

func TestStateAtomicSaveCloneAndNormalize(t *testing.T) {
	app := newTestApp(t)

	// Concurrent saves must leave valid JSON and zero leftover temp files.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			app.mu.Lock()
			app.state.Configs[fmt.Sprintf("k%d", i)] = i
			_ = app.saveLocked()
			app.mu.Unlock()
		}()
	}
	wg.Wait()

	raw, err := os.ReadFile(app.statePath())
	if err != nil {
		t.Fatal(err)
	}
	var parsed State
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("saved state.json is invalid JSON: %v", err)
	}
	entries, err := os.ReadDir(app.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), "state-") && strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("leftover temp file found: %s", ent.Name())
		}
	}

	// normalizeState must populate nil slices/maps and clone search_engines.
	st := &State{
		Settings: map[string]any{
			"search_engines_settings": map[string]any{"show_search_box": true},
		},
	}
	app.normalizeState(st)
	if st.Containers == nil || st.Agents == nil || st.Logs == nil || st.ImageUpgrades == nil || st.UpdateNotified == nil || st.AgentDailyTraffic == nil {
		t.Fatalf("normalizeState left nil collection(s): %#v", st)
	}
	if st.CurrentBackground == nil || st.Settings["file_manager_settings"] == nil {
		t.Fatalf("normalizeState missing background/file_manager defaults")
	}
	se := mapValue(st.Settings["search_engines"])
	if !boolValue(se["show_search_box"], false) {
		t.Fatalf("search_engines not cloned from search_engines_settings")
	}
	se["show_search_box"] = false
	if !boolValue(mapValue(st.Settings["search_engines_settings"])["show_search_box"], false) {
		t.Fatalf("mutating cloned search_engines mutated search_engines_settings")
	}

	// numberValue should parse valid numeric strings and reject NaN/Inf.
	if got := numberValue("42.5"); got != 42.5 {
		t.Fatalf("numberValue(\"42.5\") = %v, want 42.5", got)
	}
	if got := numberValue(uint64(128)); got != 128 {
		t.Fatalf("numberValue(uint64(128)) = %v, want 128", got)
	}
	for _, bad := range []any{"NaN", "Inf", "-Inf", "abc", ""} {
		if got := numberValue(bad); got != 0 {
			t.Fatalf("numberValue(%#v) = %v, want 0", bad, got)
		}
	}
}

func TestSelfContainerAndComposeProtection(t *testing.T) {
	app := newTestApp(t)
	t.Setenv("DOCKWER_SELF_CONTAINER", "dockwer-main")
	t.Setenv("DOCKWER_SELF_ID", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")

	if !app.isSelfContainerIdentity("dockwer-main", "", "") {
		t.Fatal("should match DOCKWER_SELF_CONTAINER")
	}
	if !app.isSelfContainerIdentity("0123456789ab", "", "") {
		t.Fatal("should match 12-char prefix of DOCKWER_SELF_ID")
	}
	if app.isSelfContainerIdentity("nginx-web", "fedcba987654", "nginx-web") {
		t.Fatal("unrelated container must not match self")
	}

	for _, action := range []string{"stop", "kill", "pause"} {
		err := app.containerAction(context.Background(), "dockwer-main", action)
		he, ok := err.(*HTTPError)
		if !ok || he.Status != 400 {
			t.Fatalf("containerAction(self, %s) err = %v, want 400 HTTPError", action, err)
		}
	}
	if err := app.containerAction(context.Background(), "nginx-web", "bogus"); err == nil {
		t.Fatal("expected error for unsupported action")
	}

	// Compose protection by project name and container_name.
	projDir := filepath.Join(app.stackRoot, "my-stack")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	composeFile := filepath.Join(projDir, "compose.yaml")
	if err := os.WriteFile(composeFile, []byte("services:\n  app:\n    image: alpine\n    container_name: dockwer-main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !app.composeContainsSelf(&ComposeProject{Name: "my-stack", Dir: projDir, File: composeFile}) {
		t.Fatal("composeContainsSelf should detect container_name matching self")
	}
	if _, err := app.enqueueComposeTask("my-stack", "stop", false); err == nil {
		t.Fatal("enqueueComposeTask should block self compose project")
	}
	if err := app.removeComposeProject(context.Background(), "my-stack", true); err == nil {
		t.Fatal("removeComposeProject should block self compose project")
	}
	if slugProjectName("MyApp-01") != "myapp-01" {
		t.Fatalf("slugProjectName = %q, want myapp-01", slugProjectName("MyApp-01"))
	}

	// autoUpdateCandidates should exclude self even if selected & HasUpdate=true.
	app.mu.Lock()
	app.state.Settings["docker_bot_settings"] = map[string]any{
		"auto_update_containers": []any{"dockwer-main", "web"},
		"auto_update_notify":     true,
	}
	app.state.Containers = []ContainerCard{
		{ID: "0123456789ab", Name: "dockwer-main", HasUpdate: true},
		{ID: "aaaaaaaaaaaa", Name: "web", HasUpdate: true},
	}
	app.mu.Unlock()
	app.docker = &DockerClient{baseURL: "http://127.0.0.1:1", client: &http.Client{Timeout: 50 * time.Millisecond}}
	targets, notify, selected := app.autoUpdateCandidates(context.Background())
	if !notify || selected != 2 || len(targets) != 1 || targets[0].Name != "web" {
		t.Fatalf("autoUpdateCandidates returned (%#v, %v, %d), want only web", targets, notify, selected)
	}
}

func TestBuildCreateBodyAndDockerRunValidation(t *testing.T) {
	inspect := map[string]any{
		"Id": "abcdef1234567890",
		"Config": map[string]any{
			"Image": "nginx:1.27",
			"Cmd":   []any{"nginx", "-g", "daemon off;"},
			"Env":   []any{"A=1"},
		},
		"HostConfig": map[string]any{
			"Binds":       []any{"/old:/data:rw"},
			"Mounts":      []any{map[string]any{"Type": "bind", "Source": "/old", "Target": "/data"}},
			"NetworkMode": "app-net",
		},
		"NetworkSettings": map[string]any{
			"Networks": map[string]any{
				"app-net": map[string]any{
					"Aliases":    []any{"web", "abcdef123456"},
					"Links":      []any{"db:db"},
					"IPAMConfig": map[string]any{"IPv4Address": "172.20.0.10"},
				},
			},
		},
	}
	body := buildCreateBodyFromInspect(inspect, map[string]any{
		"binds": []any{"/new:/data:ro"},
		"cmd":   nil,
	}, "", "web")
	hc := mapValue(body["HostConfig"])
	if _, hasMounts := hc["Mounts"]; hasMounts {
		t.Fatal("Mounts should be cleared when binds change")
	}
	if _, hasCmd := body["Cmd"]; hasCmd {
		t.Fatal("Cmd should be deleted when changes[\"cmd\"] is nil")
	}
	netCfg := mapValue(mapValue(body["NetworkingConfig"])["EndpointsConfig"])
	ep := mapValue(netCfg["app-net"])
	if ep == nil || stringValue(mapValue(ep["IPAMConfig"])["IPv4Address"]) != "172.20.0.10" {
		t.Fatalf("NetworkingConfig IPAMConfig not preserved: %#v", netCfg)
	}
	aliases := stringSlice(ep["Aliases"])
	if len(aliases) != 1 || aliases[0] != "web" {
		t.Fatalf("expected old shortID stripped from aliases, got %#v", aliases)
	}

	app := newTestApp(t)
	if _, err := app.startDockerRunTask("docker ps"); err == nil {
		t.Fatal("expected error for non-run command")
	}
	if _, err := app.startDockerRunTask("docker run --mount type=bind,src=/a,dst=/b --env-file .env"); err == nil {
		t.Fatal("expected error when image is missing after option arguments")
	}
}

func TestFileManagerPasteUploadAndEmptyZip(t *testing.T) {
	app := newTestApp(t)
	mux := http.NewServeMux()
	app.registerFiles(mux)
	root := app.fileRoot()

	srcDir := filepath.Join(root, "src")
	subDir := filepath.Join(srcDir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "hello.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "existing.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	postPaste := func(payload map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest("POST", "/api/v1/finder/paste", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	// Self and subdirectory paste must fail without creating nested target dir.
	if rr := postPaste(map[string]any{"source_path": srcDir, "target_path": srcDir, "operation": "copy"}); rr.Code != 400 {
		t.Fatalf("paste into self: got %d, want 400: %s", rr.Code, rr.Body.String())
	}
	if rr := postPaste(map[string]any{"source_path": srcDir, "target_path": subDir, "operation": "move"}); rr.Code != 400 {
		t.Fatalf("paste into subdir: got %d, want 400: %s", rr.Code, rr.Body.String())
	}
	trailingSubDir := filepath.Join(srcDir, "nonexistent") + string(os.PathSeparator)
	if rr := postPaste(map[string]any{"source_path": srcDir, "target_path": trailingSubDir, "operation": "copy"}); rr.Code != 400 {
		t.Fatalf("paste into nonexistent trailing-slash subdir: got %d, want 400", rr.Code)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "nonexistent")); !os.IsNotExist(err) {
		t.Fatal("rejected paste created nonexistent directory inside source")
	}

	// Cut onto existing target must return 409 and preserve both files.
	existingFile := filepath.Join(root, "existing.txt")
	if rr := postPaste(map[string]any{"source_path": filepath.Join(srcDir, "hello.txt"), "target_path": existingFile, "operation": "cut"}); rr.Code != 409 {
		t.Fatalf("cut onto existing file: got %d, want 409: %s", rr.Code, rr.Body.String())
	}
	if got, _ := os.ReadFile(filepath.Join(root, "existing.txt")); string(got) != "keep" {
		t.Fatalf("existing.txt overwritten on 409: %q", got)
	}

	// Copy onto existing target creates unique sibling instead of overwriting.
	if rr := postPaste(map[string]any{"source_path": filepath.Join(srcDir, "hello.txt"), "target_path": existingFile, "operation": "copy"}); rr.Code != 200 {
		t.Fatalf("copy onto existing file: got %d, want 200: %s", rr.Code, rr.Body.String())
	}
	if got, _ := os.ReadFile(filepath.Join(root, "existing.txt")); string(got) != "keep" {
		t.Fatalf("existing.txt was overwritten by copy: %q", got)
	}

	// Empty directory download zip should contain "<dir>/.keep", not "/.keep".
	emptyDir := filepath.Join(root, "emptybox")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dlReq := httptest.NewRequest("GET", "/api/v1/finder/download?path="+url.QueryEscape(emptyDir), nil)
	dlRR := httptest.NewRecorder()
	mux.ServeHTTP(dlRR, dlReq)
	if dlRR.Code != 200 {
		t.Fatalf("download empty dir: got %d", dlRR.Code)
	}
	zr, err := zip.NewReader(bytes.NewReader(dlRR.Body.Bytes()), int64(dlRR.Body.Len()))
	if err != nil {
		t.Fatalf("invalid zip response: %v", err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "emptybox/.keep" {
		t.Fatalf("unexpected zip entries for empty dir: %#v", zr.File)
	}

	// upload-folder-package rejects invalid folder_name "..".
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("target_path", root)
	_ = mw.WriteField("folder_name", "..")
	fw, _ := mw.CreateFormFile("file", "bundle.zip")
	_, _ = fw.Write([]byte("not-a-zip"))
	_ = mw.Close()
	upReq := httptest.NewRequest("POST", "/api/v1/finder/upload-folder-package", &body)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upRR := httptest.NewRecorder()
	mux.ServeHTTP(upRR, upReq)
	if upRR.Code != 400 {
		t.Fatalf("upload-folder-package with '..': got %d, want 400: %s", upRR.Code, upRR.Body.String())
	}
}

func TestWSUTF8ChunkBufferAndResize(t *testing.T) {
	var buf utf8ChunkBuffer
	sample := []byte("你好🚀世界")
	// Split right inside multi-byte sequences.
	out := buf.push(sample[:2]) + buf.push(sample[2:7]) + buf.push(sample[7:10]) + buf.push(sample[10:]) + buf.flush()
	if out != string(sample) {
		t.Fatalf("reconstructed UTF-8 = %q, want %q", out, string(sample))
	}

	// Incomplete trailing bytes flushed at EOF turn into replacement char.
	var broken utf8ChunkBuffer
	got := broken.push([]byte{0xe4, 0xbd}) + broken.flush()
	if got != "\uFFFD" {
		t.Fatalf("broken flush = %q, want U+FFFD", got)
	}

	h, w := parseWSResize(map[string]any{"rows": "40", "cols": "120"})
	if h != 40 || w != 120 {
		t.Fatalf("parseWSResize string numbers = (%d, %d), want (40, 120)", h, w)
	}
	h2, w2 := parseWSResize(map[string]any{"height": -5, "width": 0})
	if h2 != 24 || w2 != 80 {
		t.Fatalf("parseWSResize fallback = (%d, %d), want (24, 80)", h2, w2)
	}
}

func TestDaemonConfigCorruptGuardAndPreserveFields(t *testing.T) {
	app := newTestApp(t)
	tmpDaemon := filepath.Join(t.TempDir(), "daemon.json")
	origPath := dockerDaemonJSON
	origReload := reloadDockerDaemon
	dockerDaemonJSON = tmpDaemon
	reloadDockerDaemon = func() bool { return false }
	t.Cleanup(func() {
		dockerDaemonJSON = origPath
		reloadDockerDaemon = origReload
	})

	// Corrupt daemon.json must fail GET (500) and abort SAVE (400) without clobbering.
	if err := os.WriteFile(tmpDaemon, []byte("{bad-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	getRR := httptest.NewRecorder()
	app.handleDockerDaemonGet(getRR, httptest.NewRequest("GET", "/api/v1/docker_daemon/config", nil))
	if getRR.Code != 500 {
		t.Fatalf("corrupt daemon.json GET = %d, want 500", getRR.Code)
	}
	saveRR := httptest.NewRecorder()
	app.handleDockerDaemonSave(saveRR, httptest.NewRequest("POST", "/api/v1/docker_daemon/config", strings.NewReader(`{"registry_mirrors":["https://m.example"]}`)))
	if saveRR.Code != 400 {
		t.Fatalf("corrupt daemon.json SAVE = %d, want 400", saveRR.Code)
	}
	if raw, _ := os.ReadFile(tmpDaemon); string(raw) != "{bad-json" {
		t.Fatalf("corrupt daemon.json was overwritten: %q", raw)
	}

	// Valid daemon.json preserves unrelated keys like data-root.
	if err := os.WriteFile(tmpDaemon, []byte(`{"data-root":"/mnt/docker","log-driver":"json-file"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	saveRR2 := httptest.NewRecorder()
	app.handleDockerDaemonSave(saveRR2, httptest.NewRequest("POST", "/api/v1/docker_daemon/config", strings.NewReader(`{"registry_mirrors":[{"url":"https://mirror.example"}],"proxy":{"enabled":true,"server":"http://127.0.0.1:7890","no_proxy":"localhost"}}`)))
	if saveRR2.Code != 200 {
		t.Fatalf("valid daemon.json SAVE = %d: %s", saveRR2.Code, saveRR2.Body.String())
	}
	savedRaw, err := os.ReadFile(tmpDaemon)
	if err != nil {
		t.Fatal(err)
	}
	var savedCfg map[string]any
	if err := json.Unmarshal(savedRaw, &savedCfg); err != nil {
		t.Fatal(err)
	}
	if savedCfg["data-root"] != "/mnt/docker" || savedCfg["log-driver"] != "json-file" {
		t.Fatalf("unrelated daemon.json fields lost: %#v", savedCfg)
	}
	proxies := mapValue(savedCfg["proxies"])
	if stringValue(proxies["http-proxy"]) != "http://127.0.0.1:7890" {
		t.Fatalf("proxies not written properly: %#v", savedCfg)
	}
}

func TestSelfUpdateRejectsMissingBinaryAndConcurrentLock(t *testing.T) {
	root := t.TempDir()
	stage := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "dockwer-go"), []byte("keep-bin"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "public"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "public", "index.html"), []byte("keep-ui"), 0o644)
	_ = os.WriteFile(filepath.Join(stage, "dockwer-go"), []byte{}, 0o755)

	if err := applyStagedUpdate(root, stage); err == nil {
		t.Fatal("applyStagedUpdate should reject empty staged binary")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "dockwer-go")); string(got) != "keep-bin" {
		t.Fatalf("existing binary modified on failure: %q", got)
	}

	app := newTestApp(t)
	selfUpdateMu.Lock()
	defer selfUpdateMu.Unlock()
	rr := httptest.NewRecorder()
	app.handleSelfUpdate(rr, httptest.NewRequest("POST", "/api/v1/system/self-update", nil))
	if rr.Code != 409 {
		t.Fatalf("concurrent self-update got %d, want 409: %s", rr.Code, rr.Body.String())
	}
}

func TestAuthRateLimitProxyChallengeTelegramAndAgentTraffic(t *testing.T) {
	app := newTestApp(t)
	mux := http.NewServeMux()
	app.registerPublic(mux)

	for i := 0; i < 10; i++ {
		req := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
		req.RemoteAddr = "203.0.113.5:1234"
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		if rr.Code != 401 {
			t.Fatalf("attempt %d got %d, want 401", i+1, rr.Code)
		}
	}
	blockedReq := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"admin","password":"password"}`))
	blockedReq.RemoteAddr = "203.0.113.5:1234"
	blockedRR := httptest.NewRecorder()
	mux.ServeHTTP(blockedRR, blockedReq)
	if blockedRR.Code != 429 {
		t.Fatalf("11th attempt got %d, want 429", blockedRR.Code)
	}

	// Another client IP still succeeds.
	okReq := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"admin","password":"password"}`))
	okReq.RemoteAddr = "203.0.113.6:1234"
	okRR := httptest.NewRecorder()
	mux.ServeHTTP(okRR, okReq)
	if okRR.Code != 200 {
		t.Fatalf("other IP got %d, want 200: %s", okRR.Code, okRR.Body.String())
	}

	// Bearer challenge parsing & skip list parsing.
	params := parseBearerChallenge(`Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope=repository:library/nginx:pull`)
	if params["realm"] != "https://auth.docker.io/token" || params["service"] != "registry.docker.io" || params["scope"] != "repository:library/nginx:pull" {
		t.Fatalf("unexpected bearer params: %#v", params)
	}
	skip := parseSkipContainers("/alpha, beta;\n/gamma")
	if !skip["alpha"] || !skip["beta"] || !skip["gamma"] || len(skip) != 3 {
		t.Fatalf("unexpected skip map: %#v", skip)
	}

	// Telegram message splitting.
	chunks := splitTelegramMessage("line1\nline2\n"+strings.Repeat("字", 15)+"\nend", 10)
	if len(chunks) < 4 {
		t.Fatalf("expected >=4 chunks, got %#v", chunks)
	}
	for _, ch := range chunks {
		if len([]rune(ch)) > 10 {
			t.Fatalf("chunk exceeded 10 runes: %q", ch)
		}
	}

	// HTTP proxy selection from global_settings.
	app.mu.Lock()
	app.state.Settings["global_settings"] = map[string]any{"http_proxy": "http://127.0.0.1:7890"}
	app.mu.Unlock()
	pu, err := app.httpProxyURL(httptest.NewRequest("GET", "https://example.com", nil))
	if err != nil || pu == nil || pu.String() != "http://127.0.0.1:7890" {
		t.Fatalf("httpProxyURL = (%v, %v), want http://127.0.0.1:7890", pu, err)
	}

	// Ping invalid port validation.
	pingRR := httptest.NewRecorder()
	app.handlePing(pingRR, httptest.NewRequest("GET", "/api/v1/ping?target=127.0.0.1&port=99999", nil))
	if pingRR.Code != 400 {
		t.Fatalf("invalid ping port got %d, want 400", pingRR.Code)
	}

	// Concurrent collectAgentTraffic and 90-day pruning.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/system/stats" && r.Header.Get("X-API-Token") == "tok-1" {
			_, _ = io.WriteString(w, `{"success":true,"data":{"total_upload":3000,"total_download":5000}}`)
			return
		}
		w.WriteHeader(401)
	}))
	defer srv.Close()

	oldDay := time.Now().AddDate(0, 0, -120).Format("2006-01-02")
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	app.mu.Lock()
	app.state.Agents = []Agent{{ID: "ag1", Name: "node1", RemoteAddress: srv.URL, Token: "tok-1", Enabled: true}}
	app.state.AgentDailyTraffic = map[string]map[string]AgentTrafficDay{
		"ag1": {
			oldDay:    {TotalUploadBytes: 100, TotalDownloadBytes: 100},
			yesterday: {TotalUploadBytes: 1000, TotalDownloadBytes: 2000},
		},
	}
	app.mu.Unlock()

	app.collectAgentTraffic()

	today := time.Now().Format("2006-01-02")
	app.mu.RLock()
	days := app.state.AgentDailyTraffic["ag1"]
	app.mu.RUnlock()
	if _, exists := days[oldDay]; exists {
		t.Fatalf("traffic older than 90 days (%s) should be pruned", oldDay)
	}
	if days[today].UploadBytes != 2000 || days[today].DownloadBytes != 3000 {
		t.Fatalf("unexpected traffic delta today: %#v", days[today])
	}
}

func TestRestoreTraversalGuardSplitImageRefAndSyncContainers(t *testing.T) {
	app := newTestApp(t)
	origSecret := app.state.JWTSecret

	// Build a backup zip with a clean state.json, one valid icon, and one traversal entry.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	wState, _ := zw.Create("state.json")
	_ = json.NewEncoder(wState).Encode(State{
		JWTSecret: "attacker-secret",
		Configs:   map[string]any{"restored": true},
	})
	wIcon, _ := zw.Create("icons/custom.svg")
	_, _ = wIcon.Write([]byte("<svg/>"))
	wEvil, _ := zw.Create("icons/../../escaped.txt")
	_, _ = wEvil.Write([]byte("pwned"))
	_ = zw.Close()

	var reqBody bytes.Buffer
	mw := multipart.NewWriter(&reqBody)
	fw, _ := mw.CreateFormFile("file", "backup.zip")
	_, _ = fw.Write(zipBuf.Bytes())
	_ = mw.Close()
	req := httptest.NewRequest("POST", "/api/v1/system/restore", &reqBody)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rr := httptest.NewRecorder()
	app.handleRestore(rr, req)
	if rr.Code != 200 {
		t.Fatalf("handleRestore failed (%d): %s", rr.Code, rr.Body.String())
	}
	if app.state.JWTSecret != origSecret {
		t.Fatalf("JWTSecret overwritten on restore: got %q, want %q", app.state.JWTSecret, origSecret)
	}
	if !boolValue(app.state.Configs["restored"], false) {
		t.Fatalf("restored config missing: %#v", app.state.Configs)
	}
	if _, err := os.Stat(filepath.Join(app.iconsDir, "custom.svg")); err != nil {
		t.Fatalf("valid icon not restored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(app.dataDir), "escaped.txt")); !os.IsNotExist(err) {
		t.Fatal("path traversal zip entry escaped dataDir")
	}

	// splitImageRef cases including docker.io official library normalization.
	cases := []struct {
		in, reg, repo, tag string
	}{
		{"nginx", "registry-1.docker.io", "library/nginx", "latest"},
		{"docker.io/nginx:1.27", "registry-1.docker.io", "library/nginx", "1.27"},
		{"ghcr.io/org/app:v2", "ghcr.io", "org/app", "v2"},
		{"localhost:5000/ns/img:dev@sha256:deadbeef", "localhost:5000", "ns/img", "dev"},
	}
	for _, tc := range cases {
		reg, repo, tag := splitImageRef(tc.in)
		if reg != tc.reg || repo != tc.repo || tag != tc.tag {
			t.Fatalf("splitImageRef(%q) = (%q, %q, %q), want (%q, %q, %q)", tc.in, reg, repo, tag, tc.reg, tc.repo, tc.tag)
		}
	}

	// syncContainers honors skip_update_check_containers and new_container_* settings.
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1.41/containers/json":
			_, _ = io.WriteString(w, `[
				{"Id":"1111111111112222","Names":["/skip-app"],"Image":"nginx:latest","State":"exited","Created":100,"Labels":{}},
				{"Id":"3333333333334444","Names":["/fresh-app"],"Image":"redis:7","State":"exited","Created":200,"Labels":{}}
			]`)
		case strings.HasSuffix(r.URL.Path, "/json"):
			_, _ = io.WriteString(w, `{"State":{"StartedAt":"0001-01-01T00:00:00Z","FinishedAt":"0001-01-01T00:00:00Z","ExitCode":0}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer dockerSrv.Close()
	app.docker = &DockerClient{baseURL: dockerSrv.URL, client: dockerSrv.Client()}

	app.mu.Lock()
	app.state.Groups = []Group{
		{ID: 1, GroupName: "Default", Priority: 1},
		{ID: 2, GroupName: "Apps", Priority: 2},
	}
	app.state.Containers = []ContainerCard{
		{ID: "111111111111", Name: "skip-app", Image: "nginx:latest", HasUpdate: true, Priority: 5, GroupID: intPtr(2)},
	}
	app.state.ImageUpgrades = map[string]bool{"nginx:latest": true, "redis:7": true}
	app.state.Settings["docker_settings"] = map[string]any{"skip_update_check_containers": "skip-app"}
	app.state.Settings["dashboard"] = map[string]any{
		"new_container_default_group":    2,
		"new_container_position":         "last",
		"new_container_show_on_homepage": false,
	}
	app.mu.Unlock()

	cards, err := app.syncContainers(context.Background())
	if err != nil {
		t.Fatalf("syncContainers failed: %v", err)
	}
	if len(cards) != 2 {
		t.Fatalf("expected 2 cards, got %d", len(cards))
	}
	byName := map[string]ContainerCard{}
	for _, c := range cards {
		byName[c.Name] = c
	}
	if byName["skip-app"].HasUpdate {
		t.Fatal("skipped existing container should have HasUpdate cleared")
	}
	fresh := byName["fresh-app"]
	if !fresh.HasUpdate || fresh.ShowOnHomepage || fresh.GroupID == nil || *fresh.GroupID != 2 || fresh.Priority <= 5 {
		t.Fatalf("unexpected fresh card properties: %#v", fresh)
	}
}

func TestSafeZipRelAndAgentProxy(t *testing.T) {
	if got := safeZipRel("../../evil.txt"); got != "" {
		t.Fatalf("safeZipRel traversal = %q, want empty", got)
	}
	if got := safeZipRel("a/../../evil.txt"); got != "" {
		t.Fatalf("safeZipRel nested traversal = %q, want empty", got)
	}
	if got := safeZipRel(`C:\evil.txt`); got != "" {
		t.Fatalf("safeZipRel drive path = %q, want empty", got)
	}
	if got := safeZipRel("./sub/../ok.txt"); got != "ok.txt" {
		t.Fatalf("safeZipRel normalized = %q, want ok.txt", got)
	}
	if got := safeZipRel("/leading/..foo.txt"); got != "leading/..foo.txt" {
		t.Fatalf("safeZipRel dot-prefixed file = %q, want leading/..foo.txt", got)
	}

	app := newTestApp(t)
	mux := http.NewServeMux()
	app.registerFiles(mux)
	app.registerAgents(mux)

	// upload-folder-package extracts valid zip entries and skips traversal paths.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	wf, _ := zw.Create("sub/good.txt")
	_, _ = wf.Write([]byte("ok"))
	we, _ := zw.Create("../../escaped.txt")
	_, _ = we.Write([]byte("bad"))
	_ = zw.Close()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("target_path", app.fileRoot())
	_ = mw.WriteField("folder_name", "pkg")
	fw, _ := mw.CreateFormFile("file", "pkg.zip")
	_, _ = fw.Write(zipBuf.Bytes())
	_ = mw.Close()
	upReq := httptest.NewRequest("POST", "/api/v1/finder/upload-folder-package", &body)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upRR := httptest.NewRecorder()
	mux.ServeHTTP(upRR, upReq)
	if upRR.Code != 200 {
		t.Fatalf("upload-folder-package failed (%d): %s", upRR.Code, upRR.Body.String())
	}
	if got, err := os.ReadFile(filepath.Join(app.fileRoot(), "pkg", "sub", "good.txt")); err != nil || string(got) != "ok" {
		t.Fatalf("expected valid zip file extracted, got (%q, %v)", got, err)
	}
	if _, err := os.Stat(filepath.Join(app.fileRoot(), "escaped.txt")); !os.IsNotExist(err) {
		t.Fatal("traversal zip entry should not be written")
	}
	if _, err := os.Stat(filepath.Join(app.fileRoot(), "pkg", "escaped.txt")); !os.IsNotExist(err) {
		t.Fatal("traversal zip entry should be skipped rather than stripped into pkg/")
	}

	// Agent proxy tests: missing (404), disabled (503), ssh/terminal (400), JSON & SSE forwarding.
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Token") != "secret-tok" || r.Header.Get("Authorization") != "Bearer secret-tok" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/v1/containers/list":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"success":true,"query":"`+r.URL.RawQuery+`"}`)
		case "/api/v1/system/logging":
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, "data: hello-sse\n\n")
		default:
			w.WriteHeader(404)
		}
	}))
	defer remote.Close()

	app.mu.Lock()
	app.state.Agents = []Agent{
		{ID: "ag-on", Name: "on", RemoteAddress: remote.URL, Token: "secret-tok", Enabled: true},
		{ID: "ag-off", Name: "off", RemoteAddress: remote.URL, Token: "secret-tok", Enabled: false},
	}
	app.mu.Unlock()

	rrMiss := httptest.NewRecorder()
	mux.ServeHTTP(rrMiss, httptest.NewRequest("GET", "/api/v1/agents/unknown/containers/list", nil))
	if rrMiss.Code != 404 {
		t.Fatalf("missing agent status = %d, want 404", rrMiss.Code)
	}
	rrOff := httptest.NewRecorder()
	mux.ServeHTTP(rrOff, httptest.NewRequest("GET", "/api/v1/agents/ag-off/containers/list", nil))
	if rrOff.Code != 503 {
		t.Fatalf("disabled agent status = %d, want 503", rrOff.Code)
	}
	rrSSH := httptest.NewRecorder()
	mux.ServeHTTP(rrSSH, httptest.NewRequest("GET", "/api/v1/agents/ag-on/ssh/terminal", nil))
	if rrSSH.Code != 400 {
		t.Fatalf("ssh/terminal proxy status = %d, want 400", rrSSH.Code)
	}
	rrJSON := httptest.NewRecorder()
	mux.ServeHTTP(rrJSON, httptest.NewRequest("GET", "/api/v1/agents/ag-on/containers/list?all=1", nil))
	if rrJSON.Code != 200 || !strings.Contains(rrJSON.Body.String(), `"query":"all=1"`) {
		t.Fatalf("JSON proxy unexpected (%d): %s", rrJSON.Code, rrJSON.Body.String())
	}
	rrSSE := httptest.NewRecorder()
	mux.ServeHTTP(rrSSE, httptest.NewRequest("GET", "/api/v1/agents/ag-on/system/logging", nil))
	if rrSSE.Code != 200 || !strings.Contains(rrSSE.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(rrSSE.Body.String(), "data: hello-sse") {
		t.Fatalf("SSE proxy unexpected (%d, %q): %s", rrSSE.Code, rrSSE.Header().Get("Content-Type"), rrSSE.Body.String())
	}
}
