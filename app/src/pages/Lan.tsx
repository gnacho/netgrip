import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { CloudOff } from "lucide-react";
import { api } from "../api";
import type { IPv6Probe, LANConfig } from "../types";
import { Button, Card, EmptyState, SkeletonRows } from "../components/ui";
import { SegmentedControl } from "../components/ui/SegmentedControl";
import { LanConfigCard } from "../components/lan/LanConfigCard";
import { ReservationsCard } from "../components/lan/ReservationsCard";
import { DnsCard } from "../components/lan/DnsCard";

/**
 * Red local (lan.md): "las direcciones de tu casa" y DNS en una pestaña, y
 * "direcciones que no cambian" (reservas DHCP) en otra. Eran tres tarjetas
 * apiladas; las reservas son una lista que suele crecer, así que tienen su
 * propio sitio. Lo avanzado (VLANs, perfiles, modos de switch) vive en la
 * página Puertos, donde están esas features en el código real.
 */
type LanTab = "net" | "fixed";

export function LanPage({ ipv6, onIpv6Change }: {
  ipv6: IPv6Probe | undefined;
  onIpv6Change: (p: IPv6Probe) => void;
}) {
  const { t } = useTranslation();
  const [cfg, setCfg] = useState<LANConfig>();
  const [error, setError] = useState(false);
  const [tab, setTab] = useState<LanTab>("net");

  const load = useCallback(async () => {
    setError(false);
    try {
      setCfg(await api.lan());
    } catch {
      setError(true);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  if (cfg && !cfg.applicable) return null;

  return (
    <div className="flex flex-col gap-[var(--card-gap)]">
      <SegmentedControl<LanTab>
        ariaLabel={t("lan.tabsAria")}
        value={tab}
        onChange={setTab}
        options={[
          { value: "net", label: t("lan.tabNet") },
          { value: "fixed", label: t("lan.tabFixed") },
        ]}
      />

      {error ? (
        <Card index={0}>
          <EmptyState
            small
            illustration={<CloudOff size={24} />}
            title={t("common.loadError")}
            action={<Button variant="secondary" size="sm" onClick={load}>{t("common.retry")}</Button>}
          />
        </Card>
      ) : !cfg ? (
        <>
          <Card index={0}><SkeletonRows rows={4} /></Card>
          <Card index={1}><SkeletonRows rows={4} /></Card>
        </>
      ) : tab === "net" ? (
        <>
          <LanConfigCard cfg={cfg} ipv6={ipv6} onChange={setCfg} onIpv6Change={onIpv6Change} index={0} />
          <DnsCard index={1} />
        </>
      ) : (
        <ReservationsCard cfg={cfg} onChange={setCfg} index={0} />
      )}
    </div>
  );
}
