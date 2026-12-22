#!/bin/bash

set -euo pipefail

PROJECT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CONFIG_FILE="$PROJECT_DIR/.aerospace.toml"

expected_startup_layout="after-startup-command = ['layout --workspace Q --root h_tiles', 'exec-and-forget ~/dotfiles-macos/bin/aerospace-monitors reset']"

if ! grep -Fqx "$expected_startup_layout" "$CONFIG_FILE"; then
    echo "FAIL: AeroSpace startup must force Q to h_tiles, then place workspaces on monitors" >&2
    exit 1
fi

echo "PASS: AeroSpace startup layout contract"

# persistent-workspaces is the single workspace list: every entry needs a focus
# binding and a move binding, and SketchyBar reads it
workspaces=$(grep -m1 '^persistent-workspaces' "$CONFIG_FILE" | grep -oE '"[^"]+"' | tr -d '"')
if [[ -z "$workspaces" ]]; then
    echo "FAIL: persistent-workspaces is missing or empty" >&2
    exit 1
fi

for ws in $workspaces; do
    key=$(tr '[:upper:]' '[:lower:]' <<<"$ws")
    for line in "alt-$key = 'workspace $ws'" "alt-shift-$key = 'move-node-to-workspace $ws'"; do
        if ! grep -Fq "$line" "$CONFIG_FILE"; then
            echo "FAIL: workspace $ws has no binding: $line" >&2
            exit 1
        fi
    done
done

SPACES_ITEM="$PROJECT_DIR/sketchybar/items/spaces.sh"
if grep -Eq '^WORKSPACES=\("' "$SPACES_ITEM" || ! grep -Fq 'persistent-workspaces' "$SPACES_ITEM"; then
    echo "FAIL: sketchybar spaces must read persistent-workspaces instead of hard-coding them" >&2
    exit 1
fi

echo "PASS: AeroSpace workspace list contract"

# Monitor placement: AeroSpace refuses to move a force-assigned workspace, so the
# swap needs none; bin/aerospace-monitors keeps the default placement instead
MONITORS_BIN="$PROJECT_DIR/bin/aerospace-monitors"
if grep -Fq '[workspace-to-monitor-force-assignment]' "$CONFIG_FILE"; then
    echo "FAIL: workspace-to-monitor-force-assignment blocks the monitor swap" >&2
    exit 1
fi
for line in "alt-shift-tab = 'exec-and-forget ~/dotfiles-macos/bin/aerospace-monitors swap'" \
    "m = ['exec-and-forget ~/dotfiles-macos/bin/aerospace-monitors reset', 'mode main']"; do
    if ! grep -Fq "$line" "$CONFIG_FILE"; then
        echo "FAIL: missing monitor binding: $line" >&2
        exit 1
    fi
done
if [[ ! -x "$MONITORS_BIN" ]] || ! bash -n "$MONITORS_BIN"; then
    echo "FAIL: bin/aerospace-monitors is missing, not executable, or not valid bash" >&2
    exit 1
fi

echo "PASS: AeroSpace monitor placement contract"

# The mode indicator is driven by on-mode-changed, not per-binding triggers
if ! grep -Fqx "on-mode-changed = ['exec-and-forget sketchybar --trigger aerospace_mode_change']" "$CONFIG_FILE" \
    || grep -Fq 'aerospace_mode_change MODE=' "$CONFIG_FILE"; then
    echo "FAIL: mode changes must notify SketchyBar only through on-mode-changed" >&2
    exit 1
fi

echo "PASS: AeroSpace mode callback contract"

# The Straw Boss net: alt-w and alt-shift-w run the helper install.sh builds, and the GUI
# installed as a Chrome app is a separate app that goes to workspace A
NET_HELPER='~/.config/sketchybar/helpers/bin/net'
for line in "alt-w = 'exec-and-forget $NET_HELPER next'" "alt-shift-w = 'exec-and-forget $NET_HELPER gui'"; do
    if ! grep -Fq "$line" "$CONFIG_FILE"; then
        echo "FAIL: missing net binding: $line" >&2
        exit 1
    fi
done
if ! grep -A1 -F "if.app-name-regex-substring = '^Straw Net\$'" "$CONFIG_FILE" | grep -Fq "run = 'move-node-to-workspace A'"; then
    echo "FAIL: the Straw Net app is not sent to workspace A" >&2
    exit 1
fi
if ! grep -Fq 'icon_map.sh' "$PROJECT_DIR/sketchybar/plugins/aerospace.sh" \
    || ! grep -Fq '.cache/sketchybar/notch' "$PROJECT_DIR/sketchybar/plugins/aerospace.sh"; then
    echo "FAIL: workspace app icons must stay clear of the notch" >&2
    exit 1
fi
if ! grep -Eq '"ego lite"\) icon_result=":[a-z_]+:"' "$PROJECT_DIR/sketchybar/plugins/aerospace.sh"; then
    echo "FAIL: ego lite has no workspace icon" >&2
    exit 1
fi

echo "PASS: AeroSpace Straw Boss net contract"
