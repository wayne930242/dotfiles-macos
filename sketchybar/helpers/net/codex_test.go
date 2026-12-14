package main

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCodexDisplay(t *testing.T) {
	now := time.Unix(1900000000, 0)
	colors := map[string]string{"YELLOW": "y", "LABEL_COLOR": "l"}
	five, week := 24.0, 63.0
	u := &CodexUsage{At: now.UnixNano(),
		Five: &CodexWindow{Used: &five, Reset: now.Add(134 * time.Minute).Unix()},
		Week: &CodexWindow{Used: &week, Reset: now.Add(76 * time.Hour).Unix()},
	}
	cx := Codex{Checked: now.UnixNano(), Accounts: []CodexAccount{{Name: "work", Active: true, Usage: u}}}
	if got, tone := cx.Accounts[0].label(colors, 8, now); got != "work      5h  24% ↻2h14m  7d  63% ↻3d04h" || tone != "y" {
		t.Fatalf("row %q tone %q", got, tone)
	}
	if got := PillOf(colors, nil, cx, now).Label; got != "CX 1 · 5h 24% · 7d 63%" {
		t.Fatalf("without ccswitch: %q", got)
	}
	if got := PillOf(colors, nil, cx, now.Add(6*time.Minute)).Label; got != "CX · accounts stale" {
		t.Fatalf("stale selection: %q", got)
	}
	for _, missing := range []*CodexWindow{nil, {}, {Used: &five, Reset: now.Unix()}} {
		u.Five = missing
		if got := cx.pill(now); got != "CX 1 · 5h – · 7d 63%" {
			t.Errorf("weekly-only: %q", got)
		}
	}
	cx.Accounts[0].Active = false
	if got := cx.pill(now); got != "CX · default missing" {
		t.Fatalf("deleted default: %q", got)
	}
}

func TestCodexRefreshIsolation(t *testing.T) {
	now := time.Unix(1900000000, 0)
	first := Codex{Accounts: []CodexAccount{{ID: "a", Active: true}, {ID: "b"}, {ID: "expired", Issue: "expired"}}}
	if got := first.reserve(Codex{}, false, now); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("initial fetch: %v", got)
	}
	// Pi selected b, removed a and added c while the first requests were in flight.
	next := Codex{Accounts: []CodexAccount{{ID: "b", Active: true}, {ID: "c"}}}
	if got := next.reserve(first, false, now.Add(time.Second)); !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatalf("only the new account is due: %v", got)
	}
	result := Codex{Accounts: []CodexAccount{{ID: "a", Active: true}, {ID: "b", Usage: &CodexUsage{Issue: "rate limited"}}}}
	next.finish(first.Checked, result)
	if got := next.pill(now.Add(time.Second)); got != "CX 1 · rate limited" || len(next.Accounts) != 2 || next.Accounts[1].Usage.Issue != "updating…" {
		t.Fatalf("old fetch changed the selection, order, or new account: %+v", next)
	}
	if codexDue(next, now.Add(4*time.Minute)) || !codexDue(next, now.Add(codexEvery)) || !codexDue(next, now.Add(-time.Hour)) {
		t.Fatal("failed attempts must wait five minutes, independent of list reads")
	}
	wake := Codex{Accounts: []CodexAccount{{ID: "b", Active: true}}}
	if got := wake.reserve(next, true, now.Add(time.Minute)); !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("wake: %v", got)
	}
	wake.finish(first.Checked, result)
	if strings.Contains(wake.pill(now.Add(time.Minute)), "limited") {
		t.Fatal("old fetch replaced the wake request")
	}
	wake.finish(wake.Checked, Codex{})
	if got := wake.pill(now.Add(time.Minute)); got != "CX 1 · usage unavailable" {
		t.Fatalf("failed helper: %q", got)
	}
}
