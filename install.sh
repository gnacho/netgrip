#!/bin/sh
# netgrip one-line installer for OpenWrt (POSIX sh, busybox ash compatible).
#
# Usage (on the router):
#   wget -qO- https://raw.githubusercontent.com/gnacho/netgrip/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/gnacho/netgrip/main/install.sh | sh
#
# Env overrides (for testing local builds):
#   NETGRIP_VERSION=vX.Y.Z   install that release tag instead of latest
#   NETGRIP_ASSET_BASE=URL   download assets from URL/<asset> instead of the
#                            GitHub release (e.g. a local http.server)
#   NETGRIP_REMOVE_AGENT=1|0 remove (or keep) a standalone NetPulse agent
#                            without asking on the terminal
#
# Exit codes: 1 usage/privileges, 2 no downloader, 3 unsupported arch or
# package manager, 4 download/resolve failure, 5 install/service failure.

set -eu

REPO="gnacho/netgrip"
RELEASES_URL="https://github.com/${REPO}/releases"
VERSION="${NETGRIP_VERSION:-}"
ASSET_BASE="${NETGRIP_ASSET_BASE:-}"

say() { echo "netgrip: $*"; }
die() { code=$1; shift; say "ERROR: $*" >&2; exit "$code"; }

[ "$(id -u)" = 0 ] || die 1 "run as root on the router (ssh root@<router>)"

# ---------------------------------------------------------- pkg manager --
if command -v apk >/dev/null 2>&1; then
  PKGR=apk
  # --print-arch reports apk's generic build ABI, not OpenWrt's package target.
  PKG_ARCH=$(awk 'NF && $1 != "all" && $1 != "noarch" { print $1; exit }' /etc/apk/arch 2>/dev/null || true)
  [ -n "$PKG_ARCH" ] || PKG_ARCH=$(apk --print-arch 2>/dev/null || true)
elif command -v opkg >/dev/null 2>&1; then
  PKGR=opkg
  # Select the installable native architecture with the highest priority.
  PKG_ARCH=$(opkg print-architecture 2>/dev/null | awk '
    tolower($1) == "arch" && $2 != "all" && $2 != "noarch" {
      priority = $3 + 0
      if (!found || priority >= best) { arch = $2; best = priority; found = 1 }
    }
    END { print arch }
  ')
else
  die 3 "neither apk nor opkg found (OpenWrt 24.10 or newer required)"
fi
[ -n "$PKG_ARCH" ] || die 3 "could not determine the native package architecture"

# ------------------------------------------------------- OpenWrt release --
# Release .ipk assets are built with the OpenWrt 24.10 SDK: the new tar.gz
# package format that 21.02-23.05 opkg cannot read, and the build also needs
# ethtool-full, which only exists in the 24.10+ feeds. On older releases opkg
# answers with "unknown package" and "incompatible with the architectures
# configured" (its own architecture list), which points nowhere. Check the
# release before downloading and explain what to do instead (#1043). apk only
# ships on 25.12+, so it needs no check.
if [ "$PKGR" = opkg ]; then
  _release=$(sed -n 's/^DISTRIB_RELEASE=//p' /etc/openwrt_release 2>/dev/null | tr -d "\"'" | head -n 1)
  _major=$(printf '%s' "$_release" | sed -n 's/^\([0-9][0-9]*\)\..*/\1/p')
  _minor=$(printf '%s' "$_release" | sed -n 's/^[0-9][0-9]*\.\([0-9][0-9]*\).*/\1/p')
  # Development snapshots report no numeric release: let opkg decide there.
  if [ -n "$_major" ] && [ -n "$_minor" ]; then
    _minor=${_minor#0}
    [ -n "$_minor" ] || _minor=0
    if [ "$_major" -lt 24 ] || { [ "$_major" -eq 24 ] && [ "$_minor" -lt 10 ]; }; then
      die 3 "OpenWrt $_release is not supported: NetGrip needs 24.10 or newer. Older releases cannot read the package format and their feeds lack ethtool-full. Vendor firmware based on 21.02 or 23.05 has to be replaced with upstream OpenWrt before installing: https://openwrt.org/toh/start"
    fi
  fi
fi

# ----------------------------------------------------------- Go ABI arch --
# Package architectures are target-specific; release binaries use the much
# smaller set of Go ABI families. Packages retain the exact package architecture
# so several packages can reuse one generic release binary without collisions.
case "$PKG_ARCH" in
  x86_64) ASSET_ARCH=amd64 ;;
  aarch64|aarch64_*) ASSET_ARCH=arm64 ;;
  arm_arm926ej-s*|arm_xscale*|arm_fa526*) ASSET_ARCH=armv5 ;;
  arm_arm1176jzf-s*|arm_mpcore*) ASSET_ARCH=armv6 ;;
  armv7|arm_cortex-*|arm_*) ASSET_ARCH=armv7 ;;
  mipsel|mipsel_*) ASSET_ARCH=mipsle ;;
  mips|mips_*) ASSET_ARCH=mips ;;
  *)
    die 3 "unsupported package architecture: $PKG_ARCH"
    ;;
