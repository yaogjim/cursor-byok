# HTTP 200 + 有字节无模型事件的安全恢复分析（只读）

- 日期：2026-12-10；范围：GAP-17 后续设计输入，针对现场“HTTP 200 + 14 bytes + EOF、无模型事件/无完成标记”的失败。
- 性质：只读代码与既有证据分析。未运行真实模型、未构建/测试、未读写真实配置/会话/凭据、未改产品代码/测试/共享 todo/plan/process。本文不是实施批准。
- 证据分级：**[事实]** 有代码或已落盘证据直接支持；**[推断]** 由已核实代码/事实推出；**[假设]** 尚未验证但方案依赖；**[未知]** 当前材料无法判断。

## 0. 结论摘要

1. **现场失败不是“没有 HTTP 响应”，而是 2xx 响应体在完成标记前结束。** 现有三层保护都由“已返回过任意原始字节”这一事实触发，因此 14 bytes 场景同时绕过了低层 body 重试、适配器零事件恢复和渠道 fallback，最终以 `stream_decode` 终止（[事实]）。
2. **“零模型事件”可以作为“本次调用未产生 forwarder 可见输出/未派发工具”的证据，但不能证明上游未生成、未计费、未执行 provider 托管工具。** 观测 seam 位于副作用之前；混淆“字节数=0”和“模型事件=0”会得到错误结论（[事实+推断]）。
3. **最小可行落点是适配器层已有的一次性零事件恢复 `runStreamWithZeroEventRecovery`**：在“零模型事件 + 可恢复截断 + 2xx + 预算允许 + 无托管工具”的合取条件下，允许在有原始字节时再发起一次全新请求；新请求由新的 `streamOnce` 建立新 scanner/新 body，输入快照不变，最多一次，不重跑整轮。**不建议**放开低层 `retryingStreamBody` 的 raw-byte guard，也不建议用 forwarder continuation 承担零输出恢复（[推断+方案比较]）。
4. **当前 Design Readiness = `not-ready`（可收敛）**：托管工具排除、预恢复观测字段、合成流验证尚未落地；“HTTP 200 后上游是否计费”不可证明，只能作为接受的代价。需要用户决策的聚焦项见 §9。

## 1. 现场事实与逐层失败路径

### 1.1 已核实现场

来自 [interrupted-resume-stream-decode.md](interrupted-resume-stream-decode.md) 第 12–13 行：

- 04:26:52–04:27:19，第二轮请求 `8d4034f2…` 的第 44 次逻辑模型调用 `9047c41b…`；前三个渠道摘要依次 HTTP 429、429、503；最后一次响应 HTTP 200，BYOK 读到 **14 个响应体字节后 EOF**，无完成标记、无模型事件、无可见正文、无本次工具派发，`stream_recovery_attempts=0`（[事实]）。
- 04:27:20 发出 `ERROR_PROVIDER_ERROR`，`detail=stream_decode (no HTTP status)`，`additionalInfo.http_status=200`、`isRetryable=false`（[事实]）。
- 14 字节正文与断流各跳未被日志保留，无法定位由服务商、网关还是传输链路造成（[未知]）。

### 1.2 为什么现有各层都没接住

| 层 | 代码锚点 | 触发条件 | 现场判定 |
|---|---|---|---|
| L0 HTTP 状态/传输重试 | `internal/backend/agent/model/retry.go:315-482`；`providerRequestMaxAttempts=2`（`retry.go:22`） | 429/5xx/可重试传输错误，发生在拿到 2xx body 之前 | 前三个渠道由 L3 切换；每次 429/503 是否先经 L0 重试，证据未区分；最后一次已是 2xx，L0 不再适用（[事实+证据边界]） |
| L1 body 预事件重发 | `retry.go:519-582`、`retry.go:700-862` | body 在**零原始字节**时 EOF/可重试读错误，且 `canRetry()==true`（适配器传入 `!sawStreamEvent`） | 已返回 14 bytes，`body.hasRawBytes()==true`，`retryAfterPreEventFailure` 在 `retry.go:707-714` 直接返回，不重发（[事实]） |
| L2 适配器零模型事件恢复 | `retry.go:244-274` | `streamOnce` 返回可恢复截断、`modelEventObserved==false`、`StreamRecoveryAttempt<1`、context 未取消，且 diagnostics **无原始字节**、`StreamRecoveryAttempts<1`、`HTTPAttempt<maxAttempts` | 因 `snapshot.RawBytesObserved || RawByteCount>0` 在 `retry.go:265` 放弃；这与现场 `stream_recovery_attempts=0` 一致（[事实]） |
| L3 渠道 fallback | `fallback_router.go:127-307`、`243-250` | `channelSafety.Snapshot().OutputObserved()==false`；`OutputObserved = RawBytesObserved || ModelEventObserved || SideEffectObserved`（`recovery_policy.go:81-87`） | 14 bytes 已调用 `markRawBytes` → `FallbackSafetyInfo.MarkRawBytesObserved`（`retry.go:658-665`），`output_observed` 阻断切换（[事实]） |
| L4 managed credential 重试 | `router.go:179-243` | 401/额度类错误，且无 model event | 与截断无关；不触发（[事实]） |
| L5 forwarder 截断续写 | `stream_continuation.go:136-200`、`396-402`、`453-517` | 默认关闭；要求可恢复截断、无 pending/checkpoint/工具进度、有可持久化 text 或 replayable reasoning | 零 text/零 reasoning 在 `stream_continuation.go:191-193` 被 `no_persisted_text_or_reasoning` 阻断；即使启用也不能接住（[事实]） |
| L6 终态 | `service.go:2535-2581`、`2923-2977` | 以上均失败 | 记录 `stream_decode`，`providerFailedCheckpointTerminal` 对 provider_error 强制 `Retryable=false`（`service.go:2971-2974`）（[事实]） |

