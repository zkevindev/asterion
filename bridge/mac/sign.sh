#!/bin/bash
# Only called for a version tag on an ephemeral macOS release runner.
set -euo pipefail
umask 077
: "${APPLE_CERT_P12_BASE64:?}" "${APPLE_CERT_PASSWORD:?}" "${APPLE_KEY_ID:?}" "${APPLE_ISSUER_ID:?}" "${APPLE_KEY_P8_BASE64:?}"
dest=$1
work=$(dirname "$dest")
keychain="$work/release.keychain-db"
password=$(openssl rand -hex 32)
security create-keychain -p "$password" "$keychain"
trap 'security delete-keychain "$keychain"; rm -f "$work/cert.p12"' EXIT
security unlock-keychain -p "$password" "$keychain"
printf '%s' "$APPLE_CERT_P12_BASE64" | base64 -D >"$work/cert.p12"
security import "$work/cert.p12" -k "$keychain" -P "$APPLE_CERT_PASSWORD" -T /usr/bin/codesign
security set-key-partition-list -S apple-tool:,apple: -s -k "$password" "$keychain" >/dev/null
identity=$(security find-identity -v -p codesigning "$keychain" | awk '/Developer ID Application:/{print $2; exit}')
test -n "$identity"
for file in "$dest/runtime/asterion-bridge" "$dest/runtime/asterion-pair"; do
  codesign --force --timestamp --options runtime --keychain "$keychain" --sign "$identity" "$file"
  codesign --verify --strict "$file"
done
printf '%s' "$APPLE_KEY_P8_BASE64" | base64 -D >"$work/notary.p8"
