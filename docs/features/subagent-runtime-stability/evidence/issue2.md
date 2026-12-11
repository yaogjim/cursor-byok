# 问题二：BidiAppend 诊断与隔离证据

范围：WS-B，计划 §3 B1–B3。目标链路是 Cursor → MITM → 本地 BidiAppend → sequence → stream actor → 结果持久化/回传。本轮依次完成 B1 观测接线、B2 隔离复现与 B3 定向修复；不接触真实会话、真实日志或运行实例。日期：2026-12-09。

## 结论摘要

- **B1 已完成接线**：MITM transport error 分类、BidiAppend 阶段/取消观察、慢 actor 命令、存储锁等待与真实写入字节、pending exec 分类均进入真实 `observability.Capture`，并由本地 Recorder 落盘验证。交付状态：`verified-partial`（合成事件 + 真实 Recorder JSONL；未跑真实流量）。
- **B2 已复现机制，但未证明昨日 60s/502 的根因**：慢存储阻塞、同会话跨 actor 取消互等、sequence 缺号/重复/真实 HTTP 取消持 ticket 均有隔离证据；生产真实时序、真实锁等待分布与历史日志未读取，不能把机制复现等同于昨日根因闭合。
- **B3 已按主控设计实施并通过回归**：run 取消前移到派发前、BidiAppend actor 等待监听请求 ctx、取消命令先入队再按 ctx 有界等待、仅取消有在途工作的 stream、测试钩子改为 Service 实例原子指针。定向与全包 `-race`、全包常规测试、MITM 测试、`go vet` 均通过。交付状态：`verified-partial`（合成回归 + 真实 BidiAppend 入口 + 本地 store；未跑真实流量）。
- B3 修改了取消等待行为，但取消仍走 `handleCancelIntent` 与既有落盘语义，未改变 provider 取消语义。

## B1 实际接线与持久化位置

| 事件 / 字段 | 触发点 | 持久化 |
|---|---|---|
| `transport_error_kind`：`response_header_timeout`、`upstream_timeout`、`connection_refused`、`connection_reset`、`request_canceled`、`other` | `internal/mitm/service.go` 的 `backend_forward_finished` transport error 分支，`classifyBackendTransportError` | 结构化 `Capture`；error 级事件进入 `diagnostics/diagnostics*.jsonl`，不写原始错误与 URL |
| `bidi_stage_timing`：`stage`、`result`、`command_kind`、`append_seqno`；顶层 `DurationMS`、`CursorRequestID`、`ConversationID`、`Status`、`SemanticOutcome`、`Severity`、`ErrorCategory` | `internal/backend/forwarder/stage_diagnostics.go`；阶段 `sequence_wait`、`decode`、`dispatch`、`stream_lookup`、`late_recovery`、`actor_wait`、`handler_total` | 直连 `observability.Capture`（`service.debug.capture`），不生成会话调试 payload；失败/取消为 WARN/ERROR 诊断 |
| 取消阶段语义 | `beginBidiRequestTrace` 的 watcher 读取 `activeStage`；`service.go` 在 `Acquire`、decode、dispatch 前 setStage，`actor.go` 在 stream 查找、迟到恢复、actor 等待前 setStage | 取消时记录当前活跃阶段与 `request_canceled`，不等待阻塞结束才更新 |
| `actor_command_timing`：`command_execute`、`command_kind`、耗时 | `actor.go` 单 actor 循环，仅超过阈值记录 | `Capture`，WARN 诊断 |
| `session_store_io`：`lock_wait` / `write`、`store_category`（`conversation_lock`、`conversation_state`、`conversation_context`、`transcript`）、`written_bytes`、耗时 | `file_store.go` 的 `lockConversation`、`writeJSONObserved`、transcript 写入；observer 由 `service.go` 构造器注入 | `Capture`，WARN/ERROR 诊断；`written_bytes` 取实际 `Write` 返回值，短写返回 `io.ErrShortWrite` |
| `pending_exec_observation`：`message_class`、`kind`、`phase`、`disposition` | `service.go` 的 `handleExecResult` / `handleExecControl` 各类 `!found`、迟到恢复、后台 shell、已完成执行分支 | `Capture`；`missing` / `missing_control` 为 ERROR，`error_category=pending_exec_not_found` |

