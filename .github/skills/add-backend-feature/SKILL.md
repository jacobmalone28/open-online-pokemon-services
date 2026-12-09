---
name: add-backend-feature
description: Add new backend functionality to open-online-pokemon-services. Use when adding a REST endpoint (simple request/response), a WebSocket message or server push (live functionality), a migration, or a new feature package under internal/.
---

# Adding backend functionality

Go, stdlib `net/http` `ServeMux`, `pgx/v5` (no ORM), `coder/websocket`, `log/slog`. Module: `github.com/jacobmalone28/open-online-pokemon-services`.

## Choose the transport

- **REST** (`/api/v1/...`): one-shot request/response — CRUD, lookups, state-changing actions (profile, friends, auth).
- **WebSocket** (`GET /api/v1/ws`, single endpoint): live, server-initiated, or presence-driven behaviour (notifications, presence, future matchmaking/battles).
- **Both** is common: mutate via REST, then push the resulting event over WebSocket (friends: `notifyEvent` after the REST change). Prefer this over mutating through WebSocket messages unless the interaction is inherently real-time.

## Layout

One package per feature, grouped by the five categories in `docs/design/Open Online Pokemon Services (OOPS).md`. Shared infrastructure lives in `internal/platform` and contains no game logic.

```
cmd/oops/                     entrypoint
internal/app/                 wiring only; features.go lists every feature's Register
internal/platform/            Services (what a feature receives when it registers)
  config/ db/ cleanup/        configuration, pool + WithTransaction + migrations, expired-record worker
  httpx/                      DecodeJSON, WriteJSON, NoStore, Unauthorized, InternalError, ParseAccountID, PathAccountID
  realtime/                   WebSocket Hub: connections, message-type registry, Send, presence listeners
  realtime/realtimetest/      WebSocket client helpers for tests
  testdb/                     isolated-schema test database
internal/identity/auth/       challenge, complete, sessions; auth.Authenticate
internal/identity/profile/    profiles; profile.Require
internal/identity/identitytest/  accounts and sessions for other features' tests
internal/social/friend/       friends, friend requests, presence events
migrations/                   one global golang-migrate sequence, applied at startup; only .up.sql files
```

Where new features go:

| Category | Package | Features |
|---|---|---|
| Identity & Social | `internal/identity/<feature>`, `internal/social/<feature>` | parties, invitations, chat |
| Gameplay | `internal/gameplay/<feature>` | `battle`, `matchmaking`, `raid` |
| Economy & Collection | `internal/economy/<feature>` | `storage`, `trade`, `gts` |
| Competitive | `internal/competitive/<feature>` | `ranking`, `tournament`, `season` |
| Live Operations | `internal/liveops/<feature>` | `event`, `gift`, `announcement` |

Dependency rules:

- `platform/*` never imports a feature package.
- A feature may import `platform/*` and features it builds on (`friend` → `profile` → `auth`). Never import in the other direction or in a cycle; when a lower layer needs a higher one, inject a function (`realtime.SessionValidator`, `realtime.PresenceListener`).
- Only `internal/app` knows the full list of features.

Also update relevant documentation in `docs/design/` when behaviour or protocol changes, and add requests for new endpoints to the Bruno collection in `tools/OOPS Requests/`.

## API specifications

API changes are not complete until the affected machine-readable specifications are updated alongside the implementation:

- **REST or WebSocket HTTP handshake**: update `docs/openapi.yaml` with the affected routes, operations, authentication, parameters, request and response schemas, status codes, and tags as applicable.
- **WebSocket messages or server pushes**: update `docs/asyncapi.yaml` with the affected message types, payload schemas, operations, direction from the backend's perspective, and relevant protocol behaviour. Group operations under appropriate tags.
- If a feature changes both HTTP and WebSocket behaviour (such as a REST action that sends a live event), update **both** specifications. Keep them aligned with actual implementation and related protocol documentation, rather than documenting planned functionality as implemented.

## Adding a feature package

