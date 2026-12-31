package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type telegramCommandMenu []map[string]string

var dockwerBotCommands = telegramCommandMenu{
	{"command": "dockwer", "description": "Docker管理"},
	{"command": "lets_update", "description": "Let's Update（更新所有有更新的容器）"},
	{"command": "check_update_all", "description": "检查所有容器更新"},
	{"command": "search", "description": "搜索容器日志"},
	{"command": "get_userid", "description": "获取当前用户ID"},
	{"command": "get_version", "description": "获取当前版本"},
	{"command": "logs", "description": "获取最新的50行日志"},
	{"command": "restart", "description": "重启 DockWer"},
}

func (a *App) telegramConfig() (token, chatID, userID string, enabled bool) {
	a.mu.RLock()
	tg := mapValue(mapValue(a.state.Settings["notify_config"])["telegram"])
	a.mu.RUnlock()
	if tg == nil {
		return "", "", "", false
	}
	return stringValue(tg["bot_token"]), stringValue(tg["chat_id"]), stringValue(tg["user_id"]), boolValue(tg["switch"], false)
}

func (a *App) telegramBotAPI(ctx context.Context, token, method string, payload map[string]any) (json.RawMessage, error) {
	u := "https://api.telegram.org/bot" + url.PathEscape(token) + "/" + method
	var reader io.Reader = http.NoBody
	if payload != nil {
		body, _ := json.Marshal(payload)
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", u, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var j struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	_ = json.Unmarshal(raw, &j)
	if resp.StatusCode >= 400 || !j.OK {
		return nil, fmt.Errorf("%s HTTP %d: %s", method, resp.StatusCode, firstNonEmpty(j.Description, strings.TrimSpace(string(raw))))
	}
	return j.Result, nil
}

func (a *App) registerTelegramCommands(ctx context.Context, token, chatID string) error {
	// Remove any per-chat/private/group command scopes left by the old DockTer
	// bot, then publish the DockWer menu at the default and Chinese scopes.
	scopes := []map[string]any{
		{"type": "all_private_chats"},
		{"type": "all_group_chats"},
	}
	if strings.TrimSpace(chatID) != "" {
		scopes = append(scopes, map[string]any{"type": "chat", "chat_id": strings.TrimSpace(chatID)})
	}
	for _, scope := range scopes {
		_, _ = a.telegramBotAPI(ctx, token, "deleteMyCommands", map[string]any{"scope": scope})
	}
	if _, err := a.telegramBotAPI(ctx, token, "setMyCommands", map[string]any{"commands": dockwerBotCommands}); err != nil {
		return err
	}
	if _, err := a.telegramBotAPI(ctx, token, "setMyCommands", map[string]any{"commands": dockwerBotCommands, "language_code": "zh"}); err != nil {
		return err
	}
	if _, err := a.telegramBotAPI(ctx, token, "setChatMenuButton", map[string]any{"menu_button": map[string]any{"type": "commands"}}); err != nil {
		return err
	}
	return nil
}

func (a *App) startTelegramBotLoop() {
	// Remote Agent nodes inherit the main DockWer Telegram config for sending
	// notifications, but must not poll getUpdates with the same bot token.
	// Telegram allows only one getUpdates consumer per bot; a second poller on
	// the remote node would steal commands and fail because the remote node has
	// neither the local containers nor the container alias mapping.
	if a.nodeOnlyMode() {
		a.log("INFO", "远程节点模式：已禁用 Telegram 命令轮询（通知发送保持可用）")
		return
	}
	go func() {
		var offset int64
		registeredToken := ""
		for {
			token, chatID, userID, enabled := a.telegramConfig()
			if token == "" || !enabled {
				registeredToken = ""
				time.Sleep(5 * time.Second)
				continue
			}
			if registeredToken != token {
				rctx, rcancel := context.WithTimeout(context.Background(), 15*time.Second)
				err := a.registerTelegramCommands(rctx, token, chatID)
				rcancel()
				if err != nil {
					a.log("WARN", "Telegram Bot 菜单注册失败: "+err.Error())
					time.Sleep(5 * time.Second)
					continue
				}
				registeredToken = token
				a.log("INFO", "Telegram Bot 命令菜单已注册")
			}
			u := fmt.Sprintf("https://api.telegram.org/bot%s/getUpdates?timeout=25&offset=%d", url.PathEscape(token), offset)
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
			resp, err := a.httpClient.Do(req)
			if err != nil {
				cancel()
				time.Sleep(3 * time.Second)
				continue
			}
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			_ = resp.Body.Close()
			cancel()
			if resp.StatusCode >= 400 {
				time.Sleep(5 * time.Second)
				continue
			}
			var result struct {
				OK     bool `json:"ok"`
				Result []struct {
					UpdateID int64 `json:"update_id"`
					Message  *struct {
						Text string `json:"text"`
						Chat struct {
							ID int64 `json:"id"`
						} `json:"chat"`
						From struct {
							ID    int64 `json:"id"`
							IsBot bool  `json:"is_bot"`
						} `json:"from"`
					} `json:"message"`
				} `json:"result"`
			}
			if json.Unmarshal(raw, &result) != nil || !result.OK {
				time.Sleep(5 * time.Second)
				continue
			}
			for _, upd := range result.Result {
				if upd.UpdateID >= offset {
					offset = upd.UpdateID + 1
				}
				if upd.Message == nil || upd.Message.From.IsBot || strings.TrimSpace(upd.Message.Text) == "" {
					continue
				}
				fromID := strconv.FormatInt(upd.Message.From.ID, 10)
				if !telegramAllowed(userID, fromID) {
					continue
				}
				msgText := upd.Message.Text
				msgFromID := upd.Message.From.ID
				msgChatID := upd.Message.Chat.ID
				msgToken := token
				go func() {
					reply := a.handleTelegramCommand(msgText, msgFromID, msgChatID)
					if reply != "" {
						chat := strconv.FormatInt(msgChatID, 10)
						rctx, rcancel := context.WithTimeout(context.Background(), 25*time.Second)
						defer rcancel()
						if err := a.sendTelegram(rctx, msgToken, chat, reply); err != nil {
							a.log("WARN", "Telegram 回复发送失败: "+err.Error())
						}
					}
				}()
			}
		}
	}()
}

func telegramAllowed(whitelist, fromID string) bool {
	whitelist = strings.TrimSpace(whitelist)
	if whitelist == "" {
		return true
	}
	for _, part := range strings.FieldsFunc(whitelist, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		if strings.TrimSpace(part) == fromID {
			return true
		}
	}
	return false
}

const telegramHelp = `🤖 DockWer Docker 管理助手

📦 容器操作：
• 启动 <容器名> - 启动容器
• 停止 <容器名> - 停止容器
• 重启 <容器名> - 重启容器
• 更新 <容器名> - 拉取最新镜像并更新容器

🔍 日志搜索：
• 搜索 <容器名> <过滤词> - 搜索容器日志
• <容器名>日志 <搜索词> - 搜索容器日志（简化格式）
• 示例：搜索 dt 验证 或 dt 日志 xxx

📋 快捷命令：
/list - 查看容器列表
/status [容器名] - 查看系统或容器状态
/logs [容器名] [行数] - 查看最近日志
/search <容器名> [过滤词] - 搜索容器日志
/check_update_all - 检查所有容器更新
/update <容器名> - 更新指定容器
/lets_update - 更新所有有更新的容器
/get_userid - 获取当前用户 ID
/get_version - 获取当前版本
/restart - 重启 DockWer
/help 或 /dockwer - 显示本帮助

💡 示例：
启动 napcat
停止 napcat
重启 napcat
搜索 napcat error
napcat日志 error`

func (a *App) handleTelegramCommand(text string, fromID, chatID int64) string {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Backward-compatible natural-language commands. The container name may be
	// attached directly ("启动sonovel") or separated by whitespace.
	if !strings.HasPrefix(raw, "/") {
		for _, item := range []struct{ word, action string }{
			{"启动", "start"}, {"停止", "stop"}, {"重启", "restart"}, {"更新", "update"},
		} {
			if strings.HasPrefix(raw, item.word) {
				name := strings.TrimSpace(strings.TrimPrefix(raw, item.word))
				if name == "" {
					return "用法：" + item.word + " <容器名>"
				}
				if item.action == "update" {
					return a.telegramSubmitUpdate(ctx, name)
				}
				return a.telegramContainerAction(ctx, item.action, name)
			}
		}
		for _, word := range []string{"搜索", "查找"} {
			if strings.HasPrefix(raw, word) {
				parts := strings.Fields(strings.TrimSpace(strings.TrimPrefix(raw, word)))
				if len(parts) == 0 {
					return "用法：搜索 <容器名> <过滤词>"
				}
				return a.telegramSearchLogs(ctx, parts[0], strings.Join(parts[1:], " "))
			}
		}
		parts := strings.Fields(raw)
		if len(parts) >= 2 && parts[1] == "日志" {
			return a.telegramSearchLogs(ctx, parts[0], strings.Join(parts[2:], " "))
		}
		if len(parts) >= 1 && strings.HasSuffix(parts[0], "日志") && len([]rune(parts[0])) > 2 {
			name := strings.TrimSuffix(parts[0], "日志")
			return a.telegramSearchLogs(ctx, name, strings.Join(parts[1:], " "))
		}
	}

	fields := strings.Fields(raw)
	cmd := strings.ToLower(strings.SplitN(fields[0], "@", 2)[0])
	arg := ""
	if len(fields) > 1 {
		arg = fields[1]
	}
	switch cmd {
	case "/help", "/dockwer", "/dockter", "/start":
		if cmd == "/start" && arg != "" {
			return a.telegramContainerAction(ctx, "start", arg)
		}
		return telegramHelp
	case "/list", "/ps", "/containers":
		cards, err := a.listContainers(ctx, true)
		if err != nil {
			return "获取容器列表失败: " + err.Error()
		}
		if len(cards) == 0 {
			return "当前没有容器。"
		}
		var b strings.Builder
		b.WriteString(fmt.Sprintf("容器列表（%d 个）:\n", len(cards)))
		for i, c := range cards {
			if i >= 25 {
				b.WriteString("... 仅显示前 25 个\n")
				break
			}
			icon := "⚪"
			if c.Status == "running" {
				icon = "🟢"
			}
			b.WriteString(fmt.Sprintf("%s %s [%s] %.1f%% %.1fMB\n", icon, c.Name, c.Status, c.CPUPercent, float64(c.MemoryUsage)/(1024*1024)))
		}
		return strings.TrimSpace(b.String())
	case "/status", "/stats":
		if cmd == "/status" && arg != "" {
			arg = a.resolveContainerAlias(arg)
			_, _ = a.syncContainers(ctx)
			if card := a.findCard(arg); card != nil {
				return fmt.Sprintf("容器 %s\n状态: %s\n镜像: %s\nID: %s\nCPU: %.1f%%\n内存: %.1f MB\nCompose 项目: %s",
					card.Name, card.Status, card.Image, card.ID, card.CPUPercent, float64(card.MemoryUsage)/(1024*1024), firstNonEmpty(card.ComposeProject, "-"))
			}
			return "未找到容器: " + arg
		}
		s := a.systemStats()
		return fmt.Sprintf("DockWer 系统状态\nCPU: %.1f%%\n内存: %.1f%% (%.1f/%.1f GB)\n磁盘: %.1f%%\n系统: %s",
			numberValue(s["cpu_percent"]), numberValue(s["memory_percent"]),
			numberValue(s["memory_used"])/(1024*1024*1024), numberValue(s["memory_total"])/(1024*1024*1024),
			numberValue(s["disk_percent"]), stringValue(s["system_name"]))
	case "/logs":
		if arg == "" {
			return a.telegramLogs(ctx, a.selfContainer, 50)
		}
		if n, err := strconv.Atoi(arg); err == nil && len(fields) == 2 {
			return a.telegramLogs(ctx, a.selfContainer, clampLogLines(n))
		}
		lines := 50
		if len(fields) > 2 {
			if n, err := strconv.Atoi(fields[2]); err == nil {
				lines = clampLogLines(n)
			}
		}
		return a.telegramLogs(ctx, arg, lines)
	case "/search":
		if arg == "" {
			return "用法：/search <容器名> [过滤词]"
		}
		return a.telegramSearchLogs(ctx, arg, strings.Join(fields[2:], " "))
	case "/check_update_all":
		names, err := a.telegramUpdateCandidates(ctx)
		if err != nil {
			return "检查更新失败: " + err.Error()
		}
		return a.formatTelegramUpdateList(names)
	case "/lets_update":
		if arg != "" {
			return a.telegramSubmitUpdate(ctx, arg)
		}
		names, err := a.telegramUpdateCandidates(ctx)
		if err != nil {
			return "检查更新失败: " + err.Error()
		}
		var targets []string
		for _, n := range names {
			if !a.isSelfContainer(ctx, n) {
				targets = append(targets, n)
			}
		}
		if len(targets) == 0 {
			if len(names) > 0 {
				return "只有 DockWer 自身有更新，请通过飞牛 Compose 页面或终端更新 DockWer。"
			}
			return "✅ 检查完成，所有容器均为最新镜像。"
		}
		go a.telegramBulkUpdate(targets)
		return fmt.Sprintf("🚀 发现 %d 个可更新容器，开始依次更新：\n%s\n\n每个容器开始/完成时都会发送通知。", len(targets), strings.Join(targets, "\n"))
	case "/update":
		if arg == "" {
			return "用法：/update <容器名>"
		}
		return a.telegramSubmitUpdate(ctx, arg)
	case "/get_userid":
		return fmt.Sprintf("👤 你的 Telegram 用户 ID: %d\n💬 当前 Chat ID: %d\n\n可将用户 ID 填入 DockWer 通知设置中的“用户白名单”。", fromID, chatID)
	case "/get_version":
		return fmt.Sprintf("DockWer %s-go\n镜像: ghcr.io/dayunnas/dockwer:v%s", dockWerVersion, dockWerVersion)
	case "/restart":
		if arg == "" {
			return a.telegramContainerAction(ctx, "restart", a.selfContainer)
		}
		return a.telegramContainerAction(ctx, "restart", arg)
	case "/stop":
		if arg == "" {
			return "用法：/stop <容器名>"
		}
		return a.telegramContainerAction(ctx, "stop", arg)
	default:
		return "未知命令。\n\n" + telegramHelp
	}
}

func clampLogLines(n int) int {
	if n < 1 {
		return 1
	}
	if n > 300 {
		return 300
	}
	return n
}

func (a *App) telegramLogs(ctx context.Context, name string, lines int) string {
	if name == "" {
		name = a.selfContainer
	}
	name = a.resolveContainerAlias(name)
	code, out, err := a.runCLI(ctx, "docker", "logs", "--tail", strconv.Itoa(lines), name)
	if code != 0 {
		msg := strings.TrimSpace(out)
		if msg == "" && err != nil {
			msg = err.Error()
		}
		return fmt.Sprintf("获取容器 %s 日志失败: %s", name, firstNonEmpty(msg, "未知错误"))
	}
	out = strings.TrimRight(out, "\r\n")
	if strings.TrimSpace(out) == "" {
		return "容器 " + name + " 暂无日志。"
	}
	label := "容器 " + name + " 最近日志"
	if a.isSelfContainer(ctx, name) {
		label = "DockWer 最近日志"
	}
	out = trimTailRunes(out, 3600)
	return fmt.Sprintf("%s（最后 %d 行）:\n%s", label, lines, out)
}

func (a *App) telegramSearchLogs(ctx context.Context, name, query string) string {
	if strings.TrimSpace(name) == "" {
		return "用法：搜索 <容器名> <过滤词>"
	}
	name = a.resolveContainerAlias(name)
	query = strings.TrimSpace(query)
	if query == "" {
		return a.telegramLogs(ctx, name, 50)
	}
	code, out, err := a.runCLI(ctx, "docker", "logs", "--tail", "1000", name)
	if code != 0 {
		msg := strings.TrimSpace(out)
		if msg == "" && err != nil {
			msg = err.Error()
		}
		return fmt.Sprintf("获取容器 %s 日志失败: %s", name, firstNonEmpty(msg, "未知错误"))
	}
	needle := strings.ToLower(query)
	var matches []string
	for _, line := range strings.Split(strings.TrimRight(out, "\r\n"), "\n") {
		if strings.Contains(strings.ToLower(line), needle) {
			matches = append(matches, line)
		}
	}
	if len(matches) == 0 {
		return fmt.Sprintf("未在容器 %s 最近 1000 行日志中找到包含 “%s” 的内容。", name, query)
	}
	totalMatches := len(matches)
	const maxMatches = 30
	truncated := false
	if len(matches) > maxMatches {
		matches = matches[len(matches)-maxMatches:]
		truncated = true
	}
	body := trimTailRunes(strings.Join(matches, "\n"), 3400)
	head := fmt.Sprintf("🔍 容器 %s 日志搜索 “%s”：找到 %d 行", name, query, totalMatches)
	if truncated {
		head += "（仅显示最近 30 行）"
	}
	return head + "\n\n" + body
}

func trimTailRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[len(r)-max:])
}

