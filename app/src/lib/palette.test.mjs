import test from "node:test";
import assert from "node:assert/strict";
import { aliasText, matchesQuery, paletteHaystack, primaryText, rankEntries } from "./palette.ts";

test("matchesQuery wants every word, in any order and position", () => {
  const haystack = "puertos bocas ethernet switch vlan agregacion lag lacp";
  assert.equal(matchesQuery(haystack, "vlan"), true);
  assert.equal(matchesQuery(haystack, "puertos vlan"), true);
  assert.equal(matchesQuery(haystack, "vlan puertos"), true);
  assert.equal(matchesQuery(haystack, "puertos lag"), true);
  assert.equal(matchesQuery(haystack, "puertos wifi"), false);
  assert.equal(matchesQuery(haystack, "VLAN"), true); // case-insensitive
});

test("matchesQuery with an empty query matches everything", () => {
  assert.equal(matchesQuery("cualquier cosa", ""), true);
  assert.equal(matchesQuery("cualquier cosa", "   "), true);
});

test("matchesQuery matches inside words, which is what people type", () => {
  // "dhcp" inside a longer alias, "reserva" inside "reservas".
  assert.equal(matchesQuery("dhcp reservas arrendamientos", "reserva"), true);
  assert.equal(matchesQuery("wireguard peers", "guard"), true);
});

test("aliases exist for the pages people look for by task, in both languages", () => {
  // The point of the table: the word typed is not the nav label.
  assert.ok(aliasText("lan").includes("dhcp"));
  assert.ok(aliasText("lan").includes("dns"));
  assert.ok(aliasText("wifi").includes("password"));
  assert.ok(aliasText("wifi").includes("contrasena"));
  assert.ok(aliasText("ports").includes("puertos"));
  assert.ok(aliasText("ports").includes("ports") === false); // the label already says it
  assert.ok(aliasText("clients").includes("dispositivos"));
  assert.ok(aliasText("parental").includes("horarios"));
});

test("paletteHaystack joins translated labels with both-language aliases", () => {
  const spanish = paletteHaystack({ label: "Red local", group: "Conexión", hub: "" }, "lan");
  assert.ok(spanish.includes("red local"));
  assert.ok(spanish.includes("conexión"));
  assert.ok(spanish.includes("dhcp"));
  const english = paletteHaystack({ label: "Local network", group: "Connection" }, "lan");
  assert.ok(english.includes("local network"));
  // Aliases are shared: an English panel still finds the page typing "dhcp".
  assert.ok(english.includes("dhcp"));
});

test("rankEntries puts a label prefix above a label match above an alias match", () => {
  const entries = [
    { page: "trafficrules", haystack: "firewall reglas puertos abiertos forward" },
    { page: "ports", haystack: "puertos bocas ethernet" },
    { page: "forwards", haystack: "redireccion puertos port forward nat" },
  ];
  const labels = { trafficrules: "Firewall", ports: "Puertos", forwards: "Redirección de puertos" };
  const got = rankEntries(entries, "puer", (p) => labels[p]);
  assert.equal(got[0].page, "ports"); // label starts with the query
  assert.equal(got[1].page, "forwards"); // label contains it
  assert.equal(got[2].page, "trafficrules"); // only an alias matches
});

test("a primary term beats another page that only mentions it", () => {
  // "dhcp" is where DHCP is configured (lan) and something Clients lists.
  const entries = [
    { page: "clients", haystack: paletteHaystack({ label: "Clientes" }, "clients") },
    { page: "lan", haystack: paletteHaystack({ label: "Red local" }, "lan") },
  ];
  const labels = { clients: "Clientes", lan: "Red local" };
  const got = rankEntries(entries, "dhcp", (p) => labels[p]);
  assert.deepEqual(got.map((e) => e.page), ["lan", "clients"]);
});

test("primaryText is declared for the pages whose words are ambiguous", () => {
  assert.ok(primaryText("lan").includes("dhcp"));
  assert.ok(primaryText("ports").includes("puertos"));
  assert.ok(primaryText("parental").includes("horarios"));
  assert.equal(primaryText("terminal"), "");
});

test("rankEntries keeps the input order when scores tie", () => {
  const entries = [
    { page: "a", haystack: "algo uno" },
    { page: "b", haystack: "algo dos" },
  ];
  const got = rankEntries(entries, "algo", (p) => p.toUpperCase());
  assert.deepEqual(got.map((e) => e.page), ["a", "b"]);
});

test("rankEntries with no query returns everything, unfiltered", () => {
  const entries = [
    { page: "a", haystack: "uno" },
    { page: "b", haystack: "dos" },
  ];
  assert.equal(rankEntries(entries, "", (p) => p).length, 2);
  assert.equal(rankEntries(entries, "zzz", (p) => p).length, 0);
});
