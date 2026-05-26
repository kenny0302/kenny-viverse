# ADR-001: 採用 NATS JetStream 作為事件匯流排

| 欄位 | 值 |
| --- | --- |
| Status | Accepted |
| Date | 2026-05-26 |
| Deciders | Kenny |

## Context

Plaza 是 event-driven 架構，至少需要支援：

1. `post.created` 由 `post-svc` 發出，至少三個 consumer（timeline、notification、federation）獨立消費
2. 跨服務 outbox relay（transactional outbox）
3. 對外聯邦投遞 work queue（含 retry、DLQ）
4. At-least-once 投遞保證 + durable consumer

候選方案：Kafka / NATS JetStream / RabbitMQ / Redis Streams。

我在 VIVERSE 已有 NATS 經驗（聯邦 IM 系統），但這份決策仍然要被質疑——避免「會用什麼就選什麼」的偏誤。

## Decision

採用 **NATS JetStream**。理由如下。

## Alternatives Considered

| 選項 | Pros | Cons | 為何不選 |
| --- | --- | --- | --- |
| **NATS JetStream** | 部署簡單（單 binary）、原生支援 K8s operator、subject 設計直觀、durable consumer + ack 機制完整、效能足夠 Plaza 的 scale、operational footprint 低 | 生態系比 Kafka 小、進階 stream processing 工具少 | ✅ 選用 |
| Kafka | 業界標準、強生態、partition + consumer group 模型成熟 | 對 Plaza 量級過重；ZooKeeper / KRaft、operator、storage、partition 管理成本高；個人專案 footprint 不划算 | scale 不需要 |
| RabbitMQ | 成熟、queue 語意豐富、routing 靈活 | 跨服務 pub/sub 模型不如 NATS subject 直觀；JetStream-like persistence (Streams) 還不夠成熟 | subject hierarchy 表現力較差 |
| Redis Streams | 已經有 Redis、零增加元件 | 不適合長期 retention；consumer group ack 機制較弱；混用會把 Redis 變成 single point of failure 涉及面變大 | 違反 single-responsibility |

## Consequences

**正面**
- 部署成本最低，個人專案維運壓力小
- Subject 命名（`post.created.v1`、`federation.deliver.v1`）直觀對應 domain event
- 與 VIVERSE 經驗銜接，可在文件中引用實戰 lessons learned

**負面**
- 若未來規模超過單 cluster JetStream 承載（> 10k msg/s 寫入持續），需要再評估遷移
- 招募市場上 Kafka 比 NATS 普及，portfolio 對部分讀者要解釋取捨

**中性**
- Plaza 不依賴 stream processing 框架（Flink、Kafka Streams），這個差異對我們不重要

## Links

- [NATS JetStream docs](https://docs.nats.io/nats-concepts/jetstream)
- VIVERSE 聯邦 IM 系統的 NATS 使用模式（內部文件，不公開引用）
