# ADR-007: federation-svc 共享 PG 直接讀寫 accounts/posts

| 欄位 | 值 |
| --- | --- |
| Status | Accepted |
| Date | 2026-05-27 |
| Deciders | Kenny |

## Context

federation-svc 需要：

1. **讀** `accounts` 取得本地 actor 的 RSA private key 來簽 outbound activity，以及 public key + bio 來組 Actor doc / WebFinger
2. **讀** `posts` (origin=local) 來組 Create.Note activity
3. **寫** `posts` (origin=remote) 來儲存外部站台寄來的貼文
4. **讀寫** 自己擁有的表：`remote_actors`、`federation_deliveries`、`inbox_processed`

純微服務原則會要求 federation-svc 透過 gRPC 對 auth-svc / post-svc 做這些操作 — 不直接碰別人的表。但這帶來大量 boilerplate（GetAccountKeys、IngestRemotePost、FindPostByID...），而且效能上明顯比直接 SQL 差。

## Decision

採用 **「Shared identity / append-only tables」** 模式：

- `accounts` 與 `posts` 被視為「identity-shaped / event-shaped」表，允許其他 service **讀取**
- 寫入 `posts` 仍要走 `post-svc`（包含原本 transactional outbox 的保證）— federation-svc 透過 gRPC 呼叫 `post-svc.IngestRemotePost`（M3.5 補上）
- federation-svc 直接擁有並讀寫 `remote_actors`、`federation_deliveries`、`inbox_processed`
- 兩個 service 共用同一 `pgxpool`，但有自己的 schema migration 切面

## Alternatives Considered

| 選項 | Pros | Cons | 為何不選 |
| --- | --- | --- | --- |
| **共享讀** | 簡單；效能好；對 portfolio scope 合理 | 違反嚴格的 single-owner 原則；schema 演進需協調 | ✅ 選用 |
| 全部走 gRPC | 嚴格 service boundary | 大量 boilerplate；效能差；對 side project 過度設計 | 不划算 |
| 為 federation 拆獨立 DB | 完全隔離 | accounts/posts 要雙寫；同步成本巨大 | scope 不需要 |

## Consequences

**正面**
- federation-svc 啟動快、發 Actor doc 一個 query 就好
- 不會為了 RSA 私鑰另外建一個 gRPC RPC（敏感資料還是少傳越好，但這裡用內部 mTLS 也可）

**負面**
- 任何 `accounts` schema 變更要記得讓 federation-svc 跟著升級
- 未來真要拆分 DB 時，這個耦合要先解開

**中性**
- 寫入仍走擁有者 service — 一致性保證未削弱

## Links

- [SDD §5.5](../SDD.md) federation-svc 職責
- [SDD §6.1](../SDD.md) PG schema