**关键区分**：`IsRecoverableTruncatedStreamError` 对 `StreamTruncatedError{Err:nil}`（干净 EOF、缺完成标记）返回 true（`retry.go:627-643`），所以错误分类本身是可恢复的；真正阻断的是**字节已观测**这一安全门禁，而不是“截断类型不可恢复”。现场证据中的 `stream_recovery_attempts=0` 只能证明 L2 没运行，不能证明 L1/L3 的运行情况，也不能证明 14 字节一定不是完整 SSE 事件（[事实+证据边界]）。

## 2. 完整链路与恢复层预算

### 2.1 链路

```text
RunSSE / gateway 请求
  -> forwarder.driveProvider
     - snapshotCheckpointConversation + Compile（一次固定输入快照）
     - ProviderStreamStats / StreamDiagnostics 重建
     - ProviderRequest{Messages, Tools, MaxTokens, StreamDiagnostics, ...}
  -> gateway.StartStream（provider.go:39-81）
  -> FallbackAwareRouter.streamWithFallback（每渠道新建 channelSafety，整链共享 budget）
  -> Router.streamPreResolved（managed credential 重试仅在 auth/quota）
  -> OpenAIAdapter.Stream / AnthropicAdapter.Stream
     -> runStreamWithZeroEventRecovery（L2）
        -> streamOnce
           -> payload 预构建 + buildHTTPRequest 闭包
           -> doProviderRequest（L0：HTTP attempt / fallback budget）
           -> retryingStreamBody（L1：零字节预事件重发）
           -> SSE scanner（每次 streamOnce 新建）
           -> sink(ModelEvent) -> runProviderStream -> postStreamCommandWait
  -> forwarder actor: applyProviderModelEvent
     - text/reasoning -> broker.Publish
     - partial/tool delta -> broker.Publish
     - ToolLikeCompleted -> flushAssistantText + handleToolInvocation（append history + exec/interaction dispatch）
     - TurnFinished -> usage/finish_reason
  -> handleProviderDoneEvent
     - continuation（L5） -> overflow recovery -> close/fail terminal
```

### 2.2 各层预算与适用范围

- L0：`providerRequestMaxAttempts=2`，退避 200ms–2s、累计 8s（`retry.go:39-41`）；fallback 路径用 `FallbackRetryBudget` 共享总 attempt/等待（`fallback_router.go:134`、`188-193`；`types.go:354-429`）。
- L1：只在零字节窗口重发一次（`body.streamRecoveryAttempts>=1` 阻断，`retry.go:725-728`）；要求 `state.attempt < maxAttempts`（`retry.go:730-734`）；每次 `client.Do` 前消费 fallback attempt（`retry.go:795-798`）。
- L2：每个逻辑 `Stream` 调用最多一次；恢复请求设 `FallbackMaxAttempts=1`（`retry.go:270-273`），使恢复请求本身不能再做 HTTP 重试；同时受 `streamRecoveryAttempts` 与 `HTTPAttempt` 上限约束（`retry.go:263-269`）。
- L3：整条 fallback 链共享默认 5 次 HTTP、8s 等待（`recovery_policy.go:14-20`）；每渠道分配不超过 2 次（`fallback_router.go:100-118`、`179-186`）。
- L4：仅 auth/quota，且要求无 model event（`router.go:179-190`）。
- L5：默认关闭（`stream_continuation.go:136-140`；`StreamContinuationConfig.Enabled` 零值 false）；每轮最多 1 次、120s deadline、2048 字符 overlap（`stream_continuation.go:20-23`）；continuation pass 会 `compiled.Tools = nil`（`service.go:1720-1722`）。
- 结论：L1 与 L2 是两个互斥的“一次性新请求”机制（零字节 vs 零模型事件+零字节）；现场两者都未触发，不是预算耗尽（[事实]）。