esac

# -------------------------------------------------------------- download --
fetch() {
  _url=$1
  _dest=$2
  rm -f "$_dest"
  if command -v wget >/dev/null 2>&1; then
    wget -q -T 30 -O "$_dest" "$_url" && [ -s "$_dest" ] && return 0
    rm -f "$_dest"
  fi
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --connect-timeout 20 -o "$_dest" "$_url" && [ -s "$_dest" ] && return 0
    rm -f "$_dest"
  fi
  return 1
}

command -v wget >/dev/null 2>&1 || command -v curl >/dev/null 2>&1 \
  || die 2 "need wget or curl to download (opkg/apt install one first)"

# ------------------------------------------------------------ latest tag --
latest_tag() {
  # Assets carry the version in their names, so the tag must be resolved
  # first. busybox wget has no -S/header mode, so the first route is the
  # GitHub API (small JSON, "tag_name" extracted with sed). The API is rate
  # limited to 60 requests per hour per IP, which a shared CGNAT address
  # exhausts easily (#1295): when it answers nothing, follow the
  # releases/latest redirect or read the releases atom feed instead.
  _api="https://api.github.com/repos/${REPO}/releases/latest"
  _atom="https://github.com/${REPO}/releases.atom"
  _tag=""
  if command -v curl >/dev/null 2>&1; then
    _tag=$(curl -fsSL --connect-timeout 20 "$_api" 2>/dev/null \
      | sed -n 's/.*"tag_name": *"\(v[0-9][^"]*\)".*/\1/p' | head -n 1)
    if [ -z "$_tag" ]; then
      _tag=$(curl -fsSL --connect-timeout 20 -o /dev/null -w '%{url_effective}' \
        "https://github.com/${REPO}/releases/latest" 2>/dev/null \
        | sed -n 's|.*/releases/tag/\(v[0-9][^/]*\).*|\1|p' | head -n 1)
    fi
  fi
  if [ -z "$_tag" ] && command -v wget >/dev/null 2>&1; then
    _tag=$(wget -q -T 30 -O - "$_api" 2>/dev/null \
      | sed -n 's/.*"tag_name": *"\(v[0-9][^"]*\)".*/\1/p' | head -n 1)
    if [ -z "$_tag" ]; then
      _tag=$(wget -q -T 30 -O - "$_atom" 2>/dev/null \
        | sed -n 's|.*releases/tag/\(v[0-9][^"]*\)".*|\1|p' | head -n 1)
    fi
  fi
  echo "$_tag"
}

if [ -z "$VERSION" ]; then
  VERSION=$(latest_tag) || true
  case "$VERSION" in
    v[0-9]*) ;;
    *) die 4 "could not resolve the latest release tag; set NETGRIP_VERSION=vX.Y.Z" ;;
  esac
fi
say "installing netgrip $VERSION ($PKG_ARCH -> $ASSET_ARCH, $PKGR)"

