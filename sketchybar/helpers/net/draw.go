package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	// Rows added at runtime name their fonts; Hack Nerd Font has only Regular and Bold, and a
	// missing weight falls back to the system font, which lacks the Nerd Font glyphs.
	fontIcon  = "icon.font=Hack Nerd Font Mono:Bold:14.0"
	fontLabel = "label.font=Hack Nerd Font Mono:Regular:13.0"
	fontHead  = "label.font=Hack Nerd Font Mono:Bold:13.0"
)

func sketchybar(args ...string) {
	_ = exec.Command("sketchybar", args...).Run()
}

// The two numbers refer to Claude's active account and Pi's saved Codex default.
type Pill struct {
	Icon, IconColor, Label, LabelColor string
}

func PillOf(c map[string]string, accounts []Account, cx Codex, now time.Time) Pill {
	p := Pill{Icon: glyphRobot, IconColor: c["SPACE_INACTIVE"], LabelColor: c["LABEL_COLOR"]}
	if accounts != nil {
		p.Icon = glyphClaude
		var active *Account
		for i := range accounts {
			if accounts[i].Active {
				active = &accounts[i]
				break
			}
		}
		switch {
		case active == nil:
			p.IconColor, p.Label, p.LabelColor = c["RED"], "- · !", c["RED"]
		case active.Status() == "login":
			p.IconColor, p.Label, p.LabelColor = c["RED"], "#"+string(active.Num)+" · !", c["RED"]
		case active.Status() != "ok":
			p.IconColor, p.Label, p.LabelColor = c["YELLOW"], "#"+string(active.Num)+" · 7d ?", c["YELLOW"]
		default:
			p.IconColor, p.Label = c["ICON_COLOR"], fmt.Sprintf("#%s · 7d %d%%", active.Num, active.Seven())
			if t := UsageTone(c, active.Seven()); t != "" {
				p.IconColor = t
			}
		}
	}
	if label := cx.current(now).pill(now); label != "" {
		if p.Label != "" {
			p.Label += "  │  "
		}
		p.Label += label
	}
	return p
}

// Hold the same lock from the first cache read to the last SketchyBar call.
// Each event, click and feed update may come from a different process.
func updateBar(draw func()) {
	lock, err := lockCache(popupFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "net: draw:", err)
		return
	}
	defer lock.Close()
	draw()
}

func drawPill(c map[string]string) {
	p := PillOf(c, readAccounts(), readCodex(), time.Now())
	drawing := "on"
	if p.Label == "" {
		drawing = "off"
	}
	sketchybar("--set", "net", "drawing=on", "icon="+p.Icon, "icon.color="+p.IconColor,
		"label="+p.Label, "label.drawing="+drawing, "label.color="+p.LabelColor)
}

// redraw draws the pill, and the popup while it is open.
func redraw() {
	c, err := colors()
	if err != nil {
		fmt.Fprintln(os.Stderr, "net:", err)
		return
	}
	updateBar(func() {
		drawPill(c)
		if popupOpen() {
			drawPopupLocked(readState(), c)
		}
	})
}

func (cx Codex) nameWidth() int {
	width := 8
	for _, a := range cx.Accounts {
		width = max(width, len(a.Name))
	}
	return width
}

// Rebuilding the popup on each tick flickers and replaces the QR row.
func drawCountdownsLocked(c map[string]string, now time.Time) {
	var args []string
	cx := readCodex().current(now)
	width := cx.nameWidth()
	for i, a := range cx.Accounts {
		label, tone := a.label(c, width, now)
		args = append(args, "--set", fmt.Sprintf("net.row.codex.%d", i), "label="+label, "label.color="+tone)
	}
	for i, a := range readAccounts() {
		args = append(args, "--set", fmt.Sprintf("net.row.claude.%d", i), "label="+AccountLabel(a, now))
	}
	if len(args) != 0 {
		sketchybar(args...)
	}
}

