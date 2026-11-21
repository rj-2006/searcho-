#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="$REPO_ROOT/bin/searcho"
VAULT="$REPO_ROOT/demo/vault"
DEMO_HOME="$(mktemp -d -t searcho-demo.XXXXXX)"
MODE="${1:-cli}"

cleanup() {
  rm -rf "$DEMO_HOME"
}
trap cleanup EXIT

if [[ ! -x "$BIN" ]]; then
  echo "Building searcho..."
  (cd "$REPO_ROOT" && go build -o "$BIN" ./cmd/searcho)
fi

export HOME="$DEMO_HOME"

echo "=== Isolated demo config: $DEMO_HOME ==="
"$BIN" index "$VAULT"
"$BIN" stats

case "$MODE" in
  cli)
    echo "--- 1. Ranking + anchored snippet (frontmatter title & body) ---"
    "$BIN" query "quantum"

    echo "--- 2. Folder-path search ('interview' is in the folder name) ---"
    "$BIN" query "interview fencing"

    echo "--- 3. Frontmatter tag + code search ---"
    "$BIN" query "architecture"

    echo "--- 4. Multilingual Unicode (Devanagari) ---"
    "$BIN" query "नमस्ते"

    echo "Tip: run './demo/run.sh tui' for the interactive TUI or './demo/run.sh serve' for the web dashboard."
    ;;
  tui)
    exec "$BIN"
    ;;
  serve)
    ADDR="${2:-:8787}"
    exec "$BIN" serve "$ADDR"
    ;;
  *)
    echo "usage: $0 [cli|tui|serve [:addr]]" >&2
    exit 1
    ;;
esac
