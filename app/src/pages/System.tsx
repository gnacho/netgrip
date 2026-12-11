import { useState } from "react";
import type { Board, MDNSProbe, UpdateCheck } from "../types";
import { useMode } from "../hooks/useMode";
import { SegmentedControl } from "../components/ui";
import { SecurityCard } from "../components/system/SecurityCard";
import { PhonesCard } from "../components/system/PhonesCard";
import { AuditCard, EmailCard } from "../components/system/AuditEmailCards";
import { CapabilitiesCard } from "../components/system/CapabilitiesCard";
import { RemoteAccessCard } from "../components/system/RemoteAccessCard";
import { AccessCard } from "../components/system/AccessCard";
import { ModeCard } from "../components/system/ModeCard";
import { LedsPage } from "./Leds";
import { AppsPage } from "./Apps";
import { IdentityCard } from "../components/system/IdentityCard";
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

// Hidden by design (#146): zero-touch NetPulse integration. The embedded
// agent is always on and self-enrolls, so the manual configuration card has
// no place in the UI for now. Code (component, i18n keys, API) is kept
// compiled; flip this flag to bring the card back.
const NETPULSE_CARD_HIDDEN = true;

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
] as const;

type SystemTab = (typeof SYSTEM_TABS)[number]["id"];

function tabFromHash(): SystemTab {
  if (typeof window === "undefined") return "access";
  const query = window.location.hash.split("?")[1] ?? "";
  const raw = new URLSearchParams(query).get("tab");
  return SYSTEM_TABS.some((tab) => tab.id === raw) ? (raw as SystemTab) : "access";
}

export function System({ board, update, onUpdateChange, onLogout }: {
  board: Board | undefined;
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

  const pickTab = (next: SystemTab) => {
    setTab(next);
    if (typeof window !== "undefined") {
      window.history.replaceState(null, "", `#/system?tab=${next}`);
    }
  };
  // hidden, not unmounted: a section that stays in the DOM keeps its drafts.
  const sectionClass = (id: SystemTab) =>
    tab === id ? "flex flex-col gap-[var(--card-gap)]" : "hidden";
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
        <section className={sectionClass("access")}>
          <AccessCard index={0} />
          {isRouter && <RemoteAccessCard index={1} />}
          <SecurityCard index={2} onLogout={onLogout} />
          <PhonesCard index={3} />
          <EmailCard index={4} />
          <AuditCard index={5} />
          <CapabilitiesCard index={6} />
        </section>

        {/* Este equipo: modo, avisos, copia de config y preferencias.
            #499/#500: Telegram/ntfy/MQTT colapsados en una sola tarjeta;
            SNMP fuera de aquí (vive en Servicios). */}
        <section className={sectionClass("device")}>
          <NetPulseStandaloneBanner />
          {canSwitchMode && <ModeCard index={0} />}
          {!NETPULSE_CARD_HIDDEN && <NetPulseCard index={1} />}
          <IntegrationsCard index={2} />
          {/* #500: "Nombre local" (mDNS) vive aquí, también en APs; en
              switches gestionados no aplica. */}
          {canSwitchMode && <MdnsCard probe={mdnsProbe} onChange={setMdnsProbe} index={3} />}
          <ConfigBackupCard index={4} />
          {/* #822: el reloj va con las preferencias del equipo, no en la
              sección de actualizaciones: es lo que arregla las fechas. */}
          <TimeCard index={5} />
          <OptionsCard index={6} />
          {isRouter && <WizardRelaunchCard index={7} />}
        </section>

        {/* Actualizaciones (#499): identidad y reinicio al final de todo
            (orden pedido por el usuario). */}
        <section className={sectionClass("updates")}>
          <WhatsNewCard index={0} />
          <SelfUpdateCard index={1} />
          <ApkTrustCard index={2} />
          <LedsPage />
          <UpdateCard
            board={board}
            update={update}
            onChange={onUpdateChange}
          />
          <IdentityCard index={1} board={board} />
        </section>

        {/* Apps (#746): catálogo curado en un clic y el feed entero por nombre. */}
        <section className={sectionClass("apps")}>
          <AppsPage />
        </section>
      </div>
    </div>
  );
}
