import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Usb } from "lucide-react";
import { api } from "../api";
import type { WwanProbe } from "../types";
import { Banner, Button, Card, EmptyState, Pill, SkeletonRows, useToast } from "../components/ui";

/** WAN por USB (#1102). Un móvil compartiendo datos o un adaptador USB
 *  Ethernet: la interfaz ya existe en el sistema, aquí solo se le da una
 *  sección de red DHCP y se mete en la zona wan. Los módems qmi/mbim se
 *  listan con lo que necesitan en vez de medio configurarse. */
export function WwanPage() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [probe, setProbe] = useState<WwanProbe>();
  const [busy, setBusy] = useState<string>();

  const load = useCallback(() => {
    api.wwan().then(setProbe).catch(() => setProbe(undefined));
  }, []);
  useEffect(() => { load(); }, [load]);

  const run = async (key: string, fn: () => Promise<{ state?: WwanProbe; error?: string }>) => {
    setBusy(key);
    try {
      const res = await fn();
      if (res.error) push({ tone: "danger", text: res.error });
      if (res.state) setProbe(res.state);
      else load();
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(undefined);
    }
  };

  if (!probe) return <Card title={t("wwan.title")} icon={Usb}><SkeletonRows rows={3} /></Card>;

  return (
    <Card title={t("wwan.title")} icon={Usb} iconTone="accent" help="wwan">
      {probe.interfaces.length === 0 ? (
        <EmptyState
          small
          illustration={<Usb size={40} />}
          title={t("wwan.noneTitle")}
          body={t("wwan.noneBody")}
        />
      ) : (
        <div className="flex flex-col gap-3">
          <Banner tone="info">{t("wwan.hint")}</Banner>
          <ul className="divide-y divide-border/60">
            {probe.interfaces.map((i) => (
              <li key={i.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2.5 text-small">
                <span className="font-mono font-medium">{i.name}</span>
                {i.driver && <span className="text-muted">{i.driver}</span>}
                <Pill tone={i.up ? "ok" : "muted"}>{i.up ? t("wwan.up") : t("wwan.down")}</Pill>
                {i.section && <Pill tone="accent">{t("wwan.usedAs", { section: i.section })}</Pill>}
                {i.modem && <Pill tone="warn">{t("wwan.modem", { proto: i.proto })}</Pill>}
                <span className="ml-auto flex items-center gap-2">
                  {i.section && i.managed && (
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={busy !== undefined}
                      loading={busy === `del-${i.section}`}
                      onClick={() => void run(`del-${i.section}`, () => api.wwanDelete(i.section!))}
                    >
                      {t("wwan.remove")}
                    </Button>
                  )}
                  {!i.section && !i.modem && (
                    <Button
                      size="sm"
                      variant="secondary"
                      disabled={busy !== undefined}
                      loading={busy === `add-${i.name}`}
                      onClick={() => void run(`add-${i.name}`, () => api.wwanCreate(i.name))}
                    >
                      {t("wwan.use")}
                    </Button>
                  )}
                  {!i.section && i.modem && (
                    <span className="text-muted">{t("wwan.modemNeeds", { proto: i.proto })}</span>
                  )}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </Card>
  );
}
