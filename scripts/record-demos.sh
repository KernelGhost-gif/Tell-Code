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
if [[ -z "$VERSION" ]]; then
  echo "Could not read Tell version from tell/__init__.py" >&2
  exit 1
fi

echo "==> Testing and building the native Tell runtime ($VERSION)"
(
  cd "$ROOT/native"
  PACKAGES=(
    ./cmd/tell
    ./internal/ast
    ./internal/bytecode
    ./internal/compiler
    ./internal/diagnostic
    ./internal/lexer
    ./internal/optimizer
    ./internal/parser
    ./internal/pipeline
    ./internal/semantic
    ./internal/types
  )
  go test "${PACKAGES[@]}"
  go vet "${PACKAGES[@]}"
  go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o "$TELL" ./cmd/tell
)
chmod +x "$TELL"

echo "==> Smoke-testing the exact programs shown in the README recordings"
"$TELL" --version | tee "$TMP/version.txt"
grep -F "Tell $VERSION" "$TMP/version.txt"

programs=(
  examples/hello.tell
  examples/features.tell
  examples/language-core.tell
  examples/factorial.tell
  examples/sets.tell
  examples/tuples.tell
  examples/modules.tell
  examples/compiled-objects.tell
)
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

"$TELL" --typed --engine jit --jit-stats native/examples/jit-numeric.tell \
  >"$TMP/jit-stdout.txt" 2>"$TMP/jit-stderr.txt"
grep -Fx "24" "$TMP/jit-stdout.txt"
grep -F "JIT compiled" "$TMP/jit-stderr.txt"

printf 'Let developer be "Ada".\nSay "Hello, {developer}.".\n6 * 7\n:help\n:exit\n' \
  | "$TELL" repl | tee "$TMP/repl.txt"
grep -F "Hello, Ada." "$TMP/repl.txt"
grep -F "42" "$TMP/repl.txt"

test -s "$ROOT/TellC/README.md"
test -s "$ROOT/studio/README.md"
test -s "$ROOT/docs/LANGUAGE_SPECIFICATION.md"
test -s "$ROOT/docs/ENGINEERING_AUDIT.md"
test -s "$ROOT/LICENSE"
test -s "$ROOT/THIRD_PARTY_NOTICES.txt"

echo "==> Recording 13 separate README section videos with VHS"
VHS_IMAGE="${VHS_IMAGE:-ghcr.io/charmbracelet/vhs:latest}"
docker pull "$VHS_IMAGE"

# Delete the previous four-demo set before writing the complete 13-section set.
rm -f "$OUT"/*
for tape in demos/tapes/*.tape; do
  docker run --rm -v "$ROOT:/vhs" -w /vhs "$VHS_IMAGE" "$tape"
done

echo "==> Deriving GIF previews and verifying every MP4 master"
expected=13
actual="$(find "$OUT" -maxdepth 1 -type f -name '*.mp4' | wc -l | tr -d ' ')"
if [[ "$actual" != "$expected" ]]; then
  echo "Expected $expected MP4 files, found $actual" >&2
  exit 1
fi

for mp4 in "$OUT"/*.mp4; do
  name="$(basename "${mp4%.mp4}")"
  ffmpeg -hide_banner -loglevel error -y -i "$mp4" \
    -filter_complex "fps=12,scale=960:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=112:stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=3" \
    -loop 0 "$OUT/$name.gif"
  dimensions="$(ffprobe -v error -select_streams v:0 -show_entries stream=width,height -of csv=s=x:p=0 "$mp4")"
  rate="$(ffprobe -v error -select_streams v:0 -show_entries stream=avg_frame_rate -of default=noprint_wrappers=1:nokey=1 "$mp4")"
  if [[ "$dimensions" != "2560x1440" ]]; then
    echo "Unexpected dimensions for $name.mp4: $dimensions" >&2
    exit 1
  fi
  if [[ "$rate" != "25/1" ]]; then
    echo "Unexpected average frame rate for $name.mp4: $rate (expected 25/1)" >&2
    exit 1
  fi
  test -s "$mp4"
  test -s "$OUT/$name.gif"
  printf 'Verified %-42s %s @ %s fps\n' "$name.mp4" "$dimensions" "$rate"
done

echo "All 13 README heading demos were recorded and verified."
