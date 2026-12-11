# checkpoint_blob_timeout 只读诊断（2026-12-10）

- 状态：`verified-partial`
- 分支：`feat/long-session-continuity`
- 目标会话：
  - `daca4cc7-524e-4af5-8326-238c9b4e5fba`
  - `fb7f6d9c-0133-4304-a38a-b3b75dc8d303`
- 事件窗口：`2026-12-10T06:29:40Z`–`06:31:00Z`；另附 `07:21:04Z` 第三次超时
- 时区：日志均为 UTC；本机 PST 为 UTC-8（`06:30Z` = 本机 `22:30`）
- 边界：只读取真实 `~/.cursor-local-assistant-v2/logs/{diagnostics,app}/` 与 history `debug/runtime` 元数据；未改真实会话、未重启、未安装、未改配置、未发模型/API 请求、未 commit/push。本文只保留安全字段（时间、事件名、会话/请求标识、计数、阶段、时长），不含 prompt、业务正文、tool 参数/结果、blob 内容或键。

## 1. 结论摘要

| 问题 | 结论 | 证据层级 |
| --- | --- | --- |
| 丢失的是哪层 checkpoint/客户端快照？ | 丢失的是**本轮对外发布的 `ConversationCheckpointUpdate` 会话状态快照**；对应的一轮 turn/history content Blob 未全部确认。不是本地 conversation entries，也不是本地内容 Blob 库。 | 代码路径 + 真实日志事件顺序 + 合成测试 |
| 本地历史/工具结果是否受影响？ | 超时路径只清 `PendingCheckpoint` 与 `PendingCheckpointBlobWrites`，不清 `stream.CheckpointConversation`、本地历史 store、`ConfirmedCheckpointBlobs` 或本地 content blob store。**代码与合成测试显示超时清理不删除已保存数据；未对真实会话做全量持久化核验，不能外推为真实全量已核验。** 日志不含工具正文，也未做逐项一致性核对。 | 代码 + 合成测试；真实日志仅能说明会话继续运行 |
| 该次 checkpoint 是否可恢复、下一次能否补齐？ | 当前进程内可补齐：下一轮投影会重发未确认 Blob（已确认的保留在 `ConfirmedCheckpointBlobs`），收齐后发布快照。三次真实超时后都观察到后续 cycle 重新 dispatch 并收到 ACK，且未再出现同一轮 skip。**未直接观测客户端是否已收到补齐后的快照**。 | 代码 + 合成测试；真实日志为旁证 |
| 哪些由代码/合成测试证明，哪些有真实日志证明？ | 超时清理范围、迟到 ACK 记 `unmatched`、下一轮只重发未确认 Blob、terminal complete/fail 仍完成/失败：由代码与合成测试证明。两次 06:30 的 ACK/timeout 毫秒级顺序、同窗口 11–14s 的 sequence/actor 排队延迟：由真实日志证明。两者因果连接（排队导致 5s timer 先到）属于**基于证据的推断**，不是受控实验。 | 见 §5–§6 |
| 能否证明真实结果无丢失？ | **不能**。现有证据只能证明超时清理逻辑（代码/合成测试）不删除已保存数据、真实日志显示同步在后续 cycle 继续；不能证明客户端 UI/恢复链在该窗口内完全无缺口，也不能证明线上 60s/502 的根因。 | 缺口说明见 §8 |

## 2. 机制与代码锚点

