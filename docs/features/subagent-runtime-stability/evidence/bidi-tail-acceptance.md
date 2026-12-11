# AC-2 尾延迟基线与 AC-3 时序夹具（2026-12-10）

- 状态：`verified-partial`
- 分支：`feat/long-session-continuity`
- 工作目录：`/Users/yaogj/works/ccspace/cursor-byok-main`
- 边界：只在冻结副本中运行基线测量，并用副本内新增测试固定 AC-3 语义；未读/改真实会话、日志、配置；未重启、未安装、未 commit/push；未触碰 `~/.cursor-local-assistant-v2` 与 `~/.cursor`。本文只保留安全字段（请求标识、计数、时长、阶段、结果），不含 prompt、业务正文、工具参数/结果或 Blob 内容。
- 结论先行：**AC-2 的 2 轮 smoke 在 3 MB/6 MB 合成夹具上未观察到 ≥5 s 尾延迟；按主控决定停止扩展，不进入正式 5 组配对与候选 A/B 判定。该 smoke 样本不足以证明设计 D4 的 3/5 复现条件不成立。** AC-3 的 7 个场景在修改前代码上全部 PASS，现状语义被固定；候选工作树的 AC-3 复跑与 `go vet` 也通过（见 §5.1）。

## 1. 冻结基线

| 项目 | 值 |
| --- | --- |
| 副本路径 | `/tmp/bidi-bench-20261210T005703-82125` |
| 复制方式 | `rsync -a --exclude '.git' --exclude 'bin' --exclude 'node_modules'`，副本无 `.git` |
| 基线源码哈希 | `file_store.go` = `769b49cc8cabf5bc41c4dfc4e475f782bf6fc1cb476dc588b7b0287d470eb7be` |
|  | `runtime_summary.go` = `3c48041f316d831cd934d2cb838028e919ad290616290c2cb8f1975eb247bdc3` |
| 主控核对 | 两个哈希与原树相同；后续 WS-A 的候选实现不影响该副本 |

后续基线运行只在该副本进行；仓内同名测试是从副本复制的字节一致副本（见 §6 哈希）。

## 2. AC-2 方法

测试文件：`internal/backend/forwarder/bidi_latency_bench_test.go`（新增，环境变量门控）。

```bash
cd /tmp/bidi-bench-20261210T005703-82125
BYOK_BIDI_BENCH=1 \
BYOK_BIDI_BENCH_SIZES=3,6 \
BYOK_BIDI_BENCH_GROUPS=1 \
BYOK_BIDI_BENCH_TARGET=200 \
BYOK_BIDI_BENCH_TIMEOUT=3m \
BYOK_BIDI_BENCH_OUT=/tmp/bidi-bench-smoke-20261210.json \
go test ./internal/backend/forwarder -run TestBidiLatencyBench -count=1 -v -timeout 20m
```

- 隔离端口：backend `127.0.0.1:18190`、proxy `127.0.0.1:18180`、mock provider `127.0.0.1:18200`；起前确认未占用，零外部调用。
- 真实 HTTP 链路：客户端 `BidiAppend → append sequence → actor → RunSSE`；mock provider 通过真实 HTTP SSE 返回 `Ls` 工具调用循环，客户端回 `LsResult`；收到 `SetBlob` 后按固定规则回 `SetBlobResult` ACK。
- 合成初态：每档固定 40 条 entries（偶数 `user_message`，奇数 `assistant_text`）；3 MB 档 text 160000 字节，6 MB 档 320000 字节；每轮从同一模板复制。
  - 3 MB：`context.json` 3,210,654 字节，40 entries。
  - 6 MB：`context.json` 6,410,654 字节，40 entries。
