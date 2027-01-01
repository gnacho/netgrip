# Sending it to openwrt/packages

Everything is prepared here; the push has to come from the maintainer's own
account, because the feed closes PRs opened by agents and asks for LLM usage to
be disclosed.

## Before sending

- Send 0.92.4 or later. Up to 0.92.3 the first VLAN takes the LAN down (#1539),
  and the panel would still update itself from GitHub.
- The Makefile points at 0.93.1. If there is a newer release, move it and run
  `check-hashes.sh`.
- Build it, install it in a 25.12 VM or router and use it. Their AI policy wants
  to know where and how it was tested, and only real tests count.
- Read the Makefile and the scripts until you can explain every line in review.

## Steps

1. Fork `openwrt/packages` and clone the fork.
2. Copy the package into the feed. It lives under `net/` next to adguardhome:

   ```sh
   cp -r deploy/feed-packages/netgrip/ <fork>/net/netgrip
   ```

   Only the `netgrip/` directory travels, and it has to travel whole: the
   `Makefile` **and** `files/` (init scripts, restore-rules, default config).
   `README.md` and `check-hashes.sh` are ours and stay here.

3. Check syntax and dependencies the feed way:

   ```sh
   cd <fork> && ./scripts/feeds update -a && ./scripts/feeds install -a
   make defconfig && make package/netgrip/compile V=s
   ```

   The target name is `package/netgrip/compile` even though the directory is
   `net/netgrip`: the buildroot names it after `PKG_NAME`. Verified again on
   21-Dic-2026 in the official **25.12.7** SDK for qualcommax/ipq807x, with the
   package copied to `package/net/netgrip`:

   - `make package/netgrip/compile`, rc=0, 6m26s cold (most of it building the
     Go host toolchain) and 27s after it is cached.
   - `netgrip-0.91.1-r1.apk`, 6.1 MB, installed size 15.5 MB.
   - The seven files land: binary, three init scripts, two libexec helpers and
     `/etc/config/netgrip` at 0600.
   - The binary runs under `qemu-aarch64` and prints `0.91.1`.
   - The frontend really is embedded: `dist/index.html` and the
     `dist/assets/*.js.gz` chunks are in the binary.

   Built again on 1-Ene-2027 from the published 0.93.0, in the 25.12.7 SDK for
   x86/64: `make package/netgrip/compile` rc=0 in 8m26s cold,
   `netgrip-0.93.0-r1.apk`, 8.9 MB, 18 MB installed. Installed with `apk add`
   in a clean 25.12.7 virtual machine (it pulled `ethtool-full` from the
   feed): `netgrip --version` prints `0.93.0`, the service is running,
   `/etc/config/netgrip` is 0600 and the panel answers on port 8090.

   Re-run it rather than trusting this: the numbers move with every release.

   `include ../../lang/golang/golang-package.mk` resolves there, because the
   package sits at `net/netgrip/`. Our copy uses the absolute feed path, which
   works in both layouts.

   In the copy, change the golang include to
   `include ../../lang/golang/golang-package.mk`, the form the feed uses.

4. Branch and commit, one commit. `-s` adds your `Signed-off-by`, which is
   required, with your real name. No trailer may name a tool:

   ```sh
   git checkout -b netgrip
   git add net/netgrip
   git commit -s -m "netgrip: add package"
   ```

5. Open the PR against `openwrt/packages` master and fill their template. State
   the Go requirement plainly: the package needs **Go 1.27** because
   `gonzalop/mq` requires it (`golang1.27/host`, in the feed since 25.12), so it targets
   25.12 and master, not 24.10.

## Disclosure

Their AI policy asks for LLM usage to be declared: tick the box in the template
and say in the description what it was used for. Review comments have to be
written by you, not by an assistant. The honest disclosure here:

- The package Makefile, the frontend packer and the hash checker were written
  with an AI assistant, reviewed line by line against adguardhome's Makefile,
  and verified by a real build in the official 25.12.7 SDK for
  qualcommax/ipq807x (`make package/netgrip/compile`, rc=0, binary run under
  qemu-aarch64).
- The packaged program is the maintainer's own project, and it is also developed
  with AI assistance. Say so: their policy forbids understating it.

## What the reviewer will look at

- **Two downloads.** The source is compiled in the buildroot; the frontend is a
  pinned asset because Node is not in the buildroot. adguardhome does the same
  with `node/host`, which we could not use: the frontend needs the project's
  own Node toolchain and Vite plugins.
- **`no-mips16`** in `PKG_BUILD_FLAGS`, same as adguardhome.
- **procd init** already present, and no hardcoded paths outside `/etc/netgrip`
  and `/usr/libexec`.
- **Size.** Measured on 0.91.1, not estimated: the `.apk` is 6.34 MB and the
  installed binary is 15.55 MB (the buildroot strips it when it builds the
  package; the copy left in `.pkgdir` is the 21.4 MB unstripped one, which is
  not what ships). No UPX. It does not fit a 16 MB flash unit, and that belongs
  in the PR description rather than being discovered by a reviewer.

## What is left after the PR

Nothing on our side except following the review. The package keeps needing the
frontend asset re-uploaded per release; `deploy/feed-packages/check-hashes.sh`
catches a forgotten one before a build does, and since it also compares the pin
against the newest published release, it catches the other failure mode too:
hashes that are perfectly coherent with a version nobody runs any more.
