package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	scheduledNotifyMu sync.Mutex
	scheduledAutoMu   sync.Mutex
)

type cronSpec struct {
	minutes, hours, days, months, weekdays map[int]bool
	domAny, dowAny                         bool
}

func parseCronField(field string, min, max int, allowSeven bool) (map[int]bool, bool, error) {
	field = strings.TrimSpace(field)
	if field == "" {
		return nil, false, fmt.Errorf("empty cron field")
	}
	out := map[int]bool{}
	isAny := field == "*" || field == "?"
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, false, fmt.Errorf("empty cron list item")
		}
		step := 1
		hasSlash := false
		if i := strings.Index(part, "/"); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return nil, false, fmt.Errorf("invalid cron step %q", part[i+1:])
			}
			step = n
			part = part[:i]
			hasSlash = true
		}
		var start, end int
		if part == "*" || part == "?" {
			start, end = min, max
		} else if i := strings.Index(part, "-"); i >= 0 {
			a, err1 := strconv.Atoi(part[:i])
			b, err2 := strconv.Atoi(part[i+1:])
			if err1 != nil || err2 != nil {
				return nil, false, fmt.Errorf("invalid cron range %q", part)
			}
			start, end = a, b
		} else {
			v, err := strconv.Atoi(part)
			if err != nil {
				return nil, false, fmt.Errorf("invalid cron value %q", part)
			}
			start = v
			if hasSlash {
				end = max
			} else {
				end = v
			}
		}
		if start < min || end > max || start > end {
			return nil, false, fmt.Errorf("cron value out of range %q", part)
		}
		for v := start; v <= end; v += step {
			if allowSeven && v == 7 {
				out[0] = true
			} else {
				out[v] = true
			}
		}
	}
	return out, isAny, nil
}

func parseCron(expr string) (*cronSpec, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("Cron 需要 5 个字段（分 时 日 月 周）")
	}
	minutes, _, err := parseCronField(fields[0], 0, 59, false)
	if err != nil {
		return nil, fmt.Errorf("分钟字段: %w", err)
	}
	hours, _, err := parseCronField(fields[1], 0, 23, false)
	if err != nil {
		return nil, fmt.Errorf("小时字段: %w", err)
	}
	days, domAny, err := parseCronField(fields[2], 1, 31, false)
	if err != nil {
		return nil, fmt.Errorf("日期字段: %w", err)
	}
	months, _, err := parseCronField(fields[3], 1, 12, false)
	if err != nil {
		return nil, fmt.Errorf("月份字段: %w", err)
	}
	weekdays, dowAny, err := parseCronField(fields[4], 0, 7, true)
	if err != nil {
		return nil, fmt.Errorf("星期字段: %w", err)
	}
	return &cronSpec{minutes: minutes, hours: hours, days: days, months: months, weekdays: weekdays, domAny: domAny, dowAny: dowAny}, nil
}

func (c *cronSpec) matches(t time.Time) bool {
	if !c.minutes[t.Minute()] || !c.hours[t.Hour()] || !c.months[int(t.Month())] {
		return false
	}
	dayMatch := c.days[t.Day()]
	weekdayMatch := c.weekdays[int(t.Weekday())]
	if !c.domAny && !c.dowAny {
		return dayMatch || weekdayMatch
	}
	return dayMatch && weekdayMatch
}

func (a *App) startDockerBotScheduler() {
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		lastNotifyKey := ""
		lastAutoKey := ""
		lastNotifyExpr, lastAutoExpr := "", ""
		var notifySpec, autoSpec *cronSpec
		var notifyErr, autoErr error
		for now := range ticker.C {
			a.mu.RLock()
			db := mapValue(a.state.Settings["docker_bot_settings"])
			notifyEnabled := db != nil && boolValue(db["update_notification_enabled"], false)
			notifyExpr, autoExpr := "", ""
			if db != nil {
				notifyExpr = strings.TrimSpace(stringValue(db["update_notification_cron"]))
				autoExpr = strings.TrimSpace(stringValue(db["auto_update_cron"]))
			}
			a.mu.RUnlock()
			minuteKey := now.Format("2006-01-02 15:04")

			if notifyEnabled && notifyExpr != "" {
				if notifyExpr != lastNotifyExpr {
					lastNotifyExpr = notifyExpr
					notifySpec, notifyErr = parseCron(notifyExpr)
					if notifyErr != nil {
						a.log("WARN", "Docker Bot 更新通知 Cron 无效: "+notifyErr.Error())
					}
				}
				if notifyErr == nil && notifySpec != nil && notifySpec.matches(now) && minuteKey != lastNotifyKey {
					lastNotifyKey = minuteKey
					a.log("INFO", "Docker Bot 定时更新通知触发: "+notifyExpr)
					if scheduledNotifyMu.TryLock() {
						go func() {
							defer scheduledNotifyMu.Unlock()
							ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
							defer cancel()
							res := a.runUpdateNotification(ctx, true, false)
							if res.NotifyError != "" {
								a.log("WARN", "Docker Bot 定时更新通知: "+res.NotifyError)
							}
						}()
					}
				}
			}

			if autoExpr != "" {
				if autoExpr != lastAutoExpr {
					lastAutoExpr = autoExpr
					autoSpec, autoErr = parseCron(autoExpr)
					if autoErr != nil {
						a.log("WARN", "Docker Bot 自动更新 Cron 无效: "+autoErr.Error())
					}
				}
				if autoErr == nil && autoSpec != nil && autoSpec.matches(now) && minuteKey != lastAutoKey {
					lastAutoKey = minuteKey
					a.log("INFO", "Docker Bot 自动更新任务触发: "+autoExpr)
					if scheduledAutoMu.TryLock() {
						go func() {
							defer scheduledAutoMu.Unlock()
							ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
							defer cancel()
							a.runScheduledAutoUpdate(ctx)
						}()
					}
				}
			}
		}
	}()
}

