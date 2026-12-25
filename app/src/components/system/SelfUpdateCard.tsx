import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Sparkles } from "lucide-react";
import { api } from "../../api";
import type { SelfUpdateSchedule } from "../../types";
import { Button, Card, HelpTip, Pill, Select, SkeletonRows, Toggle } from "../ui";
import { SelfUpdateDialog } from "./SelfUpdateDialog";
import { parseLastResult } from "../../lib/selfupdateResult";
import { useSelfUpdateCheck } from "../../hooks/useSelfUpdateCheck";

const fmtTime = (unix: number) =>
  unix > 0 ? new Date(unix * 1000).toLocaleString() : "-";

export function SelfUpdateCard({ index = 2 }: { index?: number }) {
  const { t } = useTranslation();
  // El estado del programador se nombra con una clave compuesta, y hasta
  // #1382 se partia por el espacio: "error: check failed" pedia
  // "selfupdate.result_error:" y, con los dos puntos haciendo de separador de
  // namespace en i18next, el aviso se quedaba sin texto justo cuando la
  // comprobacion habia fallado. El corte vive en lib/, probado sin React.
  const lastResultText = (lastResult: string) => {
    const parsed = parseLastResult(lastResult);
    return parsed ? t(parsed.key, { detail: parsed.detail }) : "-";
  };
  // The check is shared with the ribbon and revalidated there: Settings keeps
  // a visited section mounted and only hides it, so a card that fetched once
  // on mount went on offering an update applied from a shell, the scheduler or
  // another tab until the page was reloaded (#1440).
  const { check, pending, refresh } = useSelfUpdateCheck();
  const [sched, setSched] = useState<SelfUpdateSchedule>();
  const [saving, setSaving] = useState(false);
  const [savedAt, setSavedAt] = useState(0);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [checking, setChecking] = useState(false);
  const [checkedAt, setCheckedAt] = useState(0);

  useEffect(() => {
    api.selfUpdateSchedule().then(setSched).catch(() => {});
  }, []);

  // El botón pide refresh: sin él la respuesta sale de la caché del servidor
  // (5 min), así que pulsarlo devolvía lo mismo sin consultar nada. Y como el
  // resultado habitual es "estás al día", sin la hora de comprobación no se
  // distingue de un botón muerto (#1336).
  const recheck = async () => {
    setChecking(true);
    // Sin respuesta no hay hora que enseñar: el estado anterior se conserva.
    if (await refresh()) setCheckedAt(Date.now());
    setChecking(false);
  };

  const save = async (patch: Parameters<typeof api.selfUpdateScheduleSave>[0]) => {
    setSaving(true);
    try {
      await api.selfUpdateScheduleSave(patch);
      const fresh = await api.selfUpdateSchedule();
      setSched(fresh);
      setSavedAt(Date.now());
    } catch {
      /* the card keeps showing the previous config on failure */
    } finally {
      setSaving(false);
    }
  };

  const cfg = sched?.config;
  const st = sched?.state;

  return (
    <Card index={index} title={t("selfupdate.title")} icon={Sparkles}
      action={check && !check.packager && (check.check_error
        ? <Pill tone="danger">{t("selfupdate.checkFailed")}</Pill>
        : pending
          ? <Pill tone="warn">{t("selfupdate.available")}</Pill>
          : <Pill tone="ok">{t("selfupdate.upToDate")}</Pill>)}>
      {!check ? (
        <SkeletonRows rows={1} />
      ) : (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          {/* Versión, comprobación y actualización */}
          <span className="inline-flex items-center gap-2">
            <span className="text-small text-muted">{t("selfupdate.current")}</span>
            <span className="font-mono text-small font-medium">{check.current}</span>
            {pending && (
              <>
                <span className="text-faint" aria-hidden="true">→</span>
                <span className="font-mono text-small font-semibold text-warn">{check.latest}</span>
              </>
            )}
          </span>

          <span className="inline-flex items-center gap-2">
            {pending && (
              <Button size="sm" onClick={() => setDialogOpen(true)}>{t("selfupdate.update")}</Button>
            )}
            {!check.packager && <Button size="sm" variant="secondary" loading={checking} onClick={recheck}>
              {t("selfupdate.checkNow")}
            </Button>}
            {checkedAt > 0 && !checking && (
              <span className="text-small text-muted" aria-live="polite">
                {t("selfupdate.checkedAt", { time: new Date(checkedAt).toLocaleTimeString() })}
              </span>
            )}
          </span>

          {check.packager && (
            <span className="text-small text-muted">{t("selfupdate.packaged")}</span>
          )}

          {check.check_error && (
            <span className="text-small text-danger">{t("selfupdate.checkFailedHint")}</span>
          )}

          {/* Actualización automática, en la misma línea (#639) */}
          {cfg && !check.packager && (
            <span className="ml-auto inline-flex flex-wrap items-center gap-x-3 gap-y-2">
              <span className="inline-flex items-center gap-1.5">
                <span className="text-small">{t("selfupdate.auto")}</span>
                <HelpTip
                  title={t("selfupdate.auto")}
                  body={`${t("selfupdate.autoHint")}${st ? ` · ${t("selfupdate.lastCheck")}: ${fmtTime(st.lastCheck)} · ${t("selfupdate.lastResult")}: ${lastResultText(st.lastResult)}` : ""}`}
                />
              </span>
              {cfg.enabled && (
                <>
                  <Select
                    className="min-w-24"
                    aria-label={t("selfupdate.interval")}
                    value={cfg.intervalHours <= 24 ? 24 : 168}
                    disabled={saving}
                    onChange={(e) => save({ intervalHours: Number(e.target.value) })}
                  >
                    <option value={24}>{t("selfupdate.daily")}</option>
                    <option value={168}>{t("selfupdate.weekly")}</option>
                  </Select>
                  <Select
                    className="min-w-20"
                    aria-label={t("selfupdate.window")}
                    value={cfg.windowStart}
                    disabled={saving}
                    onChange={(e) => {
                      const start = Number(e.target.value);
                      const end = start + 2 <= 24 ? start + 2 : start + 2 - 24;
                      void save({ windowStart: start, windowEnd: end });
                    }}
                  >
                    {Array.from({ length: 24 }, (_, h) => (
                      <option key={h} value={h}>
                        {String(h).padStart(2, "0")}:00
                      </option>
                    ))}
                  </Select>
                </>
              )}
              <Toggle
                checked={cfg.enabled}
                disabled={saving}
                onChange={(v) => save({ enabled: v })}
              />
              {savedAt > 0 && Date.now() - savedAt < 4000 && (
                <span className="text-xs text-ok">{t("selfupdate.saved")}</span>
              )}
            </span>
          )}
        </div>
      )}

      <SelfUpdateDialog open={dialogOpen} onClose={() => setDialogOpen(false)} initialCheck={check} />
    </Card>
  );
}
