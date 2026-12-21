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

# Coherente no es lo mismo que al día: el pin puede apuntar a una versión
# antigua y seguir cuadrando con lo que GitHub sirve para ESA versión. Pasó:
# el Makefile se quedó en 0.83.0 desde el 28-Nov y saltó a 0.90.0 el 14-Dic,
# seis releases después (0.84.0, 0.85.0, 0.86.0, 0.87.0, 0.88.0, 0.89.1). Nadie
# se enteró porque esta comprobación decía "ok" todo el tiempo.
#
# La última publicada se lee del redirect de /releases/latest y no de la API,
# que sin token limita por IP y contesta 403 justo cuando más se usa.
latest="${NETGRIP_LATEST_TAG:-}"
if [ -z "$latest" ]; then
	latest=$(curl -fsSL -o /dev/null -w '%{url_effective}' \
		https://github.com/gnacho/netgrip/releases/latest 2>/dev/null) || latest=""
	latest="${latest##*/tag/}"
fi
latest="${latest#v}"

if [ -z "$latest" ]; then
	echo "AVISO: no he podido leer la última release publicada; pin sin comprobar."
	exit 0
fi
if [ "$latest" = "$version" ]; then
	echo "Al día: v$version es la última publicada."
	exit 0
fi
# Fijado por delante de lo publicado es imposible aquí: una versión sin
# publicar no tiene tarball, así que el 404 ya habría salido arriba.
if [ "$(printf '%s\n%s\n' "$version" "$latest" | sort -V | head -1)" = "$version" ]; then
	echo
	echo "FALLA: el paquete del feed sigue en v$version y la última publicada es v$latest."
	echo "El feed instalaría una versión vieja. Para ponerlo al día, en el Makefile:"
	echo
	printf '  PKG_VERSION:=%s\n' "$latest"
	printf '  PKG_HASH:=%s\n' \
		"$(curl -fsSL --retry 3 "https://codeload.github.com/gnacho/netgrip/tar.gz/v$latest" 2>/dev/null | sha256sum | cut -d' ' -f1)"
	printf '  FRONTEND_HASH:=%s\n' \
		"$(curl -fsSL --retry 3 "https://github.com/gnacho/netgrip/releases/download/v$latest/netgrip-frontend-$latest.tar.gz" 2>/dev/null | sha256sum | cut -d' ' -f1)"
	echo
	echo "Y vuelve a ejecutar esto para confirmarlo."
	exit 1
fi
echo "AVISO: v$version va por delante de la última publicada (v$latest)."
