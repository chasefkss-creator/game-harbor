#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
app="cmd/setup/payload/Game Harbor.exe"
res="cmd/harbor/resource_windows_amd64.syso"
setupres="cmd/setup/resource_windows_amd64.syso"
trap 'rm -f "$app" "$res" "$setupres" resources/harbor.ico' EXIT
go run resources/icon.go
"${WINDRES:-x86_64-w64-mingw32-windres}" -i resources/harbor.rc -O coff -o "$res"
cp "$res" "$setupres"
export GOOS=windows GOARCH=amd64 CGO_ENABLED=0
go build -buildvcs=false -trimpath -ldflags="-H=windowsgui -s -w" -o "$app" ./cmd/harbor
go build -buildvcs=false -trimpath -ldflags="-H=windowsgui -s -w" -o "${1:-Game-Harbor-Setup-Windows-x64.exe}" ./cmd/setup