# --------------------------------------------------------------- package --
VER_NUM=${VERSION#v}
if [ -z "$ASSET_BASE" ]; then
  ASSET_BASE="${RELEASES_URL}/download/${VERSION}"
fi
if [ "$PKGR" = apk ]; then
  # Release assets for apk carry the Go ABI (arm64, aarch64_generic) or the
  # OpenWrt package arch (aarch64_cortex-a72), never both for the same target.
  # Try the names that can exist, quietly, and keep the one that answers (#665).
  ASSET_CANDIDATES="netgrip-${VER_NUM}-r1-${ASSET_ARCH}.apk netgrip-${VER_NUM}-r1-${PKG_ARCH}.apk"
else
  ASSET_CANDIDATES="netgrip_${VER_NUM}-1_${PKG_ARCH}.ipk"
fi

TMP=$(mktemp -d) || die 4 "mktemp failed"
trap 'rm -rf "$TMP"' EXIT INT TERM

ASSET=
URL=
FETCH_ERR=$TMP/fetch.err
for candidate in $ASSET_CANDIDATES; do
  if fetch "${ASSET_BASE%/}/$candidate" "$TMP/$candidate" 2>"$FETCH_ERR"; then
    ASSET=$candidate
    URL="${ASSET_BASE%/}/$candidate"
    break
  fi
done
if [ -z "$ASSET" ]; then
  if [ -s "$FETCH_ERR" ]; then
    sed 's/^/  /' "$FETCH_ERR" >&2
  fi
  die 4 "download failed; check network/DNS/TLS and asset availability; use an HTTPS-capable wget or curl: $RELEASES_URL"
fi
say "downloading $URL"

# --------------------------------------------------------------- integrity --
# Every asset ships with a <asset>.sha256 sidecar (deploy/sign-release.go).
# Compare it before handing the file to the package manager: a partial or
# mixed-up download is caught here, and so is an asset that does not match
# what the release published. The sidecar comes over the same HTTPS channel,
# so this checks the file, not who published it (#1045).
verify_asset() {
  _asset=$1
  _sidecar_url="${ASSET_BASE%/}/$_asset.sha256"
  if ! fetch "$_sidecar_url" "$TMP/$_asset.sha256"; then
    say "WARNING: no checksum published for $_asset, installing without verification"
    return 0
  fi
  if ! command -v sha256sum >/dev/null 2>&1; then
    say "WARNING: sha256sum not available, installing without verification"
    return 0
  fi
  _want=$(awk 'NR == 1 { print $1; exit }' "$TMP/$_asset.sha256")
  _got=$(sha256sum "$TMP/$_asset" | awk 'NR == 1 { print $1; exit }')
  if [ -z "$_want" ] || [ "$_want" != "$_got" ]; then
    die 5 "checksum mismatch for $_asset: the download is corrupt or does not match the release"
  fi
  say "checksum verified"
}
verify_asset "$ASSET"


# --------------------------------------------- standalone NetPulse agent --
# NetGrip embeds its own always-on NetPulse agent. A separate standalone
# netpulse-agent is not supported next to it: NetGrip adopts its config and
# removes it on first start. Warn up front and let the operator remove it now.
NETGRIP_AGENT_ROOT="${NETGRIP_AGENT_ROOT:-}"

agent_artifacts_present() {
  for _p in etc/init.d/netpulse-agent usr/sbin/netpulse-agent usr/sbin/netpulse-watchdog etc/crontabs/root etc/config/netpulse-agent etc/netpulse-agent.env; do
    _f="$NETGRIP_AGENT_ROOT/$_p"
    [ -f "$_f" ] || continue
    case "$_p" in
      etc/crontabs/root) grep -q netpulse-watchdog "$_f" && return 0 ;;
      etc/config/netpulse-agent) grep -q "^[[:space:]]*option[[:space:]]*server[[:space:]]*'[^']" "$_f" && return 0 ;;
      *) return 0 ;;
    esac
  done
  if [ -z "$NETGRIP_AGENT_ROOT" ] && command -v pidof >/dev/null 2>&1 && pidof netpulse-agent >/dev/null 2>&1; then
    return 0
  fi
  return 1
}

agent_package_installed() {
  case "$PKGR" in
    apk) apk info -e netpulse-agent >/dev/null 2>&1 ;;
    opkg) opkg list-installed 2>/dev/null | grep -q '^netpulse-agent ' ;;
    *) return 1 ;;
  esac
}

