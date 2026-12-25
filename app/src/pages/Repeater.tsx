import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowLeft, Radio, RefreshCw, Wifi } from "lucide-react";
import { api } from "../api";
import { usePolling } from "../hooks/usePolling";
import type { RepeaterProbe, RepeaterScan, RepeaterUplink } from "../types";
import { Button, Card, Input, Pill, Select, SkeletonRows, Toggle, useToast } from "../components/ui";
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
  const [picked, setPicked] = useState<{ ssid: string; secured: boolean; radio?: string; encryption?: string }>();
  const [key, setKey] = useState("");
  const [radio, setRadio] = useState("");
  const [randomMac, setRandomMac] = useState(false);
  const [manual, setManual] = useState(false);
  const [manualSsid, setManualSsid] = useState("");
  const [installError, setInstallError] = useState<string>();
  const [pkgAvailable, setPkgAvailable] = useState<boolean>();
  const { job, running, begin } = useInstallJob();

  // Connecting takes a while and happens on its own, so the state is read
  // again while the page is open. A failed read keeps what is on screen: the
  // panel may be reached through the radio that is changing channel.
  const load = useCallback(() => api.repeater().then(setProbe).catch(() => undefined), []);
  usePolling(load, 5000);

  const installed = probe?.installed;
  useEffect(() => {
    if (installed !== false) return;
    let cancelled = false;
    api.optionalPackages()
      .then((r) => {
        const entry = r.packages.find((p) => p.id === "travelmate");
        if (!cancelled) setPkgAvailable(entry?.available !== false);
      })
      .catch(() => { if (!cancelled) setPkgAvailable(undefined); });
    return () => { cancelled = true; };
  }, [installed]);

  const installTravelmate = async () => {
    setInstallError(undefined);
    try {
      const res = await begin(() => api.wizardPackages(["travelmate"]));
      if (res.phase === "error") { setInstallError(res.error || t("repeater.installFailed")); return; }
      push({ tone: "ok", text: t("repeater.installDone") });
    } catch (e) {
      setInstallError(e instanceof Error ? e.message : String(e));
    } finally {
      void load();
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

  // Connect saves the network and lets the router try it. The first time the
  // server also prepares the uplink and turns the service on.
  const connect = async () => {
    if (!picked?.ssid.trim()) return;
    const name = picked.ssid;
    setBusy(true);
    try {
      const res = await api.setRepeaterUplink({
        ssid: name, key: picked.secured ? key : "", radio: picked.radio ?? radio,
        encryption: picked.encryption ?? "", enabled: true, random_mac: randomMac,
      });
      if (res.state) setProbe(res.state);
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
      if (r.state) setProbe(r.state); else void load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally { setBusy(false); }
  };

  // An open network named like a saved one with a password is not that one.
  const imitation = (row: RepeaterScan) =>
    !row.encrypted && !row.hidden && Boolean(probe?.uplinks.some((u) => u.has_key && u.ssid === row.ssid));

  // Why a saved network is not connected, as far as it is known. Range and
  // signal come from the last search.
  const uplinkNote = (u: RepeaterUplink) => {
    if (!u.linked) return t("repeater.unlinked");
    if (u.failed) return t("repeater.failed");
    if (scan && u.enabled && probe?.active !== u.section) {
      const best = Math.max(-1, ...scan.filter((r) => r.ssid === u.ssid && r.radio === u.radio).map((r) => r.quality));
      if (best < 0) return t("repeater.outOfRange");
      if (best < MIN_QUALITY) return t("repeater.weak", { q: best });
    }
    return `${u.radio}${u.has_key ? "" : ` · ${t("repeater.open")}`}`;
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
                  randomMac={randomMac} setRandomMac={setRandomMac} busy={busy} t={t} optionalKey
                  onCancel={() => setPicked(undefined)} onConnect={() => void connect()} />
              ) : (
                <>
                  {probe.radios.length > 1 && (
                    <label className="flex flex-col gap-1 text-small text-muted">
                      {t("repeater.radio")}
                      <Select value={radio || probe.radios[0]} onChange={(e) => setRadio(e.target.value)}>
                        {probe.radios.map((r) => <option key={r} value={r}>{r}</option>)}
                      </Select>
                    </label>
                  )}
                  <Button disabled={!manualSsid.trim()} onClick={() => setPicked({ ssid: manualSsid, secured: true })}>
                    {t("repeater.next")}
                  </Button>
                </>
              )}
            </div>
          ) : picked ? (
            <ConnectForm ssid={picked.ssid} secured={picked.secured} keyValue={key} setKey={setKey}
              randomMac={randomMac} setRandomMac={setRandomMac} busy={busy} t={t}
              onCancel={() => setPicked(undefined)} onConnect={() => void connect()} />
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
                <button key={`${row.bssid || row.ssid}-${i}`} type="button" disabled={busy || row.encryption === "wpa-eap"}
                  onClick={() => {
                    // A hidden network needs its name typed, on the radio that heard it.
                    if (row.hidden) { setRadio(row.radio ?? ""); setManual(true); return; }
                    setPicked({
                      ssid: row.ssid, radio: row.radio, encryption: row.encryption,
                      secured: row.encrypted && row.encryption !== "owe",
                    });
                  }}
                  className="disabled:opacity-60 flex items-center gap-3 rounded-lg px-2 py-2.5 text-left ring-focus transition-colors hover:bg-surface-2">
                  <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-surface-2 text-muted" aria-hidden="true">
                    <Wifi size={16} />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-small font-medium">{row.hidden ? t("repeater.hidden") : row.ssid || "—"}</span>
                    <span className="block text-caption text-muted">
                      {t("repeater.scanQuality", { q: row.quality })}{row.channel ? ` · ch${row.channel}` : ""}{row.radio ? ` · ${row.radio}` : ""}
                    </span>
                  </span>
                  {imitation(row) && <Pill tone="danger">{t("repeater.imitation")}</Pill>}
                  <Pill tone={row.encrypted ? "muted" : "warn"}>
                    {row.encryption === "wpa-eap" ? t("repeater.unsupported") : row.encrypted ? t("repeater.encrypted") : t("repeater.open")}
                  </Pill>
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
                <span className="min-w-0 flex-1 basis-40">
                  <span className="block truncate font-medium">{u.ssid}</span>
                  <span className="block text-caption text-muted">
                    {uplinkNote(u)}
                  </span>
                </span>
                <span className="ml-auto flex items-center gap-3">
                  {probe.active === u.section && <StatePill state={probe.state} t={t} />}
                  <Toggle checked={u.enabled && u.linked} busy={busy} disabled={!u.linked} label={t("repeater.enableUplink")}
                    onChange={(v) => void api.setRepeaterUplinkEnabled(u.section, v).then((r) => r.state && setProbe(r.state))
                      .catch((e) => push({ tone: "danger", text: e instanceof Error ? e.message : String(e) }))} />
                  {u.section.startsWith("ng_") && (
                    <button type="button" disabled={busy} onClick={() => void removeUplink(u.section)}
                      className="text-caption text-muted hover:text-danger ring-focus rounded-sm">{t("repeater.removeUplink")}</button>
                  )}
                </span>
              </li>
            ))}
          </ul>
          {!probe.active && probe.uplinks.some((u) => u.linked && u.enabled) && <StatePill state={probe.state} t={t} />}
          {probe.state === "login" && (
            <p className="mt-2 text-small text-muted">
              {t("repeater.loginBody")}{" "}
              {probe.login_host && (
                <a href={`http://${probe.login_host}`} target="_blank" rel="noreferrer" className="text-accent hover:underline ring-focus rounded-sm">
                  {t("repeater.loginOpen")}
                </a>
              )}
            </p>
          )}
        </Card>
      )}
    </div>
  );
}

