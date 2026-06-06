package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"
)

const tokenSizeBytes = 32

// Creates a new session for a user.
// It generates a secure random token and stores it in the database with an association to the user ID and an expiration time.
// It returns the token string.
func (a *AuthService) CreateSession(publicKey string) (string, error) {
	b := make([]byte, tokenSizeBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}

	expiry := time.Now().Add(a.sessionTTL) // Set session to expire based on configured TTL

	_, err := a.db.Conn.Exec(context.Background(), "INSERT INTO session (token, trainer_id, expires_at) VALUES ($1, $2, $3)", base64.RawURLEncoding.EncodeToString(b), publicKey, expiry)
	if err != nil {
		return "", fmt.Errorf("insert session: %w", err)
	}
	tokenString := base64.RawURLEncoding.EncodeToString(b)
	
	return tokenString, nil
}

// Checks if a session token is valid by looking it up in the database.
// It verifies that it has not expired and returns true if the session is valid, false otherwise.
func (a *AuthService) ValidateSession(token string) (bool, error) {
	var expiresAt time.Time
	err := a.db.Conn.QueryRow(context.Background(), "SELECT expires_at FROM session WHERE token = $1", token).Scan(&expiresAt)
	if err != nil {
		return false, fmt.Errorf("query session: %w", err)
	}

	if time.Now().After(expiresAt) {
		return false, nil // Session has expired
	}

	return true, nil // Session is valid
}

// DeleteSession removes a session from the database, effectively logging the user out. It takes the session token as input and deletes the corresponding session record.
func (a *AuthService) DeleteSession(token string) error {
	_, err := a.db.Conn.Exec(context.Background(), "DELETE FROM session WHERE token = $1", token)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}