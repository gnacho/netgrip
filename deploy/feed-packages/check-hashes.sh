#!/bin/sh
# Checks that the feed Makefile pins the hashes GitHub actually serves for the
# version it names. Run before cutting a release: the package breaks at
# download time otherwise, and a failed download inside the buildroot is a
# slow way to find out (#592).
#
# uso: deploy/feed-packages/check-hashes.sh [version]
#   sin argumento, toma PKG_VERSION del Makefile
set -eu

here=$(dirname "$0")
makefile="$here/netgrip/Makefile"

[ -f "$makefile" ] || {
	echo "ERROR: no encuentro $makefile" >&2
	exit 1
}

version="${1:-$(sed -n 's/^PKG_VERSION:=//p' "$makefile")}"
[ -n "$version" ] || {
	echo "ERROR: versión vacía" >&2
	exit 1
}

want_src=$(sed -n 's/^PKG_HASH:=//p' "$makefile")
want_fe=$(sed -n 's/^FRONTEND_HASH:=//p' "$makefile")

check() {
	# $1 nombre, $2 url, $3 hash esperado
	printf '%-22s ' "$1"
	got=$(curl -sSL --retry 3 -o /dev/null -w '%{http_code}' "$2" 2>/dev/null)
	[ -n "$got" ] || got="000"
	if [ "$got" != "200" ]; then
		echo "FALLA: $2 devuelve $got"
		return 1
	fi
	real=$(curl -fsSL --retry 3 "$2" | sha256sum | cut -d' ' -f1)
	if [ "$real" = "$3" ]; then
		echo "ok ($real)"
		return 0
	else
		echo "FALLA: Makefile fija $3, GitHub sirve $real"
		return 1
	fi
}

rc=0
check "fuente $version" \
	"https://codeload.github.com/gnacho/netgrip/tar.gz/v$version" \
	"$want_src" || rc=1
check "frontend $version" \
	"https://github.com/gnacho/netgrip/releases/download/v$version/netgrip-frontend-$version.tar.gz" \
	"$want_fe" || rc=1

if [ "$rc" -ne 0 ]; then
	echo
	echo "El Makefile y lo publicado no coinciden. El paquete fallará al compilar."
	exit 1
fi

echo
echo "Coherente: el Makefile y GitHub sirven lo mismo para v$version."
