OOPS consists of a Go backend that communicates with clients via Websocket. It also connects to a Postgres DB that is used to store accounts, trades, gifts, and more.

A REST based registration flow serves as the best way to get connected to OOPS. This allows a user to prove their identity via a challenge. The steps are:
1. The client generates an asymmetric keypair.
2. The client requests a challenge by sending their public key. OOPS stores this public key and responds with a **nonce**, a random value, which needs to be signed with the client's private key to complete the challenge.
3. The client completes the challenge by signing the nonce with their private key and submitting to OOPS.