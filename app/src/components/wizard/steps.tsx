import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  ArrowUpDown, AtSign, ChartColumn, CircleCheck, Clock, Cpu, Gauge, Info, KeyRound, Lightbulb,
  Lock, Network, Package, Router, Shield, ShieldCheck, Shuffle, Users, Waypoints, Wifi,
} from "lucide-react";
import { api, RateLimitedError } from "../../api";
import type {
  GuestProbe, IoTProbe, ModeApplyState, ModeProbe, ModuleResult, OptionalPackage, WGProbe, WifiUI,
} from "../../types";
import {
  ActionBanner, Banner, Button, ConfirmDialog, Field, Input, Pill, SegmentedControl, SettingRow,
} from "../ui";
import {
  IlluDevices, IlluFleet, IlluParty, IlluRouter, IlluShield, IlluWifiWaves,
} from "../ui/illustrations";
import { QrBox, useWifiQr } from "../wifi/qr";
import { useActionCycle } from "../wifi/action";
import {
  Reveal, StepFooter, StepShell, StrengthMeter, encLabel, genKey, type WizardRecord,
  useInstallJob, InstallProgress,
} from "./common";

export { SetupDependenciesStep } from "./SetupDependenciesStep";
export { SharingStep } from "./SharingStep";

/* ── 1. welcome ─────────────────────────────────────────────────────────── */

export function WelcomeStep({ onStart, onSkipAll }: { onStart: () => void; onSkipAll: () => void }) {
  const { t } = useTranslation();
  const [confirmOpen, setConfirmOpen] = useState(false);
  return (
    <>
      <StepShell
        illustration={<IlluRouter size={160} />}
        title={t("wizard.welcome.title")}
        body={t("wizard.welcome.body")}
        footer={
          <div className="mt-8">
            <Button className="w-full" onClick={onStart}>{t("wizard.start")}</Button>
            <div className="mt-4 text-center">
              <button
                type="button"
                onClick={() => setConfirmOpen(true)}
                className="text-small text-muted hover:text-text ring-focus rounded-sm transition-colors duration-[var(--dur-fast)]"
              >
                {t("wizard.skipAll")}
              </button>
            </div>
          </div>
        }
      />
      <ConfirmDialog
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        onConfirm={onSkipAll}
        title={t("wizard.skipAllTitle")}
        consequence={t("wizard.skipAllConsequence")}
        confirmLabel={t("wizard.skipAllConfirm")}
      />
    </>
  );
}

/* ── 2. mode (solo si el hardware ofrece elección) ──────────────────────── */

type ModeChoice = "router" | "ap" | "switch";

/** Conserva la ventana de rollback pendiente tras un apply asincrono. */
async function keepPendingWindow() {
  const status = await api.confirmStatus().catch(() => undefined);
  if (status?.pending && status.id) {
    await api.confirmKeep(status.id).catch(() => {});
  }
}

/** Espera el final de un cambio de modo lanzado en asíncrono. El router se
 *  reinicia la red, así que la primera consulta puede fallar: se reintenta
 *  hasta que responda o se agote la ventana (#819). */
async function awaitModeApply(windowMs = 60000): Promise<ModeApplyState | undefined> {
  const deadline = Date.now() + windowMs;
  while (Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 2000));
    try {
      const st = await api.modeApplyState();
      if (!st.running) return st;
    } catch {
      // la red del router aún no ha vuelto: se reintenta
    }
  }
  return undefined;
}

/** Tras un corte de conexión no se sabe si el cambio se aplicó: la red se
 *  reinicia y la petición puede morir con el cambio hecho. Se espera a que el
 *  router vuelva y se le pregunta el modo real (#819). Devuelve undefined si
 *  no vuelve a responder en la ventana. */
