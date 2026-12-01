# 007 - Per-device tokens with a viewer role

## Status

accepted (amends ADR-002)

## Context

ADR-002 said "one admin, one session, no roles": the panel was the only
client and it held the router's password. A phone app changes that. The app
stored a session cookie per device, so every paired phone was the owner, a
lost phone forced a password change for the whole house, and there was no way
to give somebody a look-only view of the network.

The need is not multi-user administration. It is delegation: a device or a
person that may diagnose and watch, without being able to change anything.

## Decision

- `internal/auth/tokens.go` keeps a registry of named tokens in
  `/etc/netgrip.tokens` (0600). Only the sha256 of each token is stored. A
  token has a role and a creation date.
- Roles are `owner` and `viewer`. The router password still maps to owner, and
  the panel session cookie is unchanged.
- Requests authenticate with the session cookie or `Authorization: Bearer
  <token>`. The role is resolved in one place, `Server.authenticate`.
- `requireAuth` refuses every non-GET request made with a viewer token. The
  check lives in the middleware so routes added later inherit it; the
  alternative, a guard in each write handler, fails open the first time
  somebody forgets one.
- Tokens are not derived from the password: changing the password does not
  revoke them, and the password does not revoke the panel session of a token
  holder either. Deleting a token is immediate and revokes only that device.
- Issuing happens through `netgrip token add`, `netgrip pair` and the
  owner-only `POST /api/tokens` / `POST /api/pair`. The plaintext is returned
  once, never stored, and never logged.
- `/api/whoami` reports the role the router resolved, so a client can show
  the truth rather than assume it. The web panel keeps using `/api/me` (204)
  as its session check.

## Alternatives considered

- **A separate read-only password:** one more secret to share, and it cannot
  be revoked per device.
- **Signed tokens carrying the role (extend the session format):** works for
  short sessions, but revocation of one device would need a registry anyway,
  so the registry is the simpler half.
- **Per-route guards:** more code, and the failure mode is a forgotten guard.

## Consequences

- A viewer token is read-only by method, not by intent: a future GET with side
  effects would be allowed. Read routes must stay free of side effects, and a
  write needs POST/PUT/DELETE, which is the convention the whole API follows.
- The MCP endpoint keeps its own token (ADR-002) and does not accept device
  tokens: it is a different surface with different tools.
- The registry is a file, not UCI: tokens are not meant to be committed with
  configuration backups.
