/* global URL */
import test, { after } from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { BlockList, isIP } from "node:net";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

const allowed = new BlockList();
for (const [net, prefix] of [
  // Documentation (RFC 5737).
  ["192.0.2.0", 24], ["198.51.100.0", 24], ["203.0.113.0", 24],
  // Private, carrier NAT, loopback, link local, and the ones no host uses:
  // "any", multicast and netmasks.
  ["10.0.0.0", 8], ["172.16.0.0", 12], ["192.168.0.0", 16], ["100.64.0.0", 10],
  ["127.0.0.0", 8], ["169.254.0.0", 16], ["0.0.0.0", 8], ["224.0.0.0", 3],
]) allowed.addSubnet(net, prefix, "ipv4");
for (const [net, prefix] of [
  // Documentation (RFC 3849), then "any" and loopback, ULA, link local, multicast.
  ["2001:db8::", 32], ["::", 127], ["fc00::", 7], ["fe80::", 10], ["ff00::", 8],
]) allowed.addSubnet(net, prefix, "ipv6");

// Public resolvers a real panel shows too: DNS servers and probe targets.
const resolvers = new Set(["1.1.1.1", "8.8.8.8", "9.9.9.9"]);

const dir = fileURLToPath(new URL(".", import.meta.url));

test("the demo data only uses addresses that belong to nobody", () => {
  let seen = 0;
  const routable = [];
  for (const file of readdirSync(dir).filter((f) => f.endsWith(".ts"))) {
    readFileSync(dir + file, "utf8").split("\n").forEach((line, i) => {
      // Whole tokens, so an SNMP OID is not read as an address.
      for (const [token] of line.matchAll(/[0-9a-f.:]+/gi)) {
        const addr = isIP(token) ? token : token.replace(/:\d+$/, "");
        const family = isIP(addr);
        if (!family) continue;
        seen++;
        if (!resolvers.has(addr) && !allowed.check(addr, `ipv${family}`)) routable.push(`${file}:${i + 1}`);
      }
    });
  }
  assert.ok(seen > 0, "no address found");
  assert.deepEqual(routable, [], "routable addresses in the demo data");
});

const vite = await createServer({
  root: fileURLToPath(new URL("../..", import.meta.url)),
  configFile: false,
  logLevel: "error",
  appType: "custom",
  server: { middlewareMode: true, hmr: false, ws: false, watch: null },
  optimizeDeps: { noDiscovery: true },
});
after(() => vite.close());

const { demoApi } = await vite.ssrLoadModule("/src/demo/index.ts");

test("every demo card shows the same WAN address", async () => {
  const wan = await demoApi.wan();
  const ddns = await demoApi.ddns();
  const ovpn = await demoApi.openvpn();
  assert.equal(ddns.wan_ip, wan.ipv4[0], "dynamic DNS");
  assert.equal(ddns.wan_ipv6, wan.ipv6[0], "dynamic DNS, IPv6");
  assert.equal(ovpn.wan_ip, wan.ipv4[0], "OpenVPN");
});
