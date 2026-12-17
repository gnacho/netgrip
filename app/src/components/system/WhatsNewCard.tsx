import { useState } from "react";
import { Sparkles, X } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button, Card } from "../ui";
import { openWhatsNew } from "../whatsnew/store";
import { NOTE_VERSIONS } from "../whatsnew/releaseNotes";

const DISMISS_KEY = "netgrip:whatsnew-dismissed";

/**
 * Entry point in Settings (#996), dismissible for the newest release (#1309):
 * closing it hides the card until a new version brings fresh notes. The copy
 * is English on purpose: release notes are English and are not translated.
 */
export function WhatsNewCard({ index = 0 }: { index?: number }) {
  const { t } = useTranslation();
  const latest = NOTE_VERSIONS[0] ?? "";
  const [dismissed, setDismissed] = useState<string | null>(() => {
    try { return localStorage.getItem(DISMISS_KEY); } catch { return null; }
  });
  if (dismissed === latest) return null;

  const dismiss = () => {
    setDismissed(latest);
    try { localStorage.setItem(DISMISS_KEY, latest); } catch { /* sin persistencia */ }
  };

  return (
    <Card
      index={index}
      title="What's new"
      icon={Sparkles}
      action={
        <Button variant="ghost" size="sm" aria-label={t("common.close")} onClick={dismiss}>
          <X size={16} aria-hidden="true" />
        </Button>
      }
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-small text-muted">
          Release notes with a short demo of each change.
        </p>
        <Button size="sm" variant="secondary" onClick={openWhatsNew}>
          Open
        </Button>
      </div>
    </Card>
  );
}
