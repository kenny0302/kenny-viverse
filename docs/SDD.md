# Plaza — System Design Document

| 欄位 | 值 |
| --- | --- |
| 專案 | Plaza (Fediverse 微網誌) |
| 作者 | Kenny Huang |
| 版本 | v0.1 (draft) |
| 最後更新 | 2026-05-26 |
| 狀態 | Design |

---

## 目錄

1. [專案概覽](#1-專案概覽)
2. [Tech Showcase 對應表](#2-tech-showcase-對應表)
3. [需求](#3-需求)
4. [整體架構](#4-整體架構)
5. [服務設計](#5-服務設計)
6. [資料模型](#6-資料模型)
7. [ActivityPub 聯邦設計](#7-activitypub-聯邦設計)
8. [事件設計 (NATS JetStream)](#8-事件設計-nats-jetstream)
9. [核心流程 (Sequence)](#9-核心流程-sequence)
10. [部署架構 (K8s + Istio + Rancher)](#10-部署架構-k8s--istio--rancher)
11. [可觀測性](#11-可觀測性)
12. [安全性](#12-安全性)
13. [開發 Milestone](#13-開發-milestone)
14. [風險與緩解](#14-風險與緩解)
15. [Open Questions](#15-open-questions)

---

## 1. 專案概覽

### 1.1 目標 (Goals)

打造一個小型、可自架的 **ActivityPub 聯邦微網誌**（Mastodon-like，但範圍 << Mastodon），作為 Senior Backend Engineer 的 portfolio。重點不是功能廣度，而是：

- 真實 production-shaped 的工程實踐（observability、SLO、Clean Architecture）
- 展示分散式系統能力（聯邦協定、事件驅動 fanout、cache 一致性）
- 展示 Cloud-Native 操作能力（K8s + Istio + Rancher + GitOps）

### 1.2 範圍 (In-Scope)

| 領域 | 包含 |
| --- | --- |
| 帳號 | OAuth (Google) 登入、Local actor、WebFinger |
| 發文 | 純文字 + 短連結展開、最多 500 字、可選 reply_to |
| 互動 | Follow / Like / Boost (Announce) / Undo |
| Timeline | Home (followee fan-out)、Public (local-only)、User (按時間) |
| 聯邦 | ActivityPub Inbox/Outbox、HTTP Signature、與 Mastodon 互通 |
| 觀測 | RED metrics、distributed tracing、SLI/SLO dashboard |

### 1.3 非目標 (Out-of-Scope)

刻意排除以聚焦：

- 媒體上傳（圖片/影片）→ 增加 storage / CDN 複雜度，與核心 showcase 無關
- 內容審核 / 反垃圾 → 留為未來 ADR 議題
- 行動 App / Web 前端（提供 OpenAPI，前端不在範圍）
- 多伺服器 sharding（單一 region、單一 PG primary 即可）
- E2E 加密 DM（非 ActivityPub 標準範疇）

### 1.4 成功標準

| 維度 | 目標 |
| --- | --- |
| 互通性 | 從 mastodon.social 帳號可成功追蹤 Plaza 上的 user，並收到其發文 |
| 效能 | p99 GET /timeline/home < 150ms（10k followee，cache hit）|
| 容量 | 1 個 cluster 可承載 5k DAU、50 req/s 寫入、500 req/s 讀取 |
| 觀測 | 任一錯誤可在 < 60s 內定位到 service / endpoint / trace |
| 可重現 | `helm install` + `terraform apply` 可在新 cluster 上 30 分鐘內復現環境 |

---

## 2. Tech Showcase 對應表

把履歷上每條技術主張對應到 Plaza 的具體實作，這份表也是 SDD 是否 deliver 的 checklist：

| VIVERSE 經驗 | Plaza 對應實作 |
| --- | --- |
| ActivityPub 聯邦 IM | `federation-svc`：HTTP Signature、Inbox/Outbox、與 Mastodon 互通 |
| NATS event-driven fanout | `post.created` → `timeline-svc` + `notification-svc` + `federation-svc` 三 consumer，JetStream durable subscription |
| Redis ZSET 排行 | Home Timeline 用 ZSET (`tl:home:{user_id}`)；Trending 用 sliding window ZSET |
| Inbox/Outbox 語意 | 寫 PG + outbox 同一交易，relay 進 NATS（at-least-once 保證） |
| OTel + Prometheus + Grafana | 每服務全 trace、RED metrics、SLI/SLO dashboard、Alertmanager 規則 |
| Clean Architecture | 每服務分 `domain` / `usecase` / `adapter`，依賴單向 |
| pprof 效能調校 | Milestone M5 壓測 + pprof report 入 repo |
| AWS EKS / K8s | K8s manifest + Helm chart，Rancher 多 cluster 管理 |
| Terraform | `infra/terraform/` 管 cluster、RDS、ElastiCache |
| 高併發架構 | Fan-out-on-write timeline、Redis 冷熱分層、Istio circuit breaker |
| SLI/SLO 告警 | Prom recording rules + Alertmanager → Slack/Discord |

---

## 3. 需求

### 3.1 功能需求 (Use Cases)

```
UC-1  使用者用 Google 登入 Plaza，自動建立 local actor
UC-2  使用者發文 (POST /api/posts)，貼文寫入 DB 並通知所有追蹤者
UC-3  使用者讀取 home timeline (GET /api/timeline/home)，回傳最新 50 篇
UC-4  使用者追蹤 Plaza 上的另一位 user（Follow Activity）
UC-5  使用者追蹤 Mastodon 上的某 user（跨站 Follow → 對方 Inbox）
UC-6  Mastodon 的 user 追蹤 Plaza 的 user（外部 → Plaza Inbox → Accept）
UC-7  Plaza user 發文後，所有外部追蹤者站台收到 Create Activity
UC-8  使用者按讚 / Boost (Announce) / Unfollow / Unlike
```

### 3.2 非功能需求 (NFR)

| 類別 | SLO | 量測點 |
| --- | --- | --- |
| 可用性 | 99.5% (monthly) | Istio gateway 5xx rate |
| 讀取延遲 | p99 < 150ms (home timeline) | OTel span `timeline-svc.GetHome` |
| 寫入延遲 | p99 < 300ms (POST /api/posts，不含聯邦 fanout) | `post-svc.CreatePost` |
| 聯邦投遞 | 95% < 30s end-to-end | Outbox 入庫到 remote inbox 200 OK |
| 一致性 | 至少一次 | Outbox + NATS JetStream durable |
| 可擴展性 | 水平擴展，無 sticky session | 所有服務 stateless |
| 安全 | mTLS internal、HTTPS external、HTTP signature 驗證所有 inbox | Istio PeerAuthentication |

### 3.3 容量規劃 (粗估)

```
DAU             5,000
追蹤者中位數    50
平均發文/日     2 篇
寫入 TPS        ~0.5 (peak burst 50)
讀取 TPS        ~50 (peak 500)
Timeline fanout 5,000 user × 2 post × 50 follower = 500,000 ZADD/day
                ≈ 6 ZADD/s avg → Redis 完全 hold 得住
PG size (1Y)    5k user × 730 post × 1KB ≈ 3.5GB posts
                + activity / follow / like ≈ 10GB total
```

---

## 4. 整體架構

### 4.1 High-Level Diagram

```
                          ┌───────────────────────────┐
   外部 Fediverse          │      End Users (HTTPS)    │
   (Mastodon, Pleroma)     └──────────────┬────────────┘
            │                              │
            │ ActivityPub (HTTP Sig)       │ REST + OAuth
            ▼                              ▼
   ┌─────────────────────────────────────────────────────────────┐
   │              Istio Ingress Gateway (TLS termination)         │
   └──────────────┬──────────────────────────────┬────────────────┘
                  │                              │
                  ▼                              ▼
        ┌──────────────────┐           ┌──────────────────┐
        │  api-gateway     │           │  federation-svc  │
        │  (REST, gRPC)    │           │  (Inbox/WebFinger)│
        └────┬─────────────┘           └────────┬─────────┘
             │ gRPC (mTLS via Istio)           │
   ┌─────────┼───────────┬──────────────┐      │
   ▼         ▼           ▼              ▼      ▼
 ┌──────┐ ┌──────┐  ┌──────────┐  ┌───────────────────┐
 │ auth │ │ post │  │ timeline │  │ notification-svc  │
 │ svc  │ │ svc  │  │   svc    │  └──────────┬────────┘
 └──┬───┘ └──┬───┘  └────┬─────┘             │
    │        │           │                   │
    │        └───────┐   │   ┌───────────────┘
    │                ▼   ▼   ▼
    │            ┌─────────────────────────────┐
    │            │   NATS JetStream (Bus)      │
    │            │   subjects: post.*, social.*│
    │            │             federation.*    │
    │            └─────────────────────────────┘
    │
    ▼
 ┌──────────────────────────────────────────────────────┐
 │   PostgreSQL (primary + read replica)                │
 │   Redis (timeline ZSETs, cache, rate limit, session) │
 └──────────────────────────────────────────────────────┘

  Sidebar:
   ▸ OpenTelemetry Collector → Tempo (traces)
   ▸ Prometheus + Alertmanager
   ▸ Grafana dashboards
   ▸ Rancher (cluster mgmt) + ArgoCD (GitOps)
```

### 4.2 服務拆分原則

採 **"break by domain boundary, not by table"**：

- 拆分依據是「業務語意 + 變更頻率 + scaling profile」
- 不為了拆而拆。`auth-svc` 之所以獨立是因為 OAuth callback、token rotation 與其他 service 變更節奏完全不同
- 拒絕 `user-svc` + `account-svc` + `profile-svc` 這類過細拆分（VIVERSE 早期踩過的坑）

| 服務 | 為何獨立 |
| --- | --- |
| `api-gateway` | 外部 REST + 認證鑑權，是邊界，與業務邏輯解耦 |
| `auth-svc` | OAuth provider 整合、token / session，獨立變更節奏 |
| `post-svc` | 寫密集、CRUD 語意明確、是聯邦 outbox 的源頭 |
| `timeline-svc` | 讀密集、Redis-heavy、需要獨立 scale |
| `federation-svc` | 與外部互通，協定錯誤 blast radius 隔離；retry 政策獨特 |
| `notification-svc` | 推播 fanout、與訊息提供商整合（FCM、Web Push）|

### 4.3 通訊模式

| 場景 | 模式 | 理由 |
| --- | --- | --- |
| 同步 user-facing | gRPC over Istio mTLS | 強型別、HTTP/2 multiplexing、低延遲 |
| 跨 service async | NATS JetStream | 解耦、durable、at-least-once |
| 外部聯邦 | HTTPS + HTTP Signature | ActivityPub 標準 |
| 服務內 query (read) | gRPC (timeline → post 查貼文細節)，但優先用 cache | 避免 N+1 |

---

## 5. 服務設計

每個服務都遵循 **Clean Architecture**：

```
service-name/
├── cmd/                    ── main.go (進入點)
├── internal/
│   ├── domain/             ── 純業務 (entity, value object, repository interface)
│   ├── usecase/            ── application service (orchestration, no IO)
│   ├── adapter/
│   │   ├── inbound/        ── http handler, grpc server, nats consumer
│   │   └── outbound/       ── pg repo impl, redis cache impl, nats publisher
│   └── config/             ── 環境變數、wiring
├── api/                    ── OpenAPI / proto 定義
├── deploy/                 ── Helm values, ConfigMap
└── test/                   ── integration / contract test
```

**核心紀律**：`domain` 與 `usecase` 絕對不能 import `adapter`；wiring 在 `cmd/main.go` 完成（poor man's DI，不引入 wire/fx 等框架，保持簡單）。

---

### 5.1 `api-gateway`

**職責**
- 外部 REST 入口、JWT 驗證、rate limit
- 把 REST 轉成內部 gRPC call
- 處理 CORS、版本路由 (`/api/v1/...`)

**公開 API (REST)**

| Method | Path | 描述 |
| --- | --- | --- |
| GET | `/api/v1/me` | 當前 user |
| POST | `/api/v1/posts` | 發文 |
| GET | `/api/v1/posts/{id}` | 查貼文 |
| GET | `/api/v1/timeline/home` | Home timeline |
| GET | `/api/v1/timeline/public` | Local public timeline |
| POST | `/api/v1/users/{id}/follow` | 追蹤 |
| POST | `/api/v1/posts/{id}/like` | 按讚 |
| POST | `/api/v1/posts/{id}/boost` | Boost (Announce) |

**內部依賴**：所有後端 service (gRPC)

**Rate Limit**：Redis token bucket，per-user 100 req/min、per-IP 1000 req/min

---

### 5.2 `auth-svc`

**職責**
- Google OAuth callback、ID token 驗證
- 簽發內部 JWT（HS256，短期 access token 15 min + refresh 7 day）
- Session revocation（Redis 黑名單）

**API**

| RPC | 描述 |
| --- | --- |
| `OAuthCallback(provider, code)` → tokens | OAuth 換 token |
| `RefreshToken(refresh)` → tokens | 刷新 |
| `Introspect(access)` → claims | api-gateway 驗 token |
| `Revoke(token)` | 登出 |

**資料**：`accounts`、`oauth_identities` 兩張表；Redis `revoked:{jti}` (TTL = remaining lifetime)

---

### 5.3 `post-svc`

**職責**
- Post CRUD
- 把 Post 轉成 ActivityPub `Create` Activity
- 寫 outbox 表（保證 at-least-once 發佈到 NATS）

**API**

| RPC | 描述 |
| --- | --- |
| `CreatePost(actor_id, content, reply_to)` → post | 發文 |
| `GetPost(id)` → post | 查 |
| `DeletePost(id)` → ok | 軟刪除 + Tombstone |
| `BatchGet(ids[])` → posts | timeline 拉細節用 |

**事件發佈** (NATS subject)
- `post.created.v1` ── payload `{post_id, actor_id, content, visibility, created_at}`
- `post.deleted.v1`

**Outbox Pattern (核心)**

```sql
BEGIN;
INSERT INTO posts (...);
INSERT INTO outbox (event_type, payload, status)
       VALUES ('post.created.v1', $1, 'pending');
COMMIT;
```

獨立 worker (`outbox-relay`，每個 service 一個 sidecar 或 routine) 輪詢 `outbox` 並 publish 到 NATS，成功後標記 `published`。

> 為什麼不直接寫 NATS？避免「寫 DB 成功、發 NATS 失敗」的部分失敗 → 一致性受損。Outbox 是 transactional outbox pattern，是 VIVERSE IM 也用過的設計。

---

### 5.4 `timeline-svc`

**職責**
- 維護 Home / Public / User timeline
- 提供 timeline 讀取 API

**架構決策：Fan-out-on-write (Push 模型)**

```
post-svc emits post.created
       │
       ▼
timeline-svc consumes
       │
       ▼
for each follower of post.actor:
    ZADD tl:home:{follower_id} <score=created_at_unix> <member=post_id>
    ZREMRANGEBYRANK tl:home:{follower_id} 0 -1001  # cap at 1000
```

| 模型 | 適用 |
| --- | --- |
| Fan-out-on-write (Push) | 讀超多寫少（一般用戶）|
| Fan-out-on-read (Pull) | 大 V（10k+ followers）|

Plaza v0.1 只實作 Push，把 hybrid 留為 ADR-005 future work。

**Redis Key 設計**

| Key | Type | 用途 | TTL |
| --- | --- | --- | --- |
| `tl:home:{user_id}` | ZSET | Home timeline (post_id, score=ts) | 無，但 cap 1000 |
| `tl:user:{user_id}` | ZSET | 該 user 的發文 (本地端 cache) | 7d |
| `tl:public:local` | ZSET | Local public timeline | cap 5000 |
| `tl:trending:1h` | ZSET | Trending (sliding window) | 7d |

**API**

| RPC | 描述 |
| --- | --- |
| `GetHome(user_id, cursor, limit)` → posts[] | Cursor = score (timestamp) |
| `GetUser(user_id, ...)` | |
| `GetPublic(...)` | |

**Cache Miss 策略**：若 ZSET 不存在（新 user 或 Redis 重建），rebuild from PG (`SELECT FROM posts WHERE actor_id IN followees`)，回灌 Redis。

---

### 5.5 `federation-svc`

**職責**
- 對內：消費 `post.created` 等事件，把本站 activity 投遞到外部 inbox
- 對外：接收 `/inbox`、`/users/{name}/inbox`、`/.well-known/webfinger`
- 驗證 HTTP Signature
- 處理 Activity 種類分派（Create / Follow / Accept / Like / Announce / Undo / Delete）

**Outbox delivery**

```
post.created → look up actor's followers (含外部 followers)
             → 按 inbox URL 分組，去重共享 inbox
             → 為每個 inbox POST 一個 job 到 NATS subject federation.deliver
             → delivery worker 帶 HTTP signature 發送
             → 失敗指數退避 (1m, 5m, 30m, 2h, 12h)，超過 retry 進 DLQ
```

**Inbox 入口**

```
POST /inbox  (shared)
POST /users/{name}/inbox  (per-actor)

1. Verify HTTP signature (key fetched from remote actor.publicKey)
2. Validate Activity JSON-LD against expected types
3. Idempotency check (activity_id 已存在則略過)
4. Dispatch:
   - Create.Note         → post-svc.IngestRemotePost
   - Follow              → follow-svc.HandleFollow + emit Accept
   - Accept              → mark follow as accepted
   - Like / Announce     → social-svc.HandleInteraction
   - Undo                → reverse
5. Always return 202 Accepted（即使內部處理失敗，failsafe 用 retry queue）
```

詳見 [§7 ActivityPub](#7-activitypub-聯邦設計)。

---

### 5.6 `notification-svc`

**職責**
- 消費 `social.*` (follow / like / boost / mention) 事件
- 寫 `notifications` 表（in-app 通知）
- 推送（Web Push、未來可加 FCM）

**事件訂閱**
- `social.followed.v1`
- `social.liked.v1`
- `social.boosted.v1`
- `social.mentioned.v1` （TODO M3）

**設計筆記**：使用者偏好（mute / 全關）查 `notification_preferences` (Redis cache + PG)，預設全開。

---

## 6. 資料模型

### 6.1 PostgreSQL Schema

> 注意：所有表都有 `created_at` / `updated_at` (timestamptz)；軟刪除用 `deleted_at`。FK 全加索引。

```sql
-- accounts: 本地 user
CREATE TABLE accounts (
    id              BIGSERIAL PRIMARY KEY,
    username        TEXT NOT NULL UNIQUE,            -- e.g. "kenny"
    email           TEXT NOT NULL UNIQUE,
    display_name    TEXT NOT NULL,
    bio             TEXT,
    avatar_url      TEXT,
    -- ActivityPub keys
    private_key_pem TEXT NOT NULL,                   -- AES-encrypted at rest
    public_key_pem  TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- oauth_identities: OAuth provider 對映
CREATE TABLE oauth_identities (
    id           BIGSERIAL PRIMARY KEY,
    account_id   BIGINT NOT NULL REFERENCES accounts(id),
    provider     TEXT NOT NULL,                      -- 'google'
    provider_uid TEXT NOT NULL,
    UNIQUE (provider, provider_uid)
);
CREATE INDEX ON oauth_identities (account_id);

-- remote_actors: 外部站台的 actor 快取
CREATE TABLE remote_actors (
    id              BIGSERIAL PRIMARY KEY,
    actor_uri       TEXT NOT NULL UNIQUE,            -- https://mastodon.social/users/foo
    username        TEXT NOT NULL,
    domain          TEXT NOT NULL,
    inbox_url       TEXT NOT NULL,
    shared_inbox    TEXT,
    public_key_pem  TEXT NOT NULL,
    public_key_id   TEXT NOT NULL,
    display_name    TEXT,
    avatar_url      TEXT,
    fetched_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (username, domain)
);

-- posts: 本地與遠端貼文混存（用 origin 區分）
CREATE TABLE posts (
    id            BIGSERIAL PRIMARY KEY,
    activity_id   TEXT NOT NULL UNIQUE,              -- https://plaza.example/posts/123 或 remote URI
    origin        TEXT NOT NULL CHECK (origin IN ('local','remote')),
    actor_kind    TEXT NOT NULL CHECK (actor_kind IN ('local','remote')),
    actor_id      BIGINT NOT NULL,                   -- accounts.id 或 remote_actors.id
    content       TEXT NOT NULL,
    visibility    TEXT NOT NULL DEFAULT 'public',    -- public/unlisted/followers
    reply_to_id   BIGINT REFERENCES posts(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at    TIMESTAMPTZ
);
CREATE INDEX posts_actor_created ON posts (actor_kind, actor_id, created_at DESC)
    WHERE deleted_at IS NULL;
CREATE INDEX posts_reply_to ON posts (reply_to_id) WHERE reply_to_id IS NOT NULL;

-- follows: 追蹤關係（local↔local, local↔remote, remote↔local）
CREATE TABLE follows (
    id               BIGSERIAL PRIMARY KEY,
    follower_kind    TEXT NOT NULL CHECK (follower_kind IN ('local','remote')),
    follower_id      BIGINT NOT NULL,
    followee_kind    TEXT NOT NULL,
    followee_id      BIGINT NOT NULL,
    state            TEXT NOT NULL DEFAULT 'pending', -- pending/accepted
    activity_id      TEXT NOT NULL UNIQUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (follower_kind, follower_id, followee_kind, followee_id)
);
CREATE INDEX follows_followee ON follows (followee_kind, followee_id) WHERE state = 'accepted';
CREATE INDEX follows_follower ON follows (follower_kind, follower_id) WHERE state = 'accepted';

-- interactions: like + boost 統一
CREATE TABLE interactions (
    id           BIGSERIAL PRIMARY KEY,
    kind         TEXT NOT NULL CHECK (kind IN ('like','boost')),
    actor_kind   TEXT NOT NULL,
    actor_id     BIGINT NOT NULL,
    post_id      BIGINT NOT NULL REFERENCES posts(id),
    activity_id  TEXT NOT NULL UNIQUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (kind, actor_kind, actor_id, post_id)
);
CREATE INDEX interactions_post ON interactions (post_id, kind);

-- outbox: transactional outbox
CREATE TABLE outbox (
    id           BIGSERIAL PRIMARY KEY,
    event_type   TEXT NOT NULL,
    payload      JSONB NOT NULL,
    status       TEXT NOT NULL DEFAULT 'pending',     -- pending/published/failed
    attempts     INT NOT NULL DEFAULT 0,
    next_retry_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ
);
CREATE INDEX outbox_pending ON outbox (status, next_retry_at) WHERE status = 'pending';

-- federation_deliveries: 對外投遞紀錄（debug 用）
CREATE TABLE federation_deliveries (
    id            BIGSERIAL PRIMARY KEY,
    activity_id   TEXT NOT NULL,
    target_inbox  TEXT NOT NULL,
    status        TEXT NOT NULL,                       -- pending/success/failed
    http_status   INT,
    error         TEXT,
    attempts      INT NOT NULL DEFAULT 0,
    last_attempt_at TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX fd_activity ON federation_deliveries (activity_id);
CREATE INDEX fd_pending ON federation_deliveries (status) WHERE status = 'pending';

-- notifications: in-app 通知
CREATE TABLE notifications (
    id           BIGSERIAL PRIMARY KEY,
    account_id   BIGINT NOT NULL REFERENCES accounts(id),
    kind         TEXT NOT NULL,                       -- followed/liked/boosted/mentioned
    actor_uri    TEXT NOT NULL,                       -- 觸發者 (可遠端)
    target_post_id BIGINT,
    read_at      TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX notif_account_unread ON notifications (account_id, created_at DESC) WHERE read_at IS NULL;
```

**索引選擇理由**：
- `posts_actor_created` 是 `(actor_kind, actor_id, created_at DESC)` 順序，對「某 user 最新貼文」這條 query path 最優
- `follows_followee WHERE state = 'accepted'` 是 partial index，加速「找 X 的追蹤者」這條 fan-out path
- `outbox_pending` 也是 partial index，避免 published 累積後拖慢輪詢

### 6.2 Redis Key 設計

| Key | Type | 用途 | 大小估計 |
| --- | --- | --- | --- |
| `tl:home:{user_id}` | ZSET | Home timeline，cap 1000 | ~50KB |
| `tl:user:{user_id}` | ZSET | User timeline cache | ~25KB |
| `tl:public:local` | ZSET | Local public | ~250KB (5000 entry) |
| `tl:trending:1h` | ZSET (sliding) | 滾動 1h 互動排名 | < 1MB |
| `cache:post:{id}` | STRING (JSON) | 貼文 hot cache，TTL 1h | varies |
| `cache:actor:{uri}` | STRING (JSON) | 遠端 actor cache，TTL 24h | varies |
| `rate:user:{uid}:{bucket}` | STRING (counter) | Token bucket | tiny |
| `revoked:{jti}` | STRING | JWT 黑名單 | tiny |
| `session:{sid}` | HASH | OAuth session 暫存（state、PKCE）| tiny, TTL 5min |
| `lock:fanout:{post_id}` | STRING (SETNX) | 防 fan-out 重複執行 | tiny, TTL 60s |

**Eviction policy**：`allkeys-lru` for cache namespace；timeline 與 lock 用獨立 Redis logical DB，避免被 evict。

---

## 7. ActivityPub 聯邦設計

### 7.1 Actor & WebFinger

**Actor URL 格式**：`https://plaza.example/users/{username}`

回傳 (`application/activity+json`)：

```json
{
  "@context": ["https://www.w3.org/ns/activitystreams",
               "https://w3id.org/security/v1"],
  "id": "https://plaza.example/users/kenny",
  "type": "Person",
  "preferredUsername": "kenny",
  "name": "Kenny",
  "inbox": "https://plaza.example/users/kenny/inbox",
  "outbox": "https://plaza.example/users/kenny/outbox",
  "followers": "https://plaza.example/users/kenny/followers",
  "following": "https://plaza.example/users/kenny/following",
  "endpoints": { "sharedInbox": "https://plaza.example/inbox" },
  "publicKey": {
    "id": "https://plaza.example/users/kenny#main-key",
    "owner": "https://plaza.example/users/kenny",
    "publicKeyPem": "-----BEGIN PUBLIC KEY-----\n..."
  }
}
```

**WebFinger**：`GET /.well-known/webfinger?resource=acct:kenny@plaza.example`

```json
{
  "subject": "acct:kenny@plaza.example",
  "links": [
    { "rel": "self",
      "type": "application/activity+json",
      "href": "https://plaza.example/users/kenny" }
  ]
}
```

### 7.2 Inbox / Outbox

**Inbox 寫入語意**：
- `POST /inbox`（shared，所有 actor 共用）+ `POST /users/{name}/inbox`（per-actor）
- 都 idempotent（用 `activity.id` 去重）
- 永遠回 `202 Accepted`，把實際處理 enqueue 到 NATS `federation.inbox.dispatch`

**Outbox 讀取**：`GET /users/{name}/outbox` 回 OrderedCollection，分頁 cursor 用 `?max_id=`

### 7.3 HTTP Signature

依循 [Mastodon-style HTTP Signatures](https://docs.joinmastodon.org/spec/security/)：

```
POST /inbox HTTP/1.1
Host: plaza.example
Date: Tue, 26 May 2026 12:00:00 GMT
Digest: SHA-256=base64(SHA256(body))
Signature: keyId="https://remote.example/users/alice#main-key",
           algorithm="rsa-sha256",
           headers="(request-target) host date digest",
           signature="base64(...)"
```

驗證流程：
1. 從 `Signature.keyId` 抓 remote actor 的 publicKey（先查 `remote_actors` cache，miss 則 fetch + 存）
2. 重組 signing string，用 publicKey 驗 signature
3. 驗證 `Digest` 與 body 一致
4. 驗證 `Date` 在 ±12h 內（防 replay）

簽出：本地 actor 用 `private_key_pem` 簽，每個對外 POST 都簽。

### 7.4 主要 Activity 類型

| Activity | Inbound (我們收) | Outbound (我們發) |
| --- | --- | --- |
| `Create.Note` | 遠端發文 → 寫 posts (origin=remote) | 本地發文 → 投遞給所有 follower |
| `Follow` | 遠端要追我 → 寫 follows + emit `Accept` | 本地要追遠端 → POST 到對方 inbox |
| `Accept` | 對方接受我的 Follow → 標記 follow accepted | 自動 |
| `Like` | 遠端按讚 → 寫 interactions | 本地按讚 → 投遞給 post 作者 |
| `Announce` | 遠端 boost → 寫 interactions + 觸發 timeline 插入 | 本地 boost → 投遞 |
| `Undo` | 取消 follow/like/boost → 反向操作 | 同樣 |
| `Delete` | 遠端刪文 / 帳號 → soft delete + Tombstone | 同樣 |

### 7.5 互通性與已知差異

| 議題 | 處理方式 |
| --- | --- |
| JSON-LD context 變異 | 只解析需要的欄位，未知欄位忽略；不做完整 JSON-LD expansion |
| 遠端用非 RSA 簽章 | M3 只支援 rsa-sha256，其他 reject |
| HTTP signature 草案版本差異 | 跟隨 Mastodon 實際線上行為（cavage draft-12）|
| Soft delete vs Tombstone | 收到 `Delete` 寫入 deleted_at，回 `Tombstone` |
| Large fanout (1k+ follower) | 共享 inbox 去重後通常 < 200 個目標 |

互通測試：M3 結束前必須能與 `mastodon.social` 雙向 follow + 發文可見。

---

## 8. 事件設計 (NATS JetStream)

### 8.1 Subject Naming Convention

```
<domain>.<event>.<version>
```

- `post.created.v1`
- `post.deleted.v1`
- `social.followed.v1`
- `social.liked.v1`
- `social.boosted.v1`
- `federation.inbox.received.v1`   ── 收到外部 activity
- `federation.deliver.v1`           ── 待投遞 job

### 8.2 Stream 配置

```
Stream: PLAZA_EVENTS
  Subjects: post.>, social.>
  Retention: limits
  Max age: 7d
  Max bytes: 10GB
  Storage: file
  Replicas: 3

Stream: PLAZA_FEDERATION
  Subjects: federation.>
  Retention: workqueue        ── 處理過即移除
  Max age: 1d
  Replicas: 3
```

**Consumer 配置**（每個 consumer service 一個 durable）：

```
DurableName: timeline-svc
AckPolicy: explicit
AckWait: 30s
MaxDeliver: 5
ReplayPolicy: instant
FilterSubject: post.created.v1
```

### 8.3 主要事件 Schema

```json
// post.created.v1
{
  "schema_version": "1.0",
  "event_id": "01HXYZ...",            // ULID
  "occurred_at": "2026-05-26T12:00:00Z",
  "actor": { "kind": "local", "id": 42, "username": "kenny" },
  "post": {
    "id": 12345,
    "activity_id": "https://plaza.example/posts/12345",
    "content": "hello fediverse",
    "visibility": "public",
    "reply_to_id": null,
    "created_at": "2026-05-26T12:00:00Z"
  }
}
```

**Schema 演進**：
- 新增 optional 欄位 → 不改版本
- 移除 / 變更語意 → 升 v2，新舊並存至所有 consumer 升級

---

## 9. 核心流程 (Sequence)

### 9.1 發文 Fan-out

```
User                api-gateway      post-svc        PG          NATS        timeline-svc      federation-svc
 │ POST /posts        │                │              │            │              │                 │
 │───────────────────►│                │              │            │              │                 │
 │                    │ CreatePost gRPC│              │            │              │                 │
 │                    │───────────────►│              │            │              │                 │
 │                    │                │ BEGIN        │            │              │                 │
 │                    │                │─────────────►│            │              │                 │
 │                    │                │ INSERT post  │            │              │                 │
 │                    │                │─────────────►│            │              │                 │
 │                    │                │ INSERT outbox│            │              │                 │
 │                    │                │─────────────►│            │              │                 │
 │                    │                │ COMMIT       │            │              │                 │
 │                    │                │─────────────►│            │              │                 │
 │                    │ 201 + post     │              │            │              │                 │
 │                    │◄───────────────│              │            │              │                 │
 │ 201                │                │              │            │              │                 │
 │◄───────────────────│                │              │            │              │                 │
 │                    │                │ outbox-relay │            │              │                 │
 │                    │                │ goroutine    │            │              │                 │
 │                    │                │─ poll outbox►│            │              │                 │
 │                    │                │              │ rows       │              │                 │
 │                    │                │◄─────────────│            │              │                 │
 │                    │                │ publish post.created.v1   │              │                 │
 │                    │                │──────────────────────────►│              │                 │
 │                    │                │              │            │ deliver to consumers           │
 │                    │                │              │            │─────────────►│                 │
 │                    │                │              │            │              │ for each follower
 │                    │                │              │            │              │ ZADD tl:home:{f}│
 │                    │                │              │            │              │                 │
 │                    │                │              │            │─────────────────────────────► │
 │                    │                │              │            │                                │ load followers (incl remote)
 │                    │                │              │            │                                │ for remote: enqueue federation.deliver
 │                    │                │              │            │                                │ delivery worker POSTs Create.Note
 │                    │                │              │            │                                │ (HTTP Signature)
```

### 9.2 跨站追蹤（本地 → Mastodon）

```
Kenny on Plaza            api-gateway          follow-svc           federation-svc          mastodon.social
 │ POST /users/alice@masto/follow                                                                    │
 │────────────────────────►│                       │                       │                        │
 │                         │ Follow gRPC           │                       │                        │
 │                         │──────────────────────►│                       │                        │
 │                         │                       │ resolve alice@masto via WebFinger              │
 │                         │                       │──────────────────────────────────────────────► │
 │                         │                       │◄──────────── actor doc ───────────────────────│
 │                         │                       │ INSERT follow (state=pending)                  │
 │                         │                       │ INSERT outbox (Follow activity)                │
 │                         │                       │                       │                        │
 │                         │                       │ outbox → NATS         │                        │
 │                         │                       │                       │ POST /inbox            │
 │                         │                       │                       │  with HTTP Sig         │
 │                         │                       │                       │──────────────────────► │
 │                         │                       │                       │◄──── 202               │
 │                         │ 202 (pending)         │                       │                        │
 │◄────────────────────────│                       │                       │                        │
 │                         │                       │                       │ later: Mastodon POSTs Accept
 │                         │                       │                       │◄────────────────────── │
 │                         │                       │ Accept handler: mark follow accepted           │
```

### 9.3 聯邦 Inbox 接收

```
External AP server          federation-svc inbox HTTP          NATS              dispatchers
 │ POST /inbox (Create.Note) │                                  │                  │
 │──────────────────────────►│                                  │                  │
 │                           │ verify HTTP signature            │                  │
 │                           │ verify digest, date              │                  │
 │                           │ check activity_id seen?          │                  │
 │                           │ publish federation.inbox.received│                  │
 │                           │─────────────────────────────────►│                  │
 │ 202                       │                                  │                  │
 │◄──────────────────────────│                                  │                  │
 │                           │                                  │ dispatch by type │
 │                           │                                  │─────────────────►│ post-svc.IngestRemotePost
 │                           │                                  │                  │  → INSERT posts (origin=remote)
 │                           │                                  │                  │  → emit post.created.v1
 │                           │                                  │                  │  → timeline-svc fans out to local followers
```

---

## 10. 部署架構 (K8s + Istio + Rancher)

### 10.1 Cluster Topology

```
Rancher (managed)
  └── Cluster: plaza-prod (3 nodes minimum, autoscale 3-10)
       ├── Namespace: plaza-app           ── 業務服務
       ├── Namespace: plaza-data          ── PG / Redis / NATS operators
       ├── Namespace: plaza-observability ── OTel collector / Prom / Grafana / Tempo
       ├── Namespace: istio-system        ── Istio control plane
       └── Namespace: argocd              ── GitOps
```

**節點規劃**：
- General pool：t-class，跑無狀態服務
- Data pool：m-class + Local SSD（taint），跑 PG primary + replica
- 自動擴縮：HPA based on CPU + custom metrics (NATS pending msgs)

### 10.2 Istio 配置

**PeerAuthentication (mesh-wide mTLS STRICT)**

```yaml
apiVersion: security.istio.io/v1
kind: PeerAuthentication
metadata:
  name: default
  namespace: istio-system
spec:
  mtls:
    mode: STRICT
```

**VirtualService (api-gateway routing)**

```yaml
apiVersion: networking.istio.io/v1
kind: VirtualService
metadata:
  name: plaza-public
  namespace: plaza-app
spec:
  hosts: ["plaza.example"]
  gateways: ["plaza-gateway"]
  http:
    - match: [{ uri: { prefix: "/api/" } }]
      route: [{ destination: { host: api-gateway, port: { number: 8080 } } }]
    - match:
        - { uri: { prefix: "/inbox" } }
        - { uri: { prefix: "/users/" } }
        - { uri: { prefix: "/.well-known/" } }
      route: [{ destination: { host: federation-svc, port: { number: 8080 } } }]
```

**DestinationRule (circuit breaker)**

```yaml
apiVersion: networking.istio.io/v1
kind: DestinationRule
metadata:
  name: post-svc
spec:
  host: post-svc.plaza-app.svc.cluster.local
  trafficPolicy:
    connectionPool:
      tcp:    { maxConnections: 200 }
      http:   { http2MaxRequests: 1000, maxRequestsPerConnection: 10 }
    outlierDetection:
      consecutive5xxErrors: 5
      interval: 30s
      baseEjectionTime: 30s
```

**Retry / Timeout** 在 VirtualService 內配（不在 application 內 hardcode）：

```yaml
retries:
  attempts: 3
  perTryTimeout: 2s
  retryOn: 5xx,reset,connect-failure
timeout: 8s
```

### 10.3 GitOps & Helm

```
plaza-deploy/                         ── Git repo (ArgoCD source)
├── apps/
│   ├── post-svc/values.prod.yaml
│   ├── timeline-svc/values.prod.yaml
│   └── ...
├── charts/                           ── 共用 Helm chart (one chart, many values)
│   └── plaza-service/
│       ├── templates/
│       │   ├── deployment.yaml
│       │   ├── service.yaml
│       │   ├── hpa.yaml
│       │   ├── pdb.yaml
│       │   ├── servicemonitor.yaml   ── Prom Operator
│       │   └── virtualservice.yaml
│       └── values.yaml
└── argocd/
    └── application.yaml
```

每個服務的差異只在 `values.yaml`（image、resource、env、HPA 範圍），共用 chart 確保一致性。

### 10.4 環境分層

| 環境 | 用途 | DB | NATS |
| --- | --- | --- | --- |
| local (docker-compose) | 開發 | 單機 PG | 單機 NATS |
| dev (K8s) | 整合 | 共享 RDS dev | NATS cluster (1 replica) |
| prod | 對外 | RDS multi-AZ | NATS cluster (3 replicas) |

---

## 11. 可觀測性

### 11.1 Metrics (RED + USE)

每個 service 自動 export：

```
plaza_http_requests_total{service, route, method, status}        ── Rate
plaza_http_request_duration_seconds{service, route, le}          ── Duration (histogram)
plaza_http_requests_in_flight{service, route}                    ── In-flight

plaza_nats_consumer_pending{stream, consumer}                    ── 滯後
plaza_outbox_pending_total{service}                              ── outbox 積壓
plaza_federation_delivery_duration_seconds{result}               ── 投遞延遲
plaza_redis_op_duration_seconds{op, le}
plaza_pg_query_duration_seconds{op, le}
```

USE (per process)：goroutines、heap、gc pause、fd（runtime metrics）

### 11.2 Tracing

- OTel SDK 內嵌，sampler = `parentbased(traceidratio=0.1)`，重要路徑（POST /posts、Inbox）force-sample
- Trace context 經 NATS 傳遞（payload 帶 `traceparent`）
- Collector 路由：應用 → OTel Collector (DaemonSet) → Tempo

**Span 命名**：`{service}.{component}.{op}`，例：`timeline-svc.usecase.GetHome`、`post-svc.repo.InsertPost`

### 11.3 Logging

- 結構化 JSON (zap)
- 必帶欄位：`ts`、`level`、`svc`、`trace_id`、`span_id`、`user_id` (when present)
- Log level prod = info；error 自動觸發告警 by Loki/Promtail rule

### 11.4 SLI / SLO Dashboard

```
SLI: availability   = 1 - (5xx / total)              SLO 99.5%
SLI: latency        = histogram_quantile(0.99, ...) SLO read 150ms / write 300ms
SLI: federation_age = time since last successful delivery  SLO p95 < 30s
```

Grafana 上一個 dashboard：每行一個 SLI，左圖當前狀態、右圖 28-day error budget 剩餘。

**Alertmanager 規則** (`docs/observability/alerts.yaml` 留為 M4 deliverable)：
- Availability error budget burn rate > 14x → page
- Latency p99 > 2x SLO 持續 10min → page
- Outbox pending > 1000 持續 5min → ticket

---

## 12. 安全性

| 面向 | 措施 |
| --- | --- |
| 外部 TLS | Istio Ingress + cert-manager (Let's Encrypt) |
| 內部 mTLS | Istio PeerAuthentication STRICT |
| 認證 | OAuth2 (Google) + 內部 JWT (HS256, short TTL) |
| 授權 | 服務間用 SPIFFE-style identity via Istio；app 層用 user_id claim |
| HTTP Signature | 所有 inbound 對外 POST 都驗，所有 outbound 都簽 |
| Replay 防護 | Date header ±12h，activity_id idempotency |
| Rate limit | Istio EnvoyFilter + 應用層 Redis token bucket（雙層）|
| Secrets | External Secrets Operator → AWS Secrets Manager |
| Private key at rest | accounts.private_key_pem 用 AES-256-GCM 加密，KEK 在 Secrets Manager |
| SQL injection | sqlc (typed query)；禁止字串拼接 |
| Dep scanning | govulncheck CI + Dependabot |

---

## 13. 開發 Milestone

刻意設計成「每個 M 結束都有 demo-able 成果」，避免一次做完才能展示。

### M0 — Bootstrap (1 週)

- [ ] Repo skeleton + Go module + lint/test CI
- [ ] docker-compose：PG、Redis、NATS、本地 OTel Collector
- [ ] 共用 lib：logger、tracer、config loader、PG client、Redis client、NATS client
- [ ] sqlc 設定 + 第一個 migration
- [ ] Makefile（`make up` / `make test` / `make lint`）

### M1 — Walking Skeleton (2 週)

- [ ] `api-gateway` + `auth-svc` + `post-svc` 三個服務跑得起來
- [ ] OAuth (Google) 登入流程通
- [ ] POST `/api/v1/posts` 寫 PG 成功
- [ ] GET `/api/v1/posts/{id}` 讀回
- [ ] 全部走 gRPC 內部呼叫
- [ ] Demo：postman 走完登入 + 發文 + 讀文

### M2 — Timeline & Events (2 週)

- [ ] `timeline-svc`
- [ ] NATS JetStream stream + outbox-relay
- [ ] Fan-out-on-write 寫 Redis ZSET
- [ ] `GET /api/v1/timeline/home` 從 Redis 拉
- [ ] Cache miss rebuild from PG
- [ ] Demo：兩個 user，A follow B，B 發文，A 看到

### M3 — Federation (3 週) — **核心 showcase**

- [ ] `federation-svc`：WebFinger、Actor、Inbox、Outbox
- [ ] HTTP Signature 簽 + 驗
- [ ] Activity 處理：Create / Follow / Accept / Like / Announce / Undo / Delete
- [ ] 投遞 retry + DLQ
- [ ] 互通驗證：Plaza 與 mastodon.social 雙向 follow + 發文可見
- [ ] Demo：錄一段 Mastodon 上看到 Plaza 用戶貼文的截圖/影片

### M4 — Cloud-Native (2 週)

- [ ] Helm chart + ArgoCD
- [ ] Istio 部署 + mTLS + VirtualService
- [ ] OTel + Prom + Grafana + Tempo 全棧 wire up
- [ ] SLI/SLO dashboard
- [ ] 1 個 dev cluster + 1 個 prod cluster on Rancher

### M5 — Performance & Polish (2 週)

- [ ] 壓測（k6）：寫 50 TPS、讀 500 TPS 持續 30min
- [ ] pprof：找出 top 3 hot spot，至少優化一處（記錄 before/after）
- [ ] Trace 分析：找一條最慢的 path，紀錄到 docs/perf-report.md
- [ ] Runbook：3 個常見 incident 的處置手冊
- [ ] Chaos：用 Litmus 殺一個 Redis pod，驗證系統恢復

### Stretch (post-M5)

- [ ] Trending timeline
- [ ] Notification web push
- [ ] Hybrid fan-out (大 V pull 模式)
- [ ] Account migration (ActivityPub `Move`)

---

## 14. 風險與緩解

| 風險 | 影響 | 緩解 |
| --- | --- | --- |
| ActivityPub 規格與 Mastodon 實作有差 | M3 卡住 | 早期就跟 mastodon.social 互通測試，不只看 spec |
| HTTP Sig 邊界 case (header 大小寫、algorithm 差異) | inbox 拒收 | 寫對 Mastodon 知名實作的 contract test |
| Fan-out 對大 follower 數爆炸 | 寫入延遲 + Redis 暴漲 | v0.1 限定 follower < 5k；hybrid 模型 ADR-005 |
| 外站慢/掛 → 投遞 queue 積壓 | 影響 NATS 健康 | per-domain queue + exponential backoff + DLQ |
| Outbox-relay 重複發送 | consumer 收到重複事件 | consumer 必須 idempotent（用 event_id 去重）|
| PG 主庫單點 | 寫不可用 | M4 起跑 multi-AZ + read replica；RPO < 1min via WAL |
| 個人時間有限 | M3 拖長 | 嚴守 scope；每個 M 結束強制 review，砍非核心 |

---

## 15. Open Questions

留給之後 ADR 補：

- ADR-001：為何用 NATS JetStream 而非 Kafka？（已決定 NATS，文件待補）
- ADR-002：sqlc vs ent vs gorm？（傾向 sqlc，待補）
- ADR-003：JWT secret 輪替策略
- ADR-004：聯邦投遞 retry 上限與 DLQ 後續人工處理
- ADR-005：Fan-out hybrid (push for normal user, pull for celebrity)
- ADR-006：Tombstone 保留期 vs GDPR 完全刪除

---

## 附錄 A：Tech Stack 完整清單

| 層 | 選擇 |
| --- | --- |
| 語言 | Go 1.22+ |
| HTTP 框架 | net/http + chi (router) |
| gRPC | google.golang.org/grpc + protobuf |
| ORM / SQL | sqlc + pgx |
| Cache | go-redis v9 |
| Messaging | nats.go (JetStream) |
| Auth | golang.org/x/oauth2 + github.com/golang-jwt/jwt/v5 |
| OTel | go.opentelemetry.io/otel + otelhttp + otelgrpc |
| Logging | go.uber.org/zap |
| Config | kelseyhightower/envconfig (env-only — K8s-friendly) |
| Migrations | pressly/goose |
| Testing | stretchr/testify + dockertest (integration) |
| Lint | golangci-lint |
| Container | Distroless base, multi-stage build |
| Orchestration | Kubernetes 1.30+ |
| Mesh | Istio 1.22+ |
| Cluster mgmt | Rancher 2.9+ |
| GitOps | ArgoCD |
| IaC | Terraform |
| Observability | OTel Collector + Prometheus + Grafana + Tempo + Loki |
| Load test | grafana/k6 |

## 附錄 B：Repo Layout (proposed)

```
plaza/
├── README.md
├── docs/
│   ├── SDD.md                       ← 本文件
│   ├── adr/                         ← Architecture Decision Records
│   ├── api/                         ← OpenAPI / proto
│   └── runbook/
├── proto/                           ← gRPC 定義
├── services/
│   ├── api-gateway/
│   ├── auth-svc/
│   ├── post-svc/
│   ├── timeline-svc/
│   ├── federation-svc/
│   └── notification-svc/
├── pkg/                             ← 跨服務共用 lib
│   ├── logger/                      ← zap + 自動注入 trace_id
│   ├── tracer/                      ← OTel SDK 啟動
│   ├── config/                      ← envconfig 泛型 loader
│   ├── pgxdb/                       ← pgxpool + otelpgx
│   ├── rediscli/                    ← go-redis + OTel instrumentation
│   ├── natsbus/                     ← NATS + JetStream 助手
│   └── httpsig/                     ← (M3) HTTP Signature 簽 / 驗
├── deploy/
│   ├── charts/plaza-service/        ← 共用 Helm chart
│   ├── argocd/
│   └── terraform/
├── migrations/                      ← goose SQL files
├── docker-compose.dev.yaml
└── Makefile
```
