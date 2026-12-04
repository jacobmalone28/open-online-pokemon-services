OOPS uses the same Ed25519 challenge-response flow to register a new account and authenticate an existing account. The public key identifies the account; a valid signature proves control of its private key.

## Current implementation

|Property|Current behavior|
|---|---|
|Authentication mechanism|Ed25519 challenge-response|
|Key generation and private-key storage|Client-side; the private key is never sent to OOPS|
|Public-key encoding|Standard base64 of the raw 32-byte key|
|Challenge identifier|PostgreSQL-generated UUID|
|Challenge lifetime|5 minutes|
|Signature input|UTF-8 bytes of the returned UUID string|
|Signature encoding|Standard base64 of the 64-byte Ed25519 signature|
|Session token|32 random bytes, unpadded base64url|
|Session lifetime|1 hour|
|Stored session credential|SHA-256 hash of the UTF-8 token|

The app currently exposes an HTTP server. HTTPS/WSS termination and enforcement are not implemented in the app; production deployments must provide TLS at the server or at a trusted proxy.

## Authentication flow

### 1. Create a challenge

**Endpoint:** `POST /api/v1/auth/challenge`

Request:

```json
{
  "public_key": "base64-encoded-32-byte-Ed25519-public-key"
}
```

The handler requires a JSON object with no unknown fields, limits the body to 1 KiB, and rejects trailing JSON. It decodes the public key using standard base64 and requires exactly 32 bytes. PostgreSQL generates the challenge UUID and stores it with the raw public key and an expiry five minutes in the future.

Successful response (`200 OK`):

```json
{
  "challenge_id": "550e8400-e29b-41d4-a716-446655440000",
  "expires_at": 1796050300
}
```

`expires_at` is a Unix timestamp in seconds. Invalid requests receive `400`; persistence failures receive `500`.

### 2. Sign the challenge

The client signs the UTF-8 bytes of the exact UUID string returned as `challenge_id`, using Ed25519 and its private key. No JSON serialization or additional hashing is used. Encode the resulting 64-byte signature with standard base64.

### 3. Complete authentication

**Endpoint:** `POST /api/v1/auth/complete`

Request:

```json
{
  "challenge_id": "550e8400-e29b-41d4-a716-446655440000",
  "signature": "base64-encoded-64-byte-Ed25519-signature"
}
```

The handler validates the UUID and signature, applies the same 1 KiB body limit and strict JSON rules as the challenge handler, then performs authentication in a database transaction:

1. Delete the matching challenge only if it has not expired, returning its stored public key.
2. Verify the signature against the UUID string and stored public key.
3. Insert an account for the public key, or look up the existing account if the unique constraint already exists.
4. Check whether the account has a profile.
5. Generate a session token and store its SHA-256 hash with a one-hour expiry.
6. Commit before returning credentials.

An unknown or expired challenge and an invalid signature receive `401 Unauthorized`. Invalid request data receives `400 Bad Request`; database or other internal failures receive `500 Internal Server Error`. Completion responses set `Cache-Control: no-store` and `Pragma: no-cache`.

Challenge consumption, account creation/lookup, and session creation share one transaction. If signature verification or persistence fails, the transaction rolls back, so the challenge is not consumed and no account or session is partially created. A successful completion consumes the challenge, preventing its reuse.

Successful response (`200 OK`):

```json
{
  "account_id": "account-uuid",
  "access_token": "unpadded-base64url-session-token",
  "expires_at": 1796053600,
  "is_new_account": true,
  "has_profile": false
}
```

`is_new_account` is `true` when this request created the account and `false` when it authenticated an existing account. `has_profile` reports whether the account is ready to use the application. A missing profile must be created before opening an application WebSocket connection.

## Implemented API

