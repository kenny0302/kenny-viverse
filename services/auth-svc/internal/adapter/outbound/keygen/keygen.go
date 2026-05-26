// Package keygen creates RSA keypairs for ActivityPub actors. Each local
// account owns a 2048-bit keypair, used to sign outbound activities. We
// generate the key once at account creation and persist both halves; the
// private half is stored as-is at M1, with AES-at-rest deferred to M4.
package keygen

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
)

const KeyBits = 2048

type Pair struct {
	PrivatePEM string
	PublicPEM  string
}

func GenerateRSA() (Pair, error) {
	priv, err := rsa.GenerateKey(rand.Reader, KeyBits)
	if err != nil {
		return Pair{}, fmt.Errorf("rsa.GenerateKey: %w", err)
	}
	privDER := x509.MarshalPKCS1PrivateKey(priv)
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return Pair{}, fmt.Errorf("marshal public: %w", err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: privDER})
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	return Pair{PrivatePEM: string(privPEM), PublicPEM: string(pubPEM)}, nil
}
