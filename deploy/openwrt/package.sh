#!/bin/bash
# package.sh builds the netgrip OpenWrt package as .ipk or .apk using the
# OpenWrt SDK. Adapted from the proven NetPulse openwrt packaging.
#
# Usage:
#   package.sh <SDK_VERSION> <SDK_TARGET> <SDK_SUBTARGET> <FORMAT> <BINARY_PATH>
#
#   SDK_VERSION:   24.10.5 or 25.12.5
#   SDK_TARGET:    an OpenWrt target/subtarget, e.g. mediatek/filogic
#   SDK_SUBTARGET: (empty, kept for CLI compatibility)
#   FORMAT:        ipk or apk
#   BINARY_PATH:   path to the matching generic Go ABI binary
#
# PKG_VERSION / PKG_RELEASE can be overridden through env vars (CI uses the
# release tag). PKG_ARCH sets the ipk architecture field (defaults to the
# aarch64_cortex-a53 of the qualcommax/mediatek targets. Other IPK builds
# must pass their exact package architecture or the artifact is mislabeled.
#
# Example:
#   package.sh 25.12.5 qualcommax/ipq807x "" apk ./netgrip-arm64

set -euo pipefail

SDK_VERSION="${1:?missing SDK_VERSION}"
SDK_TARGET="${2:?missing SDK_TARGET}"
SDK_SUBTARGET="${3:-}"
FORMAT="${4:?missing FORMAT (ipk|apk)}"
BINARY="${5:?missing BINARY_PATH}"

if [ ! -f "$BINARY" ]; then
  echo "ERROR: binary not found: $BINARY" >&2
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"

PKG_VERSION="${PKG_VERSION:-$(sed -n 's/^PKG_VERSION:=//p' "$SCRIPT_DIR/netgrip/Makefile" | head -1)}"
PKG_RELEASE="${PKG_RELEASE:-$(sed -n 's/^PKG_RELEASE:=//p' "$SCRIPT_DIR/netgrip/Makefile" | head -1)}"
PKG_ARCH="${PKG_ARCH:-aarch64_cortex-a53}"

echo "=== package.sh: $FORMAT SDK=$SDK_VERSION target=$SDK_TARGET arch=$PKG_ARCH version=${PKG_VERSION:-0.0.0}-${PKG_RELEASE:-1} ==="

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

# The toolchain name in the SDK archive differs across releases; resolve the
# real name from the download index instead of hardcoding it.
SDK_OFFICIAL_DIR_URL="https://downloads.openwrt.org/releases/${SDK_VERSION}/targets/${SDK_TARGET}/"
# Optional mirror root (e.g. https://ftp.halifax.rwth-aachen.de/openwrt). The
# CDN throttles long transfers to a crawl some days, and 270 MB at 40 KB/s
# does not fit in a job. The tarball is always checked against the official
# sha256sums, so a mirror cannot inject a different SDK.
SDK_MIRROR_DIR_URL=""
if [ -n "${SDK_MIRROR:-}" ]; then
  SDK_MIRROR_DIR_URL="${SDK_MIRROR%/}/releases/${SDK_VERSION}/targets/${SDK_TARGET}/"
fi
SDK_NAME="$(curl -fsSL "$SDK_OFFICIAL_DIR_URL" 2>/dev/null | grep -o 'openwrt-sdk-[^"]*\.tar\.zst' | head -1 || true)"
if [ -z "$SDK_NAME" ]; then
  echo "ERROR: SDK not found under ${SDK_OFFICIAL_DIR_URL}" >&2
  exit 1
fi
SDK_URL="${SDK_OFFICIAL_DIR_URL}${SDK_NAME}"
echo "  SDK: $SDK_URL"

cd "$WORK_DIR"
# CI restores this directory from the Actions cache (#1109): the SDK tarball is
# the same for every job on the same version and target, and downloading it
# again per leg is minutes of nothing. When the variable is unset (a local
# run), it just downloads as before.
#
# downloads.openwrt.org closes HTTP/2 streams mid-transfer and truncates long
# transfers (curl 92 and curl 18, seen on runners and on a home line), so the
# tarball is fetched over HTTP/1.1 and resumed from the byte already on disk
# until it completes: curl's own --retry restarts from zero, which is minutes
# of waste on a 270 MB file. The listing is small and stays as it was.
fetch_from() {
  url="$1"
  attempt=1
  while :; do
    # A stalled transfer (no bytes, no error) would wait for the job timeout:
    # give up after a minute under 1 KB/s and resume from the byte on disk.
    if curl -fL --http1.1 -C - --connect-timeout 20 --speed-limit 1024 \
        --speed-time 60 "$url" -o sdk.tar.zst; then
      return 0
    fi
    if [ "$attempt" -ge 8 ]; then
      echo "  SDK download failed after $attempt attempts" >&2
      return 1
    fi
    echo "  SDK download interrupted, resuming (attempt $((attempt + 1)))"
    attempt=$((attempt + 1))
    sleep 5
  done
}

