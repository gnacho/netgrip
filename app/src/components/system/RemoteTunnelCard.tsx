import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Waypoints } from "lucide-react";
import { api } from "../../api";
import type { RemoteTunnelProbe } from "../../types";
import { Banner, Button, Card, Field, Pill, SkeletonRows, useToast } from "../ui";
import { InstallProgress, useInstallJob } from "../wizard/common";

const TONES = { off: "muted", connecting: "warn", connected: "ok", error: "danger" } as const;

/**
 * The app away from home with no VPN, through a reverse proxy the user runs
 * (#1544). Only paired phones get in: the panel itself, whose password is the
 * router's root password, is never published.
 */
export function RemoteTunnelCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<RemoteTunnelProbe>();
  const [form, setForm] = useState({ server: "", port: "7000", token: "", url: "" });
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const { job, running: installing, begin } = useInstallJob();

  const show = useCallback((p: RemoteTunnelProbe) => {
    setProbe(p);
    setForm({ server: p.server, port: String(p.port), token: "", url: p.url });
  }, []);
  useEffect(() => { api.remoteTunnel().then(show).catch(() => {}); }, [show]);

  // The answer to "did it connect?" arrives seconds after saving.
  const enabled = probe?.enabled ?? false;
  useEffect(() => {
    if (!enabled) return;
    const id = setInterval(() => { api.remoteTunnel().then(setProbe).catch(() => {}); }, 5000);
    return () => clearInterval(id);
  }, [enabled]);

  const run = async (action: () => Promise<RemoteTunnelProbe>) => {
    setBusy(true);
    setError(undefined);
    try {
      show(await action());
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  const save = (on: boolean) =>
    run(() => api.setRemoteTunnel({ ...form, port: Number(form.port), enabled: on }));

  const install = async () => {
    try {
      const res = await begin(() => api.remoteTunnelInstall());
      if (res.phase === "error") push({ tone: "danger", text: res.error || t("action.failed") });
      show(await api.remoteTunnel());
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    }
  };

  const field = (key: keyof typeof form, extra: { type?: string; placeholder?: string; hint?: string }) => (
    <Field
      label={t(`remoteTunnel.${key}`)}
      hint={extra.hint}
      mono
      inputProps={{
        value: form[key],
        type: extra.type,
        placeholder: extra.placeholder,
        autoComplete: "off",
        onChange: (e) => setForm({ ...form, [key]: e.target.value }),
      }}
    />
  );

  return (
    <Card
      index={index}
      icon={Waypoints}
      title={t("remoteTunnel.title")}
      help="remoteTunnel"
      status={probe ? <Pill tone={TONES[probe.state]}>{t(`remoteTunnel.state.${probe.state}`)}</Pill> : undefined}
    >
      {!probe ? (
        <SkeletonRows rows={2} />
      ) : (
        <div className="flex flex-col gap-4">
          <p className="text-small text-muted">{t("remoteTunnel.intro")}</p>
          {!probe.installed ? (
            <>
              <Banner tone="info" action={
                <Button size="sm" loading={installing} onClick={() => void install()}>{t("remoteTunnel.install")}</Button>
              }>
                {t("remoteTunnel.missing")}
              </Banner>
              {installing && <InstallProgress job={job} />}
            </>
          ) : (
            <form className="flex flex-col gap-4" onSubmit={(e) => { e.preventDefault(); void save(true); }}>
              <div className="grid gap-4 sm:grid-cols-2">
                {field("server", { placeholder: "vps.example.com" })}
                {field("port", { type: "number" })}
                {field("token", { type: "password", hint: probe.token_set ? t("remoteTunnel.tokenKept") : undefined })}
                {field("url", { placeholder: "https://router.example.com", hint: t("remoteTunnel.urlHint") })}
              </div>
              {probe.state === "error" && <Banner tone="danger">{t("remoteTunnel.failed", { reason: probe.error })}</Banner>}
              {probe.state === "connected" && <Banner tone="ok">{t("remoteTunnel.connected")}</Banner>}
              {error && <Banner tone="danger">{error}</Banner>}
              <div className="flex flex-wrap gap-2">
                <Button type="submit" loading={busy}>{t(enabled ? "remoteTunnel.save" : "remoteTunnel.turnOn")}</Button>
                {enabled && (
                  <Button type="button" variant="secondary" disabled={busy} onClick={() => void save(false)}>{t("remoteTunnel.turnOff")}</Button>
                )}
                {!enabled && probe.server && (
                  <Button type="button" variant="secondary" disabled={busy} onClick={() => void run(api.deleteRemoteTunnel)}>{t("remoteTunnel.forget")}</Button>
                )}
              </div>
            </form>
          )}
        </div>
      )}
    </Card>
  );
}
