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
    run_nix() { nix --extra-experimental-features 'nix-command flakes' "$@"; }
    repo=github:mh-anwar/yggdrasil
    target="$repo/v$version"
    manifest=$(mktemp)
    trap 'rm -f -- "$manifest"' EXIT
    run_nix profile list --json >"$manifest"
    previous=$(YGG_MANIFEST="$manifest" run_nix eval --impure --raw --expr '
        let profile = builtins.fromJSON (builtins.readFile (builtins.getEnv "YGG_MANIFEST"));
        in if profile.elements ? yggdrasil then profile.elements.yggdrasil.originalUrl or "other" else ""
    ')
    case "$previous" in
        "$target") echo "Yggdrasil $version is already installed."; exit ;;
        "") run_nix profile install "$target" ;;
        "$repo"|"$repo"/v[0-9]*)
            # Build first. Keep the current profile intact if fetching or building fails.
            run_nix build --no-link "$target"
            run_nix profile remove yggdrasil
            if ! run_nix profile install "$target"; then
                run_nix profile rollback
                exit 1
            fi
            echo "To undo this update before other profile changes, run twice:"
            echo "nix --extra-experimental-features 'nix-command flakes' profile rollback"
            ;;
        *) echo "A different package named yggdrasil is installed. Leaving it alone." >&2; exit 1 ;;
    esac
    echo "Open Yggdrasil Passwords or run ygg open."
    exit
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
