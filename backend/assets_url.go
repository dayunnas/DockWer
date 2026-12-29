package main

import (
	"encoding/base64"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func (a *App) fetchBytes(rawURL string, max int64) ([]byte, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, "", fmt.Errorf("仅支持 http:// 或 https:// 链接")
	}
	req, _ := http.NewRequest("GET", rawURL, nil)
	req.Header.Set("User-Agent", "DockWer/1.2 Asset Fetcher")
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("下载失败: HTTP %d", resp.StatusCode)
	}
	buf, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(buf)) > max {
		return nil, "", fmt.Errorf("文件过大")
	}
	return buf, resp.Header.Get("Content-Type"), nil
}

func (a *App) saveIconBytes(data []byte, rawURL, baseHint, contentType string) (string, error) {
	u, _ := url.Parse(rawURL)
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(firstNonEmpty(baseHint, filepath.Base(u.Path))), "."))
	if ext == "" || !iconExts[ext] {
		ext = strings.TrimPrefix(fileExtFromCT(contentType), ".")
	}
	if ext == "" || ext == "jpeg" {
		ext = "png"
	}
	if !iconExts[ext] {
		ext = "png"
	}
	base := safeAssetBase(firstNonEmpty(baseHint, filepath.Base(u.Path)), "icon")
	name := base + "." + ext
	if _, err := os.Stat(filepath.Join(a.iconsDir, name)); err == nil {
		name = base + "-" + randomHex(2) + "." + ext
	}
	if err := os.WriteFile(filepath.Join(a.iconsDir, name), data, 0o644); err != nil {
		return "", err
	}
	return name, nil
}

func (a *App) handleIconFromURL(mode string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		rawURL := strings.TrimSpace(stringValue(b["url"]))
		data, ct, err := a.fetchBytes(rawURL, 12<<20)
		if err != nil {
			writeFail(w, 400, err.Error())
			return
		}
		name, err := a.saveIconBytes(data, rawURL, stringValue(b["filename"]), ct)
		if err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		writeOK(w, map[string]any{"filename": name}, "图标上传成功")
	}
}

func (a *App) handleFetchIconsFromPage(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(stringValue(readBodyMap(r)["url"]))
	data, ct, err := a.fetchBytes(rawURL, 2<<20)
	if err != nil {
		writeFail(w, 400, "请输入有效的 http/https 地址")
		return
	}
	lowerCT := strings.ToLower(ct)
	if strings.HasPrefix(lowerCT, "image/") {
		u, _ := url.Parse(rawURL)
		name := filepath.Base(u.Path)
		if name == "" || name == "." || name == "/" {
			name = "favicon"
		}
		writeOK(w, map[string]any{"icons": []map[string]any{{
			"url": rawURL, "name": name, "type": strings.Split(lowerCT, ";")[0],
			"data": "data:" + strings.Split(lowerCT, ";")[0] + ";base64," + base64.StdEncoding.EncodeToString(data),
		}}}, "获取成功")
		return
	}
	text := html.UnescapeString(string(data))
	linkRe := regexp.MustCompile(`(?is)<link\b[^>]*>`)
	relRe := regexp.MustCompile(`(?i)rel\s*=\s*["'][^"']*(?:icon|apple-touch-icon)[^"']*["']`)
	hrefRe := regexp.MustCompile(`(?i)href\s*=\s*["']([^"']+)["']`)
	icons := []map[string]any{}
	seen := map[string]bool{}
	base, _ := url.Parse(rawURL)
	for _, tag := range linkRe.FindAllString(text, -1) {
		if !relRe.MatchString(tag) {
			continue
		}
		m := hrefRe.FindStringSubmatch(tag)
		if len(m) < 2 {
			continue
		}
		u, err := base.Parse(m[1])
		if err != nil || seen[u.String()] {
			continue
		}
		seen[u.String()] = true
		name := filepath.Base(u.Path)
		if name == "" || name == "." || name == "/" {
			name = "favicon.ico"
		}
		icons = append(icons, map[string]any{"url": u.String(), "name": name, "type": "image/*", "data": ""})
		if len(icons) >= 8 {
			break
		}
	}
	if len(icons) == 0 {
		u, _ := base.Parse("/favicon.ico")
		icons = append(icons, map[string]any{"url": u.String(), "name": "favicon.ico", "type": "image/x-icon", "data": ""})
	}
	writeOK(w, map[string]any{"icons": icons}, "获取成功")
}

