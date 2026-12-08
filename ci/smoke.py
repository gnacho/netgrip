#!/usr/bin/env python3
"""Boot OpenWrt in QEMU and smoke-test the built netgrip package (#1107).

The Go tests and the TypeScript build never install the thing we ship. A file
missing from the package, an init script that is not executable or a
dependency typo is found by a user instead of by CI. This script boots a real
OpenWrt release image, installs the package with the real feeds, starts the
service and asserts:

  - the process is running and the init script is enabled,
  - the panel answers 401 from the host (up, auth on),
  - logread has no netgrip errors.

How it gets in: the image is an MBR disk with an ext4 rootfs. The script
extracts that partition, injects two files with debugfs (an uci-defaults that
puts the LAN on DHCP and an authorized key for root), writes it back, boots
and drives the guest over SSH. No root on the host, no serial console.

Usage:
  ci/smoke.py --package dist/packages/netgrip-0.99.0-r1.apk

Exit 0 means the package installed and started. Anything else prints the test
log and exits 1.
"""

import argparse
import gzip
import os
import re
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

OPENWRT_VERSION = "25.12.5"
IMAGE_NAME = "openwrt-{v}-x86-64-generic-ext4-combined.img.gz"
PANEL_PORT_IN_VM = 8090


def log(msg):
    print("smoke: %s" % msg, flush=True)


def free_port(start):
    for port in range(start, start + 100):
        with socket.socket() as s:
            try:
                s.bind(("127.0.0.1", port))
            except OSError:
                continue
            return port
    raise SystemExit("no free port around %d" % start)


def mbr_partitions(img_path):
    with open(img_path, "rb") as f:
        mbr = f.read(512)
    out = []
    for i in range(4):
        e = mbr[446 + 16 * i:446 + 16 * (i + 1)]
        start = struct.unpack("<I", e[8:12])[0]
        size = struct.unpack("<I", e[12:16])[0]
        if size:
            out.append((i + 1, e[4], start, size))
    return out


def inject(img_path, work):
    """Patch the ext4 partition in place: root key plus a network uci-default."""
    parts = mbr_partitions(img_path)
    if not parts:
        raise SystemExit("no partitions in %s" % img_path)
    # The rootfs is the larger partition (the other one is the 16 MB boot).
    _, _, start, size = max(parts, key=lambda p: p[3])
    rootfs = os.path.join(work, "rootfs.ext4")
    run(["dd", "if=%s" % img_path, "of=%s" % rootfs, "bs=512",
         "skip=%d" % start, "count=%d" % size, "status=none"])

    key = os.path.join(work, "smoke_key")
    run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key])
    uci = os.path.join(work, "99-smoke")
    with open(uci, "w") as f:
        f.write("""#!/bin/sh
# Injected by ci/smoke.py (#1107): reachable LAN and key-only root login.
uci set network.lan.proto=dhcp
uci commit network
mkdir -p /etc/dropbear
cp /etc/smoke-authorized-keys /etc/dropbear/authorized_keys
chmod 600 /etc/dropbear/authorized_keys
exit 0
""")
    os.chmod(uci, 0o755)

    for local, guest, mode in [
        (uci, "/etc/uci-defaults/99-smoke", "0100755"),
        (key + ".pub", "/etc/smoke-authorized-keys", "0100644"),
    ]:
        run(["debugfs", "-w", "-R", "write %s %s" % (local, guest), rootfs],
            quiet=True)
        run(["debugfs", "-w", "-R", "sif %s mode %s" % (guest, mode), rootfs],
            quiet=True)

    run(["dd", "if=%s" % rootfs, "of=%s" % img_path, "bs=512",
         "seek=%d" % start, "count=%d" % size, "conv=notrunc", "status=none"])
    return key


def run(cmd, quiet=False, **kw):
    res = subprocess.run(cmd, capture_output=True, text=True, **kw)
    if res.returncode != 0:
        if not quiet:
            sys.stderr.write(res.stdout + res.stderr)
        raise SystemExit("command failed: %s" % " ".join(cmd))
    return res.stdout


def fetch(url, dest):
    """Download url to dest, retrying when it is shorter than advertised."""
    for attempt in range(1, 4):
        try:
            with urllib.request.urlopen(url, timeout=180) as r:
                expected = r.headers.get("Content-Length")
                written = 0
                with open(dest, "wb") as f:
                    while True:
                        chunk = r.read(1 << 20)
                        if not chunk:
                            break
                        f.write(chunk)
                        written += len(chunk)
            if expected and written != int(expected):
                raise IOError("%d of %s bytes" % (written, expected))
            return
        except Exception as exc:  # noqa: BLE001 - network stack, any error retries
            if attempt == 3:
                raise SystemExit("cannot download %s: %s" % (url, exc))
            log("download interrupted (%s), retrying" % exc)
            time.sleep(5)


