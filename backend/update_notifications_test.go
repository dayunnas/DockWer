package main

import (
	"testing"
	"time"
)

func TestCronMatches(t *testing.T) {
	spec, err := parseCron("0 */1 * * *")
	if err != nil {
		t.Fatal(err)
	}
	if !spec.matches(time.Date(2026, 12, 29, 22, 0, 0, 0, time.Local)) {
		t.Fatal("hourly cron should match 22:00")
	}
	if spec.matches(time.Date(2026, 12, 29, 22, 1, 0, 0, time.Local)) {
		t.Fatal("hourly cron should not match 22:01")
	}
	if spec.matches(time.Date(2026, 12, 29, 22, 30, 0, 0, time.Local)) {
		t.Fatal("hourly cron should not match 22:30")
	}

	five, err := parseCron("*/5 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	for _, minute := range []int{0, 5, 55} {
		if !five.matches(time.Date(2026, 12, 29, 10, minute, 0, 0, time.Local)) {
			t.Fatalf("*/5 should match minute %d", minute)
		}
	}
	if five.matches(time.Date(2026, 12, 29, 10, 3, 0, 0, time.Local)) {
		t.Fatal("*/5 should not match minute 3")
	}

	daily, err := parseCron("30 2 * * *")
	if err != nil {
		t.Fatal(err)
	}
	if !daily.matches(time.Date(2026, 12, 29, 2, 30, 0, 0, time.Local)) {
		t.Fatal("daily cron should match 02:30")
	}
	if daily.matches(time.Date(2026, 12, 29, 3, 30, 0, 0, time.Local)) {
		t.Fatal("daily cron should not match 03:30")
	}

	sunday, err := parseCron("0 0 * * 0")
	if err != nil {
		t.Fatal(err)
	}
	if !sunday.matches(time.Date(2026, 12, 27, 0, 0, 0, 0, time.Local)) {
		t.Fatal("weekday cron should match Sunday")
	}
	if sunday.matches(time.Date(2026, 12, 29, 0, 0, 0, 0, time.Local)) {
		t.Fatal("weekday cron should not match Tuesday")
	}

	orSpec, err := parseCron("0 0 1 * 1")
	if err != nil {
		t.Fatal(err)
	}
	if !orSpec.matches(time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)) {
		t.Fatal("day-of-month and weekday are OR when both restricted")
	}
}

func TestCronRejectsInvalidExpressions(t *testing.T) {
	for _, expr := range []string{"", "0 * * *", "60 * * * *", "0 24 * * *", "*/0 * * * *", "abc * * * *"} {
		if _, err := parseCron(expr); err == nil {
			t.Fatalf("expected invalid cron error for %q", expr)
		}
	}
}

func TestSelectUpdateCards(t *testing.T) {
	cards := []ContainerCard{
		{Name: "alpha", HasUpdate: true},
		{Name: "beta", HasUpdate: false},
		{Name: "gamma", HasUpdate: true},
	}
	selected := map[string]bool{"alpha": true}
	got := selectUpdateCards(cards, selected, true)
	if len(got) != 1 || got[0].Name != "alpha" {
		t.Fatalf("selected filter returned %#v", got)
	}
	if got := selectUpdateCards(cards, map[string]bool{}, true); len(got) != 0 {
		t.Fatalf("empty selection should select nothing, got %#v", got)
	}
	if got := selectUpdateCards(cards, map[string]bool{}, false); len(got) != 2 {
		t.Fatalf("manual check without filter should select both updates, got %#v", got)
	}
}