- 测量：客户端对每个计划 append 测完整 HTTP 往返时延（全量样本，不依赖 ≥5 s 慢日志阈值）；预热不计入；每档/版本目标 200 个 append；预先计划但未成功进入/取消/失败的 append 单独计数并进分母。
- 分解：轮询 diagnostics，只取 `bidi_stage_timing`、`actor_command_timing`、`session_store_io` 的安全字段。
- 本轮为 **1 组 A/A 自配对 smoke（每档 2 轮，A0/B0 均运行在冻结副本的旧代码上）**，用于确认链路与稳定性；`version=A/B` 只是 harness 的交替标签，**不是候选 A/B**，本轮没有候选性能数据。不是设计要求的 5 组配对；未为凑出 5 s 增加 sleep 或扩大历史。

## 3. 基线数值表

| 档 | 轮 | request_id | planned/completed | failed/canceled/not_entered/unfinished | p50 | p95 | p99 | max | checkpoints | blob ACK | exec 结果 | provider calls | 时长 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 3 MB | A0 | `bench-3-0-a-1796895315920271000` | 200/200 | 0/0/0/0 | 321.7 ms | 449.5 ms | 560.6 ms | 832.5 ms | 85 | 160 | 40 | 42 | 61.0 s |
| 3 MB | B0 | `bench-3-0-b-1796895376956943000` | 200/200 | 0/0/0/0 | 405.0 ms | 1485.4 ms | 2661.8 ms | 3115.5 ms | 85 | 160 | 40 | 85 | 101.5 s |
| 6 MB | A0 | `bench-6-0-a-1796895478608946000` | 200/200 | 0/0/0/0 | 699.5 ms | 1318.5 ms | 2136.0 ms | 2207.4 ms | 84 | 160 | 40 | 128 | 133.0 s |
| 6 MB | B0 | `bench-6-0-b-1796895611646290000` | 200/200 | 0/0/0/0 | 694.1 ms | 1572.8 ms | 2188.8 ms | 4752.5 ms | 84 | 160 | 40 | 171 | 150.0 s |

- 所有轮次 200/200 完成，无失败、取消、未进入或未完成，分母完整。
- 全量样本最大值 4752.5 ms（6 MB B0），仍低于 5 s；两档 p99 最高 2661.8 ms。
- `slow_handler_total`、`slow_sequence_wait`、`slow_actor_wait` 均为 0；`max_actor_command_ms`、`max_session_store_ms` 为 0。`bidi_stage_timing` / `actor_command_timing` 的慢事件阈值是 5 s，`session_store_io` 的慢事件阈值是 2 s；两组计数均为 0，说明测量窗口内没有超过各自阈值的慢事件。
- 主机 load average：运行前 `{3.56 5.40 15.27}`，运行后 `{3.07 3.33 10.14}`（1/5/15 分钟）。

## 4. 稳定性与复现判定

### 4.1 A/A 稳定性

| 档 | 轮数 | p95 范围 | p95 组间极差 | p99 范围 | p99 组间极差 | 判定 |
| --- | --- | --- | --- | --- | --- | --- |
| 3 MB | 2 | 449.5–1485.4 ms | 230.4% | 560.6–2661.8 ms | **374.8%** | 超过 25%，不稳定 |
| 6 MB | 2 | 1318.5–1572.8 ms | 19.3% | 2136.0–2188.8 ms | 2.5% | 稳定 |

3 MB 的 A/A 波动超过设计 D4 的 25% 参考线（尽管只有 2 轮）；6 MB 稳定，但同样没有观察到复现（见 4.2）。

### 4.2 基线复现（`handler_total` p99 ≥5 s 且 actor→sequence 链条）

| 档 | 复现轮数 | 判定 |
| --- | --- | --- |
| 3 MB | 0/2 | 未观察到复现（smoke） |
| 6 MB | 0/2 | 未观察到复现（smoke） |

按主控决定：smoke 未观察到复现后停止 AC-2 扩展，不进入正式 5 组配对，也不做候选 A/B 判定。需要区分三点：

