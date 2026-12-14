package main

import (
	"flag"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Run the helpers with all their package-level paths rooted in a temporary HOME.
func TestPopupRedrawOrdering(t *testing.T) {
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const bar = `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == --remove || "$2" == net.row.qr || "$3" == popup.drawing=off ]]; then
  "$NET_TEST" -test.run='^TestPopupSubmission$' -- popup-fixture "$1"
fi
printf '%s\n' "$*" >> "$HOME/bar"
`
	if err := os.WriteFile(filepath.Join(dir, "sketchybar"), []byte(bar), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestPopupInterleaving$", "--", "popup-fixture")
	cmd.Env = []string{"HOME=" + dir, "PATH=" + dir + ":/usr/bin:/bin", "NET_TEST=" + exe}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("popup helper: %v\n%s", err, out)
	}
}

func popupLocked(t *testing.T) bool {
	t.Helper()
	lock, err := os.OpenFile(popupFlag+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	lock.Close()
	if err != nil && err != syscall.EWOULDBLOCK {
		t.Fatal(err)
	}
	return err == syscall.EWOULDBLOCK
}

type pairingReply struct{ t *testing.T }

func (p pairingReply) RoundTrip(*http.Request) (*http.Response, error) {
	if popupLocked(p.t) {
		p.t.Error("pairing request held the popup lock")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"rows":["1"]}`))}, nil
}

// At the point SketchyBar would apply a rebuild, try to deliver the QR first.
// If the rebuild owns the lock, the parent delivers it just after it returns.
func TestPopupSubmission(t *testing.T) {
	if flag.Arg(0) != "popup-fixture" || os.Getenv("NET_TEST") == "" || popupLocked(t) {
		return
	}
	if err := os.WriteFile(filepath.Join(home, "unlocked"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if flag.Arg(1) == "--remove" && QRSide() == 0 {
		http.DefaultTransport = pairingReply{t}
		if err := makeQR("open"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPopupInterleaving(t *testing.T) {
	if flag.Arg(0) != "popup-fixture" || os.Getenv("NET_TEST") == "" {
		return
	}
	http.DefaultTransport = pairingReply{t}
	c := map[string]string{}
	for _, name := range themeVars {
		c[name] = name
	}
	if err := writeState(State{Online: true, Colors: c}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(guiState), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, value := range map[string]string{popupFlag: "open", qrWant: "", guiState: `{"port":1,"token":"test","csrf":"test"}`} {
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	week := 55.0
	cx := Codex{Checked: now.UnixNano(), Accounts: []CodexAccount{{
		Name: "Pi login", Active: true, ID: strings.Repeat("a", 64),
		Usage: &CodexUsage{At: now.UnixNano(), Week: &CodexWindow{Used: &week}},
	}}}
	if err := writeAccountCache(codexCache, cx); err != nil {
		t.Fatal(err)
	}
	if err := writeAccountCache(claudeCache, accountsOf(t, `[{"num":10,"email":"work@example.com","usage":{"seven_day":{"utilization":89}}}]`)); err != nil {
		t.Fatal(err)
	}
	redraw()
	updateBar(func() { drawCountdownsLocked(c, time.Now()) })
	if QRSide() == 0 {
		if err := makeQR("open"); err != nil {
			t.Fatal(err)
		}
	}
	bar := filepath.Join(home, "bar")
	log, err := os.ReadFile(bar)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	if !strings.Contains(string(log), "label=Remote QR…") || !strings.Contains(lines[len(lines)-1], "background.image="+qrFile) {
		t.Errorf("rebuild masked the published QR: %s", log)
	}
	_, rest, _ := strings.Cut(string(log), "--remove")
	for _, want := range []string{"label=Straw Net", "label=Remote QR…", "label=Open Straw Net",
		"label=CC Switch · Claude", "icon=○ #10", " claude switch 10", "label=Open ccswitch dashboard",
		"label=Pi Accounts · Codex", "label=● Default for new Pi sessions", "icon=●  #1", " codex switch " + cx.Accounts[0].ID} {
		var ok bool
		if _, rest, ok = strings.Cut(rest, want); !ok {
			t.Errorf("missing or misplaced %q in popup: %s", want, log)
			break
		}
	}
	for _, want := range []string{"label=work@example.com        7d  89%", "label=Pi login                7d  55%"} {
		if strings.Count(string(log), want) != 2 {
			t.Errorf("expected %q at open and countdown", want)
		}
	}
	closePopup()
	redraw()
	if err := makeQR("open"); err != nil {
		t.Fatal(err)
	}
	log, err = os.ReadFile(bar)
	if err != nil || !strings.Contains(string(log), "popup.drawing=off") || strings.Count(string(log), "--remove") != 2 || popupOpen() || qrProps(c) != nil {
		t.Errorf("late refresh resurrected closed rows: %s, %v", log, err)
	}
	if err := os.WriteFile(popupFlag, []byte("reopened"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(qrWant, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := makeQR("open"); err != nil || QRSide() != 0 || !popupOpenAs("reopened") {
		t.Fatalf("old reply leaked into a new opening: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "unlocked")); !os.IsNotExist(err) {
		t.Error("popup mutation admitted a concurrent writer")
	}
}
