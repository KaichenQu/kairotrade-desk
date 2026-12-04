#!/bin/sh
set -eu
kairo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$kairo_root/.bin"
sh "$kairo_root/scripts/go.sh" build -trimpath -o "$kairo_root/.bin/kairotrade" ./cmd/kairotrade
export KAIRO_ROOT="$kairo_root"
exec "$kairo_root/.bin/kairotrade"
