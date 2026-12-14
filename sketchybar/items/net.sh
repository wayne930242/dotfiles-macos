#!/usr/bin/env bash

# shellcheck disable=SC1091
source "$CONFIG_DIR/colors.sh"

# helpers/bin/net (built by install.sh) redraws the pill every 30 s from cached usage.
# Claude's number is the active ccswitch account. CX is Pi's default for new sessions.
NET="$CONFIG_DIR/helpers/bin/net"

# padding_left=0: two items' paddings put 8 pt between them, while the status bracket ends
# 4 pt from its neighbours; dropping this side keeps the gap the same.
sketchybar --add item net right \
           --set net \
                 padding_left=0 \
                 icon="󰚩" \
                 icon.color="$SPACE_INACTIVE" \
                 icon.font="$FONT:Bold:14.0" \
                 label.font="$FONT:Regular:13.0" \
                 update_freq=30 \
                 updates=on \
                 icon.padding_left=10 \
                 icon.padding_right=6 \
                 label.drawing=off \
                 drawing=off \
                 label.padding_left=0 \
                 label.padding_right=10 \
                 background.color="$PILL_BACKGROUND" \
                 background.corner_radius=8 \
                 background.height=32 \
                 background.border_width=1 \
                 background.border_color="$PILL_BORDER" \
                 background.drawing=on \
                 popup.align=right \
                 popup.y_offset=4 \
                 popup.height=24 \
                 script="$NET event" \
                 click_script="$NET toggle" \
           --subscribe net system_woke mouse.exited.global
