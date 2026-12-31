package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

var bearerParamRe = regexp.MustCompile(`([a-zA-Z0-9_]+)=(?:"([^"]*)"|([^,\s]+))`)

func parseBearerChallenge(header string) map[string]string {
	params := map[string]string{}
	rest := strings.TrimSpace(header)
	if len(rest) < 7 || !strings.EqualFold(rest[:7], "bearer ") {
		return params
	}
	for _, m := range bearerParamRe.FindAllStringSubmatch(rest[7:], -1) {
		key := strings.ToLower(m[1])
		val := m[2]
		if val == "" {
			val = m[3]
		}
		params[key] = val
	}
	return params
}

func splitImageRef(ref string) (registry, repo, tag string) {
	ref = strings.TrimSpace(ref)
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	if ref == "" || strings.HasPrefix(ref, "sha256:") || strings.HasPrefix(ref, "<none>") {
		return "", "", ""
	}
	first := strings.SplitN(ref, "/", 2)[0]
	rest := ref
	if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
		registry = first
		rest = strings.TrimPrefix(ref, first+"/")
	} else {
		registry = "registry-1.docker.io"
		rest = ref
		if !strings.Contains(rest, "/") {
			rest = "library/" + rest
		}
	}
	if registry == "docker.io" || registry == "index.docker.io" {
		registry = "registry-1.docker.io"
	}
	if registry == "registry-1.docker.io" && !strings.Contains(rest, "/") {
		rest = "library/" + rest
	}
	repo = rest
	tag = "latest"
	lastSlash := strings.LastIndex(rest, "/")
	if c := strings.LastIndex(rest, ":"); c > lastSlash {
		repo = rest[:c]
		tag = rest[c+1:]
	}
	return registry, repo, tag
}

// registryManifestDigest asks the registry for the digest of the tag's
// top-level manifest/index. This is the value Docker stores in RepoDigests,
// unlike `docker manifest inspect --verbose`, whose platform descriptors
// caused false-positive update flags for multi-arch images.
func (a *App) registryManifestDigest(ctx context.Context, ref string) (string, error) {
	registry, repo, tag := splitImageRef(ref)
	if registry == "" || repo == "" {
		return "", fmt.Errorf("unsupported image ref")
	}
	accept := "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json"
	tryScheme := func(scheme string) (string, error) {
		manifestURL := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", scheme, registry, repo, url.PathEscape(tag))
		doReq := func(method, token string) (*http.Response, error) {
			req, err := http.NewRequestWithContext(ctx, method, manifestURL, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Accept", accept)
			req.Header.Set("User-Agent", "DockWer/1.5")
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			return a.httpClient.Do(req)
		}
		token := ""
		resp, err := doReq(http.MethodHead, "")
		if err != nil {
			return "", err
		}
		if resp.StatusCode == http.StatusUnauthorized {
			www := resp.Header.Get("WWW-Authenticate")
			_ = resp.Body.Close()
			params := parseBearerChallenge(www)
			realm := params["realm"]
			if realm == "" {
				return "", fmt.Errorf("registry auth missing or unsupported")
			}
			tu, perr := url.Parse(realm)
			if perr != nil || tu == nil || (tu.Scheme != "http" && tu.Scheme != "https") || tu.Host == "" {
				return "", fmt.Errorf("registry auth invalid realm")
			}
			q := tu.Query()
			if params["service"] != "" {
				q.Set("service", params["service"])
			}
			scope := params["scope"]
			if scope == "" {
				scope = "repository:" + repo + ":pull"
			}
			q.Set("scope", scope)
			tu.RawQuery = q.Encode()
			treq, rerr := http.NewRequestWithContext(ctx, http.MethodGet, tu.String(), nil)
			if rerr != nil {
				return "", rerr
			}
			tresp, terr := a.httpClient.Do(treq)
			if terr != nil {
				return "", terr
			}
			var tj map[string]any
			_ = json.NewDecoder(io.LimitReader(tresp.Body, 1<<20)).Decode(&tj)
			_ = tresp.Body.Close()
			token = firstNonEmpty(stringValue(tj["token"]), stringValue(tj["access_token"]))
			if token == "" {
				return "", fmt.Errorf("registry token empty")
			}
			resp, err = doReq(http.MethodHead, token)
			if err != nil {
				return "", err
			}
		}
		digest := ""
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			digest = resp.Header.Get("Docker-Content-Digest")
		}
		status := resp.StatusCode
		_ = resp.Body.Close()
		if status == http.StatusMethodNotAllowed || (status >= 200 && status < 300 && digest == "") {
			gresp, gerr := doReq(http.MethodGet, token)
			if gerr != nil {
				return "", gerr
			}
			defer gresp.Body.Close()
			if gresp.StatusCode < 200 || gresp.StatusCode >= 300 {
				return "", fmt.Errorf("registry manifest HTTP %d", gresp.StatusCode)
			}
			digest = gresp.Header.Get("Docker-Content-Digest")
			if digest == "" {
				return "", fmt.Errorf("registry missing digest")
			}
			return digest, nil
		}
		if status < 200 || status >= 300 {
			return "", fmt.Errorf("registry manifest HTTP %d", status)
		}
		return digest, nil
	}
	digest, err := tryScheme("https")
	if err != nil && (strings.HasPrefix(registry, "localhost") || strings.HasPrefix(registry, "127.0.0.1") || strings.Contains(err.Error(), "HTTP response to HTTPS client")) {
		if d2, err2 := tryScheme("http"); err2 == nil {
			return d2, nil
		}
	}
	return digest, err
}

