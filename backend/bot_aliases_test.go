package main

import (
	"strings"
	"testing"
)

func TestParseContainerAliases(t *testing.T) {
	cfg := parseContainerAliases("dockwer;dw\nresource-tool;rt\nsymedia:sa;sy\nnovaemby：ne;nova\nclouddrive2=cd2\nsonovel so;nov")
	cases := map[string]string{
		"dw":   "dockwer",
		"rt":   "resource-tool",
		"RT":   "resource-tool",
		"sa":   "symedia",
		"sy":   "symedia",
		"ne":   "novaemby",
		"nova": "novaemby",
		"cd2":  "clouddrive2",
		"so":   "sonovel",
		"nov":  "sonovel",
	}
	for alias, want := range cases {
		if got := cfg.byAlias[strings.ToLower(alias)]; got != want {
			t.Fatalf("alias %q => %q, want %q", alias, got, want)
		}
	}
	for _, line := range []string{"# comment", "", " invalid-only"} {
		_ = parseContainerAliases(line)
	}
}

func TestResolveContainerAliasFromSettings(t *testing.T) {
	a := &App{state: &State{Settings: map[string]any{
		"docker_bot_settings": map[string]any{
			"container_name_mapping": "dockwer;dw\nsteltrix-agent;st\nnovaemby;ae\nsymedia;sa\nclouddrive2;cd2\nresource-tool;rt",
		},
	}}}
	if got := a.resolveContainerAlias("rt"); got != "resource-tool" {
		t.Fatalf("rt resolved to %q", got)
	}
	if got := a.resolveContainerAlias("sa"); got != "symedia" {
		t.Fatalf("sa resolved to %q", got)
	}
	if got := a.resolveContainerAlias("dw"); got != "dockwer" {
		t.Fatalf("dw resolved to %q", got)
	}
	if got := a.resolveContainerAlias("resource-tool"); got != "resource-tool" {
		t.Fatalf("real container name should stay unchanged, got %q", got)
	}
	if got := a.resolveContainerAlias("unknown"); got != "unknown" {
		t.Fatalf("unknown name should stay unchanged, got %q", got)
	}
}
