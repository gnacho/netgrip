import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ShieldAlert, ShieldOff } from "lucide-react";
import { api } from "../../api";
import type { DMZProbe } from "../../types";
import { ActionBanner, Button, Card, ConfirmDialog, Pill, SkeletonRows } from "../ui";
import { useActionCycle } from "../wifi/action";

/**
 * DMZ (#828): un equipo de la LAN recibe todo el tráfico entrante. Es lo que
 * pide una consola con NAT abierto, y es peligroso: ese equipo pierde la
 * protección del router. Por eso el botón no es un interruptor, es un
 * "poner en DMZ" con confirmación que nombra el equipo y su dirección.
 */
export function DMZCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<DMZProbe>();
  const [target, setTarget] = useState("");
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [confirmOff, setConfirmOff] = useState(false);
  const { phase, detail, busy, run, clear } = useActionCycle();

  useEffect(() => {
    api.dmz().then(setProbe).catch(() => {});
  }, []);

  const apply = (host: string) => {
    void run(() => api.setDMZ(host, true)).then((res) => {
      if (res?.status === "applied") setProbe(res.state);
    });
  };

  if (!probe) return <Card index={index} icon={ShieldAlert} title={t("dmz.title")}><SkeletonRows rows={2} /></Card>;
  if (!probe.applicable) return null;

  const chosen = probe.devices?.find((d) => d.ip === target);
  const active = probe.enabled;

  return (
    <Card index={index} icon={active ? ShieldAlert : ShieldOff} iconTone={active ? "warn" : "muted"} title={t("dmz.title")} help="dmz">
      <div className="flex flex-wrap items-start gap-3">
        <div className="flex-1 min-w-0">
          {active ? (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <Pill tone="warn">{t("dmz.active")}</Pill>
                <span className="font-mono text-small">{probe.host}</span>
              </div>
              <p className="mt-1 text-small text-muted">{t("dmz.activeHint")}</p>
            </>
          ) : (
            <p className="text-small text-muted">{t("dmz.desc")}</p>
          )}
          {probe.foreign && (
            <p className="mt-1 text-caption text-warn">{t("dmz.foreign", { host: probe.host })}</p>
          )}
        </div>
        {active ? (
          <Button size="sm" variant="secondary" disabled={busy} onClick={() => setConfirmOff(true)}>
            {t("dmz.remove")}
          </Button>
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <select
              value={target}
              onChange={(e) => setTarget(e.target.value)}
              aria-label={t("dmz.choose")}
              className="rounded-md border border-border bg-surface px-2 py-1.5 text-small"
            >
              <option value="">{t("dmz.choose")}</option>
              {(probe.devices ?? []).map((d) => (
                <option key={d.ip} value={d.ip}>
                  {d.name ? `${d.name} · ${d.ip}` : d.ip}
                </option>
              ))}
            </select>
            <Button size="sm" disabled={!target || busy} onClick={() => setConfirmOpen(true)}>
              {t("dmz.put")}
            </Button>
          </div>
        )}
      </div>

      {phase && (
        <div className="mt-3">
          <ActionBanner
            phase={phase}
            text={phase === "done" ? t("dmz.saved") : undefined}
            detail={detail}
            onDone={clear}
          />
        </div>
      )}

      <ConfirmDialog
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        onConfirm={() => { setConfirmOpen(false); apply(target); }}
        title={t("dmz.confirmTitle")}
        consequence={t("dmz.confirmBody", { host: chosen?.name ?? target, ip: target })}
        confirmLabel={t("dmz.put")}
      />
      <ConfirmDialog
        open={confirmOff}
        onClose={() => setConfirmOff(false)}
        onConfirm={() => { setConfirmOff(false); apply(""); }}
        title={t("dmz.removeTitle")}
        consequence={t("dmz.removeBody", { ip: probe.host ?? "" })}
        confirmLabel={t("dmz.remove")}
      />
    </Card>
  );
}
