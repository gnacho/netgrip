import type { FwdRule } from "../types";

const protocols = (proto: string) => (proto === "tcpudp" ? "tcp udp" : proto).split(" ");

/**
 * Why a forward cannot be saved next to the ones listed, with the rules the
 * router applies: TCP to one device and UDP to another can share an external
 * port, and the two protocols towards one device are a single rule.
 */
export function fwdConflict(
  rules: FwdRule[],
  draft: { section?: string; srcDport: string; destIP: string; proto: string },
): "duplicate" | "sameHost" | undefined {
  const same = rules.filter((r) => r.section !== draft.section && r.src_dport === draft.srcDport);
  const wanted = protocols(draft.proto);
  if (same.some((r) => r.managed && r.dest_ip === draft.destIP && !wanted.every((p) => protocols(r.proto).includes(p)))) {
    return "sameHost";
  }
  return same.some((r) => protocols(r.proto).some((p) => wanted.includes(p))) ? "duplicate" : undefined;
}
