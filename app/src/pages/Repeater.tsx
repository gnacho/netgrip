import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowLeft, Radio, RefreshCw, Wifi } from "lucide-react";
import { api } from "../api";
import type { RepeaterProbe, RepeaterScan } from "../types";
import { Button, Card, Input, Pill, SkeletonRows, Toggle, useToast } from "../components/ui";
import { InstallProgress, useInstallJob } from "../components/wizard/common";

/**
 * Extend Wi-Fi (#1101): connect this router to a Wi-Fi network it can already
 * see, so its own radios extend that network. travelmate does the work; this
 * page is the front door to it.
 *
 * The layout follows one path, the way the rest of the panel does: first pick
 * a network (Scan), then give it the key. The package and the uplink are only
 * prepared when the operator actually connects, not up front, and none of it
 * is announced as a warning: a missing package is a step inside the flow, not
 * an alarm banner.
 */
export function RepeaterPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<RepeaterProbe>();
  const [busy, setBusy] = useState(false);
  const [scan, setScan] = useState<RepeaterScan[]>();
  const [scanning, setScanning] = useState(false);
  // The network being configured and its form values. Selecting a scanned row
  // fills ssid and opens the key field; a manual entry opens the same form.
  const [picked, setPicked] = useState<{ ssid: string; secured: boolean }>();
  const [key, setKey] = useState("");
  const [radio, setRadio] = useState("");
  const [manual, setManual] = useState(false);
  const [manualSsid, setManualSsid] = useState("");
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
      .catch(() => { if (!cancelled) setPkgAvailable(undefined); });
    return () => { cancelled = true; };
  }, [probe]);

  const installTravelmate = async () => {
    setInstallError(undefined);
    try {
      const res = await begin(() => api.wizardPackages(["travelmate"]));
      if (res.phase === "error") { setInstallError(res.error || t("repeater.installFailed")); return; }
      push({ tone: "ok", text: t("repeater.installDone") });
    } catch (e) {
      setInstallError(e instanceof Error ? e.message : String(e));
    } finally {
      load();
    }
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

  // Connect: prepare the engine (package + one-time uplink) quietly, then add
  // the network. The uplink setup runs only here, the first time, not as a
  // banner the operator has to clear before doing anything.
  const connect = async (ssid: string, secured: boolean) => {
    const name = ssid.trim();
    if (!name) return;
    setBusy(true);
    try {
      if (!probe?.setup_done) {
        await api.repeaterSetup().catch(() => undefined);
      }
      const res = await api.setRepeaterUplink({ ssid: name, key: secured ? key : "", radio: radio.trim(), enabled: true });
      if (res.state) setProbe(res.state);
      if (!probe?.enabled) await api.setRepeaterEnabled(true).then((r) => r.state && setProbe(r.state)).catch(() => undefined);
      push({ tone: "ok", text: t("repeater.connected", { name }) });
      setPicked(undefined); setKey(""); setRadio(""); setManual(false); setManualSsid(""); setScan(undefined);
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const toggleService = async (v: boolean) => {
    setBusy(true);
    try {
      const r = await api.setRepeaterEnabled(v);
      if (r.state) setProbe(r.state);
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally { setBusy(false); }
  };

  const removeUplink = async (section: string) => {
    setBusy(true);
    try {
      const r = await api.repeaterUplinkDelete(section);
      if (r.state) setProbe(r.state); else load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally { setBusy(false); }
  };

  if (!probe) return <Card title={t("repeater.title")} icon={Radio}><SkeletonRows rows={3} /></Card>;

  const hasUplinks = probe.uplinks.length > 0;
  const startingPoint = (
    <div className="mx-auto w-full max-w-2xl">
      <div className="flex items-center gap-3 rounded-xl border border-border/70 bg-surface p-4">
        <span className="flex h-12 w-12 shrink-0 items-center justify-center rounded-lg bg-accent-soft text-accent" aria-hidden="true">
          <Wifi size={22} />
        </span>
        <div className="min-w-0 flex-1">
          <p className="text-body font-semibold">{t("repeater.chooseTitle")}</p>
          <p className="text-small text-muted">{t("repeater.chooseBody")}</p>
        </div>
        {probe.installed ? (
          <Button variant="secondary" loading={scanning} onClick={() => void runScan()}>{t("repeater.scanShort")}</Button>
        ) : (
          <Button variant="secondary" loading={running} disabled={pkgAvailable === false} onClick={() => void installTravelmate()}>
            {t("repeater.enable")}
          </Button>
        )}
      </div>
      {running && <div className="mt-3"><InstallProgress job={job} /></div>}
      {!probe.installed && pkgAvailable === false && (
        <p className="mt-2 text-caption text-muted">{t("repeater.installUnavailable")}</p>
      )}
      {installError && <p className="mt-2 text-small text-danger">{installError}</p>}
    </div>
  );

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <div>
        <p className="text-caption font-medium uppercase tracking-wide text-muted">{t("repeater.general")}</p>
        <div className="mt-1 flex items-center gap-2.5">
          <span className="flex h-8 w-8 items-center justify-center rounded-md bg-accent-soft text-accent" aria-hidden="true">
            <Wifi size={18} />
          </span>
          <h1 className="text-h1">{t("repeater.title")}</h1>
        </div>
        <p className="mt-1 text-small text-muted">{t("repeater.subtitle")}</p>
      </div>

      {/* Keyboard-shortcut-free path: scan, pick, key. The saved list sits
          below when there is one, so the primary action stays on top. */}
      {!scan && !manual && !picked ? (
        startingPoint
      ) : (
        <Card title={scan ? t("repeater.nearbyTitle") : t("repeater.manualTitle")}
          action={
            <button type="button" onClick={() => { setScan(undefined); setManual(false); setPicked(undefined); }}
              className="inline-flex items-center gap-1 text-small text-muted hover:text-text ring-focus rounded-sm">
              <ArrowLeft size={14} aria-hidden="true" />{t("repeater.back")}
            </button>
          }>
          {manual ? (
            <div className="flex flex-col gap-3">
              <Input value={manualSsid} onChange={(e) => setManualSsid(e.target.value)} placeholder={t("repeater.networkName")} />
              {picked ? (
                <ConnectForm ssid={picked.ssid} secured={picked.secured} keyValue={key} setKey={setKey}
                  radio={radio} setRadio={setRadio} busy={busy} t={t}
                  onCancel={() => setPicked(undefined)}
                  onConnect={() => void connect(picked.ssid, picked.secured)} />
              ) : (
                <Button disabled={!manualSsid.trim()} onClick={() => setPicked({ ssid: manualSsid, secured: true })}>
                  {t("repeater.next")}
                </Button>
              )}
            </div>
          ) : picked ? (
            <ConnectForm ssid={picked.ssid} secured={picked.secured} keyValue={key} setKey={setKey}
              radio={radio} setRadio={setRadio} busy={busy} t={t}
              onCancel={() => setPicked(undefined)}
              onConnect={() => void connect(picked.ssid, picked.secured)} />
          ) : (
            <div className="flex flex-col gap-1">
              <div className="mb-1 flex items-center gap-2">
                <Button size="sm" variant="ghost" loading={scanning} onClick={() => void runScan()}>
                  <RefreshCw size={13} aria-hidden="true" />{t("repeater.rescan")}
                </Button>
                <button type="button" onClick={() => setManual(true)}
                  className="ml-auto text-small text-muted hover:text-text ring-focus rounded-sm">{t("repeater.enterManually")}</button>
              </div>
              {scan && scan.length === 0 && <p className="py-2 text-small text-muted">{t("repeater.scanEmpty")}</p>}
              {scan?.map((row, i) => (
                <button key={`${row.bssid || row.ssid}-${i}`} type="button" disabled={busy}
                  onClick={() => setPicked({ ssid: row.hidden ? "" : row.ssid, secured: row.encrypted })}
                  className="flex items-center gap-3 rounded-lg px-2 py-2.5 text-left ring-focus transition-colors hover:bg-surface-2">
                  <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-surface-2 text-muted" aria-hidden="true">
                    <Wifi size={16} />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-small font-medium">{row.hidden ? t("repeater.hidden") : row.ssid || "—"}</span>
                    <span className="block text-caption text-muted">
                      {t("repeater.scanQuality", { q: row.quality })}{row.channel ? ` · ch${row.channel}` : ""}
                    </span>
                  </span>
                  <Pill tone={row.encrypted ? "muted" : "warn"}>{row.encrypted ? t("repeater.encrypted") : t("repeater.open")}</Pill>
                </button>
              ))}
            </div>
          )}
        </Card>
      )}

      {/* Saved networks and the master switch, only when there is something to
          manage. Enabling the service happens as part of connecting the first
          network, so there is no switch to arm beforehand. */}
      {hasUplinks && (
        <Card title={t("repeater.savedTitle")}
          action={
            <span className="flex items-center gap-2">
              <span className="text-small text-muted">{t("repeater.enabled")}</span>
              <Toggle checked={probe.enabled} busy={busy} label={t("repeater.enabled")} onChange={(v) => void toggleService(v)} />
            </span>
          }>
          <ul className="flex flex-col divide-y divide-border/60">
            {probe.uplinks.map((u) => (
              <li key={u.section} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2.5 first:pt-0 last:pb-0 text-small">
                <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-surface-2 text-muted" aria-hidden="true">
                  <Wifi size={14} />
                </span>
                <span className="min-w-0">
                  <span className="block truncate font-medium">{u.ssid}</span>
                  <span className="block text-caption text-muted">
                    {u.radio || "—"}{u.has_key ? "" : ` · ${t("repeater.open")}`}
                  </span>
                </span>
                <span className="ml-auto flex items-center gap-3">
                  <Toggle checked={u.enabled} busy={busy} label={t("repeater.enableUplink")}
                    onChange={(v) => void api.setRepeaterUplinkEnabled(u.section, v).then((r) => r.state && setProbe(r.state)).catch(() => undefined)} />
                  {u.section.startsWith("ng_") && (
                    <button type="button" disabled={busy} onClick={() => void removeUplink(u.section)}
                      className="text-caption text-muted hover:text-danger ring-focus rounded-sm">{t("repeater.removeUplink")}</button>
                  )}
                </span>
              </li>
            ))}
          </ul>
          {probe.running && <Pill tone="ok" live>{t("repeater.running")}</Pill>}
        </Card>
      )}
    </div>
  );
}

/** The key step, shared by a scanned network and a manual one. The radio is
 *  prefilled from the probe when known, and only shown open networks skip the
 *  key field. */
function ConnectForm({ ssid, secured, keyValue, setKey, radio, setRadio, busy, t, onConnect, onCancel }: {
  ssid: string;
  secured: boolean;
  keyValue: string;
  setKey: (v: string) => void;
  radio: string;
  setRadio: (v: string) => void;
  busy: boolean;
  t: (k: string, o?: Record<string, unknown>) => string;
  onConnect: () => void;
  onCancel: () => void;
}) {
  return (
    <div className="flex flex-col gap-3">
      <p className="text-small">
        <span className="text-muted">{t("repeater.connectingTo")} </span>
        <span className="font-medium">{ssid || t("repeater.hidden")}</span>
      </p>
      {secured && (
        <Input type="password" value={keyValue} onChange={(e) => setKey(e.target.value)} placeholder={t("repeater.keyPlaceholder")} />
      )}
      <Input value={radio} onChange={(e) => setRadio(e.target.value)} placeholder={t("repeater.radioPlaceholder")} />
      <div className="flex items-center gap-2">
        <Button variant="secondary" onClick={onCancel} disabled={busy}>{t("common.cancel")}</Button>
        <Button loading={busy} disabled={secured && !keyValue.trim()} onClick={onConnect}>{t("repeater.connect")}</Button>
      </div>
    </div>
  );
}
