package profile

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/identity/auth"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/identity/identitytest"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime/realtimetest"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/testdb"
)

func TestProfileHandlerRequiresBearerSession(t *testing.T) {
	for _, authorization := range []string{
		"",
		"Basic credentials",
		"Bearer invalid",
		"Bearer  " + base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
	} {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/profile", nil)
		request.Header.Set("Authorization", authorization)
		response := httptest.NewRecorder()
		profileHandler(nil).ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("authorization %q: status = %d, want 401", authorization, response.Code)
		}
		if response.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("authorization %q: missing bearer challenge", authorization)
		}
	}
}

func TestProfileOnboarding(t *testing.T) {
	pool := testdb.New(t)
	privateKey := identitytest.NewSigningKey(t)
	session := identitytest.SignIn(t, pool, privateKey)
	if session.HasProfile {
		t.Fatal("new account unexpectedly has a profile")
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/profile", nil)
	request.Header.Set("Authorization", "Bearer "+session.AccessToken)
	response := httptest.NewRecorder()
	profileHandler(pool).ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("profile lookup status = %d, want 404; body = %s", response.Code, response.Body)
	}

	for _, body := range []string{
		`{}`,
		`{"username":" ","icon":"trainer"}`,
		`{"username":"trainer","icon":" "}`,
		`{"username":"` + strings.Repeat("x", 33) + `","icon":"trainer"}`,
		`{"username":"trainer","icon":"trainer","extra":true}`,
		`{"username":"trainer","icon":"trainer"} {}`,
	} {
		request = httptest.NewRequest(http.MethodPost, "/api/v1/profile", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+session.AccessToken)
		response = httptest.NewRecorder()
		profileHandler(pool).ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("body %q: status = %d, want 400", body, response.Code)
		}
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/profile",
		strings.NewReader(`{"username":"trainer","icon":"default"}`))
	request.Header.Set("Authorization", "Bearer "+session.AccessToken)
	response = httptest.NewRecorder()
	profileHandler(pool).ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("create profile status = %d; body = %s", response.Code, response.Body)
	}
	var profile profileResponse
	if err := json.Unmarshal(response.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if profile.AccountID != session.AccountID || profile.Username != "trainer" || profile.Icon != "default" {
		t.Fatalf("profile = %+v", profile)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/profile",
		strings.NewReader(`{"username":"other","icon":"other"}`))
	request.Header.Set("Authorization", "Bearer "+session.AccessToken)
	response = httptest.NewRecorder()
	profileHandler(pool).ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("duplicate profile status = %d, want 409", response.Code)
	}

	authenticatedAgain := identitytest.SignIn(t, pool, privateKey)
	if !authenticatedAgain.HasProfile {
		t.Fatal("existing account did not report its profile")
	}

	conn := realtimetest.Dial(t, realtime.New(auth.SessionValidator(pool)))
	realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, authenticatedAgain.AccessToken))
	if got := realtimetest.Read(t, conn); got.Type != "authenticated" {
		t.Fatalf("websocket authentication response = %+v", got)
	}
	realtimetest.Send(t, conn, `{"type":"future"}`)
	if got := realtimetest.Read(t, conn); got.Type != "error" {
		t.Fatalf("websocket message response = %+v", got)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
}

func TestProfileLookupByAccountID(t *testing.T) {
	pool := testdb.New(t)
	viewer := identitytest.CreateAccount(t, pool, 41, "viewer")
	target := identitytest.CreateAccount(t, pool, 42, "target")
	handler := profileHandler(pool)
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/profile/{account_id}", handler)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/profile/"+target.ID.String(), nil)
	request.Header.Set("Authorization", "Bearer "+viewer.Token)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("profile lookup status = %d; body = %s", response.Code, response.Body)
	}
	var profile profileResponse
	if err := json.Unmarshal(response.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if profile.AccountID != target.ID.String() || profile.Username != "target" {
		t.Fatalf("profile = %+v", profile)
	}

	request = httptest.NewRequest(http.MethodGet, "/api/v1/profile/not-a-uuid", nil)
	request.Header.Set("Authorization", "Bearer "+viewer.Token)
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid account status = %d, want %d", response.Code, http.StatusBadRequest)
	}

	request = httptest.NewRequest(
		http.MethodGet,
		"/api/v1/profile/00000000-0000-0000-0000-000000000001",
		nil,
	)
	request.Header.Set("Authorization", "Bearer "+viewer.Token)
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("unknown profile status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

func TestProfileSchema(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()

	var accountID string
	if err := pool.QueryRow(ctx,
		`INSERT INTO account (public_key) VALUES (decode(repeat('01', 32), 'hex')) RETURNING id`,
	).Scan(&accountID); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name     string
		username string
		icon     string
	}{
		{"empty username", "", "trainer"},
		{"whitespace username", " \t\n", "trainer"},
		{"username too long", strings.Repeat("é", 33), "trainer"},
		{"empty icon", "trainer", ""},
		{"whitespace icon", "trainer", " \t\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, `INSERT INTO profile (account_id, username, icon) VALUES ($1, $2, $3)`,
				accountID, tt.username, tt.icon)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
				t.Fatalf("insert error = %v, want check constraint violation", err)
			}
		})
	}

	_, err := pool.Exec(ctx, `INSERT INTO profile (account_id, username, icon) VALUES ($1, $2, $3)`,
		accountID, strings.Repeat("é", 32), "trainer")
	if err != nil {
		t.Fatalf("insert valid profile: %v", err)
	}

	_, err = pool.Exec(ctx, `INSERT INTO profile (account_id, username, icon) VALUES ($1, $2, $3)`,
		accountID, "trainer", "trainer")
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Fatalf("duplicate profile error = %v, want unique constraint violation", err)
	}
}
