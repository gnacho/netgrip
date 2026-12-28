import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowDown, ArrowRight, ArrowUp, ArrowUpDown, Clock, Globe, Home, Pencil, Plus, Router, ShieldAlert, Trash2 } from "lucide-react";
import { api } from "../../api";
import { oneRowPerBlock } from "../../lib/firewallBlocks";
import type { FirewallProbe, FWRule, FirewallRuleAdd, FWZone } from "../../types";
import {
  ActionBanner, Banner, Button, Card, ConfirmDialog, EmptyState, Field, Modal,
  Pill, SegmentedControl, SkeletonRows, type PillTone,
} from "../ui";
import { useActionCycle } from "../wifi/action";
import { useRollbackConfirm } from "../rollback";
import type { TFunction } from "i18next";

const TARGET_LABELS: Record<string, string> = {
  ACCEPT: "trafficRules.allow",
  DROP: "trafficRules.deny",
  REJECT: "trafficRules.reject",
};

function toneFor(v: string): PillTone {
  if (v === "ACCEPT") return "ok";
  if (v === "REJECT" || v === "DROP") return "danger";
  return "muted";
}

/* ── Anti lock-out (espejo del backend lockoutRisk) ─────────────────── */

function ipv4ToInt(ip: string): number {
  const parts = ip.split(".").map(Number);
  if (parts.length !== 4 || parts.some((n) => Number.isNaN(n) || n < 0 || n > 255)) return NaN;
  return ((parts[0] << 24) >>> 0) + (parts[1] << 16) + (parts[2] << 8) + parts[3];
}

function cidrToRange(cidr: string): { start: number; end: number } | null {
  const [ip, bitsStr] = cidr.split("/");
  const bits = Number(bitsStr);
  if (!Number.isInteger(bits) || bits < 0 || bits > 32) return null;
  const start = ipv4ToInt(ip);
  if (Number.isNaN(start)) return null;
  const mask = bits === 0 ? 0 : (0xffffffff << (32 - bits)) >>> 0;
  const netStart = (start & mask) >>> 0;
  const end = (netStart | (~mask >>> 0)) >>> 0;
  return { start: netStart, end };
}

function cidrContains(outer: string, inner: string): boolean {
  const o = cidrToRange(outer);
  const i = cidrToRange(inner);
  if (!o || !i) return false;
  return o.start <= i.start && i.end <= o.end;
}

/** True for an IPv4 literal or CIDR: the addresses a device rule matches,
 * which say nothing about that device's IPv6 traffic (#1707). */
function isIPv4Address(value: string): boolean {
  const [addr, bits, extra] = value.trim().split("/");
  if (extra !== undefined) return false;
  const parts = addr.split(".");
  if (parts.length !== 4 || parts.some((p) => !/^\d{1,3}$/.test(p) || Number(p) > 255)) return false;
  return bits === undefined || (/^\d{1,2}$/.test(bits) && Number(bits) <= 32);
}

function lockoutRisk(rule: FirewallRuleAdd, mgmtCidr?: string): boolean {
  if (rule.target !== "DROP" && rule.target !== "REJECT") return false;
  if (rule.dest_ip || rule.dest_port || rule.src_port) return false;
  const src = (rule.src_ip ?? "").trim();
  if (!src || src === "0.0.0.0/0" || src === "0.0.0.0") return true;
  if (mgmtCidr && cidrContains(src, mgmtCidr)) return true;
  return false;
}

/* ── Diagrama de zonas (solo lectura) ───────────────────────────────── */

