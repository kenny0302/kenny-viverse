package httpsig

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"
)

func mustGenKeys(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, _ := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	return priv, string(pubPEM)
}

func TestSignAndVerifyRoundTripPOST(t *testing.T) {
	priv, pubPEM := mustGenKeys(t)
	body := []byte(`{"type":"Create"}`)
	req := httptest.NewRequest(http.MethodPost, "http://example.com/inbox", bytes.NewReader(body))
	req.Host = "example.com"

	if err := Sign(req, "https://example.com/users/alice#main-key", priv, body); err != nil {
		t.Fatalf("sign: %v", err)
	}
	if req.Header.Get("Signature") == "" {
		t.Fatal("signature not set")
	}
	if req.Header.Get("Digest") == "" {
		t.Fatal("digest not set")
	}

	err := Verify(req, body, func(keyID string) (string, error) {
		if keyID == "" {
			t.Fatal("empty keyID")
		}
		return pubPEM, nil
	}, VerifyOptions{RequireDigest: true})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
}

func TestVerifyDigestMismatch(t *testing.T) {
	priv, pubPEM := mustGenKeys(t)
	body := []byte(`{"type":"Create"}`)
	req := httptest.NewRequest(http.MethodPost, "http://example.com/inbox", bytes.NewReader(body))
	req.Host = "example.com"
	if err := Sign(req, "k1", priv, body); err != nil {
		t.Fatal(err)
	}
	// Tamper with body after signing.
	tampered := []byte(`{"type":"Delete"}`)
	err := Verify(req, tampered, func(_ string) (string, error) { return pubPEM, nil }, VerifyOptions{RequireDigest: true})
	if err == nil {
		t.Fatal("expected digest mismatch")
	}
}

func TestVerifyGET(t *testing.T) {
	priv, pubPEM := mustGenKeys(t)
	req := httptest.NewRequest(http.MethodGet, "http://example.com/users/alice", nil)
	req.Host = "example.com"
	if err := Sign(req, "k1", priv, nil); err != nil {
		t.Fatal(err)
	}
	err := Verify(req, nil, func(_ string) (string, error) { return pubPEM, nil }, VerifyOptions{})
	if err != nil {
		t.Fatalf("verify GET: %v", err)
	}
}
