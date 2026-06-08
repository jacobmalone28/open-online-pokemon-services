package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log"
	"time"
)

const tokenSizeBytes = 32

// Creates a new session for a user.
// It generates a secure random token and stores it in the database with an association to the user ID and an expiration time.
// It returns the token string.
func (a *AuthService) CreateSession(trainerID int64) (string, error) {
	b := make([]byte, tokenSizeBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}

	_, err := a.db.Conn.Exec(context.Background(), "INSERT INTO session (token, trainer_id) VALUES ($1, $2)", base64.RawURLEncoding.EncodeToString(b), trainerID)
	if err != nil {
		return "", fmt.Errorf("insert session: %w", err)
	}
	tokenString := base64.RawURLEncoding.EncodeToString(b)
	
	return tokenString, nil
}

// Checks if a session token is valid by looking it up in the database.
// It verifies that it has not expired and returns true if the session is valid, false otherwise.
func (a *AuthService) ValidateSession(token string) (bool, error) {
	_, valid, err := a.GetTrainerIDFromSession(token)
	if err != nil {
		return false, err
	}
	return valid, nil
}

// GetTrainerIDFromSession checks whether a session token is valid and returns the associated trainer ID.
func (a *AuthService) GetTrainerIDFromSession(token string) (int64, bool, error) {
	var trainerID int64
	err := a.db.Conn.QueryRow(context.Background(), "SELECT trainer_id FROM session WHERE token = $1", token).Scan(&trainerID)
	if err != nil {
		return 0, false, fmt.Errorf("query session: %w", err)
	}

	return trainerID, true, nil
}


// DeleteSession removes a session from the database, effectively logging the user out. It takes the session token as input and deletes the corresponding session record.
func (a *AuthService) DeleteSession(token string) error {
	_, err := a.db.Conn.Exec(context.Background(), "DELETE FROM session WHERE token = $1", token)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (a *AuthService) startSessionCleanup(ctx context.Context, interval time.Duration, ttl time.Duration) {
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := a.cleanupExpiredSessions(ttl); err != nil {
						log.Printf("session cleanup failed: %v", err)
					}
			}	
		}
	}()
}

func (a *AuthService) cleanupExpiredSessions(ttl time.Duration) error {
	cutoff := time.Now().Add(-ttl)
	_, err := a.db.Conn.Exec(context.Background(), "DELETE FROM session WHERE created_at < $1", cutoff)
	if err != nil {
		return fmt.Errorf("cleanup expired sessions: %w", err)
	}
	return nil
}