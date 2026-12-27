import test from "node:test";
import assert from "node:assert/strict";
import { OVPN_EXPIRY_WARN_DAYS, ovpnExpiryWarnings } from "./ovpnExpiry.ts";

const DAY = 86400;
// 2027-01-01T00:00:00Z. The clock is an argument, no test waits for a date.
const NOW = 1798761600;

const probe = (over = {}) => ({
  installed: true, has_pki: true, active: true, running: true,
  port: "1194", subnet: "10.8.0.0 255.255.255.0",
  clients: [], public_host: "", wan_ip: "", ddns_domains: [],
  ...over,
});

const quiet = { crlUnreadable: false, clients: {} };

test("nothing to say while every date is far away", () => {
  const far = NOW + 3000 * DAY;
  assert.deepEqual(ovpnExpiryWarnings(probe({
    ca_not_after: far, server_not_after: far, crl_not_after: far,
    clients: [{ name: "alice", not_after: far }],
  }), NOW), quiet);
});

test("the warning starts ninety days before and not a day earlier", () => {
  assert.equal(OVPN_EXPIRY_WARN_DAYS, 90);
  const before = NOW + 91 * DAY;
  const inside = NOW + 90 * DAY;
  assert.deepEqual(ovpnExpiryWarnings(probe({ server_not_after: before }), NOW), quiet);
  assert.deepEqual(ovpnExpiryWarnings(probe({ server_not_after: inside }), NOW), {
    ...quiet, server: { notAfter: inside, expired: false },
  });
});

test("each piece is reported on its own", () => {
  const soon = NOW + 30 * DAY;
  const far = NOW + 3000 * DAY;
  assert.deepEqual(ovpnExpiryWarnings(probe({
    ca_not_after: soon, server_not_after: far, crl_not_after: far,
  }), NOW), { ...quiet, ca: { notAfter: soon, expired: false } });
  assert.deepEqual(ovpnExpiryWarnings(probe({
    ca_not_after: far, server_not_after: far, crl_not_after: soon,
  }), NOW), { ...quiet, crl: { notAfter: soon, expired: false } });
});

test("only the clients that are running out are listed", () => {
  const soon = NOW + 10 * DAY;
  const got = ovpnExpiryWarnings(probe({
    clients: [
      { name: "old-laptop", not_after: soon },
      { name: "new-phone", not_after: NOW + 3650 * DAY },
    ],
  }), NOW);
  assert.deepEqual(got.clients, { "old-laptop": { notAfter: soon, expired: false } });
});

test("a date that has passed is expired, down to the second", () => {
  const got = ovpnExpiryWarnings(probe({
    server_not_after: NOW,
    crl_not_after: NOW + 1,
    clients: [{ name: "alice", not_after: NOW - 400 * DAY }],
  }), NOW);
  assert.deepEqual(got.server, { notAfter: NOW, expired: true });
  assert.deepEqual(got.crl, { notAfter: NOW + 1, expired: false });
  assert.deepEqual(got.clients.alice, { notAfter: NOW - 400 * DAY, expired: true });
});

test("a router that sends no dates gives no warning", () => {
  // What a router from before these fields answers, and a file that could
  // not be read: silence, not an expiry at the epoch.
  assert.deepEqual(ovpnExpiryWarnings(probe({ clients: [{ name: "alice" }] }), NOW), quiet);
  assert.deepEqual(ovpnExpiryWarnings(probe({ ca_not_after: 0, clients: [{ name: "alice", not_after: 0 }] }), NOW), quiet);
});

test("a revocation list that cannot be read is a warning of its own", () => {
  assert.deepEqual(ovpnExpiryWarnings(probe({ crl_unreadable: true }), NOW), { ...quiet, crlUnreadable: true });
});
