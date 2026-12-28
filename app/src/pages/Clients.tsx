import { startTransition, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { ArrowDown, ArrowUp, ArrowUpDown, Ban, MoreVertical, Pencil, Pin, Search, Wifi, Cable, Eye, Clock, Pause, Play, Gauge, LogOut, Zap } from "lucide-react";
import { api } from "../api";
import { useMediaQuery } from "../hooks/useMediaQuery";
import { usePolling } from "../hooks/usePolling";
import type { Client, ClientLimitsProbe, DeviceType, ParentalProbe, ParentalRule, Quota, QuotaProbe, QuotaUsage } from "../types";
import { Banner, Button, Card, ConfirmDialog, EmptyState, Field, HelpTip, Input, Modal, Pill, SegmentedControl, SkeletonRows, Toggle, useToast } from "../components/ui";
import { DEVICE_TYPES, DEVICE_TYPE_KEYS, deviceTypeIcon } from "../components/clients/catalog";
import { RestrictionsSection } from "../components/clients/RestrictionsSection";
import { clientMatchesQuery } from "../lib/clientSearch";
import { matchesFilter, matchesFilters, paginate, PAGE_SIZE, type ClientFilter } from "../lib/clientFilter";
import { IlluDevices } from "../components/ui/illustrations";
import { fmtBytes, fmtRate, signalColor } from "../lib/format";
import { compareIP, hasIP } from "../lib/ipSort";
import { reservationChanged } from "../lib/clientEdit";
import { parseLimitField } from "../lib/clientLimit";
import { showLoadError } from "../lib/loadError";
import type { TFunction } from "i18next";

/** Chip of the quick filters. Counts are totals, so the numbers do not
 *  move while the search box narrows the table. */
function FilterChip({ active, label, count, onClick }: {
  active: boolean;
  label: string;
  count: number;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={`inline-flex shrink-0 items-center gap-1.5 rounded-full border px-3 py-1 text-small ring-focus
        transition-colors duration-[var(--dur-fast)]
        ${active
          ? "border-accent bg-accent text-white"
          : "border-border bg-surface text-muted hover:text-text hover:bg-surface-2"}`}
    >
      <span>{label}</span>
      <span className="tabular-nums opacity-80">{count}</span>
    </button>
  );
}

function fmtDateTime(ts: number): string {
  const d = new Date(ts * 1000);
  return d.toLocaleString(undefined, { year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" });
}

/** "42 min", "2 h 5 min", "3 d": duración humanizada corta para la columna de lease. */
function fmtDurationShort(mins: number): string {
  if (mins < 60) return `${mins} min`;
  if (mins < 48 * 60) return `${Math.floor(mins / 60)} h ${mins % 60} min`;
  return `${Math.floor(mins / (24 * 60))} d`;
}

/** Texto + tooltip de la celda Lease (#196): tiempo restante y caducidad completa. */
function leaseCell(c: Client, t: TFunction): { text: string; title?: string } {
  if (!c.lease_expiry) return { text: "—", title: t("clients.noLease") };
  const title = t("clients.leaseExpiry") + ": " + fmtDateTime(c.lease_expiry) +
    (c.lease_source ? " · " + t(`clients.leaseSource_${c.lease_source}`) : "");
  const mins = Math.floor((c.lease_expiry - Date.now() / 1000) / 60);
  if (mins <= 0) return { text: t("clients.leaseExpired"), title };
  return { text: fmtDurationShort(mins), title };
}

/** Casilla compacta del detalle: etiqueta arriba y valor debajo, en una de
 *  las columnas de la fila de estado (#1004). */
function DetailTile({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="rounded-md border border-border/60 px-3 py-2 min-w-0">
      <p className="text-caption text-muted truncate">{label}</p>
      <div className="mt-1 text-small font-medium">{children}</div>
    </div>
  );
}

/** Par de flechas ↓/↑ con tasa y color. */
function RatePair({ down, up, downColor = "var(--color-ok)", upColor = "var(--color-text)" }: { down: number; up: number; downColor?: string; upColor?: string }) {
  return (
    <span className="inline-flex flex-col items-end text-small" style={{ fontVariantNumeric: "tabular-nums" }}>
      <span className="inline-flex items-center gap-1"><ArrowDown size={13} style={{ color: downColor }} aria-hidden="true" />{fmtRate(down)}</span>
      <span className="inline-flex items-center gap-1"><ArrowUp size={13} style={{ color: upColor }} aria-hidden="true" />{fmtRate(up)}</span>
    </span>
  );
}

type SortKey = "name" | "traffic" | "ip" | "type" | "lease";
type SortDir = "asc" | "desc";

function SignalBars({ signal, title }: { signal?: number; title?: string }) {
  const level = signal === undefined ? 0 : signal >= -55 ? 4 : signal >= -65 ? 3 : signal >= -75 ? 2 : 1;
  const tone = signalColor(signal);
  return (
    <span className="inline-flex items-end gap-[2px]" role="img"
      title={title}
      aria-label={signal !== undefined ? `${signal} dBm` : "—"}>
      {[1, 2, 3, 4].map((i) => (
        <span key={i} className="w-[3px] rounded-full"
          style={{ height: 3 + i * 2.5, background: i <= level ? tone : "var(--color-border-strong)" }} />
      ))}
    </span>
  );
}

const BAND_KEYS: Record<string, string> = { "2g": "clients.band2g", "5g": "clients.band5g", "6g": "clients.band6g" };

const QUOTA_GB = 1024 * 1024 * 1024;
const QUOTA_MB = 1024 * 1024;

/** Pill de bloqueo (#160): total (todas las bandas) vs parcial (p. ej. solo 5 GHz). */
function BlockedPill({ c }: { c: Client }) {
  const { t } = useTranslation();
  if (c.blocked) return <Pill tone="danger">{t("clients.blocked")}</Pill>;
  if (c.blocked_on?.length) {
    const bands = c.blocked_on.map((b) => t(BAND_KEYS[b] ?? b)).join(" + ");
    return <Pill tone="warn">{t("clients.blockedOn", { bands })}</Pill>;
  }
  return null;
}

/** Pill de horario parental (#304): "bloqueado ahora" o "bloquea a las HH:MM".
 *  Distinto del pill de bloqueo manual (tone danger). */
function ParentalPill({ c }: { c: Client }) {
  const { t } = useTranslation();
  if (c.parental_blocked) return <Pill tone="accent">{t("clients.parentalBlockedNow")}</Pill>;
  if (c.parental_next) return <Pill tone="muted">{t("clients.parentalNext", { time: c.parental_next })}</Pill>;
  return null;
}

/** Pill de cuota de datos (#308): throttled, excedida o restante del periodo. */
function QuotaPill({ c }: { c: Client }) {
  const { t } = useTranslation();
  if (!c.quota_limit) return null;
  if (c.quota_throttled) return <Pill tone="danger">{t("clients.quotaThrottled")}</Pill>;
  if (c.quota_exceeded) return <Pill tone="warn">{t("clients.quotaExceeded")}</Pill>;
  return <Pill tone="muted">{t("clients.quotaRemaining", { amount: fmtBytes(c.quota_remaining ?? 0) })}</Pill>;
}

/** A wireless client of another node is reached through the wire, but it is
 *  not wired (#1243): the chip says the band it is on, not "Cable". */
function viaBandLabel(c: Client): string | undefined {
  if (c.via !== "wireless-ap") return undefined;
  if (c.via_band === "5g") return "5G";
  if (c.via_band === "2g") return "2.4G";
  if (c.via_band === "6g") return "6G";
  return "WiFi";
}

function connectionKey(c: Client): string {
  const via = viaBandLabel(c);
  if (via) return via;
  if (c.type === "wifi5") return "5G";
  if (c.type === "wifi6") return "6G";
  return c.type === "wifi24" ? "2.4G" : "Cable";
}

/** Etiqueta + icono de conexión (2.4G / 5G / cable). */
function ConnectionChip({ c }: { c: Client }) {
  const { t } = useTranslation();
  const key = connectionKey(c);
  const via = viaBandLabel(c);
  const wireless = c.type !== "cable" || !!via;
  const label = via
    ? t("clients.viaWifi", { band: key === "WiFi" ? "" : key }).trim()
    : c.type === "wifi5" ? t("overview.band5")
      : c.type === "wifi6" ? t("clients.band6g")
        : c.type === "wifi24" ? t("overview.band24")
          : t("overview.cable");
  const Icon = wireless ? Wifi : Cable;
  const tone = wireless ? (c.type === "wifi5" || c.type === "wifi6" || c.via_band === "5g" || c.via_band === "6g" ? "accent" : "ok") : "muted";
  return (
    <span className="inline-flex items-center gap-1.5">
      <Icon size={14} className="text-muted shrink-0" aria-hidden="true" />
      <Pill tone={tone as "muted" | "accent" | "ok"}>{key}</Pill>
      <span className="sr-only">{label}</span>
    </span>
  );
}

/** Clientes (clients.md): inventario de dispositivos conectados, con asignación
 *  de nombre y tipo de dispositivo, reserva de IP y bloqueo. */
export function ClientsPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [clients, setClients] = useState<Client[]>();
  const [bands, setBands] = useState<string[]>([]);
  const [rates, setRates] = useState<Record<string, { rx: number; tx: number }>>({});
  const [error, setError] = useState(false);
  const [query, setQuery] = useState("");
  const [filters, setFilters] = useState<ClientFilter[]>([]);
  const toggleFilter = (f: ClientFilter) =>
    setFilters((on) => (on.includes(f) ? on.filter((x) => x !== f) : [...on, f]));
  // IP ascending is the default view (#1002): it is the order used to find a
  // device, and the name of a client that has no reservation is its MAC.
  const [sort, setSort] = useState<{ key: SortKey; dir: SortDir }>({ key: "ip", dir: "asc" });
  const [busyMac, setBusyMac] = useState<string>();
  const [menuMac, setMenuMac] = useState<string>();
  const [editTarget, setEditTarget] = useState<Client>();
  const [detailTarget, setDetailTarget] = useState<Client>();
  const [blockTarget, setBlockTarget] = useState<Client>();
  const [actionError, setActionError] = useState<string>();
  const [limits, setLimits] = useState<ClientLimitsProbe>();
  const [parental, setParental] = useState<ParentalProbe>();
  const [quota, setQuota] = useState<QuotaProbe>();
  // One list for the current viewport instead of both: below md the table
  // was built, committed and diffed for nothing, and it was more than half
  // of the page's nodes on a phone (#815).
  const desktop = useMediaQuery("(min-width: 768px)");

  const lastSnap = useRef<Record<string, { rx: number; tx: number; ts: number }>>({});

  const loadQos = useCallback(async () => {
    try {
      setLimits(await api.clientLimits());
    } catch {
      // non-fatal
    }
  }, []);

  const loadParental = useCallback(async () => {
    try {
      setParental(await api.parental());
    } catch {
      // non-fatal
    }
  }, []);

  const loadQuota = useCallback(async () => {
    try {
      setQuota(await api.quotas());
    } catch {
      // non-fatal
    }
  }, []);

  const load = useCallback(async () => {
    try {
      const c = await api.clients();
      // Clear the error once data arrives, not before asking: clearing it at
      // the start made the card alternate between the error and the skeleton
      // on every poll while the backend was down (#1678).
      setError(false);
      const now = Date.now();
      const newRates: Record<string, { rx: number; tx: number }> = {};
      for (const cl of c.clients) {
        const prev = lastSnap.current[cl.mac];
        if (prev && now > prev.ts) {
          const dt = (now - prev.ts) / 1000;
          newRates[cl.mac] = {
            rx: Math.max(0, (cl.rx_bytes - prev.rx) / dt),
            tx: Math.max(0, (cl.tx_bytes - prev.tx) / dt),
          };
        }
        lastSnap.current[cl.mac] = { rx: cl.rx_bytes, tx: cl.tx_bytes, ts: now };
      }
      // The poll re-renders the whole list. Marking it as a transition lets
      // React interrupt that work while the finger is scrolling, so the
      // numbers land a frame later instead of freezing the page every 5 s
      // (#815, measured: 3 dropped frames per scroll on a throttled phone).
      startTransition(() => {
        setBands(c.bands ?? []);
        setRates((r) => ({ ...r, ...newRates }));
        setClients(c.clients);
      });
    } catch {
      setError(true);
    }
  }, []);

  // Polls stop while the tab is hidden and resume on the way back (#815).
  useEffect(() => { void loadQos(); void loadParental(); }, [loadQos, loadParental]);
  usePolling(load, 5000);
  usePolling(loadQuota, 30000);

  useEffect(() => {
    if (detailTarget) { void loadQos(); void loadQuota(); }
  }, [detailTarget, loadQos, loadQuota]);

  const counts = useMemo(() => {
    const out = { all: 0, wifi: 0, cable: 0, rules: 0, blocked: 0 };
    for (const c of clients ?? []) {
      out.all += 1;
      if (c.type === "cable" && c.via !== "wireless-ap") out.cable += 1;
      else out.wifi += 1;
      if (matchesFilter(c, "rules")) out.rules += 1;
      if (matchesFilter(c, "blocked")) out.blocked += 1;
    }
    return out;
  }, [clients]);

  // One chip per network besides the main LAN, like the pill on the row. A
  // picked one stays while empty, so it can still be switched off.
  const networks = [...new Set([
    ...(clients ?? []).map((c) => c.network ?? ""),
    ...filters.filter((f) => f.startsWith("net:")).map((f) => f.slice(4)),
  ])].filter((n) => n && n !== "lan").sort();

  const filtering = filters.length > 0 || query.trim() !== "";

  const filtered = useMemo(() => {
    if (!clients) return undefined;
    const byFilter = clients.filter((c) => matchesFilters(c, filters));
    if (!query.trim()) return byFilter;
    return byFilter.filter((c) => clientMatchesQuery(c, query,
      c.device_type ? t(DEVICE_TYPES[c.device_type as DeviceType]?.labelKey ?? "clients.type.other") : undefined));
  }, [clients, query, filters, t]);

  const sorted = useMemo(() => {
    if (!filtered) return undefined;
    const { key, dir } = sort;
    const mult = dir === "asc" ? 1 : -1;
    return [...filtered].sort((a, b) => {
      switch (key) {
        case "name": return a.name.localeCompare(b.name) * mult;
        case "traffic": return ((a.rx_bytes + a.tx_bytes) - (b.rx_bytes + b.tx_bytes)) * mult;
        case "ip": {
          // Sin dirección, al final en los dos sentidos (#820).
          if (!hasIP(a.ip) || !hasIP(b.ip)) return compareIP(a.ip, b.ip);
          return compareIP(a.ip, b.ip) * mult;
        }
        case "type": return connectionKey(a).localeCompare(connectionKey(b)) * mult;
        case "lease": {
          const av = a.lease_expiry ?? Number.MAX_SAFE_INTEGER;
          const bv = b.lease_expiry ?? Number.MAX_SAFE_INTEGER;
          return (av - bv) * mult;
        }
      }
    });
  }, [filtered, sort]);

  // Back to the first page whenever what is listed, or its order, changes.
  const view = JSON.stringify([query, filters, sort]);
  const [paging, setPaging] = useState({ view, page: 0 });
  const paged = paginate(sorted ?? [], paging.view === view ? paging.page : 0,
    desktop ? PAGE_SIZE.desktop : PAGE_SIZE.phone);
  const goTo = (page: number) => setPaging({ view, page });

  const toggleSort = (key: SortKey) => setSort((s) => s.key === key ? { key, dir: s.dir === "asc" ? "desc" : "asc" } : { key, dir: "asc" });

  const pin = async (c: Client) => {
    setBusyMac(c.mac); setActionError(undefined);
    try {
      await api.reserveClient(c.mac, c.ip ?? "", !c.reserved);
      await load();
    } catch (e) {
      setActionError(e instanceof Error ? e.message : t("clients.failed"));
    } finally {
      setBusyMac(undefined);
    }
  };

  const block = async (c: Client, blocked: boolean, band?: string) => {
    setBusyMac(c.mac); setActionError(undefined);
    try {
      await api.blockClient(c.mac, c.type, blocked, band);
      await load();
    } catch (e) {
      setActionError(e instanceof Error ? e.message : t("clients.failed"));
    } finally {
      setBusyMac(undefined);
      setBlockTarget(undefined);
    }
  };

  const kick = async (c: Client) => {
    setBusyMac(c.mac); setActionError(undefined);
    try {
      await api.kickClient(c.mac, c.iface);
      push({ tone: "ok", text: t("clients.kickSent", { name: c.name || c.mac }) });
      await load();
    } catch (e) {
      setActionError(e instanceof Error ? e.message : t("clients.kickFailed", { name: c.name || c.mac }));
    } finally {
      setBusyMac(undefined);
    }
  };

  const wake = async (c: Client) => {
    setBusyMac(c.mac); setActionError(undefined);
    try {
      await api.wakeOnLan(c.mac);
      push({ tone: "ok", text: t("clients.wakeSent", { name: c.name || c.mac }) });
    } catch (e) {
      setActionError(e instanceof Error ? e.message : t("clients.wakeFailed", { name: c.name || c.mac }));
    } finally {
      setBusyMac(undefined);
    }
  };

  const saveEdit = async (mac: string, name: string, deviceType: string, reserved: boolean, ip: string) => {
    setBusyMac(mac); setActionError(undefined);
    try {
      if (name !== "" || deviceType !== editTarget?.device_type) {
        await api.setClientMeta(mac, name, deviceType);
      }
      if (editTarget?.reservable && reservationChanged(editTarget, reserved, ip)) {
        await api.reserveClient(mac, ip, reserved);
      }
      setEditTarget(undefined);
      await load();
    } catch (e) {
      setActionError(e instanceof Error ? e.message : t("clients.failed"));
    } finally {
      setBusyMac(undefined);
    }
  };

  // Only the type: what the form holds about the reservation is not saved
  // yet and stays that way (#1805).
  const removeType = async (mac: string) => {
    setBusyMac(mac); setActionError(undefined);
    try {
      await api.setClientMeta(mac, "", "");
      setEditTarget(undefined);
      await load();
    } catch (e) {
      setActionError(e instanceof Error ? e.message : t("clients.failed"));
    } finally {
      setBusyMac(undefined);
    }
  };

  const row = (c: Client) => {
    const DevIcon = deviceTypeIcon(c.device_type, c.name);
    return (
      <>
        <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-teal-soft text-teal" aria-hidden="true">
          <DevIcon size={16} />
        </span>
        <span className="min-w-0 flex-1">
          {/* The name and its pencil wrap as one: pills that do not fit go to
              the next line instead of squeezing the name out (#1812). */}
          <span className="flex flex-wrap items-center gap-x-1.5 gap-y-1">
            <span className="flex min-w-0 max-w-full items-center gap-1.5">
              <button type="button" onClick={() => setDetailTarget(c)}
                title={t("clients.details")} aria-label={`${t("clients.details")}: ${c.name || c.mac}`}
                className="min-w-0 truncate text-body font-medium text-left ring-focus rounded-sm hover:text-accent transition-colors">
                {c.name || <span className="font-mono pii text-small">{c.mac}</span>}
              </button>
              {/* Pencil next to the device: the table only had it inside the
                  row menu, and the card view had no way to rename at all. */}
              <button type="button" onClick={() => setEditTarget(c)}
                title={t("clients.edit")} aria-label={`${t("clients.edit")}: ${c.name || c.mac}`}
                className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-sm text-muted ring-focus transition-colors hover:bg-surface-2 hover:text-text">
                <Pencil size={13} aria-hidden="true" />
              </button>
            </span>
            {c.self && <Pill tone="accent">{t("overview.thisDevice")}</Pill>}
            {/* The main LAN is the norm; only the others are worth a pill. */}
            {c.network && c.network !== "lan" && <Pill tone="accent">{c.network}</Pill>}
            <BlockedPill c={c} />
            <ParentalPill c={c} />
            <QuotaPill c={c} />
            {c.reserved && <Pill tone="muted">{t("overview.fixed")}</Pill>}
          </span>
          {/* The MAC stays visible once a device has a name or a type (#1463):
              it is what gets copied into a reservation, a log search or
              another panel. Without a name it is already the title above. */}
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted">
            {c.device_type && (
              <span className="shrink-0">{t(DEVICE_TYPES[c.device_type as DeviceType]?.labelKey ?? "clients.type.other")}</span>
            )}
            {c.device_type && c.name && <span aria-hidden="true">·</span>}
            {c.name && <span className="truncate font-mono pii">{c.mac}</span>}
          </span>
        </span>
      </>
    );
  };

  const actions = (c: Client) => (
    <span className="flex items-center gap-1 shrink-0">
      <span className="relative">
        <button type="button" disabled={busyMac === c.mac} onClick={() => setMenuMac(menuMac === c.mac ? undefined : c.mac)}
          title={t("clients.more")} aria-label={t("clients.more")}
          className="inline-flex h-8 w-8 items-center justify-center rounded-sm ring-focus transition-colors text-muted hover:text-text hover:bg-surface-2">
          <MoreVertical size={16} />
        </button>
        {menuMac === c.mac && (
          <>
            <div className="fixed inset-0 z-10" onClick={() => setMenuMac(undefined)} aria-hidden="true" />
            <div className="absolute z-20 right-0 mt-1 w-52 overflow-hidden rounded-md border border-border bg-surface p-1 shadow-elevated">
              <button type="button" onClick={() => { setMenuMac(undefined); setDetailTarget(c); }}
                className="flex w-full items-center gap-2 rounded-sm px-2.5 py-1.5 text-small ring-focus hover:bg-surface-2 transition-colors">
                <Eye size={14} className="text-muted" aria-hidden="true" />{t("clients.details")}
              </button>
              <button type="button" onClick={() => { setMenuMac(undefined); setEditTarget(c); }}
                className="flex w-full items-center gap-2 rounded-sm px-2.5 py-1.5 text-small ring-focus hover:bg-surface-2 transition-colors">
                <Pencil size={14} className="text-muted" aria-hidden="true" />{t("clients.edit")}
              </button>
              {(c.type !== "cable" || c.blockable) && <div className="my-1 h-px bg-border/60" />}
              {/* Kick: drop the station now. Only Wi-Fi has a hostapd to
                  deauth; wired clients are disconnected by unplugging. */}
              {c.type !== "cable" && (
                <button type="button" disabled={busyMac === c.mac}
                  onClick={() => { setMenuMac(undefined); void kick(c); }}
                  className="flex w-full items-center gap-2 rounded-sm px-2.5 py-1.5 text-small ring-focus hover:bg-surface-2 transition-colors disabled:opacity-40">
                  <LogOut size={14} className="text-muted" aria-hidden="true" />{t("clients.kick")}
                </button>
              )}
              {/* Wake-on-LAN works for any device with WoL enabled, wired or
                  not, so it is offered regardless of the connection type. */}
              <button type="button" disabled={busyMac === c.mac}
                onClick={() => { setMenuMac(undefined); void wake(c); }}
                className="flex w-full items-center gap-2 rounded-sm px-2.5 py-1.5 text-small ring-focus hover:bg-surface-2 transition-colors disabled:opacity-40">
                <Zap size={14} className="text-muted" aria-hidden="true" />{t("clients.wake")}
              </button>
              {c.blockable && !c.self && (
                <button type="button" disabled={busyMac === c.mac}
                  onClick={() => {
                    setMenuMac(undefined);
                    if (c.type === "cable") void block(c, !c.blocked, "");
                    else setBlockTarget(c);
                  }}
                  className={`flex w-full items-center gap-2 rounded-sm px-2.5 py-1.5 text-small ring-focus transition-colors disabled:opacity-40 hover:bg-surface-2 ${c.blocked ? "text-danger" : ""}`}>
                  <Ban size={14} className={c.blocked ? "text-danger" : "text-muted"} aria-hidden="true" />
                  {c.blocked ? t("overview.unblock") : t("overview.block")}
                </button>
              )}
            </div>
          </>
        )}
      </span>
      {c.reservable && (
        <button type="button" disabled={busyMac === c.mac} onClick={() => pin(c)}
          title={c.reserved ? t("overview.unpinIp") : t("overview.pinIp")}
          aria-label={c.reserved ? t("overview.unpinIp") : t("overview.pinIp")}
          className={`inline-flex h-8 w-8 items-center justify-center rounded-sm ring-focus transition-colors disabled:opacity-40
            ${c.reserved ? "text-accent" : "text-muted hover:text-text hover:bg-surface-2"}`}>
          <Pin size={16} />
        </button>
      )}
    </span>
  );

  const SortTh = ({ label, k, className = "" }: { label: string; k: SortKey; className?: string }) => (
    <th className={`px-3 py-2 text-left font-medium ${className}`}>
      <button type="button" onClick={() => toggleSort(k)}
        className="inline-flex items-center gap-1 text-muted hover:text-text ring-focus rounded-sm transition-colors">
        {label}
        {sort.key === k ? (sort.dir === "asc" ? <ArrowUp size={12} /> : <ArrowDown size={12} />) : <ArrowUpDown size={12} className="opacity-40" />}
      </button>
    </th>
  );

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <Card index={0} title={t("clients.title")} icon={Cable} iconTone="teal"
        action={<div className="flex w-full items-center gap-1 sm:w-auto">
          <div className="w-full shrink-0 sm:w-[22rem]">
            <Input icon={Search} value={query} onChange={(e) => setQuery(e.target.value)}
              placeholder={t("clients.search")} aria-label={t("clients.search")} />
          </div>
        </div>}>
        {clients && clients.length > 0 && (
          <div role="group" aria-label={t("clients.filtersLabel")}
            className="mb-3 flex items-center gap-1.5 overflow-x-auto pb-1 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
            <FilterChip active={filters.length === 0} label={t("clients.filterAll")} count={counts.all} onClick={() => setFilters([])} />
            <FilterChip active={filters.includes("wifi")} label={t("clients.filterWifi")} count={counts.wifi} onClick={() => toggleFilter("wifi")} />
            <FilterChip active={filters.includes("cable")} label={t("clients.filterCable")} count={counts.cable} onClick={() => toggleFilter("cable")} />
            <FilterChip active={filters.includes("rules")} label={t("clients.filterRules")} count={counts.rules} onClick={() => toggleFilter("rules")} />
            <FilterChip active={filters.includes("blocked")} label={t("clients.filterBlocked")} count={counts.blocked} onClick={() => toggleFilter("blocked")} />
            {networks.map((n) => (
              <FilterChip key={n} active={filters.includes(`net:${n}`)} label={n}
                count={(clients ?? []).filter((c) => c.network === n).length} onClick={() => toggleFilter(`net:${n}`)} />
            ))}
          </div>
        )}
        {showLoadError(error, clients !== undefined) ? (
          <EmptyState small title={t("common.loadError")} action={<Button variant="secondary" size="sm" onClick={load}>{t("common.retry")}</Button>} />
        ) : !sorted ? (
          <SkeletonRows rows={4} />
        ) : sorted.length === 0 ? (
          filtering ? (
            <EmptyState small title={t("clients.filterEmpty")} body={t("clients.filterEmptyBody")}
              action={<Button variant="secondary" size="sm" onClick={() => { setFilters([]); setQuery(""); }}>{t("clients.filterClear")}</Button>} />
          ) : (
            <EmptyState illustration={<IlluDevices size={120} />} title={t("overview.devicesEmpty")} body={t("overview.devicesEmptyBody")} />
          )
        ) : (
          <>
            {desktop ? (
            <table className="w-full text-small">
              <thead>
                <tr className="text-caption border-b border-border/60">
                  <SortTh label={t("clients.name")} k="name" className="w-auto" />
                  <SortTh label={t("clients.connection")} k="type" className="w-32" />
                  <th className="px-3 py-2 w-20"><span className="sr-only">{t("clients.signal")}</span></th>
                  <SortTh label={t("clients.traffic")} k="traffic" className="w-32" />
                  <SortTh label={t("clients.ip")} k="ip" className="w-40" />
                  <SortTh label={t("clients.leaseCol")} k="lease" className="w-32" />
                  <th className="pl-3 w-36 text-right"><span className="sr-only">S</span></th>
                </tr>
              </thead>
              <tbody>
                {paged.rows.map((c) => {
                  const lease = leaseCell(c, t);
                  return (
                  <tr key={c.mac} style={{ height: "var(--row-min-h)" }}
                    className="border-b border-border/60 last:border-0 hover:bg-surface-2 transition-colors">
                    <td className="py-1.5 pr-3"><span className="flex items-center gap-3">{row(c)}</span></td>
                    <td className="py-1.5 px-3 w-32"><ConnectionChip c={c} /></td>
                    <td className="py-1.5 px-3 w-20">
                      {c.type !== "cable" ? (
                        <SignalBars signal={c.signal}
                          title={c.signal !== undefined ? `${c.signal} dBm` : undefined} />
                      ) : (
                        <span className="inline-flex text-muted" title={t("overview.cable")}>
                          <Cable size={14} aria-hidden="true" />
                        </span>
                      )}
                    </td>
                    <td className="py-1.5 px-3 w-32 font-mono text-caption whitespace-nowrap" style={{ fontVariantNumeric: "tabular-nums" }}>
                      {fmtBytes(c.rx_bytes + c.tx_bytes)}
                    </td>
                    <td className="py-1.5 px-3 w-40"><span className="font-mono pii text-caption">{c.ip ?? "—"}</span></td>
                    <td className="py-1.5 px-3 w-32 text-caption text-muted whitespace-nowrap"
                      style={{ fontVariantNumeric: "tabular-nums" }} title={lease.title}><span className="pii">{lease.text}</span>
                    </td>
                    <td className="py-1.5 pl-3 w-36 text-right">{actions(c)}</td>
                  </tr>
                  );
                })}
              </tbody>
            </table>
            ) : (
            <div className="space-y-2 flex flex-col">
              {paged.rows.map((c) => (
                <div key={c.mac} className="rounded-md border border-border/60 p-2.5">
                  <div className="flex items-center gap-3">
                    {row(c)}
                    <ConnectionChip c={c} />
                  </div>
                  <div className="mt-1.5 flex items-center justify-between pl-12">
                    <span className="font-mono text-caption text-muted">
                      <span className="pii">{c.ip ?? c.mac}</span> · {fmtBytes(c.rx_bytes + c.tx_bytes)}
                      {c.lease_expiry && ` · ${leaseCell(c, t).text}`}
                    </span>
                    {actions(c)}
                  </div>
                </div>
              ))}
            </div>
            )}
          </>
        )}
        {paged.pages > 1 && (
          <div className="mt-3 flex items-center justify-between gap-2">
            <Button variant="secondary" size="sm" disabled={paged.page === 0} onClick={() => goTo(paged.page - 1)}>{t("clients.pagePrev")}</Button>
            <span className="text-caption text-muted tabular-nums" aria-live="polite">
              {t("clients.pageRange", { from: paged.start + 1, to: paged.start + paged.rows.length, total: sorted?.length ?? 0 })}
            </span>
            <Button variant="secondary" size="sm" disabled={paged.page === paged.pages - 1} onClick={() => goTo(paged.page + 1)}>{t("clients.pageNext")}</Button>
          </div>
        )}
        {actionError && <Banner tone="danger" className="mt-3">{actionError}</Banner>}
      </Card>

      <Card index={1} title={t("clients.quotaOverview")} icon={Gauge} iconTone="teal">
        {Object.keys(quota?.quotas ?? {}).length === 0 ? (
          <EmptyState small title={t("clients.quotaOverviewEmpty")} body={t("clients.quotaOverviewHint")} />
        ) : (
          <ul className="flex flex-col divide-y divide-border/60">
            {Object.entries(quota?.quotas ?? {}).map(([mac, q]) => {
              const u = quota?.usage?.[mac];
              const name = clients?.find((c) => c.mac === mac)?.name ?? mac;
              return (
                <li key={mac} className="flex items-center gap-3 py-2.5">
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-small font-medium">{name}</p>
                    <p className="text-caption text-muted">{t(q.period === "monthly" ? "clients.quotaPeriodMonthly" : "clients.quotaPeriodDaily")}</p>
                  </div>
                  <span className="text-caption font-mono text-muted whitespace-nowrap" style={{ fontVariantNumeric: "tabular-nums" }}>
                    {u ? `${fmtBytes(u.remaining)} / ${fmtBytes(u.limit)}` : fmtBytes(q.limit)}
                  </span>
                  {u?.throttled ? <Pill tone="danger">{t("clients.quotaThrottled")}</Pill>
                    : u?.exceeded ? <Pill tone="warn">{t("clients.quotaExceeded")}</Pill>
                    : null}
                </li>
              );
            })}
          </ul>
        )}
      </Card>

      <DetailClientModal
        key={detailTarget?.mac ?? ""}
        client={detailTarget}
        rate={detailTarget ? rates[detailTarget.mac] : undefined}
        limits={limits}
        onUpdateLimits={setLimits}
        parental={parental}
        onUpdateParental={loadParental}
        quota={quota}
        onUpdateQuota={loadQuota}
        onClose={() => setDetailTarget(undefined)}
      />

      <EditClientModal
        key={editTarget?.mac ?? ""}
        client={editTarget}
        busy={busyMac === editTarget?.mac}
        onSave={saveEdit}
        onRemoveType={removeType}
        onClose={() => setEditTarget(undefined)}
      />

      {blockTarget && blockTarget.type === "cable" ? (
        <ConfirmDialog
          open={!!blockTarget}
          onClose={() => setBlockTarget(undefined)}
          onConfirm={() => blockTarget && block(blockTarget, true, "")}
          title={t("overview.blockTitle", { name: blockTarget?.name ?? blockTarget?.mac ?? "" })}
          consequence={t("overview.blockBody")}
          confirmLabel={t("overview.blockConfirm")}
          busy={busyMac === blockTarget?.mac}
        />
      ) : (
        <BlockBandModal
          client={blockTarget}
          bands={bands}
          busy={busyMac === blockTarget?.mac}
          onApply={(blocked, band) => blockTarget && block(blockTarget, blocked, band || undefined)}
          onClose={() => setBlockTarget(undefined)}
        />
      )}
    </div>
  );
}

/** Select desplegable de tipo de dispositivo, con icono en cada opción.
 *  Se renderiza en un portal a <body> (fixed) para no quedar recortado por
 *  el overflow del modal ni de la card. */
function DeviceTypeSelect({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<{ top: number; left: number; width: number } | undefined>();
  const btnRef = useRef<HTMLButtonElement>(null);
  const Icon = deviceTypeIcon(value);

  const toggle = () => {
    if (!open && btnRef.current) {
      const r = btnRef.current.getBoundingClientRect();
      setPos({ top: r.bottom + 4, left: r.left, width: r.width });
    }
    setOpen((o) => !o);
  };

  return (
    <>
      <button ref={btnRef} type="button" onClick={toggle}
        className="w-full flex items-center gap-2 h-[var(--input-h)] rounded-[10px] border border-transparent bg-fill px-3 text-small ring-focus transition-colors hover:border-border-strong">
        <Icon size={16} className="text-teal shrink-0" aria-hidden="true" />
        <span className="flex-1 truncate text-left">{t(DEVICE_TYPES[value as DeviceType]?.labelKey ?? "clients.type.other")}</span>
        <span className="text-muted">{open ? "▲" : "▼"}</span>
      </button>
      {open && pos && createPortal(
        <>
          <div className="fixed inset-0 z-[60]" onClick={() => setOpen(false)} aria-hidden="true" />
          <ul
            style={{ top: pos.top, left: pos.left, width: pos.width, maxHeight: 260 }}
            className="fixed z-[70] overflow-auto rounded-[10px] border border-border bg-surface p-1 shadow-elevated">
            {DEVICE_TYPE_KEYS.map((k) => (
              <li key={k}>
                <button type="button" onClick={() => { onChange(k); setOpen(false); }}
                  className={`flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-small ring-focus transition-colors
                    ${k === value ? "bg-surface-2 font-medium" : "hover:bg-surface-2"}`}>
                  {(() => { const I = DEVICE_TYPES[k].icon; return <I size={15} className="text-teal shrink-0" aria-hidden="true" />; })()}
                  <span className="truncate">{t(DEVICE_TYPES[k].labelKey)}</span>
                </button>
              </li>
            ))}
          </ul>
        </>,
        document.body
      )}
    </>
  );
}

/** Modal de detalle: editar nombre y tipo, y ver la info del cliente. */
/** Modal de detalle (solo lectura): info del cliente estilo GL. */
function DetailClientModal({ client, rate, limits, onUpdateLimits, parental, onUpdateParental, quota, onUpdateQuota, onClose }: {
  client?: Client;
  rate?: { rx: number; tx: number };
  limits?: ClientLimitsProbe;
  onUpdateLimits?: (p: ClientLimitsProbe) => void;
  parental?: ParentalProbe;
  onUpdateParental?: () => void;
  quota?: QuotaProbe;
  onUpdateQuota?: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [download, setDownload] = useState("");
  const [upload, setUpload] = useState("");
  const [enabled, setEnabled] = useState(false);
  const quotaRef = useRef<HTMLDivElement>(null);

  const limit = client ? limits?.limits.find((l) => l.mac === client.mac) : undefined;
  // The cap is applied by IP on the bridge, so a device without an address
  // cannot be shaped even when it has a MAC.
  const canLimit = Boolean(limits?.applicable && client?.ip);

  useEffect(() => {
    // The fields are reloaded from the stored limit, so a message about
    // what was typed before no longer describes them.
    setError("");
    if (limit) {
      setEnabled(true);
      setDownload(limit.down > 0 ? String(limit.down) : "");
      setUpload(limit.up > 0 ? String(limit.up) : "");
    } else {
      setEnabled(false);
      setDownload("");
      setUpload("");
    }
  }, [limit]);

  if (!client) return null;

  const saveLimit = async () => {
    if (!client.ip || !onUpdateLimits) return;
    const down = enabled ? parseLimitField(download) : 0;
    const up = enabled ? parseLimitField(upload) : 0;
    if (down === undefined || up === undefined) {
      setError(t("clients.limitInvalid"));
      return;
    }
    setBusy(true);
    setError("");
    try {
      if (down <= 0 && up <= 0) { await removeLimit(); return; }
      // The API replaces the whole set, so keep every other device and swap
      // this one in. Keyed by MAC when known, else by IP.
      // One without an address is waiting for its device (#1782).
      const others = (limits?.limits ?? [])
        .filter((l) => l.mac !== client.mac && (!l.ip || l.ip !== client.ip))
        .map((l) => ({ mac: l.mac, ip: l.ip, down: l.down, up: l.up, name: l.name }));
      const res = await api.setClientLimits([...others, { mac: client.mac, ip: client.ip, down, up, name: client.name }]);
      if (res.state) onUpdateLimits(res.state);
      if (res.rolled_back) push({ tone: "warn", text: t("clientLimits.applyFailed") });
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const removeLimit = async () => {
    if (!onUpdateLimits) return;
    setBusy(true);
    setError("");
    try {
      const others = (limits?.limits ?? [])
        .filter((l) => l.mac !== client.mac && (!l.ip || l.ip !== client.ip))
        .map((l) => ({ mac: l.mac, ip: l.ip, down: l.down, up: l.up, name: l.name }));
      const res = await api.setClientLimits(others);
      if (res.state) onUpdateLimits(res.state);
      if (res.rolled_back) push({ tone: "warn", text: t("clientLimits.applyFailed") });
      setEnabled(false);
      setDownload("");
      setUpload("");
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const DevIcon = deviceTypeIcon(client.device_type, client.name);
  return (
    <Modal open onClose={onClose} title={t("clients.detailTitle")} wide>
      <div className="flex flex-col gap-3">
        <div className="flex items-center gap-3">
          <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-teal-soft text-teal" aria-hidden="true">
            <DevIcon size={18} />
          </span>
          <div className="min-w-0 flex-1">
            <p className="truncate text-h2 leading-tight">{client.name || client.mac}</p>
            <p className="font-mono pii text-caption text-muted">{client.mac}</p>
            {client.ssid && (
              <p className="truncate text-caption text-muted">{[client.network, client.ssid].filter(Boolean).join(" · ")}</p>
            )}
          </div>
          <BlockedPill c={client} />
        </div>
        {/* Velocidad, tráfico y límite en una línea (#1004). El estado de
            bloqueo va en el pill de la cabecera; IP, tipo, conexión, reserva y
            caducidad ya están en la tabla. */}
        <div className="grid gap-2 sm:grid-cols-3">
          <DetailTile label={t("clients.limitTitle")}>
            {canLimit ? (
              <Toggle checked={enabled} onChange={(v) => { setEnabled(v); if (!v) { void removeLimit(); } }} label={t("clients.limitTitle")} />
            ) : (
              <span className="text-caption text-muted">{t("clients.limitNotApplicable")}</span>
            )}
          </DetailTile>
          <DetailTile label={t("clients.speed")}>
            {rate ? <RatePair down={rate.rx} up={rate.tx} /> : <span className="text-muted">—</span>}
          </DetailTile>
          <DetailTile label={t("clients.traffic")}>
            <RatePair down={client.rx_bytes} up={client.tx_bytes} downColor="var(--color-ok)" upColor="var(--color-text)" />
          </DetailTile>
        </div>

        {canLimit && enabled && (
          <div className="rounded-md border border-border/60 p-3 flex flex-col gap-3">
            {error && <p className="text-small text-danger">{error}</p>}
            {!client.reserved && (
              <p className="text-caption text-muted">{t("clients.limitReservationHint")}</p>
            )}
            {client.ip_source === "arp" && (
              <p className="text-caption text-muted">{t("clients.limitArpHint")}</p>
            )}
            <div className="flex flex-wrap items-end gap-3">
              <div className="w-32">
                <Field label={t("clients.limitDownload")}>
                  <Input inputMode="numeric" value={download} onChange={(e) => setDownload(e.target.value)} placeholder={t("clients.limitPlaceholder")} />
                </Field>
              </div>
              <div className="w-32">
                <Field label={t("clients.limitUpload")}>
                  <Input inputMode="numeric" value={upload} onChange={(e) => setUpload(e.target.value)} placeholder={t("clients.limitPlaceholder")} />
                </Field>
              </div>
              <div className="ml-auto flex gap-2">
                <Button variant="secondary" size="sm" onClick={() => { setEnabled(false); void removeLimit(); }}>{t("common.remove")}</Button>
                <Button size="sm" loading={busy} onClick={saveLimit}>{t("common.save")}</Button>
              </div>
            </div>
          </div>
        )}
        <RestrictionsSection
          mac={client.mac}
          rules={JSON.stringify([parental?.rules?.[client.mac], quota?.quotas?.[client.mac], limit])}
          onShowList={onClose}
          onShowQuota={() => quotaRef.current?.scrollIntoView({ behavior: "smooth", block: "center" })}
        />
        <ParentalSection
          client={client}
          rule={parental?.rules?.[client.mac]}
          onChanged={onUpdateParental}
        />
        <div ref={quotaRef}>
          <QuotaSection
            client={client}
            quota={quota?.quotas?.[client.mac]}
            usage={quota?.usage?.[client.mac]}
            applicable={quota?.applicable}
            onChanged={onUpdateQuota}
          />
        </div>
      </div>
    </Modal>
  );
}

const PARENTAL_DAYS = [0, 1, 2, 3, 4, 5, 6];

/** Sección de horario parental (#304) en el modal de detalle: activar el
 *  horario, elegir días, ventana (con soporte overnight) y pausa inmediata. */
function ParentalSection({ client, rule, onChanged }: {
  client: Client;
  rule?: ParentalRule;
  onChanged?: () => void;
}) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [enabled, setEnabled] = useState(false);
  const [days, setDays] = useState<number[]>([0, 1, 2, 3, 4, 5, 6]);
  const [start, setStart] = useState("21:00");
  const [end, setEnd] = useState("07:00");
  const [paused, setPaused] = useState(false);

  useEffect(() => {
    setEnabled(rule?.enabled ?? false);
    setDays(rule?.days?.length ? [...rule.days].sort() : [0, 1, 2, 3, 4, 5, 6]);
    setStart(rule?.start || "21:00");
    setEnd(rule?.end || "07:00");
    setPaused(rule?.paused ?? false);
  }, [rule]);

  const toggleDay = (d: number) => {
    setDays((cur) => (cur.includes(d) ? cur.filter((x) => x !== d) : [...cur, d].sort()));
  };

  const persist = async (body: ParentalRule) => {
    setBusy(true);
    setError("");
    try {
      await api.setParental(body);
      onChanged?.();
    } catch (e) {
      setError(e instanceof Error ? e.message : t("clients.failed"));
    } finally {
      setBusy(false);
    }
  };

  const save = () => persist({ mac: client.mac, enabled, days, start, end, paused });
  const togglePause = () => persist({ mac: client.mac, enabled, days, start, end, paused: !paused });

  const remove = async () => {
    setBusy(true);
    setError("");
    try {
      await api.deleteParental(client.mac);
      onChanged?.();
    } catch (e) {
      setError(e instanceof Error ? e.message : t("clients.failed"));
    } finally {
      setBusy(false);
    }
  };

  // Plegado como la cuota de datos (#1004): apagado solo deja la cabecera.
  return (
    <div className="rounded-md border border-border/60 p-3">
      {error && <p className="text-small text-danger mb-2">{error}</p>}
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <span className="inline-flex items-center gap-1.5 text-small font-medium">
          <Clock size={14} className="text-muted" aria-hidden="true" />
          {t("clients.parentalTitle")}
          <HelpTip title={t("help.parental.title")} body={t("help.parental.body")} />
        </span>
        {enabled && (
          <div className="flex flex-wrap gap-1.5">
            {PARENTAL_DAYS.map((d) => (
              <button key={d} type="button" onClick={() => toggleDay(d)}
                aria-pressed={days.includes(d)}
                className={`h-7 w-7 rounded-md text-caption font-medium ring-focus transition-colors
                  ${days.includes(d) ? "bg-accent text-white" : "bg-surface-2 text-muted hover:text-text"}`}>
                {t(`clients.day${d}`)}
              </button>
            ))}
          </div>
        )}
        <span className="ml-auto"><Toggle checked={enabled} onChange={setEnabled} label={t("clients.parentalTitle")} /></span>
      </div>
      {enabled && (
        <div className="mt-3 flex flex-col gap-3">
          <div className="flex flex-wrap items-end gap-3">
            <div className="w-32">
              <Field label={t("clients.parentalStart")}>
                <Input type="time" value={start} onChange={(e) => setStart(e.target.value)} />
              </Field>
            </div>
            <div className="w-32">
              <Field label={t("clients.parentalEnd")}>
                <Input type="time" value={end} onChange={(e) => setEnd(e.target.value)} />
              </Field>
            </div>
            <div className="ml-auto flex flex-wrap items-center gap-2">
              <Button size="sm" variant="secondary" loading={busy} icon={paused ? Play : Pause} onClick={togglePause}>
                {paused ? t("clients.parentalResumeNow") : t("clients.parentalPauseNow")}
              </Button>
              <Button size="sm" loading={busy} onClick={save}>{t("clients.parentalSave")}</Button>
              {rule && (
                <Button size="sm" variant="ghost" loading={busy} onClick={remove}>{t("common.remove")}</Button>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

/** Sección de cuota de datos (#308) en el modal de detalle: límite diario o
 *  mensual con acción al excederse (notificar o limitar la velocidad). */
function QuotaSection({ client, quota, usage, applicable, onChanged }: {
  client: Client;
  quota?: Quota;
  usage?: QuotaUsage;
  applicable?: boolean;
  onChanged?: () => void;
}) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [enabled, setEnabled] = useState(false);
  const [period, setPeriod] = useState<"daily" | "monthly">("daily");
  const [limitVal, setLimitVal] = useState("");
  const [unit, setUnit] = useState<"GB" | "MB">("GB");
  const [action, setAction] = useState<"notify" | "throttle">("notify");
  const [throttle, setThrottle] = useState("");

  useEffect(() => {
    if (quota) {
      setEnabled(true);
      setPeriod(quota.period);
      setAction(quota.action);
      setThrottle(quota.throttle_kbps > 0 ? String(quota.throttle_kbps) : "");
      if (quota.limit % QUOTA_GB === 0) {
        setLimitVal(String(quota.limit / QUOTA_GB));
        setUnit("GB");
      } else {
        setLimitVal(String(Math.round(quota.limit / QUOTA_MB)));
        setUnit("MB");
      }
    } else {
      setEnabled(false);
      setPeriod("daily");
      setAction("notify");
      setThrottle("");
      setLimitVal("");
      setUnit("GB");
    }
  }, [quota]);

  if (!applicable || !client.ip) {
    return (
      <p className="text-caption text-muted">{t("clients.quotaNotApplicable")}</p>
    );
  }

  const limitBytes = (() => {
    const v = parseFloat(limitVal);
    if (!Number.isFinite(v) || v <= 0) return 0;
    return Math.round(v * (unit === "GB" ? QUOTA_GB : QUOTA_MB));
  })();

  const save = async () => {
    if (!client.ip) return;
    const limit = limitBytes;
    if (limit <= 0) {
      setError(t("clients.quotaLimitRequired"));
      return;
    }
    const body: Quota = {
      mac: client.mac,
      ip: client.ip,
      period,
      limit,
      action,
      throttle_kbps: action === "throttle" ? (parseInt(throttle, 10) || 0) : 0,
    };
    setBusy(true);
    setError("");
    try {
      await api.setQuota(body);
      onChanged?.();
    } catch (e) {
      setError(e instanceof Error ? e.message : t("clients.failed"));
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    setBusy(true);
    setError("");
    try {
      await api.deleteQuota(client.mac);
      onChanged?.();
    } catch (e) {
      setError(e instanceof Error ? e.message : t("clients.failed"));
    } finally {
      setBusy(false);
    }
  };

  const toggle = (v: boolean) => {
    setEnabled(v);
    if (!v) { void remove(); }
  };

  return (
    <div className="rounded-md border border-border/60 p-3">
      {error && <p className="text-small text-danger mb-2">{error}</p>}
      <div className="flex items-center justify-between mb-3">
        <span className="inline-flex items-center gap-1.5 text-small font-medium">
          <Gauge size={14} className="text-muted" aria-hidden="true" />
          {t("clients.quotaTitle")}
        </span>
        <Toggle checked={enabled} onChange={toggle} label={t("clients.quotaTitle")} />
      </div>
      {enabled && (
        <div className="flex flex-col gap-3">
          {usage && (
            <div className="flex items-center justify-between rounded-md bg-surface-2 px-3 py-2 text-caption">
              <span className="text-muted">{t("clients.quotaUsed")}</span>
              <span className="font-mono" style={{ fontVariantNumeric: "tabular-nums" }}>
                {fmtBytes(usage.used)} / {fmtBytes(usage.limit)}
              </span>
            </div>
          )}
          <div className="grid grid-cols-2 gap-3">
            <Field label={t("clients.quotaPeriod")}>
              <SegmentedControl<"daily" | "monthly">
                size="sm"
                ariaLabel={t("clients.quotaPeriod")}
                value={period}
                onChange={setPeriod}
                options={[
                  { value: "daily", label: t("clients.quotaPeriodDaily") },
                  { value: "monthly", label: t("clients.quotaPeriodMonthly") },
                ]}
              />
            </Field>
            <Field label={t("clients.quotaAction")}>
              <SegmentedControl<"notify" | "throttle">
                size="sm"
                ariaLabel={t("clients.quotaAction")}
                value={action}
                onChange={setAction}
                options={[
                  { value: "notify", label: t("clients.quotaActionNotify") },
                  { value: "throttle", label: t("clients.quotaActionThrottle") },
                ]}
              />
            </Field>
          </div>
          <Field label={t("clients.quotaLimit")}>
            <div className="flex items-center gap-2">
              <Input type="number" min={1} value={limitVal} onChange={(e) => setLimitVal(e.target.value)} />
              <SegmentedControl<"GB" | "MB">
                size="sm"
                ariaLabel={t("clients.quotaUnit")}
                value={unit}
                onChange={setUnit}
                options={[
                  { value: "GB", label: "GB" },
                  { value: "MB", label: "MB" },
                ]}
              />
            </div>
          </Field>
          {action === "throttle" && (
            <Field label={t("clients.quotaThrottleKbps")}>
              <Input type="number" min={1} value={throttle} onChange={(e) => setThrottle(e.target.value)} placeholder={t("clients.quotaThrottleKbpsPlaceholder")} />
            </Field>
          )}
          <p className="text-caption text-muted">{t("clients.quotaIpv4Only")}</p>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" size="sm" onClick={() => { setEnabled(false); void remove(); }}>{t("common.remove")}</Button>
            <Button size="sm" loading={busy} onClick={save}>{t("common.save")}</Button>
          </div>
        </div>
      )}
    </div>
  );
}


/** Modal de gestión de bloqueo por banda (#163): bloquear en una banda,
 *  desbloquear por banda o todo. */
function BlockBandModal({ client, bands, busy, onApply, onClose }: {
  client?: Client;
  bands: string[];
  busy: boolean;
  onApply: (blocked: boolean, band: string) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [scope, setScope] = useState<string>("");
  useEffect(() => { setScope(""); }, [client]);
  if (!client) return null;
  const blockedBands = client.blocked_on ?? [];
  const hasBlocks = client.blocked || blockedBands.length > 0;
  const scopeBlocked = scope === "" ? client.blocked : blockedBands.includes(scope);
  return (
    <Modal open onClose={onClose} title={t("clients.blockManageTitle", { name: client.name ?? client.mac })}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>{t("common.cancel")}</Button>
          <Button onClick={() => onApply(true, scope)} loading={busy} disabled={scopeBlocked}>
            {t("clients.blockApply")}
          </Button>
        </>
      }>
      <div className="flex flex-col gap-5">
        {hasBlocks && (
          <section>
            <p className="mb-2 text-caption text-muted">{t("clients.unblockTitle")}</p>
            <div className="flex flex-wrap gap-2">
              {blockedBands.map((b) => (
                <button key={b} type="button" disabled={busy}
                  onClick={() => onApply(false, b)}
                  className="inline-flex items-center gap-1.5 rounded-md border border-border bg-surface px-3 py-1.5 text-small ring-focus transition-colors hover:bg-surface-2 disabled:opacity-40">
                  <Ban size={13} className="text-danger" aria-hidden="true" />
                  {t(BAND_KEYS[b] ?? b)}
                </button>
              ))}
              {blockedBands.length > 1 && (
                <button type="button" disabled={busy} onClick={() => onApply(false, "")}
                  className="inline-flex items-center gap-1.5 rounded-md border border-danger/40 bg-danger/5 px-3 py-1.5 text-small text-danger ring-focus transition-colors hover:bg-danger/10 disabled:opacity-40">
                  {t("clients.unblockAll")}
                </button>
              )}
            </div>
          </section>
        )}
        <section>
          <p className="mb-2 text-caption text-muted">{t("clients.blockScope")}</p>
          <div className="grid grid-cols-3 gap-2">
            <button type="button" onClick={() => setScope("")}
              className={`rounded-md border p-3 text-small text-left ring-focus transition-colors ${scope === "" ? "border-accent bg-accent/5 font-medium" : "border-border hover:bg-surface-2"}`}>
              <span className="block">{t("clients.blockAllBands")}</span>
              <span className="block text-caption text-muted mt-1">{t("clients.blockAllHint")}</span>
            </button>
            {bands.map((b) => (
              <button key={b} type="button" onClick={() => setScope(b)}
                className={`rounded-md border p-3 text-small text-left ring-focus transition-colors ${scope === b ? "border-accent bg-accent/5 font-medium" : "border-border hover:bg-surface-2"}`}>
                <span className="block">{t(BAND_KEYS[b] ?? b)}</span>
                <span className="block text-caption text-muted mt-1">{t("clients.blockBandHint")}</span>
              </button>
            ))}
          </div>
        </section>
      </div>
    </Modal>
  );
}

/** Modal de edición: solo nombre y tipo de dispositivo. */
function EditClientModal({ client, busy, onSave, onRemoveType, onClose }: {
  client?: Client;
  busy: boolean;
  onSave: (mac: string, name: string, deviceType: string, reserved: boolean, ip: string) => void;
  onRemoveType: (mac: string) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [name, setName] = useState("");
  const [deviceType, setDeviceType] = useState<string>("other");
  const [reserved, setReserved] = useState(false);
  const [ip, setIp] = useState("");

  useEffect(() => {
    if (!client) return;
    setName(client.name && client.name !== client.mac ? client.name : "");
    setDeviceType(client.device_type || "other");
    setReserved(client.reserved);
    setIp(client.ip ?? "");
  }, [client]);

  if (!client) return null;
  const ipValid = !reserved || /^\d{1,3}(\.\d{1,3}){3}$/.test(ip.trim());

  return (
    <Modal open onClose={onClose} title={t("clients.editTitle")}
      footer={
        <>
          {client.device_type && (
            <Button variant="ghost" onClick={() => onRemoveType(client.mac)} loading={busy}>
              {t("clients.resetMeta")}
            </Button>
          )}
          <span className="flex-1" />
          <Button variant="ghost" onClick={onClose}>{t("common.cancel")}</Button>
          <Button onClick={() => onSave(client.mac, name.trim(), deviceType, reserved, ip.trim())} loading={busy} disabled={!ipValid}>
            {t("clients.save")}
          </Button>
        </>
      }>
      <div className="flex flex-col gap-4">
        <Field label={t("clients.nameLabel")} inputProps={{
          value: name, onChange: (e) => setName(e.target.value), placeholder: t("clients.namePlaceholder"), maxLength: 40,
        }} />
        <div className="relative">
          <Field label={t("clients.typeLabel")}>
            <DeviceTypeSelect value={deviceType} onChange={setDeviceType} />
          </Field>
        </div>
        {client.reservable && (
          <div className="rounded-md border border-border/60 p-3 space-y-3">
            <label className="flex items-center gap-2.5 text-small cursor-pointer">
              <input
                type="checkbox"
                checked={reserved}
                onChange={(e) => setReserved(e.target.checked)}
                className="h-4 w-4 rounded border-border text-accent focus:ring-accent"
              />
              <span>{t("clients.reserveIp")}</span>
            </label>
            {reserved && (
              <Field label={t("clients.ipLabel")} inputProps={{
                value: ip,
                onChange: (e) => setIp(e.target.value),
                placeholder: "192.168.1.100",
                maxLength: 15,
              }} />
            )}
          </div>
        )}
      </div>
    </Modal>
  );
}
