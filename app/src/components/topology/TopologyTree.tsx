import { useTranslation } from "react-i18next";
import type { LucideIcon } from "lucide-react";
import { EthernetPort, Network, Radio, Router, Wifi } from "lucide-react";
import { deviceTypeIcon } from "../clients/catalog";
import type { NodeRole, TopoClient, TopoGroup, TopoMember, TopologyTree } from "./model";
import { BAND_HEX, BAND_SHORT, truncate } from "./model";

/**
 * The fleet network map (#1230) as a tree of cards, in the shape the reference
 * layout uses: the member on top, and under it one card per thing it exposes —
 * its wired ports and one per SSID, so guests and IoT are separate places and
 * every Wi-Fi row carries its band colour.
 *
 * Members other than the router hang beside the router's own cards as a
 * column: their card, then theirs under it. A single flat row of every card
 * ran out of width with a real fleet, and a column per member keeps each
 * device's cards visibly together.
 *
 * HTML and the design system, not a canvas: the data is a tree, and cards with
 * real text stay readable at any width, on a phone included.
 */
export function TopologyTree({ tree }: { tree: TopologyTree }) {
  const { t } = useTranslation();
  if (tree.empty || !tree.root) return null;
  const root = tree.root;

  return (
    <div className="flex flex-col items-center">
      <MemberCard member={root} root />

      {(root.groups.length > 0 || tree.members.length > 0) && (
        <>
          <span className="h-4 w-px bg-border-strong" aria-hidden />
          <ul className="topo-children">
            {root.groups.length > 0 && (
              <li>
                <Column cards={root.groups} />
              </li>
            )}
            {tree.members.map((m) => (
              <li key={m.id}>
                <Column member={m} cards={m.groups} />
              </li>
            ))}
          </ul>
        </>
      )}

      {tree.members.length > 0 && (
        <p className="mx-auto mt-4 max-w-md text-center text-[10.5px] leading-snug text-faint">
          {t("topology.uplinkNote")}
        </p>
      )}
    </div>
  );
}

/** One branch of the tree: a member's card and its cards stacked under it.
 *
 *  Only the wired card is joined to the device with a line: a line into a
 *  Wi-Fi card would read as a cable to a network that is by definition not
 *  wired. The wireless cards sit under the same column, sorted after the
 *  wired one, with the "Wi-Fi" label saying what they are. */
function Column({ member, cards }: { member?: TopoMember; cards: TopoGroup[] }) {
  const { t } = useTranslation();
  const wired = cards.filter((g) => g.kind === "cable");
  const wireless = cards.filter((g) => g.kind !== "cable");
  return (
    <div className="flex flex-col items-stretch gap-2.5">
      {member && <MemberCard member={member} />}
      {wired.map((g) => (
        <div key={g.key} className="flex flex-col">
          {member && <span className="mx-auto h-2 w-px bg-border-strong" aria-hidden />}
          <GroupCard group={g} />
        </div>
      ))}
      {wireless.length > 0 && (
        <div className="mt-0.5 flex flex-col gap-2">
          <span className="px-0.5 text-[9.5px] font-semibold uppercase tracking-wide text-faint">
            {t("topology.section.wifi")}
          </span>
          {wireless.map((g) => (
            <GroupCard key={g.key} group={g} />
          ))}
        </div>
      )}
    </div>
  );
}

const ROLE_ICON: Record<NodeRole, LucideIcon> = { router: Router, ap: Wifi, switch: Network };

function MemberCard({ member, root = false }: { member: TopoMember; root?: boolean }) {
  const { t } = useTranslation();
  const Icon = ROLE_ICON[member.role] ?? Router;
  const tone = !member.reachable ? "var(--color-danger)" : root ? "var(--color-accent)" : "var(--color-muted)";
  const subtitle = !member.reachable
    ? member.error || t("topology.unreachable")
    : [t(`topology.role.${member.role}`), member.local ? t("topology.thisDevice") : member.address]
        .filter(Boolean)
        .join(" · ");

  return (
    <div
      className={`shrink-0 rounded-lg border bg-surface shadow-card ${root ? "w-[240px] border-accent/50" : "w-full border-border"}`}
    >
      <header className="flex items-center gap-2 px-3 py-2">
        <span className="grid h-7 w-7 shrink-0 place-items-center rounded-md" style={{ background: "var(--color-fill)" }}>
          <Icon size={14} style={{ color: tone }} aria-hidden />
        </span>
        <div className="min-w-0 flex-1">
          <p className="truncate text-[12.5px] font-semibold text-text" title={member.name}>
            {member.name}
          </p>
          <p className={`truncate text-[10.5px] ${member.reachable ? "text-faint" : "text-danger"}`} title={subtitle}>
            {subtitle}
          </p>
        </div>
        <span className="shrink-0 text-[10.5px] text-faint">
          {t("topology.clientsCount", { count: member.clients })}
        </span>
      </header>
      {member.groups.length === 0 && (
        <p className="border-t border-border px-3 py-2 text-[11px] text-faint">{t("topology.nothingReported")}</p>
      )}
    </div>
  );
}

