package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type ctxKey string

const userCtxKey ctxKey = "dockwer-user"

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (a *App) signToken(username, level string) string {
	header := b64url([]byte(`{"alg":"HS256","typ":"JWT"}`))
	now := time.Now().Unix()
	payloadObj := map[string]any{
		"sub": username, "username": username, "level": level,
		"iat": now, "exp": now + 7*86400,
	}
	pb, _ := json.Marshal(payloadObj)
	payload := b64url(pb)
	mac := hmac.New(sha256.New, []byte(a.jwtSecret))
	mac.Write([]byte(header + "." + payload))
	return header + "." + payload + "." + b64url(mac.Sum(nil))
}

func (a *App) verifyJWT(token string) (map[string]any, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, false
	}
	mac := hmac.New(sha256.New, []byte(a.jwtSecret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	expected := b64url(mac.Sum(nil))
	if !hmac.Equal([]byte(parts[2]), []byte(expected)) {
		return nil, false
	}
	pb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}
	var payload map[string]any
	if json.Unmarshal(pb, &payload) != nil {
		return nil, false
	}
	if exp, ok := payload["exp"].(float64); ok && int64(exp) < time.Now().Unix() {
		return nil, false
	}
	return payload, true
}

func (a *App) machineToken() string {
	if v := strings.TrimSpace(osGetenv("DOCKWER_API_TOKEN")); v != "" {
		return v
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if gs, ok := a.state.Settings["global_settings"].(map[string]any); ok {
		t := strings.TrimSpace(stringValue(gs["api_token"]))
		switch strings.ToLower(t) {
		case "", "dockter", "dockwer", "api_token":
			return ""
		default:
			return t
		}
	}
	return ""
}

func (a *App) isMachineToken(token string) bool {
	cfg := a.machineToken()
	if cfg == "" || token == "" {
		return false
	}
	return hmac.Equal([]byte(token), []byte(cfg))
}

// nodeOnlyMode locks an instance dedicated to remote-agent use down to the
// machine-token API: web login, JWT sessions and static admin UI are disabled.
// It is enabled automatically when DOCKWER_API_TOKEN is set, unless
// DOCKWER_ALLOW_WEB_UI=1 is explicitly configured.
func (a *App) nodeOnlyMode() bool {
	if v := strings.ToLower(strings.TrimSpace(osGetenv("DOCKWER_NODE_ONLY"))); v != "" {
		switch v {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	if v := strings.ToLower(strings.TrimSpace(osGetenv("DOCKWER_ALLOW_WEB_UI"))); v == "1" || v == "true" || v == "yes" || v == "on" {
		return false
	}
	return strings.TrimSpace(osGetenv("DOCKWER_API_TOKEN")) != ""
}

func (a *App) isValidToken(token string) bool {
	if a.nodeOnlyMode() {
		return a.isMachineToken(token)
	}
	if _, ok := a.verifyJWT(token); ok {
		return true
	}
	return a.isMachineToken(token)
}

func tokenFromRequest(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	if t := r.URL.Query().Get("token"); t != "" {
		return t
	}
	return r.URL.Query().Get("access_token")
}

func (a *App) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := tokenFromRequest(r)
		if a.nodeOnlyMode() {
			if a.isMachineToken(token) {
				ctx := context.WithValue(r.Context(), userCtxKey, map[string]any{"username": "dockwer-node", "level": "API", "machine": true})
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			writeJSON(w, 401, map[string]any{"detail": "远程节点仅允许 API Token 访问", "success": false, "message": "远程节点仅允许 API Token 访问"})
			return
		}
		if a.isMachineToken(token) {
			ctx := context.WithValue(r.Context(), userCtxKey, map[string]any{"username": "dockwer-node", "level": "API", "machine": true})
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		payload, ok := a.verifyJWT(token)
		if !ok {
			writeJSON(w, 401, map[string]any{"detail": "Not authenticated", "success": false, "message": "未登录或登录已过期"})
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, payload)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *App) checkPassword(password string) bool {
	a.mu.RLock()
	stored := a.state.Auth.PasswordHash
	a.mu.RUnlock()
	if strings.HasPrefix(stored, "$2a$") || strings.HasPrefix(stored, "$2b$") || strings.HasPrefix(stored, "$2y$") {
		return bcrypt.CompareHashAndPassword([]byte(stored), []byte(password)) == nil
	}
	return legacySHA256(password) == stored
}

func hashPassword(password string) string {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return legacySHA256(password)
	}
	return string(hash)
}

func (a *App) setPassword(password string) {
	hash := hashPassword(password)
	a.mu.Lock()
	a.state.Auth.PasswordHash = hash
	a.mu.Unlock()
}

func currentUser(r *http.Request) map[string]any {
	if v, ok := r.Context().Value(userCtxKey).(map[string]any); ok {
		return v
	}
	return map[string]any{}
}
