package main

import (
	"fmt"
	"strconv"
	"time"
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

func (w *CodexWindow) label(now time.Time) string {
	pct := w.percent(now)
	reset := ""
	if pct != "–" && w.Reset != 0 {
		reset = "↻" + Span(time.Unix(w.Reset, 0).Sub(now))
	}
	return fmt.Sprintf("%4s %-6s", pct, reset)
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
		return prefix + "5h " + a.Usage.Five.percent(now) + " · 7d " + a.Usage.Week.percent(now)
	}
	if cx.Error != "" {
		return "CX · " + cx.Error
	}
	if len(cx.Accounts) > 0 {
		return "CX · default missing"
	}
	return ""
}

func (a CodexAccount) label(c map[string]string, width int, now time.Time) (string, string) {
	name := fmt.Sprintf("%-*s  ", width, a.Name)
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
	return name + "5h " + u.Five.label(now) + "  7d " + u.Week.label(now), tone
}