| Method | Endpoint                 | Behavior                                                           |
| ------ | ------------------------ | ------------------------------------------------------------------ |
| POST   | `/api/v1/auth/challenge` | Create and persist a challenge for a public key                    |
| POST   | `/api/v1/auth/complete`  | Verify a challenge, find or create an account, and issue a session |
| GET    | `/api/v1/profile`         | Return the session account's profile, or `404` when absent        |
| POST   | `/api/v1/profile`         | Create the session account's profile                               |

Profile requests require `Authorization: Bearer <access_token>`. `POST /api/v1/profile` accepts a strict JSON object containing `username` and `icon`; successful creation returns `201 Created`, and an existing profile returns `409 Conflict`. The server derives the account from the session and never accepts an account identifier from the client. Profile responses and missing-profile responses are not cacheable.

Other methods on these paths are rejected. A session with a profile can be used with the WebSocket endpoint described in [[Connection and Communication]].

## PostgreSQL schema

Migrations create the following singularly named tables:

### `challenge`

|Column|Type|Behavior|
|---|---|---|
|`challenge_id`|UUID|Primary key, generated with `gen_random_uuid()`|
|`public_key`|BYTEA|Required raw 32-byte Ed25519 public key|
|`expires_at`|TIMESTAMPTZ|Required expiration time|
|`created_at`|TIMESTAMPTZ|Creation time, defaults to `CURRENT_TIMESTAMP`|

### `account`

|Column|Type|Behavior|
|---|---|---|
|`id`|UUID|Primary key, generated with `gen_random_uuid()`|
|`public_key`|BYTEA|Required raw 32-byte public key, unique across accounts|
|`created_at`|TIMESTAMPTZ|Creation time, defaults to `CURRENT_TIMESTAMP`|
|`updated_at`|TIMESTAMPTZ|Defaults to `CURRENT_TIMESTAMP`|

The unique constraint on `public_key` prevents duplicate accounts, including concurrent registrations.

### `profile`

|Column|Type|Behavior|
|---|---|---|
|`id`|UUID|Primary key, generated with `gen_random_uuid()`|
|`account_id`|UUID|Required unique foreign key to `account.id`|
|`username`|TEXT|Required, nonblank, at most 32 characters|
|`icon`|TEXT|Required, nonblank client-side icon identifier|
|`created_at`|TIMESTAMPTZ|Creation time, defaults to `CURRENT_TIMESTAMP`|

An account can have at most one profile. Authentication reports profile readiness but does not create a profile. Icon identifiers are not yet validated against a catalog; the client assets and allowed identifiers still need to be defined.

### `session`

|Column|Type|Behavior|
|---|---|---|
|`id`|UUID|Primary key, generated with `gen_random_uuid()`|
|`account_id`|UUID|Required foreign key to `account.id`|
|`token_hash`|BYTEA|Required unique 32-byte SHA-256 token hash|
|`expires_at`|TIMESTAMPTZ|Required session expiration time|
|`created_at`|TIMESTAMPTZ|Creation time, defaults to `CURRENT_TIMESTAMP`|
|`revoked_at`|TIMESTAMPTZ|Nullable revocation timestamp|

## Application and test notes

At startup, the app applies migrations from `migrations/`, connects to PostgreSQL, and serves the registered HTTP routes. The HTTP host and port are configured with `OOPS_HOST` and `OOPS_PORT` (default port `8080`).

The app also deletes expired challenge and session records at startup and periodically. Set `OOPS_CLEANUP_INTERVAL_MINUTES` to a positive whole number of minutes, such as `5` or `60`; it defaults to `5`. Revoked sessions are retained until their expiry. Cleanup failures are logged and retried on the next run; authentication checks expiry independently of cleanup. The cleanup worker stops before the database pool closes.

Run the relevant Go tests with:

```sh
go test -race ./internal/cleanup ./internal/handler ./internal/app ./internal/db
```

PostgreSQL integration tests use `TEST_DATABASE_URL` and create isolated schemas; the connecting role must be allowed to create schemas. Those tests are skipped when `TEST_DATABASE_URL` is unset.
