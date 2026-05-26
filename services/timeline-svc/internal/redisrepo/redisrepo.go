// Package redisrepo holds Redis ZSET operations for timeline storage.
// Key layout follows SDD §6.2.
package redisrepo

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type Repo struct {
	rc      *redis.Client
	homeCap int64
}

func New(rc *redis.Client, homeCap int64) *Repo {
	if homeCap <= 0 {
		homeCap = 1000
	}
	return &Repo{rc: rc, homeCap: homeCap}
}

func homeKey(accountID int64) string   { return fmt.Sprintf("tl:home:%d", accountID) }
func userKey(actorID int64) string     { return fmt.Sprintf("tl:user:%d", actorID) }
const publicKey = "tl:public:local"

// AddToHome adds a post to a follower's home timeline and trims to homeCap.
func (r *Repo) AddToHome(ctx context.Context, accountID, postID int64, ts time.Time) error {
	pipe := r.rc.TxPipeline()
	pipe.ZAdd(ctx, homeKey(accountID), redis.Z{Score: float64(ts.UnixMilli()), Member: postID})
	pipe.ZRemRangeByRank(ctx, homeKey(accountID), 0, -(r.homeCap + 1))
	_, err := pipe.Exec(ctx)
	return err
}

// AddBulkToHomes is a convenience for the fan-out worker.
func (r *Repo) AddBulkToHomes(ctx context.Context, accountIDs []int64, postID int64, ts time.Time) error {
	if len(accountIDs) == 0 {
		return nil
	}
	pipe := r.rc.Pipeline()
	score := float64(ts.UnixMilli())
	for _, aid := range accountIDs {
		k := homeKey(aid)
		pipe.ZAdd(ctx, k, redis.Z{Score: score, Member: postID})
		pipe.ZRemRangeByRank(ctx, k, 0, -(r.homeCap + 1))
	}
	_, err := pipe.Exec(ctx)
	return err
}

// AddToUser keeps a per-author cached ZSET for fast user-timeline reads.
func (r *Repo) AddToUser(ctx context.Context, actorID, postID int64, ts time.Time) error {
	k := userKey(actorID)
	pipe := r.rc.TxPipeline()
	pipe.ZAdd(ctx, k, redis.Z{Score: float64(ts.UnixMilli()), Member: postID})
	pipe.ZRemRangeByRank(ctx, k, 0, -201) // keep 200 per user
	pipe.Expire(ctx, k, 7*24*time.Hour)
	_, err := pipe.Exec(ctx)
	return err
}

func (r *Repo) AddToPublic(ctx context.Context, postID int64, ts time.Time) error {
	pipe := r.rc.TxPipeline()
	pipe.ZAdd(ctx, publicKey, redis.Z{Score: float64(ts.UnixMilli()), Member: postID})
	pipe.ZRemRangeByRank(ctx, publicKey, 0, -5001)
	_, err := pipe.Exec(ctx)
	return err
}

// RemoveFromAll evicts a post from every timeline ZSET (best-effort: only the
// indexes we own can be cleaned without a scan).
func (r *Repo) RemoveFromUser(ctx context.Context, actorID, postID int64) error {
	return r.rc.ZRem(ctx, userKey(actorID), postID).Err()
}

func (r *Repo) RemoveFromPublic(ctx context.Context, postID int64) error {
	return r.rc.ZRem(ctx, publicKey, postID).Err()
}

// GetHome returns post IDs in descending time order, optionally before `cursor`.
func (r *Repo) GetHome(ctx context.Context, accountID, limit int64, before time.Time) ([]int64, error) {
	return r.zRange(ctx, homeKey(accountID), limit, before)
}

func (r *Repo) GetUser(ctx context.Context, actorID, limit int64, before time.Time) ([]int64, error) {
	return r.zRange(ctx, userKey(actorID), limit, before)
}

func (r *Repo) GetPublic(ctx context.Context, limit int64, before time.Time) ([]int64, error) {
	return r.zRange(ctx, publicKey, limit, before)
}

func (r *Repo) zRange(ctx context.Context, key string, limit int64, before time.Time) ([]int64, error) {
	maxScore := "+inf"
	if !before.IsZero() {
		maxScore = "(" + strconv.FormatInt(before.UnixMilli(), 10) // exclusive
	}
	opt := &redis.ZRangeBy{Min: "-inf", Max: maxScore, Count: limit}
	members, err := r.rc.ZRevRangeByScore(ctx, key, opt).Result()
	if err != nil {
		return nil, err
	}
	out := make([]int64, 0, len(members))
	for _, m := range members {
		id, err := strconv.ParseInt(m, 10, 64)
		if err != nil {
			continue
		}
		out = append(out, id)
	}
	return out, nil
}

// Exists reports whether a key already has entries. Used to decide whether
// to rebuild from PG on cache miss.
func (r *Repo) Exists(ctx context.Context, accountID int64) (bool, error) {
	n, err := r.rc.Exists(ctx, homeKey(accountID)).Result()
	return n > 0, err
}
