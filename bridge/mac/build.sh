#!/bin/bash
# Build only the plugin. Never copy an installed runtime or a user profile.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
test "$(uname -m)" = arm64
work=$(mktemp -d "${TMPDIR:-/tmp}/asterion-plugin.XXXXXXXX")
dest="$work/asterion-bridge"
runtime="$dest/runtime"
go mod verify
go test -race ./...
go vet ./...
node --test plugin_test.mjs marketplace_test.mjs
mkdir -p "$runtime"
cp plugin/{manifest.json,main.mjs,runtime.mjs,panel.html} ../{LICENSE,THIRD_PARTY_NOTICES.md} "$dest/"
cp "$(go env GOROOT)/LICENSE" "$dest/Go-LICENSE"
cp "$(go env GOROOT)/PATENTS" "$dest/Go-PATENTS"
cp "$(go list -m -f '{{.Dir}}' github.com/coder/websocket)/LICENSE.txt" "$dest/websocket-LICENSE.txt"
cp mac/check_mobile.mjs "$runtime/"
go build -buildvcs=false -trimpath -ldflags="-s -w" -o "$runtime/asterion-bridge" .
swiftc -target arm64-apple-macosx15.0 -O mac/Pairing.swift -o "$runtime/asterion-pair"
printf '{"link":"test","name":"Orca","expires":4102444800}' | "$runtime/asterion-pair" --check
printf '%s\n' "$dest"
