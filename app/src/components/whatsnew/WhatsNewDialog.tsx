import { ExternalLink } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Modal, Pill } from "../ui";
import { NOTE_VERSIONS, RELEASE_NOTES } from "./releaseNotes";
import { closeWhatsNew, useWhatsNewOpen } from "./store";

const CHANGELOG = "https://github.com/gnacho/netgrip/releases";

/**
 * In-app release notes (#996): one section per version, one card per change,
 * an animated demo where it explains the change better than prose. The copy
 * lives in the language catalogs (#1874), like the rest of the panel.
 */
export function WhatsNewHost() {
  const { t } = useTranslation();
  const open = useWhatsNewOpen();
  return (
    <Modal open={open} onClose={closeWhatsNew} title={t("whatsNew.dialogTitle")} xlarge>
      <div className="flex flex-col gap-6">
        <p className="text-small text-muted">{t("whatsNew.intro")}</p>

        {NOTE_VERSIONS.map((version, i) => (
          <section key={version} className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-h2 font-semibold text-text">v{version}</h2>
              {i === 0 && <Pill tone="accent">{t("whatsNew.latest")}</Pill>}
            </div>
            <div className="grid gap-3 md:grid-cols-2">
              {RELEASE_NOTES.filter((n) => n.version === version).map((note) => {
                const Icon = note.icon;
                const Demo = note.Demo;
                return (
                  <article
                    key={note.id}
                    className="flex flex-col rounded-xl border border-border bg-surface p-4"
                  >
                    <div className="flex items-start gap-3">
                      <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-border bg-surface-2 text-accent">
                        <Icon size={18} strokeWidth={1.75} aria-hidden="true" />
                      </span>
                      <div className="min-w-0">
                        <h3 className="text-body font-semibold text-text">{t(`whatsNew.notes.${note.id}.title`)}</h3>
                        <p className="mt-1 text-caption leading-relaxed text-muted">{t(`whatsNew.notes.${note.id}.body`)}</p>
                      </div>
                    </div>
                    {Demo && (
                      <div className="mt-3 flex-1 rounded-lg border border-border bg-surface-2/40 p-3">
                        <Demo />
                      </div>
                    )}
                    {note.pr && (
                      <footer className="mt-3 flex justify-end">
                        <a
                          href={`https://github.com/gnacho/netgrip/pull/${note.pr}`}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex items-center gap-1 rounded-md border border-border px-1.5 py-0.5 font-mono text-caption text-muted transition-colors hover:border-accent/40 hover:text-accent"
                        >
                          #{note.pr}
                          <ExternalLink size={11} aria-hidden="true" />
                        </a>
                      </footer>
                    )}
                  </article>
                );
              })}
            </div>
          </section>
        ))}

        <a
          href={CHANGELOG}
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-1 text-small font-medium text-accent hover:text-accent-hover"
        >
          {t("whatsNew.changelog")}
          <ExternalLink size={13} aria-hidden="true" />
        </a>
      </div>
    </Modal>
  );
}