## 3. 观测 seam：位于副作用之前

### 3.1 三层 seam 的位置

1. **适配器层（决策点）**：`runStreamWithZeroEventRecovery` 的 `wrappedSink` 在调用 `sink` **之前**置 `modelEventObserved=true`（`retry.go:253-257`）。因此只要有任何 ModelEvent 被投递，无论下游 sink 成功还是失败，都不会再进入该恢复。
2. **Forwarder sink**：`runProviderStream` 把每个 ModelEvent 包成 `streamProviderEvent` 投递给 actor 并等待（`service.go:2000-2009`）。actor 的 `applyProviderModelEvent` 在同一个 sink 调用内完成发布/派发（`actor.go:1077-1301`）。所以“sink 未被调用”等于“actor 没有收到该事件”。
3. **Router 层（保守）**：`wrappedSink` 先 `channelSafety.MarkModelEventObserved()` 再调用下游（`fallback_router.go:224-228`）；即使下游失败也已经标记，方向是保守的。

**结论（[事实]）**：适配器 seam 在副作用之前。L2 观察到“零 ModelEvent”时，可以断言本次 attempt 没有 broker 发布、没有 history append、没有工具派发；不能断言上游没有生成/计费或没有执行托管工具（见 §4.2）。

### 3.2 统计器是否覆盖全部 relevant events

- `observeProviderModelEvent` 对每个进入 actor 的 ModelEvent 无条件 `ModelEventCount++`，且在 `switch` 之前调用（`actor.go:570-625`）；覆盖 text、thinking、partial tool、tool delta、completed tool、turn finished、provider error 全部 kind。`CompletionMarker` 只在 `TurnFinished` 置位（`actor.go:622-624`）。
- 适配器只通过 `sink(ModelEvent)` 向 forwarder 交付内容（`openai.go:1350-1368`、`1667-1683`、`1715-1718` 等；`anthropic.go:632-685`、`672-685` 等）。不存在绕过 ModelEvent 直接写 broker/history 的路径。
- **但要注意：工具参数在适配器本地缓冲，只有部分工具会发进度事件。** `emitOpenAIToolProgress` / `emitAnthropicToolProgress` 只对 `CreatePlan`、`Write`、`PatchEdit` 发 PartialToolCall/ToolCallDelta（`openai.go:1913-1936`、`anthropic.go:1599-1622`）；`Shell` 等其他工具的参数即使完整到达，也要等到 `ToolLikeCompleted` 才发事件（`openai.go:1326-1368`、`anthropic.go:660-687`）。因此“零 ModelEvent”不能证明“模型没写过工具参数”，只能证明**没有工具进度/完成事件被交付，因而没有本地派发**；第一次 attempt 的本地 accumulator 随 body 丢弃，不会与第二次拼接。
- SSE 协议元数据：OpenAI Chat 在 `openai.go:850`、`872` 记录，Responses 在 `openai.go:1638` 记录，`[DONE]` 在 `openai.go:1588`；Anthropic 在 `anthropic.go:602`，`[DONE]` 在 `anthropic.go:586`。两个适配器都覆盖。
- `StreamDiagnostics` 的 attempt 级字段在每次 `BeginHTTPAttempt` / `BeginStreamRecoveryAttempt` 时清零（`stream_diagnostics.go:283-332`）；`RawByteCount`/`LastSSEEventType` 只反映**最后一次 attempt**。这是后文观测缺口的来源，不影响“当场是否零 model event”的判断。

**0 会不会是观测盲区？** 对“是否进入 actor”这个问题不会：sink 包装器在 actor 之前置位，actor 计数也在 switch 之前。真正的盲区是**语义之外的上游副作用**，不是计数覆盖（[推断]）。

### 3.3 现有诊断中的两个误导点

1. `providerRetryObservation` 在检查字节数之前，对 `StreamTruncatedError{Err:nil}` 直接返回 `missing_completion_marker`（`actor.go:846-850`）；它没有表达“有字节但零事件”这一类别。`raw_byte_count` 是独立字段（`actor.go:898`），现场仍能看到 14，但 `retry_suppression_reason` 会误导读者以为问题是“缺完成标记”而不是“字节安全门禁”（[事实]）。
2. `FallbackSafetyInfo.SideEffectObserved` 在生产代码中没有 `MarkSideEffectObserved` 调用点（grep 仅测试命中；定义在 `types.go:290-297`）。因此 `SideEffectObserved` 实际恒为 false。当前 fallback 门禁仍靠 `ModelEventObserved`（在 sink 之前置位）保持保守；但若未来把重试决策移到 router 并依赖 `SideEffectObserved`，会出现盲区（[事实+风险]）。

## 4. 零模型事件能证明什么、不能证明什么

### 4.1 可以证明

在“本次调用”范围内：

