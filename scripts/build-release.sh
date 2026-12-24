#!/usr/bin/env bash
# Cross-compile zencli release assets and per-asset SHA256 files.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${ZENCLI_VERSION:-${VERSION:-dev}}"
DIST="${ZENCLI_DIST:-$ROOT/dist}"
mkdir -p "$DIST"
DIST="$(cd "$DIST" && pwd)"

file_hash() {
  local file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{print $1}'
  else
    echo "Error: sha256sum or shasum is required to generate release checksums." >&2
    exit 1
  fi
}

build_target() {
  local os="$1" arch="$2" ext="${3:-}"
  local asset="zencli-${os}-${arch}${ext}"
  echo "==> Building $asset (version $VERSION)"
  (cd "$ROOT" && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" -o "$DIST/$asset" ./cmd/zencli)
  local hash
  hash="$(file_hash "$DIST/$asset")"
  printf '%s  %s\n' "$hash" "$asset" > "$DIST/$asset.sha256"
}

build_target linux amd64
build_target linux arm64
build_target windows amd64 .exe
build_target windows arm64 .exe

echo "Release assets written to $DIST"