| 锚点 | 行为 | 诊断意义 |
| --- | --- | --- |
| `internal/backend/forwarder/checkpoint_blobs.go:16` | `checkpointBlobWriteTimeout = 5 * time.Second` | 超时是 dispatch 后的 wall-clock 5s，不是 ACK 到达后的 5s。 |
| `checkpoint_blobs.go:91` `queueCheckpointProjectionWithTerminal` | 为未确认 Blob 分配 `NextCheckpointBlobRequestID`，先 `persistCheckpointBlobLocally`，再 `broker.Publish(SetBlob)`，最后 `scheduleStreamTimer(..., 5s, streamTimerCheckpointBlobs)` | 本地留存发生在发送之前；timer 从整轮发送完成后开始计时。 |
| `checkpoint_blobs.go:182` `persistCheckpointBlobLocally` | 内容寻址写入本地 content blob store；存储未初始化时跳过 | 超时不会删除已写入的本地 Blob。 |
| `checkpoint_blobs.go:213` `handleCheckpointBlobResult` | 按 `message.GetId()` 查 `PendingCheckpointBlobWrites`；查不到记 `checkpoint_blob_result=unmatched`；确认齐全才 `publishReadyCheckpoint` | 超时清空 pending 后，迟到 ACK 必然走 `unmatched`，不会补发快照。 |
| `checkpoint_blobs.go:304` `handleCheckpointBlobTimeout` | 统计 pending 数量，记 `checkpoint_blob_timeout`（`missing_blob_count`），转 `finishAfterCheckpointSyncFailure` | 真实日志的 `missing_blob_count=1` 即超时瞬间仍有 1 条未确认写入。 |
| `checkpoint_blobs.go:318` `finishAfterCheckpointSyncFailure` | 清 `PendingCheckpoint` 与 `PendingCheckpointBlobWrites`；清 timer；记 `checkpoint_blob_sync_skipped`；若 pending 带 terminal action 则完成/失败 turn | **不清**本地会话 entries、`ConfirmedCheckpointBlobs`、本地 content blob store。 |
| `checkpoint_blobs.go:255` `publishReadyCheckpoint` | `Required` 全部确认后才发布 `ConversationCheckpointUpdate`；发布失败且带 terminal 时仍完成/失败 turn | 本轮超时只跳过发布，不阻断对话终态。 |
| `internal/backend/forwarder/actor.go:1741` `scheduleStreamTimer` | 独立 goroutine 等待 delay 后，把 `timer_fired` 命令 `postStreamCommandAsync` 进 actor mailbox | 5s 到期不等于 handler 5s 执行；mailbox 拥塞会把 timeout 一起推迟。 |
| `internal/backend/forwarder/service.go:449` | `sequence_wait` 统计 `appendSeq.Acquire` 等待同一 request append 序列号的时间；只有 HTTP 请求进入 `BidiAppend` 后才开始计时 | 对记录到该阶段的上行请求，请求已到服务端，但仍可能在序列等待中排队；无法仅凭日志把它与某条具体 ACK 一一对应 |
| `internal/backend/forwarder/actor.go:172` | `actor_wait` 统计 `postStreamCommandWaitContext` 等待 actor 处理命令的时间 | 覆盖 mailbox 排队 + handler 执行。 |
| `internal/backend/forwarder/actor.go:121` | `metadata` / `kv_result` 映射为 `streamCommandMetadata` | 真实日志中的 `metadata` 慢事件与 Blob ACK 的 actor 处理相关。 |
| `internal/backend/forwarder/service.go:2669/2688` | `finishSuccessfulTurnAfterCheckpoint` / `finishFailedTurnAfterCheckpoint` | 现有测试证明 timeout 带 terminal 时 turn 仍 complete/fail。 |

## 3. 真实日志安全时间线

### 3.1 固定提取命令

diagnostics（只选安全字段）：

```bash
cd ~/.cursor-local-assistant-v2/logs/diagnostics
grep -h '"event":"checkpoint_blob_' diagnostics-20261210T060904.974543000Z-000001.jsonl \
| jq -c 'select(.event=="checkpoint_blob_timeout"
    or .event=="checkpoint_blob_sync_skipped"
    or (.event=="checkpoint_blob_result" and .fields.checkpoint_result=="unmatched"))
  | {timestamp,sequence,event,conversation_id,model_call_id,
     checkpoint_request_id:.fields.checkpoint_request_id,
     blob_count:.fields.blob_count,
     missing_blob_count:.fields.missing_blob_count,
     checkpoint_result:.fields.checkpoint_result,
     skip_reason:.fields.skip_reason}'
```

history runtime（只选安全字段）：