/** Below this travelmate does not try to connect (its default trm_minquality). */
const MIN_QUALITY = 35;

const STATE_TONES: Record<string, "ok" | "warn" | "danger" | "muted"> = {
  connected: "ok", login: "warn", no_internet: "warn", connecting: "muted", waiting: "muted", error: "danger",
};

function StatePill({ state, t }: { state?: string; t: (k: string) => string }) {
  if (!state || !STATE_TONES[state]) return null;
  return <Pill tone={STATE_TONES[state]} live={state === "connecting"}>{t(`repeater.state.${state}`)}</Pill>;
}

/** The key step, shared by a scanned network and a manual one. Open networks
 *  skip the key field. A name typed by hand may be either, so there the key
 *  can stay empty. */
function ConnectForm({ ssid, secured, optionalKey, keyValue, setKey, randomMac, setRandomMac, busy, t, onConnect, onCancel }: {
  ssid: string;
  secured: boolean;
  optionalKey?: boolean;
  keyValue: string;
  setKey: (v: string) => void;
  randomMac: boolean;
  setRandomMac: (v: boolean) => void;
  busy: boolean;
  t: (k: string, o?: Record<string, unknown>) => string;
  onConnect: () => void;
  onCancel: () => void;
}) {
  return (
    <div className="flex flex-col gap-3">
      <p className="text-small">
        <span className="text-muted">{t("repeater.connectingTo")} </span>
        <span className="font-medium">{ssid}</span>
      </p>
      {secured && (
        <Input type="password" value={keyValue} onChange={(e) => setKey(e.target.value)} placeholder={t(optionalKey ? "repeater.keyOptional" : "repeater.keyPlaceholder")} />
      )}
      <div className="flex items-center justify-between gap-3">
        <span>
          <span className="block text-small">{t("repeater.randomMac")}</span>
          <span className="block text-caption text-muted">{t("repeater.randomMacHint")}</span>
        </span>
        <Toggle checked={randomMac} busy={busy} label={t("repeater.randomMac")} onChange={setRandomMac} />
      </div>
      <p className="text-caption text-muted">{t("repeater.blinkHint")}</p>
      <div className="flex items-center gap-2">
        <Button variant="secondary" onClick={onCancel} disabled={busy}>{t("common.cancel")}</Button>
        <Button loading={busy} disabled={secured && (keyValue ? keyValue.length < 8 : !optionalKey)} onClick={onConnect}>{t("repeater.connect")}</Button>
      </div>
    </div>
  );
}
