/**
 * Characters the router refuses in the portal title and message: the UCI
 * writer rejects line breaks, semicolons and backticks (reBadChars in
 * internal/executor). The card checks them before sending so a save fails in
 * the field instead of coming back as an English error (#1679).
 */
const BAD = /[;\n\r`]/;

export function portalTextBad(text: string): boolean {
  return BAD.test(text);
}
