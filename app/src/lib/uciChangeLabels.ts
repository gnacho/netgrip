/**
 * Turns a raw UCI key like "network.lan.ipaddr" into something readable
 * ("Network interface" / "IP address") for the external-changes review
 * (#1224). Both lookups are keyed by i18n key, not by literal text, so the
 * caller translates with `t()` and the labels stay in ES/EN like the rest
 * of the panel; an unmapped category or option falls back to the raw UCI
 * name rather than disappearing.
 */

/** config -> section type -> i18n key for the category label. */
const CATEGORY_KEY: Record<string, Record<string, string>> = {
  network: {
    interface: "uciChanges.category.networkInterface",
    device: "uciChanges.category.networkDevice",
    switch_vlan: "uciChanges.category.vlan",
    globals: "uciChanges.category.networkSettings",
  },
  wireless: {
    "wifi-device": "uciChanges.category.wifiRadio",
    "wifi-iface": "uciChanges.category.wifiNetwork",
  },
  firewall: {
    redirect: "uciChanges.category.portForward",
    rule: "uciChanges.category.firewallRule",
    zone: "uciChanges.category.firewallZone",
    forwarding: "uciChanges.category.firewallForwarding",
    nat: "uciChanges.category.firewallNat",
    defaults: "uciChanges.category.firewallSettings",
  },
  dhcp: {
    host: "uciChanges.category.dhcpReservation",
    dnsmasq: "uciChanges.category.dhcpSettings",
    domain: "uciChanges.category.dnsRecord",
    dhcp: "uciChanges.category.dhcpSettings",
  },
  ddns: {
    service: "uciChanges.category.ddns",
  },
  openvpn: {
    openvpn: "uciChanges.category.openvpn",
  },
  wgrouting: {
    peer: "uciChanges.category.wireguardPeer",
  },
  system: {
    led: "uciChanges.category.led",
    system: "uciChanges.category.systemSettings",
  },
  upnpd: {
    upnpd: "uciChanges.category.upnp",
  },
};

/** option name -> i18n key for the field label, for the handful of options
 * that show up often enough to be worth naming instead of just prettifying. */
const FIELD_KEY: Record<string, string> = {
  ipaddr: "uciChanges.field.ipAddress",
  ip6addr: "uciChanges.field.ipv6Address",
  netmask: "uciChanges.field.netmask",
  gateway: "uciChanges.field.gateway",
  proto: "uciChanges.field.protocol",
  ssid: "uciChanges.field.ssid",
  key: "uciChanges.field.password",
  encryption: "uciChanges.field.encryption",
  disabled: "uciChanges.field.disabled",
  enabled: "uciChanges.field.enabled",
  dest_port: "uciChanges.field.destPort",
  dest_ip: "uciChanges.field.destIp",
  src_dport: "uciChanges.field.srcPort",
  src_ip: "uciChanges.field.srcIp",
  target: "uciChanges.field.action",
  name: "uciChanges.field.name",
  mac: "uciChanges.field.macAddress",
  domain: "uciChanges.field.domain",
  lookup_host: "uciChanges.field.lookupHost",
};

/** config.section_type -> i18n key. Looked up only when `section_type`
 * is present; callers decide what to show when it is missing. */
export function uciChangeCategoryKey(config: string, sectionType?: string): string | undefined {
  if (!sectionType) return undefined;
  return CATEGORY_KEY[config]?.[sectionType];
}

/** option -> i18n key, or undefined when there is no named label for it. */
export function uciChangeFieldKey(option?: string): string | undefined {
  if (!option) return undefined;
  return FIELD_KEY[option];
}

/** Falls back to a prettified version of the raw option when there is no
 * named label: "dest_port" -> "Dest port". Never empty for a non-empty
 * input, so the UI always has something to show. */
export function prettifyOption(option: string): string {
  if (!option) return option;
  const spaced = option.replace(/_/g, " ");
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}
