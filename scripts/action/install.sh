#!/usr/bin/env bash
# Install an inkcap release binary for the GitHub Actions runner, verified
# against the release's checksums.txt. Used by action.yml.
set -euo pipefail

repo="https://github.com/scttfrdmn/inkcap"
version="${INKCAP_VERSION:-}"
if [ -z "$version" ] && [[ "${ACTION_REF:-}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  version="$ACTION_REF" # uses: scttfrdmn/inkcap@v0.8.0 pins inkcap v0.8.0
fi
if [ -z "$version" ] || [ "$version" = latest ]; then
  # The /releases/latest page redirects to /releases/tag/<tag>.
  version="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$repo/releases/latest")"
  version="${version##*/}"
fi
case "$version" in v*) ;; *) version="v$version" ;; esac
plain="${version#v}"

case "${RUNNER_OS:-$(uname -s)}" in
  Linux) os=linux ;;
  macOS | Darwin) os=darwin ;;
  Windows) os=windows ;;
  *) echo "::error::unsupported runner OS ${RUNNER_OS:-}"; exit 1 ;;
esac
case "${RUNNER_ARCH:-$(uname -m)}" in
  X64 | x86_64 | amd64) arch=amd64 ;;
  ARM64 | arm64 | aarch64) arch=arm64 ;;
  *) echo "::error::unsupported runner architecture ${RUNNER_ARCH:-}"; exit 1 ;;
esac
if [ "$os" = windows ] && [ "$arch" = arm64 ]; then
  echo "::error::inkcap has no windows/arm64 build"; exit 1
fi

ext=tar.gz
[ "$os" = windows ] && ext=zip
asset="inkcap_${plain}_${os}_${arch}.${ext}"
dir="${RUNNER_TEMP:-/tmp}/inkcap-${plain}"
mkdir -p "$dir"
cd "$dir"
curl -fsSL -o "$asset" "$repo/releases/download/$version/$asset"
curl -fsSL -o checksums.txt "$repo/releases/download/$version/checksums.txt"

want="$(grep " ${asset}\$" checksums.txt | cut -d' ' -f1)"
if command -v sha256sum >/dev/null; then got="$(sha256sum "$asset" | cut -d' ' -f1)"; else got="$(shasum -a 256 "$asset" | cut -d' ' -f1)"; fi
if [ -z "$want" ] || [ "$want" != "$got" ]; then
  echo "::error::checksum mismatch for $asset (want ${want:-none}, got $got)"; exit 1
fi

if [ "$ext" = tar.gz ]; then
  tar xzf "$asset" inkcap
elif command -v unzip >/dev/null; then
  unzip -oq "$asset" inkcap.exe
else
  # Git Bash on Windows runners has no unzip; PowerShell always exists there
  powershell -NoProfile -NonInteractive -Command "Expand-Archive -LiteralPath '$asset' -DestinationPath . -Force"
fi
echo "$dir" >> "$GITHUB_PATH"
echo "version=$version" >> "$GITHUB_OUTPUT"
"$dir/inkcap" version
