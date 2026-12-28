import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import {
  Activity, AlertTriangle, ArrowDown, ArrowUp, Cable, CloudOff, Cpu, Globe, HardDrive,
  Maximize2, MemoryStick, ShieldCheck, Smartphone, Wifi, X,
} from "lucide-react";
import { api } from "../../api";
import type {
  Board, Client, DriftProbe, EthPort,
  GuestProbe,
  HistoryEntry,
  IfaceCounters, IoTProbe, ModeProbe, SystemInfo, WanStatus, WirelessRadio,
  CPUProbe,
} from "../../types";
import type { HealthScore } from "../../hooks/useHealthScore";
import {
  AreaChart, Banner, Button, Card, EmptyState, Gauge,
  Modal, Pill, SegmentedControl, SkeletonChart, SkeletonRows,
} from "../ui";
import { IlluDevices } from "../ui/illustrations";
import { bandLabelKey } from "../../lib/wifiBands";
import { CpuDetailModal } from "../CpuDetailModal";
import { MemoryDetailModal } from "../MemoryDetailModal";
import { FlashDetailModal } from "../FlashDetailModal";
import { fmtBytes, fmtDate, fmtMB, fmtRate, fmtTime, fmtUptime } from "../../lib/format";
import { resolveUplink } from "../../lib/uplink";
import { SpeedtestBody, useSpeedtest } from "./SpeedtestCard";

/** Título de tarjeta a una línea (design-rev2 §3): ellipsis + tooltip nativo. */
export function oneLine(text: string) {
  return <span className="block truncate" title={text}>{text}</span>;
}

/* ══════════════ Fila 0 — Salud del router (héroe) §2 ══════════════ */

function portLabel(p: EthPort, role?: "router" | "ap" | "switch") {
  if (p.wan || (role === "router" && p.board_wan)) return "WAN";
  return p.name.toUpperCase().replace(/^LAN(\d+)$/, "LAN $1");
}

function portSpeed(p: EthPort) {
  if (p.speed_mbps <= 0) return "";
  return p.speed_mbps >= 1000 ? `${p.speed_mbps / 1000} Gb/s` : `${p.speed_mbps} Mb/s`;
}

/** Banda corta para la fila de identidad (#916): "WiFi" ya lo dice la etiqueta. */
function shortBand(t: TFunction, band: string): string {
  if (band === "2g") return t("overview.bandShort24");
  if (band === "5g") return t("overview.bandShort5");
  if (band === "6g") return t("overview.bandShort6");
  if (band === "60g") return t("wifi.band60g");
  return band;
}

/** Clave de sesión de los motivos descartados a mano (#927). Vive en
 *  sessionStorage y no en el servidor: ocultar un aviso es una decisión de la
 *  pestaña, no una preferencia del equipo, y se olvida al cerrarla. */
const DISMISSED_KEY = "netgrip.health.dismissed";

