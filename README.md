# Open Online Pokemon Services (OOPS)

Providing online capabilities to Pokemon Fan-Games, including:

- Trainer Identity Services (trainer license, trainer lookup)
- Trade Services (GTS, Wonder Trade, Link Trade)
- Event Distribution

Eventually:

- Online Battles

## Registration Signing Spec

The registration endpoint requires proof-of-possession of the Ed25519 private key.

### Flow

1. Request a challenge nonce from POST /challenge.
2. Build the exact message bytes below.
3. Sign those bytes with the private key matching public_key.
4. Submit POST /register with username, public_key, nonce, and signed_nonce.

### Canonical Signed Message

The signed message must be this exact UTF-8 string:

register:{username}:{nonce}:{public_key_hex}

Where:

- username is the username sent in the register request body.
- nonce is the challenge returned by /challenge.
- public_key_hex is lowercase hex of the 32-byte Ed25519 public key.

### Register Request Body

signed_nonce must be lowercase hex of the 64-byte Ed25519 signature over the canonical message above.

Example:

{
"username": "ash",
"public_key": "<64 hex chars>",
"nonce": "<challenge from /challenge>",
"signed_nonce": "<128 hex chars>"
}

### Validation Rules (Server)

- public_key must decode to exactly 32 bytes.
- signed_nonce must decode to exactly 64 bytes.
- nonce must be present and can only be used once.
- Signature must verify for the canonical message format shown above.