- 没有 text/reasoning delta 发布，也没有 `ProviderAccumulatedText/Reasoning` 累积（`actor.go:1101-1138`）。
- 没有 partial tool / tool delta / completed tool 发布（`actor.go:1194-1233`）；`handleToolInvocation` 只在 `ToolLikeCompleted` 分支调用（`actor.go:1234-1275`），因此没有 history 中的 tool_call、没有 exec/interaction 派发、没有 `PendingExecs/PendingInteractions` 新增。
- 没有 `TurnFinished`，因此没有 usage/finish_reason 持久化（`actor.go:1277-1293`）。
- 没有 `ProviderError` ModelEvent；若 provider 返回终端错误，要么走 error 返回，要么走 `ModelEventKindProviderError`（`actor.go:1294-1298`），后者也会被计入并阻断恢复。
- 文本不会“先发布未持久化”：text delta 立即发布（`actor.go:1115`），只要发布过就已经有 ModelEvent，恢复被阻断；零事件时两者都不存在。

### 4.2 不能证明

- **上游未生成/未计费**：HTTP 200 表示请求已被接受；14 字节可能包含已生成的 token。BYOK 只在 `TurnFinished` 收到 usage 时记录（`openai.go:1306-1325`、Chat/Anthropic 的 usage 路径），失败 attempt 的 usage 不会落账。重试会增加一次输入（以及可能的输出）计费（[未知/接受的代价]）。
- **未执行 provider 托管工具**：见下。
- **14 字节不是语义内容**：即使其中包含被截断的语义片段，它也没有到达 forwarder，且 response body 会被丢弃；不会与第二次响应拼接。真正需要避免的是“把第一次的字节送进第二次的 decoder”，这由“新建 streamOnce/新 scanner”消除（[推断]）。

### 4.3 托管工具例外（硬约束）

本仓库的 OpenAI Responses 路径会在满足条件时注入 provider 原生图片生成工具：

- `openai_image_generation.go:11-28`：`OpenAIImageGenerationEnabled && 工具列表含 GenerateImage && 用户文本像图片生成请求` 时注入 `{"type":"image_generation"}`。
- `openai.go:1389-1412`：收到 `response.output_item.added`（image_generation_call）或 `response.image_generation_call.partial_image` 才发 `PartialToolCall` ModelEvent（`openai.go:1535-1538`、`1685-1699`）；在那之前截断，ModelEvent 计数为 0。但“零事件”只说明 provider 尚未回报该 item，不说明服务端尚未开始生成。
- 这意味着：**provider 可能已经在服务端生成/计费了一张图片，而本地看不到任何 ModelEvent**。此时自动重试会造成重复的远端副作用与费用，属于工单所说的“不确定工具副作用”，不能靠“零事件”证明安全。

因此推荐方案必须增加一条正向门禁：**实际发出的请求不含 provider 托管工具时才允许自动恢复**。判定应基于实际序列化后的 tools（或与注入逻辑相同的 `shouldExposeOpenAIResponsesImageGeneration`），不能只看配置开关。当前 `runStreamWithZeroEventRecovery` 没有这条门禁；这是 `not-ready` 的首要原因（[事实+推断]）。现场请求的实际工具列表未被日志记录，无法证明当时不含托管工具（[未知]），最小探针见 §7。

### 4.4 非语义事件、usage、部分工具调用如何处理

| 事件类别 | 是否产生 ModelEvent | 是否阻断恢复 | 说明 |
|---|---|---|---|
| SSE 注释、空行、心跳 | 否 | 否 | 字节已读但无可解析内容；记录 `raw_byte_count` 即可 |
| `response.created` / `in_progress`、Anthropic `message_start` | 否 | 否 | 生命周期事件，无下游效果 |
| `response.output_item.added`（function_call，无 args） | 否 | 否 | 只建立适配器本地 accumulator，未派发；重试丢弃该本地状态（`openai.go:1487-1527`） |
| `response.function_call_arguments.delta`；Anthropic tool `content_block_start` | **条件性**：仅 `CreatePlan`/`Write`/`PatchEdit` 发 PartialToolCall/ToolCallDelta；其他工具此时不发事件 | 仅当发了事件时阻断 | 未发事件时参数只在适配器本地 accumulator；未派发，重试丢弃本地状态（`openai.go:1913-1936`、`anthropic.go:1599-1622`） |
| tool `content_block_stop` / `response.output_item.done` / Chat `finish_reason=tool_calls` | 是（ToolLikeCompleted） | 是 | 进入 `handleToolInvocation`，有 history+dispatch（`actor.go:1234-1275`） |
| text/reasoning delta | 是 | 是 | 已发布 |
| `TurnFinished` / `[DONE]` / `response.completed` | 是 | 是 | 成功或已收口；不再需要恢复 |
| usage-only 帧（无 choices/无完成） | 否 | 否 | 适配器本地累计，未持久化；重试会丢失该 usage（不可知费用） |
| provider error / terminal | 否（error 返回）或 `ProviderError` ModelEvent | 是 | `IsRecoverableTruncatedStreamError` 已排除 terminal/idle/context |

