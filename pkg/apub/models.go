// Package apub contains the minimal ActivityPub JSON-LD models Plaza needs
// for interop. We deliberately do NOT do full JSON-LD expansion — instead
// we read the fields we need and ignore the rest, matching how Mastodon
// and Pleroma behave in practice.
package apub

import "time"

const (
	ContextActivityStreams = "https://www.w3.org/ns/activitystreams"
	ContextSecurity        = "https://w3id.org/security/v1"

	ContentTypeAS     = "application/activity+json"
	ContentTypeLDJSON = `application/ld+json; profile="https://www.w3.org/ns/activitystreams"`

	PublicCollection = "https://www.w3.org/ns/activitystreams#Public"
)

type WebFinger struct {
	Subject string          `json:"subject"`
	Links   []WebFingerLink `json:"links"`
}

type WebFingerLink struct {
	Rel  string `json:"rel"`
	Type string `json:"type,omitempty"`
	Href string `json:"href,omitempty"`
}

type Actor struct {
	Context           []any     `json:"@context"`
	ID                string    `json:"id"`
	Type              string    `json:"type"`
	PreferredUsername string    `json:"preferredUsername"`
	Name              string    `json:"name,omitempty"`
	Summary           string    `json:"summary,omitempty"`
	Inbox             string    `json:"inbox"`
	Outbox            string    `json:"outbox"`
	Followers         string    `json:"followers"`
	Following         string    `json:"following"`
	Endpoints         Endpoints `json:"endpoints"`
	PublicKey         PublicKey `json:"publicKey"`
	Icon              *Image    `json:"icon,omitempty"`
}

type Endpoints struct {
	SharedInbox string `json:"sharedInbox"`
}

type PublicKey struct {
	ID           string `json:"id"`
	Owner        string `json:"owner"`
	PublicKeyPEM string `json:"publicKeyPem"`
}

type Image struct {
	Type      string `json:"type"`
	MediaType string `json:"mediaType,omitempty"`
	URL       string `json:"url"`
}

// Activity is the polymorphic envelope used for Create/Follow/Accept/Like/
// Announce/Undo/Delete. Object can be a string IRI or a nested JSON object
// — callers decide based on Type.
type Activity struct {
	Context   any       `json:"@context,omitempty"`
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Actor     string    `json:"actor"`
	Published time.Time `json:"published,omitempty"`
	To        []string  `json:"to,omitempty"`
	CC        []string  `json:"cc,omitempty"`
	Object    any       `json:"object"` // string IRI or nested object
}

// Note represents a microblog post (Mastodon "status").
type Note struct {
	Type         string    `json:"type"` // "Note"
	ID           string    `json:"id"`
	AttributedTo string    `json:"attributedTo"`
	Content      string    `json:"content"`
	Published   time.Time  `json:"published"`
	To           []string  `json:"to"`
	CC           []string  `json:"cc,omitempty"`
	InReplyTo    string    `json:"inReplyTo,omitempty"`
	Sensitive    bool      `json:"sensitive,omitempty"`
}

// Tombstone replaces a deleted Note in responses.
type Tombstone struct {
	Type    string `json:"type"`        // "Tombstone"
	ID      string `json:"id"`
	Deleted string `json:"deleted,omitempty"`
}