```bash
jq -c 'select(.at >= "2026-12-10T06:29:40Z" and .at < "2026-12-10T06:31:00Z")
  | select((.event // "") | startswith("checkpoint_blob_"))
  | {at,event,checkpoint_request_id,checkpoint_result,pending_blob_count,status}' \
  ~/.cursor-local-assistant-v2/history/daca4cc7-524e-4af5-8326-238c9b4e5fba/debug/runtime/event-*.jsonl
```

（`fb7f...` 用同一命令替换会话目录；第三次超时把窗口改为 `07:20:50Z`–`07:21:25Z`。）

字段与时区说明：

- 所有时间均为 UTC，带 `Z` 后缀；diagnostics 的时间字段是 `timestamp`，history runtime 是 `at`。两条管线对同一事件的记录顺序一致，但绝对时间差并不恒定：本轮配对样本约 **0.45–15.7ms**（如 daca unmatched 15.687ms、fb7f timeout 5.956ms、第三次 timeout 9.877ms）。因此毫秒级竞速只使用同一管线内的时间戳，不跨管线相减。
- 此前摘要中的“root 会话”仅指 BYOK 本地 history 记录中 `parent_conversation_id` 为空、`root_conversation_id` 指向自身这一存储语义，不代表 Cursor 服务端的 `isSubagent` 属性；该标签与上一轮 Cursor DB `isSubagent=1` 的证据冲突，故本文不再用它判断会话类型。
- `checkpoint_blob_timeout` 事件没有 `checkpoint_request_id`，只有 `blob_count`/`missing_blob_count`；`checkpoint_blob_result` 的 `checkpoint_request_id` 是数字请求 id，不是 blob 键。
- runtime 事件不含 `terminal`、blob 键、prompt 或正文，因此无法从真实日志判断 timeout 时 `PendingCheckpoint.Terminal` 是否为空。
- diagnostics 没有 `at` 字段（用 `.at` 取值会得到 null），本轮改用 `timestamp`；history runtime 相反，使用 `at`。
- diagnostics 只保留 WARN/ERROR 级事件；INFO 级的 `checkpoint_blob_dispatch` 从 history runtime 读取。app log 轮转很快，本轮开始时目标窗口的旧 app log 文件已被删除，因此未作为主时间线来源。

排队延迟：

```bash
cd ~/.cursor-local-assistant-v2/logs/diagnostics
grep -h '"event":"bidi_stage_timing"' diagnostics-20261210T060904.974543000Z-000001.jsonl \
| jq -c 'select(.cursor_request_id=="c13f154f-0e65-4a6e-a986-44fc760b4ea7"
    and .timestamp>="2026-12-10T06:29:40Z" and .timestamp<"2026-12-10T06:30:25Z")
  | {timestamp,duration_ms,stage:.fields.stage,command_kind:.fields.command_kind}'
```

```bash
grep -h '"event":"actor_command_timing"' diagnostics-20261210T060904.974543000Z-000001.jsonl \
| jq -c 'select(.conversation_id=="daca4cc7-524e-4af5-8326-238c9b4e5fba"
    and .timestamp>="2026-12-10T06:29:40Z" and .timestamp<"2026-12-10T06:30:20Z")
  | {timestamp,duration_ms,stage:.fields.stage,command_kind:.fields.command_kind}'
```

### 3.2 daca：06:30:01Z 超时

| UTC 时间 | 事件 | 安全字段 | 说明 |
| --- | --- | --- | --- |
| 06:29:49.879613 | `checkpoint_blob_dispatch` | id=730, pending=2 | 本轮有 2 条未确认 Blob 发出 |
| 06:29:49.912322 | `checkpoint_blob_dispatch` | id=731, pending=2 | 最后一条 |
| 06:30:01.602916 | `checkpoint_blob_result` | id=730, ack | dispatch→ack ≈ 11.723s |
| 06:30:01.603092 | `checkpoint_blob_timeout` | missing=1 | 距 730 ack 仅 **176µs**；距 731 dispatch ≈ 11.691s |
| 06:30:01.605094 | `checkpoint_blob_sync_skipped` | reason=blob_sync | 本轮回退为 degraded |
| 06:30:01.606458 | `checkpoint_blob_result` | id=731, **unmatched** | 距 timeout **3.366ms**；dispatch→ack ≈ 11.694s |
| 06:30:08.438877–.449726 | `checkpoint_blob_dispatch` | id=732/733/734, pending=3 | 下一 cycle 重新发送 |
| 06:30:09.356478–.483661 | `checkpoint_blob_result` | id=732/733/734, ack | 全部确认 |
| 06:30:16.251945–.260330 | `checkpoint_blob_dispatch` | id=735/736, pending=2 | 继续下一轮 |
| 06:30:21.705406–.706435 | `checkpoint_blob_result` | id=735/736, ack | 继续正常运行 |