**建议**：不要用 `LastSSEEventType` 非空来阻断（有些非语义事件也会被记录），也不要用字节数阈值；用“零 ModelEvent + 错误类型 + 2xx + 无托管工具 + 预算”的合取（[推断]）。

## 5. 方案比较

### 5.1 保持现状（手动继续）

- 行为：不自动恢复，终止本轮；用户重新发消息，forwarder 从同一 conversation 的本地历史继续。
- 优点：零额外上游费用、零新代码、零新风险；与现场 04:19:50 的实际恢复路径一致（[事实]）。
- 缺点：用户必须自己发现并继续；agent 长时间任务在失败点停住；错误文案此前还误导（WS-A 正在修）。
- 删除测试：本方案就是“删除自动恢复层”后的系统，系统仍能工作，只是恢复靠人（[事实]）。

### 5.2 低层 raw-byte 重放/在同一 body 包装器内重发

- 做法：放开 `retryingStreamBody` 的 `rawBytes` guard（`retry.go:528-550`、`707-714`），在 `Read` 内换 body 重发。
- 致命问题：`bufio.Scanner` 在 `streamResponses`/`streamChatCompletions` 中创建于 body 之外（`openai.go:1573-1575`、`anthropic.go:574-575`），其内部可能已经持有上次 body 的部分字节。`retry.go:537-539` 的注释明确说明：任何 raw bytes 后重试都可能把上一条响应的残帧与下一条响应拼在一起。`sawStreamEvent` 由 scanner 在 body.Read 之后设置，14 字节的部分行可能尚未置位，因此 `canRetry()` 仍为 true，反而更容易触发该风险。
- 若把 14 字节缓存后“重放”到新 decoder：部分帧本身不构成完整事件，重放不能补全响应；仍需新请求，且必须丢弃旧字节；没有收益，只增加状态。
- 结论：**拒绝**。除非连 decoder 一起重建——那就是方案 5.3。

### 5.3 单次模型调用新请求 + 独立解码（推荐候选）

- 做法：扩展 `runStreamWithZeroEventRecovery`，在 `modelEventObserved==false` 时允许“有原始字节”的恢复；新增合取门禁（见 §6），复用已有 `streamOnce` 重新发请求；新调用天然创建新 body、新 scanner、新适配器局部状态。
- 优点：
  - 改动集中在一个函数，不改变 forwarder 历史/消息顺序/模型调用 ID；
  - 输入快照是 `driveProvider` 一次捕获的 `ProviderRequest`（`service.go:1699-1787`），恢复不重新编译会话；
  - 预算/fallback 已接线：恢复请求消费共享 attempt，`FallbackMaxAttempts=1` 防递归；
  - 零事件时 forwarder 本地状态没有可见副作用（§3.1），恢复在 **forwarder 状态意义上**等价于“第一次尝试从未发生”；这不等于上游未计费、未执行托管工具。
- 缺点/代价：
  - 最多多一次上游请求（输入 token，可能还有输出 token）；
  - 恢复尝试会重新获得首事件 600s / 整呼 7200s 的活性窗口（`recovery_policy.go:17-20`；`liveness.go:88-104` 创建 call timer，`startHTTPAttempt` 每次重置首事件 timer），可能拉长尾延迟；
  - 恢复失败后，第一次 attempt 的 raw bytes 仍在 `channelSafety` 中，会阻断 fallback（保守，但意味着“恢复失败=终止”而非“再切渠道”）；
  - 恢复成功后，attempt 1 的 14 字节/事件类型会被 `BeginStreamRecoveryAttempt` 清掉，现有终态日志看不到（需补字段）。
- 删除该层：回到方案 5.1，零字节场景仍由 L1/L2 处理，不影响既有行为。
- 证伪条件（任一成立即不建议实施）：
  1. 任一生产适配器存在“不经过 ModelEvent 就产生用户可见/持久化副作用”的路径；
  2. 无法在请求实际序列化层面排除 provider 托管工具；
  3. 恢复请求无法证明输入快照与第一次逐条逐序一致（例如请求构建含随机/时间字段）；
  4. 额外一次上游计费/延迟不可接受。

### 5.4 现有 continuation

