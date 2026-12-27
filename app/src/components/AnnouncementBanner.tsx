import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ExternalLink, Megaphone } from "lucide-react";
import { api } from "../api";
import type { Announcement } from "../types";
import { Banner, Button } from "./ui";
import { openWhatsNew } from "./whatsnew/store";

const DISMISS_KEY = "netgrip:announcement.dismissed";
// 15 min, not 6 h: a release announcement used to take half a day to show
// because the process and the tab each refreshed every 6 h (#891). The file
// is 17 kB served from our own landing, so the traffic is nothing.
const POLL_MS = 15 * 60 * 1000;

const pick = (m: Record<string, string> | undefined, lang: string) =>
  (m && (m[lang] || m.en || m.es || "")) || "";

/**
 * Franja de anuncios externos (#382): announcements.json del repo, servido
 * por /api/announcement y refrescado en background cada 6 h. El descarte es
 * por id y persiste en localStorage. Mismo patrón que NetPulse.
 */
export function AnnouncementBanner() {
  const { t, i18n } = useTranslation();
  const [a, setA] = useState<Announcement | null>(null);
  const [dismissed, setDismissed] = useState<string | null>(null);

  const fetchA = useCallback(() => {
    api.announcement()
      .then((json) => setA(json.active && json.announcement ? json.announcement : null))
      .catch(() => { /* sin aviso */ });
  }, []);

  useEffect(() => {
    try {
      setDismissed(localStorage.getItem(DISMISS_KEY));
    } catch { /* sin localStorage: siempre visible */ }
    fetchA();
    const id = window.setInterval(fetchA, POLL_MS);
    // A tab left open in the background for hours comes back with stale
    // news: refetch when it becomes visible again.
    const onVisible = () => {
      if (document.visibilityState === "visible") fetchA();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearInterval(id);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [fetchA]);

  if (!a || a.id === dismissed) return null;

  // announcements.json solo trae es y en: cualquier otro idioma del panel
  // (#1576) cae al ingles dentro de pick(), que es lo que ya hacia.
  const lang = (i18n.language ?? "en").slice(0, 2).toLowerCase();
  const title = pick(a.title, lang);
  const body = pick(a.body, lang);
  const urlLabel = pick(a.urlLabel, lang) || t("announcement.link");
  const warn = a.urgency === "warn";

  const dismiss = () => {
    setDismissed(a.id);
    try {
      localStorage.setItem(DISMISS_KEY, a.id);
    } catch { /* sin persistencia: se descarta hasta el refresco */ }
  };

  return (
    <Banner
      tone={warn ? "warn" : "info"}
      icon={Megaphone}
      className="mb-4"
      onDismiss={dismiss}
      action={
        <div className="flex items-center gap-2">
          <Button variant="ghost" size="sm" onClick={openWhatsNew}>
            What&apos;s new
          </Button>
          {a.url && (
            <a href={a.url} target="_blank" rel="noopener noreferrer">
              <Button variant="secondary" size="sm">
                <ExternalLink size={14} aria-hidden="true" /> {urlLabel}
              </Button>
            </a>
          )}
        </div>
      }
    >
      <span className="font-medium">{title}</span>
      {body && <span className="text-muted"> - {body}</span>}
    </Banner>
  );
}
