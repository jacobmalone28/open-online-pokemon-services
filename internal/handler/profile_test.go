package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestProfileHandlerRequiresBearerSession(t *testing.T) {
	for _, authorization := range []string{
		"",
		"Basic credentials",
		"Bearer invalid",
		"Bearer  " + testWebSocketToken,
	} {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/profile", nil)
		request.Header.Set("Authorization", authorization)
		response := httptest.NewRecorder()
		ProfileHandler(nil).ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("authorization %q: status = %d, want 401", authorization, response.Code)
		}
		if response.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("authorization %q: missing bearer challenge", authorization)
		}
	}
}

func TestProfileOnboarding(t *testing.T) {
	pool := newTestDatabase(t)
	privateKey := newSigningKey(t)
	challengeID, signature := createSignedChallenge(t, pool, privateKey)
	completion := sendCompletion(pool, challengeID, signature)
	if completion.Code != http.StatusOK {
		t.Fatalf("authentication status = %d; body = %s", completion.Code, completion.Body)
	}
	var session completeResponse
	if err := json.Unmarshal(completion.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session.HasProfile {
		t.Fatal("new account unexpectedly has a profile")
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/profile", nil)
	request.Header.Set("Authorization", "Bearer "+session.AccessToken)
	response := httptest.NewRecorder()
	ProfileHandler(pool).ServeHTTP(response, request)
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
		ProfileHandler(pool).ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("body %q: status = %d, want 400", body, response.Code)
		}
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/profile",
		strings.NewReader(`{"username":"trainer","icon":"default"}`))
	request.Header.Set("Authorization", "Bearer "+session.AccessToken)
	response = httptest.NewRecorder()
	ProfileHandler(pool).ServeHTTP(response, request)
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
	ProfileHandler(pool).ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("duplicate profile status = %d, want 409", response.Code)
	}

	challengeID, signature = createSignedChallenge(t, pool, privateKey)
	completion = sendCompletion(pool, challengeID, signature)
	var authenticatedAgain completeResponse
	if completion.Code != http.StatusOK {
		t.Fatalf("reauthentication status = %d; body = %s", completion.Code, completion.Body)
	}
	if err := json.Unmarshal(completion.Body.Bytes(), &authenticatedAgain); err != nil {
		t.Fatal(err)
	}
	if !authenticatedAgain.HasProfile {
		t.Fatal("existing account did not report its profile")
	}

	conn := dialTestWebSocket(t, NewWebSocketHandler(pool))
	sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, authenticatedAgain.AccessToken))
	if got := readTestWebSocket(t, conn); got.Type != "authenticated" {
		t.Fatalf("websocket authentication response = %+v", got)
	}
	sendTestWebSocket(t, conn, `{"type":"future"}`)
	if got := readTestWebSocket(t, conn); got.Type != "error" {
		t.Fatalf("websocket message response = %+v", got)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
}