脱敏边界：阶段诊断只组装固定枚举、计数与耗时；额外字段经 `stageDiagnosticFieldKeys` 与值类型校验，业务文本、提示词、工具正文、API key、原始请求体、任意错误串均不进入事件。`debug_recorder.go` 中原先为 LogRuntime 投影追加 stage 白名单的改动已移除，阶段事件不再经过该投影。

### basic / full / off 行为（与批准契约一致）

阶段诊断通过既有 `Capture` 入口直连 recorder：

- `basic` / `full`：WARN/ERROR 事件写入 `diagnostics/diagnostics*.jsonl`；两种模式都不会因阶段诊断生成 payload 文件（测试断言 `payloads/` 为空）。
- `off`：Recorder 拒绝所有事件，阶段诊断同样不落盘。这是用户全局关闭诊断的既有策略，不是 B1 接线遗漏；未为绕过该策略修改全局日志或会话 payload。
- 无 capture recorder 时 `stageCapture()` 为空，事件直接被跳过，不 panic。

## B1 验证命令与结果

```bash
go test ./internal/backend/forwarder -run 'TestBidiStage|TestActorCommandTiming|TestConversationStoreObserver|TestPendingExec|TestStageDiagnostics' -count=1
# ok cursor/internal/backend/forwarder 0.515s

go test ./internal/mitm -run 'TestClassifyBackendTransportError|TestBackendForwardTransportErrorKindReachesCapture|TestBackendUnavailableDiagnosticsPersistTransportKind' -count=1
# ok
```

覆盖点：

- `TestStageDiagnosticsPersistToRealDiagnosticsJSONL`：本地真实 `observability.NewRecorder`（basic），Close 后读取 diagnostics JSONL，断言 `bidi_stage_timing`、`session_store_io`、`pending_exec_observation` 均落盘，Severity 分别为 warning/warning/error，`written_bytes=4321`、`kind`、`phase` 存在，敏感 marker 不落盘。
- `TestStageDiagnosticsCaptureModeBehavior`：basic/full 落盘且不产生 payload；off 不产生 diagnostics 分片。
- `TestBidiRequestTraceCancelReportsActiveStage`：ctx 取消发生在 `actor_wait` 时，记录 `stage=actor_wait`、`result=canceled`、`error_category=request_canceled`、`severity=warning`，`handler_total` 标记取消。
- `TestConversationStoreObserverReportsActualBytesAndLockWait`：真实 store 观察 lock_wait 与 conversation_state/context 写入，写入字节数 > 0。
- MITM 测试：7 类错误分类；closed port → `connection_refused`；替换 transport → `response_header_timeout`；真实 Recorder 落盘 `backend_available`、error、`connection_refused`、规范化 Route，query 中的敏感值不落盘。

## B2 隔离复现（只证明机制，不等同昨日根因）

所有用例使用临时目录、合成请求与本地替身，未接触真实会话或运行实例。命令：

```bash
go test ./internal/backend/forwarder -run 'TestRepro|TestSequence|TestBidiAppendCanceledDuringActorWait' -count=1 -v
# PASS，共 4.02s
```

### 用例 1：慢存储持锁阻塞 BidiAppend / 取消 / 结果

`TestReproSlowStoreBlocksBidiAppendCancelAndResult`：在真实 `ConversationFileStore` 的 `conversation_context` 写入处人为阻塞（此时持有 `stream.mu`），并发派发 metadata、exec_result、cancel。三个请求在 500ms 观察窗口内均未完成；释放后 append 与三个派发都在 5s 内返回确定结果。

