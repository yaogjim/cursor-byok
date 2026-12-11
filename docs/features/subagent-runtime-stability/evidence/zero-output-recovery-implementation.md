# 零模型事件 + 有原始字节的单次安全恢复（选项 A）实现证据

- 日期：2026-12-10
- 工单：`/tmp/ws-a-zero-output-recovery-20261210.md`
- 用户已确认选项 A。
- 范围：适配器层 `runStreamWithZeroEventRecovery` 的一次性新请求恢复；不放开 `retryingStreamBody` 的 raw-byte guard，不改 fallback、continuation、错误分类或错误文案。
- 交付状态：`verified-partial`。代码、合成单元/集成测试通过；运行中的 BYOK 二进制未重新构建/重启，生产实例仍为旧行为。

## 1. 行为变化

原行为：`StreamDiagnostics` 只要观察到任意原始字节，就禁止适配器零事件恢复；现场 HTTP 200 + 14 字节 + EOF 因此直接终止。

新行为：仅当以下条件全部成立，才用同一 `StreamRequest` 快照再发一次全新请求：

1. `streamOnce` 返回可恢复截断错误（`IsRetryableZeroEventStreamError` 语义未改）；
2. sink 一次都没有被调用（`modelEventObserved == false`）；
3. context 未取消、`StreamRecoveryAttempt < 1`、`StreamDiagnostics.StreamRecoveryAttempts < 1`、`HTTPAttempt < maxAttempts`；
4. 若有原始字节，诊断中最后一次 HTTP 状态必须是 2xx；状态缺失或非 2xx 一律不恢复；
5. 实际请求不存在 provider 托管工具风险。

零字节路径仍按原逻辑恢复：不要求 2xx 状态（允许没有响应体的传输场景），但仍受预算和托管工具门禁约束。

恢复请求：

- 复用同一 `req` 的 `Messages` / `Tools`；
- `StreamRecoveryAttempt++`；
- `FallbackMaxAttempts = 1`，恢复请求内部不能再做 HTTP 重试；
- 只恢复一次；恢复失败直接返回，不再恢复、不再切渠道。

## 2. 修改文件与 SHA256

本任务修改：

| 文件 | SHA256 |
| --- | --- |
| `internal/backend/agent/model/retry.go` | `2a703dcb1cb8aa7e3a36737d855ac03f6db8f1e0ecbe7c0a4d9bcaddbcd6d6c3` |
| `internal/backend/agent/model/openai_image_generation.go` | `f572c2c4de2fe60c6d0e7cdb3f3882f76313396b750eb9f306f91847270a3d58` |
| `internal/backend/agent/model/stream_diagnostics.go` | `1884d909ae226cd1cb0eeb92855b98fdb3f3dc82cc04fc990d0dd85c91ce34ff` |
| `internal/backend/agent/model/openai_stream_test.go` | `d619bff4ecdfa9313eefbff93069afdc4cfdc3f7a3677834dee1b7ee5eb2869d` |
| `internal/backend/agent/model/anthropic_test.go` | `902d5d4d02d5097a80a525eb20979177642bb5423fe378e7165c44b3c9555cda` |
| `internal/backend/agent/model/retry_test.go` | `a7fbc250853288f3bf17923e2297d1f1cd1120dfce20c118b2be2cbba1f5d4de` |
| `internal/backend/agent/model/retry_zero_output_recovery_test.go`（新增） | `4d6cb020a8f4768279b233c14dec3408e4a750c52b20285fc2c61149dfc8c95d` |
| `internal/backend/forwarder/types.go` | `79a741b76760948822df39330648bcaaef017f5a28cc2360d5a53f28393d4f9a` |
| `internal/backend/forwarder/actor.go` | `d3025579c023807a0c824a31cd4252c956a55d5affe4f9999a480d681308ebd8` |
| `internal/backend/forwarder/provider_stream_final_test.go` | `59428d46cbb8f82fe79a236b5fa8fb926c487218bdc4e76d55844d9cf5288e83` |

说明：