- **本轮 smoke 的判定**：两档均为 0/2，且全量最大样本 <5 s；这是“2 轮旧代码 A/A 中未观察到复现”，不是“设计 D4 的 3/5 条件已被证明失败”。2 轮样本不足以对 3/5 条件做统计判定。
- **不进入正式实验**：按主控决定停止 AC-2 扩展；设计 D4 的正式 3/5 判定没有执行。因此没有候选 5 组配对、没有配对 p99 降幅判定、没有性能收益结论。
- 该结果只适用于本合成夹具（localhost、mock provider、固定 40 条大文本历史、200 append/轮）；真实日志中 5–10 s 的 `provider_event` 占用 actor 场景在本夹具中不存在，因此**不能用本结果否定真实窗口的慢样本**，也不能外推“生产已无尾延迟”。
- 3 MB 的 A/A 不稳定说明当前主机噪声足以改变尾部分布；在补齐更多轮次、控制负载或改用更稳定的测量环境前，不应基于该夹具做 A/B。

## 5. AC-3 时序夹具

测试文件：`internal/backend/forwarder/checkpoint_timing_fixture_test.go`（新增，仅此新文件）。

```bash
cd /tmp/bidi-bench-20261210T005703-82125
go test ./internal/backend/forwarder -run 'TestCheckpointTimingFixture' -count=1 -v -timeout 10m
```

基线输出（修改前代码）：

```text
--- PASS: TestCheckpointTimingFixtureFullACKThroughHTTP (5.35s)
--- PASS: TestCheckpointTimingFixtureTimeoutWinsOverQueuedACK (5.44s)
--- PASS: TestCheckpointTimingFixtureNewProjectionInvalidatesOldTimer (5.36s)
--- PASS: TestCheckpointTimingFixtureRejectedBlobSkipsSnapshot (5.12s)
--- PASS: TestCheckpointTimingFixtureCancelDiscardsSnapshot (5.13s)
--- PASS: TestCheckpointTimingFixtureReconnectReplaysBacklog (5.37s)
--- PASS: TestCheckpointTimingFixturePublishFailureSkipsSnapshot (0.00s)
PASS
ok  	cursor/internal/backend/forwarder	32.463s
```

另以 `-count=2` 复跑：`ok cursor/internal/backend/forwarder 64.201s`（14 次执行全部通过）。

链路与竞争制造方式：

- 所有场景都通过真实 HTTP `BidiAppend`（`kv_result` ACK）与 `RunSSE`；ACK 使用真实 Connect 客户端与 `dispatchInboundIntent`。
- 需要确定性竞争时，使用现有 `actorCommandTestHook` 占住 actor，再用 `scheduleStreamTimer` 以 50 ms 覆盖同一 `streamTimerCheckpointBlobs` key，不等待固定 5 s。
- 没有新增生产钩子，没有修改产品代码或现有测试。

| 用例 | 覆盖与断言 | 基线结果 |
| --- | --- | --- |
| `FullACKThroughHTTP` | 正常全 ACK：部分 ACK 前不发布；全部 ACK 后、`turn_ended` 前只发布一份快照；终态顺序为 `checkpoint → turn_ended`；重复/迟到 ACK 不再发布快照或终态。 | PASS |
| `TimeoutWinsOverQueuedACK` | ACK 已进入服务端但排在 50 ms timer 之后：timeout 事件 1 次；迟到 ACK 记 `unmatched`；清 pending/timer；不发布不完整快照。 | PASS |
| `NewProjectionInvalidatesOldTimer` | 新投影重置同一 timer key 的 token 后，旧 50 ms timer 到期不清新投影；无 timeout；补齐 ACK 后发布一份快照。 | PASS |
| `RejectedBlobSkipsSnapshot` | 必需 Blob 被客户端拒绝：不发布快照；`checkpoint_blob_result=rejected`；清 pending；终态仍只执行一次。 | PASS |
| `CancelDiscardsSnapshot` | 取消先于 ACK：不发布快照；`turn_ended` 至多 1 次；记 `checkpoint_blob_canceled`；清 pending；迟到 ACK 不复活快照。 | PASS |
| `ReconnectReplaysBacklog` | 活跃流断开后重连：backlog 重放的 SetBlob ID 与断开前一致；不提前发布；补齐 ACK 后仍只发布一份快照。 | PASS |
| `PublishFailureSkipsSnapshot` | 服务端 `broker.Publish` 失败（发布目标缺失）：返回 `request is not active`；记 `checkpoint_blob_sync_skipped` 1 次；清 pending；不发布快照。只覆盖服务端 broker 发布失败，不等价于 `RunSSE.Send` 失败。 | PASS |