# The official checksums are a few KB; the tarball is the slow part. A pinned
# value (SDK_SHA256) is the same assertion without asking the server that
# hands out the tarball, and it covers the cache path too: one value for both
# (#1730, #1735).
sdk_expected_sha() {
  if [ -n "${SDK_SHA256:-}" ]; then
    echo "$SDK_SHA256"
    return 0
  fi
  for dir in "$SDK_OFFICIAL_DIR_URL" "$SDK_MIRROR_DIR_URL"; do
    [ -n "$dir" ] || continue
    sum="$(curl -fsSL --max-time 60 "${dir}sha256sums" 2>/dev/null \
      | awk -v n="$SDK_NAME" '$2 == n || $2 == "*" n { print $1; exit }')"
    if [ -n "$sum" ]; then
      echo "$sum"
      return 0
    fi
  done
  return 1
}

sdk_sha_matches() {
  expected="$1"
  file="${2:-sdk.tar.zst}"
  actual="$(sha256sum "$file" | cut -d' ' -f1)"
  if [ "$actual" != "$expected" ]; then
    echo "  SDK checksum mismatch in $file: got $actual, want $expected" >&2
    return 1
  fi
}

sdk_is_valid() {
  tar --zstd -tf "$1" >/dev/null 2>&1
}

# A resumed transfer that ends in a damaged file must never reach the cache:
# the next job would inherit the damage and fail with a confusing tar error.
# Every source is tried in order (mirror first when set) and the tarball has
# to match the official checksum before it is used.
download_sdk() {
  expected="${1:-}"
  if [ -z "$expected" ]; then
    expected="$(sdk_expected_sha || true)"
  fi
  if [ -z "$expected" ]; then
    echo "  ERROR: cannot read the SDK checksums, refusing to download" >&2
    return 1
  fi
  for dir in "$SDK_MIRROR_DIR_URL" "$SDK_OFFICIAL_DIR_URL"; do
    [ -n "$dir" ] || continue
    echo "  SDK source: ${dir}${SDK_NAME}"
    rm -f sdk.tar.zst
    if fetch_from "${dir}${SDK_NAME}" && sdk_sha_matches "$expected" && sdk_is_valid sdk.tar.zst; then
      return 0
    fi
    echo "  source failed, trying the next one" >&2
  done
  return 1
}

if [ -n "${SDK_CACHE_DIR:-}" ]; then
  mkdir -p "$SDK_CACHE_DIR"
  cached="$SDK_CACHE_DIR/$SDK_NAME"
  # A readable archive is not the same as the SDK. The cache is a directory
  # restored from somewhere else - the actions/cache store - and a swapped or
  # half-written tarball would be unpacked and built from with no error
  # (#1735). It is held to the same checksum as a download.
  expected="$(sdk_expected_sha || true)"
  if [ -n "$expected" ] && [ -s "$cached" ] &&
    sdk_sha_matches "$expected" "$cached" && sdk_is_valid "$cached"; then
    echo "  SDK from cache: $cached"
    cp "$cached" sdk.tar.zst
  else
    rm -f "$cached"
    download_sdk "$expected"
    cp sdk.tar.zst "$cached"
  fi
else
  # A stale partial file from a previous local run is resumed, not restarted.
  download_sdk
fi
tar --zstd -xf sdk.tar.zst
SDK_DIR="$WORK_DIR/${SDK_NAME%.tar.zst}"

# Stage the binary and package files
PKG_DIR="$WORK_DIR/netgrip-pkg"
mkdir -p "$PKG_DIR/CONTROL" "$PKG_DIR/usr/sbin" "$PKG_DIR/etc/init.d" \
  "$PKG_DIR/usr/libexec" "$PKG_DIR/etc/config"