- diagnostics 对应记录：timeout `06:30:01.605146Z` seq 47200，`missing_blob_count=1`，`model_call_id=c2ebf3c1-d631-4d0f-a845-ffbc5d3b297f`；skip `06:30:01.605547Z` seq 47201；unmatched `06:30:01.622145Z` seq 47207，`checkpoint_request_id=731`。
- diagnostics 与 history runtime 的事件顺序一致；同一事件在两管线的绝对时间差约 0.45–15.7ms（daca timeout 2.054ms、skip 0.453ms、unmatched 15.687ms），毫秒级判断只用 runtime 单管线时间戳。

### 3.3 fb7f：06:30:06Z 超时

| UTC 时间 | 事件 | 安全字段 | 说明 |
| --- | --- | --- | --- |
| 06:29:48.795167–.810245 | `checkpoint_blob_dispatch` | id=679/680/681, pending=3 | 本轮发送 |
| 06:29:54.086262 | `checkpoint_blob_dispatch` | id=682, pending=5 | 后续发送 |
| 06:29:54.089508 | `checkpoint_blob_dispatch` | id=683, pending=5 | 最后一条 |
| 06:30:01.553103–.555197 | `checkpoint_blob_result` | id=679/680/681, ack | 延迟约 12.75s |
| 06:30:06.806220 | `checkpoint_blob_result` | id=682, ack | dispatch→ack ≈ 12.720s |
| 06:30:06.806425 | `checkpoint_blob_timeout` | missing=1 | 距 682 ack 仅 **205µs** |
| 06:30:06.806722 | `checkpoint_blob_sync_skipped` | reason=blob_sync | 本轮回退为 degraded |
| 06:30:06.815829 | `checkpoint_blob_result` | id=683, **unmatched** | 距 timeout **9.404ms**；dispatch→ack ≈ 12.726s |
| 06:30:14.891805–.937689 | `checkpoint_blob_dispatch` | id=684/685, pending=2 | 下一 cycle 重新发送 |
| 06:30:21.194929–.197441 | `checkpoint_blob_result` | id=684/685, ack | 全部确认 |
| 06:30:18.737405–.741316 | `checkpoint_blob_dispatch` | id=686/687, pending=4 | 继续下一轮 |
| 06:30:23.138323–.139073 | `checkpoint_blob_result` | id=686/687, ack | 全部确认 |

- diagnostics 对应记录：timeout `06:30:06.812381Z` seq 47307，`missing_blob_count=1`，`model_call_id=cf31c8ce-629f-40fe-9245-0f999de48ac0`；skip `06:30:06.814085Z` seq 47310；unmatched `06:30:06.817982Z` seq 47313，`checkpoint_request_id=683`。

### 3.4 第三次：daca 07:21:04Z 超时（附注）

| UTC 时间 | 事件 | 安全字段 | 说明 |
| --- | --- | --- | --- |
| 07:20:58.821046–.838468 | `checkpoint_blob_dispatch` | id=1434/1435/1436, pending=3 | 本轮发送 |
| 07:21:01.851717 / .856945 | `checkpoint_blob_result` | id=1434/1435, ack | 前两条确认 |
| 07:21:04.688762 | `checkpoint_blob_timeout` | missing=1 | 距 1436 dispatch ≈ **5.850s**，timer 仅延迟约 0.85s |
| 07:21:04.690272 | `checkpoint_blob_sync_skipped` | reason=blob_sync | 回退为 degraded |
| 07:21:10.257200 | `checkpoint_blob_dispatch` | id=1437, pending=1 | 下一 cycle 只重发缺口 |
| 07:21:10.259181 | `checkpoint_blob_result` | id=1436, **unmatched** | 距 timeout **5.570s**；dispatch→ack ≈ 11.421s |
| 07:21:18.667022–.672256 | `checkpoint_blob_result` | id=1437/1438/1439, ack | 后续 cycle 收齐 |

