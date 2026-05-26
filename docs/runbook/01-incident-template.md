# Runbook: Incident Response Template

> Copy this file for every new incident: `runbook/INC-<date>-<short>.md`.

## Quick triage (5 min)

1. **Where**: Grafana → "Plaza SLO" dashboard. Which SLI is red?
2. **When**: scroll back; sudden vs slow burn?
3. **Scope**: single service or mesh-wide? `kubectl -n plaza-app get pods` — any CrashLoopBackOff / OOMKilled?
4. **Blast radius**:
   - Read SLO breached? users can't view timeline → high impact
   - Write SLO breached? posting fails → high impact
   - Federation delivery lag? outbound only → users still see local content
5. **Search trace**: Jaeger → narrow by service + error tag. Pick the slowest trace; what span dominates?

## Common scenarios

See:
- [02-post-create-latency.md](02-post-create-latency.md)
- [03-federation-delivery-stuck.md](03-federation-delivery-stuck.md)
- [04-timeline-fanout-lag.md](04-timeline-fanout-lag.md)

## During incident

- **Comms**: post in `#plaza-incidents` slack with `[INC-<id>] <one-line>`. Update every 15 min.
- **No silent fixes**: every action goes into the runbook live (commit at the end).
- **Rollback bias**: if a recent deploy correlates, ArgoCD app history → `Rollback` first; investigate in dev.

## Post-incident (within 48h)

Fill in:
- Timeline (UTC)
- Root cause
- Contributing factors
- What worked / what didn't
- Action items with owners + due dates → linked issues

Mark Grafana annotation on the dashboard window so future incidents see the historical context.
