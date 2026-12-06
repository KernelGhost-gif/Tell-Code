#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/assets/demos"
TMP="$(mktemp -d)"
DISPLAY_NUM=":99"
XVFB_PID=""
OPENBOX_PID=""
mkdir -p "$OUT"

cleanup() {
  if [[ -n "$OPENBOX_PID" ]]; then kill "$OPENBOX_PID" 2>/dev/null || true; fi
  if [[ -n "$XVFB_PID" ]]; then kill "$XVFB_PID" 2>/dev/null || true; fi
  rm -rf "$TMP"
}
trap cleanup EXIT

export DISPLAY="$DISPLAY_NUM"
export NO_AT_BRIDGE=1

Xvfb "$DISPLAY" -screen 0 2560x1440x24 -ac +extension RANDR >"$TMP/xvfb.log" 2>&1 &
XVFB_PID=$!
sleep 2
openbox >"$TMP/openbox.log" 2>&1 &
OPENBOX_PID=$!
sleep 2

record_demo() {
  local name="$1"
  local source="$2"
  local command1="$3"
  local second_file="$4"
  local command2="$5"
  local profile="$TMP/profile-$name"
  local log="$TMP/code-$name.log"
  local output="$OUT/$name.mp4"

  mkdir -p "$profile/User"
  cat >"$profile/User/settings.json" <<'SETTINGS'
{
  "workbench.colorTheme": "Default Dark Modern",
  "workbench.startupEditor": "none",
  "editor.fontSize": 38,
  "editor.fontWeight": "500",
  "editor.lineHeight": 1.35,
  "editor.fontFamily": "Cascadia Code, Consolas, monospace",
  "editor.minimap.enabled": false,
  "editor.wordWrap": "on",
  "terminal.integrated.fontSize": 30,
  "terminal.integrated.fontWeight": "500",
  "terminal.integrated.lineHeight": 1.3,
  "terminal.integrated.cursorStyle": "line",
  "terminal.integrated.cursorBlinking": false,
  "window.zoomLevel": 1,
  "workbench.tips.enabled": false,
  "update.mode": "none"
}
SETTINGS

  echo "==> Recording full-screen VS Code workflow: $name"
  code --no-sandbox --disable-gpu --disable-dev-shm-usage \
    --disable-extensions --disable-workspace-trust --disable-updates \
    --skip-welcome --new-window --user-data-dir="$profile" \
    "$ROOT" "$ROOT/$source" >"$log" 2>&1 &
  local code_pid=$!

  local window=""
  for _ in $(seq 1 45); do
    local largest_area=0
    for candidate in $(xdotool search --onlyvisible --class code 2>/dev/null || true); do
      geometry="$(xdotool getwindowgeometry --shell "$candidate" 2>/dev/null || true)"
      width="$(printf '%s\n' "$geometry" | awk -F= '$1 == "WIDTH" {print $2}')"
      height="$(printf '%s\n' "$geometry" | awk -F= '$1 == "HEIGHT" {print $2}')"
      if [[ "$width" =~ ^[0-9]+$ && "$height" =~ ^[0-9]+$ ]]; then
        area=$((width * height))
        if (( area > largest_area )); then
          largest_area="$area"
          window="$candidate"
        fi
      fi
    done
    if [[ -n "$window" ]]; then break; fi
    sleep 1
  done
  if [[ -z "$window" ]]; then
    cat "$log" >&2
    echo "VS Code did not create a visible editor window for $name" >&2
    return 1
  fi

  xdotool windowactivate --sync "$window" || true
  wmctrl -ir "$window" -b add,maximized_vert,maximized_horz || true
  xdotool windowmove --sync "$window" 0 0 || true
  xdotool windowsize --sync "$window" 2560 1440 || true
  sleep 2
  # Remove the secondary Chat/Copilot panel so the source and terminal get
  # the full canvas. Ctrl+Alt+B toggles VS Code's auxiliary sidebar.
  xdotool key --clearmodifiers ctrl+alt+b || true
  sleep 2

  ffmpeg -hide_banner -loglevel error -y \
    -f x11grab -framerate 25 -video_size 2560x1440 -i "$DISPLAY.0" \
    -c:v libx264 -preset veryfast -crf 21 -pix_fmt yuv420p \
    -movflags +faststart "$output" >"$TMP/ffmpeg-$name.log" 2>&1 &
  local recorder=$!

  sleep 3
  xdotool key --clearmodifiers ctrl+grave
  sleep 2
  xdotool type --clearmodifiers --delay 18 "$command1"
  xdotool key Return
  sleep 6

  xdotool key --clearmodifiers ctrl+grave
  sleep 1
  xdotool key --clearmodifiers ctrl+p
  sleep 1
  xdotool type --clearmodifiers --delay 30 "$second_file"
  xdotool key Return
  sleep 4

  xdotool key --clearmodifiers ctrl+grave
  sleep 2
  xdotool type --clearmodifiers --delay 18 "$command2"
  xdotool key Return
  sleep 6

  kill -INT "$recorder" 2>/dev/null || true
  wait "$recorder" 2>/dev/null || true

  # Close the VS Code window normally. SIGTERM-killing Electron causes a
  # crash-recovery dialog to appear in the next recording.
  xdotool windowactivate --sync "$window" 2>/dev/null || true
  xdotool key --clearmodifiers alt+F4 2>/dev/null || true
  for _ in $(seq 1 15); do
    if ! xdotool search --onlyvisible --class code 2>/dev/null | grep -q .; then break; fi
    sleep 1
  done
  wait "$code_pid" 2>/dev/null || true

  test -s "$output"
  echo "Recorded $output"
}

cd "$ROOT"
record_demo \
  "01-code-should-explain-itself" \
  "examples/hello.tell" \
  "cd \"$ROOT\" && ./releases/tell-linux-amd64 \"$ROOT/examples/hello.tell\"" \
  "examples/features.tell" \
  "cd \"$ROOT\" && ./releases/tell-linux-amd64 \"$ROOT/examples/features.tell\""

record_demo \
  "04-the-language" \
  "examples/language-core.tell" \
  "cd \"$ROOT\" && ./releases/tell-linux-amd64 \"$ROOT/examples/language-core.tell\"" \
  "examples/factorial.tell" \
  "cd \"$ROOT\" && ./releases/tell-linux-amd64 \"$ROOT/examples/factorial.tell\""

echo "Both editor-based recordings were captured from the real VS Code desktop."
