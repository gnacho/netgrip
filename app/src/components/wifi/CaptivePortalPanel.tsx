import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ImageUp, KeyRound, ShieldCheck, Timer, Trash2, Type } from "lucide-react";
import { api } from "../../api";
import type { CaptivePortalProbe } from "../../types";
import {
  ActionBanner, AdvancedDisclosure, Button, ConfirmDialog, Field, Pill, SettingRow, SkeletonRows, Toggle,
} from "../ui";
import { portalTextBad } from "../../lib/captivePortalText";
import { useActionCycle } from "./action";

const IMAGE_EXTS = ["png", "jpg", "jpeg", "gif", "webp"];

/**
 * Portal cautivo del WiFi de invitados (issue #309), renderizado dentro de la
 * tarjeta Guest WiFi. El código de acceso y el HTML personalizado son
 * write-only: la sonda devuelve solo su presencia, no su contenido. Por eso
 * un campo vacío conserva lo guardado y quitarlo es una acción aparte.
 */
export function CaptivePortalPanel({ gateway }: { gateway: boolean }) {
  const { t } = useTranslation();
  const { phase, detail, busy, run, clear } = useActionCycle();
  const [probe, setProbe] = useState<CaptivePortalProbe>();
  const [doneMsg, setDoneMsg] = useState<string>();
  const [title, setTitle] = useState("");
  const [message, setMessage] = useState("");
  const [accessCode, setAccessCode] = useState("");
  const [sessionMinutes, setSessionMinutes] = useState("0");
  const [customHtml, setCustomHtml] = useState("");
  const [confirmCode, setConfirmCode] = useState(false);
  const [confirmPage, setConfirmPage] = useState(false);
  const [imageErr, setImageErr] = useState<string>();
  const fileRef = useRef<HTMLInputElement>(null);

  // Only what was stored goes into the form. Any other answer from the router
  // leaves the edits that are not saved yet (#1838).
  const load = (p: CaptivePortalProbe) => {
    setProbe(p);
    setTitle(p.title || "");
    setMessage(p.message || "");
    setSessionMinutes(String(p.session_minutes || 0));
  };

  useEffect(() => {
    api.captiveportal().then(load).catch(() => {});
  }, []);

  if (!gateway) return null;

  const active = probe?.active ?? false;
  const applicable = probe?.applicable ?? false;
  const minutes = Number(sessionMinutes);
  const sessionOk = Number.isFinite(minutes) && minutes >= 0;
  const codeOk = accessCode === "" || /^[A-Za-z0-9_-]{4,32}$/.test(accessCode);
  const titleBad = portalTextBad(title);
  const messageBad = portalTextBad(message);

  const send = async (cfg: Parameters<typeof api.setCaptiveportal>[0], done: string) => {
    setDoneMsg(undefined);
    const res = await run(() => api.setCaptiveportal(cfg));
    if (!res) {
      setProbe(await api.captiveportal().catch(() => probe));
      return undefined;
    }
    setProbe(res.state);
    if (res.status !== "applied") return undefined;
    setDoneMsg(done);
    return res.state;
  };

  const apply = async (enabled: boolean) => {
    const stored = enabled
      ? await send({ enabled, title, message, access_code: accessCode, session_minutes: minutes, custom_html: customHtml }, t("captiveportal.doneOn"))
      : await send({ enabled }, t("captiveportal.doneOff"));
    if (stored) load(stored);
  };

  const save = () => apply(true);

  // A removal goes with what the router has, not with the form. The API keeps
  // the code and the page that are not sent.
  const remove = (what: { clear_access_code: true } | { clear_custom_html: true }, done: string) => send({
    enabled: true, title: probe?.title ?? "", message: probe?.message ?? "", session_minutes: probe?.session_minutes ?? 0, ...what,
  }, done);

  // The field can still hold the code or page that was just saved, and the
  // next save would put it back. After a failed removal it stays (#1846).
  const removeCode = async () => {
    if (await remove({ clear_access_code: true }, t("captiveportal.codeRemoved"))) setAccessCode("");
  };

  const removePage = async () => {
    if (await remove({ clear_custom_html: true }, t("captiveportal.customRemoved"))) setCustomHtml("");
  };

  const onFile = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    const ext = file.name.split(".").pop()?.toLowerCase() ?? "";
    if (!IMAGE_EXTS.includes(ext)) {
      setImageErr(t("captiveportal.imageBadExt"));
      return;
    }
    if (file.size === 0 || file.size > 512 * 1024) {
      setImageErr(t("captiveportal.imageTooBig"));
      return;
    }
    const reader = new FileReader();
    reader.onload = async () => {
      const base64 = String(reader.result ?? "").split(",")[1] ?? "";
      if (!base64) return;
      setImageErr(undefined);
      const res = await run(() => api.uploadCaptivePortalImage(base64, ext));
      if (res) {
        setProbe(res.state);
        if (res.status === "applied") setDoneMsg(t("captiveportal.imageSaved"));
      }
    };
    reader.readAsDataURL(file);
  };

  return (
    <div className="mt-2 border-t border-border/60 pt-2">
      {!probe ? (
        <SkeletonRows rows={2} />
      ) : (
        <>
          <SettingRow
            icon={ShieldCheck}
            iconTone="accent"
            title={t("captiveportal.cardTitle")}
            description={t("captiveportal.desc")}
            help={t("help.captiveportal.body")}
            helpTitle={t("help.captiveportal.title")}
            checked={active}
            busy={busy}
            disabled={!applicable}
            disabledReason={!applicable ? t("captiveportal.onlyGuest") : undefined}
            onChange={apply}
            control={
              <span className="flex items-center gap-2">
                {active && (
                  <Pill tone={probe.running ? "ok" : "warn"}>{probe.running ? t("captiveportal.running") : t("captiveportal.configured")}</Pill>
                )}
                <Toggle checked={active} busy={busy} disabled={!applicable} onChange={apply} label={t("captiveportal.cardTitle")} />
              </span>
            }
          />

          {phase && (
            <div className="mt-2">
              <ActionBanner phase={phase} text={phase === "done" ? doneMsg : undefined} detail={detail} onDone={clear} />
            </div>
          )}

          {applicable && active && (
            <div className="pt-2 flex flex-col gap-3">
              <Field label={t("captiveportal.titleLabel")} icon={Type}
                error={titleBad ? t("captiveportal.textBad") : undefined}
                inputProps={{ value: title, onChange: (e) => setTitle(e.target.value), maxLength: 64, placeholder: t("captiveportal.titleHint") }} />

              <label className="block">
                <span className="mb-1.5 flex items-center gap-1 text-caption font-medium text-muted">
                  {t("captiveportal.messageLabel")}
                </span>
                <textarea
                  value={message}
                  onChange={(e) => setMessage(e.target.value)}
                  maxLength={512}
                  rows={3}
                  placeholder={t("captiveportal.messageHint")}
                  className="w-full rounded-[10px] border border-transparent bg-fill px-3 py-2 text-body outline-none
                    placeholder:text-faint transition-[background-color,border-color,box-shadow] duration-[var(--dur-fast)]
                    hover:border-border-strong focus:bg-surface focus:shadow-[0_0_0_2px_var(--color-accent)]"
                />
                {messageBad && <p className="mt-1 text-caption text-danger">{t("captiveportal.textBad")}</p>}
              </label>

              <div>
                <Field label={t("captiveportal.codeLabel")} icon={KeyRound}
                  hint={probe.has_access_code ? t("captiveportal.codeKeepHint") : t("captiveportal.codeHint")}
                  error={!codeOk ? t("captiveportal.codeBad") : undefined}
                  inputProps={{ value: accessCode, onChange: (e) => setAccessCode(e.target.value), maxLength: 32, placeholder: t("captiveportal.codePlaceholder"), autoComplete: "off" }} />
                {probe.has_access_code && (
                  <div className="mt-2 flex items-center gap-2">
                    <Pill tone="ok">{t("captiveportal.codeSet")}</Pill>
                    <Button variant="secondary" size="sm" icon={Trash2} disabled={busy} onClick={() => setConfirmCode(true)}>
                      {t("captiveportal.codeRemove")}
                    </Button>
                  </div>
                )}
              </div>

              <Field label={t("captiveportal.sessionLabel")} icon={Timer} hint={t("captiveportal.sessionHint")}
                error={!sessionOk ? t("captiveportal.sessionBad") : undefined}
                inputProps={{ value: sessionMinutes, onChange: (e) => setSessionMinutes(e.target.value), inputMode: "numeric", mono: true }} />

              <div>
                <span className="mb-1.5 flex items-center gap-1 text-caption font-medium text-muted">
                  {t("captiveportal.imageLabel")}
                </span>
                <div className="flex items-center gap-2">
                  <input ref={fileRef} type="file" accept=".png,.jpg,.jpeg,.gif,.webp" onChange={onFile} className="hidden" />
                  <Button variant="secondary" size="sm" icon={ImageUp} disabled={busy} onClick={() => fileRef.current?.click()}>
                    {probe.has_image ? t("captiveportal.imageReplace") : t("captiveportal.imageUpload")}
                  </Button>
                  {probe.has_image && <Pill tone="ok">{t("captiveportal.imageSet")}</Pill>}
                </div>
                {imageErr ? <p className="mt-1 text-caption text-danger">{imageErr}</p>
                  : <p className="mt-1 text-caption text-muted">{t("captiveportal.imageHint")}</p>}
              </div>

              <AdvancedDisclosure label={t("captiveportal.customTitle")} defaultOpen={probe.custom_html}>
                <p className="text-caption text-muted mb-2">
                  {probe.custom_html ? t("captiveportal.customKeepHint") : t("captiveportal.customHint")}
                </p>
                <textarea
                  value={customHtml}
                  onChange={(e) => setCustomHtml(e.target.value)}
                  rows={6}
                  placeholder={t("captiveportal.customPlaceholder")}
                  className="w-full rounded-[10px] border border-transparent bg-fill px-3 py-2 text-small font-mono outline-none
                    placeholder:text-faint transition-[background-color,border-color,box-shadow] duration-[var(--dur-fast)]
                    hover:border-border-strong focus:bg-surface focus:shadow-[0_0_0_2px_var(--color-accent)]"
                />
                {probe.custom_html && (
                  <div className="mt-2 flex items-center gap-2">
                    <Pill tone="ok">{t("captiveportal.customSet")}</Pill>
                    <Button variant="secondary" size="sm" icon={Trash2} disabled={busy} onClick={() => setConfirmPage(true)}>
                      {t("captiveportal.customRemove")}
                    </Button>
                  </div>
                )}
              </AdvancedDisclosure>

              <div className="flex gap-2">
                <Button size="sm" loading={busy} disabled={!sessionOk || !codeOk || titleBad || messageBad} onClick={save}>
                  {t("captiveportal.save")}
                </Button>
              </div>
            </div>
          )}
        </>
      )}

      <ConfirmDialog
        open={confirmCode}
        onClose={() => setConfirmCode(false)}
        onConfirm={() => { setConfirmCode(false); void removeCode(); }}
        title={t("captiveportal.codeRemoveTitle")}
        consequence={t("captiveportal.codeRemoveConsequence")}
        confirmLabel={t("captiveportal.codeRemove")}
      />
      <ConfirmDialog
        open={confirmPage}
        onClose={() => setConfirmPage(false)}
        onConfirm={() => { setConfirmPage(false); void removePage(); }}
        title={t("captiveportal.customRemoveTitle")}
        consequence={t("captiveportal.customRemoveConsequence")}
        confirmLabel={t("captiveportal.customRemove")}
      />
    </div>
  );
}
