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

func TestCodexReserveKeepsDisplayableUsage(t *testing.T) {
	now := time.Unix(1900000000, 0)
	at := now.Add(-codexEvery).UnixNano()
	used := 27.0
	previous := Codex{Checked: at, Accounts: []CodexAccount{{ID: "a", Active: true, Usage: &CodexUsage{
		At: at, Five: &CodexWindow{Used: &used, Reset: now.Add(time.Second).Unix()}, Week: &CodexWindow{Used: &used},
	}}}}
	for _, trigger := range []codexTrigger{codexTick, codexWake} {
		wake := trigger == codexWake
		next := Codex{Accounts: []CodexAccount{{ID: "a", Active: true}}}
		if got := next.reserve(previous, trigger, now); !reflect.DeepEqual(got, []string{"a"}) {
			t.Fatalf("wake=%t: fetch %v", wake, got)
		}
		if got := PillOf(nil, nil, next, now).Label; got != "CX 1 · 5h 27% · 7d 27%" {
			t.Errorf("wake=%t: reserve replaced numbers: %q", wake, got)
		}
		if got, _ := next.Accounts[0].label(nil, 8, now.Add(time.Second)); !strings.Contains(got, "5h    –") || !strings.Contains(got, "7d  27%") {
			t.Errorf("wake=%t: reset during fetch: %q", wake, got)
		}
		if got := next.pill(now.Add(31 * time.Second)); strings.Contains(got, "%") {
			t.Errorf("wake=%t: fetch made stale usage fresh: %q", wake, got)
		}
		if codexDue(next, now.Add(time.Second)) {
			t.Errorf("wake=%t: outstanding request already due", wake)
		}
		switched := Codex{Accounts: []CodexAccount{{ID: "a"}, {ID: "b", Active: true}}}
		if got := switched.reserve(next, codexClick, now.Add(time.Second)); !reflect.DeepEqual(got, []string{"b"}) {
			t.Fatalf("switch duplicated the request: %v", got)
		}
		before := switched.Accounts[0].problem(now)
		switched.finish(at, Codex{})
		if switched.Accounts[0].problem(now) != before {
			t.Error("old reply overwrote the retained sample")
		}
		switched.finish(next.Checked, Codex{Accounts: []CodexAccount{{ID: "a", Active: true, Usage: &CodexUsage{Issue: "rate limited"}}}})
		if switched.Accounts[0].problem(now) != "rate limited" || switched.pill(now.Add(time.Second)) != "CX 2 · updating…" {
			t.Fatalf("reply lost its request or changed selection: %+v", switched)
		}
	}
	stale := Codex{Accounts: []CodexAccount{{ID: "a", Active: true}}}
	later := now.Add(time.Minute)
	stale.reserve(previous, codexWake, later)
	if got := stale.pill(later); strings.Contains(got, "%") {
		t.Fatalf("wake restored expired sample: %q", got)
	}
}

func TestCodexWakeRetry(t *testing.T) {
	now := time.Unix(1900000000, 0)
	list := func() Codex {
		return Codex{Accounts: []CodexAccount{{ID: "transient"}, {ID: "429"}, {ID: "login"}, {ID: "expired"}, {ID: "missing"}}}
	}
	result := Codex{Accounts: []CodexAccount{
		{ID: "transient", Usage: &CodexUsage{Issue: "usage unavailable"}},
		{ID: "429", Usage: &CodexUsage{Issue: "rate limited"}},
		{ID: "login", Usage: &CodexUsage{Issue: "login rejected"}},
		{ID: "expired", Issue: "expired"},
	}}
	wake := list()
	wake.reserve(Codex{}, codexWake, now)
	if codexDue(wake, now.Add(time.Second)) {
		t.Fatal("retried before a failure")
	}
	wake.finish(wake.Checked, result)
	tick := now.Add(30 * time.Second)
	if !codexDue(wake, tick) {
		t.Error("transient wake failure missed the next tick")
	}
	opened := list()
	if got := opened.reserve(wake, codexClick, now.Add(time.Second)); len(got) != 0 {
		t.Fatalf("opening the popup spent the retry before the next tick: %v", got)
	}
	retry := list()
	if got := retry.reserve(opened, codexTick, tick); !reflect.DeepEqual(got, []string{"transient", "missing"}) {
		t.Fatalf("retry accounts: %v", got)
	}
	if codexDue(retry, tick.Add(time.Second)) {
		t.Error("duplicate retry while in flight")
	}
	retry.finish(tick.UnixNano(), result)
	if codexDue(retry, tick.Add(30*time.Second)) || !codexDue(retry, now.Add(codexEvery)) {
		t.Fatal("second transient failure must follow the normal cooldown")
	}
	later := list()
	if got := later.reserve(retry, codexTick, now.Add(codexEvery)); !reflect.DeepEqual(got, []string{"429", "login", "expired"}) {
		t.Fatalf("retry did not get its own cooldown: %v", got)
	}
}

func TestCodexRefreshIsolation(t *testing.T) {
	now := time.Unix(1900000000, 0)
	first := Codex{Accounts: []CodexAccount{{ID: "a", Active: true}, {ID: "b"}, {ID: "expired", Issue: "expired"}}}
	if got := first.reserve(Codex{}, codexTick, now); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("initial fetch: %v", got)
	}
	// Pi selected b, removed a and added c while the first requests were in flight.
	next := Codex{Accounts: []CodexAccount{{ID: "b", Active: true}, {ID: "c"}}}
	if got := next.reserve(first, codexClick, now.Add(time.Second)); !reflect.DeepEqual(got, []string{"c"}) {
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
	if got := wake.reserve(next, codexWake, now.Add(time.Minute)); !reflect.DeepEqual(got, []string{"b"}) {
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
