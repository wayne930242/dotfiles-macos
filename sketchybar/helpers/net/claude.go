package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ccswitch --json checks every Claude account in one batch. Only --list is
// needed to see a new selection, so a switch never has to wait for the batch.

var (
	claudeCache = filepath.Join(cacheDir, "claude.json")
	// An empty stamp marks an attempt; a nonempty one marks a rate-limited result.
	claudeStamp = filepath.Join(cacheDir, "claude.fetched")
)

const (
	usageWarn = 60
	usageHot  = 85
)

// text is a JSON string or number as text: ccswitch gives num as a string, and an error may be anything.
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = text(s)
		return nil
	}
	if string(b) == "null" {
		*t = ""
		return nil
	}
	*t = text(b)
	return nil
}

type Account struct {
	Num        text   `json:"num"`
	Email      string `json:"email"`
	Active     bool   `json:"active"`
	TokenState string `json:"token_state"`
	Error      text   `json:"error"`
	Usage      *struct {
		SevenDay *struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    string   `json:"resets_at"`
		} `json:"seven_day"`
	} `json:"usage"`
}

// Status is ok; login (log in again, red); limited (usage API or token renewal rate limited, yellow);
// unavailable (usage not fetched for a passing reason such as the network, yellow).
func (a Account) Status() string {
	switch a.TokenState {
	case "relogin", "save-failed", "missing", "unknown":
		return "login"
	}
	switch {
	case strings.Contains(string(a.Error), "unauthorized"):
		return "login"
	case a.limited():
		return "limited"
	case a.Error != "", a.Seven() < 0:
		return "unavailable"
	}
	return "ok"
}

func (a Account) limited() bool {
	return a.TokenState == "refresh-rate-limited" || strings.Contains(string(a.Error), "rate limited") || strings.Contains(string(a.Error), "429")
}

// Seven is the 7-day usage in whole percent, or -1 when it was not reported.
func (a Account) Seven() int {
	if a.Usage == nil || a.Usage.SevenDay == nil {
		return -1
	}
	pct := a.Usage.SevenDay.Utilization
	if pct == nil || *pct < 0 || *pct > 100 {
		return -1
	}
	return int(*pct)
}

func (a Account) ResetsIn(now time.Time) string {
	if a.Usage == nil || a.Usage.SevenDay == nil || a.Usage.SevenDay.ResetsAt == "" {
		return ""
	}
	at, err := time.Parse(time.RFC3339Nano, a.Usage.SevenDay.ResetsAt)
	if err != nil {
		return ""
	}
	return Span(at.Sub(now))
}

// UsageTone colors usage: plain, then yellow from 60%, red from 85%; "" for plain.
func UsageTone(c map[string]string, pct int) string {
	switch {
	case pct >= usageHot:
		return c["RED"]
	case pct >= usageWarn:
		return c["YELLOW"]
	}
	return ""
}

// AccountLabel is an account's popup row: its email, then its 7-day usage and the time to its reset.
func AccountLabel(a Account, now time.Time) string {
	email := []rune(a.Email)
	if len(email) > 22 {
		email = email[:22]
	}
	label := fmt.Sprintf("%-22s  ", string(email))
	switch a.Status() {
	case "login":
		return label + "login needs attention"
	case "limited":
		return label + "usage rate limited, retry later"
	case "unavailable":
		return label + "usage unavailable for now"
	}
	label += fmt.Sprintf("7d %3d%%", a.Seven())
	reset := ""
	if r := a.ResetsIn(now); r != "" {
		reset = " ↻" + r
	}
	for len([]rune(reset)) < 7 {
		reset += " "
	}
	return label + reset
}

func findCcswitch() (string, bool) {
	candidates := []string{os.Getenv("CCSWITCH_BIN")}
	if p, err := exec.LookPath("ccswitch"); err == nil {
		candidates = append(candidates, p)
	}
	candidates = append(candidates, filepath.Join(home, ".local/bin/ccswitch"), filepath.Join(home, "bin/ccswitch"), filepath.Join(home, "bin/ccswitch.sh"))
	for _, c := range candidates {
		if fi, err := os.Stat(c); c != "" && err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return c, true
		}
	}
	return "", false
}

func readAccounts() []Account {
	b, err := os.ReadFile(claudeCache)
	if err != nil {
		return nil
	}
	var accounts []Account
	if json.Unmarshal(b, &accounts) != nil {
		return nil
	}
	return accounts
}

