# Runbook: Home timeline fanout lag

**Indicator**: posts taking > 5s to appear in followers' home timelines.

## Quick diagnostics

```bash
# 1. NATS consumer lag for timeline-svc
kubectl -n plaza-app exec -ti $(kubectl -n plaza-app get pod -l app.kubernetes.io/name=nats -o name | head -1) -- \
  nats consumer info PLAZA_EVENTS timeline-svc

# Look for "Num Pending" and "Last Delivery"

# 2. Redis memory + ops
kubectl -n plaza-data exec -ti redis-0 -- redis-cli INFO memory
kubectl -n plaza-data exec -ti redis-0 -- redis-cli INFO commandstats | grep -E "zadd|zrem"

# 3. Big fanout victims (timeline-svc Big O is O(followers per post))
kubectl -n plaza-data exec -ti postgres-0 -- psql -U plaza -c \
  "SELECT followee_id, count(*)
     FROM follows
    WHERE follower_kind='local' AND state='accepted'
    GROUP BY followee_id
    ORDER BY count(*) DESC LIMIT 10;"
```

## Decision matrix

| Symptom | Likely cause | Action |
| --- | --- | --- |
| NATS pending growing | timeline-svc throughput too low | Bump replicas; check Redis latency |
| Redis CPU pegged | Single-key contention (one hot publisher with huge fanout) | Shard ZSET writes; consider switching that user to pull-mode (ADR-005) |
| OOMKilled timeline-svc | Bulk ZADD goroutine fanout not bounded | Add bounded worker pool |
| Redis evicting timeline keys | `maxmemory-policy` too aggressive | Confirm `tl:*` is not in eviction namespace; move cache LRU to a separate DB |

## Recovery: rebuild a home timeline

If a user's home is corrupted, rebuild from their followees' user-timelines:

```bash
kubectl -n plaza-app exec -ti $(kubectl -n plaza-app get pod -l app.kubernetes.io/name=timeline-svc -o name | head -1) -- \
  /app rebuild-home --account-id=12345
```
> Note: the rebuild CLI is a stretch task — implement in M5+; for now,
> use Redis CLI to `DEL tl:home:<id>`; next read forces a PG-backed rebuild.
