import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ShieldCheck, ShieldX, HelpCircle } from "lucide-react";
import { api } from "../../api";
import type { ReleaseSupportProbe } from "../../types";
import { Card, Pill, SkeletonRows } from "../ui";

/**
 * Whether the OpenWrt series on this device is still maintained upstream
 * (#1181). Three honest answers, never two: supported, out of support, and
 * "cannot tell" when the release index could not be read. A series that is
 * out of support may still be fully patched point-wise and receive nothing
 * new, so the card says what is true and points at the support list instead
 * of promising an upgrade, which a dropped device cannot take.
 */
export function ReleaseSupportCard({ index = 10 }: { index?: number }) {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<ReleaseSupportProbe>();

  useEffect(() => {
    api.releaseSupport().then(setProbe).catch(() => setProbe(undefined));
  }, []);

  if (!probe) {
    return <Card index={index} icon={ShieldCheck} title={t("releaseSupport.title")}><SkeletonRows rows={1} /></Card>;
  }

  const tone = probe.state === "supported" ? "ok" : probe.state === "eol" ? "warn" : "muted";
  const Icon = probe.state === "supported" ? ShieldCheck : probe.state === "eol" ? ShieldX : HelpCircle;
  const label = t(`releaseSupport.state.${probe.state}`, { defaultValue: probe.state });

  return (
    <Card index={index} icon={Icon} iconTone={tone === "ok" ? "teal" : tone === "warn" ? "warn" : "muted"}
      title={t("releaseSupport.title")}
      action={<Pill tone={tone}>{label}</Pill>}>
      <p className="text-small text-muted">
        {probe.state === "supported" && t("releaseSupport.bodySupported", { series: probe.series })}
        {probe.state === "eol" && t("releaseSupport.bodyEol", { series: probe.series, newest: probe.newest ?? "" })}
        {probe.state === "unknown" && t("releaseSupport.bodyUnknown")}
      </p>
      <p className="mt-2 text-caption text-muted">
        {t("releaseSupport.on", { version: probe.version || "—" })}
      </p>
      {probe.state !== "supported" && (
        <p className="mt-1 text-caption text-muted">
          {t("releaseSupport.supportLink")}{" "}
          <a className="text-accent underline" target="_blank" rel="noreferrer"
            href="https://openwrt.org/docs/guide-developer/security">
            openwrt.org · security
          </a>
        </p>
      )}
    </Card>
  );
}
