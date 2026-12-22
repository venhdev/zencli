#!/usr/bin/env bash
# Cross-compile zencli release assets and per-asset SHA256 files.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${ZENCLI_VERSION:-${VERSION:-dev}}"
DIST="${ZENCLI_DIST:-$ROOT/dist}"
mkdir -p "$DIST"

build_target() {
  local os="$1" arch="$2" ext="${3:-}"
  local asset="zencli-${os}-${arch}${ext}"
  echo "==> Building $asset (version $VERSION)"
  (cd "$ROOT" && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" -o "$DIST/$asset" ./cmd/zencli)
  local hash
  hash="$(sha256sum "$DIST/$asset" | awk '{print $1}')"
  printf '%s  %s\n' "$hash" "$asset" > "$DIST/$asset.sha256"
}

build_target linux amd64
build_target linux arm64
build_target windows amd64 .exe
build_target windows arm64 .exe

echo "Release assets written to $DIST"
