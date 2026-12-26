#!/usr/bin/env bash
# Headscale + Headplane on a fresh VPS, for NetGrip remote access.
#
#   curl -fsSL https://raw.githubusercontent.com/gnacho/netgrip/main/deploy/headscale/install.sh \
#     | sudo bash -s -- --domain headscale.example.com
#
# What it does (Debian 12/13, Ubuntu 22.04/24.04, amd64/arm64):
#   - Headscale from the official .deb (pinned version, sha256 checked), systemd, SQLite.
#   - Embedded DERP relay + STUN (UDP 3478), so routers behind CGNAT still connect.
#     Tailscale's public relays are NOT used: nothing depends on a third party.
#   - Caddy from its official apt repo, automatic HTTPS for the domain.
#   - Headplane (web UI) from its official container image, at https://<domain>/admin.
#   - A user, a Headplane API key and a router pre-auth key, printed at the end and
#     saved to /root/headscale-credentials.txt (mode 600).
#
# Safe to run again: it keeps the database, keys and secrets, and rewrites configs
# (the previous ones are kept as *.bak-<date>).
#
# Options:
#   --domain NAME        public name of this server (required; must point to this VPS)
#   --email ADDRESS      contact for Let's Encrypt (optional)
#   --user NAME          Headscale user for your devices (default: home)
#   --no-ui              skip Headplane (no container runtime installed)
#   --force              continue even if the domain does not resolve to this VPS
#   -h, --help           show this help
#
# Environment overrides: HEADSCALE_VERSION, HEADPLANE_VERSION,
#   TLS_MODE=internal (self-signed, for tests without a public domain).

set -euo pipefail

HEADSCALE_VERSION="${HEADSCALE_VERSION:-0.29.9}"
HEADPLANE_VERSION="${HEADPLANE_VERSION:-0.8.3}"
TLS_MODE="${TLS_MODE:-acme}"
DOMAIN=""
EMAIL=""
HS_USER="home"
WITH_UI=1
FORCE=0
STAMP="$(date +%Y%m%d-%H%M%S)"
CREDS=/root/headscale-credentials.txt

say()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m ok\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m !!\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }
# Piped into `bash -s` (the documented way to run this) $0 is "bash" and there
# is no file anywhere to read the header comment from, so the long help is
# genuinely unavailable. Say the essentials instead of nothing: sed exits 2 on
# the file it cannot open, and pipefail used to carry that straight out of the
# script before the exit 0 next to the call (#1574).
usage() {
  _help="$(sed -n '2,/^set -euo/p' "$0" 2>/dev/null | sed -e '$d' -e 's/^# \{0,1\}//' || true)"
  if [ -n "$_help" ]; then
    printf '%s\n' "$_help"
    return 0
  fi
  cat <<'USAGE'
Headscale + Headplane on a fresh VPS, for NetGrip remote access.

  install.sh --domain NAME [--email ADDRESS] [--user NAME] [--no-ui] [--force]

  --domain NAME      public name of this server (required; must point to this VPS)
  --email ADDRESS    contact for Let's Encrypt (optional)
  --user NAME        Headscale user to create (default: home)
  --no-ui            skip Headplane, the web UI
  --force            carry on even if the domain does not resolve here yet

Read from a pipe, so the full help in the file header is not available.
The guide: https://github.com/gnacho/netgrip/blob/main/docs/headscale.md
USAGE
}
# Without this the two shifts (here and at the end of the loop) run out of
# arguments and set -e kills the script with no message at all, which is the
# worst answer for something people pipe into sudo bash.
need() {
  case "${2:-}" in
    "") die "$1 needs a value (see --help)" ;;
    -*) die "$1 needs a value, got the option $2 (see --help)" ;;
  esac
}

while [ $# -gt 0 ]; do
  case "$1" in
    --domain) need "$@"; DOMAIN="$2"; shift ;;
    --email)  need "$@"; EMAIL="$2"; shift ;;
    --user)   need "$@"; HS_USER="$2"; shift ;;
    --no-ui)  WITH_UI=0 ;;
    --force)  FORCE=1 ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1 (see --help)" ;;
  esac
  shift
