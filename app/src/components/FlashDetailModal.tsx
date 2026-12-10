import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Eraser } from "lucide-react";
import { Banner, Button, Modal, SkeletonRows } from "./ui";
import { api } from "../api";
import type { DiskConsumer, SystemInfo } from "../types";
import { fmtBytes } from "../lib/format";

const CONSUMER_LABELS: Record<string, string> = {
  adguard_querylog: "disk.adguard",
  netgrip_snapshots: "disk.snapshots",
  netgrip_preupdate: "disk.preupdate",
};

/** Expanded flash view: how much of the overlay filesystem is used, plus what
 *  actually fills it and a safe way to free each consumer (#1169). The card
 *  only carries the free-space gauge; this modal turns the low-disk warning
 *  into something actionable.
 */
export function FlashDetailModal({ system, open, onClose }: {
  system?: SystemInfo;
  open: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [consumers, setConsumers] = useState<DiskConsumer[]>();
  const [cleaning, setCleaning] = useState<string>();
  const [error, setError] = useState(false);

  const root = system?.root;
  const used = root ? root.total - root.free : 0;
  const usedPct = root && root.total > 0 ? (used / root.total) * 100 : 0;
  const low = root ? root.free / root.total <= 0.2 : false;

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    api.disk()
      .then((r) => { if (!cancelled) { setConsumers(r.consumers); setError(false); } })
      .catch(() => { if (!cancelled) setError(true); });
    return () => { cancelled = true; };
  }, [open]);

  const clean = async (c: DiskConsumer) => {
    const confirmKey = c.id === "adguard_querylog" ? "disk.confirmAdguard" : "disk.confirmGeneric";
    if (!window.confirm(t(confirmKey))) return;
    setCleaning(c.id);
    setError(false);
    try {
      const probe = await api.cleanDisk(c.id);
      setConsumers(probe.consumers);
    } catch {
      setError(true);
    } finally {
      setCleaning(undefined);
    }
  };

  const cleanable = consumers?.filter((c) => c.cleanable) ?? [];

  return (
    <Modal open={open} onClose={onClose} title={t("overview.flashDetailTitle")}>
      {!root ? <SkeletonRows rows={3} /> : (
        <>
          <div className="flex items-center gap-3 text-caption">
            <span className="w-20 shrink-0 text-muted">{t("overview.flashUsed")}</span>
            <div className="h-2.5 flex-1 rounded-full bg-surface-2 overflow-hidden">
              <div
                className={`h-full rounded-full ${low ? "bg-warn" : "bg-accent"}`}
                style={{ width: `${Math.min(100, usedPct)}%` }}
              />
            </div>
            <span className="w-20 text-right" style={{ fontVariantNumeric: "tabular-nums" }}>
              {Math.round(usedPct)}%
            </span>
          </div>
          <p className="mt-3 text-caption text-muted">
            {t("overview.flashSplit", {
              used: fmtBytes(used * 1024),
              free: fmtBytes(root.free * 1024),
              total: fmtBytes(root.total * 1024),
            })}
          </p>
          {low && (
            <Banner tone="warn" className="mt-3">
              {t("overview.flashLow")}
            </Banner>
          )}

          <h3 className="mt-5 text-small font-medium text-muted">{t("disk.title")}</h3>
          {!consumers ? (
            <SkeletonRows rows={3} />
          ) : error ? (
            <Banner tone="danger" className="mt-2">{t("common.loadError")}</Banner>
          ) : (
            <ul className="mt-2 divide-y divide-border">
              {consumers.map((c) => (
                <li key={c.id} className="flex items-center gap-3 py-2.5">
                  <div className="min-w-0 flex-1">
                    <p className="text-body">{t(CONSUMER_LABELS[c.id] ?? c.id)}</p>
                    <p className="text-caption text-muted">
                      {fmtBytes(c.size_bytes)}
                      {c.count > 0 && <> · {t("disk.count", { count: c.count })}</>}
                      {c.detail === "grows" && <> · {t("disk.grows")}</>}
                    </p>
                  </div>
                  {c.cleanable && (
                    <Button
                      variant="secondary"
                      size="sm"
                      icon={Eraser}
                      loading={cleaning === c.id}
                      disabled={cleaning !== undefined && cleaning !== c.id}
                      onClick={() => void clean(c)}
                    >
                      {t("disk.clean")}
                    </Button>
                  )}
                </li>
              ))}
              {cleanable.length === 0 && (
                <li className="py-2.5 text-caption text-muted">{t("disk.empty")}</li>
              )}
            </ul>
          )}
        </>
      )}
    </Modal>
  );
}
