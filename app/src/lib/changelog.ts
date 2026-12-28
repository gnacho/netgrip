// Release notes reach the panel as the GitHub release body, which is
// Markdown. The update dialog used to print them line by line with only the
// `#` and `-` markers stripped, so bold text, inline code, links and image
// lines showed their markers instead of formatted text (#1883). This is the
// small subset of Markdown those notes use.

export type ChangelogInline =
  | { kind: "text"; text: string }
  | { kind: "bold"; parts: ChangelogInline[] }
  | { kind: "code"; text: string }
  | { kind: "link"; parts: ChangelogInline[]; href: string }
  | { kind: "image"; alt: string; href: string };

export type ChangelogBlock =
  | { kind: "heading"; level: number; parts: ChangelogInline[] }
  | { kind: "item"; parts: ChangelogInline[] }
  | { kind: "paragraph"; parts: ChangelogInline[] };

const TRAILER = /^(co-authored-by|signed-off-by|reviewed-by):/i;

// Image, link, bold and inline code, in that order: an image is a link with a
// leading `!` and has to win over the link branch.
const INLINE = /!\[([^\]]*)\]\(([^)\s]+)\)|\[([^\]]+)\]\(([^)\s]+)\)|\*\*(.+?)\*\*|`([^`]+)`/g;

/** Splits one line of Markdown into text, bold, code and link pieces. */
export function parseInline(line: string): ChangelogInline[] {
  const out: ChangelogInline[] = [];
  let last = 0;
  for (const m of line.matchAll(INLINE)) {
    const at = m.index ?? 0;
    if (at > last) out.push({ kind: "text", text: line.slice(last, at) });
    if (m[1] !== undefined) out.push({ kind: "image", alt: m[1], href: m[2] });
    else if (m[3] !== undefined) out.push({ kind: "link", parts: parseInline(m[3]), href: m[4] });
    else if (m[5] !== undefined) out.push({ kind: "bold", parts: parseInline(m[5]) });
    else if (m[6] !== undefined) out.push({ kind: "code", text: m[6] });
    last = at + m[0].length;
  }
  if (last < line.length) out.push({ kind: "text", text: line.slice(last) });
  return out;
}

/**
 * Turns the release body into the blocks the dialog draws: headings, bullet
 * items and paragraphs. Trailer lines the notes never show are dropped, as
 * they were before, and an image line stays as its own paragraph so the
 * dialog can turn it into a link.
 */
export function parseChangelog(notes: string): ChangelogBlock[] {
  const blocks: ChangelogBlock[] = [];
  for (const raw of String(notes ?? "").replace(/\r\n?/g, "\n").split("\n")) {
    const line = raw.trim();
    if (!line || TRAILER.test(line)) continue;
    const heading = /^(#{1,6})\s+(.*?)\s*#*$/.exec(line);
    if (heading) {
      blocks.push({ kind: "heading", level: heading[1].length, parts: parseInline(heading[2]) });
      continue;
    }
    const item = /^[-*]\s+(.*)$/.exec(line);
    if (item) {
      blocks.push({ kind: "item", parts: parseInline(item[1]) });
      continue;
    }
    blocks.push({ kind: "paragraph", parts: parseInline(line) });
  }
  return blocks;
}
