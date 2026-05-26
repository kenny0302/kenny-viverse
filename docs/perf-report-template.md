# Perf Report — <date>

> Template for documenting a load-test pass and any optimisation iterations.
> See M5 milestone definition.

## Environment

| | |
| --- | --- |
| Cluster | kind / dev EKS / etc. |
| Plaza version (git SHA) | |
| PG | 16.x, `t3.medium` |
| Redis | 7.x, `cache.t4g.small` |
| NATS | 2.10.x, JetStream file storage |
| api-gateway / post-svc / timeline-svc / etc replicas | |
| k6 runner | local / loadrunner pod |

## Test plan

| Test | Script | Duration | Target |
| --- | --- | --- | --- |
| Smoke | `test/k6/smoke.js` | 30s | all green |
| Write | `test/k6/write-load.js` | 30 min | 50 TPS p99 < 300ms |
| Read | `test/k6/read-load.js` | 20 min | 500 RPS p99 < 150ms |

## Results

### Smoke
- [ ] ✅ / ❌
- Notes:

### Write load

| Metric | Target | Observed | Pass? |
| --- | --- | --- | --- |
| p50 | < 30ms | | |
| p95 | < 150ms | | |
| p99 | < 300ms | | |
| Sustained TPS | 50 | | |
| Error rate | < 1% | | |
| Outbox pending peak | < 1000 | | |

### Read load

| Metric | Target | Observed | Pass? |
| --- | --- | --- | --- |
| p50 (home) | < 20ms | | |
| p95 (home) | < 80ms | | |
| p99 (home) | < 150ms | | |
| Sustained RPS | 500 | | |
| Redis CPU peak | < 70% | | |
| timeline-svc CPU peak | < 70% | | |

## pprof / trace highlights

> Drop screenshots or text excerpts of pprof flame graphs + Jaeger spans here.

- Top 3 CPU consumers under write load:
  1.
  2.
  3.
- Top 3 latency contributors in slowest trace:
  1.
  2.
  3.

## Iterations

| # | Change | Result | Diff |
| --- | --- | --- | --- |
| 1 | (baseline) | | |
| 2 | | | |

## Conclusions

- Met SLO?
- Bottlenecks identified
- Action items (link to issues or ADRs)
- What we'd do differently next time
