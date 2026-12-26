# Remote access with your own Headscale server

[Leer en español](headscale.es.md)

NetGrip uses the official Tailscale client for remote access. By default that
client talks to Tailscale's cloud. [Headscale](https://github.com/juanfont/headscale)
is an open source replacement for that cloud: the same client, the same apps on
your phone, but the server is yours. No account, no third party.

This guide sets up Headscale plus [Headplane](https://github.com/tale/headplane)
(a web UI) on a small VPS with one command.

## What you get

- Your routers, phones and laptops in one private network, connected directly
  to each other whenever possible.
- Your home LAN reachable from anywhere (SSH, LuCI, NetGrip, cameras), without
  opening a single port at home. Works behind CGNAT.
- A relay of your own (DERP) for the cases where a direct connection is not
  possible. Tailscale's public relays are not used.
- A web UI at `https://<your-domain>/admin` to see devices, approve routes,
  create keys and edit access rules.

## What you need

- A VPS with Debian 12/13 or Ubuntu 22.04/24.04, amd64 or arm64. The smallest
  plan is enough: 1 vCPU and 1 GB RAM (it uses about 200 MB).
- A domain or subdomain, e.g. `headscale.example.com`, with an **A record**
  pointing to the VPS public IP.
- TCP 80, TCP 443 and UDP 3478 open to the VPS. If your provider has a cloud
  firewall, open them there too.
- Nothing else running on ports 80 and 443 of that VPS.

## 1. Install the server

SSH into the VPS and run:

```sh
curl -fsSL https://raw.githubusercontent.com/gnacho/netgrip/main/deploy/headscale/install.sh \
  | sudo bash -s -- --domain headscale.example.com
```

It takes two or three minutes. The script:

1. Checks the system, and that the domain points to this VPS.
2. Installs Headscale from its official package (pinned version, checksum
   verified) as a systemd service, with SQLite and the embedded relay.
3. Installs Caddy, which gets and renews the HTTPS certificate.
4. Runs Headplane from its official container image (installs Docker if needed).
5. Creates a user, an API key for the web UI and a key for your routers.

At the end it prints everything you need. The same data is saved in
`/root/headscale-credentials.txt`, readable by root only.

Options: `--user NAME` (default `home`), `--email ADDRESS` for Let's Encrypt,
`--no-ui` to skip Headplane. Running the script again is safe: it keeps the
database and keys and rewrites the configuration, keeping a dated backup.

Prefer to read before running? Download it, read it, then run it:

```sh
curl -fsSLO https://raw.githubusercontent.com/gnacho/netgrip/main/deploy/headscale/install.sh
less install.sh
sudo bash install.sh --domain headscale.example.com
```

## 2. Connect a router

On the router, Tailscale must be installed. NetGrip installs it from
**VPN > Tailscale** (or `apk add tailscale` / `opkg install tailscale`).

In the same card, open **Use my own server or a key**, enter
`https://headscale.example.com` and paste the router key. Without a key, NetGrip
gives you a link to your server that tells you how to approve the router.

To reach the LAN behind the router, announce it over SSH:

```sh
tailscale set --advertise-routes=192.168.1.0/24
```

Without NetGrip, or to do it all at once over SSH:

```sh
tailscale up --login-server https://headscale.example.com \
  --authkey <ROUTER_PREAUTH_KEY> \
  --advertise-routes=192.168.1.0/24 --accept-dns=false
```

- Replace `192.168.1.0/24` with your LAN range.
- In the web UI, open the router and **approve the route**. Until then the LAN
  is not reachable through it.
- The router keeps this server after reboots and upgrades: the login is stored
  in `/etc/tailscale/tailscaled.state`.

The router key printed by the installer is reusable for 24 hours, so it works
for several routers. For a new one, on the VPS:

```sh
headscale preauthkeys create --user 1 --reusable --expiration 24h
```

## 3. Connect your phone or laptop

Use the official Tailscale app (on Android it is also on F-Droid).

- **Android**: settings (top right) > Accounts > ⋮ > *Use an alternate server*,
  enter `https://headscale.example.com`. Close the login page that opens, then
  Accounts > ⋮ > *Use an auth key* and paste a key.
- **iOS / macOS**: account icon > *Log in…* > options > *Use custom
  coordination server*, enter `https://headscale.example.com`.
- **Linux / Windows**:
  `tailscale up --login-server https://headscale.example.com --authkey <KEY>`

A key per device, valid for one hour:

```sh
headscale preauthkeys create --user 1 --expiration 1h
```

If you sign in without a key, the login page shows a registration command
(`headscale auth register ...`): run it on the VPS, or register the device from
the web UI.

## Daily use

| Task | Command on the VPS |
|---|---|
| List devices | `headscale nodes list` |
| Approve a router's LAN route | from the web UI, or `headscale nodes approve-routes -i <ID> -r 192.168.1.0/24` |
| Remove a device | `headscale nodes delete -i <ID>` |
| New web UI key (they last 90 days) | `headscale apikeys create --expiration 90d` |
| Logs | `journalctl -u headscale -f` / `docker logs -f headplane` |

**Backup**: copy `/var/lib/headscale/` and `/etc/headscale/` (stop the service
first, or use `sqlite3 db.sqlite ".backup ..."`). That is all the state.

**Upgrade**: run the installer again with the new version, e.g.
`HEADSCALE_VERSION=0.30.0 sudo -E bash install.sh --domain ...`. Read the
[Headscale release notes](https://github.com/juanfont/headscale/releases)
first: some versions need manual steps.

## Troubleshooting

- **`does not resolve yet` / `points to ... but this VPS is ...`**: the A
  record is missing or wrong. Wait for DNS to propagate and run again.
- **`port 80 is in use`**: another web server is running. This script wants the
  VPS for itself; use a fresh one.
- **The certificate does not arrive**: TCP 80 and 443 must reach the VPS from
  the Internet, including the provider's cloud firewall.
- **Devices connect but always through the relay**: check that UDP 3478 is open.
  `tailscale netcheck` on a client should show `UDP: true` and your relay.
- **The router is connected but the LAN is not reachable**: approve the route
  in the web UI. If it still does not work, the router firewall may be dropping
  forwarded traffic from `tailscale0`. Put it in a zone that can forward to
  `lan`:

  ```sh
  uci set network.tailscale=interface
  uci set network.tailscale.proto=none
  uci set network.tailscale.device=tailscale0
  uci add firewall zone
  uci set firewall.@zone[-1].name=tailscale
  uci set firewall.@zone[-1].input=ACCEPT
  uci set firewall.@zone[-1].output=ACCEPT
  uci set firewall.@zone[-1].forward=ACCEPT
  uci add_list firewall.@zone[-1].network=tailscale
  uci add firewall forwarding
  uci set firewall.@forwarding[-1].src=tailscale
  uci set firewall.@forwarding[-1].dest=lan
  uci commit && service network reload && service firewall restart
  ```

## Uninstall

```sh
docker rm -f headplane
apt-get purge -y headscale caddy
rm -rf /etc/headscale /var/lib/headscale /etc/headplane /var/lib/headplane \
  /root/headscale-credentials.txt
```

## Let an AI assistant do it

If you use an assistant with shell access (or want step-by-step help from a
chat assistant), paste this prompt and fill in the two values:

```text
You are helping me set up a self-hosted Headscale server for remote access to
my OpenWrt routers managed by NetGrip.

My VPS: <user>@<ip>   (Debian or Ubuntu, I have sudo)
My domain: <headscale.example.com>   (A record already points to the VPS)

Do this, one step at a time, telling me what each command does before running it:

1. Check the A record of the domain resolves to the VPS public IP
   (getent hosts <domain>; curl -4 ifconfig.me on the VPS). Stop if not.
2. Check ports 80/tcp and 443/tcp are free on the VPS (ss -tlnp). Stop if not.
3. Download, show me and then run the official installer:
   curl -fsSLO https://raw.githubusercontent.com/gnacho/netgrip/main/deploy/headscale/install.sh
   sudo bash install.sh --domain <domain>
4. Verify: curl -s -o /dev/null -w '%{http_code}' https://<domain>/health must
   print 200, and https://<domain>/admin must show the Headplane login.
5. Tell me where the credentials are (/root/headscale-credentials.txt) and
   explain how to connect a router (tailscale up --login-server ... --authkey
   ... --advertise-routes=<my LAN>) and how to approve the route in the web UI.

Rules: do not disable the firewall, do not open ports other than 80/tcp,
443/tcp and 3478/udp, do not print the API key or pre-auth keys in shared
logs, and stop and ask me if anything fails instead of improvising.
Reference: https://github.com/gnacho/netgrip/blob/main/docs/headscale.md
```
