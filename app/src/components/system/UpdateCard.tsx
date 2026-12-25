import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Download } from "lucide-react";
import { api, isDemo } from "../../api";
import type { Board, SysUpdateHealth, SysUpdateSchedule, UpdateCheck, UpgradeProgress, UpgradeStatus } from "../../types";
import { Banner, Button, Card, ConfirmDialog, HelpTip, Pill, Select, SkeletonRows, Toggle, useToast } from "../ui";
import { WaitOverlay, useMeBack } from "./WaitOverlay";
import { InstallProgress, useInstallJob } from "../wizard/common";
import { initialUpgradeWatch, observeUpgrade, type UpgradeWatchEvent, type UpgradeWatchState } from "../../lib/upgradeWatch";
import { upgradeProgressLine, upgradeProgressTiming } from "../../lib/upgradeProgress";
import type { TFunction } from "i18next";

const STEP_KEYS = ["update.stepDownload", "update.stepInstall", "update.stepReboot", "update.stepCheck"] as const;
/** Ms cosméticos por paso; solo se usan en el modo demo. */
const STEP_TIMERS = [2500, 5000] as const;
const MIN_ELAPSED_MS = 6000; // el recorrido demo dura ~6 s en total
/** Sondeo del estado de owut mientras la imagen se construye y se instala. */
const POLL_MS = 2500;
/** Margen tras salir owut con éxito para que llegue el reinicio. */
const REBOOT_GRACE_MS = 20000;
const DONE_KEY = "netgrip:update-done";

/** El guión de fases del recorrido demo (#1430). La cola del ASU es donde se
 *  va el tiempo de una actualización de verdad, así que la demo enseña eso y
 *  no un mensaje indefinido. Local y diminuto a propósito: importar los datos
 *  de demo desde un componente los metería en el bundle principal. */
const DEMO_PROGRESS: UpgradeProgress[] = [
  { phase: "queued", queue_ahead: 12, total_seconds: 3, queue_seconds: 3, build_seconds: 0 },
  { phase: "queued", queue_ahead: 4, total_seconds: 31, queue_seconds: 31, build_seconds: 0 },
  { phase: "building", queue_ahead: -1, builder_status: "setup", total_seconds: 94, queue_seconds: 78, build_seconds: 16 },
  { phase: "installing", queue_ahead: -1, total_seconds: 151, queue_seconds: 78, build_seconds: 73 },
];
/** Ms de cada salto del guión; solo se usan en el modo demo. */
const DEMO_PROGRESS_TIMERS = [0, 1500, 3200, 5200] as const;

/** Whether the post-upgrade check found anything worth reading even though
 *  the blocking checks passed: a package the flash dropped, or a service
 *  that came back disabled (#1437). */
function healthFindings(h: SysUpdateHealth): boolean {
  return (h.missingPackages?.length ?? 0) > 0 || (h.reenabledServices?.length ?? 0) > 0 || (h.stillDisabled?.length ?? 0) > 0;
}

/** Warnings de owut reexpresados en llano (system.md §2). */
function plainWarning(w: string, t: TFunction): string {
  if (/netgrip/i.test(w)) return t("update.warnReinstall");
  return w;
}