func (a *App) autoUpdateCandidates(ctx context.Context) ([]ContainerCard, bool, int) {
	a.checkImageUpdates(ctx)
	_, _ = a.syncContainers(ctx)
	a.mu.RLock()
	db := mapValue(a.state.Settings["docker_bot_settings"])
	selected := map[string]bool{}
	autoNotify := true
	if db != nil {
		for _, n := range stringSlice(db["auto_update_containers"]) {
			if trimmed := strings.TrimSpace(n); trimmed != "" {
				selected[trimmed] = true
			}
		}
		autoNotify = boolValue(db["auto_update_notify"], true)
	}
	cards := make([]ContainerCard, len(a.state.Containers))
	copy(cards, a.state.Containers)
	a.mu.RUnlock()
	if len(selected) == 0 {
		return nil, autoNotify, 0
	}
	rawTargets := selectUpdateCards(cards, selected, true)
	targets := make([]ContainerCard, 0, len(rawTargets))
	for _, c := range rawTargets {
		if !a.isSelfCard(c) {
			targets = append(targets, c)
		}
	}
	return targets, autoNotify, len(selected)
}

func (a *App) runScheduledAutoUpdate(ctx context.Context) {
	targets, autoNotify, selectedCount := a.autoUpdateCandidates(ctx)
	if selectedCount == 0 {
		a.log("INFO", "Docker Bot 自动更新跳过: 未选择自动更新容器")
		return
	}
	if len(targets) == 0 {
		a.log("INFO", "Docker Bot 自动更新检查: 选中的容器没有可用更新")
		return
	}
	a.mu.RLock()
	db := mapValue(a.state.Settings["docker_bot_settings"])
	intervalSec := int(numberValue(db["auto_update_progress_interval"]))
	maxPolls := int(numberValue(db["auto_update_max_polling_count"]))
	progressReport := boolValue(db["auto_update_progress_report"], false)
	a.mu.RUnlock()
	if intervalSec <= 0 {
		intervalSec = 3
	}
	if maxPolls <= 0 {
		maxPolls = 20
	}
	names := make([]string, 0, len(targets))
	for _, c := range targets {
		names = append(names, c.Name)
	}
	a.log("INFO", "Docker Bot 自动更新开始: "+strings.Join(names, ", "))
	for _, name := range names {
		tctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		task, err := a.startContainerUpdateTask(tctx, name, map[string]any{
			"pull_image": true, "remove_old": true, "notify": autoNotify,
		})
		if err != nil {
			cancel()
			a.log("WARN", fmt.Sprintf("Docker Bot 自动更新提交失败 %s: %s", name, err.Error()))
			continue
		}
		for poll := 0; poll < maxPolls*5; poll++ {
			select {
			case <-ctx.Done():
				cancel()
				return
			case <-time.After(time.Duration(intervalSec) * time.Second):
			}
			pub, ok := a.tasks.Public(task.ID)
			if !ok {
				break
			}
			if progressReport && poll > 0 && poll%maxPolls == 0 {
				a.log("INFO", fmt.Sprintf("Docker Bot 自动更新进行中 %s (%v%%)", name, pub["progress"]))
			}
			if done, _ := pub["is_done"].(bool); done {
				if stringValue(pub["status"]) == "failed" {
					a.log("WARN", fmt.Sprintf("Docker Bot 自动更新失败 %s: %s", name, firstNonEmpty(stringValue(pub["error"]), stringValue(pub["message"]))))
				} else {
					a.log("INFO", "Docker Bot 自动更新完成: "+name)
				}
				break
			}
		}
		cancel()
	}
}