done

# ---------------------------------------------------------------- checks
[ "$(id -u)" -eq 0 ] || die "run as root (sudo bash install.sh ...)"

if [ -z "$DOMAIN" ] && [ -r /dev/tty ]; then
  printf 'Public domain for this server (e.g. headscale.example.com): ' >/dev/tty
  read -r DOMAIN </dev/tty || true
fi
[ -n "$DOMAIN" ] || die "--domain is required"
[[ "$DOMAIN" =~ ^([a-zA-Z0-9-]+\.)+[a-zA-Z]{2,}$ ]] || die "invalid domain: $DOMAIN"
[[ "$HS_USER" =~ ^[a-z0-9][a-z0-9._-]*$ ]] || die "invalid user name: $HS_USER"
case "$TLS_MODE" in acme|internal) ;; *) die "TLS_MODE must be acme or internal" ;; esac

[ -r /etc/os-release ] || die "cannot detect the OS"
. /etc/os-release
case "${ID:-}" in
  debian|ubuntu) ;;
  *) case " ${ID_LIKE:-} " in *" debian "*) warn "untested distribution ($ID), continuing" ;; *) die "only Debian and Ubuntu are supported" ;; esac ;;
esac
command -v systemctl >/dev/null || die "systemd is required"
ARCH="$(dpkg --print-architecture)"
case "$ARCH" in amd64|arm64) ;; *) die "unsupported architecture: $ARCH (amd64 or arm64)" ;; esac

export DEBIAN_FRONTEND=noninteractive
say "Installing base packages"
apt-get update -qq
apt-get install -y -qq curl ca-certificates gnupg openssl iproute2 >/dev/null
ok "base packages"

PUBLIC_IP="$(curl -4fsS --max-time 8 https://ifconfig.me 2>/dev/null || true)"
# `ip route get` exits 2 when there is no route (an IPv6-only VPS, where the
# curl above also found nothing), and pipefail would turn that into a silent
# exit. An empty PUBLIC_IP is handled: it only drops the DERP ipv4 hint.
[ -n "$PUBLIC_IP" ] || PUBLIC_IP="$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' || true)"
DNS_IP="$(getent ahostsv4 "$DOMAIN" 2>/dev/null | awk 'NR==1{print $1}' || true)"
if [ "$TLS_MODE" = acme ]; then
  if [ -z "$DNS_IP" ]; then
    [ "$FORCE" = 1 ] || die "$DOMAIN does not resolve yet. Create an A record pointing to ${PUBLIC_IP:-this VPS} and retry (or --force)"
    warn "$DOMAIN does not resolve; HTTPS will fail until it does"
  elif [ -n "$PUBLIC_IP" ] && [ "$DNS_IP" != "$PUBLIC_IP" ]; then
    [ "$FORCE" = 1 ] || die "$DOMAIN points to $DNS_IP but this VPS is $PUBLIC_IP. Fix the A record or use --force"
    warn "$DOMAIN points to $DNS_IP, this VPS is $PUBLIC_IP"
  else
    ok "$DOMAIN -> $DNS_IP"
  fi
fi