export function UpdateCard({ board, update, onChange }: {
  board: Board | undefined;
  update: UpdateCheck | undefined;
  onChange: (u: UpdateCheck) => void;
}) {
  const { t } = useTranslation();
  const { push } = useToast();
  const { begin, running: installing, job } = useInstallJob();
  const [checking, setChecking] = useState(false);
  const [confirm, setConfirm] = useState(false);
  /** error de la última actualización que el usuario decidió ocultar */
  const [dismissedError, setDismissedError] = useState("");
  /** timestamp del veredicto post-actualización que el usuario ya ha leído */
  const [dismissedHealth, setDismissedHealth] = useState(0);
  /** Fase real de owut mientras trabaja (#1430): la cola del ASU, la
   *  compilación o el flasheo. Sin esto el panel decía lo mismo durante
   *  media hora y no se distinguía de un cuelgue. */
  const [progress, setProgress] = useState<UpgradeProgress>();
  /** fase del flujo de actualización con overlay a pantalla completa */
  const [phase, setPhase] = useState<"idle" | "overlay" | "background">("idle");
  const [step, setStep] = useState(0);
  /** hay una actualización en vuelo y se está sondeando su estado */
  const [watching, setWatching] = useState(false);
  const [sched, setSched] = useState<SysUpdateSchedule>();
  const health = sched?.health;
  const [schedSaving, setSchedSaving] = useState(false);
  const timersRef = useRef<ReturnType<typeof setTimeout>[]>([]);
  const watchRef = useRef<UpgradeWatchState>(initialUpgradeWatch);
  const dismissedRef = useRef(false);

  useEffect(() => () => timersRef.current.forEach(clearTimeout), []);

  useEffect(() => { api.sysUpdateSchedule().then(setSched).catch(() => {}); }, []);

  // El reinicio trae página nueva: el aviso de "completada" viaja en
  // sessionStorage y se muestra aquí tras la recarga.
  useEffect(() => {
    try {
      if (sessionStorage.getItem(DONE_KEY)) {
        sessionStorage.removeItem(DONE_KEY);
        push({ tone: "ok", text: t("update.doneToast") });
      }
    } catch { /* sin sessionStorage el aviso se pierde */ }
  }, [push, t]);

  const saveSched = async (patch: { enabled?: boolean; intervalHours?: number; windowStart?: number; windowEnd?: number }) => {
    setSchedSaving(true);
    try {
      setSched(await api.sysUpdateScheduleSave(patch));
    } catch { /* se conserva lo anterior */ } finally {
      setSchedSaving(false);
    }
  };

  const recheck = async () => {
    setChecking(true);
    try { onChange(await api.updateCheck()); } catch { /* se conserva el estado anterior */ }
    setChecking(false);
  };

  const installOwut = async () => {
    try {
      const j = await begin(() => api.wizardPackages(["owut"]));
      if (j.phase === "done") {
        push({ tone: "ok", text: t("update.owutInstalled") });
        void recheck();
      } else {
        push({ tone: "danger", text: j.error || t("update.failed") });
      }
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : t("update.failed") });
    }
  };

  const finish = useCallback(() => {
    setWatching(false);
    setPhase("idle");
    if (isDemo()) {
      push({ tone: "ok", text: t("update.doneToast") });
      api.updateCheck().then(onChange).catch(() => {});
      return;
    }
    // El router ya volvió con la versión nueva: recargar refresca la identidad
    // y el estado de todas las tarjetas; el aviso viaja en sessionStorage.
    try { sessionStorage.setItem(DONE_KEY, "1"); } catch { /* sin sessionStorage el aviso se pierde */ }
    window.location.reload();
  }, [onChange, push, t]);

  const fail = useCallback((reason?: string) => {
    setWatching(false);
    setPhase("idle");
    dismissedRef.current = true;
    push({ tone: "danger", text: reason ? `${t("update.upgradeFailed")}: ${reason}` : t("update.upgradeFailed") });
    api.updateCheck().then(onChange).catch(() => {});
  }, [onChange, push, t]);

  // Demo: el router simulado no se cae; se conserva el recorrido de ~6 s.
  useMeBack(isDemo() && phase !== "idle", MIN_ELAPSED_MS, finish);

  // Una actualización ya en marcha al abrir la página (recarga, otra pestaña)
  // se reanuda desde el estado que guarda el servidor.
  useEffect(() => {
    if (!update?.upgrade_started || isDemo()) {
      if (!update?.upgrade_started) dismissedRef.current = false;
      return;
    }
    if (watching || phase !== "idle" || dismissedRef.current) return;
    watchRef.current = { ...initialUpgradeWatch };
    setWatching(true);
    setPhase("background");
    setStep(0);
  }, [update?.upgrade_started, watching, phase]);

  // Sondeo real mientras owut trabaja: la actualización no acaba cuando el
  // panel la lanza, sino cuando el router se reinicia y vuelve con la
  // versión nueva. Mientras tanto /api/me sigue respondiendo: por eso el
  // flujo antiguo daba éxito a los 6 s con owut aún en la cola del ASU.
  useEffect(() => {
    if (!watching || isDemo()) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async () => {
      if (stopped) return;
      let event: UpgradeWatchEvent;
      try {
        const status: UpgradeStatus = await api.updateStatus();
        setProgress(status.progress);
        event = { reachable: true, status };
      } catch {
        event = { reachable: false };
      }
      if (stopped) return;
      const next = observeUpgrade(watchRef.current, event, Date.now(), REBOOT_GRACE_MS);
      watchRef.current = next.state;
      if (next.decision === "done") {
        finish();
        return;
      }
      if (next.decision === "failed") {
        fail(next.error);
        return;
      }
      if (next.decision === "reboot") setStep(2);
      if (next.decision === "installing") setStep((s) => (s < 1 ? 1 : s));
      if (next.decision === "verify") {
        const chk = await api.updateCheck().catch(() => undefined);
        if (stopped) return;
        if (chk && !chk.available) finish();
        else fail(t("update.notRebooted"));
        return;
      }
      if (!stopped) timer = setTimeout(() => { void tick(); }, POLL_MS);
    };
    void tick();
    return () => {
      stopped = true;
      if (timer) clearTimeout(timer);
    };
  }, [watching, finish, fail, t]);

  const start = async () => {
    setConfirm(false);
    setPhase("overlay");
    setStep(0);
    // Un intento anterior no debe dejar su fase pegada en el nuevo.
    setProgress(undefined);
    timersRef.current.forEach(clearTimeout);
    timersRef.current = [];
    watchRef.current = { ...initialUpgradeWatch };
    dismissedRef.current = false;
    setDismissedError("");
    try {
      await api.startUpdate();
      setWatching(true);
      if (isDemo()) {
        timersRef.current = [
          ...STEP_TIMERS.map((ms, i) => setTimeout(() => setStep(i + 2), ms)),
          ...DEMO_PROGRESS_TIMERS.map((ms, i) => setTimeout(() => setProgress(DEMO_PROGRESS[i]), ms)),
        ];
      }
    } catch (e) {
      setWatching(false);
      setPhase("idle");
      push({ tone: "danger", text: e instanceof Error ? e.message : t("update.failed") });
    }
  };

  const currentCaption = board?.release
    ? `${board.release.distribution} ${board.release.version} (${board.release.revision})`
    : update ? `OpenWrt ${update.version_from}` : "…";

  // La fase real de owut, ya traducida, con el reparto cola/compilación
  // detrás. Vacía mientras el servidor no diga nada reconocible: entonces
  // se mantiene el mensaje indefinido de siempre (criterio de #1430).
  const progressLine = upgradeProgressLine(progress);
  const progressTiming = upgradeProgressTiming(progress);
  const progressText = progressLine
    ? [t(progressLine.key, progressLine.vars), progressTiming && t(progressTiming.key, progressTiming.vars)]
        .filter(Boolean)
        .join(" ")
    : "";

  const blocked = update ? !update.safe_to_proceed && !update.safe_with_reinstall : false;
  // Una release nueva de OpenWrt: la actualización de firmware de siempre.
  // #1177: los paquetes desactualizados ya no se anuncian aquí; solo se
  // muestra la actualización oficial del firmware.
  const showUpgrade = update !== undefined && update.available && !update.same_version;
  const showAction = showUpgrade;
  const upgradeRunning = watching || Boolean(update?.upgrade_started && !dismissedRef.current && phase === "idle");

  return (
    <Card index={0} title={t("update.title")} icon={Download}
      iconTone={showAction ? "warn" : "ok"} help="firmware"
      status={update === undefined ? undefined
        : upgradeRunning ? <Pill tone="warn">{t("update.pillRunning")}</Pill>
        : update.owut_present === false ? <Pill tone="warn">{t("update.pillNoOwut")}</Pill>
        : showUpgrade ? <Pill tone="warn">{t("update.pillNew")}</Pill>
        : <Pill tone="ok">{t("update.upToDate")}</Pill>}>
      {update === undefined ? (
        <SkeletonRows rows={1} />
      ) : (
        <>
          {/* #722: una sola fila, como la tarjeta de NetGrip. */}
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <span className="inline-flex items-center gap-2">
              <span className="text-small text-muted">{t("update.current")}</span>
              <span className="font-mono text-small font-medium">{currentCaption}</span>
              {showUpgrade && (
                <>
                  <span className="text-faint" aria-hidden="true">→</span>
                  <span className="font-mono text-small font-semibold text-warn">{update.version_to}</span>
                </>
              )}
            </span>

            <span className="inline-flex items-center gap-2">
              {update.owut_present === false ? (
                <Button variant="secondary" size="sm" loading={installing} onClick={installOwut}>
                  <Download size={14} aria-hidden="true" /> {t("update.installOwut")}
                </Button>
              ) : (
                showAction && (
                  <Button onClick={() => setConfirm(true)} disabled={blocked || phase !== "idle" || watching || update.upgrade_started}>
                    {t("update.updateNow")}
                  </Button>
                )
              )}
              {update.owut_present !== false && (
                <Button variant="secondary" size="sm" onClick={recheck} loading={checking}>
                  {t("update.checkNow")}
                </Button>
              )}
            </span>

            {/* Programación del firmware (#640): solo tiene sentido con owut. */}
            {update.owut_present !== false && sched && (
              <span className="ml-auto inline-flex flex-wrap items-center gap-x-3 gap-y-2">
                <span className="inline-flex items-center gap-1.5">
                  <span className="text-small">{t("update.scheduleTitle")}</span>
                  <HelpTip title={t("update.scheduleTitle")} body={t("update.scheduleHint")} />
                </span>
                {sched.config.enabled && (
                  <>
                    <Select
                      className="min-w-24"
                      aria-label={t("selfupdate.interval")}
                      value={sched.config.intervalHours <= 24 ? 24 : 168}
                      disabled={schedSaving}
                      onChange={(e) => saveSched({ intervalHours: Number(e.target.value) })}
                    >
                      <option value={24}>{t("selfupdate.daily")}</option>
                      <option value={168}>{t("selfupdate.weekly")}</option>
                    </Select>
                    <Select
                      className="min-w-20"
                      aria-label={t("selfupdate.window")}
                      value={sched.config.windowStart}
                      disabled={schedSaving}
                      onChange={(e) => {
                        const start = Number(e.target.value);
                        const end = start + 2 <= 24 ? start + 2 : start + 2 - 24;
                        void saveSched({ windowStart: start, windowEnd: end });
                      }}
                    >
                      {Array.from({ length: 24 }, (_, h) => (
                        <option key={h} value={h}>{String(h).padStart(2, "0")}:00</option>
                      ))}
                    </Select>
                  </>
                )}
                <Toggle
                  checked={sched.config.enabled}
                  busy={schedSaving}
                  onChange={(v) => saveSched({ enabled: v })}
                  label={t("update.scheduleTitle")}
                />
              </span>
            )}
          </div>

          {update.owut_present === false && (
            <Banner tone="warn" className="mt-3">{t("update.noOwut")}</Banner>
          )}
          {installing && <p className="mt-3 text-small text-muted">{t("update.installingOwut")}</p>}
          <InstallProgress job={installing ? job : null} />

          {showAction && update.warnings.length > 0 && (
            <ul className="mt-3 flex flex-col gap-1">
              {update.warnings.map((w) => (
                <li key={w} className="text-small text-muted">· {plainWarning(w, t)}</li>
              ))}
            </ul>
          )}
          {showAction && !update.safe_to_proceed && (
            <Banner tone="warn" className="mt-3">
              {update.missing_packages.length > 0
                ? t("update.missingPkgs", { list: update.missing_packages.join(", ") })
                : t("update.unsafe")}
              {update.safe_with_reinstall && <> {t("update.warnReinstall")}</>}
            </Banner>
          )}
        </>
      )}

      {!upgradeRunning && update?.upgrade_error && dismissedError !== update.upgrade_error && (
        <Banner tone="danger" className="mt-3" onDismiss={() => setDismissedError(update.upgrade_error || "")}>
          <span className="font-medium">{t("update.upgradeFailed")}:</span>{" "}
          <span className="whitespace-pre-line break-words">{update.upgrade_error}</span>
        </Banner>
      )}

      {phase === "background" && (
        <Banner tone="info" className="mt-3">
          {progressText ? (
            <>
              <span className="font-medium">{progressText}</span>
              <span className="block text-small mt-1">{t("update.runningBanner")}</span>
            </>
          ) : (
            t("update.runningBanner")
          )}
        </Banner>
      )}

      {health && dismissedHealth !== health.at && (
        <Banner
          tone={!health.ok ? "danger" : healthFindings(health) ? "warn" : "ok"}
          className="mt-3"
          onDismiss={() => setDismissedHealth(health.at)}
        >
          <span className="font-medium">
            {health.ok ? t("update.healthOk", { version: health.release || health.versionTo }) : t("update.healthBad", { version: health.release || health.versionTo })}
          </span>{" "}
          <span className="text-small">
            {t("update.healthMeasurements", {
              wan: health.wan ? t("update.healthWanUp", { gateway: health.gateway || "?" }) : t("update.healthWanDown"),
              dns: health.dns ? t("update.healthDnsOk") : t("update.healthDnsBad"),
              outbound: health.outbound,
              outboundOf: health.outboundOf,
              seconds: health.waitedSeconds,
            })}
          </span>
          {(health.missingPackages?.length ?? 0) > 0 && (
            <span className="block text-small mt-1">{t("update.healthMissingPkgs", { list: health.missingPackages!.join(", ") })}</span>
          )}
          {(health.reenabledServices?.length ?? 0) > 0 && (
            <span className="block text-small mt-1">{t("update.healthReenabled", { list: health.reenabledServices!.join(", ") })}</span>
          )}
          {(health.stillDisabled?.length ?? 0) > 0 && (
            <span className="block text-small mt-1">{t("update.healthStillDisabled", { list: health.stillDisabled!.join(", ") })}</span>
          )}
        </Banner>
      )}

      <ConfirmDialog
        open={confirm}
        onClose={() => setConfirm(false)}
        onConfirm={start}
        title={t("update.confirmTitle")}
        consequence={t("update.confirmConsequence")}
        confirmLabel={t("update.updateNow")}
      />

      <WaitOverlay
        open={phase === "overlay"}
        title={t("update.overlayTitle")}
        subtitle={progressText || undefined}
        steps={STEP_KEYS.map((k) => t(k))}
        step={step}
        onBackground={() => setPhase("background")}
      />
    </Card>
  );
}
