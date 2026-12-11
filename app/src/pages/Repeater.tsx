import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Radio } from "lucide-react";
import { api } from "../api";
import type { RepeaterProbe, RepeaterScan } from "../types";
import { Banner, Button, Card, EmptyState, Field, Input, Pill, SkeletonRows, Toggle, useToast } from "../components/ui";
import { InstallProgress, useInstallJob } from "../components/wizard/common";

/** Repetidor de viaje (#1101). El trabajo lo hace travelmate: esta página
 *  enciende el servicio, lista sus uplinks y añade uno nuevo. La clave nunca
 *  vuelve del servidor (solo `has_key`), así que dejarla vacía al guardar
 *  significa "mantener la que hay". */
export function RepeaterPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<RepeaterProbe>();
  const [busy, setBusy] = useState(false);
  const [ssid, setSsid] = useState("");
  const [key, setKey] = useState("");
  const [radio, setRadio] = useState("");
  const [scan, setScan] = useState<RepeaterScan[]>();
  const [scanning, setScanning] = useState(false);
  // travelmate is a package, not something to send the user to another page
  // for: the page that needs it is this one.
  const [installError, setInstallError] = useState<string>();
  const [pkgAvailable, setPkgAvailable] = useState<boolean>();
  const { job, running, begin } = useInstallJob();

  const load = useCallback(() => {
    api.repeater().then(setProbe).catch(() => setProbe(undefined));
  }, []);
  useEffect(() => { load(); }, [load]);

  useEffect(() => {
    if (!probe || probe.installed) return;
    let cancelled = false;
    api.optionalPackages()
      .then((r) => {
        const entry = r.packages.find((p) => p.id === "travelmate");
        if (!cancelled) setPkgAvailable(entry?.available !== false);
      })
      .catch(() => {
        // Without the catalog the button is still offered: the backend
        // answers with the real reason when the feeds do not carry it.
        if (!cancelled) setPkgAvailable(undefined);
      });
    return () => { cancelled = true; };
  }, [probe]);

  const installTravelmate = async () => {
    setInstallError(undefined);
    try {
      const res = await begin(() => api.wizardPackages(["travelmate"]));
      if (res.phase === "error") {
        setInstallError(res.error || t("repeater.installFailed"));
        return;
      }
      push({ tone: "ok", text: t("repeater.installDone") });
    } catch (e) {
      setInstallError(e instanceof Error ? e.message : String(e));
    } finally {
      load();
    }
  };

  const run = async (fn: () => Promise<{ state?: RepeaterProbe; error?: string; status?: string }>) => {
    setBusy(true);
    try {
      const res = await fn();
      if (res.error) push({ tone: "danger", text: res.error });
      if (res.state) setProbe(res.state);
      else load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const add = () => {
    const name = ssid.trim();
    if (!name) return;
    void run(() => api.setRepeaterUplink({ ssid: name, key, radio: radio.trim(), enabled: true })).then(() => {
      setSsid("");
      setKey("");
      setRadio("");
      push({ tone: "ok", text: t("repeater.saved") });
    });
  };

  const runScan = async () => {
    setScanning(true);
    try {
      const res = await api.repeaterScan();
      setScan(res.scan ?? []);
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setScanning(false);
    }
  };

  const pick = (row: RepeaterScan) => {
    setSsid(row.ssid);
    if (probe?.radio) setRadio(probe.radio);
  };

  if (!probe) return <Card title={t("repeater.title")} icon={Radio}><SkeletonRows rows={4} /></Card>;

  if (!probe.installed) {
    return (
      <Card title={t("repeater.title")} icon={Radio} iconTone="accent" help="repeater">
        <EmptyState
          small
          illustration={<Radio size={40} />}
          title={t("repeater.notInstalledTitle")}
          body={t("repeater.notInstalledBody")}
          action={pkgAvailable === false
            ? <p className="text-caption text-muted">{t("repeater.installUnavailable")}</p>
            : <Button variant="primary" loading={running} onClick={() => void installTravelmate()}>
                {t("repeater.install")}
              </Button>}
        />
        <div className="mt-3"><InstallProgress job={job} /></div>
        {installError && <Banner tone="danger" className="mt-3">{installError}</Banner>}
      </Card>
    );
  }

  return (
    <Card title={t("repeater.title")} icon={Radio} iconTone="accent" help="repeater">
      <div className="flex flex-col gap-4">
        <Banner tone="info">{t("repeater.travelmateNote")}</Banner>

        {!probe.setup_done && (
          <Banner tone="warn">
            <div className="flex flex-wrap items-center gap-2">
              <span>{t("repeater.setupNeeded")}</span>
              <Button
                variant="secondary"
                disabled={busy}
                loading={busy}
                onClick={() => void run(() => api.repeaterSetup())}
              >
                {t("repeater.setupRun")}
              </Button>
            </div>
          </Banner>
        )}

        <div className="flex flex-wrap items-center gap-3">
          <Pill tone={probe.running ? "ok" : "muted"} live={probe.running}>
            {probe.running ? t("repeater.running") : t("repeater.stopped")}
          </Pill>
          {probe.captive && <Pill tone="accent">{t("repeater.captive")}</Pill>}
          <span className="ml-auto flex items-center gap-2">
            <span className="text-small text-muted">{t("repeater.enabled")}</span>
            <Toggle checked={probe.enabled} busy={busy} label={t("repeater.enabled")}
              onChange={(v) => void run(() => api.setRepeaterEnabled(v))} />
          </span>
        </div>

        <div>
          <p className="text-small font-medium">{t("repeater.uplinks")}</p>
          <ul className="mt-2 divide-y divide-border/60">
            {probe.uplinks.length === 0 && <li className="py-2 text-small text-muted">{t("repeater.noUplinks")}</li>}
            {probe.uplinks.map((u) => (
              <li key={u.section} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-small">
                <span className="font-medium">{u.ssid}</span>
                {u.radio && <span className="text-muted">{u.radio}</span>}
                {u.has_key ? <Pill tone="muted">{t("repeater.withKey")}</Pill> : <Pill tone="warn">{t("repeater.open")}</Pill>}
                <span className="ml-auto flex items-center gap-3">
                  <Toggle
                    checked={u.enabled}
                    busy={busy}
                    label={t("repeater.enableUplink")}
                    onChange={(v) => void run(() => api.setRepeaterUplinkEnabled(u.section, v))}
                  />
                  {u.section.startsWith("ng_") && (
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={busy}
                      onClick={() => void run(() => api.repeaterUplinkDelete(u.section))}
                    >
                      {t("repeater.removeUplink")}
                    </Button>
                  )}
                </span>
              </li>
            ))}
          </ul>
        </div>

        <div className="border-t border-border pt-4">
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="secondary" onClick={() => void runScan()} loading={scanning} disabled={busy}>
              {t("repeater.scan")}
            </Button>
            <span className="text-small text-muted">{t("repeater.scanHint")}</span>
          </div>
          {scan && (
            scan.length === 0 ? (
              <p className="mt-2 text-small text-muted">{t("repeater.scanEmpty")}</p>
            ) : (
              <ul className="mt-2 max-h-64 divide-y divide-border/60 overflow-y-auto">
                {scan.map((row, i) => (
                  <li key={`${row.bssid || row.ssid}-${i}`} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-small">
                    <span className="font-medium">{row.hidden ? t("repeater.hidden") : row.ssid || "—"}</span>
                    <span className="text-muted">{t("repeater.scanQuality", { q: row.quality })}</span>
                    {row.channel ? <span className="text-muted">ch{row.channel}</span> : null}
                    <Pill tone={row.encrypted ? "muted" : "warn"}>{row.encrypted ? t("repeater.encrypted") : t("repeater.open")}</Pill>
                    {!row.hidden && (
                      <Button className="ml-auto" size="sm" variant="ghost" onClick={() => pick(row)}>
                        {t("repeater.pick")}
                      </Button>
                    )}
                  </li>
                ))}
              </ul>
            )
          )}
        </div>

        <form className="grid grid-cols-1 gap-3 border-t border-border pt-4 md:grid-cols-4" onSubmit={(e) => { e.preventDefault(); add(); }}>
          <Field label={t("repeater.ssid")}>
            <Input value={ssid} onChange={(e) => setSsid(e.target.value)} placeholder="Hotel WiFi" />
          </Field>
          <Field label={t("repeater.key")}>
            <Input type="password" value={key} onChange={(e) => setKey(e.target.value)} placeholder={t("repeater.keyPlaceholder")} />
          </Field>
          <Field label={t("repeater.radio")}>
            <Input value={radio} onChange={(e) => setRadio(e.target.value)} placeholder="radio1" />
          </Field>
          <div className="flex items-end">
            <Button type="submit" disabled={busy || !ssid.trim()} loading={busy}>{t("repeater.add")}</Button>
          </div>
        </form>
      </div>
    </Card>
  );
}
