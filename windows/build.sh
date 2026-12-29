#!/usr/bin/env bash
set -euo pipefail
bootstrap="${WEBVIEW2_BOOTSTRAPPER:-}"
if [[ "$bootstrap" != /* || ! -f "$bootstrap" ]]; then
  echo "Set WEBVIEW2_BOOTSTRAPPER to the absolute path of Microsoft's signed Evergreen Bootstrapper." >&2
  exit 1
fi
cd "$(dirname "$0")"
app="cmd/setup/payload/Game Harbor.exe"
res="cmd/harbor/resource_windows_amd64.syso"
setupres="cmd/setup/resource_windows_amd64.syso"
payload="cmd/setup/payload/MicrosoftEdgeWebview2Setup.exe"
helper="cmd/harbor/helper/PackHelper.exe"
if [[ -e "$helper" ]]; then
  echo "Move the existing $helper outside the helper directory first." >&2
  exit 1
fi
if [[ -e "$payload" ]]; then
  echo "Move the existing $payload outside the payload directory first." >&2
  exit 1
fi
trap 'rm -f "$app" "$helper" "$payload" "$res" "$setupres" resources/harbor.ico' EXIT
cp "$bootstrap" "$payload"
(cd ../client && go test ./...)
go test ./internal/social ./cmd/linuxcommunity ./cmd/androidcommunity
go run resources/icon.go
"${WINDRES:-x86_64-w64-mingw32-windres}" -i resources/harbor.rc -O coff -o "$res"
cp "$res" "$setupres"
export GOOS=windows GOARCH=amd64 CGO_ENABLED=0
(cd ../client && go build -buildvcs=false -trimpath -ldflags="-H=windowsgui -s -w" -o "../windows/$helper" .)
go build -buildvcs=false -trimpath -ldflags="-H=windowsgui -s -w" -o "$app" ./cmd/harbor
go build -buildvcs=false -trimpath -ldflags="-H=windowsgui -s -w" -o "${1:-Game-Harbor-Lighthouse-Setup-x64.exe}" ./cmd/setup
