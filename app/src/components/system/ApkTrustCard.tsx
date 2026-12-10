import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { KeyRound } from "lucide-react";
import { api } from "../../api";
import type { ApkTrustProbe } from "../../types";
import { Button, Card, Pill, useToast } from "../ui";

/** Claves y pins de apk (#1083). Dos listas de solo lectura y una acción:
 *  fijar (o soltar) la versión de un paquete del world. Las claves no se
 *  tocan desde aquí: una clave es el ancla de confianza de todo lo demás. */
export function ApkTrustCard({ index = 2 }: { index?: number }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<ApkTrustProbe>();
  const [busy, setBusy] = useState(false);
  const [editing, setEditing] = useState<{ name: string; version: string }>();

  const load = () => {
    api.apkTrust().then(setProbe).catch(() => setProbe(undefined));
  };
  useEffect(() => { load(); }, []);

  const apply = async (name: string, version: string) => {
    setBusy(true);
    try {
      const res = await api.setApkPin({ name, version });
      if (res.status !== "applied") {
        push({ tone: "danger", text: res.error || t("action.failed") });
      } else {
        push({ tone: "ok", text: version ? t("apkTrust.pinned", { name, version }) : t("apkTrust.unpinned", { name }) });
        setProbe(res.state);
      }
    } catch (err) {
      push({ tone: "danger", text: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusy(false);
      setEditing(undefined);
    }
  };

  if (!probe) return null;

  return (
    <Card index={index} title={t("apkTrust.title")} icon={KeyRound} iconTone="accent" help="apkTrust" collapsible className="md:col-span-2">
      {!probe.applicable ? (
        <p className="text-small text-muted">{t("apkTrust.notApplicable")}</p>
      ) : (
        <div className="flex flex-col gap-4">
          <div>
            <p className="text-small font-medium">{t("apkTrust.keysTitle")}</p>
            <ul className="mt-2 divide-y divide-border/60">
              {probe.keys.map((k) => (
                <li key={k.file} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-small">
                  <span className="font-medium">{k.file}</span>
                  {k.type && <Pill>{k.type}</Pill>}
                  <code className="text-[11px] text-muted">{k.sha256.slice(0, 16)}…</code>
                </li>
              ))}
            </ul>
            <p className="mt-2 text-small text-muted">{t("apkTrust.keysNote")}</p>
          </div>

          <div>
            <p className="text-small font-medium">{t("apkTrust.worldTitle")}</p>
            {probe.world_error ? (
              <p className="mt-2 text-small text-muted">{t("apkTrust.worldError", { error: probe.world_error })}</p>
            ) : (
              <ul className="mt-2 divide-y divide-border/60">
                {probe.world.map((e) => (
                  <li key={e.name + (e.tag ?? "")} className="flex flex-wrap items-center gap-x-3 gap-y-2 py-2 text-small">
                    <span className="font-medium">{e.name}</span>
                    {e.tag && <Pill>@{e.tag}</Pill>}
                    <span className="text-muted">
                      {e.pinned ? t("apkTrust.pinnedAt", { version: e.version ?? "" }) : t("apkTrust.unpinnedState")}
                    </span>
                    <span className="ml-auto flex items-center gap-2">
                      {editing?.name === e.name ? (
                        <>
                          <input
                            className="w-32 rounded border border-border bg-background px-2 py-1 text-small"
                            placeholder={t("apkTrust.versionPlaceholder")}
                            value={editing.version}
                            onChange={(ev) => setEditing({ name: e.name, version: ev.target.value })}
                          />
                          <Button size="sm" disabled={busy || !editing.version} onClick={() => apply(e.name, editing.version)}>
                            {t("action.save")}
                          </Button>
                          <Button size="sm" variant="ghost" onClick={() => setEditing(undefined)}>
                            {t("action.cancel")}
                          </Button>
                        </>
                      ) : (
                        <>
                          <Button size="sm" disabled={busy} onClick={() => setEditing({ name: e.name, version: e.version ?? "" })}>
                            {e.pinned ? t("apkTrust.changePin") : t("apkTrust.pin")}
                          </Button>
                          {e.pinned && (
                            <Button size="sm" variant="ghost" disabled={busy} onClick={() => apply(e.name, "")}>
                              {t("apkTrust.unpin")}
                            </Button>
                          )}
                        </>
                      )}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>
      )}
    </Card>
  );
}
