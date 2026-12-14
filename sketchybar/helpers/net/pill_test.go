package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const assertions = `Assertion status system-wide:
   PreventUserIdleSystemSleep     1
Listed by owning process:
   pid 566(coreaudiod): [0x00005cf000018927] 05:20:49 PreventUserIdleSystemSleep named: "com.apple.audio.context"
	Created for PID: 773.
   pid 415(WindowServer): [0x00005a4d0009976c] 00:01:04 UserIsActive named: "tickle"
	Timeout will fire in 536 secs Action=TimeoutActionRelease
   pid 74166(caffeinate): [0x0000a4f500018669] 00:13:32 PreventUserIdleSystemSleep named: "caffeinate command-line tool"
	Details: caffeinate asserting for 19400 secs
	Timeout will fire in 18588 secs Action=TimeoutActionRelease
   pid 74166(caffeinate): [0x0000a4f50005866a] 00:13:32 PreventUserIdleDisplaySleep named: "caffeinate command-line tool"
	Timeout will fire in 18588 secs Action=TimeoutActionRelease
   pid 74166(caffeinate): [0x0000a4f50009866c] 00:13:32 UserIsActive named: "caffeinate command-line tool"
	Timeout will fire in 18590 secs Action=TimeoutActionRelease
   pid 80001(caffeinate): [0x0000a4f500018670] 00:00:10 PreventUserIdleSystemSleep named: "caffeinate command-line tool"
	Timeout will fire in 600 secs Action=TimeoutActionRelease
`

func TestParseCaffeine(t *testing.T) {
	got := ParseCaffeine(assertions)
	want := Caffeine{On: true, Left: 18588 * time.Second, PIDs: []int{74166, 80001}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseCaffeine = %+v, want %+v", got, want)
	}
	unlimited := assertions + "   pid 9(caffeinate): [0x1] 00:00:01 PreventSystemSleep named: \"caffeinate command-line tool\"\n"
	if c := ParseCaffeine(unlimited); !c.Unlimited || c.Left != 0 || len(c.PIDs) != 3 {
		t.Fatalf("a caffeinate without a timeout: %+v", c)
	}
	if c := ParseCaffeine("Listed by owning process:\n   pid 566(coreaudiod): [0x1] 05:20:49 PreventUserIdleSystemSleep named: \"x\"\n"); c.On {
		t.Fatalf("no caffeinate read as on: %+v", c)
	}
}

func TestSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "now", 45 * time.Second: "45s", 58 * time.Minute: "58m",
		2*time.Hour + 5*time.Minute: "2h05m", 34 * time.Hour: "1d10h",
	} {
		if got := Span(d); got != want {
			t.Errorf("Span(%v) = %q, want %q", d, got, want)
		}
	}
}

const ccswitchJSON = `[
 {"num":"1","email":"a@x.io","active":false,"token_state":"valid","error":null,
  "usage":{"five_hour":null,"seven_day":{"utilization":69.0,"resets_at":"2026-11-10T20:00:00.113348+00:00"}}},
 {"num":"2","email":"b@x.io","active":false,"token_state":"relogin","error":null,"usage":null},
 {"num":3,"email":"c@x.io","active":true,"token_state":"valid","error":null,
  "usage":{"seven_day":{"utilization":58.9,"resets_at":"2026-11-06T01:00:00Z"}}},
 {"num":"4","email":"d@x.io","active":false,"token_state":"valid","error":"usage: rate limited (429)","usage":null},
 {"num":"5","email":"e@x.io","active":false,"token_state":"valid","error":{"code":1},"usage":null}
]`