1. Create `internal/<category>/<feature>/` with a package comment saying what it owns.
2. Export one registration function. Everything else stays unexported unless another feature needs it.
   ```go
   func Register(s *platform.Services) {
       s.Routes.Handle("POST /api/v1/foo/{account_id}", fooHandler(s.DB, s.Realtime))
       s.Realtime.Handle("foo_action", fooAction(s.DB, s.Realtime)) // client → server message
       s.Realtime.OnPresence(fooPresence(s.Realtime))               // optional
       s.Cleanup = append(s.Cleanup, cleanup.Job{Name: "foo", Query: "DELETE FROM foo WHERE expires_at <= clock_timestamp()"})
   }
   ```
3. Add `foo.Register` to `features` in `internal/app/features.go`.
4. Split a package by concern once a file grows (`friend.go`, `request.go`, `events.go`), not by layer.

## REST endpoint recipe

1. **Constructor** returns `http.Handler`: `func fooHandler(pool *pgxpool.Pool[, hub *realtime.Hub]) http.Handler { return http.HandlerFunc(...) }`. Take `hub` only to push events or read presence (`hub.IsOnline`).
2. **Register** in the feature's `Register` with method+path patterns: `s.Routes.Handle("POST /api/v1/foo/{account_id}", fooHandler(s.DB))`. One handler may serve several patterns and branch on `r.Method` / `r.PathValue(...)`; the mux returns 404/405 for unregistered combos.
3. **Headers**: authenticated/personal endpoints call `httpx.NoStore(w)` first.
4. **Auth** (everything except `/auth/*`): `accountID, ok := profile.Require(w, r, pool)` for features that need a profile (401 / 500 / 403 "profile required"), or `auth.Authenticate(w, r, pool)` when a profile is not required. Both write the error response; return when `ok` is false. Don't re-implement token parsing.
5. **Decode body** strictly, then validate:
   ```go
   if err := httpx.DecodeJSON(w, r, &req); err != nil { http.Error(w, "invalid request body", 400); return }
   ```
   `DecodeJSON` caps the body at 1 KiB and rejects unknown fields and trailing data. Then validate fields explicitly (trim, `utf8.RuneCountInString` length) with a descriptive 400 message.
6. **IDs**: `httpx.ParseAccountID` / `httpx.PathAccountID` (400 "invalid account_id"). Use `pgtype.UUID`; compare with `==`; render with `.String()`.
7. **Database**:
   - Raw parameterised SQL (`$1`), always `r.Context()`; never concatenate input.
   - Multi-statement or check-then-write logic goes in `db.WithTransaction`; lock rows in deterministic order (`ORDER BY id FOR UPDATE`, see `lockSocialAccounts`).
   - Business failures are package-level sentinel errors (`errFriendConflict`, ...) returned from the transaction and mapped with `switch { case errors.Is(...) }` to 404/409/etc.
   - Map constraint violations via `pgconn.PgError` code (`23505` unique → 409).
   - Enforce caps in code (`socialConnectionLimit`).
8. **Errors**: client errors → `http.Error(w, "specific message", status)`. Server errors → `slog.ErrorContext(ctx, "verb noun", "error", err)` then `httpx.InternalError(w)`; never leak internals. Use `Debug` for client-caused noise.
9. **Responses**: `httpx.WriteJSON(w, r, status, value)`; `204 No Content` for actions with no body. JSON fields are `snake_case`; use dedicated `xxxResponse` structs and `make([]T, 0)` so empty lists encode as `[]`. 201 create, 200 ok, 409 conflict.
10. **Idempotency**: deletes return 204 even when nothing matched; only notify when `RowsAffected() > 0`.

## WebSocket recipe

The endpoint lives in `internal/platform/realtime`; features never edit it to add behaviour. Protocol: first message `{"type":"authenticate","token":...}` within 10s → `{"type":"authenticated"}`; then JSON text messages with a `type`. Limits: 4 KiB read limit, text frames only (binary closes with 1003), 120s idle timeout, 5s IO timeout; `ping`/`pong` heartbeat skips the DB.

