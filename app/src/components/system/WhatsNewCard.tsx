import { Sparkles } from "lucide-react";
import { Button, Card } from "../ui";
import { openWhatsNew } from "../whatsnew/store";

/**
 * Entry point in Settings (#996). The copy is English on purpose: release
 * notes are English and are not translated.
 */
export function WhatsNewCard({ index = 0 }: { index?: number }) {
  return (
    <Card index={index} title="What's new" icon={Sparkles}>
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
