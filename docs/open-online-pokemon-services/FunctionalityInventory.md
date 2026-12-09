# Functionality inventory

This inventory describes the backend implemented in this repository. Proposed
features are listed separately; design documents are not evidence that a
feature is available. The source of truth is the registered routes and
features in [features.go](../../internal/app/features.go).

## At a glance

| Area | Status | Functionality |
|---|---|---|
| Identity | Implemented | Ed25519 challenge-response, account creation and sessions |
| Profiles | Implemented | Create and retrieve trainer profiles |
| Social | Implemented | Friend requests, friendships and online presence |
| Real-time communication | Implemented | Authenticated WebSocket, heartbeats and social notifications |
| Battles, trading and other game services | Planned | Described in project notes; no registered implementation |

## Identity and authentication

The client generates an Ed25519 key pair and keeps the private key locally. A
public key identifies an account; the same flow creates an account or signs in
to an existing one.

1. `POST /api/v1/auth/challenge` accepts a standard-base64-encoded 32-byte
   public key and returns a challenge UUID and Unix expiry timestamp. The
   challenge lasts five minutes.
2. The client signs the UTF-8 bytes of the returned UUID string and sends the
   standard-base64-encoded 64-byte signature and UUID to
   `POST /api/v1/auth/complete`.
3. On success, the server consumes the challenge, finds or creates the
   account, and returns `account_id`, `access_token`, `expires_at`,
   `is_new_account` and `has_profile`. These operations are transactional;
   failed verification or persistence does not consume the challenge.

Sessions last one hour. Tokens are 32 random bytes encoded as unpadded
base64url; only their SHA-256 hashes are stored. Authenticated HTTP endpoints
require `Authorization: Bearer <access_token>`. Session validation rejects
expired or revoked sessions. There is no registered session refresh, logout or
revocation endpoint.

Details: [authentication flow](Unified%20Authentication%20Flow.md) and
[authentication implementation](../../internal/identity/auth/auth.go).

## Profiles

An authenticated account can create one profile using `POST /api/v1/profile`
with `username` and `icon`. The username must contain a non-whitespace
character and have at most 32 Unicode characters; the icon must contain a
non-whitespace character. Icon identifiers are not checked against a catalog.
Existing profiles cannot be created again, and no update or delete endpoint
is registered.

`GET /api/v1/profile` retrieves the caller's profile;
`GET /api/v1/profile/{account_id}` retrieves another account's profile. Both
require a valid session, but not an existing caller profile. A profile
contains `id`, `account_id`, `username`, `icon` and `created_at`. A missing
profile returns `404`.

Source: [profile.go](../../internal/identity/profile/profile.go).

## Friends and requests

All social HTTP operations require both a valid session and a caller profile.
Friends are identified by account UUID. A friendship is stored in both
directions; profiles are required for both accounts.

| Method and route | Functionality |
|---|---|
| `GET /api/v1/friends` | List friends with account ID, username, icon and current online status, ordered by username |
| `DELETE /api/v1/friends/{account_id}` | Remove both sides of a friendship; succeeds even if no friendship exists |
| `GET /api/v1/friends/requests` | List incoming and outgoing pending requests, including profile details and creation time |
| `POST /api/v1/friends/requests` | Send a request using `account_id`; a reciprocal pending request instead creates a friendship |
| `POST /api/v1/friends/requests/{account_id}/accept` | Accept an incoming request and create both friendship records |
| `DELETE /api/v1/friends/requests/{account_id}` | Decline or cancel a request; succeeds even if no request exists |

Self-requests and self-removal are invalid. Duplicate outgoing requests and
requests to existing friends conflict. Each account is limited to 200 friends
and separately to 200 pending requests, counting incoming and outgoing
requests together. Friendship creation is transactional. Social changes can
send real-time notifications as described below.

Details: [social design](Social.md), [friend implementation](../../internal/social/friend/friend.go)
and [request implementation](../../internal/social/friend/request.go).

## Real-time communication and presence

`GET /api/v1/ws` upgrades to a WebSocket. The first text JSON message must be
`{"type":"authenticate","token":"<access_token>"}` within 10 seconds. The
session must be valid and the account must have a profile. Success returns
`{"type":"authenticated"}`.

- A text `{"type":"ping"}` receives `{"type":"pong"}`. Heartbeats do not
  revalidate the session in the database; non-heartbeat application messages
  do. Connections expire with their session or after 120 seconds without an
  application message, checked by a five-second sweep.
- Text messages are limited to 4 KiB. Invalid and unsupported messages return
  `invalid_message` and `unsupported_message_type` errors respectively;
  binary application messages are rejected.
- Server pushes use `type` and `account_id`: `friend_request`,
  `friend_added`, `friend_removed`, `friend_online` and `friend_offline`.
  A request deletion does not itself produce a notification.
- An account is online when it has at least one authenticated connection.
  Friends are notified on the first connection and final disconnection.
  Notifications go to currently connected sessions and are not queued for
  offline accounts. Fetch the friend list after connecting for initial state.
- Presence and connections are held in memory in one server process; they are
  not synchronized across instances.

Details, including close behavior and browser origin restrictions:
[connection and communication](Connection%20and%20Communication.md).

## HTTP behavior

Request bodies handled by the JSON decoder are limited to 1 KiB and reject
unknown fields and trailing JSON. Successful data responses are JSON; errors
are plain text. Depending on the operation, malformed input returns `400`,
missing or invalid sessions `401`, missing caller profiles `403`, missing
resources `404`, conflicting state or limits `409`, and internal failures
`500`. Personal responses use `Cache-Control: no-store` and `Pragma: no-cache`.
These status codes are not necessarily applicable to every route.

Source: [httpx.go](../../internal/platform/httpx/httpx.go).

## Persistence and operations

- PostgreSQL stores challenges, accounts, sessions, profiles, friendships and
  pending friend requests. Pending migrations run at startup before the
  server connects and starts serving requests.
- A cleanup worker deletes expired challenges and sessions at startup and
  periodically; failures are logged and retried on the next run. Revoked
  sessions remain until expiry.
- The service loads environment variables, optionally from `.env`. HTTP
  defaults to port `8080`; cleanup defaults to five minutes. Database
  connection, HTTP host/port, cleanup interval and debug logging are
  configurable. See [config.go](../../internal/platform/config/config.go).
- Shutdown stops the server and cleanup worker, closes WebSocket connections
  and releases the database pool. The application does not terminate TLS;
  production deployments need a trusted HTTPS/WSS terminator.
- A [Dockerfile](../../Dockerfile) and [Compose configuration](../../compose.yaml)
  provide a service and PostgreSQL deployment.

## Proposed or not implemented

The project vision mentions parties, invitations, chat, authoritative
battles, team validation, matchmaking, raids, cooperative sessions, Pokémon
ownership and storage, trading (direct, Wonder Trade and GTS), rankings,
tournaments, seasons, battle history, events, Mystery Gifts, distributions
and announcements. These are not registered backend features in the current
implementation. See the [project overview](Open%20Online%20Pokemon%20Services%20%28OOPS%29.md),
[battle notes](Battles.md) and [trade notes](Trade.md).