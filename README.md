# NetGrip

<p align="center">
  <a href="README.md">English</a> |
  <a href="README.es.md">Español</a>
</p>

<p align="center">
  <a href="https://netgrip.cloudless.club"><img alt="Website" src="https://img.shields.io/badge/website-netgrip.cloudless.club-2E6BE6"></a>
  <a href="https://demo.netgrip.cloudless.club"><img alt="Live demo" src="https://img.shields.io/badge/demo-demo.netgrip.cloudless.club-0D9488"></a>
  <a href="https://github.com/gnacho/netgrip/releases"><img alt="Release" src="https://img.shields.io/github/v/release/gnacho/netgrip"></a>
  <a href="https://github.com/gnacho/netgrip/releases"><img alt="Downloads" src="https://img.shields.io/github/downloads/gnacho/netgrip/total"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/github/license/gnacho/netgrip"></a>
</p>

<p align="center">
  <strong>Every service on your OpenWrt router, behind a switch your family
  can press.</strong><br>
  NetGrip is a standalone panel that runs on the router itself:
  WireGuard, guest Wi-Fi, QoS, DNS and more, one click each, with a snapshot,
  a health check and an automatic rollback if anything goes wrong.<br>
  <strong>One static binary, 4 MB installed, interface included.</strong>
</p>

<p align="center">
  <a href="https://demo.netgrip.cloudless.club"><strong>Try the live demo</strong></a> ·
  <a href="https://netgrip.cloudless.club"><strong>Visit the website</strong></a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/hero-en-dark.png">
    <img alt="NetGrip overview: system and WAN cards, a live traffic chart and the ethernet port panel, in light theme" src="assets/hero-en-light.png" width="800">
  </picture>
</p>

## See it before you install it

