#!/bin/sh
set -eu
kairo_installer_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
if [ -x "$kairo_installer_dir/kairo" ]; then
  kairo_install_source=$kairo_installer_dir/kairo
else
  kairo_install_source=$kairo_installer_dir/../.bin/kairo
fi
if [ ! -x "$kairo_install_source" ]; then
  echo 'Build first: sh scripts/build-cli.sh' >&2
  exit 1
fi
kairo_install_dir=${KAIRO_INSTALL_DIR:-"$HOME/.local/bin"}
if [ -e "$kairo_install_dir/kairo" ] || [ -L "$kairo_install_dir/kairo" ]; then
  echo "Already installed: $kairo_install_dir/kairo. Remove it explicitly before reinstalling." >&2
  exit 1
fi
mkdir -p "$kairo_install_dir"
install -m 755 "$kairo_install_source" "$kairo_install_dir/kairo"
printf 'Installed: %s/kairo\n' "$kairo_install_dir"
case ":$PATH:" in
  *":$kairo_install_dir:"*) printf 'Run: kairo login chatgpt\n' ;;
  *) printf 'Add this directory to PATH in your shell, then run kairo:\nexport PATH="%s:$PATH"\n' "$kairo_install_dir" ;;
esac
