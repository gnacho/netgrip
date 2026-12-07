import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Cpu } from "lucide-react";
import { api } from "../api";
import type { ProcessesProbe } from "../types";
import { Card, Pill } from "../components/ui";

/** Procesos (#1084): lo que corre ahora mismo, leído del kernel en una
 *  pasada. Solo lectura a propósito: matar netifd o dnsmasq desde la web es
 *  un pie de banco, y para eso ya está el arranque de servicios. */
export function ProcessesPage() {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<ProcessesProbe>();
  const [sort, setSort] = useState<"rss" | "cpu" | "name">("rss");
  const [showKernel, setShowKernel] = useState(false);

  const load = useCallback(() => {
    api.processes().then(setProbe).catch(() => setProbe(undefined));
  }, []);
  useEffect(() => { load(); }, [load]);

  const rows = useMemo(() => {
    if (!probe) return [];
    const list = probe.processes.filter((p) => showKernel || !p.kernel);
    return [...list].sort((a, b) => {
      if (sort === "name") return a.name.localeCompare(b.name);
      if (sort === "cpu") return b.cpu_ticks - a.cpu_ticks;
      return b.rss_kb - a.rss_kb;
    });
  }, [probe, sort, showKernel]);

  return (
    <Card title={t("processes.title")} icon={Cpu} iconTone="accent" help="processes">
      <div className="flex flex-wrap items-center gap-2 pb-3 text-small">
        <label className="flex items-center gap-2">
          <span className="text-muted">{t("processes.sortBy")}</span>
          <select
            className="rounded border border-border bg-background px-2 py-1"
            value={sort}
            onChange={(e) => setSort(e.target.value as "rss" | "cpu" | "name")}
          >
            <option value="rss">{t("processes.sortRss")}</option>
            <option value="cpu">{t("processes.sortCpu")}</option>
            <option value="name">{t("processes.sortName")}</option>
          </select>
        </label>
        <label className="ml-auto flex items-center gap-2">
          <input type="checkbox" checked={showKernel} onChange={(e) => setShowKernel(e.target.checked)} />
          <span className="text-muted">{t("processes.showKernel")}</span>
        </label>
      </div>

      {!probe ? (
        <p className="text-small text-muted">{t("processes.loading")}</p>
      ) : (
        <>
          <div className="overflow-x-auto">
            <table className="w-full text-small">
              <thead className="text-muted">
                <tr className="text-left">
                  <th className="py-1 pr-3 font-medium">{t("processes.colPid")}</th>
                  <th className="py-1 pr-3 font-medium">{t("processes.colName")}</th>
                  <th className="py-1 pr-3 font-medium">{t("processes.colRss")}</th>
                  <th className="py-1 pr-3 font-medium">{t("processes.colCpu")}</th>
                  <th className="py-1 font-medium">{t("processes.colCmdline")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border/60">
                {rows.map((p) => (
                  <tr key={p.pid}>
                    <td className="py-1 pr-3 tabular-nums text-muted">{p.pid}</td>
                    <td className="py-1 pr-3">
                      <span className="font-medium">{p.name}</span>
                      {p.kernel && <Pill className="ml-2">{t("processes.kernelTag")}</Pill>}
                    </td>
                    <td className="py-1 pr-3 tabular-nums">{Math.round(p.rss_kb / 1024)} MB</td>
                    <td className="py-1 pr-3 tabular-nums text-muted">{p.cpu_ticks}</td>
                    <td className="py-1 truncate text-muted" title={p.cmdline}>{p.cmdline || "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p className="pt-3 text-small text-muted">
            {probe.truncated
              ? t("processes.truncated", { shown: rows.length, total: probe.total })
              : t("processes.total", { total: probe.total })}
          </p>
        </>
      )}
    </Card>
  );
}
