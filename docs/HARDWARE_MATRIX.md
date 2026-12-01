# Hardware field-report matrix

Where NetGrip runs on real hardware gets recorded here, one row per board
family. Every cell starts untested and is filled only from a field report,
never from the datasheet. A blank cell means "no field data yet", not "does
not work".

| Device | Board / SoC | Arch | OpenWrt | Self-update | HTTPS | Mgmt port | MQTT / HA | Agent | MultiWAN | Notes |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| LGS352C switch | RTL9311 | mips (MSB) | vendor init.d + rpcd | yes, overlay-tight | yes | lan27 | untested | yes | n/a | ~20.3 MB overlay; self-update needed the freed-space fix; SIGTERM does not stop it, `kill -9` needed |
| rt3 router | not recorded | arm64 | not recorded | untested | untested | untested | yes (19 HA entities) | yes | untested | full NetGrip + MQTT verified live |
| rt-lab router | not recorded | mipsle | 25.12.5 (apk) | untested | untested | untested | yes | yes | yes (perf fix verified) | apk only, no opkg; no curl, use wget |
| Flint2 / rt2 / rt4 | not recorded | not recorded | not recorded | untested | untested | untested | untested | standalone agent only | untested | run the NetPulse agent, not full NetGrip |
| Raspberry Pi 4 | bcm27xx/bcm2711 / Cortex-A72 | aarch64_cortex-a72 | 25.12.6 (apk) | untested | untested | untested | untested | untested | untested | Reported in [#570](https://github.com/gnacho/netgrip/pull/570): generic arm64 APK rejected; password RPC absent without rpcd-mod-rpcsys. The package depends on it since, and since #814 the login asks rpcd over the ubus socket, so neither a web server nor that module is needed to sign in. Corrected APK metadata verified locally; installation of the corrected package is untested. |

## Producing a field report

On the router, as root:

```sh
netgrip doctor --report
```

It prints one line, fixed order, with what the router can prove about itself
and `unknown` where it cannot:

```
model=<model> target=<target> arch=<arch> openwrt=<release> ram=<MB> netgrip=<version> selftest=<passed>/<checks> missing=<optional packages>
```

`netgrip doctor` alone prints the checks with their reasons, `--json` gives
the full report, and the exit code is non-zero only when a required check
fails, never because an optional package is missing. Paste the line into an
issue and the maintainer turns it into a row here: no cell is filled from a
datasheet or from guesses.

## Feature meanings

- **Self-update** - the daemon replaces its own binary from a release asset and
  comes back on the new version.
- **HTTPS** - the panel serves TLS with a chosen certificate.
- **Mgmt port** - the chassis marks the port the panel is reached through.
- **MQTT / HA** - Home Assistant discovery and telemetry publish to a broker.
- **Agent** - the embedded NetPulse agent pushes telemetry to a NetPulse server.
- **MultiWAN** - mwan3 status is read and reflected in the panel.

## How to add a field report

1. Add (or update) one row for the board family.
2. Fill only what was observed on the device; leave the rest blank.
3. Put the one-line result in Notes: what worked, what needed a workaround,
   and a pointer to the issue or release that fixed it.
