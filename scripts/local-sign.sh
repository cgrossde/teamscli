#!/usr/bin/env bash
# goreleaser build hook: sign and notarize one binary with a Developer ID
# identity from the login keychain. Releases are cut on a developer machine.
#
# Usage: local-sign.sh <binary> <is-snapshot>
# Snapshot builds are left unsigned. Release builds need:
#   LOCAL_SIGN_IDENTITY  "Developer ID Application: ..." identity name
#   NOTARY_KEY_PATH      path to the App Store Connect API key (.p8)
#   NOTARY_KEY_ID        its key ID
#   NOTARY_ISSUER_ID     its issuer ID
# Unset values come from ~/.config/apple-release.env (override the path with
# APPLE_RELEASE_ENV); LOCAL_SIGN_IDENTITY falls back to its DEVELOPER_ID.
set -euo pipefail

[ "${2:-false}" = "true" ] && exit 0
env_file="${APPLE_RELEASE_ENV:-$HOME/.config/apple-release.env}"
# shellcheck source=/dev/null
[ -f "$env_file" ] && source "$env_file"
LOCAL_SIGN_IDENTITY="${LOCAL_SIGN_IDENTITY:-${DEVELOPER_ID:-}}"
: "${LOCAL_SIGN_IDENTITY:?LOCAL_SIGN_IDENTITY not set - refusing to build an unsigned release}"

bin="$1"
: "${NOTARY_KEY_PATH:?NOTARY_KEY_PATH not set}"
: "${NOTARY_KEY_ID:?NOTARY_KEY_ID not set}"
: "${NOTARY_ISSUER_ID:?NOTARY_ISSUER_ID not set (fill it in $env_file)}"

codesign --force --options runtime --timestamp --sign "$LOCAL_SIGN_IDENTITY" "$bin"
codesign --verify --strict "$bin"

zip="$(mktemp -d)/$(basename "$bin").zip"
ditto -c -k "$bin" "$zip"
out="$(xcrun notarytool submit "$zip" --key "$NOTARY_KEY_PATH" --key-id "$NOTARY_KEY_ID" \
  --issuer "$NOTARY_ISSUER_ID" --wait 2>&1)" || { echo "$out" >&2; exit 1; }
rm -f "$zip"
if ! grep -q "status: Accepted" <<<"$out"; then
  echo "$out" >&2
  echo "notarization was not accepted for $bin" >&2
  exit 1
fi
echo "signed and notarized: $bin"
