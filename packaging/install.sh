#!/bin/sh
# Run from an unpacked Linux release, or download this script on its own.
set -eu
version=@VERSION@
case "$(uname -s)-$(uname -m)" in
    Linux-x86_64) arch=amd64 ;;
    Linux-aarch64|Linux-arm64) arch=arm64 ;;
    *) echo "Yggdrasil needs Linux on x86-64 or ARM64." >&2; exit 1 ;;
esac
if [ -e /etc/NIXOS ] && [ "${1-}" != --offline ]; then
    exec nix profile install "github:mh-anwar/yggdrasil/v$version"
fi
install_ygg() {
    awk '$2 == "ygg" {print $1 "  ygg"}' SHA256SUMS | sha256sum --check --strict -
    ./ygg install --local --browser none --agent none
    case ":${PATH}:" in
        *":$HOME/.local/bin:"*) ;;
        *) echo 'Add ~/.local/bin to PATH and restart your agent so AgentSurf can find ygg.' ;;
    esac
}
if [ "${1-}" = --offline ]; then
    cd "$(dirname "$0")"
    install_ygg
    exit
fi
base="https://github.com/mh-anwar/yggdrasil/releases/download/v$version"
archive="ygg-$version-linux-$arch.tar.gz"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
trap 'exit 1' HUP INT TERM
cd "$work"
for file in SHA256SUMS "$archive"; do
    curl -fsSL --proto '=https' --proto-redir '=https' "$base/$file" -o "$file"
done
awk -v name="$archive" '$2 == name {print $1 "  " name}' SHA256SUMS >archive.sum
sha256sum --check --strict archive.sum
tar -xzf "$archive" ygg SHA256SUMS
install_ygg
