# plaza-service Helm chart

One chart, many values. Each Plaza microservice gets its own
`deploy/envs/<env>/values/<svc>.yaml` overlay.

## Render

```bash
helm template post-svc deploy/charts/plaza-service \
  -f deploy/envs/dev/values/post-svc.yaml
```

## Resources installed per service

| Resource | When |
| --- | --- |
| `Deployment` | always |
| `Service` (ClusterIP) | always |
| `HorizontalPodAutoscaler` | `hpa.enabled: true` |
| `PodDisruptionBudget` | `podDisruptionBudget.enabled: true` |
| `ServiceMonitor` (Prom Operator) | `serviceMonitor.enabled: true` |
| `DestinationRule` (Istio) | `istio.destinationRule.enabled: true` |
| `VirtualService` (Istio) | `istio.virtualService.enabled: true` |

## Conventions

- Container runs as non-root (uid 65532), read-only rootfs, all caps dropped
- Image tag defaults to `Chart.AppVersion` — overlays pin per env
- All services consume `Secret/plaza-shared` for PG/Redis/NATS/JWT
- `PLAZA_OTEL_EXPORTER_OTLP_ENDPOINT` is injected pointing to the in-cluster OTel Collector
- Trafic policy in `DestinationRule` provides circuit-breaker + connection caps

## Why not one chart per service?

Tried it. Six near-identical charts diverge over time, drift bugs are easy to
miss, and Helm chart bumps require touching every repo. One template + per-svc
values keeps diffs reviewable and ensures consistency.