判断：**机制命中**——持锁同步存储一旦变慢，会串行阻塞同会话其他派发。边界：这是通过 observer 人为注入的阻塞，只证明“慢存储会拖住链路”，不证明昨日 60s/502 由存储慢导致；没有真实锁等待时长分布或历史日志证据。

### 用例 2：同会话跨 actor 取消循环等待

`TestReproCrossActorCancelWaitKeepsBothActorsWaiting`：

- 用真实 `dispatchInboundIntentWithTrace`（与 `BidiAppend` 派发路径相同）并发派发两个同会话 run。
- 测试钩子 `streamActorCommandTestHook` 仅在命令出队后、`handleStreamCommand` 前建立同步点，把“两个 run 都已被各自 actor 取到”的时序窗口固定下来；生产路径该钩子为 nil，不改变行为。
- 放行后两个 actor 的 run handler 都进入 `cancelOtherConversationActors` → `postStreamCommandWait`，互发的取消停留在对方 mailbox。
- 有界抓取 goroutine 栈（1MB 上限，截断即失败）：同时存在 **2 条**包含 `handleRunIntent` + `cancelOtherConversationActors` + `waitPostedStreamCommand` 的 actor 栈，以及 **2 条**包含 `dispatchInboundIntentWithTrace` + `waitPostedStreamCommand` 的派发栈；输出 `handler_waits=2 dispatch_waits=2 lenA=1 lenB=1`。
- 匹配到等待链的栈中不含 `appendConversationEntries`、`lockConversation`、`writeJSONFileAtomicCount`、`observeSessionStoreIO` 帧，可排除该窗口内的存储/文件锁等待。
- 500ms 观察窗口内两个 mailbox 均未被消费。

判断：**窗口内循环等待机制命中**。仅声明观察窗口内双方都在同步等待对方 actor，不声明进程级永久不可终止。可达性：生产 `BidiAppend` 同样调用该派发函数；复现需要两个同会话 run 在对方取消到达前都已出队，这是真实存在的时序窗口，但本用例通过测试钩子固定该窗口，未在真实流量中观测到。

边界：用例结束时保留两个阻塞的 actor/派发 goroutine（仅属本测试 Service 实例）；钩子为测试专用接缝，生产为 nil。

### 用例 3：sequence 缺号、重复、取消与真实 ticket 链

- `TestSequenceMissingNumberWaitsUntilDeadline`：seq=2 缺 seq=1 时等待到 ctx 截止（150ms），返回 `DeadlineExceeded`。
- `TestSequenceOutOfOrderReleaseUnblocks`：seq=2 在前序释放前只能等待；释放后正常获得执行权。
- `TestSequenceDuplicateSemantics`：固化现有语义——seq=1 在前序完成后按“新请求复用”重启；seq>1 在前序未完成时等待、完成后识别为 stale，不二次派发。
- `TestSequenceUnreleasedHolderBlocksLaterAppends`：仅验证 ticket 级机制（未 Release 则后续 append 等待），明确不声明真实取消。
- `TestBidiAppendCanceledDuringActorWaitKeepsSequenceTicket`：真实 `BidiAppend` 入口，seq=1 的 metadata 命令被 actor 钩子挡住；取消其请求 ctx 后 200ms 内 handler 未返回（未监听 HTTP ctx），seq=2 在 ticket 未释放时 300ms 内无法推进；放行命令后 seq=1 返回并释放 ticket，seq=2 随即完成。

判断：缺号/重复属于既有顺序约束，非缺陷；**真实取消后仍持有 ticket 并阻塞后续 append 的链路已命中**。边界：metadata 为合成心跳，未涉及真实 provider 或业务文本。

## B3 定向修复（按主控设计）

### 设计要点与实施位置

