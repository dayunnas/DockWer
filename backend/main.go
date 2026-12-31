package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const dockWerVersion = "1.7.7"

func (a *App) serveStatic(w http.ResponseWriter, r *http.Request) {
	if a.nodeOnlyMode() {
		writeJSON(w, http.StatusNotFound, map[string]any{"success": false, "message": "DockWer remote node: API only, web UI disabled"})
		return
	}
	publicDir := filepath.Join(a.rootDir, "public")
	siteDir := filepath.Join(a.rootDir, "site")
	path := r.URL.Path
	if strings.HasPrefix(path, "/assets/") {
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
	}
	switch path {
	case "/home", "/landing":
		http.ServeFile(w, r, filepath.Join(siteDir, "index.html"))
		return
	case "/docs":
		http.ServeFile(w, r, filepath.Join(siteDir, "docs.html"))
		return
	}
	if strings.HasPrefix(path, "/site/") {
		http.StripPrefix("/site/", http.FileServer(http.Dir(siteDir))).ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(path, "/agent/") {
		http.StripPrefix("/agent/", http.FileServer(http.Dir(filepath.Join(a.rootDir, "agent")))).ServeHTTP(w, r)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimPrefix(filepath.Clean("/"+path), "/")
	if rel == "" || rel == "." {
		rel = "index.html"
	}
	full := filepath.Join(publicDir, filepath.FromSlash(rel))
	if !strings.HasPrefix(full, publicDir+string(os.PathSeparator)) && full != publicDir {
		http.NotFound(w, r)
		return
	}
	if st, err := os.Stat(full); err == nil && !st.IsDir() {
		http.ServeFile(w, r, full)
		return
	}
	if filepath.Ext(rel) != "" {
		http.NotFound(w, r)
		return
	}
	index := filepath.Join(publicDir, "index.html")
	if _, err := os.Stat(index); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	http.ServeFile(w, r, index)
}

func (a *App) buildHandler() http.Handler {
	root := http.NewServeMux()
	a.registerPublic(root)

	protected := http.NewServeMux()
	a.registerCore(protected)
	a.registerDocker(protected)
	a.registerAgents(protected)
	a.registerFiles(protected)
	root.Handle("/api/v1/", a.authMiddleware(protected))
	root.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 404, map[string]any{"success": false, "message": "接口不存在", "detail": "Not Found"})
	})
	root.HandleFunc("/", a.serveStatic)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		w.Header().Set("Access-Control-Allow-Headers", "*")
		w.Header().Set("Access-Control-Allow-Methods", "*")
		w.Header().Set("Access-Control-Expose-Headers", "*")
		if r.Method == http.MethodOptions {
			w.WriteHeader(204)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/") && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			a.handleWS(w, r)
			return
		}
		root.ServeHTTP(w, r)
	})
}

func main() {
	app, err := NewApp()
	if err != nil {
		log.Fatalf("failed to initialize DockWer Go backend: %v", err)
	}
	host := envOr("DOCKWER_HOST", "0.0.0.0")
	port := envOr("DOCKWER_PORT", "9028")
	handler := app.buildHandler()
	srv := &http.Server{
		Addr:              host + ":" + port,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
	}
	line := fmt.Sprintf("DockWer Go backend started: http://localhost:%s (mode: real, Go %s, data: %s)", port, goVersion(), app.dataDir)
	log.Println(line)
	app.log("INFO", line)
	app.startImageUpdateLoop()
	app.startAgentTrafficLoop()
	app.startTelegramBotLoop()
	app.startDockerBotScheduler()
	go func() {
		time.Sleep(2 * time.Second)
		cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = app.syncContainers(cctx)
	}()
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}

func goVersion() string {
	return runtime.Version()
}