func digestFromRepoDigest(s string) string {
	if i := strings.LastIndex(s, "@"); i >= 0 {
		return s[i+1:]
	}
	return ""
}

// resolveTelegramChatID prefers the configured Chat ID, but recovers from the
// common misconfiguration where users paste the bot's own numeric ID into the
// Chat ID field. DockTer's async test reports success in that case without
// delivering anything; DockWer falls back to the configured admin user_id so
// the test and notifications actually reach the user.
func resolveTelegramChatID(botToken, chatID, userID string) string {
	botID := strings.SplitN(strings.TrimSpace(botToken), ":", 2)[0]
	chatID = strings.TrimSpace(chatID)
	if chatID != "" && (botID == "" || chatID != botID) {
		return chatID
	}
	for _, part := range strings.FieldsFunc(userID, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		id := strings.TrimSpace(part)
		if id != "" && id != botID {
			return id
		}
	}
	return chatID
}

// checkImageUpdates compares local image repo digests with the registry
// manifest digest reported by `docker manifest inspect --verbose`.
var imageUpdateCheckMu sync.Mutex

func parseSkipContainers(v any) map[string]bool {
	out := map[string]bool{}
	switch raw := v.(type) {
	case string:
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' || r == ';' }) {
			if name := strings.TrimPrefix(strings.TrimSpace(part), "/"); name != "" {
				out[name] = true
			}
		}
	case []any:
		for _, item := range raw {
			if name := strings.TrimPrefix(strings.TrimSpace(stringValue(item)), "/"); name != "" {
				out[name] = true
			}
		}
	case []string:
		for _, item := range raw {
			if name := strings.TrimPrefix(strings.TrimSpace(item), "/"); name != "" {
				out[name] = true
			}
		}
	}
	return out
}

