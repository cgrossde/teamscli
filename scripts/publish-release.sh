#!/usr/bin/env bash
# Publishes what `goreleaser release --clean --skip=publish` left in dist/:
#   1. archives + checksums -> a release in the public cgrossde/Releases repo
#   2. the generated cask   -> cgrossde/homebrew-tap
#
# Needs `gh` authenticated (or GH_TOKEN) with write access to both repos.
# Nothing from this private repository is published except the binaries.
set -euo pipefail

RELEASES_REPO="cgrossde/Releases"
TAP_REPO="cgrossde/homebrew-tap"
NAME="teamscli"

cd "$(dirname "${BASH_SOURCE[0]}")/.."
tag="$(git describe --tags --exact-match)"
release_tag="${NAME}-${tag}"
cask="dist/homebrew/Casks/${NAME}.rb"

shopt -s nullglob
archives=(dist/*.tar.gz)
[ "${#archives[@]}" -gt 0 ] || { echo "no archives in dist/ - run goreleaser first" >&2; exit 1; }
checksums=(dist/*checksums.txt)
[ "${#checksums[@]}" -eq 1 ] || { echo "expected one checksums file in dist/" >&2; exit 1; }
[ -f "$cask" ] || { echo "$cask missing" >&2; exit 1; }
grep -q "${RELEASES_REPO}/releases/download/${NAME}-v" "$cask" || { echo "cask does not point at ${RELEASES_REPO}" >&2; exit 1; }
grep -q "version \"${tag#v}\"" "$cask" || { echo "cask version is not ${tag#v}" >&2; exit 1; }

gh release create "$release_tag" --repo "$RELEASES_REPO" \
  --title "${NAME} ${tag}" \
  --notes "Signed and notarized macOS binaries (Apple Silicon and Intel).

Install with Homebrew:

    brew install cgrossde/tap/${NAME}" \
  "${archives[@]}" "${checksums[0]}"

tap="$(mktemp -d)"
git clone -q --depth 1 "https://github.com/${TAP_REPO}.git" "$tap"
mkdir -p "$tap/Casks"
cp "$cask" "$tap/Casks/${NAME}.rb"
git -C "$tap" add "Casks/${NAME}.rb"
if git -C "$tap" diff --cached --quiet; then
  echo "cask unchanged"
else
  git -C "$tap" config user.name >/dev/null || git -C "$tap" config user.name "release-bot"
  git -C "$tap" config user.email >/dev/null || git -C "$tap" config user.email "release-bot@users.noreply.github.com"
  git -C "$tap" commit -q -m "${NAME} ${tag}"
  git -C "$tap" -c credential.helper= -c credential.helper='!gh auth git-credential' push -q origin HEAD:main
fi
rm -rf "$tap"
echo "published ${release_tag}"