1. **消除 actor→actor 循环等待**：run 的同会话取消从 `handleRunIntent` 内部前移到 `dispatchInboundIntentWithTrace`，位于 stream 解析与 `commandKind` 判定之后、run 命令入队之前，仅 `Kind=run` 且非 `Prewarm`（`internal/backend/forwarder/actor.go:161-171`）。取消仍同步调用 `handleCancelIntent` 并等待落盘，未改成异步取消，也未绕过 `handleCancelIntent` 直接调 `ProviderCancel`。
2. **只取消真正有在途工作的 stream**：`streamHasInFlightWork`（`actor.go:1907`）在 `stream.mu` 下判定：终态→false；`ProviderActive`、`Phase` 非空且非 Idle、`PendingProviderAction` 非 none、pending execs/interactions 非空→true；仅占位、尚未开始 run 的 stream 跳过，由各自 run 正常入队。由此两个同会话 stream 均预创建时并发派发 run 不会互发取消。
3. **BidiAppend actor 等待监听请求 ctx**：`postStreamCommandWaitContext`（`actor.go:280`）入队前检查 ctx；命令成功入队后，`waitPostedStreamCommandContext`（`actor.go:336`）同时监听 `done` / `result` / `ctx.Done()`。请求取消时 handler 立即返回 ctx 错误并释放 ticket；已入队命令仍由 actor 按 FIFO 执行，不跳过、不打乱顺序。非 Bidi 调用继续使用 `Background`（`postStreamCommandWait`）。
4. **cancel 命令不丢失**：`postStreamCommandWaitContextEnqueue`（`actor.go:284`）无论 ctx 是否已取消都先把 cancel 放入 mailbox，再按 ctx 有界等待；调用方取消只影响等待返回，cancel 仍会执行。`service.go:500-502` 将 dispatch 返回的请求 ctx 取消映射为 `connect.CodeCanceled`。
5. **测试接缝 -race 安全**：`streamActorCommandTestHook` 从包级全局变量改为 `Service.actorCommandTestHook atomic.Pointer`（`service.go:276-291`），`setActorCommandTestHook` 注入、生产保持 nil；actor 在命令出队后、`handleStreamCommand` 前调用（`actor.go:381`），不计入命令耗时。

### 回归断言（B2 三用例升级）

- `TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther`：同一会话两个 stream 均预创建，各自 mailbox 先入队一条带 result 的合成 FIFO 标记命令（不触碰 stream 状态、带 result 避免触发 `failStream`），再并发派发两个 run。hook 建立同步点并记录每条 stream 的命令顺序；断言两个 run 都在 5s 内进入 actor、派发错误均为 nil、stream 最终 settle、每条 stream 顺序为 `标记命令 → run`。修复前 `cancelOtherConversationActors` 会无条件向对方占位 stream 投递 cancel（B2 已复现同会话取消交换），该用例锁定“不互杀 + FIFO”不回归。
- `TestRegressionBidiAppendCancelReturnsAndQueuedCommandExecutesOnce`：真实 `BidiAppend` seq=1 metadata 被 actor 钩子阻塞；取消请求 ctx 后有界返回 `CodeCanceled` 并释放 ticket；dequeued 仍为 1 且 metadata 尚未落盘；seq=2 在 ticket 释放前 300ms 不推进；释放后 seq=2 完成；metadata 条目恰为 2 条、dequeued==2，证明已入队命令恰好执行一次。
- `TestRegressionRunDispatchCancelWaitHonorsRequestContext`：旧 stream 设为 `TurnPhaseProviderRunning`，钩子阻塞旧 metadata 模拟慢 actor；新 run 请求派发时 cancel 先进入旧 mailbox；取消 ctx 后 ≤2s 返回 `CodeCanceled`；释放后旧 stream 取消且 control 条目落盘，证明 cancel 未丢。
- `TestRegressionOldStreamCancellationPersistsBeforeRunExecutes`：旧 stream `ProviderRunning`；新 stream 预创建并初始化 checkpoint；钩子记录新 stream 顺序并阻塞前导 metadata；派发 run，等旧 stream canceled 后释放；run 执行时断言旧 stream 已终态、cancel 条目已落盘，新 stream 顺序为 `metadata → run`。
- `TestPostStreamCommandWaitContextCancelBeforeEnqueueDoesNotPost`：预取消 ctx 不投递命令，mailbox 为空且钩子未执行。

