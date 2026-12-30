#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../.."
version=$(node -p "require('./bridge/plugin/manifest.json').version")
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ ]]
if [[ -n "${RELEASE_TAG:-}" && "$RELEASE_TAG" != "v$version" ]]; then
  echo "Release tag must match manifest v$version" >&2
  exit 1
fi
name="Asterion-Bridge-v$version-macos-arm64.zip"
dest=${BUILT_PLUGIN:-}
if [[ -z "$dest" ]]; then
  dest=$(bridge/mac/build.sh | tee /dev/stderr | tail -1)
fi
test -f "$dest/manifest.json"
work=$(dirname "$dest")
if [[ -n "${RELEASE_TAG:-}" ]]; then
  trap 'rm -f "$work/notary.p8"' EXIT
  bridge/mac/sign.sh "$dest"
fi
ditto -c -k --norsrc --keepParent "$dest" "$work/$name"
ditto -x -k "$work/$name" "$work/verify"
unpacked="$work/verify/asterion-bridge"
diff -qr "$dest" "$unpacked"
test -x "$unpacked/runtime/asterion-bridge"
test -x "$unpacked/runtime/asterion-pair"
cat >"$work/files" <<'LIST'
./Go-LICENSE
./Go-PATENTS
./LICENSE
./THIRD_PARTY_NOTICES.md
./main.mjs
./manifest.json
./panel.html
./runtime.mjs
./runtime/asterion-bridge
./runtime/asterion-pair
./runtime/check_mobile.mjs
./websocket-LICENSE.txt
LIST
(cd "$unpacked" && find . -type f | LC_ALL=C sort) | diff "$work/files" -
test -z "$(find "$unpacked" -type l -print -quit)"
node --check "$unpacked/main.mjs"
node --check "$unpacked/runtime.mjs"
if [[ -n "${RELEASE_TAG:-}" ]]; then
  xcrun notarytool submit "$work/$name" --key "$work/notary.p8" --key-id "$APPLE_KEY_ID" --issuer "$APPLE_ISSUER_ID" --wait --output-format json >"$work/notary.json"
  node -e 'if(require(process.argv[1]).status!=="Accepted") process.exit(1)' "$work/notary.json"
fi
market="Asterion-Marketplace-v$version.zip"
node bridge/mac/marketplace.mjs "$unpacked" "$work/$name" "$work/marketplace"
node bridge/mac/check_marketplace.mjs "$work/marketplace" "$work/$name"
ditto -c -k --norsrc "$work/marketplace" "$work/$market"
mkdir -p dist
cp "$work/$market" dist/
echo "Marketplace PR files: $PWD/dist/$market"
cp "$work/$name" dist/
cd dist
shasum -a 256 "$name" > "$name.sha256"
shasum -a 256 -c "$name.sha256"
echo "$PWD/$name"
