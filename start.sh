#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DATA_DIR="${DATA_DIR:-$ROOT_DIR/data}"
LISTEN="${LISTEN:-127.0.0.1:18080}"
ADMIN_USER="${ADMIN_USER:-admin}"
BIN="$ROOT_DIR/bin/realmdeck-linux-amd64"

REBUILD=0
if [[ "${1:-}" == "--rebuild" ]]; then
  REBUILD=1
fi

if [[ "$REBUILD" -eq 1 || ! -x "$BIN" ]]; then
  echo "Building RealmDeck frontend and Linux binary..."
  (
    cd "$ROOT_DIR/web"
    [[ -d node_modules ]] || pnpm install --frozen-lockfile
    pnpm build
  )
  mkdir -p "$ROOT_DIR/bin"
  CGO_ENABLED=0 go build -tags embed_ui -o "$BIN" "$ROOT_DIR/cmd/realmdeck"
  chmod +x "$BIN"
fi

STATUS_OUT="$("$BIN" --data-dir "$DATA_DIR" status)"
if [[ "$STATUS_OUT" =~ users=0($|[[:space:]]) ]]; then
  echo "First launch detected: initialize admin user '$ADMIN_USER' (password >= 8 chars)."
  while true; do
    read -r -s -p "Enter admin password: " PW
    echo
    if [[ ${#PW} -ge 8 ]]; then
      printf '%s\n' "$PW" | "$BIN" --data-dir "$DATA_DIR" init-admin --username "$ADMIN_USER"
      unset PW
      break
    fi
    echo "Password must be at least 8 characters." >&2
  done
fi

echo "RealmDeck starting at http://$LISTEN (data dir: $DATA_DIR)"
exec "$BIN" --data-dir "$DATA_DIR" serve --listen "$LISTEN"
