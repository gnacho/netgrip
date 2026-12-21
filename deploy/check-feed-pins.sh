#!/bin/sh
# Checks the two sha256 pins in the openwrt feed package against what their
# URLs actually serve.
#
# Both pin artifacts we do not control byte for byte. PKG_HASH covers an
# archive codeload generates from a tag, so a tag that moves - a re-cut
# release, a rewritten history - changes those bytes while the version string
# stays put. FRONTEND_HASH covers a release asset, which can be re-uploaded.
# A stale pin never fails where it is written: it fails later in somebody
# else's buildroot, as "Hash of the downloaded file does not match".
#
# Run it after publishing a release and after pointing the package at a new
# version: the pin can only be checked once the tag and the asset exist.
#
# uso: deploy/check-feed-pins.sh [makefile]

set -eu

mk="${1:-deploy/feed-packages/netgrip/Makefile}"

if [ ! -f "$mk" ]; then
	echo "::error::no such makefile: $mk"
	exit 1
fi

# The last assignment wins, the same way make reads the file.
value() {
	sed -n "s/^$1:=\\(.*\\)\$/\\1/p" "$mk" | tail -n1
}

name="$(value PKG_NAME)"
version="$(value PKG_VERSION)"

expand() {
	printf '%s' "$1" | sed -e "s|\$(PKG_NAME)|$name|g" -e "s|\$(PKG_VERSION)|$version|g"
}

check() {
	label="$1"
	url="$2"
	want="$3"

	if [ -z "$want" ] || [ -z "$url" ]; then
		echo "::error::$label: the makefile does not define it"
		return 1
	fi

	tmp="$(mktemp)"
	if ! curl -fsSL "$url" -o "$tmp"; then
		rm -f "$tmp"
		echo "::error::$label: could not download $url"
		return 1
	fi

	got="$(sha256sum "$tmp" | cut -d' ' -f1)"
	size="$(wc -c < "$tmp" | tr -d ' ')"
	rm -f "$tmp"

	if [ "$got" != "$want" ]; then
		echo "::error::$label: pinned $want, but $url serves $got ($size bytes)"
		return 1
	fi

	echo "$label ok: $got ($size bytes)"
}

bad=0
echo "netgrip $version, pins from $mk"
check PKG_HASH "$(expand "$(value PKG_SOURCE_URL)")" "$(value PKG_HASH)" || bad=1
check FRONTEND_HASH "$(expand "$(value FRONTEND_URL)$(value FRONTEND_TARBALL)")" "$(value FRONTEND_HASH)" || bad=1
exit "$bad"
