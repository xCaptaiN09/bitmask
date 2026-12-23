#!/bin/sh
# bitmask installer — https://github.com/xCaptaiN09/bitmask
# Usage: curl -fsSL https://raw.githubusercontent.com/xCaptaiN09/bitmask/main/install.sh | sh
set -eu

REPO="xCaptaiN09/bitmask"
BIN="bitmask"
INSTALL_DIR="${BITMASK_INSTALL_DIR:-$HOME/.local/bin}"

say() { printf '%s\n' "$*" >&2; }
die() { say "error: $*"; exit 1; }

# --- detect platform -----------------------------------------------------------
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$OS" in
  linux) OS="linux" ;;
  darwin) OS="darwin" ;;
  msys*|mingw*|cygwin*) OS="windows" ;;
  *) die "unsupported OS: $OS" ;;
esac
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) die "unsupported architecture: $ARCH" ;;
esac

# --- resolve version -----------------------------------------------------------
VERSION="${BITMASK_VERSION:-latest}"
if [ "$VERSION" = "latest" ]; then
  VERSION="$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" | grep '"tag_name"' | head -1 | cut -d'"' -f4)"
  [ -n "$VERSION" ] || die "could not resolve latest release (set BITMASK_VERSION=vX.Y.Z)"
fi
say "installing bitmask $VERSION ($OS/$ARCH)"

# --- download + verify ---------------------------------------------------------
EXT="tar.gz"
[ "$OS" = "windows" ] && EXT="zip"
NAME="${BIN}_${VERSION#v}_${OS}_${ARCH}"
URL="https://github.com/$REPO/releases/download/$VERSION/${NAME}.${EXT}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

curl -fsSL "$URL" -o "$TMP/archive.$EXT" || die "download failed: $URL"
if curl -fsSL "https://github.com/$REPO/releases/download/$VERSION/checksums.txt" -o "$TMP/checksums.txt" 2>/dev/null; then
  EXPECTED="$(grep "${NAME}.${EXT}" "$TMP/checksums.txt" | awk '{print $1}')"
  if [ -n "$EXPECTED" ]; then
    if command -v sha256sum >/dev/null 2>&1; then
      ACTUAL="$(sha256sum "$TMP/archive.$EXT" | awk '{print $1}')"
    else
      ACTUAL="$(shasum -a 256 "$TMP/archive.$EXT" | awk '{print $1}')"
    fi
    [ "$EXPECTED" = "$ACTUAL" ] || die "checksum mismatch (expected $EXPECTED, got $ACTUAL)"
    say "checksum verified"
  fi
else
  say "warning: checksums.txt not found; skipping verification"
fi

# --- extract + install ---------------------------------------------------------
if [ "$EXT" = "zip" ]; then
  unzip -q "$TMP/archive.$EXT" -d "$TMP"
else
  tar -xzf "$TMP/archive.$EXT" -C "$TMP"
fi
mkdir -p "$INSTALL_DIR"
install -m 0755 "$TMP/$BIN" "$INSTALL_DIR/$BIN" 2>/dev/null || {
  cp "$TMP/$BIN" "$INSTALL_DIR/$BIN"
  chmod 0755 "$INSTALL_DIR/$BIN"
}
say "installed: $INSTALL_DIR/$BIN"

# --- PATH hint -----------------------------------------------------------------
case ":$PATH:" in
  *":$INSTALL_DIR:"*) ;;
  *)
    say ""
    say "add to PATH (pick your shell):"
    say "  echo 'export PATH=\"$INSTALL_DIR:\$PATH\"' >> ~/.bashrc   # bash"
    say "  echo 'export PATH=\"$INSTALL_DIR:\$PATH\"' >> ~/.zshrc    # zsh"
    say "  fish_add_path $INSTALL_DIR                                # fish"
    ;;
esac

say ""
say "run 'bitmask' to start the setup wizard."