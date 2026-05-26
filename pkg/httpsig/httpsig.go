// Package httpsig implements the HTTP Signatures variant used by Mastodon
// and the wider Fediverse — cavage draft-12, rsa-sha256, with SHA-256
// Digest header on bodies.
//
// References:
//   - https://docs.joinmastodon.org/spec/security/
//   - https://datatracker.ietf.org/doc/html/draft-cavage-http-signatures-12
//
// Scope:
//   Sign: outbound POSTs (Activity delivery) and GETs (fetching remote
//   actor docs from authenticated servers).
//   Verify: inbound POSTs to /inbox. The caller supplies a KeyResolver
//   that fetches the remote actor's public key by keyId.
package httpsig

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Standard headers signed for inbox POSTs.
var defaultSignedHeaders = []string{"(request-target)", "host", "date", "digest"}

// Sign mutates req in-place by adding Date, Digest (if body present), and
// Signature headers. PrivateKey must be a *rsa.PrivateKey.
func Sign(req *http.Request, keyID string, priv *rsa.PrivateKey, body []byte) error {
	if req.Header.Get("Date") == "" {
		req.Header.Set("Date", time.Now().UTC().Format(http.TimeFormat))
	}
	if len(body) > 0 && req.Header.Get("Digest") == "" {
		sum := sha256.Sum256(body)
		req.Header.Set("Digest", "SHA-256="+base64.StdEncoding.EncodeToString(sum[:]))
	}
	headers := defaultSignedHeaders
	if len(body) == 0 {
		headers = []string{"(request-target)", "host", "date"}
	}

	signingStr, err := buildSigningString(req, headers)
	if err != nil {
		return err
	}
	hashed := sha256.Sum256([]byte(signingStr))
	sig, err := rsa.SignPKCS1v15(nil, priv, crypto.SHA256, hashed[:])
	if err != nil {
		return fmt.Errorf("sign: %w", err)
	}

	req.Header.Set("Signature", fmt.Sprintf(
		`keyId="%s",algorithm="rsa-sha256",headers="%s",signature="%s"`,
		keyID,
		strings.Join(headers, " "),
		base64.StdEncoding.EncodeToString(sig),
	))
	return nil
}

// KeyResolver looks up a public key (PEM) by its keyId URL. The keyId is
// supplied by the signer and typically resolves to an Actor doc whose
// publicKey.publicKeyPem is the value we want.
type KeyResolver func(ctx interface{ Done() <-chan struct{} }, keyID string) (string, error)

// VerifyOptions tunes the strictness of Verify.
type VerifyOptions struct {
	// MaxClockSkew is the symmetric tolerance allowed on the Date header.
	// Defaults to 12 hours (matches Mastodon).
	MaxClockSkew time.Duration

	// RequireDigest enforces the Digest header for requests with a body.
	RequireDigest bool
}

// Verify returns nil if the request's HTTP Signature is valid. It consumes
// req.Body when bodyBytes is nil; if you've already read the body, pass it
// in via bodyBytes to avoid double-reads.
func Verify(req *http.Request, bodyBytes []byte, resolve func(keyID string) (string, error), opts VerifyOptions) error {
	if opts.MaxClockSkew == 0 {
		opts.MaxClockSkew = 12 * time.Hour
	}

	sigHeader := req.Header.Get("Signature")
	if sigHeader == "" {
		return errors.New("missing Signature header")
	}
	params, err := parseSignatureHeader(sigHeader)
	if err != nil {
		return fmt.Errorf("parse Signature: %w", err)
	}
	keyID := params["keyId"]
	alg := params["algorithm"]
	headers := strings.Fields(params["headers"])
	sigB64 := params["signature"]
	if keyID == "" || alg == "" || len(headers) == 0 || sigB64 == "" {
		return errors.New("Signature header missing fields")
	}
	if alg != "rsa-sha256" && alg != "hs2019" {
		return fmt.Errorf("unsupported algorithm %q", alg)
	}

	// Date sanity.
	if d := req.Header.Get("Date"); d != "" {
		t, err := http.ParseTime(d)
		if err != nil {
			return fmt.Errorf("parse Date: %w", err)
		}
		if delta := time.Since(t); delta > opts.MaxClockSkew || delta < -opts.MaxClockSkew {
			return fmt.Errorf("Date out of window: %v", delta)
		}
	}

	// Digest verification (when body is non-empty).
	if bodyBytes != nil && len(bodyBytes) > 0 {
		if err := verifyDigest(req.Header.Get("Digest"), bodyBytes); err != nil {
			if opts.RequireDigest || req.Header.Get("Digest") != "" {
				return err
			}
		}
	} else if req.Body != nil && opts.RequireDigest {
		// Read and replace body for downstream handlers.
		b, err := io.ReadAll(req.Body)
		if err != nil {
			return fmt.Errorf("read body: %w", err)
		}
		req.Body = io.NopCloser(bytes.NewReader(b))
		if err := verifyDigest(req.Header.Get("Digest"), b); err != nil {
			return err
		}
	}

	pubPEM, err := resolve(keyID)
	if err != nil {
		return fmt.Errorf("resolve key: %w", err)
	}
	pub, err := parsePublicKey(pubPEM)
	if err != nil {
		return fmt.Errorf("parse pub key: %w", err)
	}

	signingStr, err := buildSigningString(req, headers)
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return fmt.Errorf("decode signature: %w", err)
	}
	hashed := sha256.Sum256([]byte(signingStr))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, hashed[:], sig); err != nil {
		return fmt.Errorf("signature mismatch: %w", err)
	}
	return nil
}

