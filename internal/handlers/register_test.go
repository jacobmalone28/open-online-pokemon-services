package handlers

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeNonceValidator struct {
	used map[string]bool
}

func (f *fakeNonceValidator) ValidateNonce(nonce string) (bool, error) {
	if f.used == nil {
		f.used = map[string]bool{}
	}
	if f.used[nonce] {
		return false, nil
	}
	f.used[nonce] = true
	return true, nil
}

func TestVerifyNonce_ValidAndContextBound(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}

	username := "ash"
	nonce := "challenge-nonce"
	msg := registrationMessage(username, nonce, pub)
	sig := ed25519.Sign(priv, msg)

	ok := verifyNonce(hex.EncodeToString(pub), username, nonce, hex.EncodeToString(sig))
	if !ok {
		t.Fatalf("verifyNonce() = false, want true")
	}

	ok = verifyNonce(hex.EncodeToString(pub), "misty", nonce, hex.EncodeToString(sig))
	if ok {
		t.Fatalf("verifyNonce() should fail when username does not match signed payload")
	}
}

func TestVerifyNonce_RejectsMalformedLengths(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}

	shortPub := make([]byte, ed25519.PublicKeySize-1)
	copy(shortPub, pub[:ed25519.PublicKeySize-1])
	if verifyNonce(hex.EncodeToString(shortPub), "ash", "n", hex.EncodeToString(make([]byte, ed25519.SignatureSize))) {
		t.Fatalf("verifyNonce() should fail for malformed public key length")
	}

	shortSig := make([]byte, ed25519.SignatureSize-1)
	if verifyNonce(hex.EncodeToString(pub), "ash", "n", hex.EncodeToString(shortSig)) {
		t.Fatalf("verifyNonce() should fail for malformed signature length")
	}
}

func TestRegisterHandler_RejectsReplay(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}

	validator := &fakeNonceValidator{}
	h := NewRegisterHandler(validator, nil)

	username := "ash"
	nonce := "once-only-nonce"
	msg := registrationMessage(username, nonce, pub)
	sig := ed25519.Sign(priv, msg)

	reqBody := RegisterRequest{
		Username:    username,
		PublicKey:   hex.EncodeToString(pub),
		Nonce:       nonce,
		SignedNonce: hex.EncodeToString(sig),
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	firstReq := httptest.NewRequest(http.MethodPost, "/register", bytes.NewReader(payload))
	firstRes := httptest.NewRecorder()
	h.ServeHTTP(firstRes, firstReq)
	if firstRes.Code != http.StatusOK {
		t.Fatalf("first request status = %d, want %d", firstRes.Code, http.StatusOK)
	}

	secondReq := httptest.NewRequest(http.MethodPost, "/register", bytes.NewReader(payload))
	secondRes := httptest.NewRecorder()
	h.ServeHTTP(secondRes, secondReq)
	if secondRes.Code != http.StatusBadRequest {
		t.Fatalf("replay request status = %d, want %d", secondRes.Code, http.StatusBadRequest)
	}
}