- 这次与 06:30 两次不同：**服务端处理 1436 的 ACK 并记录 unmatched 的时刻，晚于 timeout 5.57s**（dispatch→服务端处理记录 11.42s）。这只说明服务端处理 ACK 晚于 5s，**不能区分网络到达时间与服务端排队**；按服务端处理记录，即使 timer 不被 mailbox 延迟，5s 窗口也已超时。因此不能把全部超时都归因于“timer 与 ACK 毫秒级竞速”。
- 该次 diagnostics：timeout `07:21:04.698639Z` seq 108406，`missing_blob_count=1`，`model_call_id=f623371d-9279-47c4-8f5c-62dae6e29575`；skip `07:21:04.699497Z` seq 108411；unmatched `07:21:10.262376Z` seq 108490，`checkpoint_request_id=1436`。

### 3.5 同窗口排队延迟证据

| 会话 | UTC 时间 | 事件/阶段 | 时长 | 解读 |
| --- | --- | --- | --- | --- |
| daca | 06:30:01.605242 | `bidi_stage_timing` stage=`actor_wait`, command_kind=`metadata` | 5776ms | 与 731 ACK 处理时刻吻合的 metadata 命令在 actor 侧等待 |
| daca | 06:30:01.605393 | `handler_total` | 11610ms | 该上行请求整体耗时 |
| daca | 06:30:01.606126 | `sequence_wait` | 11612ms | 整个请求几乎都在等同一 request 的 append 序列号 |
| daca | 06:30:01.602827 | `actor_command_timing` `timer_fired` | 5778ms | timeout handler 自身执行也被拖到 5.8s 量级 |
| daca | 06:29:49.912535 | `actor_command_timing` `exec_result` | 5537ms | 同一窗口其它命令也慢 |
| daca | 06:29:55.206396 | `actor_command_timing` `provider_event` | 5293ms | 同上 |
| daca | 06:30:16.260775 | `actor_command_timing` `exec_result` | 6697ms | timeout 后仍持续出现 5s+ 命令 |
| fb7f | 06:30:01.552225 | `bidi_stage_timing` stage=`actor_wait`, command_kind=`exec_control` | 7455ms | 同窗口上行等待 |
| fb7f | 06:30:01.552419 | `handler_total` | 14249ms | 上行请求整体耗时 |
| fb7f | 06:30:01.552734 | `sequence_wait` | 12626ms | 序列等待 |
| fb7f | 06:30:06.810866 | `handler_total` | 12644ms | 时间上覆盖 682/683 ACK 处理窗口 |
| fb7f | 06:30:06.814990 | `sequence_wait` | 12650ms | 同上 |
| fb7f | 06:30:06.816349 | `handler_total` | 12651ms | 同上 |

注意：`actor_command_timing` 的 duration 是命令出队后 handler 的执行耗时（含 handler 内等待 `stream.mu` 等），不是 mailbox 排队时间；`bidi_stage_timing` 的 `actor_wait`/`sequence_wait` 才覆盖上行等待。表中数据能说明该窗口后端处理链长期处于 5–14s 慢路径，但不能证明每一个毫秒都被连续占用。

## 4. 隔离测试与命令

新增唯一测试文件，未改产品代码、已有测试或主控管理的文档：

- `internal/backend/forwarder/checkpoint_timeout_diagnosis_test.go`
- `TestCheckpointTimeoutDiagnosisLateAckAndNextCycleRecovery`

覆盖点：

