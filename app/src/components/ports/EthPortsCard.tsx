import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { useTranslation } from "react-i18next";
import { Cable, Lock, Pencil, Zap } from "lucide-react";
import { api } from "../../api";
import type { EthPort, PhysPortsProbe, PortRolesProbe, SwitchPort, SwitchProbe } from "../../types";
import {
  ActionBanner, Button, Card, ConfirmDialog, EmptyState, HelpTip, Input, Pill, SkeletonRows, Toggle,
} from "../ui";
import { IlluPlug } from "../ui/illustrations";
import { useActionCycle } from "../wifi/action";
import { PhysConfigSection, SfpModuleSection } from "./PhysPortDetail";
import { PortRoleSection } from "./PortRoleSection";

/** Título de tarjeta a una línea (design-rev2 §3): ellipsis + tooltip nativo. */
function oneLine(text: string) {
  return <span className="block truncate" title={text}>{text}</span>;
}

/**
 * Chasis RJ45 de la página Puertos ethernet (#384). Cada boca es un botón:
 * al pulsarla se selecciona y bajo el chasis aparece una banda de detalle
 * con nota, estado admin y PoE (del SwitchProbe, fusionado por nombre de
 * puerto; en routers/AP sin switch aplicable solo se muestra MAC/velocidad).
 * La antigua tarjeta "Las bocas del switch" (#484) desaparece: su
 * funcionalidad vive en esta banda.
 */
