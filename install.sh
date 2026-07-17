#!/bin/sh
# VESTIGIUM installer.
#
# Downloads the release archive for this platform, verifies its SHA-256
# checksum, and installs:
#   - the `vestigium` binary into ~/.local/bin
#   - LICENSE and NOTICE into ~/.local/share/vestigium
#
# The binary is statically linked; no Go toolchain is required.
# Usage: curl -fsSL https://.../install.sh | sh
#
# Env overrides (mainly for testing before the public repo exists):
#   VESTIGIUM_BASE_URL   base releases URL (default: GitHub Releases; may be file://)
#   VESTIGIUM_VERSION    release tag to install (default: latest)
#   VESTIGIUM_BIN_DIR    binary install directory (default: ${HOME}/.local/bin)
#   VESTIGIUM_SHARE_DIR  license install directory (default: ${HOME}/.local/share/vestigium)

set -eu

OWNER="KirKruglov"
REPO="vestigium"
BIN="vestigium"

BASE_URL="${VESTIGIUM_BASE_URL:-https://github.com/${OWNER}/${REPO}/releases}"
VERSION="${VESTIGIUM_VERSION:-latest}"
BIN_DIR="${VESTIGIUM_BIN_DIR:-${HOME}/.local/bin}"
SHARE_DIR="${VESTIGIUM_SHARE_DIR:-${HOME}/.local/share/${BIN}}"

err() {
	printf 'error: %s\n' "$1" >&2
	exit 1
}

info() {
	printf '%s\n' "$1"
}

# --- Detect platform ---------------------------------------------------------

detect_os() {
	case "$(uname -s)" in
	Darwin) echo "darwin" ;;
	Linux) echo "linux" ;;
	*) err "unsupported OS '$(uname -s)' (supported: Darwin, Linux; Windows is out of scope)" ;;
	esac
}

detect_arch() {
	case "$(uname -m)" in
	x86_64 | amd64) echo "amd64" ;;
	arm64 | aarch64) echo "arm64" ;;
	*) err "unsupported architecture '$(uname -m)' (supported: x86_64/amd64, arm64/aarch64)" ;;
	esac
}

os="$(detect_os)"
arch="$(detect_arch)"
asset="${BIN}-${os}-${arch}.tar.gz"

# --- Build download URLs -----------------------------------------------------

if [ "$VERSION" = "latest" ]; then
	asset_url="${BASE_URL}/latest/download/${asset}"
	sums_url="${BASE_URL}/latest/download/SHA256SUMS"
else
	asset_url="${BASE_URL}/download/${VERSION}/${asset}"
	sums_url="${BASE_URL}/download/${VERSION}/SHA256SUMS"
fi

# --- Pick a downloader -------------------------------------------------------

if command -v curl >/dev/null 2>&1; then
	download() { curl -fsSL -o "$1" "$2"; }
elif command -v wget >/dev/null 2>&1; then
	download() { wget -O "$1" "$2"; }
else
	err "neither curl nor wget found; install one and retry"
fi

# --- Pick a checksum verifier ------------------------------------------------

if command -v sha256sum >/dev/null 2>&1; then
	verify_sums() { sha256sum -c "$1"; }
elif command -v shasum >/dev/null 2>&1; then
	verify_sums() { shasum -a 256 -c "$1"; }
else
	err "neither sha256sum nor shasum found; cannot verify checksum"
fi

# --- Require an extractor ----------------------------------------------------

# Release assets are gzip-compressed tarballs. There is nothing to fall back
# to, so this is a presence check rather than a choice between tools.
if ! command -v tar >/dev/null 2>&1; then
	err "tar not found; install it and retry"
fi

# --- Work in a temp dir ------------------------------------------------------

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

info "Installing ${BIN} (${os}/${arch}, version: ${VERSION})..."

# --- Download archive and checksums ------------------------------------------

if ! download "${tmp}/${asset}" "$asset_url"; then
	err "failed to download archive from ${asset_url}"
fi

if ! download "${tmp}/SHA256SUMS" "$sums_url"; then
	err "failed to download checksums from ${sums_url}"
fi

# --- Verify checksum before extracting ---------------------------------------

# SHA256SUMS lists "<hash>  <name>"; some producers mark binary mode with a '*'
# before the name. Compare the name as an exact string rather than a regex, so
# that the dots in "<asset>.tar.gz" cannot act as wildcards.
expected="$(awk -v want="$asset" '
	{
		name = $2
		sub(/^\*/, "", name)
		if (name == want) { print; exit }
	}
' "${tmp}/SHA256SUMS")"
if [ -z "$expected" ]; then
	err "no checksum entry for '${asset}' in SHA256SUMS"
fi

# Guard against a malformed line: some `sha256sum -c` implementations skip
# improperly formatted lines and still exit 0. Require a 64-char hex hash.
hash_field="$(printf '%s\n' "$expected" | awk 'NR==1 {print $1}')"
case "$hash_field" in
*[!0-9a-fA-F]* | "") err "malformed checksum entry for '${asset}' in SHA256SUMS" ;;
esac
if [ "${#hash_field}" -ne 64 ]; then
	err "malformed checksum entry for '${asset}' in SHA256SUMS"
fi

# Verify inside the temp dir so the filename in SHA256SUMS resolves locally.
printf '%s\n' "$expected" >"${tmp}/${asset}.sha256"
(
	cd "$tmp"
	verify_sums "${asset}.sha256" >/dev/null 2>&1
) || err "checksum verification failed for '${asset}'; nothing installed"

info "Checksum verified."

# --- Extract -----------------------------------------------------------------

# Unpack into a dedicated subdirectory: extraction happens only after the
# checksum matched, and nothing lands outside the temp dir.
mkdir -p "${tmp}/extract"
tar -xzf "${tmp}/${asset}" -C "${tmp}/extract" || err "failed to extract '${asset}'"

# The archive is flat: the binary and the license texts sit at its root.
# Installing the binary without its license texts is exactly what this archive
# layout exists to prevent, so a missing file is fatal.
for f in "$BIN" LICENSE NOTICE; do
	if [ ! -f "${tmp}/extract/${f}" ]; then
		err "archive '${asset}' is missing '${f}'; refusing to install"
	fi
done

# --- Install -----------------------------------------------------------------

mkdir -p "$BIN_DIR"
chmod +x "${tmp}/extract/${BIN}"
mv "${tmp}/extract/${BIN}" "${BIN_DIR}/${BIN}"

# The bundled dependencies are distributed under terms that require their
# notices to ship with the binary, so the texts are installed alongside it.
mkdir -p "$SHARE_DIR"
mv "${tmp}/extract/LICENSE" "${tmp}/extract/NOTICE" "${SHARE_DIR}/"
chmod 0644 "${SHARE_DIR}/LICENSE" "${SHARE_DIR}/NOTICE"

info "Installed ${BIN} to ${BIN_DIR}/${BIN}"
info "Installed LICENSE and NOTICE to ${SHARE_DIR}"

# --- PATH check --------------------------------------------------------------

case ":${PATH}:" in
*":${BIN_DIR}:"*) ;;
*)
	printf '\n'
	printf 'warning: %s is not in your PATH.\n' "$BIN_DIR" >&2
	printf 'Add it by running (and put it in your shell profile):\n' >&2
	printf '  export PATH="%s:$PATH"\n' "$BIN_DIR" >&2
	;;
esac

# --- Done --------------------------------------------------------------------

printf '\n'
info "Done. Verify with:"
info "  ${BIN} version"
info "  ${BIN} doctor"
