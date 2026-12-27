// Service worker: web push only. No fetch handler and no cache on purpose, so
// an updated router never serves a stale panel.
self.addEventListener("push", (event) => {
  let data = {};
  try {
    data = event.data.json();
  } catch {
    // iOS revokes a subscription whose push shows nothing: show the default.
  }
  event.waitUntil(
    self.registration.showNotification(data.title || "NetGrip", {
      body: data.body || "",
      icon: "/icon-192.png",
    }),
  );
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  event.waitUntil(
    self.clients.matchAll({ type: "window" }).then((open) =>
      open.length ? open[0].focus() : self.clients.openWindow("/"),
    ),
  );
});