func normalizeIconKey(v string) string {
	v = strings.ToLower(strings.TrimSuffix(filepath.Base(v), filepath.Ext(filepath.Base(v))))
	var b strings.Builder
	for _, r := range v {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (a *App) handleIconMatch(w http.ResponseWriter, r *http.Request) {
	var raw any
	_ = readJSON(r, &raw)
	names := []string{}
	if arr, ok := raw.([]any); ok {
		for _, v := range arr {
			names = append(names, stringValue(v))
		}
	} else if m, ok := raw.(map[string]any); ok {
		names = stringSlice(m["names"])
	}
	icons := listAssetFiles(a.iconsDir, iconExts, false)
	type entry struct {
		name, key, display string
	}
	list := make([]entry, 0, len(icons))
	for _, ic := range icons {
		n := stringValue(ic["name"])
		list = append(list, entry{name: n, key: normalizeIconKey(n), display: firstNonEmpty(stringValue(ic["display_name"]), n)})
	}
	matches := []map[string]any{}
	for _, name := range names {
		key := normalizeIconKey(name)
		best, bestScore, bestType := -1, 0, "auto"
		for i, ic := range list {
			score, typ := 0, "similarity"
			if key == ic.key && key != "" {
				score, typ = 100, "exact"
			} else if key != "" && ic.key != "" && (strings.Contains(key, ic.key) || strings.Contains(ic.key, key)) {
				shorter := len(key)
				longer := len(ic.key)
				if len(ic.key) < shorter {
					shorter = len(ic.key)
				}
				if len(key) > longer {
					longer = len(key)
				}
				score, typ = 60+(shorter*25)/longer, "similarity"
			}
			if score > bestScore {
				best, bestScore, bestType = i, score, typ
			}
		}
		if best >= 0 && bestScore >= 60 {
			ic := list[best]
			matches = append(matches, map[string]any{
				"container_name": name, "name": name, "match_type": bestType,
				"matched_icon": map[string]any{"name": ic.name, "display_name": ic.display, "url": ""},
			})
		} else {
			matches = append(matches, map[string]any{"container_name": name, "name": name, "match_type": "none", "matched_icon": nil})
		}
	}
	writeOK(w, map[string]any{"matches": matches}, "匹配完成")
}

func (a *App) handleBackgroundsFromURLs(w http.ResponseWriter, r *http.Request) {
	b := readBodyMap(r)
	urls := stringSlice(b["urls"])
	downloaded, failed := []map[string]any{}, []map[string]any{}
	for _, raw := range urls {
		data, ct, err := a.fetchBytes(raw, 60<<20)
		if err != nil {
			failed = append(failed, map[string]any{"url": raw, "error": err.Error()})
			continue
		}
		u, _ := url.Parse(raw)
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(u.Path), "."))
		if !bgExts[ext] {
			ext = strings.TrimPrefix(fileExtFromCT(ct), ".")
		}
		if !bgExts[ext] || ext == "" {
			ext = "jpg"
		}
		base := safeAssetBase(filepath.Base(u.Path), fmt.Sprintf("remote-%d", len(downloaded)+1))
		name := base + "." + ext
		if _, err := os.Stat(filepath.Join(a.backgroundsDir, name)); err == nil {
			name = base + "-" + randomHex(2) + "." + ext
		}
		if err := os.WriteFile(filepath.Join(a.backgroundsDir, name), data, 0o644); err != nil {
			failed = append(failed, map[string]any{"url": raw, "error": err.Error()})
			continue
		}
		downloaded = append(downloaded, map[string]any{"url": raw, "name": strings.TrimSuffix(name, filepath.Ext(name))})
	}
	writeOK(w, map[string]any{"downloaded": downloaded, "failed": failed}, "下载完成")
}