并发用例说明：上一版用 metadata 作为前导命令。测试直接向 mailbox 注入该命令，绕过了 sequence tracker；此时测试 goroutine 的 `OpenStream` 与 metadata handler 的既有无锁字段读取会触发 `-race`。真实 BidiAppend 路径中同一 request_id 的 append 由 sequence tracker 串行化（metadata handler 执行完才释放 ticket），该交错不由此路径产生，也不是 B3 引入。为保持 `-race` 干净且不削弱“双 stream 预创建 + 并发派发 + 前导命令先行”的时序，改用合成 FIFO 标记命令；未对该既有读取做范围外修改，遗留观察见缺口 7。

## 全包验证（B3 后）

```bash
go test -race ./internal/backend/forwarder -run 'TestRegression|TestPostStreamCommandWaitContext|TestSequence|TestReproSlowStore|TestBidiStage|TestActorCommandTiming|TestConversationStoreObserver|TestPendingExec|TestStageDiagnostics' -count=1
# ok cursor/internal/backend/forwarder 5.865s

go test -race ./internal/backend/forwarder -count=1   # ok 336.956s
go test ./internal/backend/forwarder -count=1         # ok 78.324s
go test ./internal/mitm -count=1                      # ok 0.516s
go vet ./internal/backend/forwarder ./internal/mitm ./internal/observability   # 无输出
```

## 长会话/结果一致性覆盖审计（2026-12-09）

范围：只审计 G3/G4 相关测试覆盖，并用临时目录、合成 ID 与本地 file store 补一个明确缺口；不修改产品代码，不接触真实会话、运行实例或外部模型。本节全部结论属于**本地测试/压力证据，不代表真实 Cursor 长会话或生产流量**。

### 六维覆盖矩阵（新增测试前）

| 维度 | 既有覆盖 | 判断 |
|---|---|---|
| 多轮/大量 conversation entries 或 pending execs 下正常追加 | `imported_history_test.go` 有 64 条循环；`subagent_store_test.go` 有 100 次 UUID 唯一性循环（不是结果压力）；无 200+ 条目 + 大量 pending exec 的追加用例 | **明确缺失** |
| 重复结果（同一执行 ID 重复提交）恰好一次 | `TestAppendSubagentToolResultIdempotent_*` 覆盖内存/file store、快路径、缺失父会话；`TestLateSubagentResultConcurrentAndFirstTerminalWins` 覆盖 8 并发重复；`TestPrepareTerminal_ConcurrentFirstWriteWins` 覆盖 first-write-wins；`execution_evidence_test.go` 覆盖 evidence 去重 | 小规模已覆盖；200+ 重复夹杂未覆盖 |
| 迟到结果（跨请求/取消后/恢复后）不丢失、不误写 | `TestLateSubagentResultAcrossRequests` 覆盖 5 种父请求状态；`TestLateSubagentResultRejectsUnprovenIdentity` 覆盖 9 类错误身份；`TestLateSubagentResultConcurrentAndFirstTerminalWins` 覆盖 prepared cancel 与 background 胜出；`subagent_crash_concurrent_test.go` 覆盖重启/崩溃窗口 | 机制已覆盖；大规模在线/迟到混合未覆盖 |
| 大量排队命令/取消窗口下不卡死、不并存错误 run | `TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther` 覆盖两个同会话 stream；`TestRegressionBidiAppendCancelReturnsAndQueuedCommandExecutesOnce` 覆盖单条排队 metadata 取消后仍执行一次；`TestRegressionRunDispatchCancelWaitHonorsRequestContext`、`TestRegressionOldStreamCancellationPersistsBeforeRunExecutes` 覆盖取消不丢 | 100+ 深队列未覆盖（本轮未选） |
| 慢存储/大文件下 append 延迟与锁等待 | `TestReproSlowStoreBlocksBidiAppendCancelAndResult` 单次阻塞 + 3 个派发；`TestConversationStoreObserverReportsActualBytesAndLockWait` 单次观测；`TestStageDiagnosticsPersistToRealDiagnosticsJSONL` 单次 `session_store_io` | 100+ append 的最大等待/延迟分布未覆盖（本轮未选；新测试同时记录 200+ append 延迟） |
| 诊断字段在长会话下可用 | 单事件覆盖 `bidi_stage_timing`、`actor_command_timing`、`session_store_io`、`pending_exec_observation`；MITM 单测覆盖 `transport_error_kind` | 长会话多事件未覆盖；`transport_error_kind` 属 MITM 跨层，本地结果压力测试无法自然覆盖，保留为残余 |

