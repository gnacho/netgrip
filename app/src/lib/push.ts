// Browser side of web push. Needs HTTPS with a certificate the device trusts;
// iOS additionally only offers it to an app added to the Home Screen.
import { api } from "../api";

export const pushSupported = () =>
  window.isSecureContext && "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;

async function currentSubscription() {
  const registration = await navigator.serviceWorker.getRegistration();
  return (await registration?.pushManager.getSubscription()) ?? null;
}

/** Whether this device is subscribed. Re-sends it, in case the router forgot. */
export async function pushStatus() {
  const sub = await currentSubscription();
  if (!sub || Notification.permission !== "granted") return false;
  await api.pushSubscribe(sub.toJSON());
  return true;
}

const fromBase64Url = (s: string) =>
  Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));

/** Call from a tap. Returns false when the permission is refused. */
export async function enablePush() {
  // First, while the tap still counts as a user gesture for iOS.
  if ((await Notification.requestPermission()) !== "granted") return false;
  await navigator.serviceWorker.register("/sw.js");
  const registration = await navigator.serviceWorker.ready;
  const { publicKey } = await api.pushKey();
  // A subscription made with an older router key cannot be reused.
  await (await registration.pushManager.getSubscription())?.unsubscribe();
  const sub = await registration.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: fromBase64Url(publicKey),
  });
  await api.pushSubscribe(sub.toJSON());
  return true;
}

export async function disablePush() {
  const sub = await currentSubscription();
  if (!sub) return;
  await api.pushUnsubscribe(sub.endpoint);
  await sub.unsubscribe();
}