function ZoneDiagram({ zones }: { zones: FWZone[] }) {
  const { t } = useTranslation();
  const wan = zones.find((z) => z.name === "wan");
  const lan = zones.find((z) => z.name === "lan");
  const inP = wan?.input ?? "-";
  const outP = wan?.output ?? "-";
  const fwdP = wan?.forward ?? "-";
  const homeIn = lan?.input ?? "-";
  const homeFwd = lan?.forward ?? "-";
  const policyColor = (p: string) => p === "ACCEPT" ? "var(--color-ok)" : p === "REJECT" || p === "DROP" ? "var(--color-danger)" : "var(--color-muted)";
  const policyLabel = (p: string) => t(TARGET_LABELS[p] ?? "", { defaultValue: p });
  const dot = (label: string, p: string) => (
    <span key={label} className="inline-flex items-center gap-1 text-[10px] text-faint">
      <span className="h-2 w-2 rounded-full" style={{ background: policyColor(p) }} aria-hidden="true" />
      {label}
    </span>
  );
  const Connector = ({ p, label }: { p: string; label: string }) => (
    <div className="flex flex-1 flex-col items-center justify-center gap-1 px-1 min-w-0">
      <div className="rounded-full border px-2 py-0.5 text-[10px] font-semibold"
        style={{ color: policyColor(p), borderColor: policyColor(p), background: "var(--color-surface-2)" }}>
        {policyLabel(p)}
      </div>
      <ArrowRight size={16} className="text-faint shrink-0" aria-hidden="true" />
      <span className="text-[10px] text-faint">{label}</span>
    </div>
  );
  const ZoneCard = ({ icon: Icon, title, network, dots, tone }: {
    icon: typeof Globe; title: string; network: string; dots: React.ReactNode; tone?: "accent";
  }) => (
    <div className={`flex-1 min-w-0 rounded-lg border px-3 py-2.5 ${tone ? "border-accent bg-accent-soft" : "border-border-strong bg-surface-2"}`}>
      <div className="flex items-center gap-2">
        <span className={`flex h-7 w-7 shrink-0 items-center justify-center rounded-md ${tone ? "bg-accent text-accent" : "bg-surface text-muted"}`} aria-hidden="true">
          <Icon size={15} />
        </span>
        <span className={`truncate text-small font-semibold ${tone ? "text-accent" : "text-text"}`}>{title}</span>
      </div>
      <p className="mt-1 font-mono text-caption text-muted truncate">{network}</p>
      <div className="mt-1 flex flex-wrap gap-x-3">{dots}</div>
    </div>
  );

  return (
    <div className="flex items-stretch gap-1" role="img"
      aria-label={`${t("trafficRules.diagramInternet")} → ${t("trafficRules.diagramRouter")} → ${t("trafficRules.diagramHome")}`}>
      <ZoneCard icon={Globe} title={t("trafficRules.diagramInternet")} network={wan?.network.join(", ") || "wan"}
        dots={<>{dot("in", inP)}{dot("out", outP)}{dot("fwd", fwdP)}</>} />
      <Connector p={inP} label={t("trafficRules.policyIn", { policy: policyLabel(inP) })} />
      <ZoneCard icon={Router} title={t("trafficRules.diagramRouter")} tone="accent"
        network={wan?.masq ? `NAT · ${policyLabel(inP)} ← wan` : policyLabel(inP)}
        dots={<>{dot("in", inP)}{dot("fwd", fwdP)}</>} />
      <Connector p={homeIn} label={t("trafficRules.policyIn", { policy: policyLabel(homeIn) })} />
      <ZoneCard icon={Home} title={t("trafficRules.diagramHome")} network={lan?.network.join(", ") || "lan"}
        dots={<>{dot("in", homeIn)}{dot("fwd", homeFwd)}</>} />
    </div>
  );
}

/* ── Columnas ordenables (#782) ─────────────────────────────────────── */

type FwSortKey = "name" | "src" | "dest" | "proto" | "target";
type FwSort = { key: FwSortKey; dir: 1 | -1 };

/** Desktop column template shared by the header and the rows. */
const FW_GRID =
  "md:grid md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_minmax(0,1.2fr)_4.5rem_6rem_5.5rem_6rem_4rem] md:items-center md:gap-2";

function fwExtra(r: FWRule, name: string): string {
  return r.extra_options?.find((o) => o.name === name)?.value ?? "";
}

/** A managed allow rule with the zone pair the panel writes (#1717) has no
 * zones in extra_options: both sides are the LAN zone. */
function fwPanelLAN(r: FWRule): boolean {
  return r.managed && r.target === "ACCEPT" && !r.unzoned
    && !fwExtra(r, "src") && !fwExtra(r, "dest");
}

function fwZone(r: FWRule, name: "src" | "dest"): string {
  const explicit = fwExtra(r, name);
  if (explicit) return explicit;
  if (name === "dest" && r.dest_ip) return "";
  if (name === "src" && r.src_ip) return "";
  return fwPanelLAN(r) ? "lan" : "";
}

/** What a row shows in the origin/destination columns, so ordering by a
 * column matches what is on screen (a zone rule sorts by its zone). */
