*[Leia em português](010-dashboard-auth.pt-BR.md)*

# 010: Dashboard authentication, done in Go with no dependencies

**Date:** 2026-12-04 · Phase 11: login, session and audit; roles and shared lockout in the update at the end. No teams.

## Decision

- **Users in Postgres** (`users`, `sessions`, migration 0011). Password with **PBKDF2-SHA256, 600 thousand iterations** (`crypto/pbkdf2`, standard library), about 55 ms per attempt. The format `pbkdf2-sha256$<iterations>$<salt>$<hash>` allows raising the cost later without invalidating old passwords.
- **Opaque session in a cookie**, not JWT: `runner_session`, with `HttpOnly`, `SameSite=Strict` and `Secure` behind HTTPS. The database stores only the SHA-256 of the token, as it already does with API keys. The session expires after 7 days without use and at most 30 days after login. To avoid writing on every 1 s poll, renewal goes to the database at most once per minute.
- **CSRF:** `http.CrossOriginProtection` (Go 1.25+) on all of `/api`, on top of `SameSite=Strict`.
- **Brute force:** after 10 wrong passwords for an email in 15 minutes, that email is locked until the window passes, even with the right password. An unknown email takes the same time as a wrong password, so the response does not reveal who has an account.
- **Accounts created from the terminal:** `runner user add|password|remove|list`. There is no sign-up or "forgot password" in the dashboard: whoever has access to the server administers. Changing the password ends all of the user's sessions.
- **Audit in the log:** login, failed login, "retry", cancel and limit change are logged with the email of who did it.
- `/v1` does not change: apps keep using the project's API key.

## Why not Better Auth (or another library)

Better Auth is TypeScript and runs inside a Node or Bun server. Using it would require a second process next to the Go binary, just for login, and the runner would stop being a single binary. What the dashboard needs (email, password and session) fits in a little over 400 lines of Go, tests aside, with no new dependency. Features like OAuth, 2FA and invites are not missed in an internal tool administered from the terminal.

## Consequences

- ~~**The attempt lockout lives in memory**~~ (solved in the update below), so each instance counts its own. With 3 instances, that is up to 30 attempts every 15 minutes. At 55 ms per attempt, it is still too slow to guess a password of 12 characters or more.
- **Anyone who knows an email can lock it.** The effect is 15 minutes unable to sign in, with nothing leaked. For an internal tool, this cost is acceptable.
- ~~**Every user can do everything** in the dashboard.~~ (solved in the update below) Roles (read only × operator) are left for when there is more than one team.
- **`lab.html` also requires a session:** sign in through the dashboard first and open `/lab.html` afterwards.
- **In tests** PBKDF2 uses 1,000 iterations (`testing.Testing()`). With `-race`, each hash would take more than a second.

## Update: roles and shared lockout (migration 0014)

The two consequences marked above as provisional were solved:

- **Roles:** `viewer` sees everything and changes nothing; `operator` can also retry, cancel and change limits. It lives on the user itself (`runner user add ... --role viewer`, `runner user role <email> viewer|operator`), and existing users became `operator`. The rule lives in a single place, `requireSession`: any method other than `GET` on `/api` requires an operator (`403 forbidden`). The dashboard hides the buttons from viewers, but the API is what decides. A role change takes effect on the next request, because the session does not keep its own role. Teams (user per project) remain out: with a single owner, they are not missed.
- **Lockout in Postgres** (`login_attempts`): it now counts *attempts reserved before* checking the password, in a single `INSERT ... ON CONFLICT ... RETURNING`. Counting the failure afterwards let parallel requests all pass the "fewer than 10?" check before any of them was counted: with 40 wrong passwords at the same time, the naive way checked all 40 and the current one checks exactly 10 (`TestAttemptsCannotBeRaced`). With several instances, the limit is still 10 per email, not 10 per instance (`TestLoginLimit` alternates between two servers). A successful login resets the count. Expired windows are deleted when a new window starts.
