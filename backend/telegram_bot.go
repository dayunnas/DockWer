package main

import (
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

func (a *App) telegramConfig() (token, chatID, userID string, enabled bool) {
	a.mu.RLock()
	tg := mapValue(mapValue(a.state.Settings["notify_config"])["telegram"])
	a.mu.RUnlock()
	if tg == nil {
		return "", "", "", false
	}
	return stringValue(tg["bot_token"]), stringValue(tg["chat_id"]), stringValue(tg["user_id"]), boolValue(tg["switch"], false)
}

func (a *App) startTelegramBotLoop() {
	go func() {
		var offset int64
		for {
			token, _, userID, enabled := a.telegramConfig()
			if token == "" || !enabled {
				time.Sleep(5 * time.Second)
				continue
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
				if !telegramAllowed(userID, strconv.FormatInt(upd.Message.From.ID, 10)) {
					continue
				}
				reply := a.handleTelegramCommand(upd.Message.Text)
				if reply != "" {
					chat := strconv.FormatInt(upd.Message.Chat.ID, 10)
					rctx, rcancel := context.WithTimeout(context.Background(), 20*time.Second)
					_ = a.sendTelegram(rctx, token, chat, reply)
					rcancel()
				}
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

const telegramHelp = `DockWer Telegram Bot 命令：
/list 或 /ps — 查看全部容器状态
/status [容器名] — 查看系统或指定容器状态
/logs 容器名 [行数] — 查看容器最近日志
/start 容器名 — 启动容器
/stop 容器名 — 停止容器
/restart 容器名 — 重启容器
/update 容器名 — 拉取最新镜像并更新容器
/help — 显示本帮助`

func (a *App) handleTelegramCommand(text string) string {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return ""
	}
	cmd := strings.ToLower(strings.SplitN(fields[0], "@", 2)[0])
	arg := ""
	if len(fields) > 1 {
		arg = fields[1]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	switch cmd {
	case "/help":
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
			return "用法：/logs 容器名 [行数]"
		}
		tail := "50"
		if len(fields) > 2 {
			if n, err := strconv.Atoi(fields[2]); err == nil && n > 0 && n <= 300 {
				tail = strconv.Itoa(n)
			}
		}
		code, out, _ := a.runCLI(ctx, "docker", "logs", "--tail", tail, arg)
		if code != 0 && strings.TrimSpace(out) == "" {
			return "获取日志失败: " + arg
		}
		if len(out) > 3600 {
			out = out[len(out)-3600:]
		}
		if strings.TrimSpace(out) == "" {
			return "容器 " + arg + " 暂无日志。"
		}
		return "容器 " + arg + " 最近日志:\n" + strings.TrimSpace(out)
	case "/start", "/stop", "/restart":
		if cmd == "/start" && arg == "" {
			return telegramHelp
		}
		if arg == "" {
			return "用法：" + cmd + " 容器名"
		}
		return a.telegramContainerAction(ctx, strings.TrimPrefix(cmd, "/"), arg)
	case "/update":
		if arg == "" {
			return "用法：/update 容器名"
		}
		task, err := a.startContainerUpdateTask(ctx, arg, map[string]any{"pull_image": true, "remove_old": true})
		if err != nil {
			return "提交更新失败: " + err.Error()
		}
		return fmt.Sprintf("已提交容器 %s 的更新任务（任务 ID: %s），开始/完成时会发送通知。", arg, task.ID)
	default:
		return "未知命令。\n\n" + telegramHelp
	}
}

func (a *App) telegramContainerAction(ctx context.Context, action, name string) string {
	if err := a.docker.ContainerAction(ctx, name, action); err != nil {
		return fmt.Sprintf("容器 %s %s 失败: %s", name, action, err.Error())
	}
	_, _ = a.syncContainers(ctx)
	verb := map[string]string{"start": "启动", "stop": "停止", "restart": "重启"}[action]
	return fmt.Sprintf("容器 %s 已%s。", name, firstNonEmpty(verb, action))
}