结论：前三维（规模、重复、迟到混合）是明确且有独立验证价值的缺口；后两维的深队列/100+ 慢存储另有工单候选，但与本轮结果一致性目标重叠较少，未新增。诊断维度只在长会话规模下补断言，不重复单事件字段覆盖。

### 新增测试与规模

唯一新增文件：`internal/backend/forwarder/long_session_result_consistency_test.go`（只改测试文件）。测试串行执行，临时把三个诊断阈值降到 1ns 以便在长会话下收集事件，`t.Cleanup` 恢复。

- 240 条合成 metadata 历史条目；
- 200 个在线 subagent run（`run-long-online-*`，全部加入同一 stream 的 `PendingExecs`，`ParentRequestID=req-long-session-online`）；
- 24 个迟到 run（`run-long-late-*`，不在 `PendingExecs`，`ParentRequestID=req-long-session-late`）；
- 288 次结果派发：200 个唯一在线结果 → 40 个在线重复（每 5 个重发）+ 24 个迟到结果并发混合 → 24 个迟到重复；
- 断言：224 个唯一结果各恰好 1 条 `tool_result`；所有 run 进入 `parent_committed`/`acknowledged` 且 `result.json` 存在；`bidi_stage_timing`（`actor_wait`/`exec_result`）、`actor_command_timing`（`command_execute`/`exec_result`）、`session_store_io`（`conversation_context` 真实写入字节 > 0）、`pending_exec_observation`（`late_recovered`）均存在且字段在固定白名单内。

### 命令与结果

```bash
go test ./internal/backend/forwarder -run '^TestLongSessionSubagentResultsExactlyOnce$' -count=1 -v
# --- PASS: TestLongSessionSubagentResultsExactlyOnce (22.70s)
# ok cursor/internal/backend/forwarder 23.240s（real 24.376s）

go test -race -timeout 20m ./internal/backend/forwarder -run '^TestLongSessionSubagentResultsExactlyOnce$' -count=1 -v
# --- PASS: TestLongSessionSubagentResultsExactlyOnce (163.83s)
# ok cursor/internal/backend/forwarder 165.584s（real 2:55.69），无 DATA RACE

go test ./internal/backend/forwarder -run 'Test(LongSessionSubagentResultsExactlyOnce|BidiStage|ActorCommandTiming|ConversationStoreObserver|PendingExec|StageDiagnostics|LateSubagentResult|AppendSubagentToolResultIdempotent|RecoverSubagentTerminalPrepared|FullRecoveryCycle|PrepareTerminal|CrashWindow|DuplicateReplay|RestartInterrupt|ScanRecovery|WriteSubagentJSONAtomic|ReproSlowStore|Regression.*|Sequence.*|PostStreamCommandWaitContext|AppendSubagentReplay|RecoverSubagentReplay)' -count=1 -v
# PASS；ok cursor/internal/backend/forwarder 28.553s（real 34.694s）

go vet ./internal/backend/forwarder
# 无输出（通过）
```

