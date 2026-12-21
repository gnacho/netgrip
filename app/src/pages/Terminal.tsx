import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { SquareTerminal } from "lucide-react";
import { api, isDemo } from "../api";
import type { TerminalProbe } from "../types";
import { Banner, Button, Card, EmptyState, useToast } from "../components/ui";

/** Terminal web (#1106). ttyd corre como hijo del panel sobre un socket unix
 *  en un directorio 0700 (#1333), y el panel proxya /terminal/ detrás de la
 *  sesión: este iframe es la misma puerta que el resto del panel, no una
 *  segunda. El servicio que trae el propio paquete sí escucha en la LAN, así
 *  que se avisa de él aquí (#1345). */
export function TerminalPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<TerminalProbe>();
  const [busy, setBusy] = useState(false);
  const demo = isDemo();

  const load = useCallback(() => {
    api.terminal()
      .then(setProbe)
      .catch(() => setProbe({ available: false, running: false, packaged: { present: false, enabled: false, running: false } }));
  }, []);
  useEffect(() => { load(); }, [load]);

  const set = async (enabled: boolean) => {
    setBusy(true);
    try {
      const res = await api.setTerminal(enabled);
      if (res.error) push({ tone: "danger", text: res.error });
      if (res.state) setProbe(res.state);
      else load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  if (!probe) return null;

  // The package's own service is reported, never touched: the panel does not
  // need it (it runs its own ttyd on a unix socket) but somebody may be using
  // it on purpose, so this says what it is and how to turn it off (#1345).
  const pkg = probe.packaged;
  const pkgExposed = pkg?.present === true && (pkg.running || pkg.enabled);

  return (
    <Card title={t("terminal.title")} icon={SquareTerminal} iconTone="danger" help="terminal">
      {!probe.available && !probe.running ? (
        <EmptyState
          small
          illustration={<SquareTerminal size={40} />}
          title={t("terminal.notInstalledTitle")}
          body={t("terminal.notInstalledBody")}
        />
      ) : (
        <div className="flex flex-col gap-3">
          {pkgExposed && (
            <Banner tone="danger">
              {pkg.running ? t("terminal.packagedRunning") : t("terminal.packagedEnabled")}{" "}
              <span className="font-mono">{t("terminal.packagedFix")}</span>
            </Banner>
          )}
          <Banner tone="warn">{t("terminal.warning")}</Banner>
          {demo && <Banner tone="info">{t("terminal.demoNote")}</Banner>}

          <div className="flex flex-wrap items-center gap-2">
            {probe.running ? (
              <Button variant="danger" disabled={busy} loading={busy} onClick={() => void set(false)}>
                {t("terminal.stop")}
              </Button>
            ) : (
              <Button variant="primary" disabled={busy} loading={busy} onClick={() => void set(true)}>
                {t("terminal.start")}
              </Button>
            )}
            <span className="text-small text-muted">
              {probe.running ? t("terminal.running") : t("terminal.stopped")}
            </span>
          </div>

          {probe.running && !demo && (
            <iframe
              title={t("terminal.title")}
              src="/terminal/"
              className="h-[70vh] w-full rounded-md border border-border bg-black"
            />
          )}
        </div>
      )}
    </Card>
  );
}
