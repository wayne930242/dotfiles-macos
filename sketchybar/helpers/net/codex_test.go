package main

import (
	"math/rand"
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
	cols := accountColumns{name: 8, percent: 4}
	if got, tone := cx.Accounts[0].label(colors, cols, now); got != "work      7d  63% ↻3d04h  5h  24% ↻2h14m" || tone != "y" {
		t.Fatalf("row %q tone %q", got, tone)
	}
	if got := PillOf(colors, nil, cx, now).Label; got != "CX 1 · 7d 63% · 5h 24%" {
		t.Fatalf("without ccswitch: %q", got)
	}
	if got := PillOf(colors, nil, cx, now.Add(6*time.Minute)).Label; got != "CX · accounts stale" {
		t.Fatalf("stale selection: %q", got)
	}
	for _, missing := range []*CodexWindow{nil, {}, {Used: &five, Reset: now.Unix()}} {
		u.Five = missing
		if got, _ := cx.Accounts[0].label(colors, cols, now); got != "work      7d  63% ↻3d04h" {
			t.Errorf("weekly-only row: %q", got)
		}
		if got := cx.pill(now); got != "CX 1 · 7d 63%" {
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
	at := now.Add(-15 * time.Minute).UnixNano()
	used := 27.0
	previous := Codex{Checked: at, Accounts: []CodexAccount{{ID: "a", Active: true, Usage: &CodexUsage{
		At: at, Five: &CodexWindow{Used: &used, Reset: now.Add(time.Second).Unix()}, Week: &CodexWindow{Used: &used},
	}}}}
	next := Codex{Accounts: []CodexAccount{{ID: "a", Active: true}}}
	if got := next.reserve(previous, now); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("fetch %v", got)
	}
	if got := PillOf(nil, nil, next, now).Label; got != "CX 1 · 7d 27% · 5h 27%" {
		t.Errorf("reserve replaced numbers: %q", got)
	}
	if got, _ := next.Accounts[0].label(nil, next.columns(now), now.Add(time.Second)); strings.Contains(got, "5h") || !strings.Contains(got, "7d  27%") {
		t.Errorf("reset during fetch: %q", got)
	}
	if got := next.pill(now.Add(31 * time.Second)); strings.Contains(got, "%") {
		t.Errorf("fetch made stale usage fresh: %q", got)
	}
	if codexDue(next, now.Add(time.Second)) {
		t.Error("outstanding request already due")
	}
	switched := Codex{Accounts: []CodexAccount{{ID: "a"}, {ID: "b", Active: true}}}
	if got := switched.reserve(next, now.Add(time.Second)); !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("switch duplicated the request: %v", got)
	}
	before := switched.Accounts[0].problem(now)
	switched.finish(at, Codex{}, now)
	if switched.Accounts[0].problem(now) != before {
		t.Error("old reply overwrote the retained sample")
	}
	switched.finish(next.Checked, Codex{Accounts: []CodexAccount{{ID: "a", Active: true, Usage: &CodexUsage{Issue: "rate limited"}}}}, now)
	if switched.Accounts[0].problem(now) != "rate limited" || switched.pill(now.Add(time.Second)) != "CX 2 · updating…" {
		t.Fatalf("reply lost its request or changed selection: %+v", switched)
	}
	stale := Codex{Accounts: []CodexAccount{{ID: "a", Active: true}}}
	later := now.Add(time.Minute)
	stale.reserve(previous, later)
	if got := stale.pill(later); strings.Contains(got, "%") {
		t.Fatalf("wake restored expired sample: %q", got)
	}
}

func TestCodexCooldown(t *testing.T) {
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
	wake.reserve(Codex{}, now)
	if codexDue(wake, now.Add(time.Second)) {
		t.Fatal("retried before a failure")
	}
	wake.finish(wake.Checked, result, now)
	tick := now.Add(30 * time.Second)
	if codexDue(wake, tick) {
		t.Error("transient wake failure retried at the next tick")
	}
	for _, elapsed := range []time.Duration{-time.Hour, time.Second, 15*time.Minute - 1, 15 * time.Minute, time.Hour - 1, time.Hour} {
		later := list()
		var want []string
		if elapsed >= 15*time.Minute {
			want = []string{"transient", "login", "expired", "missing"}
		}
		if elapsed >= time.Hour {
			want = []string{"transient", "429", "login", "expired", "missing"}
		}
		if got := later.reserve(wake, now.Add(elapsed)); !reflect.DeepEqual(got, want) {
			t.Errorf("after %v: fetched %v, want %v", elapsed, got, want)
		}
		if elapsed > 0 && elapsed < time.Hour && later.Accounts[1].problem(now.Add(elapsed)) != "rate limited" {
			t.Errorf("lost the reason for backing off at %v", elapsed)
		}
	}
}

