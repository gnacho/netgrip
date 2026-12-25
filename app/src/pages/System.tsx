import { useState } from "react";
import type { Board, MDNSProbe, UpdateCheck } from "../types";
import { useMode } from "../hooks/useMode";
import { SegmentedControl } from "../components/ui";
import { SecurityCard } from "../components/system/SecurityCard";
import { PhonesCard } from "../components/system/PhonesCard";
import { AuditCard } from "../components/system/AuditEmailCards";
import { ChangesCard } from "../components/system/ChangesCard";
import { CapabilitiesCard } from "../components/system/CapabilitiesCard";
import { RemoteAccessCard } from "../components/system/RemoteAccessCard";
import { RemoteTunnelCard } from "../components/system/RemoteTunnelCard";
import { AccessCard } from "../components/system/AccessCard";
import { ModeCard } from "../components/system/ModeCard";
import { LedsPage } from "./Leds";
import { ReleaseSupportCard } from "../components/system/ReleaseSupportCard";
import { KernelCVECard } from "../components/system/KernelCVECard";
import { AppsPage } from "./Apps";
import { StartupPage } from "./Startup";
import { CronCard } from "../components/system/CronCard";
import { IdentityCard } from "../components/system/IdentityCard";
import { DeviceNameCard } from "../components/system/DeviceNameCard";
import { IntegrationsCard } from "../components/system/IntegrationsCard";
import { NetPulseCard } from "../components/system/NetPulseCard";
import { ConfigBackupCard } from "../components/ConfigBackupCard";
import { UpdateCard } from "../components/system/UpdateCard";
import { SelfUpdateCard } from "../components/system/SelfUpdateCard";
import { ApkTrustCard } from "../components/system/ApkTrustCard";
import { WhatsNewCard } from "../components/system/WhatsNewCard";
import { WizardRelaunchCard } from "../components/system/WizardRelaunchCard";
import { OptionsCard } from "../components/system/OptionsCard";
import { TimeCard } from "../components/system/TimeCard";
import { MdnsCard } from "../components/services/MdnsCard";
import { NetPulseStandaloneBanner } from "../components/system/NetPulseStatus";
import { useTranslation } from "react-i18next";

// The embedded NetPulse agent is always on, but the server, slug, token,
// interval and TLS fingerprint can be reconfigured from Settings (#1299).

/** Settings is three different jobs on one page: who gets in, how this device
 *  behaves, and what it runs. The tabs are a view of the same sections, not a
 *  remount: a section left hidden keeps its drafts, so switching back does not
 *  throw away what was being edited. The tab lives in the hash
 *  (`#/system?tab=device`) so a link opens the same one. */
const SYSTEM_TABS = [
  { id: "access", labelKey: "system.tabAccess" },
  { id: "device", labelKey: "system.tabDevice" },
  { id: "updates", labelKey: "system.tabUpdates" },
  { id: "apps", labelKey: "system.tabApps" },
  { id: "services", labelKey: "system.tabServices" },
] as const;

type SystemTab = (typeof SYSTEM_TABS)[number]["id"];

function tabFromHash(): SystemTab {
  if (typeof window === "undefined") return "access";
  const query = window.location.hash.split("?")[1] ?? "";
  const raw = new URLSearchParams(query).get("tab");
  return SYSTEM_TABS.some((tab) => tab.id === raw) ? (raw as SystemTab) : "access";
}

