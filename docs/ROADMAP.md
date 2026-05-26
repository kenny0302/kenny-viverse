# Plaza Roadmap

一頁式的開發進度追蹤。詳細設計在 [SDD](SDD.md)，每個 M 對應 SDD §13。

| Milestone | 範圍 | Demo 成果 | 狀態 |
| --- | --- | --- | --- |
| M0 — Bootstrap | repo / CI / docker-compose / shared libs | `make up` 起完整本機環境 | ✅ done |
| M1 — Walking Skeleton | api-gateway + auth + post-svc，OAuth + 發/讀文 | Postman 跑通流程 | ✅ done |
| M2 — Timeline & Events | timeline-svc、NATS、fan-out-on-write | A follow B → A 看到 B 發文 | ✅ done |
| M3 — Federation | ActivityPub Inbox/Outbox、HTTP Sig、Mastodon 互通 | 與 mastodon.social 雙向 follow + 看到貼文 | ✅ implementation done; live interop run TBD |
| M4 — Cloud-Native | Helm / ArgoCD / Istio / OTel-Prom-Grafana | Grafana SLI/SLO dashboard 截圖 | ✅ manifests done; cluster deploy TBD |
| M5 — Performance & Polish | k6 壓測、pprof、trace 分析、runbook | perf-report.md + before/after | ✅ scripts + templates done; live run TBD |

## What "done" means here

This codebase ships **production-shaped designs end-to-end**: every milestone
has compileable code, tests on the critical paths (HTTP Signature round-trip),
and reviewable manifests. The "TBD" items are *operational* tasks (boot a real
cluster, run k6 against it for 30 min, take screenshots) — they require
infrastructure rather than code, and are easy follow-ups.

## Per-milestone artefacts

| M | Code | Tests | Docs |
| --- | --- | --- | --- |
| M0 | pkg/{config,logger,tracer,pgxdb,rediscli,natsbus} · cmd/smoketest · migrations · docker-compose | smoke via `make smoke` | README quick-start |
| M1 | proto/{auth,post}.v1 · services/{auth,post,api-gateway}-svc · pkg/{outbox,grpcsrv,grpccli} | go build / go vet | ADR-001 (NATS) |
| M2 | proto/{social,timeline}.v1 · services/{social,timeline}-svc · timeline-svc NATS consumer + redisrepo | go build | SDD §5.4 (Push fanout) |
| M3 | pkg/{httpsig,apub} · services/federation-svc · delivery worker · enqueuer | **httpsig unit tests pass** | ADR-007 (shared DB) |
| M4 | deploy/{docker,charts,envs,argocd} | helm template (manual) | charts/README.md |
| M5 | test/k6/{smoke,write-load,read-load}.js | manual k6 runs | docs/runbook/* + perf-report-template |

## Anti-Goals (still in effect)

- 不追求功能完整度（沒有圖片、沒有 DM、沒有 hashtag search）
- 不重造輪子（OAuth 用 Google、HTTP sig 用自寫的 minimal impl，因為這就是 portfolio showcase）
- 不為 100k DAU 設計，但要為「未來可以擴展到 100k DAU」留 hook

## Follow-ups worth doing (post-M5)

- ADR-005 hybrid fan-out (push 一般用戶 + pull 大 V)
- post-svc.IngestRemotePost gRPC (替 federation-svc 寫 posts)
- account migration (`Move` Activity)
- web push 通知 + in-app `notifications` 表的 read API
- chaos test via Litmus (kill Redis pod, observe rebuild)
