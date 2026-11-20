#!/usr/bin/env bash
# goreleaser build hook: sign and notarize one binary with a Developer ID
# identity from the login keychain. Used for releases cut on a developer
# machine; CI signs through the notarize block in .goreleaser.yml instead.
#
# Does nothing unless LOCAL_SIGN_IDENTITY is set. Also needs:
#   NOTARY_KEY_PATH   path to the App Store Connect API key (.p8)
#   NOTARY_KEY_ID     its key ID
#   NOTARY_ISSUER_ID  its issuer ID
set -euo pipefail

[ -n "${LOCAL_SIGN_IDENTITY:-}" ] || exit 0

bin="$1"
: "${NOTARY_KEY_PATH:?NOTARY_KEY_PATH not set}"
: "${NOTARY_KEY_ID:?NOTARY_KEY_ID not set}"
: "${NOTARY_ISSUER_ID:?NOTARY_ISSUER_ID not set}"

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
