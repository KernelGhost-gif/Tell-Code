#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

TELL="$ROOT/releases/tell-linux-amd64"
OUT="$ROOT/assets/demos"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

mkdir -p "$ROOT/releases" "$OUT"

VERSION="$(sed -n 's/^__version__ = "\([^"]*\)"/\1/p' "$ROOT/tell/__init__.py")"
if [[ -z "$VERSION" ]]; then
  echo "Could not read Tell version from tell/__init__.py" >&2
  exit 1
fi

echo "==> Testing and building the native Tell runtime ($VERSION)"
(
  cd "$ROOT/native"
  go test ./cmd/tell ./internal/ast ./internal/bytecode ./internal/compiler ./internal/diagnostic ./internal/lexer ./internal/optimizer ./internal/parser ./internal/pipeline ./internal/semantic ./internal/types
  go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o "$TELL" ./cmd/tell
)
chmod +x "$TELL"

echo "==> Verifying every feature shown in the recordings"
"$TELL" --version | tee "$TMP/version.txt"
grep -F "Tell $VERSION" "$TMP/version.txt"

"$TELL" examples/hello.tell | tee "$TMP/hello.txt"
grep -F "Welcome, Avery." "$TMP/hello.txt"

"$TELL" examples/features.tell | tee "$TMP/features.txt"
grep -F "Average review time:" "$TMP/features.txt"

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
grep -Fx "42" "$TMP/repl.txt"

echo "==> Recording real terminal sessions with VHS"
VHS_IMAGE="${VHS_IMAGE:-ghcr.io/charmbracelet/vhs:latest}"
docker pull "$VHS_IMAGE"
for tape in \
  demos/tapes/01-first-run.tape \
  demos/tapes/02-development-loop.tape \
  demos/tapes/03-interactive-repl.tape \
  demos/tapes/04-native-jit.tape; do
  docker run --rm -v "$ROOT:/vhs" -w /vhs "$VHS_IMAGE" "$tape"
done

echo "==> Creating lightweight README previews from the MP4 masters"
for name in 01-first-run 02-development-loop 03-interactive-repl 04-native-jit; do
  ffmpeg -hide_banner -loglevel error -y -i "$OUT/$name.mp4" \
    -filter_complex "fps=12,scale=960:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=112:stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=3" \
    -loop 0 "$OUT/$name.gif"
  dimensions="$(ffprobe -v error -select_streams v:0 -show_entries stream=width,height -of csv=s=x:p=0 "$OUT/$name.mp4")"
  if [[ "$dimensions" != "2560x1440" ]]; then
    echo "Unexpected video dimensions for $name: $dimensions" >&2
    exit 1
  fi
  test -s "$OUT/$name.mp4"
  test -s "$OUT/$name.gif"
  printf 'Verified %-24s %s\n' "$name.mp4" "$dimensions"
done

echo "All four live Tell demos were recorded and verified."