说明：AC-3 是**不回归基线**，不是“修复 5 s 超时”的声明；它只固定当前代码在正常 ACK、超时竞争、新投影、拒绝、取消、重连和发布失败下的可观察行为。

### 5.1 候选工作树复核（2026-12-10）

候选源码哈希：

- `file_store.go` = `f90422ec0de06aa8c81908bc3530f7abb3c7310c19eeb83fccf5235da550eec5`（截至本次复核；复核期间仅见注释补充）
- `runtime_summary.go` = `ff3ff98ae2991df626aca66d346025ecab1c14c2ecb09d994a6c5b42970e831f`

在候选工作树执行：

```bash
GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off \
  go test ./internal/backend/forwarder -run 'TestCheckpointTimingFixture' -count=1 -v -timeout 10m
GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off \
  go vet ./internal/backend/forwarder
```

结果：7/7 PASS（`ok cursor/internal/backend/forwarder 32.260s`）；`go vet` 退出码 0、无输出。

只读 D2 复核（与冻结副本作差，只看本轮新增 `syncConversationMetadata`、`initializeConversationMetadataLocked` 与 `runtime_summary.go` 接线）：

- **锁内最新 Entries**：`syncConversationMetadata` 在同一会话锁内读取 state/context，完整记录以 `context.Items` 作为 Entries 事实；`syncConversationRecord` 的 update 回调只赋值元数据，不覆盖 Entries。
- **拒写保护**：单文件缺失、读取/解码失败、schema/ID 不匹配、`state.context_version`/`context.version` 与最大 seq 不一致时，均在写入前返回可区分错误（`errConversationRecordIncomplete` / `errConversationRecordCorrupt` / `errConversationRecordIdentity` / `errConversationRecordVersion`）；完整记录只调用 `writeConversationMetaLocked`，不写 context/transcript。
- **新建语义**：两份文件均缺失时，在同一会话锁内进入 `initializeConversationMetadataLocked`，复用 `writeConversationLocked`；初始化后仍由同一 update 回调、`deriveConversationLoopState` 与 `writeConversationMetaLocked` 归一化/推导，未发现与旧 `CreateConversation + UpdateConversationMeta` 组合的最终字段语义差异。
- **并发**：历史追加（`appendEntriesWithUpdate` / `SaveConversationWithEntries`）与元数据快路径使用同一 `lockConversation`；`writeConversationMetaLocked` 内 `refreshConversationRuntimeState` 失败会向上返回，不写 state。
- **低风险观察**：`syncConversationMetadata` 在 update 前不做显式归一化，而是依赖 `writeConversationMetaLocked` 内再次调用 `normalizeLoadedConversation`；当前回调不读取归一化字段（且 Entries 来自锁内磁盘），本轮未发现行为差异，但该顺序依赖回调保持“只赋值、不读条目”的约束。
- **未覆盖**：D2 要求的并发父结果追加与写失败注入证据属于 AC-1，本轮未执行，不能据此宣称 AC-1 通过。

## 6. 冻结夹具哈希