class VM:
    def __init__(self, image, ssh_port, panel_port):
        qemu = shutil.which("qemu-system-x86_64")
        if not qemu:
            raise SystemExit("qemu-system-x86_64 not found")
        self.cmd = [
            qemu, "-m", "256", "-smp", "2", "-nographic",
            "-drive", "file=%s,format=raw" % image,
            "-netdev", "user,id=n0,hostfwd=tcp:127.0.0.1:%d-:22,hostfwd=tcp:127.0.0.1:%d-:%d"
            % (ssh_port, panel_port, PANEL_PORT_IN_VM),
            "-device", "e1000,netdev=n0",
        ]
        self.proc = subprocess.Popen(self.cmd, stdin=subprocess.DEVNULL,
                                     stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        self.ssh_port = ssh_port

    def ssh(self, command, key, timeout=180):
        base = ["ssh", "-i", key, "-p", str(self.ssh_port),
                "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
                "-o", "BatchMode=yes", "-o", "ConnectTimeout=5",
                "-o", "LogLevel=ERROR",
                "root@127.0.0.1", command]
        res = subprocess.run(base, capture_output=True, text=True, timeout=timeout)
        return res.returncode, (res.stdout or "") + (res.stderr or "")

    def wait_ssh(self, key, timeout):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if self.proc.poll() is not None:
                raise SystemExit("qemu exited: %s" % self.proc.stdout.read().decode()[-2000:])
            code, out = self.ssh("echo READY", key, timeout=20)
            if code == 0 and "READY" in out:
                return
            time.sleep(3)
        raise SystemExit("guest never accepted ssh")

    def stop(self):
        self.proc.terminate()
        try:
            self.proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            self.proc.kill()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--package", required=True)
    ap.add_argument("--format", choices=["apk", "ipk"], default="apk")
    ap.add_argument("--version", default=OPENWRT_VERSION)
    ap.add_argument("--image", help="local .img or .img.gz; skips the download")
    ap.add_argument("--boot-timeout", type=int, default=240)
    ap.add_argument("--keep", action="store_true")
    args = ap.parse_args()

    package = os.path.abspath(args.package)
    if not os.path.isfile(package):
        raise SystemExit("package not found: %s" % package)

    work = tempfile.mkdtemp(prefix="netgrip-smoke-")
    image = os.path.join(work, "openwrt.img")
    server = None
    vm = None
    failures = []
    try:
        if args.image:
            if args.image.endswith(".gz"):
                with gzip.open(args.image, "rb") as fin, open(image, "wb") as fout:
                    shutil.copyfileobj(fin, fout)
            else:
                shutil.copyfile(args.image, image)
        else:
            url = ("https://downloads.openwrt.org/releases/%s/targets/x86/64/%s"
                   % (args.version, IMAGE_NAME.format(v=args.version)))
            log("downloading %s" % url)
            gz = os.path.join(work, "openwrt.img.gz")
            # downloads.openwrt.org truncates long transfers, and urllib has no
            # retry of its own: a short image fails later as a confusing gzip
            # EOF. Size is checked against Content-Length and the gzip stream
            # is validated before it is used, starting over if either fails.
            for attempt in range(1, 4):
                fetch(url, gz)
                try:
                    with gzip.open(gz, "rb") as fin, open(image, "wb") as fout:
                        shutil.copyfileobj(fin, fout)
                    break
                except (EOFError, OSError) as exc:
                    if attempt == 3:
                        raise SystemExit("image download is incomplete: %s" % exc)
                    log("image is truncated (%s), downloading it again" % exc)
                    os.remove(gz)

        log("injecting the smoke defaults into the image")
        key = inject(image, work)

        http_port = free_port(18100)
        server = subprocess.Popen(
            [sys.executable, "-m", "http.server", str(http_port), "--bind", "127.0.0.1"],
            cwd=os.path.dirname(package), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

        ssh_port = free_port(2222)
        panel_port = free_port(18300)
        log("booting qemu (ssh on %d, panel on %d)" % (ssh_port, panel_port))
        vm = VM(image, ssh_port, panel_port)
        vm.wait_ssh(key, args.boot_timeout)
        log("guest up")

        def step(name, command, timeout=180):
            code, out = vm.ssh(command, key, timeout=timeout)
            if code != 0:
                failures.append("%s: %s" % (name, out.strip()[-300:]))
            return code == 0

        step("network", "uci set network.lan.proto=dhcp && uci commit network && "
                        "/etc/init.d/network restart")
        # The guest has just brought its DHCP lease up; the first package
        # index fetch can land before DNS or the route is ready and fail with
        # no output at all. Three tries, five seconds apart.
        update = ("for i in 1 2 3; do apk update && exit 0; sleep 5; done; exit 1"
                  if args.format == "apk" else
                  "for i in 1 2 3; do opkg update && exit 0; sleep 5; done; exit 1")
        step("internet", update, timeout=300)

        name = os.path.basename(package)
        if step("fetch package", "wget -qO /tmp/%s http://10.0.2.2:%d/%s"
                % (name, http_port, name)):
            if args.format == "apk":
                step("install", "apk add --allow-untrusted /tmp/%s" % name, timeout=300)
            else:
                step("install", "opkg install /tmp/%s" % name, timeout=300)

        step("enable", "/etc/init.d/netgrip enable", timeout=60)
        step("start", "/etc/init.d/netgrip start", timeout=120)
        time.sleep(5)
        step("running", "pgrep -f /usr/sbin/netgrip >/dev/null", timeout=30)
        step("enabled", "/etc/init.d/netgrip enabled", timeout=30)

        code = 0
        try:
            urllib.request.urlopen("http://127.0.0.1:%d/api/version" % panel_port, timeout=10)
        except urllib.error.HTTPError as e:
            code = e.code
        except Exception as exc:  # noqa: BLE001
            failures.append("panel did not answer: %s" % exc)
        else:
            failures.append("panel answered 200 without a session")
        if code and code != 401:
            failures.append("panel answered %d, want 401" % code)

        _, logs = vm.ssh("logread | grep -i netgrip | grep -Ei 'panic|error' "
                         "| grep -v audit.json | head -5", key, timeout=60)
        if logs.strip():
            failures.append("logread has netgrip errors: %s" % logs.strip()[:300])

    finally:
        if vm:
            vm.stop()
        if server:
            server.terminate()
        if args.keep:
            log("kept %s" % work)
        else:
            shutil.rmtree(work, ignore_errors=True)

    if failures:
        for f in failures:
            print("smoke: FAIL: %s" % f)
        return 1
    log("OK: installed, enabled, running, panel 401, logread clean")
    return 0


if __name__ == "__main__":
    sys.exit(main())