1. 只 ACK 部分 Blob 后注入 `handleCheckpointBlobTimeout`（不等待真实 5s），断言 `PendingCheckpoint` 与 `PendingCheckpointBlobWrites` 清空、`ConfirmedCheckpointBlobs` 保留已确认项。
2. 断言超时前后 `stream.CheckpointConversation` 的 entries 完全相等（本地会话历史未被清），且本地 content blob store 中每个投影 Blob 仍可读取且字节一致。
3. 断言超时前与超时后都没有 `ConversationCheckpointUpdate`（对外快照未发布）。
4. 超时后发送最后一条迟到 ACK，断言记录 `checkpoint_blob_result=unmatched`，仍无对外快照。
5. 下一轮投影断言只重新 dispatch 1 条未确认 Blob（新 request id），ACK 后恰好发布 1 条 `ConversationCheckpointUpdate`。

命令与结果：

```bash
go test ./internal/backend/forwarder \
  -run 'TestCheckpointTimeoutDiagnosisLateAckAndNextCycleRecovery' -count=1 -v
# PASS，0.02s

go test ./internal/backend/forwarder \
  -run 'TestCheckpoint(BlobTimeout|BlobEventsDistinguish|BlobStaleTimer|PublishPersists|PublishSurvives|BlobSync)' \
  -count=1 -v
# 11 个既有用例全部 PASS，0.533s
```

既有用例承担 terminal 语义证据：`TestCheckpointBlobTimeoutDoesNotFailSuccessfulTurn`、`TestCheckpointBlobTimeoutEmitsDegradedEventWithoutFailingTurn`、`TestCheckpointBlobTimeoutStillPublishesFailedTerminal`、`TestCheckpointBlobEventsDistinguishRejectAndUnmatchedAck`、`TestCheckpointBlobStaleTimerAfterPublishDoesNotSkipNextPending`、`TestCheckpointPublishPersistsProjectionBlobsLocally`。

red-capable 说明：新增用例不是“存在性测试”。若实现回归为清空本地历史、把迟到 ACK 当正常确认、或下一轮重发全部 Blob，上述断言会失败；当前既有降级语义下预期 PASS，不把预期降级误报为失败。本轮未为演示 RED 而修改产品代码。

## 5. 假设排序与核验

| 排序 | 假设 | 可证伪点 | 核验结果 |
| --- | --- | --- | --- |
| H1 | 客户端/传输丢失或未发送 ACK | 若丢失，ACK 不应在 timeout 附近成对出现 | **不作为唯一解释**：730/682/1434/1435 的 ACK 都到达；731 仅晚 3.4ms、683 仅晚 9.4ms。仍无法排除网络/客户端侧延迟：1436 的服务端处理记录晚于 timeout 5.57s，但其网络到达时间未知。 |
| H2 | 后端 Bidi sequence/actor 排队延迟 ACK 处理，5s wall-clock timer 先到 | 若排队，应有同窗口 5s+ 的 sequence_wait/actor_wait/handler_total | **强支持**：两次 06:30 的 timeout 与最后一条已处理 ACK 相差 176µs/205µs；同窗口 11.6–14.2s 慢事件覆盖；timer handler 自身 5.778s |
| H3 | checkpoint 同步失败导致本地历史/工具结果丢失或不可恢复 | 若丢失，超时后 stream 的本地 entries/Blob 应缺失或下一轮无法补齐 | **对本地持久化不支持**：代码与合成测试显示只清 pending（未对真实会话做全量持久化核验）；三次真实超时后均继续 dispatch 并收到 ACK。**不能证明客户端快照无缺口** |

结论顺序：H2 是 06:30 两次最有力的机制解释；H1 不能排除服务端处理 ACK 晚于 5s（第三次即如此），但无法区分网络到达与服务端排队；H3 对“本地历史丢失”不成立，但对“任意工具结果/客户端状态无丢失”仍未证明。

## 6. 事实分级

### 已核实（真实日志或运行结果）

