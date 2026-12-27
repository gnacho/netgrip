import type { MACACLPort } from "../types";

export type MacAclMode = MACACLPort["mode"];

export interface MacAclDraft {
  mode?: MacAclMode;
  /** What the text box holds. Undefined: nobody has touched it. */
  text?: string;
}

/** What is sent for a port: the draft, and the saved list for whatever was not
 *  edited. Changing only the mode used to send an empty list (#1687). */
export function macAclPayload(saved: MACACLPort, draft: MacAclDraft): { mode: MacAclMode; macs: string[] } {
  const macs = draft.text === undefined
    ? saved.macs
    : draft.text.split("\n").map((m) => m.trim()).filter(Boolean);
  const mode = draft.mode ?? saved.mode;
  return { mode, macs: mode === "off" ? [] : macs };
}
