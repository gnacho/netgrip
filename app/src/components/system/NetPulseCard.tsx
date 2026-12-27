import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Activity, Pencil, Server } from "lucide-react";
import { api } from "../../api";
import type { NetPulseState } from "../../types";
import { relTime } from "./NetPulseStatus";
import { Banner, Button, Card, Field, KeyValue, SettingRow, StatusDot, useToast } from "../ui";

const STATUS_POLL_MS = 10_000;

// El aviso de standalone sustituido (#143) vive en NetPulseStandaloneBanner:
// esta card está oculta por diseño (#146, integración zero-touch sin
// superficie de config) y el banner debe verse aunque la card no se pinte.

export function NetPulseCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [state, setState] = useState<NetPulseState>();
  const [editing, setEditing] = useState(false);
  const [server, setServer] = useState("");
  const [slug, setSlug] = useState("");
  const [token, setToken] = useState("");
  const [interval, setIntervalValue] = useState("");
  const [serverFp, setServerFp] = useState("");
  const [enabled, setEnabled] = useState(false);
  const [saving, setSaving] = useState(false);
  const [restarting, setRestarting] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [switching, setSwitching] = useState(false);
  const [, forceTick] = useState(0);

  const refresh = () => {
    api.netpulse().then((s) => {
      setState(s);
      setServer((prev) => (prev === "" ? s.server : prev));
      setSlug((prev) => (prev === "" ? s.slug : prev));
      setIntervalValue((prev) => (prev === "" ? (s.interval ?? "") : prev));
      setEnabled(s.enabled);
    }).catch(() => {});
  };

  useEffect(() => {
    refresh();
    const poll = setInterval(refresh, STATUS_POLL_MS);
    const tick = setInterval(() => forceTick((n) => n + 1), 30_000);
    return () => { clearInterval(poll); clearInterval(tick); };

  }, []);

  const startEdit = () => {
    if (state) {
      setServer(state.server);
      setSlug(state.slug);
      setIntervalValue(state.interval ?? "");
      setEnabled(state.enabled);
    }
    setToken("");
    setServerFp("");
    setEditing(true);
  };

  const cancelEdit = () => {
    setToken("");
    setServerFp("");
    setEditing(false);
  };

  const save = async () => {
    setSaving(true);
    try {
      const s = await api.setNetPulse({ server, slug, token, enabled, interval, serverFp });
      setState(s);
      setToken("");
      setServerFp("");
      setEditing(false);
      push({ tone: "ok", text: t("netpulse.saved") });
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setSaving(false);
    }
  };

  const status = state?.status;
  const dotTone = !status || !status.running ? "muted" : status.pushOk ? "ok" : "danger";
  const statusText = !status || !status.running
    ? t("netpulse.idle")
    : status.pushOk
      ? t("netpulse.pushOk", { time: relTime(status.lastPush, t) })
      : t("netpulse.pushFail", { time: relTime(status.lastPush, t) });

  const configured = !!state?.configured;
  const showForm = !configured || editing;

  const restart = async () => {
    setRestarting(true);
    try {
      await api.restartAgent();
      push({ tone: "ok", text: t("netpulse.restartDone") });
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setRestarting(false);
    }
  };

  const discovery = state?.discovery;
  const offered = discovery?.offeredServer;

  // The address travels with the click: if another server took its place
  // since it was shown, the router refuses and the card shows the new one.
  const confirmOffer = async (address: string) => {
    setConfirming(true);
    try {
      const s = await api.confirmNetPulse(address);
      setState(s);
      setServer(s.server);
      setSlug(s.slug);
      setEnabled(s.enabled);
      setEditing(false);
      push({ tone: "ok", text: t("netpulse.offerConfirmed", { server: s.server }) });
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
      refresh();
    } finally {
      setConfirming(false);
    }
  };

  const setSearch = async (on: boolean) => {
    setSwitching(true);
    try {
      setState(await api.setNetPulseDiscovery(on));
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setSwitching(false);
    }
  };

  return (
    <Card index={index} title={t("netpulse.title")} icon={Activity}>
      {offered && (
        <Banner
          className="mb-3"
          action={discovery.offerEnrollable && (
            <Button size="sm" onClick={() => void confirmOffer(offered)} loading={confirming}>
              {t("netpulse.offerConfirm")}
            </Button>
          )}
        >
          {t(discovery.offerEnrollable ? "netpulse.offerFound" : "netpulse.offerByHand", { server: offered })}
        </Banner>
      )}
      {!showForm && state ? (
        <div className="flex flex-col gap-3">
          <div className="flex items-center gap-2 min-w-0">
            <StatusDot tone={dotTone} live={!!status?.running} label={statusText} />
            <span className="text-small truncate">{statusText}</span>
          </div>
          <KeyValue
            items={[
              { label: t("netpulse.server"), value: state.server, mono: true },
              { label: t("netpulse.slug"), value: state.slug, mono: true },
              { label: t("netpulse.interval"), value: state.interval || "30s", mono: true },
            ]}
          />
          {status?.lastError && (
            <p className="text-caption text-danger truncate" title={status.lastError}>
              {status.lastError}
            </p>
          )}
          <div className="flex gap-2">
            <Button variant="secondary" icon={Pencil} onClick={startEdit}>
              {t("netpulse.edit")}
            </Button>
            <Button variant="secondary" onClick={restart} loading={restarting}>
              {t("netpulse.restartAgent")}
            </Button>
          </div>
        </div>
      ) : (
        <>
          <SettingRow
            title={t("netpulse.enabled")}
            description={t("netpulse.description")}
            checked={enabled}
            onChange={setEnabled}
          />

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 mt-1">
            <Field
              label={t("netpulse.server")}
              icon={Server}
              inputProps={{
                mono: true, value: server, placeholder: "http://192.168.1.226:3000",
                onChange: (e) => setServer(e.target.value),
              }}
            />
            <Field
              label={t("netpulse.slug")}
              inputProps={{
                mono: true, value: slug, placeholder: "patio",
                onChange: (e) => setSlug(e.target.value),
              }}
            />
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 mt-3">
            <Field
              label={t("netpulse.token")}
              hint={configured ? t("netpulse.tokenSet") : undefined}
              inputProps={{
                type: "password", mono: true, value: token, autoComplete: "new-password",
                placeholder: configured ? "········" : "64 hex",
                onChange: (e) => setToken(e.target.value),
              }}
            />
            <div className="flex items-end pb-1">
              <div className="flex items-center gap-2 min-w-0">
                <StatusDot tone={dotTone} live={!!status?.running} label={statusText} />
                <span className="text-small truncate">{statusText}</span>
              </div>
            </div>
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 mt-3">
            <Field
              label={t("netpulse.interval")}
              hint={t("netpulse.intervalHint")}
              inputProps={{
                mono: true, value: interval, placeholder: "30s",
                onChange: (e) => setIntervalValue(e.target.value),
              }}
            />
            <Field
              label={t("netpulse.serverFp")}
              hint={t("netpulse.serverFpHint")}
              inputProps={{
                mono: true, value: serverFp, autoComplete: "off",
                placeholder: configured ? "········" : "",
                onChange: (e) => setServerFp(e.target.value),
              }}
            />
          </div>
          {status?.lastError && (
            <p className="text-caption text-danger mt-2 truncate" title={status.lastError}>
              {status.lastError}
            </p>
          )}

          <div className="flex flex-wrap gap-2 mt-4">
            <Button onClick={save} loading={saving} disabled={!server || !slug || (enabled && !configured && !token)}>
              {t("netpulse.save")}
            </Button>
            {configured && (
              <Button variant="ghost" onClick={cancelEdit} disabled={saving}>
                {t("common.cancel")}
              </Button>
            )}
            <Button variant="secondary" onClick={restart} loading={restarting}>
              {t("netpulse.restartAgent")}
            </Button>
          </div>
        </>
      )}
      {discovery && (
        <SettingRow
          title={t("netpulse.search")}
          description={t("netpulse.searchHint")}
          checked={discovery.enabled}
          onChange={(on) => void setSearch(on)}
          busy={switching}
        />
      )}
    </Card>
  );
}