func (a *App) checkImageUpdates(ctx context.Context) {
	imageUpdateCheckMu.Lock()
	defer imageUpdateCheckMu.Unlock()
	rawList, err := a.docker.ListContainersRaw(ctx, true)
	if err != nil {
		return
	}
	a.mu.RLock()
	upgrades := map[string]bool{}
	for k, v := range a.state.ImageUpgrades {
		upgrades[k] = v
	}
	skipSet := parseSkipContainers(mapValue(a.state.Settings["docker_settings"])["skip_update_check_containers"])
	a.mu.RUnlock()
	refs := map[string]bool{}
	for _, c := range rawList {
		if c.Image != "" && !skipSet[rawContainerName(c)] {
			refs[c.Image] = true
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for ref := range refs {
		ref := ref
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			var local map[string]any
			if err := a.docker.do(cctx, "GET", "/images/"+urlPathEscape(ref)+"/json", nil, &local); err != nil {
				return
			}
			remoteDigest, rerr := a.registryManifestDigest(cctx, ref)
			if rerr != nil {
				return
			}
			if remoteDigest == "" {
				return
			}
			localMatch := false
			for _, d := range stringSlice(local["RepoDigests"]) {
				if digestFromRepoDigest(d) == remoteDigest {
					localMatch = true
					break
				}
			}
			mu.Lock()
			upgrades[ref] = !localMatch
			mu.Unlock()
		}()
	}
	wg.Wait()
	a.mu.Lock()
	a.state.ImageUpgrades = upgrades
	for i := range a.state.Containers {
		if skipSet[a.state.Containers[i].Name] {
			a.state.Containers[i].HasUpdate = false
			continue
		}
		if v, ok := upgrades[a.state.Containers[i].Image]; ok {
			a.state.Containers[i].HasUpdate = v
		}
	}
	_ = a.saveLocked()
	a.mu.Unlock()
}

func (a *App) startImageUpdateLoop() {
	go func() {
		time.Sleep(20 * time.Second)
		a.checkImageUpdates(context.Background())
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		lastCronExpr := ""
		var spec *cronSpec
		var specErr error
		lastMinuteKey := ""
		lastRun := time.Now()
		for now := range ticker.C {
			a.mu.RLock()
			expr := strings.TrimSpace(stringValue(mapValue(a.state.Settings["docker_settings"])["update_check_cron"]))
			a.mu.RUnlock()
			if expr != "" {
				if expr != lastCronExpr {
					lastCronExpr = expr
					spec, specErr = parseCron(expr)
					if specErr != nil {
						a.log("WARN", "镜像更新检查 Cron 无效，将回退到每小时检查: "+specErr.Error())
					}
				}
				if specErr == nil && spec != nil {
					minuteKey := now.Format("2006-01-02 15:04")
					if spec.matches(now) && minuteKey != lastMinuteKey {
						lastMinuteKey = minuteKey
						lastRun = now
						a.checkImageUpdates(context.Background())
					}
					continue
				}
			}
			if now.Sub(lastRun) >= time.Hour {
				lastRun = now
				a.checkImageUpdates(context.Background())
			}
		}
	}()
}

func (a *App) sendWeChat(ctx context.Context, cfg map[string]any, text string) error {
	corpID := strings.TrimSpace(stringValue(cfg["corpid"]))
	secret := strings.TrimSpace(stringValue(cfg["appsecret"]))
	agentID := stringValue(cfg["appid"])
	userID := firstNonEmpty(stringValue(cfg["user_id"]), "@all")
	base := strings.TrimRight(firstNonEmpty(stringValue(cfg["proxy_url"]), "https://qyapi.weixin.qq.com"), "/")
	if corpID == "" || secret == "" || agentID == "" {
		return fmt.Errorf("请先填写企业微信 corpid、appsecret 与 appid")
	}
	token := stringValue(cfg["access_token"])
	getToken := func() error {
		u := fmt.Sprintf("%s/cgi-bin/gettoken?corpid=%s&corpsecret=%s", base, url.QueryEscape(corpID), url.QueryEscape(secret))
		req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
		resp, err := a.httpClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		var j map[string]any
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&j)
		if int(numberValue(j["errcode"])) != 0 {
			return fmt.Errorf("企业微信获取 token 失败: %s", firstNonEmpty(stringValue(j["errmsg"]), fmt.Sprintf("errcode %v", j["errcode"])))
		}
		token = stringValue(j["access_token"])
		if token == "" {
			return fmt.Errorf("企业微信未返回 access_token")
		}
		a.mu.Lock()
		nc := mapValue(a.state.Settings["notify_config"])
		if nc != nil {
			if wc := mapValue(nc["wechat"]); wc != nil {
				wc["access_token"] = token
			}
		}
		_ = a.saveLocked()
		a.mu.Unlock()
		return nil
	}
	send := func() (int, string, error) {
		body, _ := json.Marshal(map[string]any{
			"touser": userID, "msgtype": "text", "agentid": numberValue(agentID),
			"text": map[string]any{"content": text},
		})
		u := fmt.Sprintf("%s/cgi-bin/message/send?access_token=%s", base, url.QueryEscape(token))
		req, _ := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := a.httpClient.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		var j map[string]any
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&j)
		return int(numberValue(j["errcode"])), stringValue(j["errmsg"]), nil
	}
	if token == "" {
		if err := getToken(); err != nil {
			return err
		}
	}
	code, msg, err := send()
	if err != nil {
		return err
	}
	if code == 40014 || code == 42001 {
		if err := getToken(); err != nil {
			return err
		}
		code, msg, err = send()
		if err != nil {
			return err
		}
	}
	if code != 0 {
		return fmt.Errorf("企业微信发送失败: %s (%d)", msg, code)
	}
	return nil
}

func (a *App) notifyTelegram(text string) {
	token, chatID, userID, enabled := a.telegramConfig()
	if !enabled || token == "" {
		return
	}
	chat := resolveTelegramChatID(token, chatID, userID)
	if chat == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.sendTelegram(ctx, token, chat, text); err != nil {
		a.log("WARN", "Telegram 通知发送失败: "+err.Error())
	} else {
		a.log("INFO", "Telegram 通知已发送")
	}
}

func (a *App) clearContainerUpdateFlag(name, newID, imageRef string) {
	a.mu.Lock()
	if a.state.ImageUpgrades == nil {
		a.state.ImageUpgrades = map[string]bool{}
	}
	if imageRef != "" {
		a.state.ImageUpgrades[imageRef] = false
	}
	for i := range a.state.Containers {
		c := &a.state.Containers[i]
		if c.Name == name || (newID != "" && c.ID == newID) || (imageRef != "" && c.Image == imageRef) {
			c.HasUpdate = false
		}
	}
	delete(a.state.UpdateNotified, name)
	_ = a.saveLocked()
	a.mu.Unlock()
}
