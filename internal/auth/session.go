package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"
)

const tokenSizeBytes = 32

// createSession creates a new session for a user.
// It generates a secure random token, stores it in the database with an association to the user ID and an expiration time, and returns the token string.
// The token is URL-safe and base64 encoded. 

// It is stored in the database with an association to the users' public key and a timestamp for potential expiration handling.
func (a *AuthService) CreateSession(publicKey string) (string, error) {
	b := make([]byte, tokenSizeBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}

	expiry := time.Now().Add(a.sessionTTL) // Set session to expire based on configured TTL

	a.db.Conn.Exec(context.Background(), "INSERT INTO session (token, trainer_id, expires_at) VALUES ($1, $2, $3)", base64.RawURLEncoding.EncodeToString(b), publicKey, expiry)	
	tokenString := base64.RawURLEncoding.EncodeToString(b)
	
	return tokenString, nil
}