function fwSortValue(r: FWRule, key: FwSortKey): string {
  switch (key) {
    case "name": return (r.name || r.section).toLowerCase();
    case "src": return (r.src_ip || fwZone(r, "src")).toLowerCase();
    case "dest": return (r.dest_ip || fwZone(r, "dest") || r.dest_port || "").toLowerCase();
    case "proto": return (r.proto || "").toLowerCase();
    case "target": return (r.target || "").toLowerCase();
  }
}

function fwSortLabel(key: FwSortKey, t: TFunction): string {
  switch (key) {
    case "name": return t("trafficRules.colName");
    case "src": return t("trafficRules.colSrc");
    case "dest": return t("trafficRules.colDest");
    case "proto": return t("trafficRules.colProto");
    case "target": return t("trafficRules.colTarget");
  }
}

function FwSortHeader({ col, sort, onSort }: {
  col: FwSortKey;
  sort: FwSort;
  onSort: (k: FwSortKey) => void;
}) {
  const { t } = useTranslation();
  const active = sort.key === col;
  const Icon = !active ? ArrowUpDown : sort.dir === 1 ? ArrowUp : ArrowDown;
  return (
    <button
      type="button"
      onClick={() => onSort(col)}
      aria-pressed={active}
      className={`inline-flex items-center gap-1 text-eyebrow uppercase tracking-wide ring-focus rounded-sm
        transition-colors duration-[var(--dur-fast)] ${active ? "text-text" : "text-faint hover:text-text"}`}
    >
      {fwSortLabel(col, t)}
      <Icon size={12} aria-hidden="true" />
    </button>
  );
}

/* ── Editor de reglas de tráfico ────────────────────────────────────── */