for port in 80 443; do
  owner="$(ss -Htlnp "sport = :$port" 2>/dev/null | sed -n 's/.*users:(("\([^"]*\)".*/\1/p' | head -1 || true)"
  if [ -n "$owner" ] && [ "$owner" != caddy ]; then
    die "TCP port $port is in use by '$owner'. This script needs 80 and 443 for Caddy"
  fi
done

# ---------------------------------------------------------------- headscale
say "Installing Headscale $HEADSCALE_VERSION"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
DEB="headscale_${HEADSCALE_VERSION}_linux_${ARCH}.deb"
REL="https://github.com/juanfont/headscale/releases/download/v${HEADSCALE_VERSION}"
curl -fsSL -o "$TMP/$DEB" "$REL/$DEB"
curl -fsSL -o "$TMP/checksums.txt" "$REL/checksums.txt"
( cd "$TMP" && grep " $DEB\$" checksums.txt | sha256sum -c --status ) || die "checksum mismatch for $DEB"
ok "sha256 verified"
apt-get install -y -qq "$TMP/$DEB" >/dev/null
# `headscale version` prints "headscale version v0.29.9", so take the last
# field: that also works if upstream goes back to printing the number alone.
ok "headscale $(headscale version 2>/dev/null | head -1 | awk '{print $NF}')"

[ -f /etc/headscale/config.yaml ] && cp -a /etc/headscale/config.yaml "/etc/headscale/config.yaml.bak-$STAMP"
DERP_IPV4=""
case "$PUBLIC_IP" in ''|10.*|192.168.*|172.1[6-9].*|172.2[0-9].*|172.3[01].*) ;; *) DERP_IPV4="    ipv4: $PUBLIC_IP" ;; esac
cat > /etc/headscale/config.yaml <<EOF
# Written by NetGrip's install.sh on $STAMP. Reference: /usr/share/doc/headscale/examples/
server_url: https://$DOMAIN
listen_addr: 127.0.0.1:8080
metrics_listen_addr: 127.0.0.1:9090
grpc_listen_addr: 127.0.0.1:50443
grpc_allow_insecure: false
trusted_proxies: ["127.0.0.1/32"]
noise:
  private_key_path: /var/lib/headscale/noise_private.key
prefixes:
  v4: 100.64.0.0/10
  v6: fd7a:115c:a1e0::/48
  allocation: sequential
derp:
  server:
    enabled: true
    region_id: 999
    region_code: "home"
    region_name: "Own relay"
    verify_clients: true
    stun_listen_addr: "0.0.0.0:3478"
    private_key_path: /var/lib/headscale/derp_server_private.key
    automatically_add_embedded_derp_region: true
$DERP_IPV4
  # No Tailscale relays: only the embedded one above.
  urls: []
  paths: []
  auto_update_enabled: false
  update_frequency: 3h
disable_check_updates: false
node:
  expiry: 0
  ephemeral:
    inactivity_timeout: 30m
database:
  type: sqlite
  sqlite:
    path: /var/lib/headscale/db.sqlite
    write_ahead_log: true
log:
  level: info
  format: text
policy:
  # database: ACLs are edited from Headplane
  mode: database
dns:
  magic_dns: true
  base_domain: mesh.$DOMAIN
  # Keep each device's own DNS (routers often run AdGuard/dnsmasq)
  override_local_dns: false
  nameservers:
    global: []
    split: {}
  search_domains: []
  extra_records: []
unix_socket: /var/run/headscale/headscale.sock
unix_socket_permission: "0770"
logtail:
  enabled: false
EOF
chown root:headscale /etc/headscale/config.yaml
chmod 640 /etc/headscale/config.yaml
mkdir -p /var/lib/headscale
chown -R headscale:headscale /var/lib/headscale
runuser -u headscale -- headscale configtest >/dev/null 2>"$TMP/configtest.log" \
  || { cat "$TMP/configtest.log" >&2; die "headscale configtest failed"; }
systemctl enable -q headscale
systemctl restart headscale
for _ in $(seq 1 30); do curl -fs -o /dev/null http://127.0.0.1:8080/health && break; sleep 1; done
curl -fs -o /dev/null http://127.0.0.1:8080/health || { journalctl -u headscale -n 20 --no-pager >&2; die "headscale did not start"; }
ok "headscale running"

# ---------------------------------------------------------------- caddy
say "Installing Caddy"
if ! command -v caddy >/dev/null; then
  curl -fsSL https://dl.cloudsmith.io/public/caddy/stable/gpg.key | gpg --dearmor --yes -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
  curl -fsSL https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt > /etc/apt/sources.list.d/caddy-stable.list
  apt-get update -qq
  apt-get install -y -qq caddy >/dev/null
