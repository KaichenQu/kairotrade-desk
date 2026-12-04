#!/bin/sh
set -eu
kairo_package_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
kairo_package_version=${1:-0.1.3-dev}
case "$kairo_package_version" in
  ''|*[!A-Za-z0-9._-]*) echo 'Version must contain only ASCII letters, numbers, dots, underscores and hyphens.' >&2; exit 1 ;;
esac
kairo_package_output=$kairo_package_root/dist/cli/$kairo_package_version
if [ -e "$kairo_package_output" ]; then
  echo "Output already exists: $kairo_package_output. Choose a new version or remove it explicitly." >&2
  exit 1
fi
mkdir -p "$kairo_package_output"
kairo_package_scratch=$(mktemp -d)
trap 'rm -rf "$kairo_package_scratch"' EXIT HUP INT TERM
for kairo_package_target in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
  kairo_package_os=${kairo_package_target%-*}
  kairo_package_arch=${kairo_package_target#*-}
  kairo_package_name=kairo-$kairo_package_version-$kairo_package_target
  kairo_package_dir=$kairo_package_scratch/$kairo_package_name
  mkdir "$kairo_package_dir"
  CGO_ENABLED=0 GOOS=$kairo_package_os GOARCH=$kairo_package_arch sh "$kairo_package_root/scripts/go.sh" build -trimpath -ldflags "-s -w -X main.version=$kairo_package_version" -o "$kairo_package_dir/kairo" ./cmd/kairo
  cp "$kairo_package_root/scripts/install-cli.sh" "$kairo_package_dir/install.sh"
  cp "$kairo_package_root/docs/cli.md" "$kairo_package_dir/CLI.md"
  cat > "$kairo_package_dir/README.txt" <<'TEXT'
KairoTrade investment research terminal

Install: sh install.sh
Sign in: kairo login chatgpt
Start:   kairo
Help:    kairo --help

Each person signs into their own model account. Credentials and conversation
history stay in that person's local OS profile. No website account or shared
API key is included. See CLI.md for other providers and connection limitations.

If kairo is not found, follow the PATH instruction printed by install.sh.
macOS packages are currently unsigned. The OS may require explicit approval
in Privacy & Security before running a downloaded binary.
TEXT
  COPYFILE_DISABLE=1 tar -czf "$kairo_package_output/$kairo_package_name.tar.gz" -C "$kairo_package_scratch" "$kairo_package_name"
  printf 'Built: %s.tar.gz\n' "$kairo_package_name"
done
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$kairo_package_output" && sha256sum ./*.tar.gz > SHA256SUMS)
else
  (cd "$kairo_package_output" && shasum -a 256 ./*.tar.gz > SHA256SUMS)
fi
printf 'Packages: %s\n' "$kairo_package_output"