function GroupCard({ group }: { group: TopoGroup }) {
  return (
    <section className="w-full shrink-0 rounded-lg border border-border bg-surface shadow-card">
      <GroupHeader group={group} />
      <div className="p-2">
        <GroupBody group={group} compact />
      </div>
    </section>
  );
}

function groupTone(group: TopoGroup): string {
  if (group.kind === "cable") return "var(--color-success)";
  switch (group.group) {
    case "guest":
      return "var(--color-warn)";
    case "iot":
      return "var(--color-violet)";
    default:
      return "var(--color-accent)";
  }
}

function GroupHeader({ group }: { group: TopoGroup }) {
  const { t } = useTranslation();
  const Icon: LucideIcon = group.kind === "cable" ? EthernetPort : Radio;
  const tone = groupTone(group);
  const used = group.ports?.filter((p) => p.up).length ?? 0;
  const title = group.kind === "cable" ? t("topology.section.cable") : truncate(group.title, 20);
  const bandsText =
    (group.bands ?? []).filter((b) => b !== "unknown").map((b) => BAND_SHORT[b]).join(" · ") ||
    t("topology.bandsMixed");
  const subtitle =
    group.kind === "cable"
      ? t("topology.portsLinked", { used, total: group.ports?.length ?? 0 })
      : group.group
        ? `${t(`topology.group.${group.group}`)} · ${bandsText}`
        : bandsText;

  return (
    <header className="flex items-center gap-2 border-b border-border px-2.5 py-2">
      <span className="grid h-6 w-6 shrink-0 place-items-center rounded" style={{ background: "var(--color-fill)" }}>
        <Icon size={13} style={{ color: tone }} aria-hidden />
      </span>
      <div className="min-w-0 flex-1">
        <p className="truncate text-[12px] font-semibold text-text" title={group.kind === "cable" ? title : group.title}>
          {title}
        </p>
        <p className="truncate text-[10px] text-faint">{subtitle}</p>
      </div>
      <span className="shrink-0 text-[10.5px] text-faint">{group.clients.length}</span>
    </header>
  );
}

function GroupBody({ group, compact = false }: { group: TopoGroup; compact?: boolean }) {
  const { t } = useTranslation();
  if (group.kind === "cable" && group.ports) {
    return (
      <div className="flex flex-col gap-2">
        <div className="grid grid-cols-4 gap-1 rounded-md bg-fill p-1.5">
          {group.ports.map((p) => (
            <div key={p.name} className="overflow-hidden rounded border border-border bg-surface px-1 pb-0.5 pt-1 text-center">
              <span
                className="mx-auto mb-1 block h-1 w-full rounded-full"
                style={{ background: p.up ? "var(--color-success)" : "var(--color-border-strong)" }}
                aria-hidden
              />
              <span className="block truncate text-[9px] text-muted" title={p.name}>
                {p.name}
              </span>
            </div>
          ))}
        </div>
        {group.clients.length === 0 ? (
          <p className="px-1 text-[11px] text-faint">{t("topology.noDevices")}</p>
        ) : (
          <ul className="flex flex-col">
            {group.clients.map((c, i) => (
              <ClientRow
                key={c.mac}
                client={c}
                showPort={compact && (i === 0 || group.clients[i - 1]?.port !== c.port)}
              />
            ))}
          </ul>
        )}
      </div>
    );
  }
  if (group.clients.length === 0) {
    return <p className="px-1 text-[11px] text-faint">{t("topology.noClients")}</p>;
  }
  return (
    <ul className="flex flex-col">
      {group.clients.map((c) => (
        <ClientRow key={c.mac} client={c} />
      ))}
    </ul>
  );
}

function ClientRow({ client, showPort = false }: { client: TopoClient; showPort?: boolean }) {
  const Icon = deviceTypeIcon(client.kind, client.name);
  const band = client.wired ? undefined : BAND_HEX[client.band];
  return (
    <>
      {showPort && (
        <li className="mt-1 flex items-center gap-1 text-[9px] font-semibold uppercase tracking-wide text-faint first:mt-0">
          <EthernetPort size={9} aria-hidden />
          {client.port}
        </li>
      )}
      <li className="flex items-center gap-1.5 rounded px-1 py-[3px] hover:bg-fill">
        <Icon
          size={12}
          className="shrink-0"
          style={{ color: client.wired ? "var(--color-success)" : "var(--color-muted)" }}
          aria-hidden
        />
        <span className="min-w-0 flex-1 truncate text-[11px] text-text" title={client.name}>
          {client.name}
        </span>
        {band && (
          <span
            className="h-1.5 w-1.5 shrink-0 rounded-full"
            style={{ background: band }}
            title={BAND_SHORT[client.band]}
            aria-label={BAND_SHORT[client.band]}
          />
        )}
        {client.weak && (
          <span className="shrink-0 text-[9px]" style={{ color: "var(--color-warn)" }}>
            {client.signal}
          </span>
        )}
        <span className="shrink-0 font-mono text-[9.5px] text-faint">{client.ip || "—"}</span>
      </li>
    </>
  );
}
