import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ExternalLink, Waypoints } from "lucide-react";
import { api } from "../../api";
import type { TSProbe } from "../../types";
import {
  ActionBanner, Banner, Button, Card, Field, HelpTip, KeyValue, Pill,
  SettingRow, SkeletonRows, Toggle, useToast,
} from "../ui";
import { ServiceRow } from "./ServiceRow";
import { useActionCycle } from "../wifi/action";
import { CopyButton, Reveal } from "./shared";

const HEADSCALE_GUIDE = "https://github.com/gnacho/netgrip/blob/main/docs/headscale";

/**
 * Tailscale — "Tu red privada entre casas y móviles" (services.md §4).
 * Estado traducido; si hay auth_url, banner con CTA para vincular el router.
 */
export function TailscaleCard({ probe, onChange, index = 0 }: {
  probe: TSProbe | undefined;
  onChange: (p: TSProbe) => void;
  index?: number;
}) {
  const { t, i18n } = useTranslation();
  const guide = `${HEADSCALE_GUIDE}${i18n.language?.startsWith("en") ? "" : ".es"}.md`;
  const { push } = useToast();
  const { phase, detail, busy, run, clear } = useActionCycle();
  const [doneMsg, setDoneMsg] = useState<string>();

  const toggle = async (v: boolean) => {
    setDoneMsg(undefined);
    const res = await run(() => api.setTailscale(v));
    if (res) {
      onChange(res.state);
      if (res.status === "applied") setDoneMsg(v ? t("ts.doneOn") : t("ts.doneOff"));
    } else {
      onChange(await api.tailscale());
    }
  };

  const [form, setForm] = useState<{ server: string; key: string; lan: boolean }>();
  const own = probe?.login_server;
  const join = async () => {
    if (!form) return;
    setDoneMsg(undefined);
    const res = await run(() => api.setTailscaleServer(form.server.trim(), form.key.trim(), form.lan));
    if (res?.status === "applied") {
      onChange(res.state);
      setDoneMsg(form.key.trim() ? t("ts.joined") : t("ts.approve"));
      setForm(undefined);
    } else {
      onChange(await api.tailscale());
    }
  };

  const state = (probe?.state ?? "").toLowerCase();
  const connected = !!probe?.running && (state === "running" || state === "connected");
  const needsLogin = state === "needslogin";
  const [installing, setInstalling] = useState(false);
  const install = async () => {
    setInstalling(true);
    try {
      await api.wizardPackages(["tailscale"]);
      onChange(await api.tailscale());
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    }
    setInstalling(false);
  };

  return (
    <Card index={index} title="Tailscale" icon={Waypoints} iconTone="violet">
      {/* Depende de una nube ajena: se avisa antes de instalar, no solo después. */}
      {!own && (
        <Banner tone="warn">
          {t("ts.cloudWarn")}
        </Banner>
      )}

      {/* Headscale = el mismo cliente contra un servidor propio (#1549). */}
      {!own && <div className="mt-3 mb-2 flex flex-col items-start gap-1.5 sm:flex-row sm:items-center sm:gap-3">
        <Pill tone="accent">{t("ts.recommendChip")}</Pill>
        <p className="flex-1 min-w-0 text-small text-muted">
          {t("ts.recommendBody")}{" "}
          <a
            href={guide}
            target="_blank"
            rel="noreferrer"
            className="text-accent hover:text-accent-hover underline ring-focus"
          >
            {t("ts.recommendLink")}
          </a>
        </p>
      </div>}

      {!probe ? (
        <SkeletonRows rows={3} />
      ) : !probe.installed ? (
        <ServiceRow
          icon={<Waypoints size={18} />}
          title={t("ts.notInstalled")}
          help={{ title: t("services.installHelpTitle"), body: t("services.installHint") }}
          action={<Button size="sm" onClick={install} loading={installing}>{t("services.installNow")}</Button>}
        />
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-3">
            <p className="flex-1 min-w-0 text-small text-muted">{t("ts.desc")}</p>
            <span className="flex shrink-0 items-center gap-2">
              <Pill className="max-w-24 sm:max-w-32" tone={connected ? "ok" : needsLogin ? "warn" : "muted"}>
                {connected ? t("ts.connected") : needsLogin ? t("ts.waitingLogin") : t("ts.off")}
              </Pill>
              <Toggle checked={probe.running} busy={busy} onChange={toggle} label="Tailscale" />
              <HelpTip title={t("help.tailscale.title")} body={t("help.tailscale.body")} />
            </span>
          </div>


          {phase && (
            <div className="mt-2">
              <ActionBanner phase={phase} text={phase === "done" ? doneMsg : undefined} detail={detail} onDone={clear} />
            </div>
          )}

          {needsLogin && probe.auth_url && (
            <div className="mt-2">
              <Banner tone="info">
                <span className="block">{t(own ? "ts.ownLinkHint" : "ts.linkHint")}</span>
                <span className="mt-2 inline-block">
                  <Button size="sm" icon={ExternalLink}
                    onClick={() => window.open(probe.auth_url, "_blank", "noopener,noreferrer")}>
                    {t(own ? "ts.ownLinkCta" : "ts.linkCta")}
                  </Button>
                </span>
              </Banner>
            </div>
          )}

          <Reveal open={connected && probe.ips.length > 0}>
            <div className="pt-2">
              <KeyValue items={[...(own ? [
                { label: t("ts.server"), value: own.replace("https://", ""), mono: true },
                { label: t("ts.lanAccess"), value: probe.lan_access ? t("ts.yes") : t("ts.no") },
              ] : []), ...probe.ips.map((ip, i) => ({
                label: i === 0 ? t("ts.ip") : "",
                value: (
                  <span className="inline-flex items-center gap-1">
                    <span className="font-mono text-small">{ip}</span>
                    <CopyButton text={ip} />
                  </span>
                ),
                mono: true,
              }))]} />
            </div>
          </Reveal>

          {!form ? (
            <div className="mt-3">
              <Button size="sm" variant="secondary" disabled={busy}
                onClick={() => setForm({ server: own ?? "", key: "", lan: true })}>
                {t(own ? "ts.changeServer" : "ts.ownServer")}
              </Button>
            </div>
          ) : (
            <form className="mt-3 flex flex-col gap-4" onSubmit={(e) => { e.preventDefault(); void join(); }}>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={t("ts.serverLabel")} hint={t("ts.serverHint")} mono inputProps={{
                  value: form.server, placeholder: "https://headscale.example.com", autoComplete: "off", inputMode: "url",
                  onChange: (e) => setForm({ ...form, server: e.target.value }),
                }} />
                <Field label={t("ts.keyLabel")} hint={t("ts.keyHint")} mono inputProps={{
                  value: form.key, type: "password", autoComplete: "off",
                  onChange: (e) => setForm({ ...form, key: e.target.value }),
                }} />
              </div>
              {/* Sin zona, fw4 rechaza todo lo que entra por tailscale0. */}
              <SettingRow
                title={t("ts.lanLabel")}
                description={t("ts.lanHint")}
                checked={form.lan}
                onChange={(lan) => setForm({ ...form, lan })}
              />
              {form.lan && <p className="text-small text-muted">{t("ts.approveRoute")}</p>}
              {connected && <Banner tone="warn">{t("ts.switchWarn")}</Banner>}
              <div className="flex flex-wrap gap-2">
                <Button type="submit" size="sm" loading={busy}>{t("ts.connect")}</Button>
                <Button type="button" size="sm" variant="secondary" disabled={busy} onClick={() => setForm(undefined)}>{t("common.cancel")}</Button>
              </div>
            </form>
          )}
        </>
      )}
    </Card>
  );
}
