# OOPS Authentication Protocol

This document summarizes the proposed registration and login flows for OOPS (Open Online Pokémon Services), using Ed25519 challenge-response authentication and WebSocket session authentication.

## 1. Cryptographic foundation

- **Algorithm:** Ed25519
- **Key generation:** Client-side
- **Private key:** Never transmitted to OOPS.
- **Public key:** Stored by OOPS and associated with an account.
- **Challenge:** Cryptographically random 256-bit nonce.
- **Transport:** HTTPS and WSS (TLS required).

The client proves ownership of an account by signing a server-generated challenge with its private key.

## 2. Registration flow

Registration creates a new OOPS account associated with the client's public key.

1. **Client Generates keypair**
	Generate an Ed25519 public/private keypair. Securely retain the private key.

2. **Client → OOPS Request registration challenge**
	`POST /api/v1/auth/register/challenge`
	Submit the public key.

3.  **OOPS Creates challenge**
	- Generate a cryptographically secure nonce.
	- Generate a challenge ID.
	- Store a pending registration record.
	- Set a short expiration (e.g. 5 minutes).

4. **OOPS → Client Return challenge**
	Return the challenge ID, nonce, and expiration timestamp.

5. **Client Signs challenge**
	Sign the canonical challenge message using the private key.

6. **Client → OOPS Complete registration**
	`POST /api/v1/auth/register/complete`
	Submit the challenge ID and signature.

7.  **OOPS Verifies and creates account**
	- Retrieve pending challenge.
	- Validate expiration and single-use status.
	- Verify signature against submitted public key.
	- Atomically consume challenge.
	- Create account and associate public key.
	- Generate session credentials.

8. **OOPS → Client Return account and session**
	Return account ID and session token.

## 3. Login flow

Login proves ownership of an existing account without requiring a new keypair.

1. **Client → OOPS Request login challenge**
	`POST /api/v1/auth/login/challenge`
	Submit the public key or account identifier.

2.  **OOPS Find account and create challenge**
	- Locate account associated with public key.
	- Generate random nonce and challenge ID.
	- Store pending challenge with expiration.

3.  **OOPS → Client Return challenge**
	Return challenge ID and nonce.

4. **Client Sign challenge**
	Sign the challenge using the existing private key.

5. **Client → OOPS Complete login**
	`POST /api/v1/auth/login/complete`
	Submit challenge ID and signature.

6. **OOPS Verify and authenticate**
	- Retrieve pending challenge.
	- Validate expiration and single-use status.
	- Verify signature against stored public key.
	- Atomically consume challenge.
	- Create authenticated session.

7. **OOPS → Client Return session credentials**
	Return account ID and session token.

## 4. Challenge message format

Both flows should use a structured, canonical message to sign rather than signing an arbitrary nonce alone.

Example:

```
{
  "protocol": "OOPS",
  "version": 1,
  "purpose": "registration",
  "challenge_id": "abc123",
  "nonce": "base64-encoded-nonce",
  "public_key_hash": "sha256-public-key-hash",
  "issued_at": 1796050000,
  "expires_at": 1796050300
}
```

For login, `purpose` becomes `"login"`.

The server constructs the challenge and validates its contents. Both sides must agree on the exact canonical bytes being signed.

## 5. WebSocket connection authentication

Registration and login both produce session credentials. These credentials are used to authenticate subsequent WebSocket connections.

1. Client establishes a WSS connection.
2. Client supplies its session token in an authentication message.
3. OOPS validates the token.
4. OOPS associates the connection with the authenticated account.
5. Client can begin making authorized requests.

Session tokens should be opaque, cryptographically random values (e.g. 256 bits), stored and managed server-side.

## 6. Security requirements

| Requirement           | Implementation                     |
| --------------------- | ---------------------------------- |
| Key algorithm         | Ed25519 only                       |
| Nonce generation      | Cryptographically secure RNG       |
| Nonce entropy         | 256 bits                           |
| Challenge expiration  | 5 minutes                          |
| Challenge reuse       | Single-use                         |
| Failed attempts       | Rate-limited                       |
| Challenge consumption | Atomic database operation          |
| Transport             | HTTPS / WSS                        |
| Session tokens        | Opaque, random, revocable          |
| Private key storage   | Client-side secure storage         |
| Public key validation | Validate format and length         |
| Account creation      | Only after successful verification |

## 7. Suggested API summary

| Method | Endpoint                          | Description                         |
| ------ | --------------------------------- | ----------------------------------- |
| POST   | `/api/v1/auth/register/challenge` | Request registration challenge      |
| POST   | `/api/v1/auth/register/complete`  | Verify signature and create account |
| POST   | `/api/v1/auth/login/challenge`    | Request login challenge             |
| POST   | `/api/v1/auth/login/complete`     | Verify signature and create session |
| POST   | `/api/v1/auth/logout`             | Revoke current session              |

**Core design principle:** OOPS never needs access to a client's private key. It only needs the public key, a valid signature, and its own server-managed session state.