fi
ok "$(caddy version | awk '{print "caddy "$1}')"

[ -f /etc/caddy/Caddyfile ] && cp -a /etc/caddy/Caddyfile "/etc/caddy/Caddyfile.bak-$STAMP"
{
  if [ -n "$EMAIL" ]; then printf '{\n\temail %s\n}\n\n' "$EMAIL"; fi
  printf '%s {\n' "$DOMAIN"
  if [ "$TLS_MODE" = internal ]; then printf '\ttls internal\n'; fi
  cat <<'EOF'
	header {
		Strict-Transport-Security "max-age=31536000"
		X-Content-Type-Options "nosniff"
		Referrer-Policy "strict-origin-when-cross-origin"
		-Server
	}
EOF
  # With --no-ui nothing listens on 3000: send the root to headscale instead
  # of to a 502.
  if [ "$WITH_UI" = 1 ]; then
    cat <<'EOF'
	redir / /admin/ 302
	handle /admin* {
		reverse_proxy 127.0.0.1:3000
	}
EOF
  fi
  cat <<'EOF'
	handle {
		reverse_proxy 127.0.0.1:8080
	}
}
EOF
} > /etc/caddy/Caddyfile
caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>"$TMP/caddy.log" \
  || { cat "$TMP/caddy.log" >&2; die "invalid Caddyfile"; }
systemctl enable -q caddy
systemctl restart caddy
ok "caddy serving https://$DOMAIN"

# ---------------------------------------------------------------- headplane
if [ "$WITH_UI" = 1 ]; then
  say "Installing Headplane $HEADPLANE_VERSION (web UI)"
  if command -v docker >/dev/null; then RT=docker
  elif command -v podman >/dev/null; then RT=podman
  else
    apt-get install -y -qq docker.io >/dev/null
    systemctl enable -q --now docker
    RT=docker
  fi
  mkdir -p /etc/headplane /var/lib/headplane
  chmod 700 /etc/headplane
  [ -s /etc/headplane/cookie_secret ] || { openssl rand -hex 16 | tr -d '\n' > /etc/headplane/cookie_secret; chmod 600 /etc/headplane/cookie_secret; }
  cat > /etc/headplane/config.yaml <<EOF
server:
  host: "127.0.0.1"
  port: 3000
  base_url: "https://$DOMAIN"
  cookie_secret_path: "/etc/headplane/cookie_secret"
  cookie_secure: true
  data_path: "/var/lib/headplane"
headscale:
  url: "http://127.0.0.1:8080"
  public_url: "https://$DOMAIN"
  config_path: "/etc/headscale/config.yaml"
integration:
  agent:
    enabled: false
  proc:
    enabled: false
EOF
  IMAGE="ghcr.io/tale/headplane:$HEADPLANE_VERSION"
  $RT pull -q "$IMAGE" >/dev/null
  $RT rm -f headplane >/dev/null 2>&1 || true
  $RT run -d --name headplane --restart unless-stopped --network host \
    -v /etc/headplane:/etc/headplane:ro \
    -v /etc/headscale/config.yaml:/etc/headscale/config.yaml:ro \
    -v /var/lib/headplane:/var/lib/headplane \
    "$IMAGE" >/dev/null
  if [ "$RT" = podman ]; then
    warn "podman: enable 'podman-restart.service' so Headplane comes back after a reboot"
  fi
  for _ in $(seq 1 40); do curl -s -o /dev/null http://127.0.0.1:3000/admin/ && break; sleep 1; done
  curl -s -o /dev/null http://127.0.0.1:3000/admin/ || { $RT logs --tail 20 headplane >&2; die "headplane did not start"; }
  ok "headplane at https://$DOMAIN/admin"
fi

# ---------------------------------------------------------------- firewall
if command -v ufw >/dev/null && grep -q '^Status: active' <<<"$(ufw status 2>/dev/null)"; then
  ufw allow 80/tcp >/dev/null; ufw allow 443/tcp >/dev/null; ufw allow 3478/udp >/dev/null
  ok "ufw: opened 80/tcp, 443/tcp, 3478/udp"
