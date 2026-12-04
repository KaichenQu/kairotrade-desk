#!/bin/sh
set -eu
kairo_cli_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$kairo_cli_root/.bin"
exec sh "$kairo_cli_root/scripts/go.sh" build -trimpath -o "$kairo_cli_root/.bin/kairo" ./cmd/kairo
