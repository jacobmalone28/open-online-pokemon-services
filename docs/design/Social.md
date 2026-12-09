An account can have friends, other accounts that are easily accessible for trading, battling, and chatting.

Friends are stored in the backend, so they follow an account across devices and the server can verify a friendship before allowing a trade, battle, or chat.

## Data model

- `friend`: one row per direction. Columns are `account_id`, `friend_account_id`, and `created_at`. The primary key is `(account_id, friend_account_id)`, both columns reference `account (id)`, and `account_id <> friend_account_id`. `friend_account_id` is indexed.
- `friend_request`: a pending request. Columns are `from_account_id`, `to_account_id`, and `created_at`. The primary key is `(from_account_id, to_account_id)`, both columns reference `account (id)`, and `from_account_id <> to_account_id`. `to_account_id` is indexed.

Accepting a request deletes it and inserts both `friend` rows in one transaction. Removing a friend deletes both rows in one transaction. Both accounts must have a profile.

## Friend requests

Friends are added by account ID. Requests require acceptance.

- Sending a request to an account that has already sent you one accepts it instead.
- Sending a duplicate request, or a request to an existing friend, is a conflict. Sending to yourself is invalid.
- Declining or cancelling a request deletes it.
- The number of friends and pending requests per account is capped at 200 each to bound notification fan-out.

## HTTP API

All endpoints require a session token and a profile.

| Endpoint | Purpose |
|---|---|
| `GET /api/v1/friends` | List friends with `account_id`, `username`, `icon`, and `online` |
| `DELETE /api/v1/friends/{account_id}` | Remove a friend; idempotent |
| `GET /api/v1/friends/requests` | List incoming and outgoing requests |
| `POST /api/v1/friends/requests` | Send a request with `{"account_id": "..."}` |
| `POST /api/v1/friends/requests/{account_id}/accept` | Accept an incoming request |
| `DELETE /api/v1/friends/requests/{account_id}` | Decline an incoming request or cancel an outgoing one |

Unknown accounts and accounts without a profile return `404`.

## Profiles

`GET /api/v1/profile` returns the authenticated account's profile.
`GET /api/v1/profile/{account_id}` returns another account's profile and
requires a valid session. Account IDs are UUIDs; malformed IDs return `400`
and unknown accounts or accounts without a profile return `404`.

## Presence

Presence is on by default for all friends.

- An account is online while it has at least one authenticated WebSocket connection. The server keeps an in-memory registry of connections per account.
- When an account's first connection authenticates, its friends' connections receive `{"type":"friend_online","account_id":"..."}`.
- When its last connection closes, including idle and expiry sweeps, they receive `{"type":"friend_offline","account_id":"..."}`.
- Additional connections of an already-online account send nothing.
- Each connection has serialised writes so other connections can push to it.
- Offline events are sent immediately so a quick reconnect appears as offline followed by online.
- Receiving a request sends `friend_request` to the target. Accepting sends `friend_added`, and removing sends `friend_removed`, to both accounts. These also update which accounts receive presence events.
- The registry is single-instance. Running multiple instances would need a shared channel such as Postgres `LISTEN/NOTIFY`.
- A later setting may allow appearing offline.