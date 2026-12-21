import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { FilePenLine } from "lucide-react";
import { api } from "../../api";
import type { UCIChangesProbe } from "../../types";
import { Banner, Button, Modal } from "../ui";
import { UciChangeList } from "./UciChangeList";

/** Pending UCI changes left by another session (LuCI, a shell, another
 *  admin). NetGrip commits only the config it writes, so anything listed here
 *  would be committed along the next write of that same config. The banner
 *  says so before it happens, and the dialog shows old value against staged
 *  value. Read only: discarding someone else's staged work is not a decision
 *  a status banner should take. */
export function ExternalChangesBanner() {
  const { t } = useTranslation();
  const [probe, setProbe] = useState<UCIChangesProbe>();
  const [open, setOpen] = useState(false);

  const load = useCallback(() => {
    api.uciChanges().then(setProbe).catch(() => { /* sin sesión o sin uci: sin banner */ });
  }, []);

  useEffect(() => {
    load();
    // Slow on purpose: this is a cross-session warning, not live data, and
    // every probe forks uci. Refresh on focus covers coming back from LuCI.
    const id = window.setInterval(load, 5 * 60 * 1000);
    const onVisible = () => { if (!document.hidden) load(); };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearInterval(id);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [load]);

  const changes = probe?.changes ?? [];
  if (!probe || probe.read_error || changes.length === 0) return null;

  const count = changes.length;
  const configs = probe.configs.join(", ");

  return (
    <>
      <Banner
        tone="warn"
        icon={FilePenLine}
        className="mb-4"
        action={
          <Button variant="secondary" size="sm" onClick={() => setOpen(true)}>
            {t("uciChanges.review")}
          </Button>
        }
      >
        {t("uciChanges.banner", { count, configs })}
      </Banner>

      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={t("uciChanges.title")}
        footer={
          <div className="flex items-center justify-end gap-2 w-full">
            <Button variant="secondary" size="sm" onClick={() => { load(); setOpen(false); }}>
              {t("common.close")}
            </Button>
          </div>
        }
      >
        <p className="text-small text-muted mb-3">{t("uciChanges.hint")}</p>
        <UciChangeList changes={changes} origin />
        {probe.truncated && (
          <p className="mt-3 text-caption text-warn">{t("uciChanges.truncated")}</p>
        )}
      </Modal>
    </>
  );
}
