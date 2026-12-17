import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { RefreshCw, Wifi } from "lucide-react";
import { api } from "../../api";
import type { FleetActionRow, FleetWifiDrift } from "../../types";
import { Button, Card, Field, Input, Modal, Pill, Toggle, useToast } from "../ui";

/** #1307: paridad Wi-Fi de la flota (SSID y contraseñas) + opciones para igualarla. */
export function FleetWifiCard({ index = 0, canManage = true }: { index?: number; canManage?: boolean }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [drift, setDrift] = useState<FleetWifiDrift>();
  const [loading, setLoading] = useState(true);
  const [wifiOpen, setWifiOpen] = useState(false);
  const [fromSsid, setFromSsid] = useState("");
  const [ssid, setSsid] = useState("");
  const [encryption, setEncryption] = useState("sae-mixed");
  const [wifiKey, setWifiKey] = useState("");
  const [hidden, setHidden] = useState(false);
  const [busy, setBusy] = useState(false);
  const [rows, setRows] = useState<FleetActionRow[]>();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setDrift(await api.fleetWifiDrift());
    } catch {
      setDrift(undefined);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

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
      await load();
    } catch (err) {
      push({ tone: "danger", text: t("common.loadError"), detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Card
        index={index}
        icon={Wifi}
        title={t("fleet.wifiTitle")}
        help={t("fleet.wifiHint")}
        status={drift ? (
          <Pill tone={drift.equal ? "ok" : "warn"}>
            {drift.equal ? t("fleet.wifiEqual") : t("fleet.wifiMismatchPill")}
          </Pill>
        ) : undefined}
        action={
          <div className="flex gap-2">
            <Button size="sm" variant="ghost" loading={loading} onClick={load} aria-label={t("fleet.usteerCheck")}>
              <RefreshCw size={14} />
            </Button>
            {canManage && (
              <Button size="sm" icon={Wifi} onClick={() => setWifiOpen(true)} disabled={busy}>
                {t("fleet.wifiAll")}
              </Button>
            )}
          </div>
        }
      >
        {drift && !drift.equal && (
          <div className="rounded-md border border-warn/30 bg-warn/5 p-3">
            <p className="text-small font-medium">{t("fleet.wifiMismatchTitle")}</p>
            <p className="text-caption text-muted mt-0.5">
              {[
                drift.ssid_mismatch ? t("fleet.wifiMismatchSsid") : "",
                drift.key_mismatch ? t("fleet.wifiMismatchKey") : "",
              ].filter(Boolean).join(" ")}
            </p>
            {!drift.keys_compared && (
              <p className="text-caption text-muted mt-0.5">{t("fleet.wifiKeysNotCompared")}</p>
            )}
            {drift.unreachable > 0 && (
              <p className="text-caption text-muted mt-0.5">{t("fleet.wifiUnreachable", { count: drift.unreachable })}</p>
            )}
            <div className="mt-2 flex flex-wrap gap-1.5">
              {drift.members.map((m) => (
                <span key={m.id} className="rounded-full border border-border bg-surface px-2 py-0.5 text-caption text-muted">
                  {m.name || m.id}: {m.reachable ? (m.ssids.join(", ") || t("fleet.wifiNoNetworks")) : t("fleet.offline")}
                </span>
              ))}
            </div>
          </div>
        )}

        {rows && rows.length > 0 && (
          <ul className="mt-3 flex flex-col divide-y divide-border">
            {rows.map((row) => (
              <li key={row.id} className="flex items-start gap-3 py-2 first:pt-0 last:pb-0">
                <div className="min-w-0 flex-1">
                  <span className="text-sm font-medium">{row.name || row.id}</span>
                  {row.detail ? <p className="text-xs text-muted">{row.detail}</p> : null}
                  {row.error ? <p className="text-xs text-muted break-words">{row.error}</p> : null}
                </div>
                <Pill tone={row.state === "applied" ? "ok" : row.state === "failed" ? "danger" : "warn"}>
                  {t(`fleet.state_${row.state}`)}
                </Pill>
              </li>
            ))}
          </ul>
        )}
      </Card>

      {canManage && (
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
      )}
    </>
  );
}