- **[demo.netgrip.cloudless.club](https://demo.netgrip.cloudless.club)** runs
  the real panel on sample data: click every switch, open every card, nothing
  is applied anywhere.
- **[netgrip.cloudless.club](https://netgrip.cloudless.club)** lists
  **every single feature**, screen by screen, with the reasoning behind
  each one.

## Why NetGrip?

I kept handing OpenWrt routers to people who only want working Wi-Fi and a
VPN. The stock OpenWrt web UI is a tool for engineers: every toggle asks
for a section name, an interface and an option. Vendor portals are friendlier, but they are closed
apps that only work on that vendor's firmware. I wanted the machine in
between: the real router, behind buttons a relative can press. NetGrip takes
the services OpenWrt already exposes through rpcd and puts a switch in front
of each one. Flip it, and NetGrip snapshots the config, applies the change,
waits, checks the service came up, and undoes itself if it did not.

Four rules shape it:
- **It lives on the router.** One static Go binary with the UI embedded,
  **4 MB installed** (the release ships it UPX-packed and publishes the
  unpacked build too), packaged as a real OpenWrt `.apk`/`.ipk` that
  survives sysupgrade. No container, no extra box, no Node on a router, no
  PHP or Python anywhere, and no other web UI stack: it serves its own UI
  and talks to OpenWrt's rpcd/ubus directly. Its extra packages are `ethtool-full` and
  `rpcd-mod-rpcsys`.
- **Safe by construction.** Every change goes through an allowlisted
  executor with a config snapshot and automatic rollback. The panel cannot
  wander off the beaten path.
- **It adapts to the device.** The same binary reads the box it runs on and
  shows only what applies there: a router, an access point or a managed
  switch each get the screens that make sense for them, and a feature that
  needs something the box does not have (a radio, an uplink, a package)
  simply stays out of the way.
- **No new accounts.** Login validates against rpcd over the ubus socket, the
  router's own admin session, so no web UI and no web server have to be
  installed for it; one admin per router, nothing extra to administer.
  AGPL-3.0, no premium anything.

## What you get

**An overview that answers "is everything fine?"** System health, WAN state
and a live traffic chart on one screen, plus an ethernet chassis with
per-port state, device names and unmanaged-switch detection. That is the
screenshot above.

**Clients you can actually manage.** Every station with speed and signal,
one-click reserved IPs, block actions and per-device bandwidth limits.

<p align="center">
  <img alt="Clients page: sortable table with device names, connection type, signal and usage per client" src="assets/screenshot-clients-en.png" width="800">
</p>

**One card per service, each with a real switch.** WireGuard (peers with QR
codes) and OpenVPN (ready `.ovpn` downloads), DNS with rebind protection,
cake-based SQM with a bufferbloat grade, DDNS, guest and IoT Wi-Fi on their
own isolated subnets, port forwarding, and a router/AP mode switch that
moves the WAN role without editing `network` and `firewall` by hand.

<p align="center">
  <img alt="Services page with cards for WireGuard, DDNS, SQM and the visual firewall" src="assets/screenshot-services-en.png" width="800">
</p>

**System care without the ceremony.** Access and session settings, security
cards, a first-run wizard, self-updates (the panel upgrades itself in place,
no reinstall), firmware updates through owut/ASU that rebuild the image with
your packages inside, and the roaming mesh rendered as a radial graph via
usteer.

<p align="center">
  <img alt="System page with access settings, security, Router/AP mode and update cards" src="assets/screenshot-system-en.png" width="800">
</p>

**And more:** advanced traffic analysis by application (netifyd) with a 24 h
timeline, and an interface in fifteen languages that switches in one click. That is still not the whole
list: **[the website shows every feature](https://netgrip.cloudless.club)**,
each one with its screenshots at full size.

**A NetPulse agent built in.** The same binary also reports metrics, WiFi
events and clients to [NetPulse](https://netpulse.cloudless.club), so the
router shows up labeled as NetGrip in its fleet with no extra install. It also
reports the progress of a self-update NetPulse asks for, step by step. It is a
capability, not a requirement: if you do not use NetPulse, nothing changes. A
server found on the local network is shown in Settings and used only once an
owner confirms it, and the search can be turned off.

**MQTT and Home Assistant, if you want them.** Optional and off by default:
point it at an MQTT broker and Home Assistant discovers the router on its own.
It publishes the state on `netgrip/<router>/state` and creates **23 entities**:
17 sensors (CPU, busiest core, temperature, memory, uptime, mode, version,
total/WiFi/wired/weak clients, weakest and average WiFi signal, local network
in/out rate and received/sent totals), 4 switches (guest Wi-Fi, banIP, IPv6 and
SQM) and 2 buttons (reload the banIP feeds and reboot). The switches and
buttons act: Home Assistant sends the command on
`netgrip/<router>/command/...` and the router replies on
`netgrip/<router>/result`.

It is configured from the MQTT card on the System page, or by writing
`/etc/netgrip/mqtt.env` (mode 600). The card tests the connection before
saving, and a NetPulse server can push the broker settings to the router
(applied with the same snapshot-and-rollback as any other change). With TLS:
the certificate is checked against the system roots, with a checkbox to accept
a self-signed one. Nothing is published until you enable it.

Publish commands without `retain`, which is what the entities NetGrip creates in
Home Assistant do. The broker delivers a retained command again every time the
router connects, including after a reboot. A retained ON or OFF for guest Wi-Fi,
banIP, IPv6 or SQM is applied again each time and replaces what you changed in
the panel in between, so use `retain` there only to pin a state. A retained
reboot or banIP reload delivered on connect is ignored.

To clear a retained command, turn off "MQTT enabled" in the card and press
"Save": the router stays connected until you save. Then publish an empty
retained message on the same topic, turn the switch on again and save:

```sh
mosquitto_pub -h <broker> -r -n -t 'netgrip/<router>/command/<command>'
```

`<command>` is `guest_wifi`, `banip`, `ipv6`, `sqm` or `reboot`. While the router
is connected it also receives that empty message as a command: on `reboot` it
reboots the router, and on the others it changes nothing and reports an error on
`netgrip/<router>/result`.

**AI assistants (MCP), if you want them.** NetGrip can expose a local
[MCP](https://modelcontextprotocol.io/) endpoint so an AI assistant can query
the router's state in its own vocabulary. It is disabled by default and every
tool is read-only:

1. Enable it and set a token:
   `uci set netgrip.mcp='mcp'; uci set netgrip.mcp.enabled=1; uci set netgrip.mcp.token=<long random>; uci commit netgrip`
   (the first command creates the section; a plain `uci set netgrip.mcp.enabled=1`
   on a fresh install fails with "Invalid argument").
2. Point your MCP client at `http://<router>:8080/mcp` (or whatever port the
   panel uses) and send the token as `Authorization: Bearer <token>`.

The endpoint never accepts the browser session cookie, answers 404 while
disabled, and is rate-limited per IP (60 requests/minute by default, tunable
with `uci set netgrip.mcp.rate_per_min=<n>`). The ten tools read the same
probes and caches as the panel, and every call is logged: `server_status`,
`list_clients`, `wireless_status`, `wan_status`, `multiwan_status`,
`list_leases`, `list_devices`, `channel_recommendation` (a deterministic WiFi
channel suggestion per radio, it never applies anything), `wifi_schedule_status`
and `snmp_status`.

## Feature list

| Area | What you get |
| --- | --- |
| Overview | System health, WAN state, live traffic chart, per-port ethernet chassis, unmanaged-switch detection |
| Clients | Per-station speed and signal, reserved IPs, block, per-device bandwidth limits |
| Network ports | Per-port admin, notes and PoE, VLANs, LAG, STP, SFP, mirroring, storm control and rate limits |
| LAN & DHCP | Reservations, range, lease time |
| IPv6 | Server / relay, announced DNS |
| Dual WAN | mwan3 policies and shares |
| Router / AP mode | Move the WAN role without editing network and firewall by hand |
| Wireless | SSID, WPA2/WPA3, channel and width, power, split or unify bands, hidden network |
| Guest & IoT Wi-Fi | Isolated subnets, one switch each |
| Mesh / roaming | Radial graph, 802.11r/k/v via usteer |
| VPN | Outgoing VPN for the whole house, WireGuard (server + client, QR peers) and OpenVPN (server + client, .ovpn downloads). The app away from home through your own FRP server |
| DNS | Rebind protection |
| QoS | SQM/cake with a bufferbloat grade |
| DDNS | Dynamic DNS updates |
| Port forwarding | DNAT redirects |
| UPnP | miniupnpd / NAT-PMP |
| Firewall | Traffic rules and zone policies |
| Parental controls | Per-device internet schedules |
| Traffic | Per-app analysis (netifyd), 24 h timeline |
| Usage history | Daily and monthly totals (vnstat + nlbwmon) |
| Protection | banIP feeds and AdGuard Home detection |
| USB storage | Mount and unmount drives, SMB (ksmbd or samba) shares, DLNA |
| First-run wizard | Guided setup |
| Self-update | In-place upgrade with verified binary signature |
| Firmware | owut/ASU rebuild with your packages inside |
| Safety | Config snapshots, automatic rollback, anti-lockout confirm timer |
| Backup | Download and restore the config |
| Diagnostics | Self-test, ping, traceroute, DNS and TCP checks, cable test |
| Fleet | Check, adopt and batch-update the other NetGrip routers on the network, reboot them all, share one SQM or WiFi template and alert when one goes offline |
| Local services | Shortcuts to the self-hosted services running on your LAN |
| Administration | Access, session, security, password, scheduled reboot |
| Software | Package list via apk/opkg |
| Logs | System log |
| Audit | Who changed what, with the token that did it |
| Alerts | Telegram, ntfy and email (SMTP, write-only password) |
| MQTT / Home Assistant | Discovery + 23 entities (sensors, switches, buttons) |
| NetPulse agent | Built-in fleet telemetry, optional |
| MCP | Bearer-token endpoint with read-only tools for agents |
| Language | ES / EN |

## Get it on your router

Requirements: a supported amd64, ARM64, ARMv5/6/7, little-endian MIPS or
big-endian MIPS target running OpenWrt 24.10 or 25.12. The installer asks the
package manager for the router's exact package architecture, then selects the
matching package and generic Go ABI binary. The panel listens on port 8090 and
logs in with the router's root password, asked of rpcd over the ubus socket,
the daemon behind the router's own tools. No web UI and no web server in front
of it are needed, and rpcd comes with the package.

SSH into the router and run:

```sh
wget -qO- https://raw.githubusercontent.com/gnacho/netgrip/main/install.sh | sh
```

The script picks the right package for the router's architecture and package
manager (`apk` on OpenWrt 25.12+, `opkg` on 24.10), installs the latest
release, enables and starts the service, and prints the panel URL. The
installer needs an HTTPS-capable `wget` or `curl`. On OpenWrt 25.12, if `wget`
cannot fetch GitHub release assets, install `wget-ssl` with `apk add wget-ssl`
and retry. Prefer to review it first? Read [install.sh](install.sh). To pin a version:
`NETGRIP_VERSION=vX.Y.Z sh install.sh`.

Open `http://<router-ip>:8090` and log in with the router's root password.

<details>
<summary><strong>Manual install (packages)</strong></summary>

Download the right package from the
[releases](https://github.com/gnacho/netgrip/releases/latest) page and, on
the router:

```sh
# OpenWrt 25.12: check the native architecture before choosing a release asset
cat /etc/apk/arch
# Existing targets keep ABI suffixes (e.g. arm64); Pi 4 uses aarch64_cortex-a72
apk add netgrip-<version>-r1-<release-suffix>.apk

# OpenWrt 24.10 (ipk; suffix is the exact OpenWrt package architecture)
opkg install netgrip_<version>-1_aarch64_cortex-a53.ipk

/etc/init.d/netgrip enable && /etc/init.d/netgrip start
```

The postinst adds the binary, the init script and the rc.d link to
`/etc/sysupgrade.conf`, so the panel comes back after a firmware update.

The package index is also published as a signed feed, one directory per
package architecture:

```sh
wget -O /etc/apk/keys/netgrip-feed.pem https://gnacho.github.io/netgrip/netgrip-feed.pem
echo "https://gnacho.github.io/netgrip/$(cat /etc/apk/arch)/packages.adb" > /etc/apk/repositories.d/netgrip.list
apk update
apk add netgrip
```

The index is signed with the key in `deploy/openwrt/keys/netgrip-feed.pem`, so
none of that needs `--allow-untrusted`: apk verifies the index and checks every
package against the hash the index records. If your package architecture has no
directory in the feed yet, `apk update` reports it as unavailable and the release
assets above remain the way in. Using the feed from owut/ASU is not verified yet
([#582](https://github.com/gnacho/netgrip/issues/582)). This layout is published
from the next release on: earlier feeds were a flat, unsigned index.

</details>

<details>
<summary><strong>Manual install (bare binary) and build from source</strong></summary>

A bare binary works but dies on every firmware update; the package is the
recommended path.

```sh
# Busybox dropbear has no scp; pipe the file instead:
cat netgrip-linux-arm64 | ssh root@<router-ip> "cat > /usr/sbin/netgrip && chmod 755 /usr/sbin/netgrip"
/usr/sbin/netgrip -listen 0.0.0.0 -port 8090
```

Building from source requires Go 1.27+ and Node 24+:

```sh
git clone https://github.com/gnacho/netgrip.git
cd netgrip
cd app && npm ci && npm run build && cd ..
VERSION=dev sh deploy/build-binaries.sh
```

That command builds the frontend once and emits generic binaries for amd64,
ARM64, ARMv5/6/7, mipsle and mips in `dist/`. Pass one or more target names,
such as `linux-armv7` or `linux-mipsle`, to build only those binaries.

</details>

<details>
<summary><strong>Power-user reference: flags, service and JSON API</strong></summary>

Flags (defaults are what most routers want):

| Flag | Default | Description |
| --- | --- | --- |
| `-listen` | `0.0.0.0` | Address to bind. |
| `-port` | `8090` | Port to listen on. GL.iNet firmware serves its own web UI on 8080, hence the default. |
| `-rpcd-url` | `http://127.0.0.1/ubus` | Fallback rpcd endpoint for login validation. The panel asks rpcd over the ubus socket first. |

The session timeout changes from the UI's Access card
(`options.main.session_timeout` in UCI). The service runs from procd:

```sh
/etc/init.d/netgrip status
logread -e netgrip -f
/etc/init.d/netgrip restart
```

There is a JSON API behind every card, and it is the same one the frontend
uses: `GET /api/<area>` for reads (`board`, `system`, `wan`, `wifi`, `lan`,
`clients`, `dpi`, `nftqos`, `storage`, `fleet`, `banip`, `ddns`, `mcp`, and so
on) and the matching `POST` or `PUT` to change something, most of them
answering with a
`{ "state": ..., "rolled_back": ..., "status": "applied|rolled_back|failed" }`
shape. Every write requires a session cookie or a token, and a viewer token is
refused on every non-GET. The MCP endpoint keeps its own separate bearer token.

</details>

## Updating and removing

### Updating

The panel updates itself. Open **Settings → System**, the update card, and press check-for-updates, or leave the automatic schedule on (daily or weekly, inside the window you set). It downloads the latest release and installs it in place; nothing to do on the router.

To update by hand, re-run the installer; it fetches the latest release and installs it over the current one:

```sh
wget -qO- https://raw.githubusercontent.com/gnacho/netgrip/main/install.sh | sh
```

### Removing

On OpenWrt 25.12+ (`apk`):

```sh
apk del netgrip
```

On OpenWrt 24.10 (`opkg`):

```sh
opkg remove netgrip
```

Removing the package stops the panel and its WebDAV server, disables their services, unloads the nftables tables with the parental schedules, the quotas and the MAC access lists, and deletes the package files: binary and init scripts. This stays on the router:

- `/etc/netgrip/`, with your configuration and history.
- `/etc/config/netgrip`, if it was changed.
- The lines the package added to `/etc/sysupgrade.conf`.
- The firewall files the panel writes under `/etc/nftables.d/`: `90-netgrip-wireguard-inside.nft` with the WireGuard server and `91-netgrip-vpnout-inbound.nft` with the outgoing VPN. The firewall keeps including them on every reload.
- The PoE schedule lines in `/etc/crontabs/root`, which call the binary that is gone.

To remove them too:

```sh
rm -rf /etc/netgrip
rm -f /etc/config/netgrip
sed -i '/netgrip/d' /etc/sysupgrade.conf

# Rules of the WireGuard server and the outgoing VPN
rm -f /etc/nftables.d/90-netgrip-wireguard-inside.nft
rm -f /etc/nftables.d/91-netgrip-vpnout-inbound.nft
fw4 reload

# PoE schedules
sed -i '/^# netgrip-netgrip-poe-/d; / \/usr\/sbin\/netgrip poe /d' /etc/crontabs/root
/etc/init.d/cron restart
```

## The Android app

[NetGrip Mobile](https://github.com/gnacho/netgrip-mobile) is the native
Android client, in its own repository. Kotlin Multiplatform and Compose,
AGPL-3.0, Android 8 or newer, no WebView. The signed APK is on its
[releases page](https://github.com/gnacho/netgrip-mobile/releases/latest).

It talks to the same JSON API as the panel and covers:

- **Panel**: health, CPU, memory, firmware and the traffic chart from
  `GET /api/history`, with 1, 6 and 24 hour windows and a touch crosshair.
- **Clients and Wi-Fi**: rename a device, set its type, block it per band, pin
  its IP or send Wake on LAN. The Wi-Fi screen changes the key, security,
  channel, width and power per radio, configures guest and IoT networks and
  sets weekly schedules.
- **Confirmed writes**: every change asks first, shows the router error and
  re-reads the state. Wi-Fi and network changes arm the router rollback window
  with a countdown.
- **Traffic**: bytes per device, protocols, applications and sites from
  `nlbwmon` and `netifyd`, plus a data quota, bandwidth limit and parental
  schedule per device.
- **SQM and remote access**: bufferbloat grade and delays, rates with
  confirmation, Tailscale, WireGuard, OpenVPN, DDNS and the WAN exposure
  toggles.
- **Fleet, snapshots, storage and diagnostics**: several routers with their
  version and reachability, peer adoption, batch updates with a per-router
  result, fleet reboot, configuration snapshots with a diff before restoring,
  disk mount and unmount, self test and ping, traceroute, DNS and port probes.
- **Settings**: reboot and wait until the router answers, change the admin
  password, install firmware when owut reports it is safe, update the panel on
  a schedule and configure Telegram, ntfy and email alerts.
- **Several networks and routers**, each with its own encrypted session, and
  pairing by QR or link with a per-device token.

### Pairing a phone

The router can issue a token per phone instead of handing out its password.
Tokens are named, hashed at rest, revoked one at a time, and carry a role:

```sh
netgrip token add phone --role viewer   # prints the token once
netgrip token list
netgrip token del phone
netgrip pair --url http://192.168.1.1:8090 --name phone --role viewer
```

`netgrip pair` prints a `netgrip://pair?u=&t=&n=` link that NetGrip Mobile
scans or pastes. Over HTTPS the link also carries the fingerprint of the
certificate, so the app can check that it talks to this router. Pairing stores the token encrypted, so the phone never holds
the router password. `viewer` is read only: the panel refuses every non-GET
from that token. `owner` behaves like the password session. Changing the
password does not revoke tokens. Deleting one is immediate. See
[ADR-007](docs/ADR/007-device-tokens.md).

`netgrip doctor` answers what this router supports and what is missing, and
`netgrip doctor --report` prints one paste-ready line for
[docs/HARDWARE_MATRIX.md](docs/HARDWARE_MATRIX.md).

### Locked out by a restriction

If a parental rule, a quota, a speed limit, a MAC access list or a client block
made in NetGrip leaves you without access to the panel, open an SSH session:

```sh
netgrip unlock   # suspend every client restriction and list what was lifted
netgrip resume   # put them back as they are configured
```

`unlock` works with the panel stopped, survives a reboot and keeps the saved
configuration. While it lasts, the panel shows a notice with a button to
resume, and a restriction you save is stored but not applied. It leaves alone
SQM, the firewall, VPN, guest isolation, Wi-Fi schedules and anything NetGrip
did not create. Wi-Fi blocks made before this command existed carry no record of
who made them: `unlock` lists them as `kept`, and you unblock those from the
panel or LuCI.

## What's next

Done recently: login over the ubus socket, so the panel works on a router
built without a web UI or a web server, the device lists no longer stutter
while scrolling on a phone, the apk is named after the package architecture and
self-updates through `apk`, and the MCP endpoint has its own card and ten
read-only tools. Coming next: keeping the public demo in step with the panel,
and settling the feed index trust so owut/ASU can keep NetGrip inside your
firmware image ([#582](https://github.com/gnacho/netgrip/issues/582)). Ideas
and reports in the [issues](https://github.com/gnacho/netgrip/issues) steer
what gets built.

## Development

Stack: Go (single static binary) + React 19 + TypeScript + Vite + Tailwind,
embedded with `go:embed`. No external database.

```sh
cd app && npm ci
npm run dev      # frontend dev server (see vite.config.ts for the /api proxy)
go build -o netgrip ./cmd/netgrip
go test ./...
```

On every release tag, CI builds and precompresses the frontend once,
cross-compiles seven generic Go ABI binaries, and fans those binaries out into
target-specific `.apk`/`.ipk` packages with the OpenWrt SDK. The release summary
reports the size of every binary and the compressed frontend.

Binary size (release assets, UI embedded):

| Architecture | Unpacked | Release asset (UPX) |
| --- | ---: | ---: |
| arm64 | 14.2 MB | 4.1 MB |
| amd64 | 15.4 MB | 5.0 MB |
| armv5 | 14.9 MB | 4.2 MB |
| armv6 | 14.8 MB | 4.2 MB |
| armv7 | 14.8 MB | 4.2 MB |
| mips | 16.8 MB | 4.1 MB |
| mipsle | 16.7 MB | 4.1 MB |

Those are `v0.84.0` assets. Release assets ship **UPX-packed at 24-32% of the unpacked size** (arm64: 14.2 MB to 4.1 MB), so the footprint on the router is roughly a quarter of the table. UPX compresses the executable and its stub decompresses it in memory at startup. The unpacked binary is published next to the packed one with a `.raw` suffix, unsigned and for debugging only, since `gdb` sees the stub rather than the program. To unpack in place: `upx -d /usr/sbin/netgrip`.

The unpacked build is the whole autonomous daemon, not the UI. It is the Go
runtime plus the backend (ubus/rpcd client, probes, MQTT, the NetPulse
agent, self-update) plus the embedded frontend. The frontend itself is
~355 KB gzipped; the rest is what lets NetGrip run standalone where a
pure UI layer is a few hundred KB on top of services OpenWrt already
ships.

## License

AGPL-3.0-only. See [LICENSE](LICENSE).

Built by gnacho as a personal self-hosted project. If NetGrip is useful to
you, a star on GitHub is the way to say thanks; issues and PRs are welcome.
