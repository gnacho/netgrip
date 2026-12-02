# 006 - Apply with automatic undo for connectivity-risky changes

## Status

accepted

## Context

Some settings, when written and reloaded, can cut the client off before it has
a chance to see the result: the LAN address, the wireless config, a guest
network, the mode of the device (which moves the WAN in or out of br-lan) or
the firewall rules that carry remote access. The panel applies them immediately and then waits for the client to
confirm it is still connected. If the confirmation does not arrive, the router
puts the previous configuration back.

Two things can go wrong in that window, and both did in servers that only
store "the last snapshot":

- A stale timer fires after a newer change was armed and restores the older
  snapshot on top of it.
- The same closure runs twice, once from an explicit revert and once from the
  timer, so the snapshot is restored over a state that had already moved on.

## Decision

`internal/server/confirm.go` keeps exactly one pending window:

- `armConfirm` replaces any in-flight window. The replaced change stays
  applied: arming a second risky change means the client is demonstrably
  connected, so the first one worked. This is single-flight, not a queue.
- Every window has a random id. The timer captures it and `expireConfirm`
  returns without reverting unless the id still matches the pending window.
- `keepConfirm` and `revertConfirm` clear the pending window under the same
  mutex as the timer, so the closure runs at most once.
- The timeout is 120 s, strictly longer than the UI countdown, so a last-second
  "Keep" reaches the server before the timer fires.
- Mode changes use it too, in both the synchronous and the asynchronous path
  (#819): the healthcheck inside SetMode catches a network that does not come
  back, but not "it came back on an address you cannot reach". A mode change
  that leaves nobody able to confirm reverts by itself.
- Remote access uses it for the same reason: turning it on rewrites firewall
  rules that may close the path the operator is using.
- The revert closure restores a snapshot taken before the change
  (`captureRiskySnapshots`), never a recomputation of what the configuration
  "should" be.

## Consequences

- A client that arms change B while A is pending silently keeps A. That is
  intentional: blocking B would lock the UI exactly when the user is trying to
  recover from a mistake.
- A timer that fires late (busy router) cannot touch a newer window.
- The panel forgets the window on restart. A change applied right before a
  restart is kept, not reverted: the alternative would revive a 120 s timer
  across a reboot with no way to know whether the client had confirmed.

## What pins this

`internal/server/confirm_test.go`: auto-revert after the timeout, keep,
explicit revert, unknown id, single-flight, a stale timer not touching a newer
window, and the closure running at most once when revert and expiry race.