// Rebuild the popup in one SketchyBar call: Codex, Straw Net while online, then Claude.
func drawPopupLocked(s State, c map[string]string) {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "net: locate binary:", err)
		return
	}
	// click_script runs through sh -c
	self := "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'"
	args := []string{"--remove", `/net\.row\..*/`}
	add := func(name string, props ...string) {
		args = append(args, "--add", "item", name, "popup.net", "--set", name,
			"background.drawing=off", "padding_left=6", "padding_right=6", fontIcon, fontLabel)
		args = append(args, props...)
	}
	heading := func(name, label string) {
		add(name, "icon.drawing=off", "label="+label, "label.color="+c["ICON_COLOR"], fontHead)
	}
	row := func(name, glyph, color, label string, props ...string) {
		add(name, append([]string{"icon=" + glyph, "icon.drawing=on", "icon.color=" + color,
			"label=" + label, "label.color=" + c["LABEL_COLOR"]}, props...)...)
	}

	now := time.Now()
	cx := readCodex().current(now)
	heading("net.row.h.codex", "Codex")
	add("net.row.h.default", "icon.drawing=off", "label=% used · ● default for new Pi sessions", "label.color="+c["SPACE_OCCUPIED"])
	width, selected := cx.nameWidth(), false
	for _, a := range cx.Accounts {
		selected = selected || a.Active
	}
	if cx.Error != "" {
		add("net.row.codex.error", "icon.drawing=off", "label="+cx.Error, "label.color="+c["RED"])
	} else if !selected && len(cx.Accounts) > 0 {
		add("net.row.codex.error", "icon.drawing=off", "label=Default missing · choose an account", "label.color="+c["YELLOW"])
	}
	for i, a := range cx.Accounts {
		mark, color := "○ ", c["SPACE_INACTIVE"]
		if a.Active {
			mark, color = "● ", c["GREEN"]
		}
		label, tone := a.label(c, width, now)
		props := []string{"label.color=" + tone}
		if codexKey.MatchString(a.ID) {
			props = append(props, "click_script="+self+" codex switch "+a.ID)
		}
		row(fmt.Sprintf("net.row.codex.%d", i), mark+strconv.Itoa(i+1), color, label, props...)
	}

	if s.Online {
		heading("net.row.h.net", "Straw Net")
		if qr := qrProps(c); qr != nil {
			add(qrItem, qr...)
		}
		if s.Head != "" {
			row("net.row.tell", glyphMessage, c["ICON_COLOR"], "Message the head tower…", "click_script="+self+" tell")
		}
		row("net.row.gui", glyphOpen, c["ICON_COLOR"], "Open Straw Net", "click_script="+self+" gui")
	}

	if accounts := readAccounts(); accounts != nil {
		heading("net.row.h.claude", "Claude")
		for i, a := range accounts {
			mark, markColor := "○ ", c["SPACE_INACTIVE"]
			if a.Active {
				mark, markColor = "● ", c["GREEN"]
			}
			text := c["LABEL_COLOR"]
			switch a.Status() {
			case "login":
				text = c["RED"]
			case "limited", "unavailable":
				text = c["YELLOW"]
			default:
				if t := UsageTone(c, a.Seven()); t != "" {
					text = t
				}
			}
			props := []string{"icon=" + mark + "#" + string(a.Num), "icon.drawing=on", "icon.color=" + markColor,
				"label=" + AccountLabel(a, now), "label.color=" + text}
			// click_script runs through sh -c: only an account number goes into it
			if accountNum.MatchString(string(a.Num)) {
				props = append(props, "click_script="+self+" claude switch "+string(a.Num))
			}
			add(fmt.Sprintf("net.row.claude.%d", i), props...)
		}
		row("net.row.dashboard", glyphDashboard, c["ICON_COLOR"], "Open ccswitch dashboard",
			"label.color="+c["SPACE_INACTIVE"], "click_script="+self+" claude dashboard")
	}
	sketchybar(args...)
}

func popupOpen() bool {
	_, err := os.Stat(popupFlag)
	return err == nil
}

// popupOpenAs reports whether the popup is open, and is still the opening that wrote nonce.
func popupOpenAs(nonce string) bool {
	b, err := os.ReadFile(popupFlag)
	return err == nil && string(b) == nonce
}

func closePopup() {
	updateBar(closePopupLocked)
}

func closePopupLocked() {
	// The QR's pairing code stays valid for ten minutes, so it leaves with the popup
	sketchybar("--set", "net", "popup.drawing=off", "--remove", `/net\.row\..*/`)
	_ = os.Remove(popupFlag)
	clearQR()
}

// Toggle from cache, releasing the lock before checking Pi, ccswitch or the tailnet.
func toggleCached() (string, bool, error) {
	lock, err := lockCache(popupFlag)
	if err != nil {
		return "", false, fmt.Errorf("popup lock: %w", err)
	}
	defer lock.Close()
	if popupOpen() {
		closePopupLocked()
		return "", false, nil
	}
	clearQR() // a QR from an earlier opening may be used up or expired
	c, err := colors()
	if err != nil {
		return "", false, err
	}
	s := readState()
	// Each opening gets its own nonce, so a QR request from an earlier opening cannot draw into this one
	nonce := strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := os.WriteFile(popupFlag, []byte(nonce), 0o600); err != nil {
		return "", false, fmt.Errorf("popup flag: %w", err)
	}
	drawPopupLocked(s, c)
	sketchybar("--set", "net", "popup.drawing=on")
	return nonce, s.Online, nil
}

func toggle() error {
	nonce, online, err := toggleCached()
	if err != nil || nonce == "" {
		return err
	}
	accounts := make(chan error, 1)
	go func() { accounts <- refreshAccounts(false, true) }()
	if online && tailnetUp() {
		var wanted bool
		if wanted, err = requestQR(nonce); wanted {
			err = makeQR(nonce)
		}
	}
	return errors.Join(err, <-accounts)
}

// setBorder turns the focus border orange while a unit waits. It is skipped when JankyBorders
// is not running, because `borders` with arguments would start a new instance in the foreground.
func setBorder(c map[string]string, waiting bool, current string) string {
	want := c["BORDER_ACTIVE_COLOR"]
	if waiting {
		want = c["ORANGE"]
	}
	if want == current {
		return current
	}
	if exec.Command("pgrep", "-x", "borders").Run() != nil {
		return current
	}
	if exec.Command("borders", "active_color="+want).Run() != nil {
		return current
	}
	return want
}
