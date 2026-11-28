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

NetGrip needs **Go 1.26**. It is not a padded `go.mod` line: `golang.org/x/crypto`
v0.57.0 and `netpulse/agent` both declare 1.26, and lowering the directive makes
`go build` refuse with `updates to go.mod needed`.

| OpenWrt | Go in the buildroot | Builds? |
|---|---|---|
| 24.10.5 | 1.23 | **no** |
| 25.12.6 | 1.26 | **yes** |
| master | 1.27 | yes |

So the package targets **25.12 and master**, not 24.10. A PR against the 24.10
branch cannot work and would be closed for it.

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
fuente 0.83.0     ok (60afa9ff...)
frontend 0.83.0   ok (d62b4b62...)
```

The frontend hash cannot be predicted: the packer is deterministic, but the
asset only exists once the release workflow published it, and it packs the
`dist/` of that build, not a local one.

## Sending it upstream

The PR to `openwrt/packages` is for the maintainer to send: their policy asks
for LLM usage to be disclosed and closes PRs opened by agents.