| 文件 | SHA-256 |
| --- | --- |
| `internal/backend/forwarder/bidi_latency_bench_test.go` | `8ead0590f1385bfd5b3e0a697d638a0f2df7f530c09dd658f50c4973a4eaec27` |
| `internal/backend/forwarder/checkpoint_timing_fixture_test.go` | `f2a4259b79ed7bd3a53a9d536e7f4f712647df353d6f412cadf1a7c170839dfd` |
| `internal/backend/forwarder/file_store.go`（基线） | `769b49cc8cabf5bc41c4dfc4e475f782bf6fc1cb476dc588b7b0287d470eb7be` |
| `internal/backend/forwarder/runtime_summary.go`（基线） | `3c48041f316d831cd934d2cb838028e919ad290616290c2cb8f1975eb247bdc3` |
| `internal/backend/forwarder/file_store.go`（候选） | `f90422ec0de06aa8c81908bc3530f7abb3c7310c19eeb83fccf5235da550eec5` |
| `internal/backend/forwarder/runtime_summary.go`（候选） | `ff3ff98ae2991df626aca66d346025ecab1c14c2ecb09d994a6c5b42970e831f` |

初态夹具由测试代码按固定规则生成：3 MB = 3,210,654 字节 / 40 entries；6 MB = 6,410,654 字节 / 40 entries。仓内两份测试与冻结副本中的文件字节一致（哈希相同）。`checkpoint_timing_fixture_test.go` 在基线跑完后仅修正了发布失败用例的注释（不改测试行为），当前哈希为 `f2a4...`；§5 的基线 PASS 输出对应的测试逻辑未变。

## 7. 缺口与未完成项

- **AC-2 未观察到复现（smoke）**：2 轮/档均为 0/2，未进入正式 5 组实验；因此没有候选 5 组配对、没有配对 p99 中位降幅判定、没有性能收益结论。2 轮 smoke 不能证明设计 D4 的 3/5 条件失败；这是数据缺口，不是通过。
- **A/A 轮次不足**：3 MB 仅 2 轮且 p99 组间极差 374.8%，说明主机噪声显著；6 MB 虽稳定，但同样只有 2 轮。A0/B0 都是旧代码的自配对，不是候选轮；未按设计跑满 5 组 A/A。
- **测量环境局限**：localhost、mock provider、固定 40 条大文本历史；不包含真实 provider 慢流、真实 Cursor 客户端、真实 history store 压力或生产网络。结论不能外推到真实窗口。
- **AC-3 的“HTTP Send 失败”缺口**：真实 `RunSSE.Send` 失败属于订阅侧传输错误，不进入 checkpoint 同步失败分支；当前测试结构无法稳定注入。`PublishFailureSkipsSnapshot` 只覆盖服务端 `broker.Publish` 失败，两者不是同一分支，也不构成等价覆盖。
- **真实 Cursor 恢复 A/B 均未做**：设计 D4 的 AC-3 路径 A（客户端取得本轮快照并消费）与路径 B（跳过发布后由本地历史恢复、工具不重派）都未在隔离真实 Cursor 上验收；本轮只有可控 HTTP fixture，AC-3 只能保持 `verified-partial`。
- **AC-3 候选已跑自动化夹具**：候选工作树 7/7 PASS；仍需真实 Cursor 两条恢复路径与后续产品改动回归。
- **未增加生产钩子**：按工单要求，无法表达的场景只记录缺口，没有为测试修改产品代码。

## 8. 文件清单（仅新测试 + 证据）

- 冻结副本内新增：
  - `internal/backend/forwarder/bidi_latency_bench_test.go`
  - `internal/backend/forwarder/checkpoint_timing_fixture_test.go`
- 仓内新增（与副本字节一致）：
  - `internal/backend/forwarder/bidi_latency_bench_test.go`
  - `internal/backend/forwarder/checkpoint_timing_fixture_test.go`
  - `docs/features/subagent-runtime-stability/evidence/bidi-tail-acceptance.md`
- 未修改任何现有测试、产品代码或配置。