export function TrafficRulesCard() {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<FirewallProbe>();
  const { phase, detail, busy, run, clear } = useActionCycle();
  const rc = useRollbackConfirm();
  const [modal, setModal] = useState(false);
  const [editing, setEditing] = useState<FWRule>();
  const [toDelete, setToDelete] = useState<FWRule>();

  useEffect(() => { api.firewall().then(setProbe).catch(() => {}); }, []);

  const rules = oneRowPerBlock(probe?.rules ?? []);
  const managed = rules.filter((r) => r.managed);
  const otherRules = rules.filter((r) => !r.managed);
  const [sort, setSort] = useState<FwSort>({ key: "name", dir: 1 });

  const toggleSort = (key: FwSortKey) => {
    setSort((s) => (s.key === key ? { key, dir: s.dir === 1 ? -1 : 1 } : { key, dir: 1 }));
  };
  const sortList = (list: FWRule[]) => [...list].sort((a, b) => {
    const cmp = fwSortValue(a, sort.key).localeCompare(fwSortValue(b, sort.key), undefined, { numeric: true });
    return cmp !== 0 ? cmp * sort.dir : 0;
  });
  const sortedManaged = sortList(managed);
  const sortedOthers = sortList(otherRules);

  const addRule = (rule: FirewallRuleAdd) => {
    const risk = lockoutRisk(rule, probe?.mgmt_cidr);
    void run(() => api.addFirewallRule(rule, risk)).then((res) => {
      if (res?.status !== "applied") return;
      setModal(false);
      if (res.confirm) {
        rc.arm(res.confirm);
        return;
      }
      setProbe(res.state);
    });
  };

  const updateRule = (section: string, rule: FirewallRuleAdd) => {
    const risk = lockoutRisk(rule, probe?.mgmt_cidr);
    void run(() => api.updateFirewallRule(section, rule, risk)).then((res) => {
      if (res?.status !== "applied") return;
      setEditing(undefined);
      if (res.confirm) {
        rc.arm(res.confirm);
        return;
      }
      setProbe(res.state);
    });
  };

  const delRule = (section: string) => {
    void run(() => api.deleteFirewallRule(section)).then((res) => {
      if (res) setProbe(res.state);
    });
  };

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <Card
        index={0}
        icon={ShieldAlert}
        iconTone="ok"
        title={t("trafficRules.title")}
        help="firewall"
        action={
          probe?.applicable && (
            <Button size="sm" icon={Plus} onClick={() => setModal(true)}>{t("trafficRules.newRule")}</Button>
          )
        }
      >
        {!probe ? (
          <SkeletonRows rows={3} />
        ) : !probe.applicable ? (
          <Banner tone="warn">{t("trafficRules.notApplicable")}</Banner>
        ) : (
          <>
            <ZoneDiagram zones={probe.zones ?? []} />

            <div className="flex flex-wrap gap-2 mt-3">
              {(probe.zones ?? []).map((z) => (
                <span key={z.name} className="inline-flex items-center gap-1.5 rounded-full bg-surface-2 border border-border/60 px-2.5 py-1 text-caption">
                  <span className="font-semibold">{z.name}</span>
                  <span className="text-muted font-mono">{(z.network ?? []).join(", ") || "-"}</span>
                  <Pill tone={toneFor(z.input)}>{t(TARGET_LABELS[z.input] ?? "trafficRules.allow", { defaultValue: z.input })}</Pill>
                  {z.masq && <Pill tone="warn">NAT</Pill>}
                </span>
              ))}
            </div>

            {phase && (
              <div className="mt-3">
                <ActionBanner phase={phase} detail={detail} onDone={clear} />
              </div>
            )}

            <div className="mt-4">
              <p className="text-eyebrow text-faint mb-2">{t("trafficRules.rulesTitle", { count: managed.length })}</p>
              {managed.length === 0 && otherRules.length === 0 ? (
                <EmptyState
                  small
                  title={t("trafficRules.empty")}
                  action={<Button size="sm" icon={Plus} onClick={() => setModal(true)}>{t("trafficRules.firstRule")}</Button>}
                />
              ) : (
                <>
                  {/* Phones have no room for six headers: same ordering in a
                      compact control above the list. */}
                  {managed.length + otherRules.length > 1 && (
                    <div className="mb-2 flex items-center gap-2 md:hidden">
                      <SegmentedControl
                        size="sm"
                        ariaLabel={t("trafficRules.sortBy")}
                        value={sort.key}
                        onChange={(k) => setSort((s) => ({ key: k as FwSortKey, dir: s.key === k ? s.dir : 1 }))}
                        options={[
                          { value: "name", label: t("trafficRules.colName") },
                          { value: "src", label: t("trafficRules.colSrc") },
                          { value: "dest", label: t("trafficRules.colDest") },
                          { value: "target", label: t("trafficRules.colTarget") },
                        ]}
                      />
                      <button
                        type="button"
                        onClick={() => setSort((s) => ({ ...s, dir: s.dir === 1 ? -1 : 1 }))}
                        aria-label={sort.dir === 1 ? t("trafficRules.sortDesc") : t("trafficRules.sortAsc")}
                        className="text-faint hover:text-text transition-colors duration-[var(--dur-fast)] ring-focus rounded-sm p-1"
                      >
                        {sort.dir === 1 ? <ArrowUp size={16} /> : <ArrowDown size={16} />}
                      </button>
                    </div>
                  )}

                  <div className={`hidden border-b border-border/60 py-1.5 ${FW_GRID}`}>
                    <FwSortHeader col="name" sort={sort} onSort={toggleSort} />
                    <FwSortHeader col="src" sort={sort} onSort={toggleSort} />
                    <FwSortHeader col="dest" sort={sort} onSort={toggleSort} />
                    <FwSortHeader col="proto" sort={sort} onSort={toggleSort} />
                    <FwSortHeader col="target" sort={sort} onSort={toggleSort} />
                    <span className="text-eyebrow uppercase tracking-wide text-faint">{t("trafficRules.colSchedule")}</span>
                    <span className="text-eyebrow uppercase tracking-wide text-faint">{t("trafficRules.colType")}</span>
                    <span className="sr-only">{t("fwd.colActions")}</span>
                  </div>

                  <ul className="divide-y divide-border/50">
                    {sortedManaged.map((r) => (
                      <RuleRow key={r.section} r={r} onDelete={() => setToDelete(r)} onEdit={() => setEditing(r)} busy={busy} />
                    ))}
                    {otherRules.length > 0 && (
                      <li className="pt-3 mt-1">
                        <p className="text-caption text-muted">{t("trafficRules.otherRules")}</p>
                        <ul className="divide-y divide-border/40">
                          {sortedOthers.map((r) => (
                            <RuleRow key={r.section} r={r} onDelete={() => setToDelete(r)} onEdit={() => setEditing(r)} busy={busy} />
                          ))}
                        </ul>
                      </li>
                    )}
                  </ul>
                </>
              )}
            </div>
          </>
        )}
      </Card>

      <NewTrafficRuleModal
        open={modal || !!editing}
        editing={editing}
        mgmtCidr={probe?.mgmt_cidr}
        busy={busy}
        onClose={() => { setModal(false); setEditing(undefined); }}
        onDelete={editing ? () => { setToDelete(editing); setEditing(undefined); } : undefined}
        onConfirm={editing ? (rule) => updateRule(editing.section, rule) : addRule}
      />

      <ConfirmDialog
        open={!!toDelete}
        onClose={() => setToDelete(undefined)}
        onConfirm={() => { const r = toDelete; setToDelete(undefined); if (r) delRule(r.section); }}
        title={t("trafficRules.deleteTitle", { name: toDelete?.name || "" })}
        consequence={t("trafficRules.deleteConsequence")}
        confirmLabel={t("trafficRules.deleteConfirm")}
        busy={busy}
      />
    </div>
  );
}

