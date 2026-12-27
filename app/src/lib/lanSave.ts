import type { DHCPConfig, LANConfig, ModuleResult } from "../types";

interface LanClient {
  setLan: (opts: { ipaddr: string; netmask: string; confirm: boolean; dhcp?: DHCPConfig }) => Promise<ModuleResult<LANConfig>>;
  setDhcp: (cfg: DHCPConfig) => Promise<ModuleResult<LANConfig>>;
}

/**
 * Sends one save of the LAN card. With an address change the DHCP settings go
 * in the same request: the panel moves with the address, so there is no second
 * request, and the router undoes both together (#1715).
 */
export async function saveLan(
  client: LanClient,
  address: { ipaddr: string; netmask: string; confirm: boolean } | undefined,
  dhcp: DHCPConfig | undefined,
): Promise<ModuleResult<LANConfig>> {
  if (address) return client.setLan(dhcp ? { ...address, dhcp } : address);
  if (dhcp) return client.setDhcp(dhcp);
  throw new Error("nothing to save");
}