func TestCodexAttemptSpacing(t *testing.T) {
	const seed = 7103
	rng := rand.New(rand.NewSource(seed))
	now := time.Unix(1900000000, 0)
	steps := []time.Duration{-time.Minute, 0, 30 * time.Second, 4 * time.Minute, 15 * time.Minute, 3 * time.Hour}
	var old Codex
	var due time.Time
	for i := 0; i < 300; i++ {
		now = now.Add(steps[rng.Intn(len(steps))])
		next := Codex{}
		if rng.Intn(4) != 0 {
			next.Accounts = []CodexAccount{{ID: "a", Active: true}}
		}
		ids := next.reserve(old, now)
		if got, want := len(ids) != 0, len(next.Accounts) != 0 && !now.Before(due); got != want {
			t.Fatalf("seed %d step %d: at %v due %v fetched %t, want %t", seed, i, now, due, got, want)
		}
		if len(ids) != 0 {
			due = now.Add(15 * time.Minute)
			switch rng.Intn(3) {
			case 0: // Killed immediately after reservation.
			case 1:
				next.finish(next.Checked, Codex{}, now)
			case 2:
				next.finish(next.Checked, Codex{Accounts: []CodexAccount{{ID: "a", Usage: &CodexUsage{Issue: "rate limited"}}}}, now)
				due = now.Add(time.Hour)
			}
		}
		old = next
	}
}

func TestCodexRefreshIsolation(t *testing.T) {
	now := time.Unix(1900000000, 0)
	first := Codex{Accounts: []CodexAccount{{ID: "a", Active: true}, {ID: "b"}, {ID: "expired", Issue: "expired"}}}
	if got := first.reserve(Codex{}, now); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("initial fetch: %v", got)
	}
	// Pi selected b, removed a and added c while the first requests were in flight.
	next := Codex{Accounts: []CodexAccount{{ID: "b", Active: true}, {ID: "c"}}}
	if got := next.reserve(first, now.Add(time.Second)); !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatalf("only the new account is due: %v", got)
	}
	result := Codex{Accounts: []CodexAccount{{ID: "a", Active: true}, {ID: "b", Usage: &CodexUsage{Issue: "rate limited"}}}}
	next.finish(first.Checked, result, now.Add(time.Second))
	if got := next.pill(now.Add(time.Second)); got != "CX 1 · rate limited" || len(next.Accounts) != 2 || next.Accounts[1].Usage.Issue != "updating…" {
		t.Fatalf("old fetch changed the selection, order, or new account: %+v", next)
	}
	failed := Codex{Error: "Pi accounts unavailable"}
	failed.reserve(next, now.Add(2*time.Second))
	failed.finish(next.Checked, Codex{Accounts: []CodexAccount{{ID: "c", Usage: &CodexUsage{Issue: "rate limited"}}}}, now.Add(3*time.Second))
	if len(failed.Accounts) > 0 || failed.pill(now) != "CX · Pi accounts unavailable" {
		t.Fatal("a failed list exposed an old default")
	}
	recovered := Codex{Accounts: []CodexAccount{{ID: "b"}, {ID: "c", Active: true}}}
	if got := recovered.reserve(failed, now.Add(40*time.Minute)); len(got) != 0 || recovered.pill(now.Add(40*time.Minute)) != "CX 2 · rate limited" {
		t.Fatalf("list failure lost an in-flight request or hourly limit: %v, %+v", got, recovered)
	}
	if got := next.reserve(recovered, now.Add(time.Hour+time.Second)); !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("each hour starts at that account's response: got %v", got)
	}
}