- 现有 L5 在零输出场景被 `ParentText=="" && !hasReplayableReasoningPayload(...)` 阻断（`stream_continuation.go:191-193`）；默认关闭（`stream_continuation.go:136-140`）。
- 若为它放开内容门禁：它会先 `flushFailedProviderOutput`、写 usage partial、追加一条 `stream_continuation` prompt entry（`stream_continuation.go:453-473`），再以 `ContinuationIndex>0` 启动下一 pass，且 `compiled.Tools=nil`（`service.go:1720-1722`）。这对“零输出”不是等价重放：会改变历史结构、去掉工具、增加 overlap 逻辑，且仍需 120s deadline。
- 结论：**不适用**。零输出恢复应是一次干净的新请求，而不是“续写”协议。

### 5.5 推荐

推荐 5.3，但只在 §6 的门禁全部满足时；否则保持 5.1。**不推荐** 5.2；**不采用** 5.4。

## 6. 推荐方案的闭门清单

| 门槛 | 现有证据/机制 | 结论 | 缺口/最小探针 |
|---|---|---|---|
| 本次调用无已发布/已持久化有效事件 | 适配器 `modelEventObserved` 在 sink 前（`retry.go:253-257`）；forwarder 只在 sink 内发布/派发（`service.go:2000-2009`、`actor.go:1077-1301`）；text/reasoning/tool 映射为 ModelEvent，usage 随 `TurnFinished` 交付 | **可证明（当前两个适配器）** | 合成流验证 14 字节场景下 sink 调用次数为 0 |
| 无 dispatched/不确定工具副作用 | 客户端工具只在 `ToolLikeCompleted` 派发；零事件时不进入。但零事件**不排除**模型已流式生成工具参数（适配器本地缓冲，未发布，随 body 丢弃） | **对客户端工具可证明“未派发”；对 provider 托管工具不可证明** | 新增“实际请求不含托管工具”门禁；用 `image_generation` 合成请求做负例；用 Shell 参数完整到达但未完成的合成流证明不派发 |
| 无相关 pending 状态 | 恢复发生在 `Stream` 内，不向 actor 投递任何事件；输入快照在 `driveProvider` 固定；`PendingExecs/PendingInteractions/PendingCheckpoint` 不会被该 attempt 修改 | **可证明（按构造）** | forwarder 级合成测试断言恢复前后 pending 计数不变；若未来上移到 forwarder 层，必须显式检查 |
| 上下文未取消 | `ctx.Err()!=nil` 直接返回（`retry.go:259`）；liveness/cancel 通过 context 传播；恢复请求仍受同一 call context | **可证明** | 取消/超时负例 |
| 输入快照逐条逐序一致 | 第二次 `streamOnce` 使用同一 `req`（`retry.go:273`）；`Messages/Tools` 未重编译；payload 在 `streamOnce` 内由同一 req 构建，构建闭包未见随机/时间字段（`openai.go:509-522`、`1052-1065`、`anthropic.go:329-344`） | **可证明（需测试钉死）** | 用 mock server 捕获两次请求体，断言 canonical hash 相等 |
| 独立 response decoder | 每次 `streamOnce` 新建 `bufio.Scanner`（`openai.go:1573`、`anthropic.go:574`）；恢复不复用第一次的 body/scanner/accumulator | **可证明** | 合成流测试：第一次残帧 + 第二次完整流，断言无拼接、无重复事件 |
| 有限重试/延迟预算 | `StreamRecoveryAttempt>=1`（`retry.go:259`）、`StreamRecoveryAttempts>=1`（`retry.go:265`）、`FallbackMaxAttempts=1`（`retry.go:272`）保证最多一次新请求；恢复请求经 `doProviderRequest` 消费共享 fallback attempt（`retry.go:381`） | **预算可证明；尾延迟需决策** | 首事件 600s 仍是每 attempt 重置（`liveness.go`）；建议为恢复 attempt 设更短上限或明确接受 |
| 与既有 retry/fallback/continuation 总预算去重 | L1 只在零字节触发，与“有字节”互斥；L2 一次性；L3 因 raw bytes 在恢复失败后阻断切换；L5 因零持久化内容阻断 | **可证明（保守）** | 负例：恢复失败后不得切渠道、不得触发 continuation；共享 budget 计数断言 |
| HTTP 200 未保证上游未计费 | 无任何代码能证明；usage 只在 `TurnFinished` 记录 | **不可证明** | 只能作为用户接受的代价；日志不得声称“未计费” |
| 错误保留与可观测性 | 现有 `raw_byte_count`、`last_sse_event_type`、`stream_recovery_attempts`、`close_cause`、`error_category`、`model_event_count`、`tool_dispatch_state`、`downstream_published` 等（`actor.go:883-934`） | **部分具备，需补** | 预恢复字段见 §8；恢复 attempt 的 `http_attempt` 会重置为 1，需额外总次数/序号 |

**逐条结论**：门槛 1、3、4、5、6、7（预算部分）可在当前代码结构内闭合；门槛 2 需要新增托管工具排除；门槛 8 的“费用”不可证明；门槛 9 需要补字段。因此当前不能宣称“已批准可实施”。