- `internal/backend/forwarder/service.go`、`run_sse_terminal_error_test.go` 是上一切片（流错误文案）的既有修改，本任务未改。
- `provider_stream_final_test.go` 同时包含上一切片的终态文案测试与本任务新增的诊断投影断言，SHA 覆盖整个文件。
- 未修改共享 `task/todo.md`、`plan.md`、`process.md`、`internal/app/runner.go` 或 `docs/features/long-session-continuity/`。

## 3. 核心修改点

### 3.1 恢复合取门禁

`internal/backend/agent/model/retry.go:244` `runStreamWithZeroEventRecovery`：

- 先检查 `hasOpenAIProviderHostedToolRisk(req)`，有风险直接返回原错误。
- 从 `StreamTruncatedError.RawBytesObserved` 与 `FallbackSafety.Snapshot().RawBytesObserved` 读取字节事实；诊断快照中的 `RawBytesObserved` / `RawByteCount > 0` 也视为有字节。
- 有字节时要求 `StreamDiagnosticsSnapshot.HTTPStatus` 为 2xx，否则返回。
- 触发原因：有字节为 `raw_bytes_eof`，零字节为 `zero_byte_eof`。
- 调用 `BeginStreamRecoveryAttemptWithTrigger(trigger)` 保留首次尝试观测后再重置。
- 恢复请求设置 `StreamRecoveryAttempt++`、`FallbackMaxAttempts=1`。

未改动 `retryingStreamBody` 的 raw-byte guard：`retry.go:731` 仍在 `body.rawBytes` 时拒绝 L1 同 body 重发。

### 3.2 托管工具风险门禁

`internal/backend/agent/model/openai_image_generation.go:23` `hasOpenAIProviderHostedToolRisk`：

- 仅 `ResolveOpenAIEndpoint` 解析为 Responses 端点时检查；其他端点直接返回 false。
- `normalizeOpenAIResponsesTools` 失败 → 有风险。
- 任一原始 tool 的 `type` 为非字符串，或非空且不是 `function` → 有风险。
- `shouldExposeOpenAIResponsesImageGeneration(req, canonicalTools)` 为 true → 有风险。
- `RequestBodyOverride` 中的 `tools` 也保守检查：无法解析、元素非对象、类型非空且不是 `function` → 有风险。
- 不记录工具名称或参数正文。

### 3.3 诊断字段

`internal/backend/agent/model/stream_diagnostics.go`：

- 新增 `RecoveryTriggerRawBytesEOF` / `RecoveryTriggerZeroByteEOF` / `RecoveryTriggerPreEventEOF`。
- 新增 `BeginStreamRecoveryAttemptWithTrigger(trigger string)`：重置前捕获首次尝试的字节数、最后 SSE 事件类型、HTTP 状态、HTTP attempt、close cause；`BeginStreamRecoveryAttempt()` 委托空 trigger 保持兼容。
- `resetAttemptLocked` 不清除这些 pre 字段，`BeginHTTPAttempt` 也不会覆盖它们。

`internal/backend/forwarder/types.go` 与 `actor.go`：

- `ProviderStreamStats` 增加 `RecoveryTrigger`、`PreRecoveryByteCount`、`PreRecoverySSEType`、`PreRecoveryHTTPStatus`、`PreRecoveryHTTPAttempt`、`PreRecoveryCloseCause`。
- `applyProviderStreamDiagnostics` 搬运上述字段。
- `providerTerminalFields` 输出安全白名单：
  - `recovery_trigger`
  - `pre_recovery_raw_byte_count`
  - `pre_recovery_last_sse_event_type`
  - `pre_recovery_http_status`
  - `pre_recovery_http_attempt`
  - `pre_recovery_close_cause`
- 只输出计数/枚举/状态，不输出 SSE 正文、工具参数、凭据或请求体。

### 3.4 L1 预事件重发诊断

`retry.go:789` 在零字节 L1 重发前记录 `RecordClose(truncatedErr)`，并以 `pre_event_eof` 触发 `BeginStreamRecoveryAttemptWithTrigger`。L1 的零字节 guard、重发次数和预算逻辑未改。

## 4. RED 证据

环境统一为工单指定的离线 Go 环境：