/* Tres estados, sin ambigüedad: la de NetGrip se edita y se borra; la creada
   fuera se edita y no se borra; la de fábrica no se toca. Y si la regla trae
   opciones que el panel no modela (zonas, MAC, ipset, familia, límite), se
   dice en la propia fila en vez de fingir que la regla es solo lo que se ve. */
function RuleRow({ r, onDelete, onEdit, busy }: {
  r: FWRule;
  onDelete?: () => void;
  onEdit?: () => void;
  busy: boolean;
}) {
  const { t } = useTranslation();
  const srcZone = r.src_ip ? "" : fwZone(r, "src");
  const destZone = r.dest_ip ? "" : fwZone(r, "dest");
  // Las zonas se pintan en Origen/Destino: si no, una regla limitada a lan
  // aparecería como "Origen: cualquiera", que es mentira.
  const srcAddr = r.src_ip || (srcZone ? `${t("trafficRules.zone")} ${srcZone}` : "");
  const src = srcAddr ? `${srcAddr}${r.src_port ? `:${r.src_port}` : ""}` : "";
  const destAddr = r.dest_ip || (destZone ? `${t("trafficRules.zone")} ${destZone}` : "");
  const dest = destAddr
    ? `${destAddr}${r.dest_port ? `:${r.dest_port}` : ""}`
    : r.dest_port ? `*:${r.dest_port}` : "";
  const hidden = (r.extra_options ?? []).filter(
    (o) => !(o.name === "src" && !r.src_ip) && !(o.name === "dest" && !r.dest_ip));
  const hiddenHint = hidden.map((o) => `${o.name}${o.value ? `=${o.value}` : ""}`).join(", ");
  const schedule = useMemo(() => {
    const parts: string[] = [];
    if (r.start_time || r.stop_time) parts.push(`${r.start_time || "00:00"}-${r.stop_time || "23:59"}`);
    if (r.weekdays) parts.push(r.weekdays);
    return parts.join(" · ");
  }, [r.start_time, r.stop_time, r.weekdays]);

  return (
    <li className={`flex items-center gap-2.5 py-2.5 flex-wrap animate-fade-up ${FW_GRID}`}>
      <span className="text-body font-medium min-w-0 truncate flex-1 md:col-start-1 md:row-start-1">
        {r.name || r.section}
      </span>
      {/* En escritorio la cabecera ya dice ORIGEN y DESTINO: el prefijo solo
          se pinta en movil, donde no hay cabeceras y hay que etiquetar. */}
      <Pill tone="muted" className="md:col-start-2 md:row-start-1">
        <span className="md:hidden">{t("trafficRules.from")} </span>{src || t("trafficRules.any")}
      </Pill>
      <Pill tone="muted" className="md:col-start-3 md:row-start-1">
        <span className="md:hidden">{t("trafficRules.to")} </span>{dest || t("trafficRules.any")}
      </Pill>
      {r.proto && (
        <span className="font-mono text-caption text-muted uppercase md:col-start-4 md:row-start-1">{r.proto}</span>
      )}
      <Pill tone={toneFor(r.target)} className="md:col-start-5 md:row-start-1">
        {t(TARGET_LABELS[r.target] ?? "trafficRules.allow", { defaultValue: r.target })}
      </Pill>
      {schedule && (
        <span
          title={schedule}
          className="inline-flex items-center gap-1 text-caption text-muted md:col-start-6 md:row-start-1"
        >
          <Clock size={12} aria-hidden="true" />{schedule}
        </span>
      )}
      {/* Tipo: su propia columna, alineada a la izquierda con las demas filas.
          Antes compartia celda con las acciones y cada pildora caia donde
          cabia. */}
      <span className="flex flex-wrap items-center gap-1 md:col-start-7 md:row-start-1">
        {!r.enabled && <Pill tone="muted">{t("trafficRules.disabled")}</Pill>}
        {/* Sin zonas (#1698, #1717): fw4 solo la aplica al trafico del
            propio router. Bloqueo o permiso, se arregla al guardarla desde
            el editor: bloqueo a trafico reenviado, permiso a trafico de la
            LAN. */}
        {r.unzoned && (
          <span title={t("trafficRules.unzonedHint")}>
            <Pill tone="warn">{t("trafficRules.unzoned")}</Pill>
          </span>
        )}
        {!r.managed && (r.stock ? (
          <span title={t("trafficRules.factoryHint")}><Pill tone="muted">{t("trafficRules.factory")}</Pill></span>
        ) : !r.editable ? (
          <span title={t("trafficRules.readOnlyHint")}><Pill tone="muted">{t("trafficRules.readOnly")}</Pill></span>
        ) : (
          <span title={t("trafficRules.externalHint")}><Pill tone="muted">{t("trafficRules.external")}</Pill></span>
        ))}
        {/* Solo en las que se pueden editar: en una de fabrica el aviso no
            aporta nada, ya dice la pildora que es solo lectura. */}
        {r.editable && hidden.length > 0 && (
          <span title={t("trafficRules.extraHint", { options: hiddenHint })}>
            <Pill tone="warn">{t("trafficRules.extraOptions")}</Pill>
          </span>
        )}
      </span>
      {/* Acciones: dos huecos fijos, para que el lapiz y la papelera caigan
          siempre en el mismo sitio aunque falte uno de los dos. */}
      <span className="flex items-center gap-1 md:col-start-8 md:row-start-1 md:justify-start">
        {r.editable && onEdit ? (
          <button
            type="button"
            onClick={onEdit}
            disabled={busy}
            aria-label={`${t("trafficRules.edit")} ${r.name}`}
            className="text-faint hover:text-accent transition-colors duration-[var(--dur-fast)] ring-focus rounded-sm p-1"
          >
            <Pencil size={16} />
          </button>
        ) : (
          <span className="h-6 w-6" aria-hidden="true" />
        )}
        {!r.stock && onDelete ? (
          <button
            type="button"
            onClick={onDelete}
            disabled={busy}
            aria-label={`${t("trafficRules.deleteConfirm")} ${r.name}`}
            className="text-faint hover:text-danger transition-colors duration-[var(--dur-fast)] ring-focus rounded-sm p-1"
          >
            <Trash2 size={16} />
          </button>
        ) : (
          <span className="h-6 w-6" aria-hidden="true" />
        )}
      </span>
    </li>
  );
}