## 7. 合成验证计划（不运行真实模型）

全部使用 `httptest`/mock sink，不访问真实 provider。

### 7.1 正例

1. **HTTP 200 + 空 body + EOF**（零字节）：既有 L1/L2 行为回归，断言只发起一次新请求、`StreamRecoveryAttempts=1`。
2. **HTTP 200 + 注释/心跳 + EOF**（例如 `: ping\n\n`）：raw bytes>0、零 ModelEvent、`StreamTruncatedError{Err:nil}`；断言恢复发起一次，第二次使用新 scanner，第一次 sink 调用为 0。
3. **HTTP 200 + 14 字节部分 `data:` 行 + EOF**：模拟现场；断言 raw bytes=14、`LastSSEEventType` 为空、恢复发起一次、第二次完整流按序到达。
4. **HTTP 200 + 完整非语义事件（`response.created`）+ EOF**：零 ModelEvent；断言恢复允许（若最终决定非语义事件不阻断），且不产生任何 broker/history 事件。
5. **Anthropic 对等用例**：`message_start` + EOF、部分 `data:` 行 + EOF；确认两个适配器行为一致。

### 7.2 负例（必须不重试）

1. text delta 已发出后截断；
2. reasoning/thinking delta 已发出后截断；
3. partial tool call / tool call delta / tool `content_block_stop` 后截断；
4. `ToolLikeCompleted` 已进入 `handleToolInvocation`（sink 内发生 history append/dispatch）后截断；
5. context canceled / deadline / stream idle timeout；
6. JSON 解码残片（完整行但 `json.Unmarshal` 失败，`StreamTruncatedError` 之外的 syntax error）；当前 `IsRecoverableTruncatedStreamError` 已排除，测试钉死；
7. provider terminal（`response.failed`、`error` 事件、Anthropic `error`）；
8. 完成标记已出现（`[DONE]` / `response.completed`）；
9. 预算耗尽：`HTTPAttempt>=maxAttempts`、fallback `Remaining()==0`、`StreamRecoveryAttempts>=1`；
10. **托管工具请求**：`OpenAIImageGenerationEnabled` + GenerateImage 意图 + `image_generation` 实际注入；断言不恢复（这是新增门禁的核心负例）；
11. fallback 叠加：第一次 raw bytes+零事件，恢复请求失败（如 429）；断言不再切换渠道、只记录一次恢复；
12. continuation 叠加：在启用 continuation 的测试配置下，恢复失败且零持久化内容；断言 `stream_continuation_suppressed` 原因为 `no_persisted_text_or_reasoning`，不新增 continuation prompt entry。

### 7.3 顺序与副作用断言

- 第一次 attempt 的 sink 调用次数必须为 0；第二次的 ModelEvent 序列与“只跑第二次”的对照完全一致。
- 两次请求体 canonical hash 相等（mock server 捕获 `r.Body`，比较规范化后的 hash；不落盘正文）。
- 恢复前后 `PendingExecs/PendingInteractions/PendingCheckpoint` 计数不变；`history` 无新增；`broker` 只看到第二次 attempt 的事件。
- 恢复成功后 `provider_stream_finished` / `model_call_final` 的 `stream_recovery_attempts=1`，且不出现重复 `model_call_id` 终态。

## 8. 错误保留与可观测性（最小字段）

不新增治理层，只复用现有 debug/审计通道，字段全部为计数/枚举/哈希：

- 现有可用：`model_call_id`、`provider_pass`、`http_attempt`、`http_status`、`raw_byte_count`、`last_sse_event_type`、`last_sse_event_id_hash`、`last_sse_sequence`、`stream_recovery_attempts`、`close_cause`、`error_category`、`retry_suppression_reason`、`protocol_final_status`、`model_event_count`、`partial_tool_count`、`completed_tool_count`、`dispatched_tool_count`、`tool_dispatch_state`、`downstream_published`、`potential_side_effect`（`actor.go:883-934`）。
- 建议新增（只描述第一次 attempt，避免被 `BeginStreamRecoveryAttempt` 清掉）：
  - `recovery_trigger`：`zero_byte_eof` / `raw_bytes_eof` / `transport_eof` / `missing_completion_marker`；
  - `pre_recovery_raw_byte_count`、`pre_recovery_last_sse_event_type`、`pre_recovery_close_cause`、`pre_recovery_http_attempt`、`pre_recovery_error_category`；
  - `recovery_outcome`：`succeeded` / `failed`；
  - `hosted_tool_present`：布尔（用于解释为何未恢复）。
