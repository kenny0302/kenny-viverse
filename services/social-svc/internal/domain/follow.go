package domain

import "errors"

const (
	KindLocal  = "local"
	KindRemote = "remote"

	StatePending  = "pending"
	StateAccepted = "accepted"
)

var (
	ErrInvalidKind     = errors.New("invalid kind")
	ErrSelfFollow      = errors.New("cannot follow self")
	ErrFollowNotFound  = errors.New("follow not found")
)

func ValidKind(s string) bool { return s == KindLocal || s == KindRemote }