cp "$BINARY" "$PKG_DIR/usr/sbin/netgrip"
chmod 755 "$PKG_DIR/usr/sbin/netgrip"
cp "$REPO_ROOT/deploy/openwrt/netgrip/files/netgrip.init" "$PKG_DIR/etc/init.d/netgrip"
cp "$REPO_ROOT/deploy/openwrt/netgrip/files/etc/config/netgrip" "$PKG_DIR/etc/config/netgrip"
chmod 755 "$PKG_DIR/etc/init.d/netgrip"
cp "$REPO_ROOT/deploy/openwrt/netgrip/files/netgrip-restore-rules" "$PKG_DIR/usr/libexec/netgrip-restore-rules"
chmod 755 "$PKG_DIR/usr/libexec/netgrip-restore-rules"
cp "$REPO_ROOT/deploy/openwrt/netgrip/files/usr/libexec/netgrip-heal-register" "$PKG_DIR/usr/libexec/netgrip-heal-register"
chmod 755 "$PKG_DIR/usr/libexec/netgrip-heal-register"
# WebDAV (#826): the package Makefile installs this init script, so it has to
# be in the staging tree or every SDK build dies at .pkgdir (#889).
cp "$REPO_ROOT/deploy/openwrt/netgrip/files/etc/init.d/webdav" "$PKG_DIR/etc/init.d/webdav"
chmod 755 "$PKG_DIR/etc/init.d/webdav"
# Parental schedules in nftables (#1225): its own service so the schedules
# survive the panel being stopped.
cp "$REPO_ROOT/deploy/openwrt/netgrip/files/etc/init.d/netgrip-parental" "$PKG_DIR/etc/init.d/netgrip-parental"
chmod 755 "$PKG_DIR/etc/init.d/netgrip-parental"

# CONTROL files
printf "/etc/config/netgrip\n" > "$PKG_DIR/CONTROL/conffiles"
cat > "$PKG_DIR/CONTROL/control" << CTRL
Package: netgrip
Version: ${PKG_VERSION:-0.0.0}-${PKG_RELEASE:-1}
License: AGPL-3.0-only
Section: utils
Architecture: ${PKG_ARCH}
Depends: ethtool-full, rpcd-mod-rpcsys
Maintainer: Nacho <netgrip@cloudless.club>
Description: Lightweight on-router companion panel for OpenWrt
 Simple visual panel for OpenWrt: dashboard plus service
 toggles that deploy real configuration with snapshot and rollback.
CTRL

cat > "$PKG_DIR/CONTROL/postinst" << 'POSTINST'
#!/bin/sh
if [ -n "$IPKG_INSTROOT" ]; then exit 0; fi
# apk does not overwrite an existing /etc/init.d script (it stages the new
# one as .apk-new). The packaged init script must win on upgrades; local
# customizations live in UCI instead (#210).
#
# #210 migration: carry a local -port edit from the old init script into
# netgrip.main.port so the upgrade does not lose it. The old default (8080)
# is NOT migrated: 8090 exists precisely to avoid the GL.iNet uhttpd
# collision.
if [ -f /etc/init.d/netgrip ]; then
  old_port=$(sed -n 's/.*-port \([0-9][0-9]*\).*/\1/p' /etc/init.d/netgrip | head -n1)
  if [ -n "$old_port" ] && [ "$old_port" != "8080" ] && [ "$old_port" != "8090" ]; then
    touch /etc/config/netgrip
    grep -q "config panel 'main'" /etc/config/netgrip 2>/dev/null || printf "config panel 'main'\n" >> /etc/config/netgrip
    uci set netgrip.main.port="$old_port" 2>/dev/null || true
    uci commit netgrip 2>/dev/null || true
  fi
fi
if [ -f /etc/init.d/netgrip.apk-new ]; then
  cp /etc/init.d/netgrip.apk-new /etc/init.d/netgrip
  rm -f /etc/init.d/netgrip.apk-new
  chmod 755 /etc/init.d/netgrip
fi
# A standalone netpulse agent must not keep running next to netgrip: netgrip
# embeds the agent, running both is NOT supported. Stop it now (closing the
# double-push window); the first netgrip start adopts its config and removes
# the rest of the standalone artifacts.
if [ -f /etc/netpulse-agent.env ] || [ -f /usr/sbin/netpulse-agent ] || [ -f /etc/init.d/netpulse-agent ]; then
  echo "netgrip: standalone netpulse-agent detected."
  echo "netgrip: netgrip embeds the netpulse agent, running both is NOT supported."
  echo "netgrip: its config will be adopted and the standalone removed on first start."
  if [ -x /etc/init.d/netpulse-agent ]; then
    /etc/init.d/netpulse-agent stop >/dev/null 2>&1 || true
  fi