func (a *App) telegramUpdateCandidates(ctx context.Context) ([]string, error) {
	a.checkImageUpdates(ctx)
	cards, err := a.listContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, c := range cards {
		if c.HasUpdate {
			names = append(names, c.Name)
		}
	}
	return names, nil
}

func (a *App) formatTelegramUpdateList(names []string) string {
	if len(names) == 0 {
		return "✅ 检查完成，所有容器均为最新镜像。"
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("🔍 检查完成，发现 %d 个容器有更新：\n", len(names)))
	for _, n := range names {
		b.WriteString("• " + n)
		if a.isSelfContainerIdentity(n, "", "") {
			b.WriteString("（DockWer 自身，请在 Compose 页面更新）")
		}
		b.WriteString("\n")
	}
	b.WriteString("\n发送 /update <容器名> 可更新指定容器，发送 /lets_update 可依次更新所有其他容器。")
	return b.String()
}

func (a *App) telegramBulkUpdate(names []string) {
	for _, name := range names {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		task, err := a.startContainerUpdateTask(ctx, name, map[string]any{"pull_image": true, "remove_old": true})
		if err != nil {
			a.notifyTelegram(fmt.Sprintf("❌ 提交容器更新失败: %s\n%s", name, err.Error()))
			cancel()
			continue
		}
		for {
			time.Sleep(2 * time.Second)
			pub, ok := a.tasks.Public(task.ID)
			if !ok {
				break
			}
			if done, _ := pub["is_done"].(bool); done {
				break
			}
		}
		cancel()
	}
}

