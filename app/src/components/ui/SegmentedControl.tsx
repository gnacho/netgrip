import { useLayoutEffect, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";

export interface Segment<T extends string> {
  value: T;
  label: React.ReactNode;
  title?: string;
}

/**
 * SegmentedControl §6.19: pastilla surface-2 con indicador surface +
 * sombra deslizante 200ms. Máx 4 segmentos.
 */
export function SegmentedControl<T extends string>({ options, value, onChange, size = "md", ariaLabel }: {
  options: Segment<T>[];
  value: T;
  onChange: (v: T) => void;
  size?: "sm" | "md" | "lg";
  ariaLabel?: string;
}) {
  const containerRef = useRef<HTMLDivElement>(null);
  const scrollerRef = useRef<HTMLDivElement>(null);
  const tabRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const [indicator, setIndicator] = useState<{ left: number; width: number }>();

  // Tabs are one stop in the tab order with the arrows moving between them,
  // the pattern screen readers expect from role="tablist". Without this the
  // strip looked like tabs and behaved like a row of buttons.
  const onKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    const idx = options.findIndex((o) => o.value === value);
    if (idx < 0 || options.length < 2) return;
    let next: number;
    if (e.key === "ArrowRight" || e.key === "ArrowDown") next = (idx + 1) % options.length;
    else if (e.key === "ArrowLeft" || e.key === "ArrowUp") next = (idx - 1 + options.length) % options.length;
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = options.length - 1;
    else return;
    e.preventDefault();
    onChange(options[next].value);
    tabRefs.current[next]?.focus();
  };

  useLayoutEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const idx = options.findIndex((o) => o.value === value);
    const btn = el.children[idx + 1] as HTMLElement | undefined; // +1: el indicador
    if (btn) setIndicator({ left: btn.offsetLeft, width: btn.offsetWidth });
    // Narrow viewports scroll the strip sideways, so the active tab has to be
    // brought into view without moving the page itself (#664).
    const scroller = scrollerRef.current;
    if (btn && scroller && scroller.scrollWidth > scroller.clientWidth) {
      scroller.scrollLeft = Math.max(0, btn.offsetLeft - (scroller.clientWidth - btn.offsetWidth) / 2);
    }
  }, [value, options]);

  return (
    <div ref={scrollerRef} className="max-w-full overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
      <div
        ref={containerRef}
        role="tablist"
        aria-label={ariaLabel}
        onKeyDown={onKeyDown}
        className="relative inline-flex items-center gap-0.5 rounded-full bg-surface-2 p-0.5 border border-border"
      >
        <span
          aria-hidden="true"
          className="absolute top-0.5 bottom-0.5 rounded-full bg-surface shadow-card transition-all duration-200 ease-[var(--ease-soft)]"
          style={indicator ? { left: indicator.left, width: indicator.width } : { opacity: 0 }}
        />
        {options.map((o, i) => (
          <button
            key={o.value}
            type="button"
            role="tab"
            ref={(el) => { tabRefs.current[i] = el; }}
            aria-selected={o.value === value}
            tabIndex={o.value === value ? 0 : -1}
            title={o.title}
            onClick={() => onChange(o.value)}
            className={`relative z-10 rounded-full ring-focus font-medium whitespace-nowrap transition-colors duration-[var(--dur-fast)]
              ${size === "sm" ? "px-2.5 py-1 text-caption" : size === "lg" ? "px-5 py-2 text-body" : "px-3 py-1.5 text-small"}
              ${o.value === value ? "text-text" : "text-muted hover:text-text"}`}
          >
            {o.label}
          </button>
        ))}
      </div>
    </div>
  );
}
