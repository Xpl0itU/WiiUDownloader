#!/bin/sh
# Autonomous reproduction harness for issue #205 ("AppImage/Flatpak does
# not start on Arch + Hyprland / Debian 13"): the app exits silently right
# after GTK init on some hosts. This script runs a wiiudownloader binary
# across a display x renderer matrix with a fresh config per cell and
# reports which combinations die, which live, and what they printed.
#
# A cell PASSES when the app's own UI smoke mode reaches "main window
# builds" (i.e. GTK init + first window succeeded). A cell that exits
# before that marker, or with a signal, is a reproduction of the bug
# class: silent death at startup.
#
# Usage:
#   scripts/repro-205.sh /path/to/wiiudownloader [results-dir]
#
# Requirements: xvfb-run and weston (headless backend) on PATH.
# In CI (ubuntu): sudo apt-get install -y xvfb weston
set -u

BIN=${1:?usage: repro-205.sh /path/to/wiiudownloader [results-dir]}
OUT=${2:-repro-205-results}
mkdir -p "$OUT"
BIN=$(readlink -f "$BIN")

run_cell() {
    name=$1; shift
    log="$OUT/$name.log"
    rm -rf "$OUT/home-$name"
    mkdir -p "$OUT/home-$name"
    # Fresh config per cell: first-run renderer probing must not leak
    # state between cells.
    timeout 90 env HOME="$OUT/home-$name" WIIU_UI_SMOKE=1 "$@" "$BIN" >"$log" 2>&1
    rc=$?
    if grep -q 'main window builds' "$log" && ! grep -q '\[FAIL\]' "$log"; then
        verdict=PASS
    elif grep -q 'main window builds' "$log"; then
        verdict=WINDOW-OK-SMOKE-FAIL
    else
        verdict="DIED rc=$rc"
    fi
    printf '%-28s %s\n' "$name" "$verdict"
}

echo "binary: $BIN"
echo "date:   $(date -Is)"
echo

# Wayland cells share one headless weston instance.
WL_DIR=$(mktemp -d)
export XDG_RUNTIME_DIR=$WL_DIR
weston --backend=headless --socket=repro205 --idle-time=0 >"$OUT/weston.log" 2>&1 &
WESTON_PID=$!
sleep 2
if ! kill -0 "$WESTON_PID" 2>/dev/null; then
    echo "ERROR: weston died at startup; the Wayland cells cannot run. Log follows." >&2
    cat "$OUT/weston.log" >&2
    exit 1
fi

for renderer in unset cairo gl ngl; do
    if [ "$renderer" = unset ]; then
        RENV=""
    else
        RENV="GSK_RENDERER=$renderer"
    fi
    run_cell "wayland-$renderer" env WAYLAND_DISPLAY=repro205 $RENV
    run_cell "x11-$renderer" xvfb-run -a -s '-screen 0 1280x800x24' env $RENV
done

# No display at all: must fail loudly (a Gtk warning), never silently.
run_cell "nodisplay-unset" env -u DISPLAY -u WAYLAND_DISPLAY

kill $WESTON_PID 2>/dev/null
rm -rf "$WL_DIR"
echo
echo "logs: $OUT/"
