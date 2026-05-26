package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"go.uber.org/zap"

	"github.com/kenny0302/plaza/services/federation-svc/internal/repo"
)

// Enqueuer consumes domain events from NATS and turns them into
// federation_deliveries rows (one per recipient inbox).
type Enqueuer struct {
	js   jetstream.JetStream
	repo *repo.Repo
	log  *zap.Logger
}

func NewEnqueuer(js jetstream.JetStream, r *repo.Repo, log *zap.Logger) *Enqueuer {
	return &Enqueuer{js: js, repo: r, log: log}
}

type postCreatedEvt struct {
	Post struct {
		ID         int64     `json:"id"`
		ActivityID string    `json:"activity_id"`
		ActorKind  string    `json:"actor_kind"`
		ActorID    int64     `json:"actor_id"`
		Content    string    `json:"content"`
		Visibility string    `json:"visibility"`
		ReplyToID  *int64    `json:"reply_to_id,omitempty"`
		CreatedAt  time.Time `json:"created_at"`
	} `json:"post"`
}

func (e *Enqueuer) Run(ctx context.Context) error {
	stream, err := e.js.Stream(ctx, "PLAZA_EVENTS")
	if err != nil {
		return fmt.Errorf("get stream: %w", err)
	}
	cons, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable:        "federation-svc-outbound",
		Description:    "Builds outbound Activities for federation",
		AckPolicy:      jetstream.AckExplicitPolicy,
		AckWait:        30 * time.Second,
		MaxDeliver:     5,
		FilterSubjects: []string{"post.created.v1"},
	})
	if err != nil {
		return fmt.Errorf("create consumer: %w", err)
	}
	iter, err := cons.Messages(jetstream.PullMaxMessages(32))
	if err != nil {
		return fmt.Errorf("pull: %w", err)
	}
	defer iter.Stop()
	e.log.Info("federation outbound enqueuer started")

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		msg, err := iter.Next()
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, jetstream.ErrMsgIteratorClosed) {
				return nil
			}
			e.log.Error("next msg", zap.Error(err))
			continue
		}
		e.handle(ctx, msg)
	}
}

func (e *Enqueuer) handle(ctx context.Context, msg jetstream.Msg) {
	var evt postCreatedEvt
	if err := json.Unmarshal(msg.Data(), &evt); err != nil {
		e.log.Error("decode post.created", zap.Error(err))
		_ = msg.Term()
		return
	}
	if evt.Post.ActorKind != "local" || evt.Post.Visibility == "followers" {
		// Remote-origin posts are not federated out; followers-only handling deferred.
		_ = msg.Ack()
		return
	}
	post, err := e.repo.FindLocalPostByID(ctx, evt.Post.ID)
	if err != nil {
		e.log.Error("find local post", zap.Error(err))
		_ = msg.Nak()
		return
	}

	actorURI := actorURIFromActivityID(post.ActivityID)
	if actorURI == "" {
		// Fallback: derive from BASE_URL + username. The activity_id format
		// is `<base>/posts/<ulid>` so we need to use the actor's username
		// instead. Look it up directly.
		la, err := e.repo.FindLocalActorByUsername(ctx, post.Username)
		if err == nil {
			actorURI = baseFromActivityID(post.ActivityID) + "/users/" + la.Username
		}
	}

	body, err := BuildCreateNote(actorURI, post.ActivityID, post.Content, post.CreatedAt, "")
	if err != nil {
		e.log.Error("build create", zap.Error(err))
		_ = msg.Nak()
		return
	}

	targets, err := e.repo.RemoteFollowersOf(ctx, post.ActorID)
	if err != nil {
		e.log.Error("remote followers", zap.Error(err))
		_ = msg.Nak()
		return
	}
	// Dedupe by sharedInbox / inbox.
	seen := make(map[string]struct{}, len(targets))
	for _, t := range targets {
		inbox := t.Inbox
		if t.SharedInbox != "" {
			inbox = t.SharedInbox
		}
		if _, ok := seen[inbox]; ok {
			continue
		}
		seen[inbox] = struct{}{}
		err := e.repo.EnqueueDelivery(ctx, repo.Delivery{
			ActivityID:   post.ActivityID + "/activity",
			ActivityType: "Create",
			ActorURI:     actorURI,
			TargetInbox:  inbox,
			Body:         body,
		})
		if err != nil {
			e.log.Error("enqueue delivery", zap.Error(err))
		}
	}
	e.log.Info("queued federation delivery",
		zap.Int64("post", post.ID),
		zap.Int("targets", len(seen)),
	)
	_ = msg.Ack()
}

// activity_id is "<base>/posts/<ulid>" — derive the actor URI by replacing
// "posts" with "users" and the ulid with the username. Since we can't get
// the username from the activity_id alone, this is best-effort; callers must
// fall back to a direct lookup.
func actorURIFromActivityID(_ string) string { return "" }

func baseFromActivityID(actID string) string {
	const seg = "/posts/"
	for i := 0; i+len(seg) <= len(actID); i++ {
		if actID[i:i+len(seg)] == seg {
			return actID[:i]
		}
	}
	return ""
}