async function checkModeAfterDrop(want: "router" | "ap", windowMs = 45000): Promise<ModeProbe | undefined> {
  const deadline = Date.now() + windowMs;
  const step = 2000;
  while (Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, step));
    try {
      const now = await api.mode();
      // Router y AP son estados distintos: si ya no es el de origen, cambió.
      if (now.mode === want) return now;
    } catch {
      // el router aún no responde en su dirección nueva
    }
  }
  return undefined;
}

export function ModeStep({ mode, onApplied, onNext, onBack }: {
  mode: ModeProbe;
  onApplied: (m: ModeProbe, chosen: "router" | "ap") => void;
  onNext: () => void;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const { phase, detail, busy, run, clear } = useActionCycle();
  const [choice, setChoice] = useState<ModeChoice>(
    mode.hardware_class === "switch" ? "switch" : mode.mode,
  );
  const [fails, setFails] = useState(0);
  const [checkingMode, setCheckingMode] = useState(false);

  /* Tono del sistema de acentos por opción (design-rev2 §1): router = accent
   * (interacción primaria), AP = teal (WiFi/red), switch = violet. */
  const options: { id: ModeChoice; icon: typeof Router; title: string; desc: string; tone: "accent" | "teal" | "violet" }[] = [
    { id: "router", icon: Router, title: t("wizard.mode.router"), desc: t("wizard.mode.routerDesc"), tone: "accent" },
    { id: "ap", icon: Wifi, title: t("wizard.mode.ap"), desc: t("wizard.mode.apDesc"), tone: "teal" },
    ...(mode.hardware_class === "switch"
      ? [{ id: "switch" as const, icon: Network, title: t("wizard.mode.switch"), desc: t("wizard.mode.switchDesc"), tone: "violet" as const }]
      : []),
  ];

  const SEL = {
    accent: { card: "border-accent bg-accent-soft", radio: "border-accent", dot: "bg-accent", icon: "text-accent" },
    teal: { card: "border-teal bg-teal-soft", radio: "border-teal", dot: "bg-teal", icon: "text-teal" },
    violet: { card: "border-violet bg-violet-soft", radio: "border-violet", dot: "bg-violet", icon: "text-violet" },
  } as const;

  const unchanged =
    choice === mode.mode || (choice === "switch" && mode.hardware_class === "switch");

  const save = async () => {
    if (unchanged) { onNext(); return; }
    if (choice === "switch") return; // la API solo expone router/ap
    // Con async_apply el POST contesta antes de reiniciar la red, así que no
    // hay conexión que se caiga a mitad: se lanza y se consulta el resultado.
    if (mode.async_apply) {
      setCheckingMode(true);
      try {
        await api.modeApply(choice);
      } catch {
        // el lanzamiento puede morir igualmente si la red cae justo ahora;
        // el estado del trabajo sigue siendo la fuente de verdad
      }
      const st = await awaitModeApply();
      setCheckingMode(false);
      if (st?.status === "applied") {
        // El router ya contestó al poll, así que está en pie: el cambio no
        // se revierte solo. El servidor armó la ventana de 120 s al aplicar,
        // y aquí se confirma, igual que haría el botón Conservar (#819).
        await keepPendingWindow();
        // Se lee el modo directamente en vez de esperar otra ventana de
        // reconexión.
        const real = await api.mode().catch(() => undefined);
        onApplied(real ?? mode, choice);
        onNext();
        return;
      }
      setFails((f) => f + 1);
      return;
    }
    const res = await run(() => api.setMode(choice));
    if (res?.status === "applied") {
      // La ventana de confirmación se conserva: el asistente acaba de
      // comprobar que el router está en pie en el modo nuevo.
      if (res.confirm?.id) void api.confirmKeep(res.confirm.id).catch(() => {});
      onApplied(res.state, choice);
      onNext();
      return;
    }
    // Sin respuesta no se sabe qué pasó: el cambio reinicia la red y la
    // petición se puede morir a mitad aunque el router lo haya aplicado. Antes
    // se afirmaba "todo como estaba" sin comprobarlo, y en AP el healthcheck
    // se rendía antes de que llegara el lease DHCP (#819). Se pregunta al
    // router, que es el único que sabe el estado real.
    if (!res) {
      setCheckingMode(true);
      const real = await checkModeAfterDrop(choice);
      setCheckingMode(false);
      if (real?.mode === choice) {
        onApplied(real, choice);
        onNext();
        return;
      }
    }
    setFails((f) => f + 1);
  };

  return (
    <StepShell
      illustration={<IlluFleet size={140} />}
      title={t("wizard.mode.title")}
      footer={
        <>
          {checkingMode && (
            <div className="mt-4">
              {/* La red del router se está reiniciando: no hay respuesta que
                  enseñar todavía, y decir que falló sería mentira. */}
              <ActionBanner phase="checking" detail={t("wizard.mode.reconnecting")} onDone={() => {}} />
            </div>
          )}
          {phase && !checkingMode && (
            <div className="mt-4">
              <ActionBanner phase={phase} detail={detail} onDone={clear} />
            </div>
          )}
          <StepFooter onBack={onBack} onNext={save} busy={busy || checkingMode} fails={fails}
            onSkip={fails >= 2 ? onNext : undefined} />
        </>
      }
    >
      <div className="space-y-3" role="radiogroup" aria-label={t("wizard.mode.title")}>
        {options.map((o) => {
          const selected = choice === o.id;
          const tone = SEL[o.tone];
          return (
            <button
              key={o.id}
              type="button"
              role="radio"
              aria-checked={selected}
              onClick={() => setChoice(o.id)}
              disabled={busy}
              className={`flex w-full items-start gap-3 rounded-lg border p-4 text-left ring-focus
                transition-colors duration-[var(--dur-fast)] disabled:opacity-60
                ${selected ? tone.card : "border-border bg-surface hover:bg-surface-2"}`}
            >
              <span
                aria-hidden="true"
                className={`mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border-2 transition-colors duration-[var(--dur-fast)]
                  ${selected ? tone.radio : "border-border-strong"}`}
              >
                {selected && <span className={`h-2.5 w-2.5 rounded-full ${tone.dot}`} />}
              </span>
              <span className="min-w-0">
                <span className="flex items-center gap-2 text-body font-medium">
                  <o.icon size={16} className={selected ? tone.icon : "text-faint"} aria-hidden="true" />
                  {o.title}
                </span>
                <span className="mt-0.5 block text-small text-muted">{o.desc}</span>
              </span>
            </button>
          );
        })}
      </div>
    </StepShell>
  );
}

/* ── 3. password ────────────────────────────────────────────────────────── */

export function PasswordStep({ onDone, onSkip, onBack }: {
  onDone: () => void;
  onSkip: () => void;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const [current, setCurrent] = useState("");
  const [nextPw, setNextPw] = useState("");
  const [confirm, setConfirm] = useState("");
  const [errors, setErrors] = useState<{ next?: string; confirm?: string }>({});
  const [fatal, setFatal] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [fails, setFails] = useState(0);

  const save = async () => {
    const errs: { next?: string; confirm?: string } = {};
    if (nextPw.length < 8) errs.next = t("security.tooShort", { count: 8 });
    else if (nextPw !== confirm) errs.confirm = t("security.mismatch");
    setErrors(errs);
    if (errs.next || errs.confirm) return;
    setBusy(true);
    setFatal(undefined);
    try {
      await api.setPassword(current, nextPw);
      onDone();
    } catch (e) {
      // Throttled since #1754: the same guard as the login, because it is the
      // same password.
      if (e instanceof RateLimitedError) {
        setFatal(t("login.errorThrottled", { seconds: e.retryAfter }));
      } else {
        setFatal(e instanceof Error ? e.message : t("security.failed"));
      }
      setFails((f) => f + 1);
    } finally {
      setBusy(false);
    }
  };

  return (
    <StepShell
      illustration={<IlluShield size={96} />}
      title={t("wizard.password.title")}
      body={t("wizard.password.body")}
      footer={
        <>
          {fatal && <Banner tone="danger" className="mt-4">{fatal}</Banner>}
          <StepFooter
            onBack={onBack}
            onNext={save}
            busy={busy}
            nextDisabled={!current || !nextPw || !confirm}
            onSkip={onSkip}
            fails={fails}
          />
        </>
      }
    >
      <div className="space-y-4">
        <Field
          label={t("security.current")}
          icon={Lock}
          inputProps={{
            type: "password",
            value: current,
            onChange: (e) => setCurrent(e.target.value),
            autoComplete: "current-password",
            disabled: busy,
          }}
        />
        <Field label={t("security.next")} error={errors.next}>
          <Input
            type="password"
            icon={Lock}
            value={nextPw}
            error={!!errors.next}
            onChange={(e) => setNextPw(e.target.value)}
            autoComplete="new-password"
            disabled={busy}
          />
          <StrengthMeter password={nextPw} />
        </Field>
        <Field
          label={t("security.confirm")}
          icon={Lock}
          error={errors.confirm}
          inputProps={{
            type: "password",
            value: confirm,
            onChange: (e) => setConfirm(e.target.value),
            autoComplete: "new-password",
            disabled: busy,
          }}
        />
      </div>
    </StepShell>
  );
}

/* ── 4. wifi (misma clave en todas las radios principales) ──────────────── */

export function WifiStep({ ifaces, guest, iot, onDone, onSkip, onBack }: {
  ifaces: WifiUI[];
  guest?: GuestProbe;
  iot?: IoTProbe;
  onDone: (ssid: string, enc: string) => void;
  onSkip: () => void;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const { phase, detail, busy, run, clear } = useActionCycle();

  // Redes principales = las que no son de invitados ni IoT (mismo criterio que Wifi.tsx).
  const main = useMemo(() => {
    const secondary = [...(guest?.ifaces ?? []), ...(iot?.ifaces ?? [])];
    const secondarySsids = [guest?.ssid, iot?.ssid].filter(Boolean);
    const m = ifaces.filter((i) => !secondary.includes(i.ifname) && !secondarySsids.includes(i.ssid));
    return m.length > 0 ? m : ifaces;
  }, [ifaces, guest, iot]);

  const [ssid, setSsid] = useState(main[0]?.ssid ?? "");
  const [key, setKey] = useState("");
  const [keyError, setKeyError] = useState<string>();
  const [fails, setFails] = useState(0);

  const keepKey = main.length > 0 && main.every((i) => i.has_key);
  const enc = main[0]?.encryption ?? "sae-mixed";
  const inUse = main.some((i) => i.ssid);
  const qr = useWifiQr(ssid, key, enc === "none" ? "none" : "sae-mixed", 96);

  const save = async () => {
    setKeyError(undefined);
    if (main.length === 0) { onSkip(); return; }
    if (key && key.length < 8) {
      setKeyError(t("security.tooShort", { count: 8 }));
      return;
    }
    if (!key && !keepKey) {
      setKeyError(t("security.tooShort", { count: 8 }));
      return;
    }
    const cleanSsid = ssid.trim();
    const res = await run(async () => {
      let last;
      for (const i of main) {
        const r = await api.setWifi({ section: i.section, ssid: cleanSsid, ...(key ? { key } : {}) });
        if (r.status !== "applied") return r;
        last = r;
      }
      return last!;
    });
    if (res?.status === "applied") {
      onDone(cleanSsid, encLabel(enc));
    } else {
      setFails((f) => f + 1);
    }
  };

  return (
    <StepShell
      illustration={<IlluWifiWaves size={120} />}
      title={t("wizard.wifi.title")}
      body={t("wizard.wifi.body")}
      footer={
        <>
          {phase && (
            <div className="mt-4">
              <ActionBanner phase={phase} detail={detail} onDone={clear} />
            </div>
          )}
          <StepFooter
            onBack={onBack}
            onNext={save}
            busy={busy}
            nextDisabled={!ssid.trim()}
            onSkip={onSkip}
            fails={fails}
          />
        </>
      }
    >
      <div className="space-y-4">
        {inUse && <Banner tone="warn">{t("wizard.wifi.consequence")}</Banner>}
        <Field
          label={t("wifi.ssid")}
          icon={Wifi}
          inputProps={{
            value: ssid,
            onChange: (e) => setSsid(e.target.value),
            disabled: busy || main.length === 0,
            maxLength: 32,
          }}
        />
        <div>
          <Field
            label={t("wifi.key")}
            icon={KeyRound}
            error={keyError}
            hint={keyError ? undefined : keepKey ? t("wizard.wifi.keepKey") : undefined}
            inputProps={{
              type: "password",
              value: key,
              onChange: (e) => setKey(e.target.value),
              disabled: busy || main.length === 0,
              autoComplete: "off",
            }}
          />
          <Button
            variant="ghost"
            size="sm"
            icon={Shuffle}
            className="mt-1.5"
            onClick={() => setKey(genKey())}
            disabled={busy || main.length === 0}
          >
            {t("wifi.generateKey")}
          </Button>
        </div>
        {qr && (
          <div className="flex items-center gap-4 rounded-lg border border-border bg-surface-2 p-4 animate-fade-up">
            <QrBox data={qr} size={96} alt={ssid} />
            <p className="text-small text-muted">{t("wizard.wifi.qrCaption")}</p>
          </div>
        )}
      </div>
    </StepShell>
  );
}

/* ── 5/6. guest + iot (red extra con toggle) ────────────────────────────── */

export function ExtraNetStep({ kind, probe, mainSsid, onApplied, onSkip, onBack }: {
  kind: "guest" | "iot";
  probe?: GuestProbe | IoTProbe;
  mainSsid?: string;
  onApplied: (state: GuestProbe | IoTProbe, ssid?: string) => void;
  onSkip: () => void;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const { phase, detail, busy, run, clear } = useActionCycle();
  const [enabled, setEnabled] = useState(probe?.active ?? false);
  const [ssid, setSsid] = useState(
    () => probe?.ssid || (mainSsid ? mainSsid + t(`wizard.${kind}.ssidSuffix`) : ""),
  );
  const [key, setKey] = useState("");
  const [band, setBand] = useState<string>(("band" in (probe ?? {}) ? (probe as IoTProbe).band : "") || "2g");
  const [keyError, setKeyError] = useState<string>();
  const [fails, setFails] = useState(0);

  const wasActive = probe?.active ?? false;

  const save = async () => {
    setKeyError(undefined);
    if (!enabled && !wasActive) { onSkip(); return; } // nada que cambiar
    if (enabled && key && key.length < 8) {
      setKeyError(t("security.tooShort", { count: 8 }));
      return;
    }
    const cleanSsid = ssid.trim();
    const res = await run((): Promise<ModuleResult<GuestProbe | IoTProbe>> =>
      kind === "guest"
        ? api.setGuestwifi({ enabled, ...(enabled ? { ssid: cleanSsid, ...(key ? { key } : {}) } : {}) })
        : api.setIotwifi({ enabled, ...(enabled ? { ssid: cleanSsid, band, ...(key ? { key } : {}) } : {}) }));
    if (res?.status === "applied") {
      onApplied(res.state, enabled ? cleanSsid : undefined);
    } else {
      setFails((f) => f + 1);
    }
  };

  return (
    <StepShell
      illustration={<IlluDevices size={160} />}
      title={t(`wizard.${kind}.title`)}
      body={t(`wizard.${kind}.body`)}
      footer={
        <>
          {phase && (
            <div className="mt-4">
              <ActionBanner phase={phase} detail={detail} onDone={clear} />
            </div>
          )}
          <StepFooter
            onBack={onBack}
            onNext={save}
            busy={busy}
            nextDisabled={enabled && !ssid.trim()}
            onSkip={onSkip}
            fails={fails}
          />
        </>
      }
    >
      <div className="rounded-lg border border-border bg-surface p-4">
        <SettingRow
          icon={kind === "guest" ? Users : Lightbulb}
          title={t(`wizard.${kind}.toggle`)}
          description={t(`wizard.${kind}.toggleDesc`)}
          checked={enabled}
          busy={busy}
          onChange={setEnabled}
        />
        <Reveal open={enabled}>
          <div className="space-y-4 pt-2 pb-1">
            <Field
              label={t("wifi.ssid")}
              icon={kind === "guest" ? Users : Cpu}
              inputProps={{
                value: ssid,
                onChange: (e) => setSsid(e.target.value),
                disabled: busy,
                maxLength: 32,
              }}
            />
            <div>
              <Field
                label={t("wifi.key")}
                icon={KeyRound}
                error={keyError}
                inputProps={{
                  type: "password",
                  value: key,
                  onChange: (e) => setKey(e.target.value),
                  disabled: busy,
                  autoComplete: "off",
                }}
              />
              <Button
                variant="ghost"
                size="sm"
                icon={Shuffle}
                className="mt-1.5"
                onClick={() => setKey(genKey())}
                disabled={busy}
              >
                {t("wifi.generateKey")}
              </Button>
            </div>
            {kind === "iot" && (
              <SegmentedControl
                ariaLabel={t("iot.title")}
                value={band}
                onChange={setBand}
                options={[
                  { value: "2g", label: t("wifi.band24") },
                  { value: "5g", label: t("wifi.band5") },
                  { value: "both", label: t("iot.both") },
                ]}
              />
            )}
          </div>
        </Reveal>
      </div>
    </StepShell>
  );
}

/* ── 7. wireguard (solo si está instalado) ──────────────────────────────── */

export function WireguardStep({ wg, onApplied, onSkip, onBack }: {
  wg: WGProbe;
  onApplied: (state: WGProbe) => void;
  onSkip: () => void;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const { phase, detail, busy, run, clear } = useActionCycle();
  const [enabled, setEnabled] = useState(wg.active);
  const [fails, setFails] = useState(0);

  const save = async () => {
    if (!enabled || wg.active) { onSkip(); return; } // nada que cambiar / nunca desactivamos
    const res = await run(() => api.setWireguard("enable"));
    if (res?.status === "applied") {
      onApplied(res.state);
    } else {
      setFails((f) => f + 1);
    }
  };

  return (
    <StepShell
      illustration={<IlluShield size={96} />}
      title={t("wizard.wg.title")}
      body={t("wizard.wg.body")}
      footer={
        <>
          {phase && (
            <div className="mt-4">
              <ActionBanner phase={phase} detail={detail} onDone={clear} />
            </div>
          )}
          <StepFooter onBack={onBack} onNext={save} busy={busy} onSkip={onSkip} fails={fails} />
        </>
      }
    >
      <div className="rounded-lg border border-border bg-surface p-4">
        <SettingRow
          icon={Shield}
          title={t("wizard.wg.toggle")}
          description={t("wizard.wg.toggleDesc")}
          checked={enabled}
          busy={busy}
          onChange={setEnabled}
        />
        <Reveal open={enabled && !wg.active}>
          <p className="flex items-start gap-2 pt-1 pb-1 text-small text-muted">
            <Info size={16} className="mt-0.5 shrink-0 text-accent" aria-hidden="true" />
            {t("wizard.wg.after")}
          </p>
        </Reveal>
      </div>
    </StepShell>
  );
}

/* ── 8. packages (servicios opcionales instalables) ─────────────────────── */

const PKG_ICONS: Record<string, typeof Shield> = {
  wireguard: ShieldCheck,
  ddns: AtSign,
  openvpn: Lock,
  sqm: Gauge,
  nlbwmon: ChartColumn,
  "nft-qos": ArrowUpDown,
  tailscale: Waypoints,
  adguard: Shield,
};

type PkgMode = "all" | "demand" | null;

export function PackagesStep({ items, onSaved, onSkip, onBack }: {
  items: OptionalPackage[];
  onSaved: (ids: string[]) => void;
  onSkip: () => void;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const { job, running, begin } = useInstallJob();
  // Opt-in by default: never install optional packages the user did not choose.
  // Entries the firmware feeds do not offer are not selectable at all.
  const installableIds = () => items.filter((p) => !p.installed && p.available !== false).map((p) => p.id);
  const [mode, setMode] = useState<PkgMode>("demand");
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  const [fatal, setFatal] = useState<string>();
  const [fails, setFails] = useState(0);

  const chooseMode = (m: "all" | "demand") => {
    setMode(m);
    setSelected(m === "all" ? new Set(installableIds()) : new Set());
  };

  const toggle = (id: string) => {
    setMode(null); // el preset se sobreescribe a mano
    setSelected((s) => {
      const next = new Set(s);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const save = async () => {
    if (selected.size === 0) { onSkip(); return; }
    setFatal(undefined);
    try {
      const j = await begin(() => api.wizardPackages([...selected]));
      if (j.phase === "done") {
        onSaved(j.installed ?? []);
      } else {
        setFatal(j.error || t("error.network"));
        setFails((f) => f + 1);
      }
    } catch (e) {
      setFatal(e instanceof Error ? e.message : t("error.network"));
      setFails((f) => f + 1);
    }
  };

  const MODES: { id: "all" | "demand"; icon: typeof Shield; title: string; desc: string; recommended?: boolean }[] = [
    { id: "all", icon: Package, title: t("wizard.packages.modeAll"), desc: t("wizard.packages.modeAllDesc") },
    { id: "demand", icon: Clock, title: t("wizard.packages.modeDemand"), desc: t("wizard.packages.modeDemandDesc"), recommended: true },
  ];

  return (
    <StepShell
      illustration={<IlluFleet size={140} />}
      title={t("wizard.packages.title")}
      body={t("wizard.packages.body")}
      footer={
        <>
          {fatal && <Banner tone="danger" className="mt-4">{fatal}</Banner>}
          <InstallProgress job={job} />
          <StepFooter
            onBack={onBack}
            onNext={save}
            busy={running}
            onSkip={onSkip}
            fails={fails}
            nextLabel={selected.size > 0 ? t("wizard.packages.install", { count: selected.size }) : undefined}
          />
        </>
      }
    >
      <div className="space-y-4">
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3" role="radiogroup" aria-label={t("wizard.packages.title")}>
          {MODES.map((m) => {
            const active = mode === m.id;
            return (
              <button
                key={m.id}
                type="button"
                role="radio"
                aria-checked={active}
                disabled={running}
                onClick={() => chooseMode(m.id)}
                className={`flex flex-col items-start gap-1 rounded-lg border p-4 text-left ring-focus
                  transition-colors duration-[var(--dur-fast)] disabled:opacity-60
                  ${active ? "border-accent bg-accent-soft" : "border-border bg-surface hover:bg-surface-2"}`}
              >
                <span className="flex items-center gap-2 text-body font-medium">
                  <m.icon size={16} className={active ? "text-accent" : "text-faint"} aria-hidden="true" />
                  {m.title}
                  {m.recommended && <Pill tone="accent">{t("wizard.packages.recommended")}</Pill>}
                </span>
                <span className="block text-small text-muted">{m.desc}</span>
              </button>
            );
          })}
        </div>
        <div className="space-y-2.5">
          {items.map((p) => {
            const Icon = PKG_ICONS[p.id] ?? Package;
            const unchecked = p.installed || p.available === false;
            const checked = selected.has(p.id);
            return (
              <label
                key={p.id}
                className={`flex w-full cursor-pointer items-start gap-3 rounded-lg border p-4 ring-focus
                  transition-colors duration-[var(--dur-fast)] ${unchecked
                    ? "border-border bg-surface-2 cursor-default"
                    : checked
                      ? "border-accent bg-accent-soft"
                      : "border-border bg-surface hover:bg-surface-2"}`}
              >
                <input
                  type="checkbox"
                  className="sr-only"
                  checked={checked}
                  disabled={unchecked || running}
                  onChange={() => toggle(p.id)}
                />
                <span
                  aria-hidden="true"
                  className={`mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded border-2 transition-colors duration-[var(--dur-fast)]
                    ${unchecked
                      ? "border-border-strong bg-surface"
                      : checked
                        ? "border-accent bg-accent"
                        : "border-border-strong bg-surface"}`}
                >
                  {checked && <span className="h-2 w-2 rounded-sm bg-surface" />}
                </span>
                <span className="min-w-0 flex-1">
                  <span className="flex items-center gap-2 text-body font-medium">
                    <Icon size={16} className={checked ? "text-accent" : "text-faint"} aria-hidden="true" />
                    {t(`${p.i18n_key}.title`)}
                  </span>
                  <span className="mt-0.5 block text-small text-muted">{t(`${p.i18n_key}.desc`)}</span>
                  <span className="mt-1 block font-mono text-caption text-faint">{p.packages.join(", ")}</span>
                  {p.available === false && (
                    <span className="mt-1 block text-caption text-warn">{t("wizard.packages.unavailableHint")}</span>
                  )}
                </span>
                {p.installed && <Pill tone="ok">{t("wizard.packages.installed")}</Pill>}
                {!p.installed && p.available === false && (
                  <Pill tone="warn">{t("wizard.packages.unavailable")}</Pill>
                )}
              </label>
            );
          })}
          <p className="flex items-start gap-2 pt-1 text-small text-muted">
            <Info size={16} className="mt-0.5 shrink-0 text-accent" aria-hidden="true" />
            {t("wizard.packages.later")}
          </p>
        </div>
      </div>
    </StepShell>
  );
}

/* ── 9. done ────────────────────────────────────────────────────────────── */

export function DoneStep({ record, onFinish }: { record: WizardRecord; onFinish: () => void }) {
  const { t } = useTranslation();
  const rows: string[] = [];
  if (record.mode) {
    rows.push(t(record.mode === "router" ? "wizard.summary.modeRouter" : "wizard.summary.modeAp"));
  }
  if (record.password) rows.push(t("wizard.summary.password"));
  if (record.wifi) rows.push(t("wizard.summary.wifi", { ssid: record.wifi.ssid, enc: record.wifi.enc }));
  if (record.guest) rows.push(t("wizard.summary.guest", { ssid: record.guest }));
  if (record.iot) rows.push(t("wizard.summary.iot", { ssid: record.iot }));
  if (record.wg) rows.push(t("wizard.summary.wg"));
  if (record.pkgs?.length) rows.push(t("wizard.summary.pkgs", { count: record.pkgs.length }));

  return (
    <StepShell
      illustration={<IlluParty size={120} />}
      title={t("wizard.done.title")}
      body={rows.length > 0 ? t("wizard.done.body") : t("wizard.doneBody")}
      footer={
        <div className="mt-8">
          <Banner tone="info">{t("wizard.done.backup")}</Banner>
          <Button className="w-full mt-5" onClick={onFinish}>{t("wizard.done.go")}</Button>
        </div>
      }
    >
      {rows.length > 0 && (
        <ul className="mx-auto max-w-[420px] space-y-2.5 rounded-lg border border-border bg-surface p-4">
          {rows.map((r) => (
            <li key={r} className="flex items-start gap-2.5 text-body">
              <CircleCheck size={18} className="mt-0.5 shrink-0 text-ok" aria-hidden="true" />
              <span>{r}</span>
            </li>
          ))}
        </ul>
      )}
    </StepShell>
  );
}
