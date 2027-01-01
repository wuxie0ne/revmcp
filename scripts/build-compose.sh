#!/usr/bin/env bash
# Build the committed Hub and embedded console, excluding local edits and secrets.
set -euo pipefail
cd "$(dirname "$0")/.."
revision=$(git rev-parse HEAD)
version=$(git describe --tags --always "$revision")
src=$(mktemp -d)
trap 'rm -rf -- "$src"' EXIT
git archive "$revision" | tar -x -C "$src"
if [[ -f web/node_modules/.installed ]] &&
   cmp -s web/package-lock.json "$src/web/package-lock.json" &&
   cmp -s web/package.json "$src/web/package.json" &&
   cmp -s mise.toml "$src/mise.toml"; then
  cp -a web/node_modules "$src/web/"
  touch "$src/web/node_modules/.installed"
fi
arch=$(mise exec -- go env GOARCH)
MISE_TRUSTED_CONFIG_PATHS="$src" make -C "$src" "build-hub-linux-$arch" VERSION="$version"
mkdir -p bin/compose
install -m 755 "$src/bin/revmcp-hub-linux-$arch" bin/compose/revmcp-hub
bin/compose/revmcp-hub --version
