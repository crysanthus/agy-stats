#!/usr/bin/env bash
set -euo pipefail

APP_NAME="agy-stats"
PKG="./cmd/agy-stats"
DIST_DIR="dist"
LDFLAGS="-s -w"

mkdir -p "$DIST_DIR"

targets=(
  "linux/amd64"
  "linux/arm64"
  "windows/amd64"
  "windows/arm64"
  "darwin/arm64"
  "darwin/amd64"
)

for target in "${targets[@]}"; do
  os="${target%/*}"
  arch="${target#*/}"
  ext=""
  if [[ "$os" == "windows" ]]; then
    ext=".exe"
  fi
  out="${DIST_DIR}/${APP_NAME}-${os}-${arch}${ext}"
  echo "Building ${out}..."
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags="$LDFLAGS" -o "$out" "$PKG"
done

ls -lh "$DIST_DIR"