- 06:30 两次超时的 `missing_blob_count=1`，随后 `checkpoint_blob_sync_skipped`，再收到 `checkpoint_blob_result=unmatched`。
- daca 731 ACK 比 timeout 晚 3.366ms；fb7f 683 ACK 比 timeout 晚 9.404ms；两条 ACK 的 dispatch→ack 均约 11.7–12.7s。
- 同窗口存在 11.6–14.2s 的 `sequence_wait`/`handler_total` 与 5.3–7.5s 的 `actor_wait`/`actor_command_timing`。
- 三次超时后下一 cycle 都重新 dispatch 未确认 Blob 并收到 ACK。
- 新增合成测试通过；11 个既有 checkpoint 用例通过。

### 基于证据的推断

- 06:30 两次超时的直接机制是：ACK 处理路径与 5s timer 都被同一后端慢路径推迟到约 11.7s；timer 与最后一条 ACK 在毫秒级竞速，ACK 排在 timeout 之后即被清空并记 unmatched。
- 第三次超时是另一种形态：**服务端处理 1436 的 ACK 并记录 unmatched 的时刻已晚于 5s 窗口**（到达时间未知），即使 timer 准时也会超时；两次机制不能互相替代。
- 三次超时均为非终态 checkpoint（超时后会话继续产生新 checkpoint，未见 turn 终止记录），但这属于推断，日志未直接给出 `terminal` 字段。

### 待验证假设 / 未知

- 客户端是否在 timeout 后仍持有可用的上一版快照，以及补齐后的快照是否被客户端接受，未直接观测。
- 1436 的服务端处理记录晚于 timeout 5.57s；其原因是网络到达偏晚、服务端排队还是其它，现有日志无法区分（记录时刻不等于网络到达时刻）。
- timeout 时 `PendingCheckpoint.Terminal` 是否为空，日志无安全字段可证。
- 线上 60s/502 与本轮 checkpoint 超时的关系未建立；本轮不升级为根因闭合。

## 7. 最小修复候选与风险（仅记录，不实现）

| 候选 | 内容 | 主要风险 |
| --- | --- | --- |
| A. 增加诊断字段 | 记录 dispatch→timeout 实际 wall-clock、timer 从到期到 handler 执行的延迟、timeout 时未确认 request id 数量、`terminal.kind`（安全枚举） | 只提升可观测性，不解决超时；字段需保持无 blob 键/正文 |
| B. 调整超时或改为自适应 | 调大 `checkpointBlobWriteTimeout`，或按 actor 队列/sequence_wait 动态延长 | 第三次 ACK 的服务端处理记录达 11.4s，单一固定值难以覆盖；会推迟 checkpoint 与带 terminal 的 turn 完成；慢路径下仍可能超时 |
| C. timeout 与 ACK 串行化/去竞速 | 让 timeout handler 先检查 mailbox 中已排队的 ACK，或把 timer 移出同一 actor 队列；或超时后保留 pending 供迟到 ACK 触发补齐 | 改动顺序与并发语义，需重新验证 `stream.mu`、重复发布、取消/终态路径；可能引入快照版本不一致 |
| D. 超时后发布上一版快照 | 不发布引用未确认 Blob 的新 state，改为重发/确认上一版 | 需要客户端快照版本语义支持；错误实现会让 UI 回退或状态不一致 |

当前证据只支持“先做 A 取证，再评估 B/C”；不建议在未证明 60s/502 关联前直接改超时值。

## 8. 状态与缺口

- 交付状态：`verified-partial`。
- 已打通：真实事件顺序、后端排队证据、超时清理范围（代码/合成测试，非真实全量持久化核验）、迟到 ACK 语义、下一 cycle 补齐路径。
- 未打通：客户端快照在超时窗口内的实际可用性；工具结果逐项一致性；第三次 ACK 晚到的端到端归因；与线上 60s/502 的因果关系。
- 证据缺口分类：
  - `test`：新增用例只覆盖进程内合成路径，未做真实客户端 E2E。
  - `data`：真实日志不含工具正文与客户端快照确认，无法逐项比对。
  - `product-decision`：是否接受“超时跳过本轮快照、下轮补齐”的降级语义，需产品/架构确认。
  - `env`：未重启、未改配置、未发真实请求，符合本轮只读边界。
