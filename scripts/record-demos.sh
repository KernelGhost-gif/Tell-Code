#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
TELL="$ROOT/releases/tell-linux-amd64"
OUT="$ROOT/assets/demos"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$ROOT/releases" "$OUT"

VERSION="$(awk -F'"' '/^__version__ = / {print $2; exit}' "$ROOT/tell/__init__.py")"
test -n "$VERSION" || { echo "Could not read Tell version" >&2; exit 1; }

echo "==> Building and testing native Tell runtime ($VERSION)"
(
  cd native
  PACKAGES=(./cmd/tell ./internal/ast ./internal/bytecode ./internal/compiler ./internal/diagnostic ./internal/lexer ./internal/optimizer ./internal/parser ./internal/pipeline ./internal/semantic ./internal/types)
  go test "${PACKAGES[@]}"
  go vet "${PACKAGES[@]}"
  go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o "$TELL" ./cmd/tell
)
chmod +x "$TELL"

"$TELL" --version | tee "$TMP/version.txt"
grep -F "Tell $VERSION" "$TMP/version.txt"
programs=(examples/hello.tell examples/features.tell examples/language-core.tell examples/factorial.tell examples/sets.tell examples/tuples.tell examples/modules.tell examples/compiled-objects.tell)
for source in "${programs[@]}"; do
  label="$(basename "${source%.tell}")"
  "$TELL" "$source" > "$TMP/$label.out"
  test -s "$TMP/$label.out"
  printf 'PASS %s\n' "$source"
done
grep -F "Welcome, Avery." "$TMP/hello.out"
grep -F "Average review time:" "$TMP/features.out"
grep -F "Customer Operations:" "$TMP/language-core.out"
grep -F "6 factorial is" "$TMP/factorial.out"
grep -F "Canada is included in the review set:" "$TMP/sets.out"
grep -F "Change CHG-2048" "$TMP/tuples.out"
grep -F "Estimated service total:" "$TMP/modules.out"
grep -F "Escalated request SR-2048" "$TMP/compiled-objects.out"
"$TELL" check examples/features.tell
"$TELL" test examples
"$TELL" build native/examples/native-typed.tell --output "$TMP/factorial.tbc"
"$TELL" "$TMP/factorial.tbc" | tee "$TMP/bytecode.txt"
grep -Fx "120" "$TMP/bytecode.txt"
"$TELL" --typed --engine jit --jit-stats native/examples/jit-numeric.tell >"$TMP/jit-out.txt" 2>"$TMP/jit-err.txt"
grep -Fx "24" "$TMP/jit-out.txt"
grep -F "JIT compiled" "$TMP/jit-err.txt"
printf 'Let developer be "Ada".\nSay "Hello, {developer}."\n6 * 7\n:help\n:exit\n' | "$TELL" repl | tee "$TMP/repl.txt"
grep -F "Hello, Ada." "$TMP/repl.txt"
grep -F "42" "$TMP/repl.txt"
test -s TellC/README.md
test -s studio/README.md
test -s docs/LANGUAGE_SPECIFICATION.md
test -s docs/ENGINEERING_AUDIT.md
test -s LICENSE
test -s THIRD_PARTY_NOTICES.txt

echo "==> Recording the two command-line sections with VHS"
VHS_IMAGE="${VHS_IMAGE:-ghcr.io/charmbracelet/vhs:latest}"
docker pull "$VHS_IMAGE"
for name in 03-quick-start 10-build-and-test; do
  docker run --rm -v "$ROOT:/vhs" -w /vhs "$VHS_IMAGE" "demos/tapes/$name.tape"
done

echo "==> Recording two real VS Code editor sessions"
"$ROOT/scripts/record-editor-demos.sh"
echo "==> Recording nine real browser walkthroughs"
node "$ROOT/demos/browser/record-sections.cjs"

echo "==> Generating GIF previews and validating all 13 MP4 files"
expected=13
actual="$(find "$OUT" -maxdepth 1 -type f -name '*.mp4' | wc -l | tr -d ' ')"
if [[ "$actual" != "$expected" ]]; then
  echo "Expected $expected MP4 files; found $actual" >&2
  find "$OUT" -maxdepth 1 -type f -printf '%f\n' | sort >&2
  exit 1
fi
for mp4 in "$OUT"/*.mp4; do
  name="$(basename "${mp4%.mp4}")"
  ffmpeg -hide_banner -loglevel error -y -i "$mp4" \
    -filter_complex "fps=12,scale=960:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=112:stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=3" \
    -loop 0 "$OUT/$name.gif"
  rate="$(ffprobe -v error -select_streams v:0 -show_entries stream=avg_frame_rate -of default=noprint_wrappers=1:nokey=1 "$mp4")"
  if [[ "$rate" != "25/1" ]]; then
    echo "Normalizing $name.mp4 from $rate to constant 25 fps"
    normalized="$TMP/$name-normalized.mp4"
    ffmpeg -hide_banner -loglevel error -y -i "$mp4" \
      -vf "fps=25,scale=2560:1440:flags=lanczos,format=yuv420p" \
      -c:v libx264 -preset medium -crf 21 -r 25 -fps_mode cfr \
      -movflags +faststart "$normalized"
    mv "$normalized" "$mp4"
  fi
  dimensions="$(ffprobe -v error -select_streams v:0 -show_entries stream=width,height -of csv=s=x:p=0 "$mp4")"
  rate="$(ffprobe -v error -select_streams v:0 -show_entries stream=avg_frame_rate -of default=noprint_wrappers=1:nokey=1 "$mp4")"
  [[ "$dimensions" == "2560x1440" ]] || { echo "$name has dimensions $dimensions" >&2; exit 1; }
  [[ "$rate" == "25/1" ]] || { echo "$name has frame rate $rate" >&2; exit 1; }
  test -s "$OUT/$name.gif"
  printf 'Verified %-42s %s @ %s fps\n' "$name.mp4" "$dimensions" "$rate"
done
echo "Complete: 2 VS Code, 9 browser and 2 terminal recordings."