type updateNotificationResult struct {
	Checked     int
	Updates     int
	NewUpdates  int
	Sent        bool
	NotifyError string
}

func selectUpdateCards(cards []ContainerCard, selected map[string]bool, respectSelection bool) []ContainerCard {
	out := []ContainerCard{}
	for _, c := range cards {
		if !c.HasUpdate {
			continue
		}
		if respectSelection && !selected[c.Name] {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (a *App) runUpdateNotification(ctx context.Context, respectSelection, manual bool) updateNotificationResult {
	res := updateNotificationResult{}
	a.checkImageUpdates(ctx)
	_, _ = a.syncContainers(ctx)
	a.mu.RLock()
	cards := make([]ContainerCard, len(a.state.Containers))
	copy(cards, a.state.Containers)
	res.Checked = len(cards)
	db := mapValue(a.state.Settings["docker_bot_settings"])
	selected := map[string]bool{}
	if db != nil {
		for _, n := range stringSlice(db["update_notification_containers"]) {
			selected[strings.TrimSpace(n)] = true
		}
	}
	prevNotified := map[string]bool{}
	for k, v := range a.state.UpdateNotified {
		prevNotified[k] = v
	}
	nc := mapValue(a.state.Settings["notify_config"])
	tg := cloneMap(mapValue(nc["telegram"]))
	wc := cloneMap(mapValue(nc["wechat"]))
	a.mu.RUnlock()

	if respectSelection && len(selected) == 0 {
		a.log("INFO", "Docker Bot 定时更新通知跳过: 未选择通知容器")
		return res
	}
	targets := selectUpdateCards(cards, selected, respectSelection)
	res.Updates = len(targets)

	fresh := make([]ContainerCard, 0)
	targetNames := map[string]bool{}
	for _, c := range targets {
		targetNames[c.Name] = true
		if !prevNotified[c.Name] {
			fresh = append(fresh, c)
		}
	}
	pruneNeeded := len(prevNotified) != len(targetNames)
	if !pruneNeeded {
		for name := range prevNotified {
			if !targetNames[name] {
				pruneNeeded = true
				break
			}
		}
	}
	toSend := targets
	if !manual {
		toSend = fresh
	}
	res.NewUpdates = len(toSend)

	if len(targets) == 0 || (!manual && len(fresh) == 0) {
		if pruneNeeded {
			newMap := map[string]bool{}
			for name := range targetNames {
				if prevNotified[name] {
					newMap[name] = true
				}
			}
			a.mu.Lock()
			a.state.UpdateNotified = newMap
			_ = a.saveLocked()
			a.mu.Unlock()
		}
		a.log("INFO", fmt.Sprintf("Docker Bot 更新通知检查: 检查 %d 个容器, 发现 %d 个可用更新, 无新增更新", res.Checked, res.Updates))
		return res
	}

	lines := make([]string, 0, len(toSend))
	for _, c := range toSend {
		lines = append(lines, "- "+c.Name+": "+c.Image)
	}
	msg := fmt.Sprintf("DockWer 发现 %d 个容器有可用更新:\n%s", len(toSend), strings.Join(lines, "\n"))
	sent := false
	notifyErr := ""
	if tg != nil && boolValue(tg["switch"], false) {
		token := stringValue(tg["bot_token"])
		chat := resolveTelegramChatID(token, stringValue(tg["chat_id"]), stringValue(tg["user_id"]))
		if token != "" && chat != "" {
			if err := a.sendTelegram(ctx, token, chat, msg); err == nil {
				sent = true
			} else {
				notifyErr = err.Error()
			}
		} else {
			notifyErr = "Telegram 配置不完整"
		}
	}
	if wc != nil && boolValue(wc["switch"], false) {
		if err := a.sendWeChat(ctx, wc, msg); err == nil {
			sent = true
		} else {
			notifyErr = err.Error()
		}
	}
	if sent {
		newMap := map[string]bool{}
		for name := range targetNames {
			newMap[name] = true
		}
		a.mu.Lock()
		a.state.UpdateNotified = newMap
		_ = a.saveLocked()
		a.mu.Unlock()
		a.log("INFO", fmt.Sprintf("Docker Bot 更新通知已发送: 检查 %d 个容器, 发现 %d 个可用更新, 本次通知 %d 个", res.Checked, res.Updates, len(toSend)))
	} else if notifyErr == "" {
		notifyErr = "未启用 Telegram 或企业微信通知"
	}
	res.Sent = sent
	res.NotifyError = notifyErr
	return res
}
