# 托管工具门禁加固（F1–F4、O1）实现证据

- 日期：2026-12-10
- 工单：`/tmp/ws-a-hosted-tool-gate-hardening-20261210.md`
- 输入复核：`docs/features/subagent-runtime-stability/evidence/zero-output-recovery-review.md`
- 范围：只关闭复核发现的托管工具绕过面；不扩大功能，不改 fallback 路由、continuation、错误分类、终态文案和工具注入策略。
- 交付状态：`verified-partial`。离线合成测试通过；生产二进制未重建/重启，真实 provider 与 GUI 未验证。

## 1. 修复结论

| ID | 修复前 | 修复后 |
| --- | --- | --- |
| F1 | extra params 合并后的 `web_search` 不在门禁内，仍恢复 | 按最终 `bodyMap.tools` 判定，阻断恢复 |
| F2 | Anthropic server tool 完全不在门禁内 | Anthropic 最终 body 的非客户端工具类型阻断恢复 |
| F3 | L1 零字节预事件重发先于 L2 门禁，绕过 | `retryAfterPreEventFailure` 重发前检查同一事实，阻断并记录 `hosted_tool_present` |
| F4 | 响应中的 `web_search_call` 等未知 item 不阻断 | `applyOutputItem` 未知分支记录 `hosted_item_observed`，L2 恢复前阻断 |
| O1 | pre 字段最后写入覆盖 | 改为 first-writer-wins，`StreamRecoveryAttempts` 仍累计 |

核心语义：**第一次请求仍可能已经在 provider 侧执行托管工具；本次门禁只保证不再自动发第二次请求，不能证明第一次没有副作用或计费。**

## 2. 各修复点定位与做法

### F1/F2：按最终序列化请求体判定

最终 body 定型点：

- OpenAI Chat：`internal/backend/agent/model/openai.go` `streamChatCompletions`，在 `ApplyOpenAIExtraParams`、`enforceOpenAIOutputLimit`、`enforceOpenAIChatCompletionsImageGenerationToolPolicy` 之后调用
  `req.StreamDiagnostics.RecordProviderHostedToolPresence(openAIProviderHostedToolRiskInBody(bodyMap))`。
- OpenAI Responses：`streamResponses`，在 `ApplyOpenAIExtraParams`、`enforceOpenAIResponsesImageGenerationToolPolicy`、`filterCodexResponsesBody`、`applyCodexAffinityToBody` 之后调用同一判定。
- Anthropic：`internal/backend/agent/model/anthropic.go` `streamOnce`，在 `ApplyAnthropicExtraParams` 和 `EnforceOutputLimit` 处理后调用
  `anthropicProviderHostedToolRiskInBody(body)`。

判定函数：

- `openAIProviderHostedToolRiskInBody`（`openai_image_generation.go`）：
  - `tools` 缺失或为 null → false；
  - `tools` 不是可识别的数组、元素不是对象 → true；
  - 元素 `type` 非字符串 → true；
  - `type` 非空且不是 `function` → true。
- `anthropicProviderHostedToolRiskInBody`（`anthropic.go`）：
  - 客户端工具允许缺失/空 `type`、`function`、`custom`；
  - `web_search_20250305`、`bash_20250124` 等其它类型 → true；
  - `tools` 无法解析、元素非对象、`type` 非字符串 → true。

判定时机在 `recordLLMRequestArtifact`/`json.Marshal`/`client.Do` 之前；此后没有代码再修改 `bodyMap.tools`。

`streamOnce` 开头调用 `RecordProviderHostedToolPresence(false)`，避免 fallback 渠道和第二次 L2 重建 body 时沿用上一个请求的旧事实；最终 body 定型后再写入真实值。

### F3：L1 零字节重发门禁

`internal/backend/agent/model/retry.go` `retryAfterPreEventFailure`：

- 在 raw-byte guard、context 检查之后，读取 `body.retry.diagnostics.Snapshot().HostedToolPresent`；
- 为 true 时：
  - `RecordRetrySuppression("hosted_tool_present")`；
  - `RecordDecision(retryDecisionNoRetryStreamHostedTool, truncatedErr)`；
  - 返回 `StreamTruncatedError`，不重发；