- attempt 关联：恢复保持同一 `model_call_id` 和 `provider_pass`，不新建逻辑调用；`stream_recovery_attempts` 已能表达“发生过一次恢复”。但恢复请求走的是新的 `doProviderRequest` 循环，`BeginHTTPAttempt`（`retry.go:358`）会把 `http_attempt` 从 1 重新计数；终态只显示最后一次，建议增加“本逻辑调用累计 HTTP 请求数”或把 `pre_recovery_http_attempt` 与最终值并列展示。
- 禁止：不得记录 14 字节原文、SSE payload、tool 参数、Blob key、请求头/凭据。`RecordSSEEvent` 已有 response ID 短哈希（`stream_diagnostics.go:259-281`），保持。
- 用户可见错误：恢复失败时仍展示最终错误；恢复成功则不展示第一次失败。WS-A 的“HTTP 200 / response stream incomplete”文案与本文分析独立，不改变上述安全判定。

## 9. Design Readiness 与待决策项

### 9.1 结论

- **`Design Readiness=not-ready`（可收敛）**。不是“方案不可行”，而是以下承重条件尚未闭合：
  1. “实际请求是否含 provider 托管工具”的排除门禁尚未实现；现场工具列表未记录（[未知]）。最小探针：用 `OpenAIImageGenerationEnabled` + GenerateImage 意图构造请求，断言 `image_generation` 被实际注入且恢复被抑制；同时为现场请求补一条“工具类型/数量”的安全诊断（不含名称正文）。
  2. 预恢复观测字段缺失；恢复后 `http_attempt` 重置，第一次 14 字节/事件类型不可见。最小探针：合成流测试 + 字段断言。
  3. 合成验证计划（§7）尚未运行；本文未构建/测试，不能把“代码上可闭合”当成运行证据。
  4. 恢复 attempt 的首事件/整呼超时仍沿用 600s/7200s，尾延迟是否可接受需用户决定。
- **不可证明项**：HTTP 200 后上游是否计费、是否已在服务端执行托管工具。前者只能作为接受的代价；后者必须通过“无托管工具”门禁排除，而不是证明不存在。

### 9.2 需要用户决策的一个聚焦项

**是否为“HTTP 200 + 有字节但零模型事件 + 缺完成标记”启用同一次逻辑模型调用的单次自动重发？**

- 选项 A（推荐，若接受代价）：按 §6 门禁实现一次新请求；最多多一次上游调用，可能多一次输入/输出计费；恢复失败仍终止（不切渠道、不 continuation）。
- 选项 B：保持现状，仅修错误文案与诊断，不自动重试；恢复继续由用户手动继续。
- 选项 C：实现自动重发，但为恢复 attempt 设置更短的首事件/总时限（例如 30s），以控制尾延迟；需要明确该时限与既有 liveness 的关系。

该决策不属于“技术选型”：它改变失败语义、上游费用与用户等待行为，应由用户确认。未确认前不进入实现。

## 10. 证据锚点索引

- 现场：`docs/features/subagent-runtime-stability/evidence/interrupted-resume-stream-decode.md:12-13`。
- 低层 raw-byte guard：`internal/backend/agent/model/retry.go:519-582`、`700-862`。
- 零事件恢复：`internal/backend/agent/model/retry.go:244-274`。
- 可恢复截断判定：`internal/backend/agent/model/retry.go:627-647`。
- 安全快照/输出门禁：`internal/backend/agent/model/recovery_policy.go:81-105`。
- fallback 输出门禁：`internal/backend/agent/model/fallback_router.go:224-250`、`309-338`。
- 截断分类：`internal/backend/agent/model/provider_failure.go:167-194`；`http_error.go:320-323`。
- 诊断重置/快照：`internal/backend/agent/model/stream_diagnostics.go:283-332`、`394-440`。
- 适配器 sink/完成标记：`openai.go:394-399`、`1052-1069`、`1293-1305`、`1573-1775`；`anthropic.go:209-213`、`329-348`、`429-441`、`574-605`、`756-763`。
- actor 事件应用/统计：`internal/backend/forwarder/actor.go:570-625`、`836-881`、`1077-1301`、`1365-1519`。
- provider 执行入口：`internal/backend/forwarder/service.go:1616-1829`、`2000-2020`、`2023-2180`、`2535-2581`、`2923-2977`。
- continuation：`internal/backend/forwarder/stream_continuation.go:136-200`、`396-402`、`453-517`。
- 托管图片生成：`internal/backend/agent/model/openai_image_generation.go:11-28`；`openai.go:1389-1412`、`1535-1545`。
- 现有测试契约（raw bytes 阻断重试）：`internal/backend/agent/model/retry_test.go:1374-1423`；`openai_stream_test.go:722`；`provider_failure_test.go:124`。

## 11. 本次未做的事

- 未修改任何产品代码或测试；未新增重试逻辑或开关。
- 未运行真实 provider、未构建/安装/重启、未 commit/push。
- 未读取真实配置、会话、凭据或 14 字节正文。
- 未修改 `task/todo.md`、`plan.md`、`process.md`、PRD/Design；由主控统一整合。
