package main

import (
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"
)

const usageEvery = 15 * time.Minute

func usageInterval(limited bool) time.Duration {
	if limited {
		return time.Hour
	}
	return usageEvery
}

// Span is the time until a reset: "45s", "58m", "2h05m", "1d04h".
func Span(d time.Duration) string {
	s := int(d / time.Second)
	switch {
	case s <= 0:
		return "now"
	case s >= 86400:
		return fmt.Sprintf("%dd%02dh", s/86400, s%86400/3600)
	case s >= 3600:
		return fmt.Sprintf("%dh%02dm", s/3600, s%3600/60)
	case s >= 60:
		return fmt.Sprintf("%dm", s/60)
	}
	return fmt.Sprintf("%ds", s)
}

// A stale list must not put the default marker next to a cached account.
func (cx Codex) current(now time.Time) Codex {
	if age := now.Sub(time.Unix(0, cx.Checked)); len(cx.Accounts) > 0 && (age < 0 || age > listEvery+30*time.Second) {
		return Codex{Error: "accounts stale"}
	}
	return cx
}

func (w *CodexWindow) percent(now time.Time) string {
	if w == nil || w.Used == nil || *w.Used < 0 || *w.Used > 100 || w.Reset != 0 && w.Reset <= now.Unix() {
		return "–"
	}
	return strconv.FormatFloat(*w.Used, 'f', -1, 64) + "%"
}

// Both providers use the same columns, including during countdown-only updates.
const emailWidth = 22

type accountColumns struct {
	name, percent int
}

func (cx Codex) columns(now time.Time) accountColumns {
	cols := accountColumns{name: emailWidth, percent: 4}
	for _, a := range cx.Accounts {
		cols.name = max(cols.name, utf8.RuneCountInString(a.Name))
		if a.problem(now) == "" {
			for _, w := range []*CodexWindow{a.Usage.Week, a.Usage.Five} {
				cols.percent = max(cols.percent, utf8.RuneCountInString(w.percent(now)))
			}
		}
	}
	return cols
}

func (cols accountColumns) window(pct, reset string) string {
	if reset != "" {
		reset = "↻" + reset
	}
	return fmt.Sprintf("%*s %-6s", cols.percent, pct, reset)
}

func (w *CodexWindow) label(cols accountColumns, now time.Time) string {
	pct := w.percent(now)
	reset := ""
	if pct != "–" && w.Reset != 0 {
		reset = Span(time.Unix(w.Reset, 0).Sub(now))
	}
	return cols.window(pct, reset)
}

func (a CodexAccount) problem(now time.Time) string {
	u := a.Usage
	switch {
	case a.Issue != "":
		return a.Issue
	case u == nil:
		return "usage unavailable"
	case now.UnixNano() < u.At || now.Sub(time.Unix(0, u.At)) > usageInterval(u.Issue == "rate limited")+30*time.Second:
		return "usage stale"
	case u.Issue != "":
		return u.Issue
	case u.Five.percent(now) == "–" && u.Week.percent(now) == "–":
		return "usage unavailable"
	}
	return ""
}

func (cx Codex) pill(now time.Time) string {
	for i, a := range cx.Accounts {
		if !a.Active {
			continue
		}
		prefix := fmt.Sprintf("CX %d · ", i+1)
		if cx.Error != "" {
			return prefix + cx.Error
		}
		if problem := a.problem(now); problem != "" {
			return prefix + problem
		}
		label := prefix + "7d " + a.Usage.Week.percent(now)
		if five := a.Usage.Five.percent(now); five != "–" {
			label += " · 5h " + five
		}
		return label
	}
	if cx.Error != "" {
		return "CX · " + cx.Error
	}
	if len(cx.Accounts) > 0 {
		return "CX · default missing"
	}
	return ""
}

func (a CodexAccount) label(c map[string]string, cols accountColumns, now time.Time) (string, string) {
	name := fmt.Sprintf("%-*s  ", cols.name, a.Name)
	if problem := a.problem(now); problem != "" {
		return name + problem, c["YELLOW"]
	}
	u := a.Usage
	highest := 0
	for _, w := range []*CodexWindow{u.Five, u.Week} {
		if w.percent(now) != "–" {
			highest = max(highest, int(*w.Used))
		}
	}
	tone := UsageTone(c, highest)
	if tone == "" {
		tone = c["LABEL_COLOR"]
	}
	label := name + "7d " + u.Week.label(cols, now)
	if u.Five.percent(now) != "–" {
		label += "  5h " + u.Five.label(cols, now)
	}
	return label, tone
}
