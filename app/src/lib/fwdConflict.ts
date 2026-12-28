import type { FwdRule } from "../types";

// A rule with no proto option takes both TCP and UDP, as firewall4 reads it
// and as the server counts it (#1855, #1870).
const protocols = (proto: string) => {
  if (proto === "" || proto === "tcpudp" || proto === "tcp udp") return ["tcp", "udp"];
  return proto.split(" ");
};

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

/**
 * i18n key for a conflict problem code returned by the API, so a rejected
 * forward shows its reason translated instead of a raw English sentence
 * hidden behind "technical detail" (#1675).
 */
export function fwdProblemKey(problem: string | undefined): string | undefined {
  switch (problem) {
    case "duplicate": return "fwd.duplicate";
    case "same_host": return "fwd.duplicateHost";
    case "section_in_use": return "fwd.sectionInUse";
  }
  return undefined;
}

/**
 * What a failed forward banner says: the translated reason when the server
 * gave one of those problem codes, otherwise "not restored" only if the
 * router really rolled back. A rejected write changes nothing to restore.
 */
export function fwdFailureKey(problem: string | undefined, rolledBack: boolean): string {
  return fwdProblemKey(problem) ?? (rolledBack ? "fwd.rolledBack" : "fwd.failed");
}