export function EthPortsCard({ ports, index = 0, className = "md:col-span-2" }: {
  ports?: EthPort[];
  index?: number;
  /** Ancho de la retícula: por defecto media página (2/2); el Resumen de
   *  switch (#487) lo pasa a 12/12 para el chasis a ancho completo. */
  className?: string;
}) {
  const { t } = useTranslation();
  const [selected, setSelected] = useState<string>();
  const [probe, setProbe] = useState<SwitchProbe>();
  const [busyPort, setBusyPort] = useState<string>();
  const [editDesc, setEditDesc] = useState<{ name: string; value: string }>();
  const [confirmOff, setConfirmOff] = useState<SwitchPort>();
  const [msg, setMsg] = useState<{ tone: "ok" | "danger"; text: string }>();
  const { phase, detail, busy, run, clear } = useActionCycle();

  // Config física y SFP (#485): el modo avanzado se consulta una vez; el
  // probe de puertos fisicos se carga la primera vez que se abre el detalle
  // de una boca (52 ethtool tardan un par de segundos).
  const [phys, setPhys] = useState<PhysPortsProbe>();
  const physRequested = useRef(false);

  // Rol y MAC (#662): el probe cuesta un ethtool -P por boca, así que se pide
  // la primera vez que se abre un detalle y se reutiliza para el resto.
  const [roles, setRoles] = useState<PortRolesProbe>();
  const rolesRequested = useRef(false);
  useEffect(() => {
    if (!selected || rolesRequested.current) return;
    rolesRequested.current = true;
    api.portRoles().then(setRoles).catch(() => {});
  }, [selected]);

  // Boca de gestion (#543): badge con candado en la baldosa. Se pide de
  // forma perezosa tras montar: la deteccion (gateway -> ARP -> FDB) tarda
  // unos cientos de ms en switches densos y no debe retrasar el primer
  // pintado. Sin probe o sin deducir: no hay badge, el chasis queda igual.
  const [mgmtPort, setMgmtPort] = useState<string>();
  useEffect(() => {
    let alive = true;
    api.managementPort()
      .then((r) => { if (alive && r.port) setMgmtPort(r.port); })
      .catch(() => { /* sin dato, sin badge */ });
    return () => { alive = false; };
  }, []);

  const load = useCallback(async () => {
    try {
      setProbe(await api.switchPorts());
    } catch {
      // Sin datos de switch (router/AP) el chasis funciona igual, sin detalle.
    }
  }, []);

  // Port LEDs follow traffic, like the ones on the RJ45: the router already
  // polls /api/ethports, so two reads of the counters tell which ports moved
  // bytes since the last one. Only activity lights the LED; a quiet port stays
  // solid instead of blinking on a loop that meant nothing.
  // Light traffic is a few hundred bytes, so a delta taken at a second's
  // notice would miss almost everything and a busy router would look dead.
  // The probe that feeds this card refreshes every few seconds, so the LED
  // reports "moved since the last look": that is the window, and it needs no
  // constant.
  const lastCounters = useRef<Map<string, number>>(new Map());
  // Frame handle that clears the blinking before the next look, so the LED
  // only pulses while traffic is recent.
  const ledsOff = useRef(0);
  useEffect(() => {
    if (!ports?.length) return;
    const seen = new Map<string, number>();
    for (const p of ports) {
      if (!p.up) continue;
      seen.set(p.name, p.rx_bytes + p.tx_bytes);
    }
    // The first read is the baseline, not traffic. A counter that went
    // backwards means a reset or a new boot, and that is not traffic either.
    const moving = new Set<string>();
    for (const [name, total] of seen) {
      const before = lastCounters.current.get(name);
      if (before !== undefined && total > before) moving.add(name);
    }
    if (lastCounters.current.size === 0) {
      lastCounters.current = seen;
      return;
    }
    lastCounters.current = seen;
    // No React state update: this card is on the overview, and re-rendering
    // the whole dashboard every few seconds is not worth a blinking LED. The
    // DOM write waits for the paint: inside this effect the nodes still carry
    // the previous render, and toggling a brand new node would do nothing.
    cancelAnimationFrame(ledsOff.current);
    requestAnimationFrame(() => {
      for (const el of document.querySelectorAll<HTMLElement>("[data-led-port]")) {
        el.classList.toggle("is-active", moving.has(el.dataset.ledPort ?? ""));
      }
    });
    // Without sampling, every window would have something moving and the LED
    // would blink forever, which is exactly the decorative loop this replaces.
    // It goes off on its own unless the next look says otherwise.
    ledsOff.current = requestAnimationFrame(() => {
      ledsOff.current = requestAnimationFrame(() => {
        for (const el of document.querySelectorAll<HTMLElement>("[data-led-port]")) {
          el.classList.remove("is-active");
        }
      });
    });
    return () => {};
  }, [ports]);

  useEffect(() => { void load(); }, [load]);
  useEffect(() => {
  }, []);
  const loadPhys = useCallback(async () => {
    try { setPhys(await api.physPorts()); } catch { /* sin probe, sin bloque */ }
  }, []);
  useEffect(() => {
    if (selected && !physRequested.current) {
      physRequested.current = true;
      void loadPhys();
    }
  }, [selected, loadPhys]);

  const physByName = useMemo(() => {
    const m = new Map<string, PhysPortsProbe["ports"][number]>();
    // #534: supported/ports pueden llegar nulos desde un probe viejo o
    // incompleto; el chasis no debe caerse por un array ausente.
    if (phys?.applicable) for (const p of phys.ports ?? []) m.set(p.name, p);
    return m;
  }, [phys]);

  const sorted = useMemo(() => !ports ? [] : [...ports].sort((a, b) => {
    if (a.wan !== b.wan) return a.wan ? -1 : 1;
    return a.name.localeCompare(b.name, undefined, { numeric: true });
  }), [ports]);

  // Fusion defensiva por nombre: solo enriquece bocas que existen en ambos.
  const swByName = useMemo(() => {
    const m = new Map<string, SwitchPort>();
    if (probe?.applicable) for (const p of probe.ports) m.set(p.name, p);
    return m;
  }, [probe]);

  const selectedPort = sorted.find((p) => p.name === selected);
  const selectedSw = selectedPort ? swByName.get(selectedPort.name) : undefined;
  const selectedPhys = selectedPort ? physByName.get(selectedPort.name) : undefined;
  const selectedRole = selectedPort ? roles?.ports.find((p) => p.name === selectedPort.name) : undefined;

  const setAdmin = (port: SwitchPort, up: boolean) => {
    setBusyPort(port.name);
    void run(() => api.setSwitchPort({ name: port.name, admin_up: up })).then((res) => {
      setBusyPort(undefined);
      if (res?.status === "applied") setProbe(res.state);
    });
  };

  const togglePoe = async (port: SwitchPort) => {
    setBusyPort(port.name + "-poe"); setMsg(undefined);
    try {
      const res = await api.setSwitchPort({ name: port.name, poe_enabled: !port.poe_enabled });
      if (res.status === "applied") setProbe(res.state);
      else setMsg({ tone: "danger", text: res.error || t("fwd.failed") });
    } catch (e) {
      setMsg({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally { setBusyPort(undefined); }
  };

  const saveDesc = async () => {
    if (!editDesc) return;
    setBusyPort(editDesc.name); setMsg(undefined);
    try {
      const res = await api.setSwitchPort({ name: editDesc.name, description: editDesc.value });
      if (res.status === "applied") {
        setProbe(res.state);
        setEditDesc(undefined);
        setMsg({ tone: "ok", text: t("ports.noteSaved") });
      } else {
        setMsg({ tone: "danger", text: res.error || t("fwd.failed") });
      }
    } catch (e) {
      setMsg({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally { setBusyPort(undefined); }
  };

  const portLabel = (p: EthPort) =>
    p.wan ? "WAN" : p.name.toUpperCase().replace(/^LAN(\d+)$/, "LAN $1");
  const portSpeed = (p: EthPort) =>
    p.speed_mbps >= 1000 ? `${p.speed_mbps / 1000} Gb/s` : `${p.speed_mbps} Mb/s`;

  const macLine = (p: EthPort) =>
    `${p.devices[0]?.mac ?? ""}${p.up && p.speed_mbps > 0
      ? ` · ${p.speed_mbps >= 1000 ? `${p.speed_mbps / 1000} Gb/s` : `${p.speed_mbps} Mb/s`}`
      : ""}`;

  // #523: nivel de velocidad de una boca -> tono y número de barras del
  // chasis (8 = 1G+, 5 = 100M, 2 = 10M, 0 = sin enlace). El tono marca el
  // caso accionable: activo a velocidad reducida (ámbar) es el cable de 4
  // hilos del banner #522.
  const speedTier = (p: EthPort): { tone: "ok" | "warn" | "danger" | "off"; bars: number; label: string } => {
    if (!p.up || p.speed_mbps <= 0) return { tone: "off", bars: 0, label: "" };
    if (p.speed_mbps >= 1000) return { tone: "ok", bars: 8, label: `${p.speed_mbps >= 1000 ? `${p.speed_mbps / 1000} G` : p.speed_mbps}` };
    if (p.speed_mbps >= 100) return { tone: "warn", bars: 5, label: `${p.speed_mbps}M` };
    return { tone: "danger", bars: 2, label: `${p.speed_mbps}M` };
  };
  const tierBar = { ok: "bg-ok", warn: "bg-warn", danger: "bg-danger", off: "bg-border" } as const;
  // Same colours as the speed bars, read by the LED halo through --led.
  const LED_COLOR = { ok: "var(--color-ok)", warn: "var(--color-warn)", danger: "var(--color-danger)", off: "var(--color-border-strong)" } as const;

  return (
    <Card index={index} id="puertos" className={className}
      title={oneLine(t("overview.ports"))} icon={Cable} iconTone="teal"
      action={
        <span className="flex items-center gap-2">
          {/* Uso del chasis en la misma fila del título (#610). */}
          {sorted.length > 0 && (
            <span className="text-caption text-muted">
              {t("ports.inUse", { used: sorted.filter((p) => p.up).length, total: sorted.length })}
            </span>
          )}
          <HelpTip title={t("overview.ports")} body={t("ports.legendHelp")} />
        </span>
      }>
      {!ports ? <SkeletonRows rows={3} /> : sorted.length === 0 ? (
        <EmptyState small illustration={<IlluPlug size={120} />} title={t("overview.portsEmpty")} />
      ) : (
        <>
          {/* chasis (#523): boca + barras de velocidad + badge PoE +
              etiqueta + dispositivo; bajo el chasis, leyenda de estados. */}
          <div className="flex flex-wrap gap-x-3 gap-y-4 rounded-md border border-border bg-surface-2 px-3 py-3">
            {sorted.map((p) => {
              const swp = swByName.get(p.name);
              const adminDown = swp ? !swp.admin_up : false;
              const label = portLabel(p);
              const device = !p.up ? t("ports.free")
                : p.devices.length === 1 ? p.devices[0].name || p.devices[0].mac
                : p.devices.length > 1 ? t("ports.unmanagedN", { count: p.devices.length })
                : t("ports.busy");
              const tier = speedTier(p);
              const isMgmt = mgmtPort === p.name;
              const led = adminDown ? "bg-danger"
                : !p.up ? "bg-border-strong"
                : tier.tone === "ok" ? "bg-ok" : tier.tone === "warn" ? "bg-warn" : "bg-danger";
              return (
                <button key={p.name} type="button"
                  onClick={() => setSelected(selected === p.name ? undefined : p.name)}
                  aria-label={`${label}${p.up ? ` · ${portSpeed(p)} · ${device}` : ` · ${t("ports.free")}`}${isMgmt ? ` · ${t("ports.legendMgmt")}` : ""}`}
                  className={`group relative flex w-[68px] flex-col items-center gap-0.5 rounded-sm px-1 py-1 ring-focus transition-colors hover:bg-surface
                    ${selected === p.name ? "bg-surface shadow-card" : ""}`}>
                  {/* LEDs como en un RJ45 real: uno a cada extremo, alineados
                      con los bordes del icono (mismo w-10), no de la baldosa.
                      El badge PoE va en la esquina del icono. */}
                  <span className="flex w-10 items-center justify-between px-1" aria-hidden="true">
                    <span className={`h-1.5 w-1.5 rounded-full ${led}`} />
                    {/* Activity LED: breathes while the port is up and blinks
                        with traffic, like the physical one. The link LED on
                        the left keeps its steady colour. */}
                    <span data-led-port={p.name}
                      style={{ "--led": LED_COLOR[tier.tone] } as CSSProperties}
                      className={`h-1.5 w-1.5 rounded-full ${led} ${p.up ? "led-activity" : ""}`} />
                  </span>
                  <span className={`relative h-10 w-10 rounded-sm border-2 ${p.up ? "border-border-strong bg-surface" : "border-border bg-surface-2"}`} aria-hidden="true">
                    <span className="absolute inset-x-[6px] top-[4px] flex justify-between">
                      {Array.from({ length: 6 }).map((_, i) => (
                        <span key={i} className={`h-2 w-[2px] rounded-full ${p.up ? "bg-warn/70" : "bg-border"}`} />
                      ))}
                    </span>
                    <span className="absolute inset-x-[5px] bottom-[4px] h-[14px] rounded-[3px] border border-border bg-bg" />
                    {swp?.poe_supported && (
                      <Zap size={11} strokeWidth={2.5}
                        aria-label={t("ports.legendPoe")}
                        className={`absolute -top-1.5 -right-1.5 rounded-full bg-surface-2 p-px ${swp.poe_enabled ? "text-warn" : "text-faint"}`} />
                    )}
                    {/* Boca de gestion: el puerto por el que se alcanza
                        este panel; no tocarla a ciegas con espejo/rate/STP.
                        Esquina opuesta al badge PoE (#543). */}
                    {isMgmt && (
                      <Lock size={11} strokeWidth={2.5}
                        aria-label={t("ports.legendMgmt")}
                        className="absolute -top-1.5 -left-1.5 rounded-full bg-surface-2 p-px text-accent" />
                    )}
                  </span>
                  {/* Barras de velocidad: cuántas van encendidas y en qué
                      color dicen el nivel de un vistazo (tipo señal). */}
                  <span className="flex items-end gap-[2px] h-3" aria-hidden="true">
                    {Array.from({ length: 8 }).map((_, i) => (
                      <span key={i} style={{ height: `${4 + i}px` }}
                        className={`w-[3px] rounded-full ${i < tier.bars ? tierBar[tier.tone] : "bg-border/60"}`} />
                    ))}
                  </span>
                  <span className="flex items-baseline justify-center gap-1 whitespace-nowrap leading-none">
                    <span className={`text-[10px] font-semibold font-mono tracking-wide ${p.wan ? "text-accent" : "text-muted"}`}>
                      {label}
                    </span>
                    {tier.label && (
                      <span className={`text-[10px] font-bold font-mono ${
                        tier.tone === "ok" ? "text-ok" : tier.tone === "warn" ? "text-warn" : "text-danger"
                      }`}>
                        {tier.label}
                      </span>
                    )}
                  </span>
                  <span role="tooltip"
                    className="pointer-events-none absolute bottom-full left-1/2 z-30 mb-1 hidden w-max max-w-52 -translate-x-1/2 rounded-md border border-border bg-surface px-2.5 py-1.5 text-left text-caption shadow-elevated group-hover:block group-focus-visible:block">
                    <span className="block font-semibold">{label}</span>
                    <span className="block">{p.up ? `${portSpeed(p)} · ${device}` : t("ports.free")}</span>
                    {isMgmt && <span className="block text-muted">{t("ports.legendMgmt")}</span>}
                  </span>
                </button>
              );
            })}
          </div>
          {/* Banda de detalle de la boca seleccionada (#484) */}
          {selectedPort && !selectedSw && (
            <div className="mt-3 flex items-center justify-between gap-2 text-small">
              <span className="text-muted font-mono text-caption">{macLine(selectedPort)}</span>
            </div>
          )}
          {selectedPort && selectedSw && (
            <div className="mt-3 rounded-md border border-border bg-surface-2 p-3">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <span
                  aria-hidden="true"
                  className={`h-2 w-2 rounded-full shrink-0 ${selectedSw.oper_up ? "bg-ok" : "bg-faint"}`}
                />
                <span className="font-mono text-small font-medium">{portLabel(selectedPort)}</span>
                <Pill tone={selectedSw.admin_up ? "ok" : "muted"} live={selectedSw.oper_up}>
                  {selectedSw.oper_up ? t("ports.up") : t("ports.down")}
                </Pill>
                {!selectedSw.admin_up && <Pill tone="danger">{t("ports.disabled")}</Pill>}
                <span className="font-mono text-caption text-muted">
                  {selectedSw.oper_up && selectedSw.speed_mbps > 0
                    ? `${selectedSw.speed_mbps >= 1000 ? `${selectedSw.speed_mbps / 1000} Gb/s` : `${selectedSw.speed_mbps} Mb/s`}`
                    : macLine(selectedPort)}
                </span>
                <span className="ml-auto flex items-center gap-4">
                  {selectedSw.poe_supported && (
                    <span className="flex items-center gap-1.5">
                      <Zap size={12} className="text-faint" aria-hidden="true" />
                      <span className="text-caption text-muted">PoE</span>
                      <Toggle
                        checked={selectedSw.poe_enabled}
                        busy={busyPort === selectedSw.name + "-poe"}
                        onChange={() => togglePoe(selectedSw)}
                        label={`PoE ${selectedSw.name}`}
                      />
                    </span>
                  )}
                  <span className="flex items-center gap-1.5">
                    <span className="text-caption text-muted">{t("ports.admin")}</span>
                    <Toggle
                      checked={selectedSw.admin_up}
                      busy={busyPort === selectedSw.name || busy}
                      onChange={(v) => (v ? setAdmin(selectedSw, true) : setConfirmOff(selectedSw))}
                      label={selectedSw.name}
                    />
                  </span>
                </span>
              </div>

              {/* Nota editable (lápiz ghost) */}
              <div className="mt-2 min-h-6">
                {editDesc?.name === selectedSw.name ? (
                  <div className="flex gap-1.5">
                    <Input
                      value={editDesc.value}
                      onChange={(e) => setEditDesc({ ...editDesc, value: e.target.value })}
                      autoFocus
                      onKeyDown={(e) => e.key === "Enter" && saveDesc()}
                      aria-label={t("ports.note")}
                      placeholder={t("ports.notePlaceholder")}
                      className="!h-9 text-small"
                    />
                    <Button size="sm" onClick={saveDesc} loading={busyPort === selectedSw.name}>{t("lan.save")}</Button>
                    <Button size="sm" variant="ghost" onClick={() => setEditDesc(undefined)}>{t("common.cancel")}</Button>
                  </div>
                ) : (
                  <button
                    type="button"
                    onClick={() => setEditDesc({ name: selectedSw.name, value: selectedSw.description })}
                    title={t("ports.editNote")}
                    className="flex items-center gap-1.5 text-small text-muted hover:text-text transition-colors duration-[var(--dur-fast)] ring-focus rounded-sm max-w-full"
                  >
                    <Pencil size={12} className="shrink-0 text-faint" aria-hidden="true" />
                    <span className="truncate">{selectedSw.description || t("ports.noteAdd")}</span>
                  </button>
                )}
              </div>

              {phase && (
                <div className="mt-3">
                  <ActionBanner phase={phase} detail={detail} onDone={clear} />
                </div>
              )}
              {msg && <p className={`text-caption mt-2 ${msg.tone === "ok" ? "text-ok" : "text-danger"}`}>{msg.text}</p>}

              {/* Módulo óptico (jaulas SFP, #485) */}
              {selectedPhys?.sfp && <SfpModuleSection sfp={selectedPhys.sfp} />}

              {/* Configuración física (#500: el gate de modo avanzado se
                  retiró; queda por selección de boca). Sin enlace no hay
                  nada que configurar: el driver rechaza esos writes y la
                  boca solo necesita estado, nota y admin (#535). */}
              {selectedPhys && selectedSw.oper_up && (
                <PhysConfigSection
                  phys={selectedPhys}
                  busy={busyPort === selectedSw.name}
                  onChanged={() => void loadPhys()}
                />
              )}
            </div>
          )}
        </>
      )}

      {selectedPort && (
        <PortRoleSection
          entry={selectedRole}
          applicable={!!roles?.applicable}
          canAssignWan={!!roles?.can_assign_wan}
          onProbe={(probe) => setRoles(probe)}
        />
      )}

      <ConfirmDialog
        open={!!confirmOff}
        onClose={() => setConfirmOff(undefined)}
        onConfirm={() => { const p = confirmOff; setConfirmOff(undefined); if (p) setAdmin(p, false); }}
        title={t("ports.adminOffTitle", { port: confirmOff?.name ?? "" })}
        consequence={t("ports.adminOffConsequence")}
        confirmLabel={t("ports.adminOffConfirm")}
      />
    </Card>
  );
}
