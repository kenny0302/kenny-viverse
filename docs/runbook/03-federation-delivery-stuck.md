# Runbook: federation_deliveries pending pile-up

**SLO**: 95% of outbound deliveries complete in < 30s.

## Symptoms

- Grafana panel "Federation — delivery age p95" rising
- Mastodon admins from peer instances DMing "we're not seeing your posts"

## Quick diagnostics

```bash
# 1. Pending rows by age
kubectl -n plaza-data exec -ti postgres-0 -- psql -U plaza -c \
  "SELECT status, count(*),
          min(created_at) AS oldest,
          max(attempts)   AS worst_attempts
     FROM federation_deliveries
    GROUP BY status;"

# 2. Top failing remotes
kubectl -n plaza-data exec -ti postgres-0 -- psql -U plaza -c \
  "SELECT split_part(target_inbox,'/',3) AS host,
          count(*) FILTER (WHERE status='pending') AS pending,
          count(*) FILTER (WHERE status='failed') AS failed,
          max(http_status) AS last_http
     FROM federation_deliveries
    WHERE created_at > now() - interval '1 hour'
    GROUP BY host
    ORDER BY pending DESC LIMIT 10;"

# 3. Worker actually running?
kubectl -n plaza-app logs -l app.kubernetes.io/name=federation-svc --tail=200 | grep -E "deliver|claim"
```

## Decision matrix

| Symptom | Likely cause | Action |
| --- | --- | --- |
| All hosts pending | Workers stuck or pod scaled to 0 | Check pod count; check logs for fatal |
| One host pending, others fine | Remote down / blocked us | Let backoff run; consider DLQ after max attempts |
| All hosts 4xx | Our signature broken | Rotate key? Check actor private_key_pem; verify HTTP Signature header on a sample request |
| Slow but progressing | Backoff multiplier too aggressive | Tune `DELIVERY_POLL_EVERY` / `DELIVERY_WORKERS` |

## Move stuck items out of the queue

```sql
-- Mark old failed-but-marked-pending rows as dropped for manual review.
UPDATE federation_deliveries
   SET status='dropped'
 WHERE status='pending'
   AND attempts >= 8
   AND created_at < now() - interval '24 hours';
```

## Validate

After the fix, the pending count should fall back to single digits within 5 minutes.
