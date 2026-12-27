import test from "node:test";
import assert from "node:assert/strict";
import { saveLan } from "./lanSave.ts";

const address = { ipaddr: "192.168.5.1", netmask: "255.255.255.0", confirm: true };
const dhcp = { enabled: true, start: 50, limit: 20, lease_time: 60 };

/** What a save sends, with a router that opens a window for an address change. */
async function sent(...args) {
  const calls = [];
  const answer = (name, confirm) => async (body) => {
    calls.push([name, body]);
    return { status: "applied", rolled_back: false, state: {}, confirm };
  };
  await saveLan({ setLan: answer("setLan", { id: "w1", expires: 1 }), setDhcp: answer("setDhcp") }, ...args);
  return calls;
}

test("the address and the DHCP settings go in one request", async () => {
  assert.deepEqual(await sent(address, dhcp), [["setLan", { ...address, dhcp }]]);
});

test("an address change on its own does not mention DHCP", async () => {
  assert.deepEqual(await sent(address, undefined), [["setLan", address]]);
});

test("DHCP on its own keeps its own request", async () => {
  assert.deepEqual(await sent(undefined, dhcp), [["setDhcp", dhcp]]);
});
