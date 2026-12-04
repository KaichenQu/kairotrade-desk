#!/bin/sh
set -eu
kairo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
export KAIRO_ROOT="$kairo_root"
exec sh "$kairo_root/scripts/go.sh" run ./cmd/notes "$@"