func accountsOf(t *testing.T, s string) []Account {
	t.Helper()
	var a []Account
	if err := json.Unmarshal([]byte(s), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAccounts(t *testing.T) {
	a := accountsOf(t, ccswitchJSON)
	var statuses []string
	for _, x := range a {
		statuses = append(statuses, x.Status())
	}
	if want := []string{"ok", "login", "ok", "limited", "unavailable"}; !reflect.DeepEqual(statuses, want) {
		t.Fatalf("statuses %v, want %v", statuses, want)
	}
	if a[2].Num != "3" || a[2].Seven() != 58 {
		t.Fatalf("num %q seven %d", a[2].Num, a[2].Seven())
	}
	now := time.Date(2026, 11, 5, 22, 0, 0, 0, time.UTC)
	if got, want := AccountLabel(a[2], now), "c@x.io                  7d  58% ↻3h00m"; got != want {
		t.Fatalf("AccountLabel = %q, want %q", got, want)
	}
	if got := AccountLabel(a[1], now); !strings.HasSuffix(got, "login needs attention") {
		t.Fatalf("login label %q", got)
	}
}

func TestPillOf(t *testing.T) {
	c := map[string]string{"RED": "r", "YELLOW": "y", "ICON_COLOR": "i", "LABEL_COLOR": "l", "SPACE_INACTIVE": "s"}
	a := accountsOf(t, ccswitchJSON)
	tests := []struct {
		name     string
		accounts []Account
		want     Pill
	}{
		{"nothing", nil, Pill{glyphRobot, "s", "", "l"}},
		{"claude", a, Pill{glyphClaude, "i", "#3 · 7d 58%", "l"}},
		{"hot", accountsOf(t, `[{"num":"1","active":true,"usage":{"seven_day":{"utilization":90}}}]`), Pill{glyphClaude, "r", "#1 · 7d 90%", "l"}},
		{"login", accountsOf(t, `[{"num":"2","active":true,"token_state":"relogin"}]`), Pill{glyphClaude, "r", "#2 · !", "r"}},
		{"no active", a[:2], Pill{glyphClaude, "r", "- · !", "r"}},
		{"no week", accountsOf(t, `[{"num":4,"active":true,"usage":{}}]`), Pill{glyphClaude, "y", "#4 · 7d ?", "y"}},
		{"no percent", accountsOf(t, `[{"num":4,"active":true,"usage":{"seven_day":{}}}]`), Pill{glyphClaude, "y", "#4 · 7d ?", "y"}},
		{"actual zero", accountsOf(t, `[{"num":4,"active":true,"usage":{"seven_day":{"utilization":0}}}]`), Pill{glyphClaude, "i", "#4 · 7d 0%", "l"}},
	}
	for _, tt := range tests {
		if got := PillOf(c, tt.accounts, Codex{}, time.Now()); got != tt.want {
			t.Errorf("%s: PillOf = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestListedAccounts(t *testing.T) {
	list := "Accounts:\n  1: a@x.io\n  3: c@x.io (active)\n"
	want := []string{"1 a@x.io false", "3 c@x.io true"}
	if got := ListedAccounts(list); !reflect.DeepEqual(got, want) {
		t.Fatalf("ListedAccounts = %v, want %v", got, want)
	}
	if got := cachedAccounts(accountsOf(t, `[{"num":"1","email":"a@x.io"},{"num":"3","email":"c@x.io","active":true}]`)); !reflect.DeepEqual(got, want) {
		t.Fatalf("cachedAccounts = %v", got)
	}
}

func TestPopupOpenAs(t *testing.T) {
	old := popupFlag
	popupFlag = filepath.Join(t.TempDir(), "flag")
	defer func() { popupFlag = old }()
	if popupOpenAs("a") {
		t.Fatal("closed popup read as open")
	}
	if err := os.WriteFile(popupFlag, []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	if popupOpenAs("a") || !popupOpenAs("b") || !popupOpen() {
		t.Fatal("an opening's nonce not told apart")
	}
}

// The CLI's PID file may name a reused PID: only a caffeinate is killed.
func TestStopOwnCaffeineSparesOthers(t *testing.T) {
	old := caffeinePID
	caffeinePID = filepath.Join(t.TempDir(), "caffeine.pid")
	defer func() { caffeinePID = old }()
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	if err := os.WriteFile(caffeinePID, []byte(strconv.Itoa(other.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	stopOwnCaffeine()
	if err := other.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("a process that is not caffeinate was killed: %v", err)
	}
	if _, err := os.Stat(caffeinePID); !os.IsNotExist(err) {
		t.Fatal("PID file kept")
	}
}
