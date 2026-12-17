import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Activity, Power, Wifi, Zap } from "lucide-react";
import { api } from "../../api";
import type { FleetActionRow, FleetMonitorState } from "../../types";
import { Button, Card, ConfirmDialog, Field, Input, Modal, Pill, Toggle, useToast } from "../ui";

/** Estado de una fila de accion, con su color. */
function stateTone(state: string): "ok" | "warn" | "danger" | "muted" {
  switch (state) {
    case "applied": return "ok";
    case "rolled_back": return "warn";
    case "unconfirmed": return "warn";
    case "failed": return "danger";
    default: return "muted";
  }
}

/**
 * Acciones de flota (#961, #962, #965): reboot por lotes, SQM compartido y la
 * ultima medida del vigilante. Cada fila dice lo que respondio el nodo: no hay
 * un tick verde unico sobre un lote.
 */
export function FleetActions({ canManage = true }: { canManage?: boolean }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [monitor, setMonitor] = useState<FleetMonitorState>();
  const [rows, setRows] = useState<FleetActionRow[]>();
  const [confirmReboot, setConfirmReboot] = useState(false);
  const [sqmOpen, setSqmOpen] = useState(false);
  const [wifiOpen, setWifiOpen] = useState(false);
  const [fromSsid, setFromSsid] = useState("");
  const [ssid, setSsid] = useState("");
  const [encryption, setEncryption] = useState("sae-mixed");
  const [wifiKey, setWifiKey] = useState("");
  const [hidden, setHidden] = useState(false);
  const [busy, setBusy] = useState(false);
  const [enabled, setEnabled] = useState(true);
  const [download, setDownload] = useState("");
  const [upload, setUpload] = useState("");
  const [profile, setProfile] = useState("");

  const loadMonitor = useCallback(async () => {
    try {
      setMonitor(await api.fleetMonitor());
    } catch {
      setMonitor(undefined);
    }
  }, []);

  useEffect(() => { void loadMonitor(); }, [loadMonitor]);

  const rebootAll = async () => {
    setConfirmReboot(false);
    setBusy(true);
    try {
      const res = await api.fleetReboot([], true);
      setRows(res.results ?? []);
      push({ tone: "ok", text: t("fleet.rebootSent") });
    } catch (e) {
      push({ tone: "danger", text: t("common.loadError"), detail: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const applySqm = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    try {
      const res = await api.fleetSqm([], true, { enabled, download, upload, profile });
      setRows(res.results ?? []);
      setSqmOpen(false);
      push({ tone: "ok", text: t("fleet.sqmSent") });
    } catch (err) {
      push({ tone: "danger", text: t("common.loadError"), detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusy(false);
    }
  };

  const applyWifi = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    try {
      const res = await api.fleetWifi([], true, {
        from_ssid: fromSsid,
        ssid: ssid || undefined,
        encryption,
        key: wifiKey || undefined,
        hidden,
      });
      setRows(res.results ?? []);
      setWifiOpen(false);
      push({ tone: "ok", text: t("fleet.wifiSent") });
    } catch (err) {
      push({ tone: "danger", text: t("common.loadError"), detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusy(false);
    }
  };

  const online = monitor?.nodes.filter((n) => n.online).length ?? 0;
  const total = monitor?.nodes.length ?? 0;

  return (
    <>
      <Card
        title={t("fleet.actionsTitle")}
        icon={Zap}
        help={t("fleet.actionsHelp")}
        status={monitor ? <Pill tone={online === total ? "ok" : "warn"}>{t("fleet.monitorCount", { online, total })}</Pill> : undefined}
        action={canManage ? (
          <div className="flex gap-2">
            <Button variant="secondary" size="sm" icon={Power} onClick={() => setConfirmReboot(true)} disabled={busy}>
              {t("fleet.rebootAll")}
            </Button>
            <Button variant="secondary" size="sm" icon={Activity} onClick={() => setSqmOpen(true)} disabled={busy}>
              {t("fleet.sqmAll")}
            </Button>
            <Button variant="secondary" size="sm" icon={Wifi} onClick={() => setWifiOpen(true)} disabled={busy}>
              {t("fleet.wifiAll")}
            </Button>
          </div>
        ) : undefined}
      >
        {monitor ? (
          <p className="text-sm text-muted">
            {monitor.checked_at > 0
              ? t("fleet.monitorChecked", { when: new Date(monitor.checked_at * 1000).toLocaleString() })
              : t("fleet.monitorNever")}
          </p>
        ) : (
          <p className="text-sm text-muted">{t("fleet.monitorUnavailable")}</p>
        )}

        {rows && rows.length > 0 ? (
          <ul className="mt-3 flex flex-col divide-y divide-border">
            {rows.map((row) => (
              <li key={row.id} className="flex items-start gap-3 py-2 first:pt-0 last:pb-0">
                <div className="min-w-0 flex-1">
                  <span className="text-sm font-medium">{row.name || row.id}</span>
                  {row.detail ? <p className="text-xs text-muted">{row.detail}</p> : null}
                  {row.error ? <p className="text-xs text-muted break-words">{row.error}</p> : null}
                </div>
                <Pill tone={stateTone(row.state)}>{t(`fleet.state_${row.state}`)}</Pill>
              </li>
            ))}
          </ul>
        ) : null}
      </Card>

      <ConfirmDialog
        open={confirmReboot}
        onClose={() => setConfirmReboot(false)}
        onConfirm={() => void rebootAll()}
        title={t("fleet.rebootTitle")}
        consequence={t("fleet.rebootConsequence")}
        confirmLabel={t("fleet.rebootConfirm")}
        busy={busy}
      />

      <Modal open={sqmOpen} onClose={() => { if (!busy) setSqmOpen(false); }}>
        <form onSubmit={applySqm} className="flex flex-col gap-3">
          <div className="flex items-start gap-3">
            <Activity size={20} />
            <div>
              <h2 className="text-base font-semibold">{t("fleet.sqmTitle")}</h2>
              <p className="text-sm text-muted">{t("fleet.sqmHint")}</p>
            </div>
          </div>
          <div className="flex items-center justify-between">
            <span className="text-sm">{t("fleet.sqmEnabled")}</span>
            <Toggle checked={enabled} onChange={setEnabled} label={t("fleet.sqmEnabled")} />
          </div>
          <Field label={t("fleet.sqmDownload")}>
            <Input value={download} onChange={(e) => setDownload(e.target.value)} inputMode="numeric" placeholder="90000" />
          </Field>
          <Field label={t("fleet.sqmUpload")}>
            <Input value={upload} onChange={(e) => setUpload(e.target.value)} inputMode="numeric" placeholder="30000" />
          </Field>
          <Field label={t("fleet.sqmProfile")}>
            <Input value={profile} onChange={(e) => setProfile(e.target.value)} placeholder="layer_cake.qos" />
          </Field>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" type="button" onClick={() => setSqmOpen(false)} disabled={busy}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={busy}>{t("fleet.sqmApply")}</Button>
          </div>
        </form>
      </Modal>
      <Modal open={wifiOpen} onClose={() => { if (!busy) setWifiOpen(false); }}>
        <form onSubmit={applyWifi} className="flex flex-col gap-3">
          <div className="flex items-start gap-3">
            <Wifi size={20} />
            <div>
              <h2 className="text-base font-semibold">{t("fleet.wifiTitle")}</h2>
              <p className="text-sm text-muted">{t("fleet.wifiHint")}</p>
            </div>
          </div>
          <Field label={t("fleet.wifiFrom")}>
            <Input value={fromSsid} onChange={(e) => setFromSsid(e.target.value)} placeholder="Casa" />
          </Field>
          <Field label={t("fleet.wifiSsid")}>
            <Input value={ssid} onChange={(e) => setSsid(e.target.value)} placeholder={fromSsid || "Casa"} />
          </Field>
          <Field label={t("fleet.wifiSecurity")}>
            <select
              className="h-10 rounded-md border border-border bg-surface px-2 text-sm"
              value={encryption}
              onChange={(e) => setEncryption(e.target.value)}
            >
              <option value="sae-mixed">WPA2/WPA3 (sae-mixed)</option>
              <option value="sae">WPA3 (sae)</option>
              <option value="psk2">WPA2 (psk2)</option>
              <option value="none">{t("fleet.wifiOpen")}</option>
            </select>
          </Field>
          <Field label={t("fleet.wifiKey")}>
            <Input
              type="password"
              value={wifiKey}
              onChange={(e) => setWifiKey(e.target.value)}
              placeholder={t("fleet.wifiKeyStored")}
              autoComplete="new-password"
            />
          </Field>
          <div className="flex items-center justify-between">
            <span className="text-sm">{t("fleet.wifiHidden")}</span>
            <Toggle checked={hidden} onChange={setHidden} label={t("fleet.wifiHidden")} />
          </div>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" type="button" onClick={() => setWifiOpen(false)} disabled={busy}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={busy || !fromSsid.trim()}>{t("fleet.wifiApply")}</Button>
          </div>
        </form>
      </Modal>
    </>
  );
}
