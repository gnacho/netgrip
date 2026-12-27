import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { LockOpen } from "lucide-react";
import { api } from "../api";
import type { RestrictionsState } from "../types";
import { Banner, Button, useToast } from "./ui";

const POLL_MS = 60 * 1000;

/** Shown while `netgrip unlock` holds the client restrictions back (#1684),
 *  and after a resume that could not put all of them back. */
export function RestrictionsBanner() {
  const { t } = useTranslation();
  const { push } = useToast();
  const [state, setState] = useState<RestrictionsState>();
  const [busy, setBusy] = useState(false);

  // Keeps the items of a failed resume: the probe does not carry them.
  const load = useCallback(() => {
    api.restrictions()
      .then((s) => setState((old) => (s.suspended ? s : { ...s, items: old?.items })))
      .catch(() => { /* no session or an older panel: no notice */ });
  }, []);

  useEffect(() => {
    load();
    const id = window.setInterval(load, POLL_MS);
    const onVisible = () => { if (!document.hidden) load(); };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearInterval(id);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [load]);

  const failed = (state?.items ?? []).filter((i) => i.status === "failed");
  if (!state || (!state.suspended && failed.length === 0)) return null;

  const resume = async () => {
    setBusy(true);
    try {
      setState(await api.resumeRestrictions());
    } catch (e) {
      push({ tone: "danger", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <Banner
      tone={failed.length > 0 ? "danger" : "warn"}
      icon={LockOpen}
      className="mb-4"
      action={
        <Button variant="secondary" size="sm" loading={busy} onClick={resume}>
          {t("restrictions.resume")}
        </Button>
      }
    >
      {failed.length > 0
        ? t("restrictions.failed", { list: failed.map((i) => i.target).join(", ") })
        : t("restrictions.suspended")}
    </Banner>
  );
}