# Keep the standalone configuration for NetGrip to adopt: the env file is
# left in place, and a UCI package config is exported to the env file first.
export_uci_agent_config() {
  _envf="$NETGRIP_AGENT_ROOT/etc/netpulse-agent.env"
  [ -f "$_envf" ] && return 0
  [ -f "$NETGRIP_AGENT_ROOT/etc/config/netpulse-agent" ] || return 1
  command -v uci >/dev/null 2>&1 || return 1
  _ng_server=$(uci -q get netpulse-agent.main.server 2>/dev/null || true)
  _ng_token=$(uci -q get netpulse-agent.main.token 2>/dev/null || true)
  _ng_slug=$(uci -q get netpulse-agent.main.slug 2>/dev/null || true)
  [ -n "$_ng_server" ] && [ -n "$_ng_token" ] && [ -n "$_ng_slug" ] || return 1
  mkdir -p "$NETGRIP_AGENT_ROOT/etc" || return 1
  (
    umask 077
    {
      echo "# migrated from UCI by the netgrip installer"
      echo "NETPULSE_SERVER=$_ng_server"
      echo "NETPULSE_SLUG=$_ng_slug"
      echo "NETPULSE_TOKEN=$_ng_token"
      for _pair in interval:NETPULSE_INTERVAL scan_interval:NETPULSE_SCAN_INTERVAL wan_target:NETPULSE_WAN_TARGET gw_target:NETPULSE_GW_TARGET server_fp:NETPULSE_SERVER_FP; do
        _key=${_pair%%:*}
        _var=${_pair#*:}
        _val=$(uci -q get "netpulse-agent.main.$_key" 2>/dev/null || true)
        [ -n "$_val" ] && echo "$_var=$_val"
      done
      echo "NETPULSE_ENABLED=1"
    } > "$_envf"
  ) || return 1
  chmod 600 "$_envf" 2>/dev/null || true
  return 0
}

remove_standalone_agent() {
  export_uci_agent_config || true
  _init="$NETGRIP_AGENT_ROOT/etc/init.d/netpulse-agent"
  if [ -x "$_init" ]; then
    "$_init" stop >/dev/null 2>&1 || true
    "$_init" disable >/dev/null 2>&1 || true
  fi
  if [ -z "$NETGRIP_AGENT_ROOT" ] && command -v pidof >/dev/null 2>&1; then
    for _ng_pid in $(pidof netpulse-agent 2>/dev/null || true); do
      kill "$_ng_pid" 2>/dev/null || true
    done
  fi
  if agent_package_installed; then
    case "$PKGR" in
      apk) apk del netpulse-agent >/dev/null 2>&1 || true ;;
      opkg) opkg remove netpulse-agent >/dev/null 2>&1 || true ;;
    esac
  fi
  rm -f "$NETGRIP_AGENT_ROOT/etc/init.d/netpulse-agent" \
        "$NETGRIP_AGENT_ROOT/usr/sbin/netpulse-agent" \
        "$NETGRIP_AGENT_ROOT/usr/sbin/netpulse-watchdog" \
        "$NETGRIP_AGENT_ROOT/tmp/netpulse-agent.heartbeat" \
        "$NETGRIP_AGENT_ROOT/etc/config/netpulse-agent"
  _cron="$NETGRIP_AGENT_ROOT/etc/crontabs/root"
  if [ -f "$_cron" ] && grep -q netpulse-watchdog "$_cron"; then
    # sed, not grep -v: grep exits 1 when no line survives, so a crontab that
    # only held the watchdog was never replaced. sed fails only on an error.
    sed '/netpulse-watchdog/d' "$_cron" > "$_cron.ng" && mv "$_cron.ng" "$_cron"
  fi
  if [ -z "$NETGRIP_AGENT_ROOT" ] && [ -x /etc/init.d/cron ]; then
    /etc/init.d/cron restart >/dev/null 2>&1 || true
  fi
}

is_yes() {
  case "$1" in y|Y|yes|YES) return 0 ;; *) return 1 ;; esac
}

if agent_artifacts_present; then
  say "WARNING: a standalone NetPulse agent is installed on this router."
  say "NetGrip embeds its own NetPulse agent; running both is not supported."
  say "On first start NetGrip adopts its configuration and removes the standalone service."
  case "${NETGRIP_REMOVE_AGENT:-}" in
    1|y|Y|yes|YES|true)
      remove_standalone_agent
      say "standalone NetPulse agent removed (its configuration is kept for adoption)"
      ;;
    0|n|N|no|NO|false)
      say "keeping the standalone agent for now; NetGrip adopts and removes it on first start"
      ;;
    *)
      if [ -r /dev/tty ] && [ -w /dev/tty ]; then
        printf 'Remove the standalone NetPulse agent now? [y/N] ' > /dev/tty
        if read -r _ng_answer < /dev/tty && is_yes "$_ng_answer"; then
          remove_standalone_agent
          say "standalone NetPulse agent removed (its configuration is kept for adoption)"
        else
          say "keeping the standalone agent for now; NetGrip adopts and removes it on first start"
        fi
      else
        say "no terminal to ask; set NETGRIP_REMOVE_AGENT=1 to remove it now (NetGrip adopts and removes it on first start)"
      fi
      ;;
  esac
fi

# --------------------------------------------------------------- install --
case "$PKGR" in
  apk)
    apk add --allow-untrusted "$TMP/$ASSET" || die 5 "apk add failed"
    ;;
  opkg)
    opkg install "$TMP/$ASSET" || die 5 "opkg install failed"
    ;;
esac

if [ -x /etc/init.d/netgrip ]; then
  /etc/init.d/netgrip enable || die 5 "could not enable the service"
  /etc/init.d/netgrip restart || die 5 "service failed to start; check with: logread | grep netgrip"
else
  die 5 "package installed but /etc/init.d/netgrip is missing"
fi

# ------------------------------------------------------------ final info --
lan_ip() {
  if command -v ubus >/dev/null 2>&1 && command -v jsonfilter >/dev/null 2>&1; then
    ubus call network.interface.lan status 2>/dev/null \
      | jsonfilter -e '@["ipv4-address"][0].address' 2>/dev/null && return 0
  fi
  if command -v uci >/dev/null 2>&1; then
    uci -q get network.lan.ipaddr 2>/dev/null && return 0
  fi
  echo "192.168.1.1"
}

say "done. netgrip $VERSION is running."
say "open the panel: http://$(lan_ip):8090"
say "log in with the router root password; the setup wizard opens on first run."
