package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"
)

const listEvery = 5 * time.Minute // Pi's local default can change outside SketchyBar.

var (
	codexCache = filepath.Join(cacheDir, "codex.json")
	codexKey   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Checked, At and Pending are local nanosecond timestamps, never sent to Bun.
// Reset is the service's Unix time in seconds.
type Codex struct {
	Checked  int64          `json:"checked"`
	Error    string         `json:"error,omitempty"`
	Accounts []CodexAccount `json:"accounts"`
	// Keep only the opaque ID and sample when a list fails or a login disappears.
	Detached map[string]*CodexUsage `json:"detached,omitempty"`
}

type CodexAccount struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Active bool        `json:"active"`
	Issue  string      `json:"issue,omitempty"`
	Usage  *CodexUsage `json:"usage,omitempty"`
}

type CodexUsage struct {
	At      int64        `json:"at"`                // age of the displayed sample
	Pending int64        `json:"pending,omitempty"` // outstanding request, independent of At
	Issue   string       `json:"issue,omitempty"`
	Five    *CodexWindow `json:"five,omitempty"`
	Week    *CodexWindow `json:"week,omitempty"`
}

type CodexWindow struct {
	Used  *float64 `json:"used"`
	Reset int64    `json:"reset,omitempty"`
}

func readCodex() Codex {
	var cx Codex
	b, err := os.ReadFile(codexCache)
	if err != nil || json.Unmarshal(b, &cx) != nil {
		return Codex{}
	}
	return cx
}

func (u CodexUsage) due(now time.Time) bool {
	if u.Pending != 0 {
		return now.Sub(time.Unix(0, u.Pending)) >= usageEvery
	}
	return now.Sub(time.Unix(0, u.At)) >= usageInterval(u.Issue == "rate limited")
}

func codexDue(cx Codex, now time.Time) bool {
	if age := now.Sub(time.Unix(0, cx.Checked)); age < 0 || age >= listEvery {
		return true
	}
	for _, a := range cx.Accounts {
		if a.Usage != nil && a.Usage.due(now) {
			return true
		}
	}
	return false
}

// Use the Pi actually installed on PATH, including its peer modules. Neither
// the launching application's cwd nor a machine-specific Node version matters.
func piAccounts(action string, ids ...string) (Codex, error) {
	var cx Codex
	dir, err := configDir()
	if err != nil {
		return cx, err
	}
	pi, err := exec.LookPath("pi")
	if err != nil {
		return cx, errors.New("Pi unavailable")
	}
	real, err := filepath.EvalSymlinks(pi)
	modules, _, ok := strings.Cut(real, "/@earendil-works/pi-coding-agent/dist/")
	if err != nil || !ok {
		return cx, errors.New("unsupported Pi installation")
	}
	root := filepath.Join(modules, "@earendil-works/pi-coding-agent")
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	args := []string{"--no-install", "--no-env-file", filepath.Join(dir, "helpers/codex.ts"), root, action}
	cmd := exec.CommandContext(ctx, "bun", append(args, ids...)...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "NODE_PATH="+modules+":"+filepath.Join(root, "node_modules"))
	out, err := cmd.Output()
	if err != nil || json.Unmarshal(out, &cx) != nil || len(cx.Accounts) == 0 {
		return Codex{}, errors.New("Pi accounts unavailable")
	}
	return cx, nil
}

// Serialize only the local changes. A process can always switch while another
// is fetching quotas. A killed writer leaves the previous cache intact.
func updateCodex(change func(*Codex)) error {
	lock, err := lockCache(codexCache)
	if err != nil {
		return fmt.Errorf("codex lock: %w", err)
	}
	defer lock.Close()
	cx := readCodex()
	change(&cx)
	return writeAccountCache(codexCache, cx)
}

func (cx Codex) samples() map[string]*CodexUsage {
	samples := make(map[string]*CodexUsage)
	maps.Copy(samples, cx.Detached)
	for _, a := range cx.Accounts {
		if a.Usage != nil {
			samples[a.ID] = a.Usage
		}
	}
	return samples
}

// Carry forward only fresh usage for the same identity. Reserve each due
// request before releasing the lock, including attempts that may later fail.
func (cx *Codex) reserve(previous Codex, now time.Time) []string {
	cx.Checked = now.UnixNano()
	cx.Detached = previous.samples()
	var ids []string
	for i := range cx.Accounts {
		a := &cx.Accounts[i]
		if a.Issue != "" {
			continue
		}
		a.Usage = cx.Detached[a.ID]
		delete(cx.Detached, a.ID)
		if a.Usage != nil && !a.Usage.due(now) {
			continue
		}
		ids = append(ids, a.ID)
		u := CodexUsage{At: cx.Checked, Issue: "updating…"}
		if a.problem(now) == "" {
			u = *a.Usage // retain the original sample time and window resets
		}
		u.Pending = cx.Checked
		a.Usage = &u
	}
	maps.DeleteFunc(cx.Detached, func(_ string, u *CodexUsage) bool { return u == nil || u.due(now) })
	return ids
}

// A slow reply can update its own sample, never the list or the default.
func (cx *Codex) finish(at int64, result Codex, received time.Time) {
	for id, u := range cx.samples() {
		if u == nil || u.Pending != at {
			continue
		}
		*u = CodexUsage{At: at, Issue: "usage unavailable"}
		for _, r := range result.Accounts {
			if r.ID != id {
				continue
			}
			if r.Issue != "" {
				u.Issue = r.Issue // login changed between list and usage
			} else if r.Usage != nil {
				u.Issue, u.Five, u.Week = r.Usage.Issue, r.Usage.Five, r.Usage.Week
			}
			break
		}
		if u.Issue == "rate limited" {
			u.At = max(at, received.UnixNano())
		}
	}
}

func refreshCodex(switchID string) error {
	var ids []string
	var at int64
	var problem error
	var changed bool
	err := updateCodex(func(cx *Codex) {
		old := *cx
		if switchID != "" {
			// A crash after Pi writes must hide the old default without losing cooldowns.
			if problem = writeAccountCache(codexCache, Codex{Detached: old.samples(), Error: "switching…"}); problem != nil {
				return
			}
			*cx, problem = piAccounts("switch", switchID)
		} else {
			*cx, problem = piAccounts("list")
		}
		if problem != nil {
			cx.Error = "Pi accounts unavailable"
			if switchID != "" {
				cx.Error = "switch failed"
			}
		} else if cx.Error != "" {
			problem = errors.New("Codex switch failed")
		}
		now := time.Now()
		ids = cx.reserve(old, now)
		at = cx.Checked
		shown := old.current(now)
		changed = switchID != "" || shown.Error != cx.Error || !reflect.DeepEqual(shown.Accounts, cx.Accounts)
	})
	if err != nil {
		redraw()
		return err
	}
	if changed {
		redraw()
	}
	if len(ids) == 0 {
		return problem
	}
	result, fetchErr := piAccounts("usage", ids...)
	err = updateCodex(func(cx *Codex) { cx.finish(at, result, time.Now()) })
	redraw()
	return errors.Join(problem, fetchErr, err)
}
