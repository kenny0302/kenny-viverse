# Runbook: POST /api/v1/posts p99 latency breach

**SLO**: p99 < 300ms for `post-svc.CreatePost`.

## Symptoms

- Grafana panel "post-svc — Create latency" red
- Alert `PostCreateLatencyHigh` paged

## Quick diagnostics

```bash
# 1. Which span is slow?
# Open Jaeger → service=post-svc → operation=CreatePost → sort by duration

# 2. PG-side?
kubectl -n plaza-data exec -ti postgres-0 -- psql -U plaza -c \
  "SELECT query, calls, mean_exec_time FROM pg_stat_statements
    WHERE query ILIKE '%posts%'
    ORDER BY mean_exec_time DESC LIMIT 5;"

# 3. Outbox backlog?
kubectl -n plaza-data exec -ti postgres-0 -- psql -U plaza -c \
  "SELECT status, count(*) FROM outbox GROUP BY status;"

# 4. pprof a hot pod
kubectl -n plaza-app port-forward $(kubectl -n plaza-app get pod -l app.kubernetes.io/name=post-svc -o name | head -1) 6060:6060
go tool pprof -seconds 30 http://localhost:6060/debug/pprof/profile
```

## Common causes & fixes

| Cause | Sign | Fix |
| --- | --- | --- |
| Outbox table large + no vacuum | `outbox` row count >>1M; PG span dominates | Manual `VACUUM ANALYZE outbox`; ensure `outbox_pending` partial idx is used |
| HPA stuck on min | CPU saturation alongside latency | Bump `hpa.maxReplicas` in values overlay |
| PG connection pool exhausted | acquire-conn span > total query time | Bump `MaxConns`; investigate slow queries holding connections |
| Tracing exporter blocking | OTel collector down → spans buffered → memory pressure | Restart collector; consider sampling ratio drop |
| Hot row contention on `outbox` | row-lock waits in pg | Move outbox-relay polling to less frequent + larger batch |

## Validation after fix

- Run `k6 run -e BASE_URL=... test/k6/write-load.js` for 5 min
- Confirm p99 < 300ms on the dashboard

## Add to retrospective

If outbox patterns caused the incident, update ADR-001 with the lesson.
