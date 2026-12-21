import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ShieldCheck, ShieldAlert, HelpCircle } from "lucide-react";
import { api } from "../../api";
import type { KernelCVEProbe } from "../../types";
import { Card, Pill, SkeletonRows } from "../ui";

/**
 * Known kernel CVEs the running kernel is exposed to (#1042, shown since
 * #1426). The comparison has been served correctly by /api/kernel-cve since
 * #1117 and no screen asked for it, so a gateway that was exposed, with the
 * fixed version already known, said nothing.
 *
 * Three honest answers, same shape as ReleaseSupportCard: exposed, clear, and
 * "cannot tell". The last one is not decoration - a kernel whose branch is not
 * in the table, or a version string nothing could be read from, produces no
 * findings, and reading that as safe is the one mistake this card must not
 * make. That is why the state comes from the server instead of being inferred
 * from findings.length.
 *
 * What it does not do: name the OpenWrt release that carries the fix. Knowing
 * that 25.12.7 ships 6.12.122 needs a per-target profiles.json from
 * downloads.openwrt.org, which is a network read per device. Filed separately.
 */
export function KernelCVECard({ index = 10 }: { index?: number }) {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<KernelCVEProbe>();

  useEffect(() => {
    api.kernelCve().then(setProbe).catch(() => setProbe(undefined));
  }, []);

  if (!probe) {
    return <Card index={index} icon={ShieldCheck} title={t("kernelCve.title")}><SkeletonRows rows={1} /></Card>;
  }

  const exposed = probe.state === "exposed";
  const clear = probe.state === "clear";
  const tone = exposed ? "warn" : clear ? "ok" : "muted";
  const Icon = exposed ? ShieldAlert : clear ? ShieldCheck : HelpCircle;
  const label = t(`kernelCve.state.${probe.state}`, { defaultValue: probe.state });

  return (
    <Card index={index} icon={Icon} iconTone={exposed ? "warn" : clear ? "teal" : "muted"}
      title={t("kernelCve.title")}
      action={<Pill tone={tone}>{label}</Pill>}>
      <p className="text-small text-muted">
        {exposed && t("kernelCve.bodyExposed", { count: probe.findings.length })}
        {clear && t("kernelCve.bodyClear")}
        {!exposed && !clear && t("kernelCve.bodyUnknown")}
      </p>
      {exposed && (
        <ul className="mt-2 space-y-2">
          {probe.findings.filter((f) => f.updatable).map((f) => (
            <li key={f.id} className="text-caption text-muted">
              <span className="text-text">{f.id}</span>
              {" · "}{f.what}
              {f.fixed_in && <>{" · "}{t("kernelCve.fixedIn", { version: f.fixed_in })}</>}
            </li>
          ))}
        </ul>
      )}
      <p className="mt-2 text-caption text-muted">
        {t("kernelCve.on", { version: probe.kernel || "—" })}
      </p>
      <p className="mt-1 text-caption text-muted">{t("kernelCve.curated")}</p>
    </Card>
  );
}
