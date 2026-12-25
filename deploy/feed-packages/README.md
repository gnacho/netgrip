# Feed package for openwrt/packages

This tree is the package as it would live in the OpenWrt feed, kept apart from
`deploy/openwrt/`, which is what the release assets are built with. It is not
what the router in the house runs: that one installs the prebuilt `.apk` from a
release.

## What it does

Two downloads, both pinned by hash:

- `netgrip-<version>.tar.gz` from codeload: the source, compiled **in the
  buildroot** with `golang-package.mk`.
- `netgrip-frontend-<version>.tar.gz` from the release assets: the built
  interface, packed by `deploy/pack-frontend.sh`. Node is not in the buildroot,
  so the frontend cannot be built there; shipping it as its own pinned download
  is what adguardhome does for the same reason.

## Go version: this is the real gate

NetGrip needs **Go 1.27**. It is not a padded `go.mod` line: `gonzalop/mq`
declares 1.27, and lowering the directive makes
`go build` refuse with `updates to go.mod needed`.

| OpenWrt | Go in the buildroot | Builds? |
|---|---|---|
| 24.10.5 | 1.23 | **no** |
| 25.12.7 | 1.26, plus `golang1.27` | **yes**, with `golang1.27/host` |
| master | 1.27 | yes |

So the package targets **25.12 and master**, not 24.10. A PR against the 24.10
branch cannot work and would be closed for it.

The two live numbers come from the feed itself, not from memory, and they are
worth re-reading before sending anything upstream, because `golang/host` means
whatever the branch calls the default:

```sh
for b in openwrt-25.12 master; do
  curl -s "https://raw.githubusercontent.com/openwrt/packages/$b/lang/golang/golang-values.mk" |
    grep GO_DEFAULT_VERSION
done
```

## Verified build

Compiled in the official SDK, not cross-compiled by hand:

```
openwrt-sdk-25.12.6-qualcommax-ipq807x_gcc-14.3.0_musl.Linux-x86_64
make package/netgrip/compile     -> rc=0, 63 s
```

Contents of the package (from the buildroot `.pkgdir`, which is what gets
packed):

```
/usr/sbin/netgrip                    18 MB, version 0.83.0 embedded
/etc/init.d/netgrip                  procd
/usr/libexec/netgrip-restore-rules
/usr/libexec/netgrip-heal-register
```

The binary was then run under `qemu-aarch64` against the SDK's musl loader and
answered `0.83.0`, so it links and starts, not merely compiles.

Output: `bin/packages/aarch64_cortex-a53/base/netgrip-0.83.0-r1.apk` (5.2 MB).

## Two trees, one file list

`deploy/openwrt/` builds the release `.apk` from a prebuilt binary and this
tree compiles it in the buildroot. Same panel, two package definitions, and
for a while two different file lists: the feed package shipped the binary, its
init and the two libexec helpers, and left out three files the release package
installs.

Two of them are not decoration:

- **`/etc/init.d/webdav`** (#826). `storageServiceReallyInstalled` decides
  whether WebDAV is installed by looking for this script, and says why in as
  many words: *"the webdav init script ships inside the netgrip package, so it
  exists on every router that runs the panel"*. That was false for a feed
  install, where the panel could never report WebDAV as installed no matter
  what lighttpd was doing.
- **`/etc/init.d/netgrip-parental`** (#1225). The parental windows live in
  nftables precisely so they hold with the panel stopped, and this service is
  what loads the table at boot (`START=21`), ahead of the panel. Without it the
  only thing that loads it is the daemon itself, which is the dependency the
  feature exists to remove.
- `/etc/config/netgrip` is the third and the harmless one: the panel creates
  the package with `uci -m import` when it is missing. It ships for LuCI
  discoverability and to keep both lists identical.

`TestBothPackagesInstallTheSameFiles` compares the destinations parsed out of
both `Package/netgrip/install` blocks, and
`TestTheSharedScriptsAreByteIdentical` compares the shared scripts byte for
byte, because the same name in two trees is how two different services end up
shipping. Both live in `deploy/openwrt/feed_package_test.go`, so `go test
./deploy/...` covers them.

Two differences are on purpose, because a package from the official feed belongs
to the package manager:

- The Makefile sets `modules.packager=openwrt`. With it the panel does not check
  GitHub for updates, does not replace its own binary and does not rewrite the
  scripts installed next to it.
- `netgrip-heal-register` is not shipped. It reinstalls our own `.apk` after an
  attended sysupgrade, which keeps official packages by itself.

## Things that bit, so they do not bite again

- **`@GITHUB` does not resolve in a plain SDK.** Without a mirror entry the
  download goes to `sources.openwrt.org`, which returns 404 for this package.
  The source is fetched from `codeload.github.com` with a trailing `?`, the same
  form adguardhome uses so the buildroot names the file after `PKG_SOURCE`.
- **`include ../../lang/golang/golang-package.mk` is wrong here.** It is right
  for a file at `net/netgrip/Makefile` inside the feed, but not when the package
  sits at `package/netgrip` in an SDK. The absolute feed path works in both.
- **The version and the two hashes move together.** A package pinned to a
  version without a frontend asset fails at download time. v0.79.0 has none.

## Before cutting a version

```sh
deploy/feed-packages/check-hashes.sh
```

It reads `PKG_VERSION` from the Makefile and checks that GitHub serves exactly
the two pinned hashes. A mismatch means the buildroot will fail at download
time, which is a slow way to find out. Exit code 1 on any mismatch.

```
fuente 0.91.1          ok (ca5fd147...)
frontend 0.91.1        ok (d88548eb...)

Coherente: el Makefile y GitHub sirven lo mismo para v0.91.1.
Al día: v0.91.1 es la última publicada.
```

## The pin rots quietly, so the script says so

Coherent is not the same as current. A Makefile pinned at an old version still
matches what GitHub serves **for that version**, so the check used to print
`ok` while the feed pointed at a release nobody runs any more. It happened: the
pin sat at 0.83.0 from 28-Nov and jumped to 0.90.0 on 14-Dec, six releases
later (0.84.0, 0.85.0, 0.86.0, 0.87.0, 0.88.0, 0.89.1).

So the script now also compares the pinned version with the newest published
release and fails when it is behind, printing the three lines to paste:

```
FALLA: el paquete del feed sigue en v0.90.0 y la última publicada es v0.91.1.
El feed instalaría una versión vieja. Para ponerlo al día, en el Makefile:

  PKG_VERSION:=0.91.1
  PKG_HASH:=ca5fd14707834ae93e1d6ce3e48c3c65e02ada213b7c573cf2dd0ec419ba9100
  FRONTEND_HASH:=d88548eb1385d409e72964f2bfb3b32c1942931cff040aecc00ea27a52f7b11e
```

The newest release is read from the `/releases/latest` redirect rather than the
API, which rate-limits by IP without a token. When it cannot be read at all the
script says the pin went unchecked and still exits 0: no network is not the
same as a stale pin. `NETGRIP_LATEST_TAG` overrides the lookup, which is how
both branches get exercised without waiting for a release.

The frontend hash cannot be predicted: the packer is deterministic, but the
asset only exists once the release workflow published it, and it packs the
`dist/` of that build, not a local one.

## Sending it upstream

The PR to `openwrt/packages` is for the maintainer to send: their policy asks
for LLM usage to be disclosed and closes PRs opened by agents.
