import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { CornerDownLeft, Search } from "lucide-react";
import { NAV_GROUPS, hubById, type Page } from "../lib/nav";
import { paletteHaystack, rankEntries } from "../lib/palette";

/** Entries the palette offers: every visible page, plus a few actions that
 *  are otherwise buried in Settings (#1241). */
export interface PaletteAction {
  id: string;
  labelKey: string;
  run: () => void;
}

/**
 * Command palette (#1241): Ctrl/Cmd+K, type what you want to do, Enter.
 *
 * It exists because the panel has thirty-odd pages behind hubs and tabs and
 * finding one means remembering which hub it lives in. The search is over
 * labels plus aliases (see lib/palette.ts), not over live device data: that
 * would be a different feature and mixing it in makes both worse.
 */
export function CommandPalette({ open, onOpenChange, visible, onNavigate, actions = [] }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Pages the current role may open; a palette must not offer forbidden ones. */
  visible: (page: Page) => boolean;
  /** The shell's navigate, so the palette inherits the unsaved-changes guard
   *  instead of routing around it. */
  onNavigate: (page: Page) => void;
  actions?: PaletteAction[];
}) {
  const { t } = useTranslation();
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLUListElement>(null);

  const pages = useMemo(() => {
    const out: { page: Page; group?: string; hub?: string }[] = [];
    for (const g of NAV_GROUPS) {
      for (const it of g.items) {
        const hub = it.hub ? hubById(it.hub) : undefined;
        const ids: Page[] = it.hub ? (hub?.tabs ?? []) : [it.page as Page];
        for (const page of ids) {
          if (!visible(page)) continue;
          out.push({
            page,
            group: g.group ? t(g.group) : undefined,
            hub: hub ? t(hub.labelKey) : undefined,
          });
        }
      }
    }
    return out;
  }, [t, visible]);

  const entries = useMemo(
    () =>
      pages.map((p) => ({
        page: p.page,
        haystack: paletteHaystack({ label: t(`nav.${p.page}`), group: p.group, hub: p.hub }, p.page),
      })),
    [pages, t],
  );

  const filteredPages = useMemo(
    () => rankEntries(entries, query, (p) => t(`nav.${p}`)).slice(0, 8),
    [entries, query, t],
  );

  const filteredActions = useMemo(() => {
    const q = query.trim().toLowerCase();
    return actions
      .map((a) => ({ a, label: t(a.labelKey).toLowerCase() }))
      .filter(({ label, a }) => !q || label.includes(q) || a.id.includes(q))
      .slice(0, 4);
  }, [actions, query, t]);

  const total = filteredPages.length + filteredActions.length;

  // Reset when it opens: a palette that remembers the last query makes the
  // second use slower than the first.
  useEffect(() => {
    if (!open) return;
    setQuery("");
    setActive(0);
    const id = window.setTimeout(() => inputRef.current?.focus(), 20);
    return () => window.clearTimeout(id);
  }, [open]);

  useEffect(() => {
    if (active >= total) setActive(0);
  }, [active, total]);

  // Keep the highlighted row in view when moving with the keyboard.
  useEffect(() => {
    const el = listRef.current?.querySelector<HTMLElement>(`[data-idx="${active}"]`);
    el?.scrollIntoView({ block: "nearest" });
  }, [active]);

  if (!open) return null;

  const go = (page: Page) => {
    onOpenChange(false);
    onNavigate(page);
  };

  const runActive = () => {
    const page = filteredPages[active];
    if (page) return go(page.page);
    const action = filteredActions[active - filteredPages.length];
    if (action) {
      onOpenChange(false);
      action.a.run();
    }
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Escape") {
      e.preventDefault();
      onOpenChange(false);
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((i) => (total === 0 ? 0 : (i + 1) % total));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((i) => (total === 0 ? 0 : (i - 1 + total) % total));
    } else if (e.key === "Enter") {
      e.preventDefault();
      runActive();
    }
  };

  return (
    <div
      className="fixed inset-0 z-[70] flex items-start justify-center bg-bg/60 p-4 pt-[12vh] backdrop-blur-[6px]"
      onClick={() => onOpenChange(false)}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={t("palette.title")}
        className="w-full max-w-lg overflow-hidden rounded-lg border border-border bg-surface shadow-xl"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2 border-b border-border px-3">
          <Search size={16} aria-hidden="true" className="shrink-0 text-muted" />
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={onKeyDown}
            placeholder={t("palette.placeholder")}
            aria-label={t("palette.placeholder")}
            aria-describedby="palette-hint"
            className="h-11 w-full bg-transparent text-body outline-none placeholder:text-faint"
            autoComplete="off"
            spellCheck={false}
          />
        </div>

        <ul ref={listRef} role="listbox" aria-label={t("palette.results")} className="max-h-[52vh] overflow-y-auto py-1">
          {filteredPages.map((e, i) => (
            <li key={e.page} data-idx={i} role="option" aria-selected={active === i}>
              <button
                type="button"
                onMouseEnter={() => setActive(i)}
                onClick={() => go(e.page)}
                className={`flex w-full items-center gap-2 px-3 py-2 text-left text-small ${
                  active === i ? "bg-accent-soft text-accent" : "text-text hover:bg-surface-2"
                }`}
              >
                <span className="min-w-0 flex-1 truncate">{t(`nav.${e.page}`)}</span>
                {active === i && <CornerDownLeft size={14} aria-hidden="true" className="shrink-0" />}
              </button>
            </li>
          ))}
          {filteredActions.map(({ a }, k) => {
            const i = filteredPages.length + k;
            return (
              <li key={a.id} data-idx={i} role="option" aria-selected={active === i}>
                <button
                  type="button"
                  onMouseEnter={() => setActive(i)}
                  onClick={() => { onOpenChange(false); a.run(); }}
                  className={`flex w-full items-center gap-2 px-3 py-2 text-left text-small ${
                    active === i ? "bg-accent-soft text-accent" : "text-text hover:bg-surface-2"
                  }`}
                >
                  <span className="min-w-0 flex-1 truncate">{t(a.labelKey)}</span>
                  <span className="shrink-0 text-caption text-faint">{t("palette.action")}</span>
                </button>
              </li>
            );
          })}
          {total === 0 && (
            <li className="px-3 py-6 text-center text-small text-muted">{t("palette.empty")}</li>
          )}
        </ul>

        <p id="palette-hint" className="border-t border-border px-3 py-1.5 text-caption text-faint">
          {t("palette.hint")}
        </p>
      </div>
    </div>
  );
}

/** Global shortcut: Ctrl/Cmd+K toggles the palette from anywhere. */
export function usePaletteShortcut(onToggle: () => void) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        onToggle();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onToggle]);
}
