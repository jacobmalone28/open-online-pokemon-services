Upon completion of the [[Unified Authentication Flow]], users are issued a session token, which can be used to connect to and communicate with the backend via WebSocket. To connect to the WebSocket, users must have a valid session token. The server validates the session before handling non-heartbeat application messages.

The machine-readable message contract is in [asyncapi.yaml](asyncapi.yaml); the HTTP upgrade is described in [openapi.yaml](openapi.yaml).

## Connecting

Connect to `GET /api/v1/ws` using WebSocket. The first application message must be a text JSON message sent within 10 seconds:

```json
{"type":"authenticate","token":"session-access-token"}
```

The server checks the token against the stored SHA-256 hash and requires an unexpired, unrevoked session with a profile. A successful authentication receives:

```json
{"type":"authenticated"}
```

Until this response arrives, the connection is not authenticated. Invalid authentication, an invalid session, or an account without a profile closes the connection with WebSocket status `1008`. A missing profile must be created through `POST /api/v1/profile` before reconnecting. A session-validation database error closes it with `1011`. A revoked or deleted session, or a deleted profile, is detected on the next non-heartbeat application message. The expiry time obtained at authentication is checked on every message, and idle or expired connections are closed by a shared sweep every 5 seconds. An expiry changed in the database is detected at the next non-heartbeat message. Sweep-initiated closures do not send a WebSocket close status. WebSocket control frames are handled by the WebSocket implementation and do not count as application activity.

In the Bruno collection, set `BASE_URL` to the HTTP server URL and `WS_BASE_URL` to the corresponding WebSocket URL (default `ws://localhost:8080`). Run Challenge and Complete. If `has_profile` is false, create the profile before connecting, then connect with Connect to WebSocket and immediately send its Authenticate message. Complete stores the access token as a runtime variable for the subsequent requests.

Messages are limited to 4 KiB and must be text frames. Browser connections with an `Origin` are restricted to the same host as the WebSocket endpoint; requests without an `Origin`, such as native clients, are accepted. Configure any trusted proxy to preserve the external host. The application does not provide TLS termination: use HTTPS/WSS through a trusted TLS-terminating proxy in production, and never put tokens in URLs.

## Messages

Messages are JSON objects with a `type`. The initial dispatcher supports a simple application-level health check:

```json
{"type":"ping"}
```

Response:

```json
{"type":"pong"}
```

Clients should send a heartbeat approximately every 30 seconds when otherwise idle, with jitter to spread traffic, and reconnect if a pong does not arrive. Heartbeats do not query the database: a pong confirms only that the connection is alive, not that the session remains valid. The server closes connections after 120 seconds without an application message. Clients should tolerate disconnects caused by background throttling or network interruptions.

Malformed messages receive `{"type":"error","error":"invalid_message"}`; unknown types receive `{"type":"error","error":"unsupported_message_type"}`. Neither closes an otherwise valid connection. Additional message types can be added to the dispatcher. Binary application messages close the connection with status `1003`. The server closes active connections during shutdown.

## Server notifications

Authenticated WebSocket connections can receive server-initiated social notifications. These messages are separate from responses to client messages:

```json
{"type":"friend_request","account_id":"requester-account-uuid"}
{"type":"friend_added","account_id":"friend-account-uuid"}
{"type":"friend_removed","account_id":"friend-account-uuid"}
{"type":"friend_online","account_id":"friend-account-uuid"}
{"type":"friend_offline","account_id":"friend-account-uuid"}
```

An account is online while at least one authenticated connection remains open. `friend_online` is sent for its first connection, and `friend_offline` is sent when its final connection closes, including expiry and idle-timeout closures. Clients should fetch `GET /api/v1/friends` after connecting to obtain the initial presence state; pushed notifications keep that state current.

Writes to each connection are serialised. The current presence registry is local to one server process, so deployments with multiple instances require a shared notification channel.