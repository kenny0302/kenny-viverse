package domain

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	ErrAccountNotFound = errors.New("account not found")
	ErrInvalidUsername = errors.New("invalid username")
	ErrInvalidEmail    = errors.New("invalid email")
)

var usernameRE = regexp.MustCompile(`^[a-z0-9_]{3,30}$`)

type Account struct {
	ID            int64
	Username      string
	Email         string
	DisplayName   string
	Bio           string
	AvatarURL     string
	PrivateKeyPEM string
	PublicKeyPEM  string
	CreatedAt     time.Time
}

func ValidateUsername(s string) error {
	if !usernameRE.MatchString(s) {
		return ErrInvalidUsername
	}
	return nil
}

func ValidateEmail(s string) error {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "@") || len(s) < 5 {
		return ErrInvalidEmail
	}
	return nil
}
