#!/bin/sh
# Install rexmux from a GitHub release, checking its sha256.
#
#   curl -fsSL https://github.com/prassanna-ravishankar/rexmux/releases/latest/download/install.sh | sh
#
# REXMUX_VERSION     version to install, such as 0.1.0 (default: latest release)
# REXMUX_INSTALL_DIR where to put the binary (default: ~/.local/bin)
#
# It never uses sudo.
set -eu

repo="prassanna-ravishankar/rexmux"
dir="${REXMUX_INSTALL_DIR:-$HOME/.local/bin}"

fail() { echo "rexmux install: $*" >&2; exit 1; }

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "unsupported OS $(uname -s); rexmux runs on macOS and Linux" ;;
esac
case "$(uname -m)" in
  arm64 | aarch64) arch=arm64 ;;
  x86_64 | amd64) arch=amd64 ;;
  *) fail "unsupported architecture $(uname -m)" ;;
esac

command -v curl >/dev/null 2>&1 || fail "curl is required"
if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
  fail "sha256sum or shasum is required"
fi

version="${REXMUX_VERSION:-}"
if [ -z "$version" ]; then
  latest=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest") ||
    fail "could not find the latest release"
  version="${latest##*/v}"
  case "$version" in
    "" | *[!0-9A-Za-z.-]*) fail "no release found at https://github.com/$repo/releases" ;;
  esac
fi
version="${version#v}"

archive="rexmux_${version}_${os}_${arch}.tar.gz"
base="https://github.com/$repo/releases/download/v$version"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "Downloading rexmux $version for $os/$arch"
curl -fsSL -o "$tmp/$archive" "$base/$archive" || fail "download failed: $base/$archive"
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" || fail "download failed: $base/checksums.txt"

want=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
[ -n "$want" ] || fail "checksums.txt has no entry for $archive"
got=$(sha256 "$tmp/$archive")
[ "$got" = "$want" ] || fail "checksum mismatch for $archive (got $got, want $want)"
echo "Checksum verified"

tar -xzf "$tmp/$archive" -C "$tmp" rexmux
mkdir -p "$dir"
install -m 0755 "$tmp/rexmux" "$dir/rexmux" 2>/dev/null || {
  cp "$tmp/rexmux" "$dir/rexmux" && chmod 0755 "$dir/rexmux"
} || fail "could not write to $dir; set REXMUX_INSTALL_DIR to a directory you own"
echo "Installed $dir/rexmux"

case ":$PATH:" in
  *":$dir:"*)
    echo "Next: rexmux setup" ;;
  *)
    echo
    echo "Note: $dir is not on your PATH. Add it, for example:"
    echo "  echo 'export PATH=\"$dir:\$PATH\"' >> ~/.profile"
    echo "Then run: rexmux setup" ;;
esac
