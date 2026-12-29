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
func (a *App) checkImageUpdates(ctx context.Context) {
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
			code, out, _ := a.runCLI(cctx, "docker", "manifest", "inspect", "--verbose", ref)
			if code != 0 {
				return
			}
			remoteDigest := ""
			var parsed any
			if json.Unmarshal([]byte(out), &parsed) == nil {
				var pick func(any) string
				pick = func(v any) string {
					switch x := v.(type) {
					case map[string]any:
						if d := mapValue(x["Descriptor"]); d != nil {
							if s := stringValue(d["digest"]); s != "" {
								return s
							}
						}
						if s := stringValue(x["digest"]); strings.HasPrefix(s, "sha256:") {
							return s
						}
					case []any:
						for _, item := range x {
							if s := pick(item); s != "" {
								return s
							}
						}
					}
					return ""
				}
				remoteDigest = pick(parsed)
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
