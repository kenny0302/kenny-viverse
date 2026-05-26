// Package natsconsumer subscribes to domain events and drives the timeline
// use case. Uses a durable JetStream consumer with explicit ack so retry is
// automatic and progress survives restarts.
package natsconsumer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"go.uber.org/zap"

	"github.com/kenny0302/plaza/services/timeline-svc/internal/usecase"
)

type postCreated struct {
	Post struct {
		ID         int64     `json:"id"`
		ActorKind  string    `json:"actor_kind"`
		ActorID    int64     `json:"actor_id"`
		Visibility string    `json:"visibility"`
		CreatedAt  time.Time `json:"created_at"`
	} `json:"post"`
}

type followed struct {
	FollowerKind string `json:"follower_kind"`
	FollowerID   int64  `json:"follower_id"`
	FolloweeKind string `json:"followee_kind"`
	FolloweeID   int64  `json:"followee_id"`
	State        string `json:"state"`
}

type Consumer struct {
	js   jetstream.JetStream
	svc  *usecase.Service
	log  *zap.Logger
}

func New(js jetstream.JetStream, svc *usecase.Service, log *zap.Logger) *Consumer {
	return &Consumer{js: js, svc: svc, log: log}
}

func (c *Consumer) Run(ctx context.Context) error {
	stream, err := c.js.Stream(ctx, "PLAZA_EVENTS")
	if err != nil {
		return fmt.Errorf("get stream: %w", err)
	}
	cons, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable:        "timeline-svc",
		Description:    "Drives Redis ZSET fanout for home/user/public timelines",
		AckPolicy:      jetstream.AckExplicitPolicy,
		AckWait:        30 * time.Second,
		MaxDeliver:     5,
		FilterSubjects: []string{"post.created.v1", "post.deleted.v1", "social.followed.v1"},
		ReplayPolicy:   jetstream.ReplayInstantPolicy,
	})
	if err != nil {
		return fmt.Errorf("create consumer: %w", err)
	}

	iter, err := cons.Messages(jetstream.PullMaxMessages(64), jetstream.PullExpiry(5*time.Second))
	if err != nil {
		return fmt.Errorf("pull: %w", err)
	}
	defer iter.Stop()
	c.log.Info("timeline consumer started")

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
			c.log.Error("next msg", zap.Error(err))
			continue
		}
		c.handle(ctx, msg)
	}
}

func (c *Consumer) handle(ctx context.Context, msg jetstream.Msg) {
	subject := msg.Subject()
	switch subject {
	case "post.created.v1":
		var evt postCreated
		if err := json.Unmarshal(msg.Data(), &evt); err != nil {
			c.log.Error("decode post.created", zap.Error(err))
			_ = msg.Term()
			return
		}
		if err := c.svc.OnPostCreated(ctx, evt.Post.ID, evt.Post.ActorKind, evt.Post.ActorID, evt.Post.Visibility, evt.Post.CreatedAt); err != nil {
			c.log.Error("fanout", zap.Int64("post", evt.Post.ID), zap.Error(err))
			_ = msg.Nak()
			return
		}
	case "social.followed.v1":
		var evt followed
		if err := json.Unmarshal(msg.Data(), &evt); err != nil {
			c.log.Error("decode social.followed", zap.Error(err))
			_ = msg.Term()
			return
		}
		if err := c.svc.OnFollowed(ctx, evt.FollowerKind, evt.FollowerID, evt.FolloweeKind, evt.FolloweeID, evt.State); err != nil {
			c.log.Error("seed home", zap.Error(err))
			_ = msg.Nak()
			return
		}
	default:
		c.log.Debug("unhandled subject", zap.String("subject", subject))
	}
	_ = msg.Ack()
}
