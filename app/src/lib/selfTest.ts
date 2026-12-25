import type { TFunction } from "i18next";
import type { SelfTestCheck } from "../types";

/** The reason of a check in the panel language. A node on an older version
 *  sends no code, so its English text is shown as it comes. */
export function checkReason(t: TFunction, c: SelfTestCheck): string {
  const detail = c.detail ?? "";
  return c.reason ? t(`diagnostics.reason.${c.reason}`, { ...c.params, defaultValue: detail }) : detail;
}