// ParsePrivateKey reads a PEM-encoded RSA private key (PKCS#1 or PKCS#8).
func ParsePrivateKey(pemStr string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errors.New("invalid PEM")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rk, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("not RSA")
		}
		return rk, nil
	}
	return nil, errors.New("unknown private key format")
}

func parsePublicKey(pemStr string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errors.New("invalid PEM")
	}
	if k, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		rk, ok := k.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("not RSA")
		}
		return rk, nil
	}
	if k, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return k, nil
	}
	return nil, errors.New("unknown public key format")
}

func buildSigningString(req *http.Request, headers []string) (string, error) {
	var lines []string
	for _, h := range headers {
		switch h {
		case "(request-target)":
			lines = append(lines, fmt.Sprintf("(request-target): %s %s",
				strings.ToLower(req.Method), req.URL.RequestURI()))
		case "host":
			host := req.Host
			if host == "" {
				host = req.URL.Host
			}
			lines = append(lines, "host: "+host)
		default:
			v := req.Header.Get(http.CanonicalHeaderKey(h))
			if v == "" {
				return "", fmt.Errorf("missing header %q in signing string", h)
			}
			lines = append(lines, fmt.Sprintf("%s: %s", h, v))
		}
	}
	return strings.Join(lines, "\n"), nil
}

func verifyDigest(digestHeader string, body []byte) error {
	if digestHeader == "" {
		return errors.New("missing Digest")
	}
	// Format: SHA-256=base64(sha256(body)). Multiple entries comma-separated.
	for _, part := range strings.Split(digestHeader, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		if !strings.EqualFold(k, "SHA-256") {
			continue
		}
		want, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return fmt.Errorf("decode digest: %w", err)
		}
		got := sha256.Sum256(body)
		if !bytes.Equal(got[:], want) {
			return errors.New("digest mismatch")
		}
		return nil
	}
	return errors.New("no SHA-256 digest")
}

func parseSignatureHeader(s string) (map[string]string, error) {
	out := make(map[string]string)
	// Simple state machine: key=value,key="value with spaces",...
	for len(s) > 0 {
		s = strings.TrimLeft(s, " ,")
		eq := strings.Index(s, "=")
		if eq < 0 {
			break
		}
		key := strings.TrimSpace(s[:eq])
		s = s[eq+1:]
		var val string
		if strings.HasPrefix(s, `"`) {
			end := strings.Index(s[1:], `"`)
			if end < 0 {
				return nil, errors.New("unterminated quoted value")
			}
			val = s[1 : 1+end]
			s = s[end+2:]
		} else {
			comma := strings.Index(s, ",")
			if comma < 0 {
				val = strings.TrimSpace(s)
				s = ""
			} else {
				val = strings.TrimSpace(s[:comma])
				s = s[comma:]
			}
		}
		out[key] = val
	}
	if _, ok := out["keyId"]; !ok {
		return nil, errors.New("keyId required")
	}
	_ = strconv.Itoa
	return out, nil
}
