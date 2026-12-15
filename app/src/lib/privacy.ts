/**
 * Privacy mode (#1278): one switch that blurs addresses and names so the
 * panel can be screenshotted for an issue, a release note or the landing
 * without showing somebody's network.
 *
 * It blurs for display only. The values stay in the DOM and in the API,
 * because this is about screenshots, not about hiding data from whoever is
 * signed in: anyone who can read the panel can read the addresses. Calling
 * it anything stronger would be a security claim this is not.
 *
 * The state lives in a data attribute on the document root, the same way
 * density does, so the blur is a CSS rule and never waits for a component
 * to re-render.
 */
export const PRIVACY_KEY = "netgrip:privacy";

/** The class to put on anything that identifies a network or its people. */
export const PII = "pii";

export type PrivacyState = "on" | "off";

/** normalizeStored turns whatever is in storage into a state. */
export function normalizeStored(raw: string | null): PrivacyState {
  return raw === "on" ? "on" : "off";
}

/**
 * attributeFor is what goes on <html>. Off is the absence of the
 * attribute rather than "off", so a stylesheet only has to match its
 * presence and nothing has to be reset when it is turned back off.
 */
export function attributeFor(state: PrivacyState): string | undefined {
  return state === "on" ? "on" : undefined;
}
