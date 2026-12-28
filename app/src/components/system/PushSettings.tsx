import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Bell } from "lucide-react";
import { api } from "../../api";
import { disablePush, enablePush, pushStatus, pushSupported } from "../../lib/push";
import { Button, SettingRow, useToast } from "../ui";

/** Push notifications for this device, inside "Alerts and integrations". */
export function PushSettings({ onStatus }: { onStatus?: (enabled: boolean) => void }) {
  const { t } = useTranslation();
  const { push } = useToast();
  const [enabled, setEnabled] = useState(false);
  const [busy, setBusy] = useState(false);
  const supported = pushSupported();

  const show = (on: boolean) => { setEnabled(on); onStatus?.(on); };
  const fail = (e: unknown) => push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });

  useEffect(() => {
    if (supported) pushStatus().then(show).catch(() => {});
    else onStatus?.(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const toggle = async (on: boolean) => {
    setBusy(true);
    try {
      if (!on) {
        await disablePush();
        show(false);
      } else if (await enablePush()) {
        show(true);
      } else {
        push({ tone: "danger", text: t("push.denied") });
      }
    } catch (e) {
      fail(e);
    }
    setBusy(false);
  };

  if (!supported) return <p className="text-small text-muted">{t("push.unsupported")}</p>;

  return (
    <>
      <SettingRow
        title={t("push.enabled")}
        description={t("push.description")}
        checked={enabled}
        onChange={(v) => { if (!busy) void toggle(v); }}
      />
      <div className="flex gap-2 mt-3">
        <Button size="sm" variant="secondary" icon={Bell} disabled={!enabled}
          onClick={() => api.pushTest().then(() => push({ tone: "ok", text: t("push.testSent") })).catch(fail)}>
          {t("push.sendTest")}
        </Button>
      </div>
    </>
  );
}