**Client → server message**: register a handler in the feature's `Register`:
```go
s.Realtime.Handle("foo_action", func(ctx context.Context, accountID pgtype.UUID, data []byte) any {
    // data is the whole message; decode it into the feature's own struct.
    return realtime.Message{Type: "foo_done"} // written to the sender; return nil to send nothing
})
```
The session has already been revalidated when the handler runs. Return `realtime.ErrorMessage("snake_case_code")` for bad input; app-level errors never close the connection. `Handle` panics on duplicate or reserved (`authenticate`, `ping`) types. Close over the pool and hub the handler needs, and keep DB access behind injectable function values (like `friendLookup`) so tests can stub it.

**Server → client push**: `hub.Send(ctx, accountID, message)` fans out to every connection of the account and joins write errors; sending to an offline account is not an error. `message` is any JSON-encodable value with a `type` field: use `realtime.Message{Type, AccountID, Error}` for simple events and a feature-owned struct for richer payloads. Notify **after** the DB change commits; log failures instead of returning them to the REST caller (see `notifyEvent` in `friend/events.go`).

**Presence**: `hub.IsOnline(accountID)` reads it; `hub.OnPresence(listener)` is called when an account's first connection authenticates and when its last one closes (see `presenceNotifier`).

**Rules** (for changes inside `realtime`):
- All writes go through `connection.write` (serialised by `writeMu`, with timeout). Never call `conn.Write` directly.
- Shared state (`sessions`, `accounts`, `handlers`, `listeners`) is guarded by `h.mu`; copy what you need and release the lock before I/O.
- Every non-heartbeat message re-validates the session in the DB and checks expiry; preserve that order when changing the read loop.
- Goroutines must be tracked by `h.active` and stop on `h.ctx` so `Shutdown()` can wait; use `context.WithoutCancel` plus a timeout for work that must outlive a closing connection.
- Presence registry is in-process only; multi-instance would need a shared channel.
- Close with `closeWebSocket(conn, status, reason)`: `StatusPolicyViolation` (auth/session/profile), `StatusInternalError`, `StatusUnsupportedData`.

Event types and error codes are snake_case (`friend_request`, `friend_online`, `invalid_message`).

## Database changes

- New `migrations/00000N_<name>.up.sql` with the next number. **Singular table names** (`friend`, `profile`, `session`).
- UUID PKs/FKs to `account (id) ON DELETE CASCADE`, `created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP`, `CHECK` constraints for invariants, indexes on reverse-lookup columns (`<table>_<column>_idx`).
- Never edit an applied migration; add a new one.

## Testing

Run `go vet ./...` and `go test ./...`. DB integration tests need `TEST_DATABASE_URL` (otherwise skipped); `testdb.New(t)` creates an isolated schema and applies all `migrations/*.up.sql`.

- Handler tests: build the feature's routes with its own `Register` (see `socialTestHandler` in `friend_test.go`) and drive them with `httptest`. `identitytest.CreateAccount(t, pool, keyByte, username)` makes account+profile+session; `identitytest.SignIn(t, pool, key)` runs the real sign-in flow for an account without a profile. Send `Authorization: Bearer <token>`.
- Cover: missing/invalid bearer (401), no profile (403), bad body/unknown fields/IDs (400), conflict/not-found paths, happy path, and any WebSocket notification fired.
- WebSocket tests: `realtime.New(stubValidator)` with a stub `realtime.SessionValidator`, then `realtimetest.Dial`, `Send`, `Read`, `ExpectClose`. Test malformed/unknown messages and that the connection survives them.
- New routes: extend `internal/app/features_test.go` (uses `newServices(nil).Routes`).

## Finish checklist

- [ ] Routes, message types and cleanup jobs registered in the feature's `Register`; `Register` listed in `internal/app/features.go`
- [ ] Auth + profile requirements applied; no-store headers set
- [ ] Strict body decoding, validation, parameterised SQL, transaction where needed
- [ ] Errors logged with `slog`, not leaked to clients
- [ ] WebSocket pushes via `hub.Send` after commit
- [ ] Migration added if schema changed (singular table name)
- [ ] Tests added; `gofmt`, `go vet ./...`, `go test ./...` pass
- [ ] `openapi.yaml` updated for affected HTTP API or handshake changes
- [ ] `asyncapi.yaml` updated for affected WebSocket messages, events, or protocol changes; both specs updated when applicable
- [ ] Updated API specifications validated with available tooling
- [ ] Docs in `docs/design/` and Bruno collection updated