测试在 `-short` 模式下跳过；全包 `-race` 若不想承担新增的约 164s，可用 `-short` 排除该压力用例。

关键计数（新测试 `t.Logf`）：

- 非 `-race`：`seeds=240 online_runs=200 late_runs=24 unique_results=224 dispatches=288 tool_results=224 context_writes=426 late_recovered=40`；在线唯一批 `max=19.12s / avg=8.60s / total=28m40.78s`，重复+迟到混合批 `max=1.97s / avg=1.04s`，迟到重复批 `max=72.1ms / avg=59.5ms`。
- `-race`：同计数不变；在线唯一批 `max=2m25.27s / avg=54.27s`，混合批 `max=16.40s`，迟到重复批 `max=175ms`。

判读：

1. **未发现结果重复或静默丢失**：224 个唯一 tool call ID 全部恰好 1 条 `tool_result`；288 次派发（含 64 次重复）没有产生额外条目；所有 run 终态且有 result envelope。
2. **迟到恢复在长会话下仍幂等**：24 个无活跃 stream 的迟到结果全部提交；24 次重复未二次追加；40 次在线重复走 `late_recovered` 且未改动历史。
3. **诊断字段在长会话下可用且未泄漏正文**：四类 forwarder 事件（bidi/actor/store/pending exec）均存在；字段只含既有白名单键。
4. **延迟有界但随会话规模增长**：200 个结果共享串行 actor，每个结果重写整份会话文件，非 `-race` 基线最大约 19.1s；`-race` 约 145s。该上限仅用于识别死锁/饥饿，不是性能 SLO。本轮未把它判为产品缺陷，但说明大规模结果突发时的延迟风险，需真实流量评估。
5. `transport_error_kind` 位于 MITM `backend_forward_finished` 分支，不属于 forwarder 结果路径；本节不声称覆盖。

## 未验证项与缺口

1. **昨日 60s/502 根因未闭合**：B1–B3 只证明慢存储、跨 actor 取消、sequence 持有 ticket 的机制并完成定向修复回归；历史日志、真实锁等待分布、真实 502 时序均未读取，不能把任一机制直接归因为线上根因。
2. `tools/log-analyzer` 的导出白名单不在本工单允许路径内；新字段已进入 recorder diagnostics JSONL，但 analyzer 导出侧可能过滤未知键，需在允许修改后补白名单与契约测试。
3. off 模式下阶段诊断被整体丢弃，属现有全局策略；若产品要求“off 仍保留安全阶段诊断”，需另行决策，本轮未扩大范围。
4. 短写分支（`io.ErrShortWrite`）已实现但未做故障注入测试；现有测试只验证实际写入字节数与锁等待。
5. 跨 actor 与 B3 时序回归依赖测试钩子固定窗口（生产 nil）；真实流量中的取消前移行为尚未观测。
6. MITM 分类测试使用合成 transport 错误，未接入真实上游故障。
7. **观察（未处理）**：`handleMetadataIntent` 在 `service.go:1543` 起对 `stream.TurnSeq` / `RequestID` / `ConversationID` 的读取未持 `stream.mu`，与 `OpenStream` 的持锁写入在测试直接注入 metadata 时会被 `-race` 报告。真实 BidiAppend 路径受同 request_id sequence 串行化，本轮未复现；按范围纪律只记录，未修改该既有代码。

## 下一步建议

B3 已完成实施与回归；长会话/结果一致性的本地压力缺口已用 `TestLongSessionSubagentResultsExactlyOnce` 补齐。若需要闭合线上根因或确认真实流量下的结果一致性，下一步应在获得授权后读取匿名化历史诊断/真实锁等待分布，并用真实流量观察 `bidi_stage_timing`、`actor_command_timing`、`transport_error_kind`、迟到/重复结果与大规模结果突发延迟，再决定是否需要追加修复；本轮不 commit、不重启、不接触真实会话。