function readDismissed(): string[] {
  try {
    const raw = sessionStorage.getItem(DISMISSED_KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : [];
    return Array.isArray(parsed) ? parsed.filter((k): k is string => typeof k === "string") : [];
  } catch {
    return [];
  }
}

function writeDismissed(keys: string[]) {
  try {
    if (keys.length === 0) sessionStorage.removeItem(DISMISSED_KEY);
    else sessionStorage.setItem(DISMISSED_KEY, JSON.stringify(keys));
  } catch { /* sin sessionStorage: el descarte dura lo que la vista */ }
}


export function HealthHero({ health, board, system, onNavigate, wireless, ports, iot, guest, ap = false, role = "router" }: {
  health: HealthScore;
  board?: Board;
  system?: SystemInfo;
  onNavigate: (page: string, anchor?: string) => void;
  wireless?: WirelessRadio[];
  ports?: EthPort[];
  /** Estado de la red IoT y de invitados (#916), pedidos en el arranque del
   *  Shell. Sin probe no se pinta el campo: no se afirma que esté apagada. */
  iot?: IoTProbe;
  guest?: GuestProbe;
  ap?: boolean;
  /** Rol detectado (#610): el título dice router, punto de acceso o switch. */
  role?: "router" | "ap" | "switch";
}) {
  const { t } = useTranslation();
  // #893: la versión del panel que está corriendo, para la columna de
  // identidad. Sale del endpoint que añadió #891 y no del check de GitHub:
  // aquí importa el binario en marcha, no cuál es la última release.
  const [version, setVersion] = useState<string>();
  useEffect(() => {
    api.version().then((r) => setVersion(r.version)).catch(() => {});
  }, []);
  const [dismissed, setDismissed] = useState<string[]>(readDismissed);
  const [reasonsOpen, setReasonsOpen] = useState(false);
  const hideReason = (key: string) => {
    setDismissed((prev) => {
      const next = prev.includes(key) ? prev : [...prev, key];
      writeDismissed(next);
      return next;
    });
  };
  const showReasons = () => {
    writeDismissed([]);
    setDismissed([]);
  };
  // Los motivos que siguen a la vista: la cuenta del resumen y los chips
  // salen de aquí, no de la lista completa (#927).
  const visibleReasons = health.reasons.filter((r) => !dismissed.includes(r.key));
  // #927: un chip de motivo no puede quedarse sin destino. Cada variante del
  // Resumen tiene unas tarjetas y otras no (un AP no pinta Recursos ni Drift,
  // y en un AP la página Puertos está oculta), así que el destino se resuelve
  // al pulsar: si el ancla no está en el DOM se cae a Diagnóstico, que siempre
  // existe, en vez de no hacer nada. En un AP el detalle de las bocas vive en
  // el propio Resumen, así que el motivo del puerto lento va a esa tarjeta.
  const go = (page: string, anchor?: string) => {
    const inPage = page === "overview" && anchor
      ? document.getElementById(anchor)
      : page === "ports" && role === "ap" ? document.getElementById("puertos") : undefined;
    if (inPage) {
      inPage.scrollIntoView({ behavior: "smooth", block: "start" });
      return;
    }
    if (page === "overview" || (page === "ports" && role === "ap")) {
      onNavigate("diagnostics");
      return;
    }
    // #980: una pagina que este rol no tiene en el menu no se navega: el
    // clic no haria nada. Diagnostico siempre existe y desde ahi se ve el
    // mismo dato.
    if (!document.querySelector(`[data-page="${page}"]`)) {
      onNavigate("diagnostics");
      return;
    }
    onNavigate(page, anchor);
  };

  const radios = (wireless ?? []).filter((r) => r.up);
  const ifaces = radios.flatMap((r) => r.interfaces).filter((i) => !i.disabled);
  const ssids = [...new Set(ifaces.map((i) => i.ssid))];
  const wifiClients = ifaces.reduce((n, i) => n + (i.clients?.length ?? 0), 0);
  // Las bandas se listan siempre de menor a mayor, no en el orden en que el
  // probe enumera las radios (en el AX9000 salen 5 GHz antes que 2,4 GHz).
  const bands = [...new Set(radios.map((r) => r.band))]
    .sort((a, b) => BAND_ORDER.indexOf(a) - BAND_ORDER.indexOf(b))
    .map((b) => t(bandLabelKey(b)));
  const emitting = radios.length > 0 && ifaces.length > 0;
  // #916, #918: la WiFi de la fila de identidad sale de las interfaces
  // activas, no de las radios, y deja fuera invitados e IoT, que se anuncian
  // aparte. Solo se usa cuando NO hay columna de WiFi (ver `hasWifi`).
  const secondaryIfaces = new Set([...(guest?.ifaces ?? []), ...(iot?.ifaces ?? [])]);
  const secondarySsids = new Set([guest?.ssid, iot?.ssid].filter(Boolean));
  const mainIfaces = radios
    .flatMap((r) => r.interfaces
      .filter((i) => !i.disabled && !secondaryIfaces.has(i.ifname) && !secondarySsids.has(i.ssid))
      .map((i) => ({ ssid: i.ssid, band: r.band })));
  const mainSsids = [...new Set(mainIfaces.map((i) => i.ssid))];
  const mainBands = [...new Set(mainIfaces.map((i) => i.band))]
    .sort((a, b) => BAND_ORDER.indexOf(a) - BAND_ORDER.indexOf(b));
  const bandUnits = mainBands.map((b) => shortBand(t, b));
  const bandText = bandUnits.length > 1
    ? `${bandUnits.map((b) => b.replace(/\s*GHz$/, "")).join(" + ")} GHz`
    : bandUnits.join("");
  const mainWifi = mainSsids.length === 0
    ? t("overview.wifiOff")
    : `${mainSsids.join(" / ")}${bandText ? ` · ${bandText}` : ""}`;
  const uplink = resolveUplink(ports, role);
  // La columna de WiFi vale para el AP y para el gateway (#918): el router es
  // quien emite, y el SSID, las bandas y los clientes se leen igual en las dos
  // vistas. Sin radios no hay columna (switch, o probe de radios que falló):
  // en ninguno de los dos casos se afirma que la WiFi esté apagada.
  const hasWifiHardware = (wireless?.length ?? 0) > 0;
  const hasWifi = hasWifiHardware && role !== "switch";
  const hasUplink = ports !== undefined;
  const extras = (hasWifi ? 1 : 0) + (hasUplink ? 1 : 0);
  // La identidad ya no es columna (#916): la fila de arriba solo reparte la
  // salud con las columnas de WiFi y uplink que existan.
  const columns = extras === 0 ? "" : extras === 1 ? "md:grid-cols-2" : "md:grid-cols-3";
  // Datos de la fila de identidad. Los de red solo cuando hay radios: un
  // switch no tiene WiFi y ahí no se afirma nada de invitados ni de IoT.
  const facts: { key: string; label: string; value: string }[] = [
    { key: "model", label: t("overview.model"), value: board?.model ?? "…" },
    { key: "firmware", label: t("overview.firmware"), value: board?.release ? `${board.release.distribution} ${board.release.version}` : "…" },
    { key: "netgrip", label: t("overview.netgrip"), value: version ?? "…" },
    { key: "uptime", label: t("system.uptime"), value: system ? fmtUptime(t, system.uptime) : "…" },
  ];
  // El SSID se lee en su columna cuando la hay. En un switch no hay columna
  // (tampoco radios), así que el campo se queda como única fuente; lo que
  // nunca puede pasar es que el SSID salga dos veces (#918).
  if (hasWifiHardware && !hasWifi) {
    facts.push({ key: "wifi", label: t("overview.mainWifi"), value: mainWifi });
  }
  // #927: IoT e invitados describen la WiFi, no el equipo, así que viven en
  // el bloque de WiFi y no en la fila de identidad. Sin probe no se pinta
  // nada: no se afirma que una red esté apagada si nadie lo ha comprobado.
  const secondaryNets = [
    iot && `${t("overview.iotWifi")}: ${iot.active ? t("overview.iotOn", { count: iot.clients }) : t("overview.iotOff")}`,
    guest && `${t("overview.guestWifi")}: ${guest.active ? t("overview.guestOn") : t("overview.guestOff")}`,
  ].filter((v): v is string => Boolean(v)).join(" · ");

  return (
    <Card index={0} id="salud" className="md:col-span-12">
      <div className={`grid gap-4 ${columns}`}>
        <div className="flex min-w-0 flex-col items-start gap-3 sm:flex-row sm:items-center sm:gap-4">
          <Gauge value={health.score} size="lg" mode="health" ariaLabel={`${t(`health.title.${role}`)}: ${health.score}`} />
          <div className="min-w-0">
            <p className="text-eyebrow text-faint mb-1">{t(`health.title.${role}`)}</p>
            {/* Estado y resumen en la misma fila (#610). */}
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <Pill tone={health.tone}>{t(health.labelKey)}</Pill>
              {health.reasons.length === 0 ? (
                <p className="text-body">{t("health.allGood")}</p>
              ) : (
                <p className="text-body">
                  {visibleReasons.length === 0
                    ? t("health.allDismissed")
                    : t("health.issues", { count: visibleReasons.length })}
                </p>
              )}
            </div>
            {visibleReasons.length > 0 && (
              <div className="mt-2 flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  onClick={() => setReasonsOpen(true)}
                  aria-haspopup="dialog"
                  className="inline-flex items-center gap-1.5 rounded-full border border-border bg-surface-2 px-2.5 py-1 text-small text-secondary transition-colors hover:border-accent hover:text-accent ring-focus"
                >
                  <AlertTriangle
                    size={14}
                    aria-hidden="true"
                    className={health.tone === "danger" ? "text-danger" : "text-warn"}
                  />
                  {t("health.issuesShort", { count: visibleReasons.length })}
                </button>
                {dismissed.length > 0 && (
                  <button type="button" onClick={showReasons}
                    className="text-caption text-muted underline-offset-2 hover:text-accent hover:underline ring-focus rounded-sm">
                    {t("health.showDismissed")}
                  </button>
                )}
              </div>
            )}
            {visibleReasons.length === 0 && dismissed.length > 0 && (
              <div className="mt-2">
                <button type="button" onClick={showReasons}
                  className="text-caption text-muted underline-offset-2 hover:text-accent hover:underline ring-focus rounded-sm">
                  {t("health.showDismissed")}
                </button>
              </div>
            )}

            <Modal open={reasonsOpen} onClose={() => setReasonsOpen(false)} title={t("health.reasonsTitle")}>
              <ul className="flex flex-col divide-y divide-border/60">
                {visibleReasons.map((r) => {
                  // `?? {}` y no `r.params` a secas: HealthReason.params es
                  // opcional, y ninguna sobrecarga de TFunction acepta
                  // `undefined` explicito como segundo argumento. Para i18next
                  // un objeto vacio y no pasar opciones son lo mismo.
                  const label = t(`health.reasons.${r.key}`, r.params ?? {});
                  return (
                    <li key={r.key} className="flex items-start gap-1 py-2 first:pt-0 last:pb-0">
                      <button
                        type="button"
                        onClick={() => { go(r.page, r.anchor); setReasonsOpen(false); }}
                        className="min-w-0 flex-1 rounded-sm text-left text-small text-text hover:text-accent ring-focus"
                      >
                        {label}
                      </button>
                      <button
                        type="button"
                        aria-label={t("health.dismiss", { reason: label })}
                        title={t("health.dismiss", { reason: label })}
                        onClick={() => hideReason(r.key)}
                        className="shrink-0 rounded-sm p-1 text-faint hover:text-text ring-focus"
                      >
                        <X size={14} aria-hidden="true" />
                      </button>
                    </li>
                  );
                })}
              </ul>
              <p className="mt-3 text-caption text-muted">{t("health.reasonsHint")}</p>
            </Modal>
          </div>
        </div>

        {hasWifi && (
          <div className="min-w-0 border-t border-border pt-4 md:border-l md:border-t-0 md:pl-5 md:pt-0">
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-small font-medium text-muted">
                <Wifi size={15} aria-hidden="true" />
                {t("overview.wifiStatus")}
              </span>
              <Pill tone={emitting ? "ok" : "muted"} live={emitting}>
                {emitting ? t("wifi.broadcasting") : t("wifi.bandOff")}
              </Pill>
            </div>
            <p className="stat-md mt-2 truncate">{ssids[0] ?? "—"}</p>
            <p className="text-caption text-muted truncate">
              {emitting ? t("overview.wifiBands", { bands: bands.join(" + ") }) : t("wifi.bandOffHint")}
            </p>
            {/* #927: las redes que cuelgan de esta WiFi van con ella. */}
            {secondaryNets && (
              <p className="text-caption text-muted truncate">{secondaryNets}</p>
            )}
            <p className="mt-2 flex flex-wrap items-center gap-x-2 text-small">
              <span>{t("wifi.devices", { count: wifiClients })}</span>
              <button type="button" onClick={() => onNavigate("wifi")}
                className="text-accent hover:text-accent-hover ring-focus rounded-sm">
                {t("clients.open")} →
              </button>
            </p>
          </div>
        )}

        {hasUplink && (
          <div id="uplink" className="min-w-0 border-t border-border pt-4 md:border-l md:border-t-0 md:pl-5 md:pt-0">
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-small font-medium text-muted">
                <Cable size={15} aria-hidden="true" />
                {t("overview.uplink")}
              </span>
              <Pill tone={uplink?.up ? "ok" : "danger"} live={!!uplink?.up}>
                {uplink ? (uplink.up ? t("overview.connected") : t("overview.down")) : t("overview.uplinkDown")}
              </Pill>
            </div>
            <p className="stat-md mt-2 truncate">
              {uplink ? (portSpeed(uplink) ? `${portLabel(uplink, role)} · ${portSpeed(uplink)}` : portLabel(uplink, role)) : "—"}
            </p>
            <p className="text-caption text-muted truncate">
              {role === "router"
                ? t("overview.routerUplink")
                : ap ? t("overview.apNoNat") : t("overview.switchRole")}
            </p>
            {uplink && uplink.devices.length > 0 && (
              <p className="mt-2 truncate text-small">
                <span className="text-muted">{t("overview.uplinkDevice")}: </span>
                {uplink.devices[0].name || uplink.devices[0].mac}
              </p>
            )}
          </div>
        )}
      </div>

      {/* Identidad del equipo (#706, #916): una fila a todo el ancho bajo el
          bloque de salud, con los datos separados por puntos. Envuelve en
          pantallas estrechas en vez de recortar. Sin tarjeta propia. */}
      <div id="equipo" className="mt-4 flex flex-wrap items-center gap-x-1.5 gap-y-1 border-t border-border pt-3 text-caption text-muted">
        {facts.map((f, i) => (
          <span key={f.key} className="min-w-0">
            {i > 0 && <span aria-hidden="true" className="text-faint">· </span>}
            <span className="text-faint">{f.label}:</span>{" "}
            <span className="text-text">{f.value}</span>
          </span>
        ))}
      </div>
    </Card>
  );
}

/* ══════════════ Fila 1 — El enlace (Internet + velocidad) §3 ══════════════ */

/** Etiqueta pequeña sobre el dato, dentro de la fila del enlace (#610). */
function WanItem({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0">
      <p className="text-eyebrow text-faint">{label}</p>
      <p className="text-body font-mono pii break-all">{value}</p>
    </div>
  );
}

/**
 * El enlace, en una sola tarjeta (#927). La conexión (IP, puerta de enlace,
 * DNS, tiempo conectado) y la velocidad de la línea (última medida con su
 * hora y su origen, la contratada y el botón de medir) son el mismo tema: el
 * cable que sale a Internet. Sin configuración dentro: eso vive en
 * Ajustes > Diagnóstico.
 *
 * Se conservan las dos anclas que ya existían: la tarjeta es `internet` y el
 * bloque de la medida `velocidad`, para que nada que apunte a ellas se rompa.
 */
export function UplinkCard({ wan, mode, index = 1 }: { wan?: WanStatus; mode?: ModeProbe; index?: number }) {
  const { t } = useTranslation();
  const speed = useSpeedtest();
  const ap = mode?.mode === "ap" || !wan?.present;
  return (
    <Card index={index} id="internet" className="md:col-span-12"
      title={oneLine(t("overview.internet"))} icon={Globe} help="internet"
      status={wan && (
        ap
          ? <Pill tone="muted">{t("overview.apMode")}</Pill>
          : <Pill tone={wan.up ? "ok" : "danger"}>{wan.up ? t("overview.connected") : t("overview.down")}</Pill>
      )}
      action={speed.probe?.running ? <Pill tone="warn" live>{t("speedtest.running")}</Pill> : undefined}>
      {!wan ? <SkeletonRows rows={2} /> : ap ? (
        <p className="text-small text-muted">{t("wan.absent")}</p>
      ) : (
        <>
          {!wan.up && <Banner tone="danger" className="mb-3">{t("overview.wanDown")}</Banner>}
          {/* Los cuatro datos del enlace repartidos a lo ancho (#1008): dos
              columnas en el móvil y cuatro en escritorio, todas del mismo
              peso. Antes se apiñaban a la izquierda y la IP destacaba dos
              escalones sobre el resto. */}
          <div className="grid grid-cols-2 gap-x-6 gap-y-3 sm:grid-cols-4">
            {wan.up && (wan.ipv4.length > 0 || (wan.ipv6?.length ?? 0) > 0) && (
              <div className="min-w-0">
                <p className="text-eyebrow text-faint">{t("wan.ip")}</p>
                {wan.ipv4.length > 0 && (
                  <p className="stat-md font-mono pii break-all">{wan.ipv4[0]}</p>
                )}
                {wan.ipv6 && wan.ipv6.length > 0 && (
                  <p className="stat-md font-mono pii break-all mt-0.5">{wan.ipv6[0]}</p>
                )}
              </div>
            )}
            <WanItem label={t("wan.gateway")} value={wan.gateway ?? "—"} />
            <WanItem label={t("wan.dns")} value={(wan.dns ?? []).join("  ") || "—"} />
            {wan.up && (
              <WanItem label={t("wan.uptimeLabel")} value={fmtUptime(t, wan.uptime)} />
            )}
          </div>
          {/* La línea declarada y su última medida, en la misma tarjeta y con
              su propio ancla. */}
          <section id="velocidad" className="mt-4 border-t border-border pt-3">
            <SpeedtestBody state={speed} />
          </section>
        </>
      )}
    </Card>
  );
}

/* ══════════════ Recursos: CPU, memoria y flash en una tarjeta ══════════════ */

/**
 * What the CPU is doing, core by core.
 *
 * A single average is the wrong number on a router: receive processing is
 * pinned to whichever core takes the NIC interrupt, so the box can be at
 * its routing ceiling with one core saturated and three idle. The panel
 * leads with the busiest core, and shows the counters that say whether the
 * network path is keeping up. Memory and storage sit beside it because they
 * describe the same device and belong to the same card.
 */
export function ResourcesCard({ system, index = 1, onNavigate }: {
  system?: SystemInfo;
  index?: number;
  onNavigate?: (page: string, anchor?: string) => void;
}) {
  const { t } = useTranslation();
  const [cpu, setCpu] = useState<CPUProbe>();
  const [detail, setDetail] = useState<"cpu" | "memory" | "flash">();

  useEffect(() => {
    const load = () => api.cpu().then(setCpu).catch(() => {});
    void load();
    const id = setInterval(() => { void load(); }, 5000);
    return () => clearInterval(id);
  }, []);

  const ready = cpu && !cpu.warming && cpu.cores.length > 0;
  const losing = (cpu?.cores ?? []).filter((c) => c.dropped_rate > 0 || c.squeezed_rate > 0);
  const used = system ? system.memory.total - system.memory.available : 0;
  const memPct = system ? Math.round((used / system.memory.total) * 100) : 0;
  const freePct = system ? Math.round((system.root.free / system.root.total) * 100) : 0;
  const flashTone = freePct <= 10 ? "danger" : freePct <= 20 ? "warn" : "ok";
  // /tmp is tmpfs (RAM) on OpenWrt, so its usage is real memory pressure
  // (#1183). The warning threshold belongs to the backend (`warning`); here we
  // only mirror that boolean and compute the percentage for the bar.
  const tmpfs = system?.tmpfs;
  const tmpfsUsedPct = tmpfs && tmpfs.total > 0 ? Math.round((tmpfs.used / tmpfs.total) * 100) : 0;
  const tmpfsWarn = Boolean(tmpfs?.warning);
  const panelClass = "min-w-0 border-t border-border pt-4 first:border-t-0 first:pt-0 md:border-l md:border-t-0 md:pl-5 md:pt-0 md:first:border-l-0 md:first:pl-0";

  return (
    <Card index={index} id="recursos" title={oneLine(t("overview.resources"))} icon={Cpu} iconTone="muted">
      <div className="grid gap-4 md:grid-cols-3">
        <div className={panelClass}>
          <div className="flex items-center justify-between gap-2">
            <h3 className="inline-flex items-center gap-1.5 text-small font-medium text-muted">
              <Cpu size={15} aria-hidden="true" />
              {t("overview.cpu")}
            </h3>
            <button type="button" onClick={() => setDetail("cpu")} aria-label={t("overview.cpuExpand")}
              className="text-muted hover:text-text ring-focus rounded-sm">
              <Maximize2 size={14} />
            </button>
          </div>
          {!ready ? <SkeletonRows rows={1} /> : (
            <>
              <div className="mt-2 flex items-center gap-4">
                <Gauge value={Math.round(cpu!.busiest_pct)} size="sm" mode="consumption"
                  ariaLabel={`${t("overview.cpuBusiest")} ${cpu!.busiest_pct}%`} />
                <div className="min-w-0">
                  <p className="stat-md">{cpu!.busiest_pct}%</p>
                  <p className="text-caption text-muted mt-1">
                    {t("overview.cpuBusiest")} · {t("overview.cpuAverage", { pct: cpu!.usage_pct })}
                  </p>
                  {/* #927: la carga media es el dato del motivo "va muy
                      cargado". Sin ella, el chip llevaba a una tarjeta que no
                      explicaba nada de lo que avisaba. */}
                  {cpu!.load?.length > 0 && (
                    <p className="text-caption text-muted mt-0.5">
                      {t("overview.cpuLoad", { load: cpu!.load[0].toFixed(2) })}
                    </p>
                  )}
                </div>
              </div>
              {losing.length > 0 && (
                <Banner tone="warn" className="mt-3">
                  {t("overview.cpuDropping", {
                    cores: losing.map((c) => c.idx).join(", "),
                    pps: Math.round(losing.reduce((a, c) => a + c.dropped_rate, 0)),
                  })}
                </Banner>
              )}
              {/* #1439: a fan only shows up here when it is stuck or the chip
                  reports a fault. Speed and duty belong to the thermal page,
                  which this links to, instead of being mirrored on a card
                  that refreshes on its own clock. */}
              {cpu!.fan && (
                <Banner tone="danger" className="mt-3">
                  <span>
                    {cpu!.fan.state === "fault"
                      ? t("overview.fanFault", { chip: cpu!.fan.chip })
                      : t("overview.fanStuck", {
                        chip: cpu!.fan.chip,
                        pct: cpu!.fan.pwm_pct ?? 0,
                      })}
                  </span>
                  {onNavigate && (
                    <button type="button" onClick={() => onNavigate("thermal")}
                      className="ml-1 underline underline-offset-2 ring-focus rounded-sm">
                      {t("overview.fanOpenThermal")}
                    </button>
                  )}
                </Banner>
              )}
            </>
          )}
        </div>

        <div className={panelClass}>
          <div className="flex items-center justify-between gap-2">
            <h3 className="inline-flex items-center gap-1.5 text-small font-medium text-muted">
              <MemoryStick size={15} aria-hidden="true" />
              {t("overview.memory")}
            </h3>
            <button type="button" onClick={() => setDetail("memory")} aria-label={t("overview.memExpand")}
              className="text-muted hover:text-text ring-focus rounded-sm">
              <Maximize2 size={14} />
            </button>
          </div>
          {!system ? <SkeletonRows rows={1} /> : (
            <div className="mt-2 flex items-center gap-4">
              <Gauge value={memPct} size="sm" mode="consumption" ariaLabel={`${t("overview.memory")} ${memPct}%`} />
              <div className="min-w-0">
                <p className="stat-md">{fmtMB(used)} / {fmtMB(system.memory.total)}</p>
                <p className="text-caption text-muted mt-1">{t("overview.memByProc")}</p>
              </div>
            </div>
          )}
          {tmpfs && tmpfs.total > 0 && (
            <div className="mt-3">
              <div className="flex items-center gap-3 text-caption">
                <span className="w-16 shrink-0 text-muted">{t("overview.tmpfs")}</span>
                <div className="h-2 flex-1 rounded-full bg-surface-2 overflow-hidden">
                  <div
                    className={`h-full rounded-full ${tmpfsWarn ? "bg-warn" : "bg-accent"}`}
                    style={{ width: `${Math.min(100, tmpfsUsedPct)}%` }}
                  />
                </div>
                <span className="w-9 text-right text-faint" style={{ fontVariantNumeric: "tabular-nums" }}>
                  {tmpfsUsedPct}%
                </span>
              </div>
              {tmpfsWarn && (
                <Banner tone="warn" className="mt-2">{t("overview.tmpfsWarn", { pct: tmpfsUsedPct })}</Banner>
              )}
            </div>
          )}
        </div>

        <div className={panelClass}>
          <div className="flex items-center justify-between gap-2">
            <h3 className="inline-flex items-center gap-1.5 text-small font-medium text-muted">
              <HardDrive size={15} aria-hidden="true" />
              {t("overview.flash")}
            </h3>
            <button type="button" onClick={() => setDetail("flash")} aria-label={t("overview.flashExpand")}
              className="text-muted hover:text-text ring-focus rounded-sm">
              <Maximize2 size={14} />
            </button>
          </div>
          {!system ? <SkeletonRows rows={1} /> : (
            <div className="mt-2 flex items-center gap-4">
              <Gauge value={freePct} size="sm" tone={flashTone} ariaLabel={`${t("overview.flash")} ${freePct}%`} />
              <p className="stat-md min-w-0">
                {t("overview.flashFree", {
                  free: fmtMB(system.root.free * 1024),
                  total: fmtMB(system.root.total * 1024),
                })}
              </p>
            </div>
          )}
        </div>
      </div>

      <CpuDetailModal open={detail === "cpu"} onClose={() => setDetail(undefined)} />
      <MemoryDetailModal system={system} open={detail === "memory"} onClose={() => setDetail(undefined)} />
      <FlashDetailModal system={system} open={detail === "flash"} onClose={() => setDetail(undefined)} />
    </Card>
  );
}

/* ══════════════ Fila 2 — Tráfico §4 ══════════════ */

type Sample = { ts: number; rates: Record<string, { rx: number; tx: number }> };
const MAX_SAMPLES = 60;

/** Ventanas de la tarjeta de tráfico: directo (counters) o histórico. */
type TrafficMode = "live" | "1h" | "24h" | "7d" | "30d";

function ifaceLabel(t: TFunction, name: string): string {
  if (name === "br-lan" || name.startsWith("br-")) return t("traffic.iface.lan");
  if (name === "eth0" || name === "wan" || name.startsWith("pppoe")) return t("traffic.iface.internet");
  if (name.startsWith("wlan") || name.startsWith("phy")) return t("traffic.iface.wifi");
  return name;
}

export function LiveTrafficCard() {
  const { t } = useTranslation();
  const [samples, setSamples] = useState<Sample[]>();
  const [selected, setSelected] = useState<string>();
  const [failed, setFailed] = useState(false);
  const prev = useRef<{ counters: IfaceCounters[]; ts: number }>(undefined);
  const [mode, setMode] = useState<TrafficMode>("live");
  const [entries, setEntries] = useState<HistoryEntry[]>();
  // Ventanas de más de un día: llegan del anillo grueso del servidor (#1283),
  // que las pliega desde las mismas muestras. Se piden al cambiar de ventana.
  const [coarse, setCoarse] = useState<{ window: string; entries: HistoryEntry[] }>();
  const [histFailed, setHistFailed] = useState(false);

  const poll = useCallback(async () => {
    try {
      const next = await api.netdev();
      const before = prev.current;
      if (before) {
        const dt = (next.ts - before.ts) / 1000;
        const rates: Sample["rates"] = {};
        for (const c of next.counters) {
          const old = before.counters.find((o) => o.name === c.name);
          if (old && dt > 0) {
            rates[c.name] = {
              rx: Math.max(0, (c.rx_bytes - old.rx_bytes) / dt),
              tx: Math.max(0, (c.tx_bytes - old.tx_bytes) / dt),
            };
          }
        }
        setSamples((s) => [...(s ?? []).slice(-MAX_SAMPLES + 1), { ts: next.ts, rates }]);
      }
      prev.current = next;
      setFailed(false);
    } catch {
      // error parcial §8: solo si nunca llegaron datos; con datos, se conservan
      if (!prev.current) setFailed(true);
    }

  }, []);

  // Muestreo rápido al montar (600ms) hasta tener tres muestras; después el
  // ritmo tranquilo de 2s. Así la gráfica arranca enseguida en vez de
  // esperar dos intervalos completos. Se usa un timeout encadenado (no un
  // intervalo fijo) para no solapar polls si el router tarda en responder.
  const samplesRef = useRef<Sample[]>(undefined);
  useEffect(() => { samplesRef.current = samples; }, [samples]);
  useEffect(() => {
    let cancelled = false;
    let timer: number | undefined;
    const tick = async () => {
      await poll();
      if (cancelled) return;
      const n = samplesRef.current?.length ?? 0;
      timer = window.setTimeout(() => { void tick(); }, n >= 3 ? 2000 : 600);
    };
    void tick();
    return () => { cancelled = true; clearTimeout(timer); };

  }, [poll]);

  const loadHistory = useCallback(() => {
    api.history()
      .then((r) => { setEntries(r.entries ?? []); setHistFailed(false); })
      .catch(() => setHistFailed(true));
  }, []);

  useEffect(() => {
    if (mode === "live") return;
    loadHistory();
    const id = setInterval(loadHistory, 60000);
    return () => clearInterval(id);
  }, [mode, loadHistory]);

  useEffect(() => {
    if (mode !== "7d" && mode !== "30d") return;
    let cancelled = false;
    api.history(mode)
      .then((r) => { if (!cancelled) setCoarse({ window: mode, entries: r.entries ?? [] }); })
      .catch(() => { if (!cancelled) setHistFailed(true); });
    return () => { cancelled = true; };
  }, [mode]);

  const ifaces = useMemo(() => {
    const last = samples?.[samples.length - 1];
    return last ? Object.keys(last.rates) : [];
  }, [samples]);

  const active = selected && ifaces.includes(selected) ? selected
    : ifaces.includes("br-lan") ? "br-lan" : ifaces[0];

  const rxSeries = samples?.map((s) => s.rates[active]?.rx ?? 0) ?? [];
  const txSeries = samples?.map((s) => s.rates[active]?.tx ?? 0) ?? [];
  const rxNow = rxSeries[rxSeries.length - 1] ?? 0;
  const txNow = txSeries[txSeries.length - 1] ?? 0;
  const peak = Math.max(...rxSeries, ...txSeries, 0);
  const avg = rxSeries.length ? rxSeries.reduce((a, b) => a + b, 0) / rxSeries.length : 0;
  const total = rxSeries.reduce((a, b) => a + b, 0) * 2 + txSeries.reduce((a, b) => a + b, 0) * 2; // ×dt(2s)

  // Histórico: mismos deltas de bytes por muestra que antes en la tarjeta de
  // 24h, ahora recortado a la ventana elegida (1h o 24h completas).
  const historyModel = useMemo(() => {
    if (mode === "live") return null;
    const long = mode === "7d" || mode === "30d";
    const source = long ? (coarse?.window === mode ? coarse.entries : undefined) : entries;
    if (!source || source.length < 2) return null;
    const cutoff = mode === "1h" ? source[source.length - 1].ts - 3600 : 0;
    const slice = source.filter((e) => e.ts >= cutoff);
    if (slice.length < 2) return null;
    const deltas = slice.slice(1).map((e, i) => {
      const dt = Math.max(1, e.ts - slice[i].ts);
      return { ts: e.ts, rx: Math.max(0, (e.rx - slice[i].rx) / dt), tx: Math.max(0, (e.tx - slice[i].tx) / dt), rxBytes: Math.max(0, e.rx - slice[i].rx), txBytes: Math.max(0, e.tx - slice[i].tx) };
    });
    const totalDown = deltas.reduce((a, d) => a + d.rxBytes, 0);
    const totalUp = deltas.reduce((a, d) => a + d.txBytes, 0);
    const peak = deltas.reduce((m, d) => (d.rx > m.rx ? d : m), deltas[0]);
    return { deltas, totalDown, totalUp, peak };
  }, [entries, coarse, mode]);

  return (
    <Card index={2} className="md:col-span-8"
      title={oneLine(t("overview.trafficLive"))} icon={Activity} iconTone="teal"
      action={mode === "live" && samples && samples.length > 1 ? <Pill tone="danger" live>{t("overview.live")}</Pill> : undefined}>
      {mode !== "live" ? (
        histFailed ? (
          <EmptyState small title={t("common.loadError")}
            illustration={<CloudOff size={24} />}
            action={<Button variant="secondary" size="sm" onClick={loadHistory}>{t("common.retry")}</Button>} />
        ) : !historyModel ? (
          <SkeletonChart height={200} />
        ) : (
          <>
            {/* Controles y cifras en una sola fila; debajo, la gráfica (#610). */}
            <div className="mb-2 flex flex-wrap items-center gap-x-4 gap-y-2">
              <SegmentedControl size="sm" ariaLabel={t("overview.trafficRange")}
                options={[
                  { value: "1h" as const, label: t("history.range1h") },
                  { value: "24h" as const, label: t("history.range24h") },
                  { value: "7d" as const, label: t("history.range7d") },
                  { value: "30d" as const, label: t("history.range30d") },
                ]}
                value={mode} onChange={setMode} />
              {/* Volver al directo desde el histórico. Fuera del segmentado
                  porque la guía del componente es de 4 segmentos como mucho
                  y las ventanas ya son cuatro (#1283). */}
              <Button variant="ghost" size="sm" onClick={() => setMode("live")}>
                <Activity size={14} aria-hidden="true" /> {t("overview.trafficModeLive")}
              </Button>
              <div className="ml-auto flex flex-wrap items-center gap-x-4 gap-y-1">
                <span className="stat-md inline-flex items-center gap-1 text-ok">
                  <ArrowDown size={16} aria-hidden="true" /> {fmtBytes(historyModel.totalDown)}
                </span>
                <span className="stat-md inline-flex items-center gap-1 text-accent">
                  <ArrowUp size={16} aria-hidden="true" /> {fmtBytes(historyModel.totalUp)}
                </span>
                <span className="text-caption text-muted">
                  {t("history.peakAt", { rate: fmtRate(historyModel.peak.rx), time: mode === "7d" || mode === "30d" ? fmtDate(historyModel.peak.ts) : fmtTime(historyModel.peak.ts) })}
                </span>
              </div>
            </div>
            <AreaChart
              rx={historyModel.deltas.map((d) => d.rx)}
              tx={historyModel.deltas.map((d) => d.tx)}
              height={200}
              xLabels={historyModel.deltas.map((d) => (mode === "7d" || mode === "30d" ? fmtDate(d.ts) : fmtTime(d.ts)))}
              ariaLabel={`${t("overview.trafficLive")}: ${fmtBytes(historyModel.totalDown)} ↓, ${fmtBytes(historyModel.totalUp)} ↑`}
            />
          </>
        )
      ) : failed ? (
        <EmptyState small title={t("common.loadError")}
          illustration={<CloudOff size={24} />}
          action={<Button variant="secondary" size="sm" onClick={poll}>{t("common.retry")}</Button>} />
      ) : (
        <>
          {/* Controles, tasas y resumen en una sola fila; debajo, la gráfica (#610). */}
          <div className="mb-2 flex flex-wrap items-center gap-x-3 gap-y-2">
            <SegmentedControl size="sm" ariaLabel={t("overview.trafficRange")}
              options={[
                { value: "1h" as const, label: t("history.range1h") },
                { value: "24h" as const, label: t("history.range24h") },
                { value: "7d" as const, label: t("history.range7d") },
                { value: "30d" as const, label: t("history.range30d") },
              ]}
              value={mode} onChange={setMode} />
            {samples && samples.length >= 2 && (
              <>
                <SegmentedControl
                  ariaLabel={t("traffic.title")}
                  options={ifaces.slice(0, 4).map((name) => ({ value: name, label: ifaceLabel(t, name) }))}
                  value={active}
                  onChange={setSelected}
                />
                <div className="ml-auto flex flex-wrap items-center gap-x-4 gap-y-1">
                  <span className="stat-md inline-flex items-center gap-1 text-ok">
                    <ArrowDown size={16} aria-hidden="true" /> {fmtRate(rxNow)}
                  </span>
                  <span className="stat-md inline-flex items-center gap-1 text-accent">
                    <ArrowUp size={16} aria-hidden="true" /> {fmtRate(txNow)}
                  </span>
                  <span className="text-caption text-muted">
                    {t("traffic.peak")} {fmtRate(peak)} · {t("traffic.avg")} {fmtRate(avg)} · {t("traffic.total")} {fmtBytes(total)}
                  </span>
                </div>
              </>
            )}
          </div>
          {!samples || samples.length < 2 ? (
            <div className="flex items-center justify-center gap-2 text-muted" style={{ height: 200 }}>
              <Activity size={14} aria-hidden="true" />
              <span className="text-caption">{t("overview.liveCollecting")}</span>
            </div>
          ) : (
            <AreaChart rx={rxSeries} tx={txSeries} height={200} live
              ariaLabel={`${t("overview.trafficLive")}: ${fmtRate(rxNow)} ↓, ${t("traffic.peak")} ${fmtRate(peak)}`} />
          )}
        </>
      )}
    </Card>
  );
}

/** Orden estable de las bandas; las desconocidas van al final. */
const BAND_ORDER = ["2g", "5g", "6g", "60g"];

function bandName(t: TFunction, band: string): string {
  if (band === "other") return t("overview.unknownBand");
  if (band === "2g" || band === "5g" || band === "6g" || band === "60g") return t(bandLabelKey(band));
  return band;
}

/**
 * Cuántos equipos hay por cada forma de llegar a la red (#610): cableados y
 * una cuenta por banda de radio. La banda de un cliente Wi-Fi se resuelve
 * por su interfaz contra el probe de radios, así que un 6 GHz o un 60 GHz
 * no se confunden con 2,4 GHz como hacía el tipo genérico del cliente.
 */
function countByBand(clients: Client[], wireless?: WirelessRadio[]): { wired: number; bands: { band: string; count: number }[] } {
  const bandOfIface = new Map<string, string>();
  const present = new Set<string>();
  for (const radio of wireless ?? []) {
    for (const iface of radio.interfaces) {
      bandOfIface.set(iface.ifname, radio.band);
      if (radio.up && !iface.disabled) present.add(radio.band);
    }
  }

  let wired = 0;
  const counts = new Map<string, number>();
  for (const c of clients) {
    // A wireless client of another node reaches this router over the wire,
    // but it is not wired (#1243): it counts on its band.
    if (c.type === "cable" && c.via !== "wireless-ap") {
      wired++;
      continue;
    }
    const band = (c.iface && bandOfIface.get(c.iface))
      || (c.via_band && c.via === "wireless-ap" ? c.via_band : undefined)
      || (c.type === "wifi5" ? "5g" : c.type === "wifi6" ? "6g" : c.type === "wifi24" ? "2g" : "other");
    counts.set(band, (counts.get(band) ?? 0) + 1);
    present.add(band);
  }

  const bands = [...present].sort((a, b) => {
    const ia = BAND_ORDER.indexOf(a);
    const ib = BAND_ORDER.indexOf(b);
    if (ia !== -1 || ib !== -1) return (ia === -1 ? BAND_ORDER.length : ia) - (ib === -1 ? BAND_ORDER.length : ib);
    return a.localeCompare(b);
  });
  return { wired, bands: bands.map((band) => ({ band, count: counts.get(band) ?? 0 })) };
}

export function ClientsCard({ onNavigate, wireless, role = "router", className = "md:col-span-12" }: {
  onNavigate: (p: string) => void;
  wireless?: WirelessRadio[];
  /** Un AP no lista cableados (su FDB no es la del gateway): sin chip. */
  role?: "router" | "ap" | "switch";
  /** Clase de layout conservada para compatibilidad con las composiciones
   *  anteriores; el Resumen actual apila todas las tarjetas (#598). */
  className?: string;
}) {
  const { t } = useTranslation();
  const [clients, setClients] = useState<Client[]>();

  const load = useCallback(async () => {
    const r = await api.clients();
    setClients(r.clients);
  }, []);

  useEffect(() => {
    load().catch(() => {});
    const id = window.setInterval(() => { void load().catch(() => {}); }, 3000);
    return () => clearInterval(id);
  }, [load]);

  const online = clients?.length ?? 0;
  const counts = useMemo(() => countByBand(clients ?? [], wireless), [clients, wireless]);
  return (
    <Card index={4} className={`${className}`}
      title={oneLine(t("overview.devices"))} icon={Smartphone} iconTone="teal"
      action={clients && (
        <span className="hidden items-center gap-3 sm:flex">
          <Pill tone="muted" live>{t("overview.online", { count: online })}</Pill>
          <button type="button" onClick={() => onNavigate("clients")}
            className="text-small text-accent hover:text-accent-hover ring-focus rounded-sm">
            {t("clients.open")} →
          </button>
        </span>
      )}>
      {!clients ? <SkeletonRows rows={2} /> : clients.length === 0 ? (
        <EmptyState small illustration={<IlluDevices size={120} />} title={t("overview.devicesEmpty")} />
      ) : (
        <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
          {role !== "ap" && (
            <span className="inline-flex items-center gap-2">
              <Cable size={15} className="text-muted" aria-hidden="true" />
              <span className="stat-md">{counts.wired}</span>
              <span className="text-caption text-muted">{t("overview.wired", { count: counts.wired })}</span>
            </span>
          )}
          {counts.bands.map(({ band, count }) => (
            <span key={band} className="inline-flex items-center gap-2">
              <Wifi size={15} className="text-muted" aria-hidden="true" />
              <span className="stat-md">{count}</span>
              <span className="text-caption text-muted">
                {t("overview.onBand", { band: bandName(t, band) })}
              </span>
            </span>
          ))}
        </div>
      )}
    </Card>
  );
}

/* ══════════════ Fila 5 — Configuración protegida (drift) §7 ══════════════ */

export function DriftSection({ drift, onChange }: { drift?: DriftProbe; onChange: (d: DriftProbe) => void }) {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [diffOpen, setDiffOpen] = useState(false);

  const takeBaseline = async () => {
    setLoading(true);
    try {
      await api.createSnapshot();
      onChange(await api.drift());
    } catch { /* ignorado */ } finally {
      setLoading(false);
    }
  };

  if (!drift) {
    return (
      <Card index={5} id="drift" className="md:col-span-12"
        title={oneLine(t("overview.drift"))} icon={ShieldCheck} iconTone="muted" help="drift">
        <SkeletonRows rows={1} />
      </Card>
    );
  }

  return (
    <Card index={5} id="drift" className="md:col-span-12" help="drift" headerOnly
      title={oneLine(t("overview.drift"))} icon={ShieldCheck}
      iconTone={!drift.has_baseline ? "muted" : drift.changes === 0 ? "ok" : "warn"}
      action={
        <div className="flex flex-wrap items-center justify-end gap-x-3 gap-y-2">
          {!drift.has_baseline ? (
            <>
              <span className="text-small text-muted">{t("drift.noBaseline")}</span>
              <Button variant="secondary" size="sm" loading={loading} onClick={takeBaseline}>
                {t("drift.createFirst")}
              </Button>
            </>
          ) : drift.changes === 0 ? (
            <>
              <span className="text-small text-muted">{t("drift.clean")}</span>
              <span className="text-caption text-faint">{t("drift.sinceDate", { date: fmtDate(drift.snapshot_ts) })}</span>
              <Button variant="ghost" size="sm" loading={loading} onClick={takeBaseline}>{t("drift.createNow")}</Button>
            </>
          ) : (
            <>
              <span className="text-small">
                {t("drift.changes", { count: drift.changes, date: fmtDate(drift.snapshot_ts) })}
              </span>
              <Button variant="secondary" size="sm" onClick={() => setDiffOpen(true)}>{t("drift.viewChanges")}</Button>
              <Button variant="ghost" size="sm" loading={loading} onClick={takeBaseline}>{t("drift.createNow")}</Button>
            </>
          )}
        </div>
      }>
      <Modal open={diffOpen} onClose={() => setDiffOpen(false)} title={t("drift.viewChanges")} wide>
        {(drift.configs ?? []).map((cfg) => (
          <div key={cfg.config} className="mb-3 last:mb-0">
            <p className="text-small font-semibold mb-1">{cfg.config}</p>
            {cfg.order_changed ? (
              <p className="text-small text-muted">{t("drift.orderChanged")}</p>
            ) : (
              <div className="rounded-sm border border-border bg-surface-2 p-2 font-mono text-caption max-h-56 overflow-y-auto">
                {cfg.lines.map((line, i) => {
                  const head = line.section && line.section !== cfg.lines[i - 1]?.section ? line.section : undefined;
                  return (
                    <div key={i} className={i > 0 && head ? "mt-2" : undefined}>
                      {head && <p className="text-caption font-semibold text-muted">{head}</p>}
                      <div className={line.kind === "added" ? "text-ok" : "text-danger"}>
                        {line.kind === "added" ? "+" : "-"} {line.text}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        ))}
      </Modal>
    </Card>
  );
}