fi

# ---------------------------------------------------------------- user and keys
say "Creating user and keys"
headscale users create "$HS_USER" >/dev/null 2>&1 || true
USER_ID="$(headscale users list -o json 2>/dev/null | tr -d ' \t\n' | grep -o "\"id\":[0-9]*,\"name\":\"$HS_USER\"" | head -1 | sed 's/^"id":\([0-9]*\),.*/\1/' || true)"
[ -n "$USER_ID" ] || die "could not find user $HS_USER"
API_KEY=""
if [ "$WITH_UI" = 1 ]; then
  API_KEY="$(headscale apikeys create --expiration 90d 2>"$TMP/apikey.log" | tail -1 || true)"
  # Not fatal: the server and the UI are already up, and a key can be made by
  # hand. Dying here would leave a working install looking like a failure.
  [ -n "$API_KEY" ] || { cat "$TMP/apikey.log" >&2; warn "could not create the Headplane API key; make one with: headscale apikeys create --expiration 90d"; }
fi
ROUTER_KEY="$(headscale preauthkeys create --user "$USER_ID" --reusable --expiration 24h 2>"$TMP/preauthkey.log" | tail -1 || true)"
# This one is fatal: it is the only thing that gets the router connected, and
# without it the summary below would hand out a `tailscale up --authkey` with
# nothing after it. Re-running the script is safe.
[ -n "$ROUTER_KEY" ] || { cat "$TMP/preauthkey.log" >&2; die "could not create the pre-auth key for the router"; }

umask 077
{
  echo "# Headscale on $DOMAIN, created $STAMP"
  echo "SERVER=https://$DOMAIN"
  [ -n "$API_KEY" ] && echo "HEADPLANE_URL=https://$DOMAIN/admin" && echo "HEADPLANE_API_KEY=$API_KEY  # expires in 90 days"
  echo "ROUTER_PREAUTH_KEY=$ROUTER_KEY  # reusable, expires in 24 hours"
} > "$CREDS"

CURL_K=""; [ "$TLS_MODE" = internal ] && CURL_K="-k"
code="$(curl -s $CURL_K -o /dev/null -w '%{http_code}' --resolve "$DOMAIN:443:127.0.0.1" "https://$DOMAIN/health" || true)"
[ "$code" = 200 ] && ok "https://$DOMAIN/health -> 200" || warn "https://$DOMAIN/health -> $code (certificate may still be issuing; retry in a minute)"

cat <<EOF

------------------------------------------------------------------
 Headscale is ready: https://$DOMAIN
------------------------------------------------------------------
EOF
[ -n "$API_KEY" ] && cat <<EOF
 Web UI   https://$DOMAIN/admin
          sign in with this API key (valid 90 days):
          $API_KEY

EOF
cat <<EOF
 Router   on the router (SSH), with the Tailscale package installed:
          tailscale up --login-server https://$DOMAIN \\
            --authkey $ROUTER_KEY \\
            --advertise-routes=192.168.1.0/24 --accept-dns=false
          (use your LAN range; approve the route in the web UI)
          This key is reusable for 24 hours. New one:
          headscale preauthkeys create --user $USER_ID --reusable --expiration 24h

 Phones   official Tailscale app (Android: also on F-Droid)
          Android: settings (top right) > Accounts > ⋮ > Use an alternate server
                   > https://$DOMAIN, close the login page, then
                   Accounts > ⋮ > Use an auth key > paste a pre-auth key
          iOS: account icon > Log in… > options > Use custom coordination server
                   > https://$DOMAIN
          A pre-auth key per phone: headscale preauthkeys create --user $USER_ID --expiration 1h

 Saved to $CREDS (root only).
 Cloud firewall: allow TCP 80, TCP 443 and UDP 3478 to this VPS.
------------------------------------------------------------------
EOF