- 其它零字节语义（预算、等待、2xx 不要求）保持不变；
- 新增 `retryDecisionNoRetryStreamHostedTool = "no_retry_stream_hosted_tool"`，并纳入 `retry_observe.go` 的 error outcome。

`retry_suppression_reason` 通过 `StreamDiagnostics.retrySuppressionReason` 投影到 `ProviderStreamStats.RetrySuppressionReason`，终态字段使用既有 `retry_suppression_reason` 键。

### F4：响应侧未知/托管 item

`internal/backend/agent/model/openai.go` `applyOutputItem`：

- 保留 `reasoning`、`function_call`、`image_generation_call` 处理不变；
- 新增 `message` 为已知安全 item（普通 assistant 文本，正文由 `output_text.delta` 发布）；
- 其它所有 item 类型进入 default：
  - 只调用 `req.StreamDiagnostics.MarkHostedOutputItemObserved()`；
  - 不记录 item 名称、ID、参数或正文。

`hostedItemObserved` 在 `resetAttemptLocked` 中按 attempt 重置；`hostedToolPresent` 是请求体级事实，不随 attempt 重置。L2 在恢复前同时检查：

```go
if snapshot.HostedToolPresent || snapshot.HostedItemObserved {
    return err
}
```

### O1：预恢复字段 first-writer-wins

`StreamDiagnostics.BeginStreamRecoveryAttemptWithTrigger`：

- 新增 `preRecoveryCaptured`；
- 仅在尚未捕获时写入 `recoveryTrigger`、字节数、SSE 类型、HTTP 状态/attempt、close cause；
- 后续恢复只增加 `streamRecoveryAttempts`，不覆盖首次 pre 字段；
- `BeginStreamRecoveryAttempt()` 仍委托空 trigger，保持兼容。

## 3. RED 证据

环境：

```bash
HOME=$(mktemp -d) GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off \
  GOFLAGS=-mod=readonly GOPATH=/Users/yaogj/go \
  GOMODCACHE=/Users/yaogj/go/pkg/mod GOCACHE=/Users/yaogj/Library/Caches/go-build
```

先只改复核用例期望（托管工具存在时只发 1 次），不改产品代码，运行：

```bash
go test ./internal/backend/agent/model -run 'TestReview' -count=1 -v
```

输出：

```text
--- FAIL: TestReviewResponsesExtraParamsHostedToolBlocksRecovery
    zero_output_recovery_review_test.go:104: hits = 2, want 1 (hosted tool must block recovery)
--- FAIL: TestReviewAnthropicExtraParamsHostedToolBlocksRecovery
    zero_output_recovery_review_test.go:175: hits = 2, want 1 (hosted server tool must block recovery)
--- FAIL: TestReviewResponsesUnrequestedHostedItemBlocksRecovery
    zero_output_recovery_review_test.go:235: hits = 2, want 1 (hosted output item must block recovery)
--- FAIL: TestReviewZeroBytePreEventHostedToolBlocksRetry
    zero_output_recovery_review_test.go:334: hits = 2, want 1 (L1 zero-byte retry must honor hosted tool gate)
FAIL
FAIL	cursor/internal/backend/agent/model	0.672s
```

`TestReviewZeroByteRecoveryNowBlockedByHostedToolRisk` 当时仍 PASS，因为旧实现还有 req 侧 L2 门禁；该用例在实现改为最终 body 事实后已改写，见 §5。

新增的门禁单测（最终 body 分类、Chat 集成、零字节 L2 事实）是在实现后补齐的 GREEN 覆盖，主要行为级 RED 以上述复核用例为准；没有把“新增测试从未红过”说成 RED。

## 4. GREEN 证据

### 4.1 复核与新增门禁测试

```bash
go test ./internal/backend/agent/model \
  -run 'TestReview|TestOpenAIProviderHostedToolRiskInFinalBody|TestAnthropicProviderHostedToolRiskInFinalBody|TestOpenAIResponsesFunctionToolsOnlyRecoversOnce|TestOpenAIChatExtraParamsHostedToolBlocksRecovery|TestRunStreamWithZeroEventRecoveryHostedToolFactGate' \
  -count=1 -v
```

结果：全部 PASS，`ok cursor/internal/backend/agent/model 0.446s`。

覆盖：

