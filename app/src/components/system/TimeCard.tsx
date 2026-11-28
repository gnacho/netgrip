import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Clock, Search } from "lucide-react";
import { api } from "../../api";
import type { TimeProbe } from "../../types";
import { ActionBanner, Card, Field, Input, Pill, SkeletonRows } from "../ui";
import { useActionCycle } from "../wifi/action";

/**
 * Reloj del router (#822). Sin zona el sistema cuenta en UTC y todas las
 * fechas del panel salen desfasadas, así que la tarjeta enseña la hora local
 * resultante junto al ajuste: es la única forma de ver que se aplicó.
 */
export function TimeCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<TimeProbe>();
  const [query, setQuery] = useState("");
  const [zone, setZone] = useState("");
  const [ntp, setNtp] = useState("");
  const { phase, detail, busy, run, clear } = useActionCycle();

  useEffect(() => {
    api.time().then((p) => {
      setProbe(p);
      setZone(p.zone);
      setNtp(p.ntp_server);
    }).catch(() => {});
  }, []);

  const zones = useMemo(() => {
    const list = probe?.zones ?? [];
    const q = query.trim().toLowerCase();
    if (!q) return list;
    return list.filter((z) => z.id.toLowerCase().includes(q) || z.label.toLowerCase().includes(q));
  }, [probe, query]);

  const save = () => {
    const patch: { zone?: string; ntp_server?: string } = {};
    if (zone && zone !== probe?.zone) patch.zone = zone;
    if (ntp !== (probe?.ntp_server ?? "")) patch.ntp_server = ntp;
    if (Object.keys(patch).length === 0) return;
    void run(() => api.setTime(patch)).then((res) => {
      if (res) setProbe(res.state);
    });
  };

  const zoneLabel = (id: string) => probe?.zones.find((z) => z.id === id)?.label ?? id;
  const localTime = probe ? formatLocal(probe.local_time, probe.zone) : "";
  const utcLabel = probe ? formatLocal(probe.utc, "UTC") : "";

  return (
    <Card index={index} icon={Clock} iconTone="teal" title={t("clock.title")} help="clock">
      {!probe ? (
        <SkeletonRows rows={3} />
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <p className="stat-lg font-mono">{localTime}</p>
            <Pill tone={probe.zone ? "ok" : "warn"}>
              {probe.zone || t("clock.noZone")}
            </Pill>
            {!probe.ntp_synced ? <Pill tone="muted">{t("clock.ntpOff")}</Pill> : null}
          </div>
          {!probe.zone && <p className="mt-1 text-small text-muted">{t("clock.noZoneHint")}</p>}

          <div className="mt-4 grid gap-3 sm:grid-cols-2">
            <div>
              <Field label={t("clock.searchLabel")}>
                <Input
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder={t("clock.searchPlaceholder")}
                  icon={Search}
                  aria-label={t("clock.searchLabel")}
                />
              </Field>
              <div className="mt-2 max-h-56 overflow-y-auto rounded-md border border-border">
                {zones.length === 0 ? (
                  <p className="p-3 text-small text-muted">{t("clock.noMatches")}</p>
                ) : (
                  zones.map((z) => (
                    <button
                      key={z.id}
                      type="button"
                      onClick={() => setZone(z.id)}
                      aria-pressed={zone === z.id}
                      className={`flex w-full items-center justify-between gap-3 px-3 py-2 text-left text-small ring-focus transition-colors hover:bg-surface-2 ${
                        zone === z.id ? "bg-accent-soft text-accent" : ""
                      }`}
                    >
                      <span className="truncate">{z.label}</span>
                      <span className="shrink-0 font-mono text-caption text-faint">{z.id}</span>
                    </button>
                  ))
                )}
              </div>
            </div>
            <div className="flex flex-col gap-3">
              <Field label={t("clock.ntpLabel")} mono hint={t("clock.ntpHint")}>
                <Input
                  value={ntp}
                  onChange={(e) => setNtp(e.target.value)}
                  placeholder={t("clock.ntpPlaceholder")}
                  aria-label={t("clock.ntpLabel")}
                />
              </Field>
              <p className="text-caption text-muted">
                {t("clock.preview", { zone: zone ? zoneLabel(zone) : t("clock.noZone"), utc: utcLabel })}
              </p>
            </div>
          </div>

          <div className="mt-3 flex items-center gap-2">
            <button
              type="button"
              onClick={save}
              disabled={busy || !zone || (zone === probe.zone && ntp === (probe.ntp_server ?? ""))}
              className="inline-flex items-center gap-1.5 rounded-md bg-accent px-3 py-1.5 text-small font-medium text-on-accent ring-focus transition-opacity disabled:opacity-50"
            >
              {t("clock.save")}
            </button>
          </div>

          {phase && (
            <div className="mt-3">
              <ActionBanner
                phase={phase}
                text={phase === "done" ? t("clock.saved") : undefined}
                detail={detail}
                onDone={clear}
              />
            </div>
          )}
        </>
      )}
    </Card>
  );
}

/** La hora que el router cree tener, en su zona. Se formatea con el locale
 *  del navegador y el nombre de zona que el propio router declara, para que
 *  se vea el efecto del cambio sin recargar nada. */
function formatLocal(iso: string, zone: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  try {
    return d.toLocaleString(undefined, {
      timeZone: zone || "UTC",
      year: "numeric", month: "2-digit", day: "2-digit",
      hour: "2-digit", minute: "2-digit",
    });
  } catch {
    return d.toUTCString();
  }
}
