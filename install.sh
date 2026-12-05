#!/bin/sh
# NullCode installer for macOS and Linux: downloads the latest release
# binary for this platform and installs it into $PREFIX (default
# ~/.local/bin). Optional first argument pins a version tag (e.g. v0.2.0).
#
#	curl -fsSL https://raw.githubusercontent.com/Nullabby-Studios/NullCode/main/install.sh | sh
set -e

REPO="Nullabby-Studios/NullCode"
PREFIX="${PREFIX:-$HOME/.local/bin}"

case "$(uname -s)" in
	Linux) os="linux" ;;
	Darwin) os="darwin" ;;
	*) echo "unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac

case "$(uname -m)" in
	x86_64|amd64) arch="amd64" ;;
	arm64|aarch64) arch="arm64" ;;
	*) echo "unsupported arch: $(uname -m)" >&2; exit 1 ;;
esac

if [ "$#" -ge 1 ] && [ -n "$1" ]; then
	url="https://github.com/$REPO/releases/download/$1/nullcode-$os-$arch"
else
	url="https://github.com/$REPO/releases/latest/download/nullcode-$os-$arch"
fi

mkdir -p "$PREFIX"
echo "downloading $url"
if command -v curl >/dev/null 2>&1; then
	curl -fsSL "$url" -o "$PREFIX/nullcode"
elif command -v wget >/dev/null 2>&1; then
	wget -qO "$PREFIX/nullcode" "$url"
else
	echo "need curl or wget to download" >&2
	exit 1
fi
chmod +x "$PREFIX/nullcode"

echo "installed $PREFIX/nullcode ($os-$arch)"
case ":$PATH:" in
	*":$PREFIX:"*) ;;
	*)
		echo "note: $PREFIX is not on your PATH — add it:"
		echo "  export PATH=\"$PREFIX:\$PATH\""
		;;
esac
