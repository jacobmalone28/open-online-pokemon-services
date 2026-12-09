package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func testRoutes() http.Handler {
	return newServices(nil).Routes
}

func TestRoutesChallenge(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/challenge", nil)
	response := httptest.NewRecorder()

	testRoutes().ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Errorf("POST challenge status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestRoutesRejectsUnsupportedChallengeMethod(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/challenge", nil)
	response := httptest.NewRecorder()

	testRoutes().ServeHTTP(response, request)

	if response.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET challenge status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
}

func TestRoutesReturnsNotFoundForUnknownEndpoint(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/unknown", nil)
	response := httptest.NewRecorder()

	testRoutes().ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Errorf("unknown route status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

func TestRoutesComplete(t *testing.T) {
	for _, test := range []struct {
		method string
		status int
	}{
		{http.MethodPost, http.StatusBadRequest},
		{http.MethodGet, http.StatusMethodNotAllowed},
	} {
		t.Run(test.method, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "/api/v1/auth/complete", nil)
			response := httptest.NewRecorder()
			testRoutes().ServeHTTP(response, request)
			if response.Code != test.status {
				t.Errorf("status = %d, want %d", response.Code, test.status)
			}
		})
	}
}

func TestRoutesProfile(t *testing.T) {
	for _, test := range []struct {
		method string
		status int
	}{
		{http.MethodGet, http.StatusUnauthorized},
		{http.MethodPost, http.StatusUnauthorized},
		{http.MethodPut, http.StatusMethodNotAllowed},
	} {
		t.Run(test.method, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "/api/v1/profile", nil)
			response := httptest.NewRecorder()
			testRoutes().ServeHTTP(response, request)
			if response.Code != test.status {
				t.Errorf("status = %d, want %d", response.Code, test.status)
			}
		})
	}

	request := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/profile/00000000-0000-0000-0000-000000000001",
		nil,
	)
	response := httptest.NewRecorder()
	testRoutes().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("GET profile by account status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
}

func TestRoutesFriends(t *testing.T) {
	for _, test := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/api/v1/friends", http.StatusUnauthorized},
		{http.MethodDelete, "/api/v1/friends/00000000-0000-0000-0000-000000000001", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/friends/requests", http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/friends/requests", http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/friends/requests/00000000-0000-0000-0000-000000000001/accept", http.StatusUnauthorized},
		{http.MethodDelete, "/api/v1/friends/requests/00000000-0000-0000-0000-000000000001", http.StatusUnauthorized},
		{http.MethodPut, "/api/v1/friends", http.StatusMethodNotAllowed},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, nil)
			response := httptest.NewRecorder()
			testRoutes().ServeHTTP(response, request)
			if response.Code != test.status {
				t.Errorf("status = %d, want %d", response.Code, test.status)
			}
		})
	}
}

func TestRoutesWebSocket(t *testing.T) {
	for _, test := range []struct {
		method string
		status int
	}{
		{http.MethodGet, http.StatusUpgradeRequired},
		{http.MethodPost, http.StatusMethodNotAllowed},
	} {
		t.Run(test.method, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "/api/v1/ws", nil)
			response := httptest.NewRecorder()
			testRoutes().ServeHTTP(response, request)
			if response.Code != test.status {
				t.Errorf("status = %d, want %d", response.Code, test.status)
			}
		})
	}
}
