package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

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
	manifestURL := fmt.Sprintf("https://%s/v2/%s/manifests/%s", registry, repo, url.PathEscape(tag))
	accept := "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json"
	doHead := func(token string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", manifestURL, nil)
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
	resp, err := doHead("")
	if err != nil {
		return "", err
	}
	if resp.StatusCode == 401 {
		www := resp.Header.Get("WWW-Authenticate")
		_ = resp.Body.Close()
		if !strings.HasPrefix(strings.ToLower(www), "bearer ") {
			return "", fmt.Errorf("registry auth unsupported")
		}
		params := map[string]string{}
		for _, part := range strings.Split(www[len("Bearer "):], ",") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) == 2 {
				params[kv[0]] = strings.Trim(kv[1], `"`)
			}
		}
		realm := params["realm"]
		if realm == "" {
			return "", fmt.Errorf("registry auth missing realm")
		}
		tu, _ := url.Parse(realm)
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
		treq, _ := http.NewRequestWithContext(ctx, "GET", tu.String(), nil)
		tresp, err := a.httpClient.Do(treq)
		if err != nil {
			return "", err
		}
		var tj map[string]any
		_ = json.NewDecoder(io.LimitReader(tresp.Body, 1<<20)).Decode(&tj)
		_ = tresp.Body.Close()
		token := firstNonEmpty(stringValue(tj["token"]), stringValue(tj["access_token"]))
		if token == "" {
			return "", fmt.Errorf("registry token empty")
		}
		resp, err = doHead(token)
		if err != nil {
			return "", err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("registry manifest HTTP %d", resp.StatusCode)
	}
	digest := resp.Header.Get("Docker-Content-Digest")
	if digest == "" {
		return "", fmt.Errorf("registry missing digest")
	}
	return digest, nil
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

func (a *App) checkImageUpdates(ctx context.Context) {
	imageUpdateCheckMu.Lock()
	defer imageUpdateCheckMu.Unlock()
	rawList, err := a.docker.ListContainersRaw(ctx, true)
	if err != nil {
		return
	}
	refs := map[string]bool{}
	for _, c := range rawList {
		if c.Image != "" {
			refs[c.Image] = true
		}
	}
	a.mu.RLock()
	base := a.state.ImageUpgrades
	a.mu.RUnlock()
	upgrades := map[string]bool{}
	for k, v := range base {
		upgrades[k] = v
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
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			a.checkImageUpdates(context.Background())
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
		if wc := mapValue(nc["wechat"]); wc != nil {
			wc["access_token"] = token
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
	a.mu.RLock()
	tg := mapValue(mapValue(a.state.Settings["notify_config"])["telegram"])
	a.mu.RUnlock()
	if tg == nil || !boolValue(tg["switch"], false) {
		return
	}
	token := stringValue(tg["bot_token"])
	if token == "" {
		return
	}
	chat := resolveTelegramChatID(token, stringValue(tg["chat_id"]), stringValue(tg["user_id"]))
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