- Responses extra params 注入 `web_search`：1 次请求，实际 body 含 hosted tool；
- Anthropic extra params 注入 `web_search_20250305`：1 次请求，实际 body 含 server tool；
- Responses 响应 `web_search_call` 后 EOF：1 次请求，`hosted_item_observed=true`；
- L1 零字节 + 图片生成注入：1 次请求，`retry_suppression_reason=hosted_tool_present`；
- OpenAI Chat extra params 注入 `web_search`：1 次请求，最终 body 检查通过；
- 仅 function 工具的 Responses：2 次请求，两次 body SHA-256 相等，文本事件一次；
- 最终 body 分类的 function/空 type、hosted type、非字符串 type、非对象元素、`tools` 非数组等正负表。

### 4.2 race

```bash
go test -race ./internal/backend/agent/model \
  -run 'TestReview|TestOpenAIProviderHostedToolRiskInFinalBody|TestAnthropicProviderHostedToolRiskInFinalBody|TestOpenAIResponsesFunctionToolsOnlyRecoversOnce|TestOpenAIChatExtraParamsHostedToolBlocksRecovery|TestRunStreamWithZeroEventRecoveryHostedToolFactGate' \
  -count=1
```

输出：

```text
ok  	cursor/internal/backend/agent/model	1.437s
```

### 4.3 全包

```bash
go test ./internal/backend/agent/model -count=1
go test ./internal/backend/forwarder -count=1
```

输出：

```text
ok  	cursor/internal/backend/agent/model	5.915s
ok  	cursor/internal/backend/forwarder	115.861s
```

### 4.4 格式与空白

`gofmt -l internal/backend/agent/model internal/backend/forwarder` 无输出；`git diff --check` 退出 0。

## 5. 测试改写与原因

1. 复核文件 `zero_output_recovery_review_test.go`：
   - `ReviewGap*` 改名为 `TestReview*Blocks*`，期望从“允许恢复”改为“只发 1 次请求”；
   - 保留实际请求体 `tools` 检查；
   - 流现在返回截断错误而非成功，因此 F1/F2/F4 断言 `err != nil`；
   - F3 断言 0 个 text delta、`StreamRecoveryAttempts=0`、`RetrySuppressionReason=hosted_tool_present`。

2. `retry_zero_output_recovery_test.go` 的旧 `HostedToolGate` 表驱动测试：
   - 旧测试直接给 `StreamRequest.Tools`，依赖已被删除的 `hasOpenAIProviderHostedToolRisk(req)`；
   - 直接调用 `runStreamWithZeroEventRecovery` 时没有适配器构造最终 body，无法从 `req` 推导真实请求；
   - 改写为 `TestRunStreamWithZeroEventRecoveryHostedToolFactGate`，显式模拟适配器写入的 `RecordProviderHostedToolPresence(true/false)`，验证 L2 的 hosted 事实门禁；最终 body 分类由新增单测覆盖。

3. `TestReviewZeroByteRecoveryNowBlockedByHostedToolRisk`：
   - 直接 L2 测试不再有 req 侧工具门禁，改为显式写入 `RecordProviderHostedToolPresence(true)`，验证零字节 L2 也被同一事实阻断。

4. `TestProviderStreamDiagnosticsProjectsFinalRecoveryAttempt`：
   - 增加 hosted 字段/抑制原因写入与投影断言；
   - 新增 `TestProviderStreamRecoveryPreFieldsFirstWriterWins`，连续两次 `BeginStreamRecoveryAttemptWithTrigger` 后断言第一次的 `recovery_trigger` 与 pre 字段未变，`StreamRecoveryAttempts=2`。

## 6. 修改文件与 SHA256

本任务修改：