export function System({ board, onBoardChange, update, onUpdateChange, onLogout }: {
  board: Board | undefined;
  onBoardChange?: (b: Board) => void;
  update: UpdateCheck | undefined;
  onUpdateChange: (u: UpdateCheck) => void;
  onLogout: () => void;
}) {
  const { t } = useTranslation();
  // (#500) Estado del probe mDNS: la tarjeta "Nombre local" vive aquí.
  const [mdnsProbe, setMdnsProbe] = useState<MDNSProbe>();
  // (#484) Solo el gateway gestiona acceso remoto, modo de operación y el
  // asistente inicial. Las tres tarjetas son gateway-only: no se pintan
  // hasta conocer el rol (useMode hidrata desde caché, así que en recargas
  // la decisión es inmediata y en la primera visita esperan al probe en
  // vez de quedarse visibles por defecto).
  const { mode, modeReady } = useMode();
  const role = mode?.role ?? (mode?.mode === "ap" ? "ap" : "router");
  const isRouter = modeReady && role === "router";
  // Un AP puede volver a ser router (y viceversa): la tarjeta de modo se
  // ofrece en ambos. Un switch no tiene modo que conmutar (#487).
  const canSwitchMode = modeReady && role !== "switch";
  const [tab, setTab] = useState<SystemTab>(tabFromHash);
  // Opening Ajustes used to mount all four sections at once: 1246 nodes, of
  // which 890 belonged to tabs nobody was looking at, and the JS cost of that
  // first mount was the slowest navigation in the panel. A section is mounted
  // the first time its tab is opened and then only hidden, so the drafts of a
  // tab you already visited survive a switch, which was the reason for
  // keeping them mounted at all.
  const [visited, setVisited] = useState<Set<SystemTab>>(() => new Set([tabFromHash()]));

  const pickTab = (next: SystemTab) => {
    setTab(next);
    setVisited((prev) => (prev.has(next) ? prev : new Set(prev).add(next)));
    if (typeof window !== "undefined") {
      window.history.replaceState(null, "", `#/system?tab=${next}`);
    }
  };
  // A section renders only once visited; after that it stays, hidden.
  const sectionClass = (id: SystemTab) =>
    tab === id ? "flex flex-col gap-[var(--card-gap)]" : "hidden";
  const show = (id: SystemTab) => visited.has(id);
  const activeLabel = t(SYSTEM_TABS.find((x) => x.id === tab)?.labelKey ?? "system.tabAccess");

  return (
    <div className="flex flex-col gap-6">
      <SegmentedControl
        ariaLabel={t("system.tabsLabel")}
        value={tab}
        onChange={(next) => pickTab(next as SystemTab)}
        options={SYSTEM_TABS.map((x) => ({ value: x.id, label: t(x.labelKey) }))}
      />
      <div role="tabpanel" aria-label={activeLabel} className="flex flex-col gap-6">
        {/* Quién entra (#499/#500): contraseña, acceso remoto, avisos. */}
        {show("access") && (
        <section className={sectionClass("access")}>
            <AccessCard index={0} />
            {isRouter && <RemoteAccessCard index={1} />}
            <SecurityCard index={2} onLogout={onLogout} />
            <PhonesCard index={3} />
            <RemoteTunnelCard index={4} />
            <AuditCard index={5} />
            <CapabilitiesCard index={6} />
        </section>
        )}

        {/* Este equipo: modo, avisos, copia de config y preferencias.
            #499/#500: Telegram/ntfy/MQTT colapsados en una sola tarjeta;
            SNMP fuera de aquí (vive en Servicios). */}
        {show("device") && (
        <section className={sectionClass("device")}>
            <NetPulseStandaloneBanner />
            <DeviceNameCard index={0} board={board} onBoardChange={onBoardChange} />
            {canSwitchMode && <ModeCard index={0} />}
            <NetPulseCard index={1} />
            <IntegrationsCard index={2} />
            {/* #500: "Nombre local" (mDNS) vive aquí, también en APs; en
                switches gestionados no aplica. */}
            {canSwitchMode && <MdnsCard probe={mdnsProbe} onChange={setMdnsProbe} index={3} />}
            {/* Las luces del equipo son del dispositivo, no de actualizaciones (#1309). */}
            <LedsPage />
            <ConfigBackupCard index={4} />
            {/* Historial de cambios del propio panel, con deshacer (#1223). */}
            <ChangesCard index={8} />
            {/* #822: el reloj va con las preferencias del equipo, no en la
                sección de actualizaciones: es lo que arregla las fechas. */}
            <TimeCard index={5} />
            <OptionsCard index={6} />
            {isRouter && <WizardRelaunchCard index={7} />}
        </section>
        )}

        {/* Actualizaciones (#499): identidad y reinicio al final de todo
            (orden pedido por el usuario). */}
        {show("updates") && (
        <section className={sectionClass("updates")}>
            <WhatsNewCard index={0} />
            <SelfUpdateCard index={1} />
            <ApkTrustCard index={2} />
            <ReleaseSupportCard index={9} />
            <KernelCVECard index={10} />
            <UpdateCard
              board={board}
              update={update}
              onChange={onUpdateChange}
            />
            <IdentityCard index={1} board={board} />
          </section>
        )}

        {/* Apps (#746): catálogo curado en un clic y el feed entero por nombre. */}
        {show("apps") && (
        <section className={sectionClass("apps")}>
            <AppsPage />
          </section>
        )}

        {/* Servicios: qué arranca al encender (init) y qué corre programado (cron). */}
        {show("services") && (
        <section className={sectionClass("services")}>
            <StartupPage />
            <CronCard index={1} />
          </section>
        )}
      </div>
    </div>
  );
}
