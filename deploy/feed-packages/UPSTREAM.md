# Sending it to openwrt/packages

Everything is prepared here; the push has to come from the maintainer's own
account, because the feed closes PRs opened by agents and asks for LLM usage to
be disclosed.

## Steps

1. Fork `openwrt/packages` and clone the fork.
2. Copy the package into the feed. It lives under `net/` next to adguardhome:

   ```sh
   cp -r deploy/feed-packages/netgrip/ <fork>/net/netgrip
   ```

   Only the `netgrip/` directory travels, and it has to travel whole: the
   `Makefile` **and** `files/` (procd init, restore-rules, heal-register).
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

   Re-run it rather than trusting this: the numbers move with every release.

   `include ../../lang/golang/golang-package.mk` resolves there, because the
   package sits at `net/netgrip/`. Our copy uses the absolute feed path, which
   works in both layouts.

4. Branch and commit, one commit, no attribution trailers:

   ```sh
   git checkout -b netgrip
   git add net/netgrip
   git commit -m "netgrip: add package"
   ```

5. Open the PR against `openwrt/packages` master and fill their template. State
   the Go requirement plainly: the package needs **Go 1.26** because
   `golang.org/x/crypto` v0.57.0 and `netpulse/agent` require it, so it targets
   25.12 and master, not 24.10.

## Disclosure

Their contributing guide asks for LLM usage to be declared. The honest
disclosure here, since it will be asked:

- The package Makefile, the frontend packer and the hash checker were written
  with an AI assistant, reviewed line by line against adguardhome's Makefile,
  and verified by a real build in the official 25.12.7 SDK for
  qualcommax/ipq807x (`make package/netgrip/compile`, rc=0, binary run under
  qemu-aarch64).
- The Go code being packaged is the maintainer's own project.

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