| 文件 | SHA256 |
| --- | --- |
| `internal/backend/agent/model/anthropic.go` | `230a200fe1b2930e53a1ee46345ccc3fc9aed5cfeba02ea65fd81cfc0861f259` |
| `internal/backend/agent/model/anthropic_test.go` | `5b039179f4126bf6a881ff65f6b1d24e48571cd42cef2739bb0b4c9783f2c3df` |
| `internal/backend/agent/model/openai.go` | `35f54fb21fbe4169dae73ef484ad2f7c11033ffc7846fe62df04f77371614b72` |
| `internal/backend/agent/model/openai_image_generation.go` | `c8ec908250e1b9df9370705f92aa8bbda9cf7d1538243b3df60ffa65a936b752` |
| `internal/backend/agent/model/openai_stream_test.go` | `964b2f01d13ff08f76369c1126221b1431b5c56e7cf1ec501a8f877da317fccc` |
| `internal/backend/agent/model/retry.go` | `f9481e00bfe346db384b65e55f9cc8da24de2d2e42196e1eacb50b4f6878a441` |
| `internal/backend/agent/model/retry_observe.go` | `3a16c60e9dc8aac9eb9d585c4a6853daa3a128c6b096d0bd358eeb2c87ed5563` |
| `internal/backend/agent/model/retry_zero_output_recovery_test.go` | `4dd48c2cf3f97a9a62221077572b70e3c0e2b6ee4541711cbbf1967a2318b299` |
| `internal/backend/agent/model/stream_diagnostics.go` | `f5cbee0c8f3f1439fc445bc99d97f1a0194c59b34b22c2b7499c9cd822192d9d` |
| `internal/backend/agent/model/hosted_tool_gate_test.go`（新增） | `6b53eb794f860eb4f101fec3143c08b498f1014115b1054320dd75513dd8b1a2` |
| `internal/backend/agent/model/zero_output_recovery_review_test.go`（复核测试，已改写） | `1508464f33f26a5e5675d9afb448fd9d3c3ce849b3dfee7aba11db5d1562a933` |
| `internal/backend/forwarder/actor.go` | `eb096df93da0421ab1e8fb983c661f95a916dac9c15cde767ca57afb33f37de2` |
| `internal/backend/forwarder/provider_stream_final_test.go` | `676e267483d6e5ecf952a33a7968a50f87ee4a3c9ae837b7e4c2a1eb9eb6756d` |
| `internal/backend/forwarder/types.go` | `712c2a1234142cb887e5cdcd662c1262ebd52f43a1a3298b1fe20a9c8484cb3c` |

说明：

- `retry.go`、`stream_diagnostics.go`、`anthropic_test.go`、`openai_stream_test.go`、`provider_stream_final_test.go` 同时含有上一任务（零输出恢复）的未提交修改；SHA 覆盖整个文件。
- `zero_output_recovery_review_test.go` 是 WS-B 复核新增的对抗测试文件，本任务按工单改写其期望。
- 未修改共享 `task/todo.md`、`plan.md`、`process.md`、`internal/app/runner.go`、`service.go` 或 `docs/features/long-session-continuity/`。

## 7. 正负例矩阵

### 7.1 阻断（只发 1 次请求）

| 场景 | 断言 |
| --- | --- |
| Responses extra params 注入 `web_search` | hits=1，实际 body 含 `web_search`，`StreamRecoveryAttempts=0` |
| Anthropic extra params 注入 `web_search_20250305` | hits=1，实际 body 含 server tool，`StreamRecoveryAttempts=0` |
| Chat extra params 注入 `web_search` | hits=1，实际 body 含 `web_search`，`HostedToolPresent=true` |
| Responses 响应出现 `web_search_call` 后 EOF | hits=1，`HostedItemObserved=true`，`HostedToolPresent=false` |
| 零字节 L1 + `image_generation` 注入 | hits=1，`RetrySuppressionReason=hosted_tool_present` |
| 零字节 L2 + hosted 事实 | calls=1，`StreamRecoveryAttempts=0` |
| 最终 body `tools` 非数组/元素非对象/`type` 非字符串 | 分类为风险 |
| 非 2xx + 有字节 | 仍不恢复（既有负例） |

### 7.2 允许恢复

| 场景 | 断言 |
| --- | --- |
| Responses 仅 function 工具 + 200 + 14 字节 + 零事件 | hits=2，两次 body SHA-256 相等，文本/TurnFinished 各一次 |
| Chat 仅 function 工具 + 14 字节 | hits=2（既有正例） |
| Anthropic 仅客户端工具 + 14 字节 | hits=2（既有正例） |
| 仅 function 工具、空/缺失 `type` | 分类为无风险 |
| Anthropic 客户端 `custom`/`function`/无 type | 分类为无风险 |

## 8. 诊断与投影

新增 `StreamDiagnostics` 字段：

- `HostedToolPresent`
- `HostedItemObserved`
- `RetrySuppressionReason`

