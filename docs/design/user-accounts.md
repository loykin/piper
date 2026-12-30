# User accounts

> Status: Implemented. The tree holds the lasting rules:
> [projects-auth](../architecture/components.md#projects-auth),
> [routing](../playbooks/frontend/routing.md) and the README's "Accounts". This doc
> keeps only why.

## Problem

An admin made every account and its password, and nobody could change one: not the user,
not the admin. The only admin could delete their own account, after which the first-run
setup was open to whoever reached the server first. Passwords could be guessed without
a limit, and an account could not be turned off or made an admin.

## Non-goals

- Single sign-on. It stays an embedding hook (`controlplane.AuthConfig`); an account it
  makes later can wait for approval the same way.
- E-mail: no invitations, no reset links. Piper sends no mail to users.
- Sign-up without approval: who may run pipelines runs commands on the server.

## Key choices and why

- **Sign-up is on by default.** The person chooses the password, so no admin ever knows
  it, and the admin only decides. A waiting account can do nothing, sign-ups are slowed
  and at most 100 wait. A server on the internet can turn it off.
- **`pending` is not `disabled`.** An admin who turns an account off and one who has
  not looked at a request yet need different lists and messages.
- **A temporary password opens nothing but its own change.** The check is in the one place
  that authenticates users, not in each route.
- **The last admin is checked under a lock in the provider.** One process owns the
  control plane, so a lock does what a conditional write would, for both databases.
- **Waiting, not locking.** A lock after N wrong passwords lets anybody shut the admin out.
- **The limiter is in memory** and counts the connection's address. A forwarded header is the
  caller's to write.

## Interactions with existing features

- Existing accounts: both new columns are false, so nobody has to do anything.
- Scripts that make a user through `POST /api/system/users` and sign in as them have to
  change the password first (`POST /api/auth/password`).
- Agent tokens: stop with a disabled account, stay through a password change.
- Members: a waiting account is not offered as one.
- Remote Members have no accounts; `server.disable_sign_up` is a control-plane key.
- Embedding: `security.UserManager`, `auth.LoginProvider` and
  `controlplane.LoginRouteProvider` have new methods.

## Alternatives

- Only admin-made accounts: then the admin passes every password on.
- Requests in a table of their own: a second place for usernames that must be unique.
