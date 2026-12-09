package auth

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/coder/websocket"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime/realtimetest"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/testdb"
)

func TestWebSocketSessionValidator(t *testing.T) {
	for _, change := range []string{"revoke", "expire", "delete"} {
		t.Run(change, func(t *testing.T) {
			pool := testdb.New(t)
			challengeID, signature := createSignedChallenge(t, pool, newSigningKey(t))
			response := sendCompletion(pool, challengeID, signature)
			if response.Code != http.StatusOK {
				t.Fatalf("authentication status = %d; body = %s", response.Code, response.Body)
			}
			var session completeResponse
			if err := json.Unmarshal(response.Body.Bytes(), &session); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(context.Background(),
				`INSERT INTO profile (account_id, username, icon) VALUES ($1, 'trainer', 'default')`,
				session.AccountID,
			); err != nil {
				t.Fatal(err)
			}
			conn := realtimetest.Dial(t, realtime.New(SessionValidator(pool)))
			realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, session.AccessToken))
			if got := realtimetest.Read(t, conn); got.Type != "authenticated" {
				t.Fatalf("response = %+v", got)
			}
			hash := sha256.Sum256([]byte(session.AccessToken))
			queries := map[string]string{
				"revoke": "UPDATE session SET revoked_at = clock_timestamp() WHERE token_hash = $1",
				"expire": "UPDATE session SET expires_at = clock_timestamp() WHERE token_hash = $1",
				"delete": "DELETE FROM session WHERE token_hash = $1",
			}
			if _, err := pool.Exec(context.Background(), queries[change], hash[:]); err != nil {
				t.Fatal(err)
			}
			realtimetest.Send(t, conn, `{"type":"ping"}`)
			if got := realtimetest.Read(t, conn); got.Type != "pong" {
				t.Fatalf("heartbeat response = %+v", got)
			}
			realtimetest.Send(t, conn, `{"type":"future"}`)
			realtimetest.ExpectClose(t, conn, websocket.StatusPolicyViolation)

			conn = realtimetest.Dial(t, realtime.New(SessionValidator(pool)))
			realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, session.AccessToken))
			realtimetest.ExpectClose(t, conn, websocket.StatusPolicyViolation)
		})
	}
}