```bash
HOME=$(mktemp -d) GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off \
  GOFLAGS=-mod=readonly GOPATH=/Users/yaogj/go \
  GOMODCACHE=/Users/yaogj/go/pkg/mod \
  GOCACHE=/Users/yaogj/Library/Caches/go-build
```

### 4.1 RED-A：旧 raw-byte guard 阻止恢复

临时把 `runStreamWithZeroEventRecovery` 的本任务门禁还原为旧的“观察到原始字节即禁止恢复”，只运行三个正例：

```bash
go test ./internal/backend/agent/model \
  -run 'TestRunStreamWithZeroEventRecoveryAllowsHTTP200RawBytes|TestOpenAIChatPartialFrameRecoversOnceWithoutConcat|TestAnthropicPartialFrameRecoversOnceWithoutConcat' \
  -count=1 -v
```

输出：

```text
=== RUN   TestAnthropicPartialFrameRecoversOnceWithoutConcat
    anthropic_test.go:272: stream failed: anthropic stream truncated: missing completion marker
--- FAIL: TestAnthropicPartialFrameRecoversOnceWithoutConcat (0.00s)
=== RUN   TestOpenAIChatPartialFrameRecoversOnceWithoutConcat
    openai_stream_test.go:786: stream failed: openai stream truncated: missing completion marker
--- FAIL: TestOpenAIChatPartialFrameRecoversOnceWithoutConcat (0.00s)
=== RUN   TestRunStreamWithZeroEventRecoveryAllowsHTTP200RawBytes
    retry_zero_output_recovery_test.go:54: recovery error = openai stream truncated: unexpected EOF
--- FAIL: TestRunStreamWithZeroEventRecoveryAllowsHTTP200RawBytes (0.00s)
FAIL
FAIL	cursor/internal/backend/agent/model	0.615s
```

临时还原已恢复，最终代码重新跑正例通过（见 §5）。

### 4.2 RED-B：未接托管工具门禁时错误恢复

在“有字节恢复”已实现、托管工具门禁仍为空实现的阶段，运行：

```bash
go test ./internal/backend/agent/model \
  -run 'TestRunStreamWithZeroEventRecovery|TestOpenAIChatPartialFrameRecoversOnceWithoutConcat' \
  -count=1 -v
```

输出（节选）：

```text
=== RUN   TestRunStreamWithZeroEventRecoveryHostedToolGate/image_generation_capability_and_intent
    retry_zero_output_recovery_test.go:267: calls = 2, want 1; err=<nil>
=== RUN   TestRunStreamWithZeroEventRecoveryHostedToolGate/raw_image_generation_tool
    retry_zero_output_recovery_test.go:267: calls = 2, want 1; err=<nil>
...
--- FAIL: TestRunStreamWithZeroEventRecoveryHostedToolGate/image_generation_capability_and_intent
--- FAIL: TestRunStreamWithZeroEventRecoveryHostedToolGate/raw_image_generation_tool
FAIL
FAIL	cursor/internal/backend/agent/model	0.395s
```

同一次输出中，条件不满足的 `non_image_intent`、`no_GenerateImage_tool` 已通过，说明失败确实定位在托管工具风险门禁，而不是恢复路径本身。

## 5. GREEN 证据

### 5.1 定向恢复测试

```bash
go test ./internal/backend/agent/model \
  -run 'TestRunStreamWithZeroEventRecovery|TestOpenAIChatPartialFrameRecoversOnceWithoutConcat|TestAnthropicPartialFrameRecoversOnceWithoutConcat' \
  -count=1 -v
```

结果：全部 PASS，`ok cursor/internal/backend/agent/model 0.309s`。

其中：

- `TestRunStreamWithZeroEventRecoveryAllowsHTTP200RawBytes`：正向合取、请求快照、sink 次数、pre 字段。
- `TestRunStreamWithZeroEventRecoveryRawByteGate`：8 个负例。
- `TestRunStreamWithZeroEventRecoveryContextCanceled`：取消负例。
- `TestRunStreamWithZeroEventRecoveryStopsAfterOneRecoveryFailure`：第二次仍失败时只发两次请求，不再恢复。
- `TestRunStreamWithZeroEventRecoveryHostedToolGate`：5 个托管工具/条件分支。
- `TestOpenAIChatPartialFrameRecoversOnceWithoutConcat`：OpenAI 适配器合成集成。
- `TestAnthropicPartialFrameRecoversOnceWithoutConcat`：Anthropic 对等合成集成。