func (a *App) telegramSubmitUpdate(ctx context.Context, name string) string {
	name = a.resolveContainerAlias(name)
	if a.isSelfContainer(ctx, name) {
		return "DockWer 自身更新请在飞牛 Compose 页面或终端中操作，避免更新中途失去连接。"
	}
	task, err := a.startContainerUpdateTask(ctx, name, map[string]any{"pull_image": true, "remove_old": true})
	if err != nil {
		return "提交更新失败: " + err.Error()
	}
	return fmt.Sprintf("已提交容器 %s 的更新任务（任务 ID: %s），开始/完成时会发送通知。", name, task.ID)
}

func (a *App) telegramContainerAction(ctx context.Context, action, name string) string {
	name = a.resolveContainerAlias(name)
	if a.isSelfContainer(ctx, name) {
		if action == "stop" || action == "kill" || action == "pause" {
			return "不能通过 Telegram 停止、暂停或终止 DockWer 自身。"
		}
		if action == "restart" {
			target := firstNonEmpty(name, a.selfContainer)
			go func() {
				time.Sleep(2 * time.Second)
				rctx, rcancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer rcancel()
				if err := a.docker.ContainerAction(rctx, target, "restart"); err != nil {
					a.notifyTelegram("❌ 重启 DockWer 失败: " + err.Error())
				}
			}()
			return "🔄 正在重启 DockWer，几秒后会自动恢复。"
		}
	}
	if err := a.docker.ContainerAction(ctx, name, action); err != nil {
		return fmt.Sprintf("容器 %s %s 失败: %s", name, action, err.Error())
	}
	_, _ = a.syncContainers(ctx)
	verb := map[string]string{"start": "启动", "stop": "停止", "restart": "重启"}[action]
	return fmt.Sprintf("容器 %s 已%s。", name, firstNonEmpty(verb, action))
}