/* ── Modal "Nueva regla" ────────────────────────────────────────────── */

const DAYS = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];

function NewTrafficRuleModal({ open, editing, mgmtCidr, busy, onClose, onDelete, onConfirm }: {
  open: boolean;
  /** Regla que se está editando; sin ella el modal crea una nueva. */
  editing?: FWRule;
  mgmtCidr?: string;
  busy: boolean;
  onClose: () => void;
  /** Presente al editar: borra la regla con confirmación. */
  onDelete?: () => void;
  onConfirm: (rule: FirewallRuleAdd) => void;
}) {
  const { t } = useTranslation();
  const [name, setName] = useState("");
  const [target, setTarget] = useState("ACCEPT");
  const [srcMode, setSrcMode] = useState<"any" | "ip">("any");
  const [srcIp, setSrcIp] = useState("");
  const [srcPort, setSrcPort] = useState("");
  const [destIp, setDestIp] = useState("");
  const [destPort, setDestPort] = useState("");
  const [proto, setProto] = useState("");
  const [startTime, setStartTime] = useState("");
  const [stopTime, setStopTime] = useState("");
  const [days, setDays] = useState<Set<string>>(new Set());
  const [utc, setUtc] = useState(false);

  // Cada apertura parte de cero o de la regla que se edita: el modal vive
  // montado y conservaba lo de la vez anterior.
  useEffect(() => {
    if (!open) return;
    if (editing) {
      setName(editing.name);
      setTarget(editing.target);
      setSrcMode(editing.src_ip ? "ip" : "any");
      setSrcIp(editing.src_ip ?? "");
      setSrcPort(editing.src_port ?? "");
      setDestIp(editing.dest_ip ?? "");
      setDestPort(editing.dest_port ?? "");
      setProto(editing.proto ?? "");
      setStartTime(editing.start_time ?? "");
      setStopTime(editing.stop_time ?? "");
      setDays(new Set((editing.weekdays ?? "").split(" ").filter(Boolean)));
      setUtc(!!editing.utc_time);
      return;
    }
    setName(""); setTarget("ACCEPT"); setSrcMode("any"); setSrcIp(""); setSrcPort("");
    setDestIp(""); setDestPort(""); setProto(""); setStartTime(""); setStopTime("");
    setDays(new Set()); setUtc(false);
  }, [open, editing]);

  const rule: FirewallRuleAdd = {
    name,
    proto,
    src_ip: srcMode === "any" ? "" : srcIp.trim(),
    src_port: srcPort.trim(),
    dest_ip: destIp.trim(),
    dest_port: destPort.trim(),
    target,
    start_time: startTime.trim(),
    stop_time: stopTime.trim(),
    weekdays: [...days].join(" "),
    utc_time: utc,
  };

  const risk = lockoutRisk(rule, mgmtCidr);
  const ipv4Only = isIPv4Address(rule.src_ip ?? "") || isIPv4Address(rule.dest_ip ?? "");
  const extras = editing?.extra_options ?? [];
  // Los avisos de zonas salen de la accion elegida en el formulario, no de
  // la guardada: es la que decide que se escribe (#1698, #1717). Una regla
  // del panel guardada sin zonas las gana al guardar: * y * si bloquea, LAN
  // en ambos lados si permite. Las de permitir del panel solo valen para
  // trafico reenviado entre dispositivos de la LAN, nunca desde Internet.
  const zoned = extras.some((o) => o.name === "src" || o.name === "dest");
  const allowLANOnly = target === "ACCEPT" && (!editing || (editing.managed && !zoned));
  const gainsZones = !!editing?.unzoned;
  const extrasHint = extras.map((o) => `${o.name}${o.value ? `=${o.value}` : ""}`).join(", ");

  const validName = name.trim() !== "";
  const validSrc = srcMode === "any" || srcIp.trim() !== "";
  const portOk = (p: string) => !p || /^(\d{1,5})(-\d{1,5})?$/.test(p);
  const valid = validName && validSrc && portOk(srcPort) && portOk(destPort);

  const toggleDay = (d: string) => {
    setDays((prev) => {
      const next = new Set(prev);
      if (next.has(d)) next.delete(d); else next.add(d);
      return next;
    });
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={editing ? t("trafficRules.editTitle") : t("trafficRules.modalTitle")}
      wide
      footer={
        <>
          {editing && onDelete && (
            <Button variant="dangerGhost" icon={Trash2} className="mr-auto" onClick={onDelete} disabled={busy}>
              {t("trafficRules.deleteConfirm")}
            </Button>
          )}
          <Button variant="ghost" onClick={onClose}>{t("common.cancel")}</Button>
          <Button onClick={() => onConfirm(rule)} disabled={!valid} loading={busy}>
            {t("trafficRules.save")}
          </Button>
        </>
      }
    >
      {gainsZones && (
        <Banner tone="warn" className="mb-4">{t("trafficRules.unzonedWarning")}</Banner>
      )}
      {allowLANOnly && (
        <Banner tone="info" className="mb-4">{t("trafficRules.allowLanOnlyWarning")}</Banner>
      )}
      {extras.length > 0 && (
        <Banner tone="warn" className="mb-4">{t("trafficRules.unmodeledWarning", { options: extrasHint })}</Banner>
      )}
      {risk && (
        <Banner tone="warn" className="mb-4">{t("trafficRules.lockoutWarning")}</Banner>
      )}
      {ipv4Only && (
        <Banner tone="info" className="mb-4">
          <span data-testid="ipv4-only-note">{t("trafficRules.ipv4OnlyWarning")}</span>
        </Banner>
      )}

      <Field label={t("trafficRules.description")}
        inputProps={{ value: name, onChange: (e) => setName(e.target.value), maxLength: 60, placeholder: t("trafficRules.descriptionPlaceholder") }} />

      <div className="mt-4">
        <p className="text-caption font-medium text-muted mb-1.5">{t("trafficRules.action")}</p>
        <SegmentedControl
          size="sm"
          ariaLabel={t("trafficRules.action")}
          value={target}
          onChange={setTarget}
          options={[
            { value: "ACCEPT", label: t("trafficRules.allow") },
            { value: "DROP", label: t("trafficRules.deny") },
            { value: "REJECT", label: t("trafficRules.reject") },
          ]}
        />
      </div>

      <div className="mt-4">
        <p className="text-caption font-medium text-muted mb-1.5">{t("trafficRules.from")}</p>
        <SegmentedControl
          size="sm"
          ariaLabel={t("trafficRules.from")}
          value={srcMode}
          onChange={setSrcMode}
          options={[
            { value: "any", label: t("trafficRules.any") },
            { value: "ip", label: "IP/CIDR" },
          ]}
        />
        {srcMode === "ip" && (
          <div className="mt-2">
            <Field mono label={t("trafficRules.srcIp")}
              inputProps={{ value: srcIp, onChange: (e) => setSrcIp(e.target.value), placeholder: "192.168.1.0/24" }} />
          </div>
        )}
      </div>

      <div className="mt-4 grid grid-cols-2 gap-3">
        <Field mono label={t("trafficRules.destIp")} hint={t("trafficRules.destIpHint")}
          inputProps={{ value: destIp, onChange: (e) => setDestIp(e.target.value), placeholder: "10.0.0.9" }} />
        <Field mono label={t("trafficRules.destPort")} hint={t("trafficRules.destPortHint")}
          error={destPort && !portOk(destPort) ? t("trafficRules.invalidPort") : undefined}
          inputProps={{ value: destPort, onChange: (e) => setDestPort(e.target.value), placeholder: "80-443", inputMode: "numeric" }} />
      </div>

      {/* Puerto origen: el update lo escribe y puede vaciarlo, así que si el
          formulario no lo pinta, editar una regla ajena con puerto origen lo
          borraría sin avisar. */}
      <div className="mt-4">
        <Field mono label={t("trafficRules.srcPort")} hint={t("trafficRules.srcPortHint")}
          error={srcPort && !portOk(srcPort) ? t("trafficRules.invalidPort") : undefined}
          inputProps={{ value: srcPort, onChange: (e) => setSrcPort(e.target.value), placeholder: "1024-65535", inputMode: "numeric" }} />
      </div>

      <div className="mt-4">
        <p className="text-caption font-medium text-muted mb-1.5">{t("trafficRules.proto")}</p>
        <SegmentedControl
          size="sm"
          ariaLabel={t("trafficRules.proto")}
          value={proto}
          onChange={setProto}
          options={[
            { value: "", label: t("trafficRules.any") },
            { value: "tcp", label: "TCP" },
            { value: "udp", label: "UDP" },
          ]}
        />
      </div>

      <div className="mt-4">
        <p className="text-caption font-medium text-muted mb-1.5">{t("trafficRules.schedule")}</p>
        <div className="grid grid-cols-2 gap-3">
          <Field mono label={t("trafficRules.startTime")}
            inputProps={{ value: startTime, onChange: (e) => setStartTime(e.target.value), placeholder: "22:00" }} />
          <Field mono label={t("trafficRules.stopTime")}
            inputProps={{ value: stopTime, onChange: (e) => setStopTime(e.target.value), placeholder: "07:00" }} />
        </div>
        <div className="flex flex-wrap gap-1.5 mt-3">
          {DAYS.map((d) => (
            <button
              key={d}
              type="button"
              onClick={() => toggleDay(d)}
              aria-pressed={days.has(d)}
              className={`h-8 px-2 rounded-md text-caption font-medium ring-focus transition-colors duration-[var(--dur-fast)]
                ${days.has(d) ? "bg-accent-soft text-accent border border-accent" : "bg-surface-2 text-muted border border-border hover:text-text"}`}
            >
              {d}
            </button>
          ))}
        </div>
        <label className="flex items-center gap-2 mt-3 text-caption text-muted cursor-pointer">
          <input type="checkbox" checked={utc} onChange={(e) => setUtc(e.target.checked)} className="accent-[var(--color-accent)]" />
          {t("trafficRules.utc")}
        </label>
      </div>
    </Modal>
  );
}
