package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const codexEvery = 5 * time.Minute

var (
	codexCache = filepath.Join(cacheDir, "codex.json")
	codexKey   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// The only data crossing the Bun boundary. Checked and At are local timestamps
// in nanoseconds; reset is the service's Unix time in seconds.
type Codex struct {
	Checked  int64          `json:"checked"`
	Error    string         `json:"error,omitempty"`
	Accounts []CodexAccount `json:"accounts"`
}

type CodexAccount struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Active bool        `json:"active"`
	Issue  string      `json:"issue,omitempty"`
	Usage  *CodexUsage `json:"usage,omitempty"`
}

type CodexUsage struct {
	At    int64        `json:"at"`
	Issue string       `json:"issue,omitempty"`
	Five  *CodexWindow `json:"five,omitempty"`
	Week  *CodexWindow `json:"week,omitempty"`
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

func codexDue(cx Codex, now time.Time) bool {
	if age := now.Sub(time.Unix(0, cx.Checked)); age < 0 || age >= codexEvery {
		return true
	}
	for _, a := range cx.Accounts {
		if a.Usage != nil && now.Sub(time.Unix(0, a.Usage.At)) >= codexEvery {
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
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return fmt.Errorf("cache dir: %w", err)
	}
	lock, err := os.OpenFile(codexCache+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("codex lock: %w", err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("codex lock: %w", err)
	}
	cx := readCodex()
	change(&cx)
	tmp, err := os.CreateTemp(cacheDir, "codex-*.json")
	if err != nil {
		return fmt.Errorf("codex cache: %w", err)
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(cx)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), codexCache)
	}
	if err != nil {
		return fmt.Errorf("codex cache: %w", err)
	}
	return nil
}

// Carry forward only fresh usage for the same identity. Reserve each due
// request before releasing the lock, including attempts that may later fail.
func (cx *Codex) reserve(previous Codex, wake bool, now time.Time) []string {
	cx.Checked = now.UnixNano()
	old := make(map[string]*CodexUsage)
	for _, a := range previous.Accounts {
		old[a.ID] = a.Usage
	}
	var ids []string
	for i, a := range cx.Accounts {
		if a.Issue != "" {
			continue
		}
		if u := old[a.ID]; u != nil && !wake {
			if age := now.Sub(time.Unix(0, u.At)); age >= 0 && age < codexEvery {
				cx.Accounts[i].Usage = u
				continue
			}
		}
		ids = append(ids, a.ID)
		cx.Accounts[i].Usage = &CodexUsage{At: cx.Checked, Issue: "updating…"}
	}
	return ids
}

// Merge usage only, never an old account list or default. A newer wake,
// removal, or login wins over a slow reply.
func (cx *Codex) finish(at int64, result Codex) {
	for i, a := range cx.Accounts {
		if a.Usage == nil || a.Usage.At != at {
			continue
		}
		u := &CodexUsage{At: at, Issue: "usage unavailable"}
		for _, r := range result.Accounts {
			if r.ID == a.ID && r.Usage != nil {
				u = r.Usage
				u.At = at
				break
			}
		}
		cx.Accounts[i].Usage = u
	}
}

func refreshCodex(wake bool, switchID string) error {
	var ids []string
	var at int64
	var problem error
	err := updateCodex(func(cx *Codex) {
		old := *cx
		if switchID != "" {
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
		ids = cx.reserve(old, wake, time.Now())
		at = cx.Checked
	})
	if err != nil {
		// A successful Pi write followed by a cache failure must not leave the old default on screen.
		_ = os.Remove(codexCache)
		sketchybar("--set", "net", "label=CX cache unavailable", "label.drawing=on")
		return err
	}
	redraw()
	if len(ids) == 0 {
		return problem
	}
	result, fetchErr := piAccounts("usage", ids...)
	err = updateCodex(func(cx *Codex) { cx.finish(at, result) })
	redraw()
	return errors.Join(problem, fetchErr, err)
}
