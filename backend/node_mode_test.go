package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNodeOnlyMode(t *testing.T) {
	t.Setenv("DOCKWER_NODE_ONLY", "")
	t.Setenv("DOCKWER_ALLOW_WEB_UI", "")
	t.Setenv("DOCKWER_API_TOKEN", "")
	a := &App{}
	if a.nodeOnlyMode() {
		t.Fatal("normal instance without API token must keep web UI")
	}
	t.Setenv("DOCKWER_API_TOKEN", "node-secret")
	if !a.nodeOnlyMode() {
		t.Fatal("instance with DOCKWER_API_TOKEN must use node-only mode by default")
	}
	t.Setenv("DOCKWER_ALLOW_WEB_UI", "1")
	if a.nodeOnlyMode() {
		t.Fatal("DOCKWER_ALLOW_WEB_UI=1 should explicitly permit web UI")
	}
	t.Setenv("DOCKWER_NODE_ONLY", "0")
	if a.nodeOnlyMode() {
		t.Fatal("DOCKWER_NODE_ONLY=0 should explicitly disable node-only mode")
	}
	t.Setenv("DOCKWER_NODE_ONLY", "1")
	t.Setenv("DOCKWER_API_TOKEN", "")
	if !a.nodeOnlyMode() {
		t.Fatal("DOCKWER_NODE_ONLY=1 must force node-only mode")
	}
}

func TestNodeOnlyRejectsJWTButAcceptsMachineToken(t *testing.T) {
	t.Setenv("DOCKWER_NODE_ONLY", "1")
	t.Setenv("DOCKWER_API_TOKEN", "node-secret")
	a := &App{jwtSecret: "jwt-secret"}
	jwt := a.signToken("admin", "Standard")
	if a.isValidToken(jwt) {
		t.Fatal("JWT sessions must not be accepted in node-only mode")
	}
	if !a.isValidToken("node-secret") {
		t.Fatal("machine token must be accepted in node-only mode")
	}
}

func TestNodeOnlyBlocksLoginAndWebUI(t *testing.T) {
	t.Setenv("DOCKWER_NODE_ONLY", "1")
	t.Setenv("DOCKWER_API_TOKEN", "node-secret")
	a := &App{}
	mux := http.NewServeMux()
	a.registerPublic(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/login/access-token", strings.NewReader("username=admin&password=password"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("login endpoint should be 403 in node-only mode, got %d: %s", rr.Code, rr.Body.String())
	}
	ui := httptest.NewRecorder()
	a.serveStatic(ui, httptest.NewRequest(http.MethodGet, "/", nil))
	if ui.Code != http.StatusNotFound || !strings.Contains(ui.Body.String(), "API only") {
		t.Fatalf("web UI should be blocked in node-only mode, got %d: %s", ui.Code, ui.Body.String())
	}
}
