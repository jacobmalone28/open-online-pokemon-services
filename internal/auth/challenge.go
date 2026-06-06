package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Challenge represents a registration challenge associated with a public key. It contains the public key, a randomly generated nonce, and a timestamp indicating when the challenge was created. The nonce serves as a unique value that clients must sign with their private key to prove ownership of the corresponding public key during the registration process.
type Challenge struct {
	PublicKey string
	Nonce     string
	CreatedAt time.Time
}

func normalizePublicKey(pk string) string {
	return strings.ToLower(strings.TrimSpace(pk))
}

// Verify checks if the provided signed nonce is a valid signature of the nonce using the public key associated with this challenge. It returns true if the signature is valid, and false otherwise.
func (c Challenge) Verify(signedNonce string) bool {	
	pubKeyBytes, err := hex.DecodeString(c.PublicKey)
	if err != nil || len(pubKeyBytes) != ed25519.PublicKeySize {
		return false	
	}

	sigBytes, err := hex.DecodeString(signedNonce)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return false
	}

	return ed25519.Verify(pubKeyBytes, []byte(c.Nonce), sigBytes)
}

// CreateChallenge creates a new challenge for the given public key.
// It generates a random nonce.
// It stores the new nonce in the database with an association to the public key and a timestamp, and returns the nonce string.
// This nonce is used as a challenge for clients during registration to ensure that they can prove ownership of the corresponding private key.
func (s *AuthService) CreateChallenge(pk string) (Challenge, error) {
	pk = normalizePublicKey(pk)
	var ts = time.Now()

	nonce, err := generateNonce()
	if err != nil {
		return Challenge{}, err
	}
	_, err = s.db.Conn.Exec(context.Background(), "INSERT INTO challenge (public_key, nonce, created_at) VALUES ($1, $2, $3)", pk, nonce, ts)
	if err != nil {
		return Challenge{}, err
	}
    return Challenge{
		PublicKey: pk,
		Nonce:     nonce,
		CreatedAt: ts,
	}, nil
}

// GetChallenge checks if a challenge already exists for the given public key and returns it.
func (a *AuthService) GetChallenge(publicKey string) (Challenge, error) {
	publicKey = normalizePublicKey(publicKey)
	rows, err := a.db.Conn.Query(context.Background(), "SELECT * FROM challenge WHERE public_key = $1", publicKey)
	if err != nil {
		return Challenge{}, err
	}
	defer rows.Close()

	challenge, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Challenge])

	if err != nil {
		return Challenge{}, err
	}

	return challenge, nil
}

 // Generates a random nonce and returns it as a hex string.
func generateNonce() (string, error) {
    raw := make([]byte, 32)
    if _, err := rand.Read(raw); err != nil {
        return "", err
    }
    return hex.EncodeToString(raw), nil
}

// deleteChallenge removes a challenge from the database, typically after it has been successfully validated and used in the registration process. This prevents reuse of the same challenge for multiple registration attempts.
func (s *AuthService) DeleteChallenge(publicKey string) error {
	publicKey = normalizePublicKey(publicKey)
	_, err := s.db.Conn.Exec(context.Background(), "DELETE FROM challenge WHERE public_key = $1", publicKey)
	if err != nil {
		return err
	}
	return nil
}


func (s *AuthService) startChallengeCleanup(ctx context.Context, interval time.Duration, ttl time.Duration) {
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := s.cleanupExpiredChallenges(ttl); err != nil {
					log.Printf("challenge cleanup failed: %v", err)
				}
			}
		}
	}()
}

func (s *AuthService) cleanupExpiredChallenges(ttl time.Duration) error {
	cutoff := time.Now().Add(-ttl)
	_, err := s.db.Conn.Exec(context.Background(), "DELETE FROM challenge WHERE created_at < $1", cutoff)
	if err != nil {
		return err
	}
	return nil
}