### 5.2 全模型适配层包

```bash
go test ./internal/backend/agent/model -count=1
```

输出：

```text
ok  	cursor/internal/backend/agent/model	5.951s
```

包含既有 zero-byte 重发、Anthropic 文本截断、OpenAI 预事件重发等回归。

### 5.3 全 forwarder 包

```bash
go test ./internal/backend/forwarder -count=1
```

输出：

```text
ok  	cursor/internal/backend/forwarder	115.573s
```

包含诊断投影、终态文案与既有 forwarder 回归。

### 5.4 格式与 diff

```bash
gofmt -l <changed go files>
git diff --check -- internal/backend/agent/model internal/backend/forwarder
```

`gofmt -l` 无输出；`git diff --check` 退出码 0。

## 6. 正负例清单

### 6.1 正例

| 场景 | 覆盖 |
| --- | --- |
| HTTP 200 + 14 原始字节 + 零模型事件 + 无托管工具 + 可恢复截断 | 调用两次；第二次 `StreamRecoveryAttempt=1` / `FallbackMaxAttempts=1`；第一次 sink 0 次；第二次事件 1 次 |
| 同一请求快照 | 两次 `Messages`、`Tools` 用 `reflect.DeepEqual` 相等 |
| OpenAI Chat 合成流 | 第一次 14 字节残帧 EOF，第二次完整 SSE + `[DONE]`；命中 2 次、文本只出现一次 |
| 两次请求体一致 | mock server 对原始 body 求 SHA-256，两次哈希相等；未落盘正文 |
| Anthropic 对等 | 第一次 14 字节残帧 EOF，第二次完整 `content_block_delta` + `message_stop`；文本只出现一次 |
| 零字节路径 | 既有 `TestRunStreamWithZeroEventRecoverySafetyBoundary` 仍通过，未被 raw-byte 新门禁误伤 |

### 6.2 负例（均不恢复）

| 场景 | 断言 |
| --- | --- |
| 已有模型事件 | 调用 1 次，`StreamRecoveryAttempts=0` |
| HTTP 非 2xx | 调用 1 次 |
| HTTP 状态缺失 | 调用 1 次 |
| context canceled | 调用 1 次 |
| `StreamRecoveryAttempts>=1` | 调用 1 次，计数保持 1 |
| `HTTPAttempt>=maxAttempts` | 调用 1 次 |
| JSON syntax / provider terminal / idle timeout | 调用 1 次 |
| Responses + `OpenAIImageGenerationEnabled` + `GenerateImage` + 图片意图 | 调用 1 次 |
| 原始 tool `type=image_generation` | 调用 1 次 |
| `RequestBodyOverride.tools` 含 `image_generation` | 调用 1 次 |
| 恢复请求再次失败 | 只调用 2 次，不再发起第三次 |

### 6.3 托管工具条件不满足时允许恢复

| 场景 | 结果 |
| --- | --- |
| 有 `GenerateImage` 但用户文本不是图片意图 | 恢复 |
| 没有 `GenerateImage` 工具 | 恢复 |

## 7. 输入快照与副作用证据

### 7.1 输入快照

- 通用测试直接比较两次 `StreamRequest` 的 `Messages` 与 `Tools`，完全相等。
- OpenAI 集成测试由 mock server 读取两次请求 body，计算 SHA-256；两次哈希一致，说明 `streamOnce` 重建请求时没有随机/时间字段改变请求体。
- 恢复复用 `req`，不重新编译历史、不新建 `model_call_id`。

### 7.2 副作用

- `modelEventObserved` 在调用下游 sink 之前置位；第一次 attempt 未调用 sink，说明 forwarder actor 未收到 text/reasoning/tool 进度/completed tool/TurnFinished/ProviderError。
- 第一次 attempt 的适配器局部 tool accumulator 随 body 丢弃；第二次使用新 `streamOnce`、新 body、新 scanner，不与第一次字节拼接。
- 未改 forwarder history、pending execs/interactions、fallback 路由或 continuation 逻辑。