新增/更新 forwarder：

- `ProviderStreamStats.HostedToolPresent` / `HostedItemObserved`
- `applyProviderStreamDiagnostics` 搬运上述字段；非空 `RetrySuppressionReason` 覆盖 `providerRetryObservation` 的默认值
- `providerTerminalFields` 输出：
  - `hosted_tool_present`
  - `hosted_item_observed`
  - 既有 `retry_suppression_reason`

只输出布尔/枚举，不输出工具名称、描述、参数、item 正文或凭据。

O1 投影测试：

- 连续两次恢复后 `StreamRecoveryAttempts=2`；
- `recovery_trigger` 仍为第一次的 `raw_bytes_eof`；
- pre 字节数 14、SSE 类型 `response.created`、HTTP 200/1、close cause `unexpected_eof` 均未被第二次覆盖。

## 9. 残余风险

1. **F4 只覆盖 `applyOutputItem` 可见的 item**：如果 provider 通过其它未解析事件（例如只发 `response.web_search_call.searching` 而没有 output item）暗示托管执行，当前不会置位。工单要求最小版，未枚举所有事件。
2. **Anthropic `type=custom` 被视为客户端工具**：如果某个兼容网关把托管工具伪装为 `custom`，当前不会阻断。正常 Anthropic server tool 使用版本化 type。
3. **门禁事实依赖 `StreamDiagnostics`**：两个生产适配器的 `Stream()` 都保证非 nil；直接调用低层 `newRetryingStreamBody` 且不带诊断的路径无法感知 hosted 事实。该路径不在生产调用链。
4. **零字节 hosted 抑制后仍可能发生 fallback**：L1 返回截断错误，fallback 路由按既有规则可能切换渠道；本次按工单“不改 fallback 路由”未新增阻断。这可能向另一个渠道重复托管工具调用。
5. **首次请求副作用不可撤销**：门禁只阻止第二次请求；第一次请求可能已在 provider 执行/计费。
6. **未知但无害的 output item 会被保守阻断**：例如未来新增的纯展示 item 未列入安全集合，会降低恢复可用性，但不会增加副作用风险。
7. **跨渠道 pre 字段语义**：first-writer-wins 使日志反映首次恢复；后续渠道恢复的触发原因不再显示，`StreamRecoveryAttempts` 仍累计。
8. **Codex managed 路径未单独集成测试**：判定点在所有 Codex 过滤之后，代码路径相同，但没有专门构造 managed Codex 请求做端到端断言。

## 10. 未验证边界

1. 未重新构建、安装、发布或重启 BYOK；运行实例仍是旧二进制。
2. 未调用真实 OpenAI/Anthropic 或兼容网关；所有流均为 `httptest` 合成流。
3. 未验证真实 provider 托管工具（web search、image generation 等）是否执行/计费。
4. 未在 Cursor GUI 中验证用户可见行为。
5. 未运行全仓测试，只运行 `internal/backend/agent/model` 与 `internal/backend/forwarder` 全包。
6. 未对 forwarder 全包运行 `-race`；只对本任务新增 model 测试运行 `-race`。
7. 未验证 fallback 跨渠道的完整运行链，尤其是零字节 hosted 抑制后切换到另一渠道的行为。
8. 未验证 continuation 在 hosted 阻断后的完整 forwarder 路径。
9. 未读写真实配置、会话、凭据；未操作系统代理或隔离。

## 11. 收口判断

- F1/F2/F3/F4/O1 的代码路径、合成测试、诊断投影均已接线并通过离线测试。
- 生产实例未生效，真实 provider/GUI 未验证，状态为 `verified-partial`。
- 不宣称“托管工具从未执行”或“生产已修复”。

## 12. 诊断字段白名单补白（主控检查追加）

### 12.1 问题

`ProviderStreamStats` 与 `providerTerminalFields` 已包含本任务的恢复/hosted 字段，但 `internal/backend/forwarder/turn_diagnostics.go` 的 `streamDiagnosticFieldKeys()` 未列出它们。`debug_recorder.go` 在构造 `Event.Fields` 时只复制白名单键，因此真实 debug recorder 会丢弃：

