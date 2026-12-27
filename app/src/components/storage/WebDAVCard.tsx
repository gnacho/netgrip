import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Copy, Globe, KeyRound } from "lucide-react";
import { api, type InstallJob } from "../../api";
import type { WebDAVProbe } from "../../types";
import {
  ActionBanner, Button, Card, Field, IconTile, Input, Modal, Pill, SkeletonRows, Toggle, useToast,
} from "../ui";
import { InstallProgress, useInstallJob } from "../wizard/common";
import { useActionCycle } from "../wifi/action";
import { copyText } from "../../lib/clipboard";

/**
 * WebDAV (#826): las mismas carpetas del disco, por HTTP con usuario y
 * contraseña, para iOS y gestores de archivos que no hablan SMB.
 *
 * Va aparte de ServiceRow porque su configuración no es un simple
 * interruptor: lleva credenciales, puerto y lista de carpetas.
 */
export function WebDAVCard({ probe, mounts, onChanged, index = 2 }: {
  probe?: WebDAVProbe;
  mounts: string[];
  onChanged: () => void;
  index?: number;
}) {
  const { t } = useTranslation();
  const { push } = useToast();
  const { phase, detail, busy, run, clear } = useActionCycle();
  const { begin, running: installing, job } = useInstallJob();
  const [open, setOpen] = useState(false);
  const [paths, setPaths] = useState<string[]>([]);
  const [port, setPort] = useState("8081");
  const [user, setUser] = useState("casa");
  const [password, setPassword] = useState("");
  const [readOnly, setReadOnly] = useState(false);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!open || !probe) return;
    setPaths(probe.paths ?? []);
    setPort(String(probe.port || 8081));
    setUser(probe.user || "casa");
    setReadOnly(probe.read_only);
    setPassword("");
    setCopied(false);
  }, [open, probe]);

  const togglePath = (p: string) =>
    setPaths((cur) => (cur.includes(p) ? cur.filter((x) => x !== p) : [...cur, p]));

  const install = async () => {
    try {
      const res = await begin(async () => {
        const r = await api.installStorageService("webdav");
        return { job: r.job ?? ({ phase: "done", total: 0, done: 0 } as InstallJob) };
      });
      if (res.phase === "done") onChanged();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    }
  };

  const save = () => {
    void run(() => api.setWebDAV({
      paths,
      port: Number(port) || 8081,
      user: user.trim(),
      password: password || undefined,
      read_only: readOnly,
    })).then((res) => {
      if (res?.status === "applied") { setOpen(false); onChanged(); }
    });
  };

  const generate = async () => {
    try {
      const r = await api.webdavPassword();
      setPassword(r.password);
      setCopied(false);
    } catch { /* el usuario puede escribirla a mano */ }
  };

  if (!probe) return <Card index={index} icon={Globe} title={t("storage.webdav.title")}><SkeletonRows rows={2} /></Card>;

  return (
    <Card index={index} icon={Globe} title={t("storage.webdav.title")} help="webdav">
      <div className="flex items-start gap-3">
        <IconTile icon={Globe} tone="accent" />
        <div className="flex-1 min-w-0">
          <p className="text-small text-muted">{t("storage.webdav.desc")}</p>
          {probe.installed && (
            <div className="mt-1 flex flex-wrap items-center gap-2">
              <span className="font-mono text-caption text-faint">{probe.url}</span>
              {probe.user && <Pill tone="muted"><KeyRound size={12} className="mr-1" />{probe.user}</Pill>}
              {probe.read_only && <Pill tone="muted">{t("storage.webdav.readOnly")}</Pill>}
            </div>
          )}
        </div>
        <div className="flex items-center gap-2.5 shrink-0 pt-1">
          {!probe.installed ? (
            probe.available ? (
              <>
                <Pill tone="muted">{t("storage.svcNotInstalled")}</Pill>
                <Button size="sm" variant="secondary" loading={installing} onClick={install}>
                  {t("storage.svcInstall")}
                </Button>
              </>
            ) : (
              <Pill tone="muted">{t("storage.svcUnavailable")}</Pill>
            )
          ) : (
            <>
              <Pill tone={probe.running ? "ok" : "muted"}>
                {probe.running ? t("storage.serviceOn") : t("storage.serviceOff")}
              </Pill>
              <Button size="sm" variant="secondary" onClick={() => setOpen(true)}>
                {t("storage.webdav.configure")}
              </Button>
            </>
          )}
        </div>
      </div>

      {installing && <div className="mt-2"><InstallProgress job={job} /></div>}

      {phase && (
        <div className="mt-3">
          <ActionBanner
            phase={phase}
            text={phase === "done" ? t("storage.webdav.saved") : undefined}
            detail={detail}
            onDone={clear}
          />
        </div>
      )}

      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={t("storage.webdav.configureTitle")}
        footer={
          <>
            <Button variant="ghost" onClick={() => setOpen(false)}>{t("common.cancel")}</Button>
            <Button loading={busy} disabled={paths.length === 0 || !user.trim()} onClick={save}>
              {t("common.save")}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <div>
            <p className="text-small font-medium">{t("storage.webdav.folders")}</p>
            {mounts.length === 0 ? (
              <p className="mt-1 text-small text-muted">{t("storage.foldersNoMounts")}</p>
            ) : (
              <div className="mt-1 flex flex-col gap-2">
                {mounts.map((m) => (
                  <label key={m} className="flex items-center gap-2 text-body">
                    <input type="checkbox" className="accent-accent" checked={paths.includes(m)} onChange={() => togglePath(m)} />
                    <span className="font-mono text-small">{m}</span>
                  </label>
                ))}
              </div>
            )}
          </div>

          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("storage.webdav.user")} hint={t("storage.webdav.userHint")}>
              <Input value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" />
            </Field>
            <Field label={t("storage.webdav.port")} mono hint={t("storage.webdav.portHint")}>
              <Input value={port} onChange={(e) => setPort(e.target.value)} inputMode="numeric" />
            </Field>
          </div>

          <Field label={t("storage.webdav.password")} hint={t("storage.webdav.passwordHint")}>
            <div className="flex items-center gap-2">
              <Input value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" />
              <Button size="sm" variant="secondary" onClick={generate}>{t("storage.webdav.generate")}</Button>
              {password && (
                <Button size="sm" variant="ghost" icon={Copy}
                  onClick={() => copyText(password).then(() => setCopied(true)).catch(() => {})}>
                  {copied ? t("storage.webdav.copied") : t("storage.webdav.copy")}
                </Button>
              )}
            </div>
          </Field>

          <div className="flex items-center justify-between gap-3 py-1">
            <div className="min-w-0">
              <p className="text-body font-medium">{t("storage.webdav.readOnlyLabel")}</p>
              <p className="text-small text-muted">{t("storage.webdav.readOnlyHint")}</p>
            </div>
            <Toggle checked={readOnly} onChange={setReadOnly} label={t("storage.webdav.readOnlyLabel")} />
          </div>
        </div>
      </Modal>
    </Card>
  );
}
