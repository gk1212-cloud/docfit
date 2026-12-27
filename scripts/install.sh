#!/usr/bin/env sh
# Safe one-line installer for Linux and macOS.
# Verifies SHA-256 checksum against the official GitHub Release before installing.
set -eu

REPO="gk1212-cloud/docfit"
VERSION="${DOCFIT_VERSION:-latest}"
INSTALL_DIR="${DOCFIT_INSTALL_DIR:-/usr/local/bin}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$OS" in
  linux|darwin) ;;
  *) echo "Unsupported OS: $OS" >&2; exit 1 ;;
esac
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

BIN="docfit-${OS}-${ARCH}"
if [ "$VERSION" = "latest" ]; then
  BASE_URL="https://github.com/${REPO}/releases/latest/download"
else
  BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "Downloading ${BIN} and SHA256SUMS.txt..."
curl -fsSL "${BASE_URL}/${BIN}" -o "${TMP}/${BIN}"
curl -fsSL "${BASE_URL}/SHA256SUMS.txt" -o "${TMP}/SHA256SUMS.txt"

echo "Verifying SHA-256 checksum..."
EXPECTED="$(grep " ${BIN}\$" "${TMP}/SHA256SUMS.txt" | awk '{print $1}')"
if [ -z "$EXPECTED" ]; then
  echo "Checksum entry for ${BIN} not found in SHA256SUMS.txt" >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL="$(sha256sum "${TMP}/${BIN}" | awk '{print $1}')"
else
  ACTUAL="$(shasum -a 256 "${TMP}/${BIN}" | awk '{print $1}')"
fi

if [ "$EXPECTED" != "$ACTUAL" ]; then
  echo "Checksum mismatch! Refusing to install." >&2
  exit 1
fi

chmod 0755 "${TMP}/${BIN}"
if [ -w "$INSTALL_DIR" ]; then
  mv "${TMP}/${BIN}" "${INSTALL_DIR}/docfit"
else
  echo "Installing to ${INSTALL_DIR} (requires sudo)..."
  sudo mv "${TMP}/${BIN}" "${INSTALL_DIR}/docfit"
fi

echo "Installed docfit successfully -> ${INSTALL_DIR}/docfit"
"${INSTALL_DIR}/docfit" version