- `recovery_trigger`
- `pre_recovery_raw_byte_count`
- `pre_recovery_last_sse_event_type`
- `pre_recovery_http_status`
- `pre_recovery_http_attempt`
- `pre_recovery_close_cause`
- `hosted_tool_present`
- `hosted_item_observed`

`retry_suppression_reason` 已在 debug recorder 的固定键列表中，不在本次补白范围。

### 12.2 修复

`streamDiagnosticFieldKeys()` 追加上述 8 个键。所有键仍只承载枚举、计数、HTTP 状态/attempt、布尔值，不包含工具名称、描述、参数、item 正文或请求体。

### 12.3 RED

新增 `internal/backend/forwarder/recovery_diagnostics_whitelist_test.go`，使用真实 `newDebugRecorder(..., debugRecorderTestConfig("basic"), capture)` 和 `providerTerminalFields`：

- 期望 9 个恢复/hosted/retry suppression 字段被保留；
- 在 fields map 中注入 `body`、`tool_name`、`tool_args`、`authorization`、`api_key`、`unknown_field` 的 canary，断言 `Event.Fields` 不包含它们。

实现前运行：

```bash
go test ./internal/backend/forwarder \
  -run 'TestDebugRecorderKeepsRecoveryAndHostedDiagnosticFields' -count=1 -v
```

输出：

```text
--- FAIL: TestDebugRecorderKeepsRecoveryAndHostedDiagnosticFields
    recovery_diagnostics_whitelist_test.go:50: debug recorder whitelist dropped "recovery_trigger": map[string]interface {}{...}
FAIL
FAIL	cursor/internal/backend/forwarder	0.610s
```

### 12.4 GREEN

补白后：

```bash
go test ./internal/backend/forwarder \
  -run 'TestDebugRecorderKeepsRecoveryAndHostedDiagnosticFields' -count=1 -v
```

输出：

```text
--- PASS: TestDebugRecorderKeepsRecoveryAndHostedDiagnosticFields (0.00s)
PASS
ok  	cursor/internal/backend/forwarder	0.484s
```

全 forwarder 包：

```bash
go test ./internal/backend/forwarder -count=1
```

输出：

```text
ok  	cursor/internal/backend/forwarder	114.315s
```

`gofmt -l` 对两个修改文件无输出。

### 12.5 修改文件与 SHA256

| 文件 | SHA256 |
| --- | --- |
| `internal/backend/forwarder/turn_diagnostics.go` | `ad3f39cedb0b7f895f91d405e3af331c4df67932b70a99fa96b281ca735b421b` |
| `internal/backend/forwarder/recovery_diagnostics_whitelist_test.go`（新增） | `899fd247189eef3531d0be741b0db5a9b53c7d560038c50409f781f061b1c3a9` |

### 12.6 边界

- 本次只补 debug recorder 的 `Event.Fields` 白名单与对应测试；未改 `ProviderStreamStats`、`providerTerminalFields`、日志 payload、错误文案或其他诊断字段。
- 未重新运行 model 包（本次未改 model 代码）；forwarder 全包已验证。
- 未验证真实日志落盘文件中的 `events.jsonl`，只验证真实 debug recorder 的 capture 投影；basic/full 模式的 payload 过滤不在本次白名单缺口范围。


## 主控复核补记（2026-12-10）

- §6 修改文件清单遗漏 `internal/backend/forwarder/turn_diagnostics.go` 与新增 `recovery_diagnostics_whitelist_test.go`。主控核对：`streamDiagnosticFieldKeys()` 已含 `recovery_trigger`、5 个 `pre_recovery_*`、`hosted_tool_present`、`hosted_item_observed`，`actor.go` 有对应生产写出；`TestDebugRecorderKeepsRecoveryAndHostedDiagnosticFields` PASS，隐私键（body/tool_name/tool_args/authorization/api_key）被丢弃。
- 主控复跑：`go test ./internal/backend/agent/model/ ./internal/backend/forwarder/ -run 'TestReview|ZeroOutput|ZeroEvent|ZeroByte|HostedTool|HostedItem|Recovery|Whitelist|PartialFrame|FailStreamHTTP200|ProviderStreamHTTP200'` → 两包 PASS（0.449s / 16.168s）。
- 可声称范围与残余以 `zero-output-recovery-review.md` §7.8 为准；GAP-18（fallback 跨渠道）与 GAP-19 已登记 `task/todo.md`。