## 8. 诊断字段断言

`TestProviderStreamDiagnosticsProjectsFinalRecoveryAttempt`（`provider_stream_final_test.go:605`）模拟：

1. 第一次 attempt：HTTP 200、14 字节、`response.created`、`unexpected_eof`；
2. `BeginStreamRecoveryAttemptWithTrigger(raw_bytes_eof)`；
3. `BeginHTTPAttempt()` 后第二次 attempt：HTTP 200、8 字节。

断言：

- 当前 attempt 字段（`HTTPAttempt=2`、`HTTPProtocol=HTTP/1.1`、`RawByteCount=8`）未被旧值污染；
- `recovery_trigger=raw_bytes_eof`；
- `pre_recovery_raw_byte_count=14`；
- `pre_recovery_last_sse_event_type=response.created`；
- `pre_recovery_http_status=200`；
- `pre_recovery_http_attempt=1`；
- `pre_recovery_close_cause=unexpected_eof`；
- `providerTerminalFields` 的对应白名单字段值一致。

## 9. 明确未改变的行为

- `retryingStreamBody` 的 raw-byte guard 未放开；L1 仍不在同一 body/decoder 内重放。
- `IsRetryableZeroEventStreamError` / `IsRecoverableTruncatedStreamError` 语义未改。
- fallback 路由、continuation、错误分类、上一轮修正的错误文案未改。
- 未新增配置开关、依赖、工具注入策略。
- 未重跑整轮、未新建 `model_call_id`、未改历史/消息顺序。
- 恢复失败由现有 raw bytes safety 继续阻断渠道 fallback；本任务没有新增 fallback 逻辑。

## 10. 需要明确说明的语义变化

旧测试 `TestAnthropicPreEventEOFRetriesAndPostEventDoesNot/does not retry after partial tool` 已更新为：

`retries once after partial tool without model event`

原因：该场景只收到 `content_block_start`，没有产生任何 ModelEvent；按选项 A 的合取条件，sink 未被调用、无本地派发、无托管工具，允许一次新请求。第一次的局部 tool accumulator 会随 body 丢弃；这不是“已派发工具后的重试”。

这是一次真实的行为扩展：如果上游已经生成或计费了部分工具参数，自动恢复可能增加一次上游调用。该代价属于用户已确认的选项 A 范围，不能从代码证明上游未计费。

## 11. 未验证边界

1. 未重新构建、安装、发布或重启 BYOK；当前运行实例仍是旧二进制，生产环境尚未获得此行为。
2. 未调用真实模型/API，未使用真实 provider 流；OpenAI/Anthropic 集成都使用 `httptest` 合成流。
3. 未在 Cursor GUI 中验证用户可见行为；只验证了适配器事件与诊断字段。
4. 未真实触发 provider 托管图片生成；门禁只验证请求结构，不验证服务端是否已执行托管工具。
5. 未新增 fallback router 级的“恢复失败后不切渠道”测试；该结论依赖现有 `FallbackSafetyInfo` 在第一次原始字节时置位并持续阻断 fallback。
6. 未验证恢复失败后 continuation 的完整 forwarder 路径；零输出仍受既有 `no_persisted_text_or_reasoning` 抑制。
7. 未运行 `-race`；新增 OpenAI 集成测试用互斥锁保护请求计数与哈希，其余为单 goroutine 合成测试。
8. 未运行全仓测试，只运行 `internal/backend/agent/model` 与 `internal/backend/forwarder` 全包。
9. 未读写真实配置、会话、凭据；未操作系统代理或隔离。
10. 无法证明 HTTP 200 后上游未生成、未计费；选项 A 接受可能多一次上游调用及对应费用/延迟。

## 12. 收口判断

- 能力链路：适配器层合取门禁、托管工具排除、单次恢复、诊断保留均已接线。
- 验证：模型包与 forwarder 包全量测试通过，属于 `verified-partial`。
- 生产状态：未生效；需主控授权后构建/安装/重启。
- 未宣称“生产已修复”，也未宣称“上游未计费/未执行托管工具”。
