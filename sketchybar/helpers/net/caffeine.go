package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Caffeine accounts for every caffeinate, the CLI's own or an agent's.
type Caffeine struct {
	On        bool
	Unlimited bool          // some caffeinate has no timeout
	Left      time.Duration // the longest timeout left, when none is unlimited
	PIDs      []int
}

var (
	assertionHead = regexp.MustCompile(`^\s*pid (\d+)\(([^)]*)\): \[[^]]*\] \S+ (\w+)`)
	timeoutLine   = regexp.MustCompile(`Timeout will fire in (\d+) secs`)
)

// ParseCaffeine reads `pmset -g assertions`: each caffeinate's sleep assertions and their timeouts.
func ParseCaffeine(out string) Caffeine {
	timeouts := map[int]int{} // pid → longest timeout in seconds; -1 for none
	pid, isCaf := 0, false
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if m := assertionHead.FindStringSubmatch(line); m != nil {
			pid, _ = strconv.Atoi(m[1])
			isCaf = m[2] == "caffeinate" && strings.HasPrefix(m[3], "Prevent")
			if isCaf {
				if _, ok := timeouts[pid]; !ok {
					timeouts[pid] = -1
				}
			}
			continue
		}
		if m := timeoutLine.FindStringSubmatch(line); m != nil && isCaf {
			secs, _ := strconv.Atoi(m[1])
			if timeouts[pid] == -1 || secs > timeouts[pid] {
				timeouts[pid] = secs
			}
		}
	}
	var c Caffeine
	longest := 0
	for p, secs := range timeouts {
		c.PIDs = append(c.PIDs, p)
		if secs < 0 {
			c.Unlimited = true
		} else if secs > longest {
			longest = secs
		}
	}
	slices.Sort(c.PIDs)
	c.On = len(c.PIDs) > 0
	if c.On && !c.Unlimited {
		c.Left = time.Duration(longest) * time.Second
	}
	return c
}

func readCaffeine() Caffeine {
	out, err := exec.Command("pmset", "-g", "assertions").Output()
	if err != nil {
		return Caffeine{}
	}
	return ParseCaffeine(string(out))
}

// stopCaffeine ends every caffeinate of this user, an agent's too: off means the Mac may sleep.
func stopCaffeine() {
	_ = os.Remove(caffeinePID)
	pids := readCaffeine().PIDs
	if out, err := exec.Command("pgrep", "-x", "-U", strconv.Itoa(os.Getuid()), "caffeinate").Output(); err == nil {
		for _, f := range strings.Fields(string(out)) {
			if p, err := strconv.Atoi(f); err == nil && !slices.Contains(pids, p) {
				pids = append(pids, p)
			}
		}
	}
	for _, p := range pids {
		_ = syscall.Kill(p, syscall.SIGTERM)
	}
	// pmset drops a released assertion a moment after its process ends
	for range 20 {
		if !readCaffeine().On {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// The CLI's own caffeinate, so a new duration replaces it and leaves agents' alone
var caffeinePID = filepath.Join(cacheDir, "caffeine.pid")

// stopOwnCaffeine ends the caffeinate the CLI started last, when that PID still is a caffeinate.
func stopOwnCaffeine() {
	b, err := os.ReadFile(caffeinePID)
	_ = os.Remove(caffeinePID)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return
	}
	// A PID can be reused once its process ends: kill only a caffeinate
	if out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output(); err != nil || filepath.Base(strings.TrimSpace(string(out))) != "caffeinate" {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for range 20 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// startCaffeine replaces the CLI's own caffeinate with one for secs seconds, or until turned off when
// secs is 0; an agent's caffeinate keeps running. It keeps the display, the disks, and the system awake,
// in its own session so it outlives the command.
func startCaffeine(secs int) error {
	stopOwnCaffeine()
	args := []string{"-dims"}
	if secs > 0 {
		args = append(args, "-t", strconv.Itoa(secs))
	}
	cmd := exec.Command("caffeinate", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("caffeinate: %w", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	if err := os.MkdirAll(cacheDir, 0o700); err == nil {
		_ = os.WriteFile(caffeinePID, []byte(strconv.Itoa(pid)), 0o600)
	}
	for range 20 {
		if slices.Contains(readCaffeine().PIDs, pid) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// caffeine remains available on the CLI: toggle, off, or on SECONDS (0 for until turned off).
func caffeine(what, arg string) error {
	var err error
	switch what {
	case "toggle":
		if readCaffeine().On {
			stopCaffeine()
		} else {
			err = startCaffeine(0)
		}
	case "off":
		stopCaffeine()
	case "on":
		secs, convErr := strconv.Atoi(arg)
		if convErr != nil || secs < 0 {
			return fmt.Errorf("caffeine on: seconds, got %q", arg)
		}
		err = startCaffeine(secs)
	default:
		return fmt.Errorf("usage: caffeine toggle | off | on SECONDS")
	}
	redraw()
	return err
}
