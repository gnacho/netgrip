import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Power } from "lucide-react";
import { api } from "../api";
import type { StartupProbe } from "../types";
import { Button, Card, Pill, useToast } from "../components/ui";

/** Arranque (#1084): qué servicios se levantan al bootear y con qué enlace.
 *  El interruptor llama al init script del propio servicio, que es quien
 *  escribe el par de enlaces S y K; el estado se relee del disco, no se asume. */
export function StartupPage() {
  const { t, } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<StartupProbe>();
  const [busy, setBusy] = useState<string>();

  const load = useCallback(() => {
    api.startup().then(setProbe).catch(() => setProbe(undefined));
  }, []);
  useEffect(() => { load(); }, [load]);

  const toggle = async (name: string, enabled: boolean) => {
    setBusy(name);
    try {
      const res = await api.setStartup({ name, enabled });
      if (res.status !== "applied") {
        push({ tone: "danger", text: res.error || t("action.failed") });
      } else {
        push({ tone: "ok", text: enabled ? t("startup.enabledToast", { name }) : t("startup.disabledToast", { name }) });
      }
      setProbe(res.state ?? (await api.startup()));
    } catch (err) {
      push({ tone: "danger", text: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusy(undefined);
    }
  };

  return (
    <Card title={t("startup.title")} icon={Power} iconTone="accent" help="startup">
      {!probe ? (
        <p className="text-small text-muted">{t("startup.loading")}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-small">
            <thead className="text-muted">
              <tr className="text-left">
                <th className="py-1 pr-3 font-medium">{t("startup.colService")}</th>
                <th className="py-1 pr-3 font-medium">{t("startup.colState")}</th>
                <th className="py-1 pr-3 font-medium">{t("startup.colLinks")}</th>
                <th className="py-1 font-medium" />
              </tr>
            </thead>
            <tbody className="divide-y divide-border/60">
              {probe.services.map((s) => (
                <tr key={s.name}>
                  <td className="py-1 pr-3 font-medium">{s.name}</td>
                  <td className="py-1 pr-3">
                    {s.enabled ? <Pill tone="ok">{t("startup.on")}</Pill> : <Pill>{t("startup.off")}</Pill>}
                    {!s.script && <Pill className="ml-2" tone="danger">{t("startup.noScript")}</Pill>}
                  </td>
                  <td className="py-1 pr-3 text-muted">
                    {[s.s_link, s.k_link].filter(Boolean).join(", ") || "—"}
                  </td>
                  <td className="py-1 text-right">
                    <Button
                      size="sm"
                      variant={s.enabled ? "ghost" : "secondary"}
                      disabled={!s.script || busy === s.name}
                      onClick={() => toggle(s.name, !s.enabled)}
                    >
                      {s.enabled ? t("startup.disable") : t("startup.enable")}
                    </Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}
