// Package usecase implements timeline operations:
//
//   - OnPostCreated: fan out one new post to all followers' home timelines
//     plus add it to the author's user timeline and (if public + local) the
//     public timeline.
//   - GetHome / GetUser / GetPublic: read from Redis, hydrate via post-svc.
//
// Hydration uses BatchGetPosts in one round-trip rather than N gets.
package usecase

import (
	"context"
	"fmt"
	"time"

	postv1 "github.com/kenny0302/plaza/gen/plaza/post/v1"
	socialv1 "github.com/kenny0302/plaza/gen/plaza/social/v1"
	"github.com/kenny0302/plaza/services/timeline-svc/internal/redisrepo"

	"go.uber.org/zap"
)

type Service struct {
	rr     *redisrepo.Repo
	social socialv1.SocialServiceClient
	posts  postv1.PostServiceClient
	log    *zap.Logger
}

func NewService(rr *redisrepo.Repo, social socialv1.SocialServiceClient, posts postv1.PostServiceClient, log *zap.Logger) *Service {
	return &Service{rr: rr, social: social, posts: posts, log: log}
}

// OnPostCreated fans out one post.
func (s *Service) OnPostCreated(ctx context.Context, postID int64, actorKind string, actorID int64, visibility string, createdAt time.Time) error {
	// Author's own user timeline (only for local authors — remote posts are
	// indexed by federation-svc separately if needed).
	if actorKind == "local" {
		if err := s.rr.AddToUser(ctx, actorID, postID, createdAt); err != nil {
			return fmt.Errorf("user-tl: %w", err)
		}
		if visibility == "public" {
			if err := s.rr.AddToPublic(ctx, postID, createdAt); err != nil {
				return fmt.Errorf("public-tl: %w", err)
			}
		}
	}

	// Fan out to followers' home timelines (only LOCAL followers — for now).
	resp, err := s.social.ListFollowerIDs(ctx, &socialv1.ListFollowerIDsRequest{
		FolloweeKind: actorKind,
		FolloweeId:   actorID,
		LocalOnly:    true,
	})
	if err != nil {
		return fmt.Errorf("list followers: %w", err)
	}
	followers := resp.GetFollowerAccountIds()
	if len(followers) == 0 {
		return nil
	}
	// Also include the author in their own home (so they see their own posts).
	if actorKind == "local" {
		followers = append(followers, actorID)
	}
	return s.rr.AddBulkToHomes(ctx, followers, postID, createdAt)
}

// OnFollowed: prime the new follower's home timeline with the followee's
// recent posts so they don't see an empty feed.
func (s *Service) OnFollowed(ctx context.Context, followerKind string, followerID int64, followeeKind string, followeeID int64, state string) error {
	if state != "accepted" || followerKind != "local" || followeeKind != "local" {
		return nil // remote / pending: deferred
	}
	// Pull last 50 posts of the followee from post-svc and seed home timeline.
	resp, err := s.posts.ListUserPosts(ctx, &postv1.ListUserPostsRequest{
		ActorId: followeeID, Limit: 50,
	})
	if err != nil {
		return fmt.Errorf("list posts: %w", err)
	}
	for _, p := range resp.GetPosts() {
		if err := s.rr.AddToHome(ctx, followerID, p.GetId(), p.GetCreatedAt().AsTime()); err != nil {
			return fmt.Errorf("seed home: %w", err)
		}
	}
	return nil
}

type Page struct {
	Posts      []*postv1.Post
	HasMore    bool
	NextCursor time.Time
}

func (s *Service) GetHome(ctx context.Context, accountID, limit int64, before time.Time) (Page, error) {
	ids, err := s.rr.GetHome(ctx, accountID, limit+1, before)
	if err != nil {
		return Page{}, err
	}
	return s.hydrate(ctx, ids, limit)
}

func (s *Service) GetUser(ctx context.Context, actorID, limit int64, before time.Time) (Page, error) {
	ids, err := s.rr.GetUser(ctx, actorID, limit+1, before)
	if err != nil {
		return Page{}, err
	}
	if len(ids) == 0 {
		// Cache miss → fallback directly to post-svc.
		resp, err := s.posts.ListUserPosts(ctx, &postv1.ListUserPostsRequest{
			ActorId: actorID, Limit: limit,
		})
		if err != nil {
			return Page{}, err
		}
		return Page{Posts: resp.GetPosts()}, nil
	}
	return s.hydrate(ctx, ids, limit)
}

func (s *Service) GetPublic(ctx context.Context, limit int64, before time.Time) (Page, error) {
	ids, err := s.rr.GetPublic(ctx, limit+1, before)
	if err != nil {
		return Page{}, err
	}
	return s.hydrate(ctx, ids, limit)
}

func (s *Service) hydrate(ctx context.Context, ids []int64, limit int64) (Page, error) {
	hasMore := false
	if int64(len(ids)) > limit {
		ids = ids[:limit]
		hasMore = true
	}
	if len(ids) == 0 {
		return Page{}, nil
	}
	resp, err := s.posts.BatchGetPosts(ctx, &postv1.BatchGetPostsRequest{Ids: ids})
	if err != nil {
		return Page{}, fmt.Errorf("hydrate: %w", err)
	}
	// Preserve the ZSET order (post-svc returns by id order, not chronological).
	byID := make(map[int64]*postv1.Post, len(resp.GetPosts()))
	for _, p := range resp.GetPosts() {
		byID[p.GetId()] = p
	}
	ordered := make([]*postv1.Post, 0, len(ids))
	for _, id := range ids {
		if p, ok := byID[id]; ok {
			ordered = append(ordered, p)
		}
	}
	page := Page{Posts: ordered, HasMore: hasMore}
	if hasMore && len(ordered) > 0 {
		last := ordered[len(ordered)-1]
		page.NextCursor = last.GetCreatedAt().AsTime()
	}
	return page, nil
}