fi
/etc/init.d/netgrip enable 2>/dev/null || true
/etc/init.d/netgrip-parental enable 2>/dev/null || true
# An upgrade leaves the parental table loaded; load it only when it is missing.
nft list table inet netgrip >/dev/null 2>&1 || /etc/init.d/netgrip-parental start 2>/dev/null || true
/etc/init.d/netgrip restart 2>/dev/null || true
# Survive sysupgrades: the apk registry does not survive, but the
# preserved files do, so procd starts the panel on first boot.
# /etc/netgrip/ keeps the netpulse embedded-agent env across upgrades;
# the tokens, secret and epoch keep paired phones in (#1929).
for f in /usr/sbin/netgrip /etc/init.d/netgrip /etc/rc.d/S99netgrip /etc/init.d/netgrip-parental /etc/rc.d/S21netgrip-parental /usr/libexec/netgrip-restore-rules /usr/libexec/netgrip-heal-register /etc/netgrip/ /etc/netgrip.tokens /etc/netgrip.secret /etc/netgrip.epoch /etc/netgrip-lan.json; do
  grep -qxF "$f" /etc/sysupgrade.conf 2>/dev/null || echo "$f" >> /etc/sysupgrade.conf
done
exit 0
POSTINST
chmod 755 "$PKG_DIR/CONTROL/postinst"

cat > "$PKG_DIR/CONTROL/prerm" << 'PRERM'
#!/bin/sh
/etc/init.d/netgrip stop 2>/dev/null || true
/etc/init.d/netgrip disable 2>/dev/null || true
/etc/init.d/netgrip-parental disable 2>/dev/null || true
# opkg runs this on upgrade too, with PKG_UPGRADE=1. The rules stay loaded and
# webdav stays enabled then: the postinst does not enable it again.
if [ "$PKG_UPGRADE" != "1" ]; then
  # The panel loads its tables again while it runs, so wait for it to exit.
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    pidof netgrip >/dev/null 2>&1 || break
    sleep 1
  done
  /etc/init.d/netgrip-parental stop 2>/dev/null || true
  nft delete table inet netgrip_quota 2>/dev/null || true
  nft delete table netdev netgrip_acl 2>/dev/null || true
  nft delete table bridge netgrip_acl 2>/dev/null || true
  /etc/init.d/webdav stop 2>/dev/null || true
  /etc/init.d/webdav disable 2>/dev/null || true
fi
exit 0
PRERM
chmod 755 "$PKG_DIR/CONTROL/prerm"

OUT_DIR="$REPO_ROOT/dist/packages"
mkdir -p "$OUT_DIR"

if [ "$FORMAT" = "ipk" ]; then
  echo "  Building .ipk..."
  "$SDK_DIR/scripts/ipkg-build" "$PKG_DIR" "$OUT_DIR"
  echo "  IPK: $(ls "$OUT_DIR"/netgrip_*.ipk)"

elif [ "$FORMAT" = "apk" ]; then
  echo "  Building .apk via SDK..."
  # Source-less Makefile with no-op Build/Compile: the prebuilt binary and
  # its files are staged in files/, so the SDK compiles nothing.
  PKG_DIR_SDK="$SDK_DIR/package/utils/netgrip"
  mkdir -p "$PKG_DIR_SDK/files"
  cp -r "$PKG_DIR/usr" "$PKG_DIR/etc" "$PKG_DIR_SDK/files/"
  cp "$REPO_ROOT/deploy/openwrt/netgrip/Makefile" "$PKG_DIR_SDK/Makefile"
  sed -i "s/^PKG_VERSION:=.*/PKG_VERSION:=${PKG_VERSION:-0.0.0}/; s/^PKG_RELEASE:=.*/PKG_RELEASE:=${PKG_RELEASE:-1}/" "$PKG_DIR_SDK/Makefile"

  cd "$SDK_DIR"
  # A valid .config without a terminal (the 25.12 SDK invokes menuconfig
  # when .config is missing and dies with 'Error opening terminal' in CI).
  make defconfig >/dev/null 2>&1 || true
  make package/netgrip/compile V=s 2>&1 | tail -15
  find bin/packages -name "netgrip*.apk" -exec cp {} "$OUT_DIR/" \;
  echo "  APK: $(ls "$OUT_DIR"/netgrip*.apk 2>/dev/null || echo 'NOT FOUND')"

else
  echo "ERROR: FORMAT must be ipk or apk" >&2
  exit 1
fi

echo "=== package.sh: OK ==="
