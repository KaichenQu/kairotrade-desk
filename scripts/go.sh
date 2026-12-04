#!/bin/sh
set -eu
kairo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
if [ -n "${KAIRO_GO:-}" ]; then
  kairo_go=$KAIRO_GO
elif command -v go >/dev/null 2>&1; then
  kairo_go=$(command -v go)
else
  kairo_go=$kairo_root/.tools/go/bin/go
fi
if [ ! -x "$kairo_go" ]; then
  echo 'Go 1.25 or newer is required. Install Go or set KAIRO_GO to its executable.' >&2
  exit 1
fi
export GOPATH="${GOPATH:-$kairo_root/.cache/go}"
export GOCACHE="${GOCACHE:-$kairo_root/.cache/go-build}"
export GOMODCACHE="${GOMODCACHE:-$kairo_root/.cache/go-mod}"
cd "$kairo_root"
exec "$kairo_go" "$@"
