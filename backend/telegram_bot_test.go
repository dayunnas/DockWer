package main

import (
	"strings"
	"testing"
)

func TestTelegramAllowed(t *testing.T) {
	if !telegramAllowed("", "123") {
		t.Fatal("empty whitelist should allow all users")
	}
	if !telegramAllowed("111, 222,333", "222") {
		t.Fatal("whitelisted user should be allowed")
	}
	if telegramAllowed("111,222", "333") {
		t.Fatal("non-whitelisted user should be denied")
	}
}

func TestTelegramBasicCommands(t *testing.T) {
	var a *App
	if got := a.handleTelegramCommand("/get_version", 1, 2); !strings.Contains(got, "DockWer "+dockWerVersion+"-go") {
		t.Fatalf("unexpected version reply: %q", got)
	}
	if got := a.handleTelegramCommand("/help", 1, 2); !strings.Contains(got, "启动 <容器名>") || !strings.Contains(got, "日志搜索") {
		t.Fatalf("help text missing expected sections: %q", got)
	}
	if got := a.handleTelegramCommand("/get_userid", 12345, 67890); !strings.Contains(got, "12345") || !strings.Contains(got, "67890") {
		t.Fatalf("unexpected user id reply: %q", got)
	}
	helpVariants := []string{"/dockwer", "/start", "/dockwer@DockWer_bot"}
	for _, cmd := range helpVariants {
		if got := a.handleTelegramCommand(cmd, 1, 2); !strings.Contains(got, "DockWer Docker 管理助手") {
			t.Fatalf("command %q should return help, got %q", cmd, got)
		}
	}
	if dockwerBotCommands[0]["command"] != "dockwer" {
		t.Fatalf("menu command must be /dockwer, got %q", dockwerBotCommands[0]["command"])
	}
	for _, c := range dockwerBotCommands {
		if strings.Contains(strings.ToLower(c["command"]+" "+c["description"]), "dockter") {
			t.Fatalf("menu must not expose DockTer branding: %#v", c)
		}
	}
}
