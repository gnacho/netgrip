import test from "node:test";
import assert from "node:assert/strict";
import { qrMatrix } from "./qrMatrix.ts";

const key = (c) => `${c.repeat(43)}=`;
const profile = (psk) => [
  "[Interface]", `PrivateKey = ${key("a")}`, "Address = 10.66.0.13/32", "DNS = 10.66.0.1", "ListenPort = 51820", "",
  "[Peer]", `PublicKey = ${key("b")}`, ...(psk ? [`PresharedKey = ${key("c")}`] : []),
  "AllowedIPs = 0.0.0.0/0, ::/0", "Endpoint = vpn.example.com:51820", "PersistentKeepalive = 25", "",
].join("\n");

for (const psk of [false, true]) {
  test(`WireGuard profile ${psk ? "with" : "without"} PSK keeps 5 whole px per module (#1559)`, () => {
    const qr = qrMatrix(profile(psk));
    assert.ok(qr.modules <= 81, `too dense: ${qr.modules} modules`);
    assert.equal(qr.side, qr.modules * 5);
    assert.ok(qr.side <= 410);
  });
}

test("a longer payload shrinks to a whole number of px and still fits", () => {
  const qr = qrMatrix("x".repeat(900));
  assert.equal(qr.side % qr.modules, 0);
  assert.ok(qr.side <= 410);
});

test("no payload or too much data gives no QR", () => {
  assert.equal(qrMatrix(undefined), undefined);
  assert.equal(qrMatrix("x".repeat(5000)), undefined);
});