func claudeDue() bool {
	fi, err := os.Stat(claudeStamp)
	return os.IsNotExist(err) || err == nil && time.Since(fi.ModTime()) >= usageInterval(fi.Size() != 0)
}

func reserveClaude() (bool, error) {
	lock, err := lockCache(claudeCache)
	if err != nil {
		return false, fmt.Errorf("Claude lock: %w", err)
	}
	defer lock.Close()
	if !claudeDue() {
		return false, nil
	}
	if err := os.WriteFile(claudeStamp, nil, 0o600); err != nil {
		return false, fmt.Errorf("record Claude attempt: %w", err)
	}
	return true, nil
}

func refreshClaude() error {
	if reserved, err := reserveClaude(); !reserved {
		return err
	}
	cc, ok := findCcswitch()
	if ok {
		help, _ := exec.Command(cc, "--help").CombinedOutput()
		ok = bytes.Contains(help, []byte("--json"))
	}
	if !ok {
		_ = os.Remove(claudeCache)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, cc, "--json").Output()
	var accounts []Account
	if parseErr := json.Unmarshal(out, &accounts); parseErr != nil || err != nil && !slices.ContainsFunc(accounts, Account.limited) {
		return fmt.Errorf("ccswitch --json: %w", errors.Join(err, parseErr))
	}
	_, err = syncClaude(cc, accounts)
	return err
}

var listLine = regexp.MustCompile(`^ *([0-9]+): ([^ ]+?)( \(active\))?$`)

func listedAccounts(list string) []Account {
	var out []Account
	for _, line := range strings.Split(list, "\n") {
		if m := listLine.FindStringSubmatch(line); m != nil {
			out = append(out, Account{Num: text(m[1]), Email: m[2], Active: m[3] != ""})
		}
	}
	return out
}

// Numbers can change. Only an unambiguous email identifies a cached sample.
func mergeClaude(list, samples []Account) {
	byEmail := make(map[string]Account)
	for _, a := range samples {
		if _, duplicate := byEmail[a.Email]; duplicate || a.Email == "" {
			byEmail[a.Email] = Account{}
		} else {
			byEmail[a.Email] = a
		}
	}
	counts := make(map[string]int)
	for _, a := range list {
		counts[a.Email]++
	}
	for i := range list {
		a := &list[i]
		sample := byEmail[a.Email]
		if counts[a.Email] != 1 {
			sample = Account{}
		}
		a.Usage, a.TokenState, a.Error = sample.Usage, sample.TokenState, sample.Error
	}
}

// Read the local selection under the writer lock, even after a slow --json.
// Never publish the batch's old account numbers over a switch.
func syncClaude(cc string, batch []Account) (bool, error) {
	lock, err := lockCache(claudeCache)
	if err != nil {
		return false, fmt.Errorf("Claude lock: %w", err)
	}
	defer lock.Close()
	if slices.ContainsFunc(batch, Account.limited) {
		if err := os.WriteFile(claudeStamp, []byte("limited"), 0o600); err != nil {
			return false, fmt.Errorf("record Claude limit: %w", err)
		}
	}
	old := readAccounts()
	out, err := exec.Command(cc, "--list").Output()
	list := listedAccounts(string(out))
	if err != nil || len(list) == 0 {
		if batch == nil {
			return false, nil
		}
		if old == nil {
			return true, writeAccountCache(claudeCache, batch)
		}
		list = old
	}
	if batch == nil {
		mergeClaude(list, old)
		if slices.Equal(list, old) {
			return false, nil
		}
	} else {
		mergeClaude(list, batch)
	}
	return true, writeAccountCache(claudeCache, list)
}

var accountNum = regexp.MustCompile(`^[0-9]+$`)

func switchAccount(num string) error {
	closePopup()
	if !accountNum.MatchString(num) {
		return fmt.Errorf("account number, got %q", num)
	}
	cc, ok := findCcswitch()
	if !ok {
		return errors.New("ccswitch not found")
	}
	sketchybar("--set", "net", "label=switching…", "label.drawing=on")
	switchErr := exec.Command(cc, "--switch-to", num).Run()
	_, err := syncClaude(cc, nil)
	redraw()
	return errors.Join(switchErr, err)
}

func openDashboard() error {
	closePopup()
	// Herdr opens the plugin pane in its client; bring Ghostty forward so it shows
	_ = exec.Command("open", "-a", "Ghostty").Run()
	return exec.Command("herdr", "plugin", "pane", "open", "--plugin", "wayne930242.ccswitch", "--entrypoint", "dashboard", "--focus").Run()
}
