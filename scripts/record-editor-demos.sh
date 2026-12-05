#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "\${BASH_SOURCE[0]}")/.." && pwd)"
OUT="$ROOT/assets/demos"
TMP="$(mktemp -d)"
DISPLAY_NUM=":99"
XVFB_PID=""
OPENBOX_PID=""
mkdir -p "$OUT"
cleanup() {
  [[ -n "$OPENBOX_PID" ]] && kill "$OPENBOX_PID" 2>/dev/null || true
  [[ -n "$XVFB_PID" ]] && kill "$XVFB_PID" 2>/dev/null || true
  rm -rf "$TMP"
}
trap cleanup EXIT
export DISPLAY="$DISPLAY_NUM" NO_AT_BRIDGE=1
Xvfb "$DISPLAY" -screen 0 2560x1440x24 -ac +extension RANDR >"$TMP/xvfb.log" 2>&1 &
XVFB_PID=$!
sleep 2
openbox >"$TMP/openbox.log" 2>&1 &
OPENBOX_PID=$!
sleep 2

record_demo() {
  local name="$1" source="$2" command1="$3" second_file="$4" command2="$5"
  local profile="$TMP/profile-$name" log="$TMP/code-$name.log" output="$OUT/$name.mp4"
  echo "==> Recording VS Code editor session: $name"
  code --no-sandbox --disable-gpu --disable-dev-shm-usage --disable-extensions \
    --disable-workspace-trust --disable-updates --skip-welcome --new-window \
    --user-data-dir="$profile" "$ROOT/$source" >"$log" 2>&1 &
  local code_pid=$!
  local window=""
  for _ in $(seq 1 45); do
    window="$(xdotool search --onlyvisible --class code 2>/dev/null | tail -n 1 || true)"
    [[ -n "$window" ]] && break
    sleep 1
  done
  if [[ -z "$window" ]]; then cat "$log" >&2; return 1; fi
  wmctrl -ir "$window" -b add,maximized_vert,maximized_horz || true
  xdotool windowactivate --sync "$window" || true
  sleep 3
  ffmpeg -hide_banner -loglevel error -y -f x11grab -framerate 25 \
    -video_size 2560x1440 -i "$DISPLAY.0" -c:v libx264 -preset veryfast \
    -crf 21 -pix_fmt yuv420p -movflags +faststart "$output" \
    >"$TMP/ffmpeg-$name.log" 2>&1 &
  local recorder=$!
  sleep 3
  xdotool key --clearmodifiers ctrl+grave
  sleep 2
  xdotool type --clearmodifiers --delay 18 "$command1"
  xdotool key Return
  sleep 5
  xdotool key --clearmodifiers ctrl+grave
  sleep 1
  xdotool key --clearmodifiers ctrl+p
  sleep 1
  xdotool type --clearmodifiers --delay 35 "$second_file"
  xdotool key Return
  sleep 4
  xdotool key --clearmodifiers ctrl+grave
  sleep 2
  xdotool type --clearmodifiers --delay 18 "$command2"
  xdotool key Return
  sleep 5
  kill -INT "$recorder" 2>/dev/null || true
  wait "$recorder" 2>/dev/null || true
  kill "$code_pid" 2>/dev/null || true
  pkill -f "$profile" 2>/dev/null || true
  sleep 2
  test -s "$output"
}

cd "$ROOT"
record_demo "01-code-should-explain-itself" "examples/hello.tell" \
  "./releases/tell-linux-amd64 examples/hello.tell" "features.tell" \
  "./releases/tell-linux-amd64 examples/features.tell"
record_demo "04-the-language" "examples/language-core.tell" \
  "./releases/tell-linux-amd64 examples/language-core.tell" "factorial.tell" \
  "./releases/tell-linux-amd64 examples/factorial.tell"
echo "VS Code recordings complete."
