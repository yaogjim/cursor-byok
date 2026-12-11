# 问题一：DeepSeek thinking 工具历史回放证据

## A1：请求序列化缺口已复现

通过 `OpenAIAdapter.Stream` 将同一份合成历史（user → assistant 发出 `probe` 工具调用 → tool 返回 `OK`，无目标原生 reasoning）分别发送到本地 `httptest` 的两个端点。测试启用 reasoning，断言工具调用与结果仍配对，然后检查捕获到的 HTTP 请求 JSON。

```sh
go test ./internal/backend/agent/model -run '^TestOpenAIDeepSeekToolHistoryReasoningReplayGap$' -count=1 -v
```

关键输出：

```text
=== RUN   TestOpenAIDeepSeekToolHistoryReasoningReplayGap//v1/responses
    openai_reasoning_replay_test.go:88: 已保留 function_call / function_call_output，但缺少 reasoning 回放项及 reasoning_text
=== RUN   TestOpenAIDeepSeekToolHistoryReasoningReplayGap//v1/chat/completions
    openai_reasoning_replay_test.go:98: 已保留 assistant / tool 历史，且 assistant 发出了 "reasoning_content":""
--- PASS: TestOpenAIDeepSeekToolHistoryReasoningReplayGap (0.01s)
PASS
ok  cursor/internal/backend/agent/model  0.676s
```

`PASS` 表示**缺口断言成立**，不是兼容性通过。Responses 只为带 OpenAI Responses 来源签名的 assistant 回放 reasoning item，且该 item 没有明文 `reasoning_text`（`openai.go:2299`、`openai.go:2315`）；Chat 在该 fixture 下显式发出空 `reasoning_content`（`openai.go:2026`、`openai.go:2075`）。跨渠道 opaque metadata 隔离逻辑未改动（`router.go:487`）。测试未经过真实 429/fallback、未请求 DeepSeek；历史日志中的 9 次为计划 §2.1 已报告的模型调用数，本次没有重查日志，不视为 9 个 Subagent。

## A2：受控真实兼容性探针

### 预检（只读，未调用外部服务）

`$HOME/.cursor-local-assistant-v2/config.yaml` 中存在 **2 个** 启用的 OpenAI 直连渠道：HTTPS、主机为 DeepSeek 官方域名、443 端口、无 URL 内凭据/查询/片段、`openAIEndpoint=/v1/responses`、静态凭据字段非空、未启用额外参数/自定义请求头/出站代理；两者**均被某条 `providerFallback` 的候选链引用**。配置 `reasoningEffort=high` 的候选唯一，初版探针选为测试目标；`xhigh` 候选当时未测试。

**目标渠道更正（主控复核 + 本 pane 日志复核）**：上述 high 渠道（channel_id `a44b59c5c844692f`）**不是实际 400 的来源**。只读复核 `provider_fallback_attempt` 事件确认：`channel_id=7f0ef29ceb6128b9`（`reasoningEffort=xhigh`）共 13 条事件，其中 **9 条 `failure_http_status=400`**，且全部 `fallback_from=3f2b506ef04532d6`；链顺序为 `0f74c9d9370f09e0(429) → 3f2b506ef04532d6(429) → 7f0ef29ceb6128b9(400)` 终止，未到达 `a44b59c5c844692f`（high）。通过只读计算配置哈希复核，xhigh 渠道 ID 与 `7f0ef29ceb6128b9` 一致、high 渠道 ID 与 `a44b59c5c844692f` 一致。因此 high 渠道的探针结论不能替代 xhigh 渠道，A3 目标须以 xhigh 探针结果为准。

### 执行方式

- 仅用配置中的只读值，在脚本内把路径拼接为 `chat/completions`（不改运行配置、不启动/重启 BYOK）。
- 纯合成内容：user 一条指令、`probe` 工具（无参数、返回固定值）；`stream=true`、`reasoning_effort=high`、`max_tokens=128`。
- 串行调用，每次间隔 3–6 秒随机；关闭代理、自动重试与重定向；只记录 HTTP 状态、错误类别、布尔断言和是否含原生 reasoning，不记录响应正文或业务内容。
- 外部调用共 **2 次**（上限 3 次）；A2.1 续轮因首轮无工具调用而跳过，未占用调用。
- 主控复核后批准追加最多 2 次探针（本工作流累计上限 5 次）。补充探针保持同一渠道、`reasoning_effort=high`，首轮改用 `tool_choice=required`、`max_tokens=1024`，仅当首轮取得真实工具调用才发续轮；续轮原样回放首轮 assistant（含空 `reasoning_content`）与配对 tool 结果。两次调用合计使外部调用总数为 **4 次**。
- 主控复核发现 400 实际来源是 xhigh 渠道后，追加最多 2 次 xhigh 探针（累计上限 6 次）：第 1 次为原生工具循环首轮（`tool_choice=required`、`max_tokens=1024`、`reasoning_effort=xhigh`）；第 2 次在首轮成功后发送合并请求，同时携带“合成无 reasoning 的 tool 调用历史”与“首轮真实 assistant + 配对 tool 结果”，一次覆盖跨渠道历史与原生续轮两种形态。两次调用后外部调用总数为 **6 次**。

### 结果

| 探针 | 输入 | HTTP | 错误类别 | 结论 |
|---|---|---:|---|---|
| A2.1 首轮（初版，`max_tokens=128`） | 纯 user + `probe` 工具定义 | 200 | 无错误 | 未返回工具调用，也无原生 reasoning；无法取得可回放的真实工具调用 |
| A2.1 原生工具续轮（初版） | 首轮真实 assistant/reasoning/tool result | — | — | 跳过（首轮未产生可回放调用） |
| A2.2 跨渠道历史 | user + 合成 assistant（空 `content`、空 `reasoning_content`、`tool_calls`）+ 配对 tool 结果 | 200 | 无错误 | 接受；`finish_reason=stop`，输出断言 `OK` 成立；无原生 reasoning |
| A2.1 首轮（补充，`tool_choice=required`、`max_tokens=1024`） | 纯 user + `probe` 工具定义 | 200 | 无错误 | 取得 1 个真实 `probe` 调用，`finish_reason=tool_calls`；无原生 reasoning |
| A2.1 原生工具续轮（补充） | 首轮真实 assistant（含空 `reasoning_content`）+ 配对 tool 结果 | 200 | 无错误 | 接受；`finish_reason=stop`，输出断言 `OK` 成立；未被 reasoning 回放拒绝 |
| A2.3 xhigh 首轮（`tool_choice=required`、`max_tokens=1024`） | 纯 user + `probe` 工具定义 | 200 | 无错误 | 取得 1 个真实 `probe` 调用，`finish_reason=tool_calls`；无原生 reasoning |
| A2.3 xhigh 合并续轮+跨渠道历史 | user + 合成 assistant（空 `reasoning_content`、`tool_calls`）+ tool 结果，再接首轮真实 assistant + 配对 tool 结果 | 200 | 无错误 | 接受；`finish_reason=stop`，输出断言 `OK` 成立；两类形态均未被 reasoning 回放拒绝 |

### 门禁判定

- **A2.2（跨渠道历史）：通过** —— 不含 DeepSeek 原生 reasoning、`reasoning_content` 为空字符串的合成历史被接受并完成输出，且与 A1 中 Chat 路径实际发出的字段一致。
- **A2.1（DeepSeek 自身多轮工具调用）：通过（补充探针闭合）** —— 强制工具调用后取得真实 `probe` 调用，携带该调用与配对 tool 结果的续轮 HTTP 200、`finish_reason=stop` 且输出断言成立，未被 reasoning 回放拒绝。
- **A2.3（xhigh 渠道，实际 400 来源）：两类均通过** —— 首轮取得真实 `probe` 调用；合并请求同时携带合成无 reasoning 历史与真实续轮历史，HTTP 200、`finish_reason=stop`、输出断言成立，未被 reasoning 回放拒绝。
- **A3 门禁：满足（以 xhigh 渠道为准）** —— high 与 xhigh 两个 DeepSeek 直连渠道的两类形态均通过；实际 400 来源 xhigh 渠道已覆盖。变更由主控执行，执行 pane 不直接改运行配置。
- 注意：两次 A2.1 探针中 DeepSeek 均未返回非空 `reasoning_content`。因此“非空 reasoning 回放”没有直接样本，但这与代码路径不冲突（有 reasoning 时原样发送，无 reasoning 时 thinking 下发送空串）；空串回放已被接受。

### 适用边界

- 结论覆盖 `reasoningEffort=high` 与 `xhigh` 两个 DeepSeek 直连候选（xhigh 为实际 400 来源）；不外推其他渠道。
- 三次 A2.1/A2.3 探针中 DeepSeek 均未返回非空 `reasoning_content`。因此“非空 reasoning 回放”没有直接样本，但这与代码路径不冲突（有 reasoning 时原样发送，无 reasoning 时 thinking 下发送空串）；空串回放已被两个渠道接受。
- 探针绕过 BYOK 适配器，直接按适配器同构的 Chat 请求发送；不证明真实 429/fallback 链路已恢复，也不替代 P5 真实入口验收。
- 未验证 OpenAI Responses 原有 encrypted reasoning 回放回归（未改动代码，留待 A3/回归阶段）。

## A3 最小配置变更建议（供主控执行，执行 pane 未改配置）

**状态更新（2026-12-09）：A3 配置方案已暂停。** 主控实施时发现 `fallbackChannelsCompatible`（`internal/backend/server/config/types.go:749`）要求 fallback 候选与当前适配器“相同类型且相同协议端点”；dk-HA 链上还有 Ark 的 Responses 渠道，只切换两个 DeepSeek 官方候选不可行，整链切换风险大且已回滚配置。改走 B-lite 代码方案（见下）。

- **目标渠道**：至少覆盖实际 400 来源 `reasoningEffort=xhigh` 的 DeepSeek 直连渠道（channel_id `7f0ef29ceb6128b9`），两类探针已通过。**建议同链的 high 渠道（`a44b59c5c844692f`）一起切换**：它仍是同一 fallback 链的后续候选且保持 `/v1/responses`，若 xhigh 切换后仍失败或链继续，high 仍会以同样缺口回放并可能触发同类 400；high 渠道的两类探针也已通过。若 high 同时承担必须使用 Responses encrypted reasoning 的主渠道职责，则不宜切换，需主控核对引用关系后决定。
- **精确字段**：`modelAdapters` 中两个 DeepSeek 直连条目的 `openAIEndpoint`，均由 `/v1/responses` 改为 `/v1/chat/completions`：xhigh 条目（旧 channel_id `7f0ef29ceb6128b9` → 新 `3592a9e26e566719`）与 high 条目（旧 `a44b59c5c844692f` → 新 `1d68ec591a9b4fe7`）。配置 YAML 不持久化渠道 `id`（`ModelAdapterConfig.ID` 标记为 `yaml:"-"`），识别时以 `baseURL` + `modelID` + `displayName` + 当前 `openAIEndpoint` 组合为准，修改前用只读哈希计算复核 ChannelID（`sha256(baseURL\nmodelID\napiKey\ndisplayName\nendpoint)[:16]`）。
- **关键风险（渠道 ID 重映射）**：`openAIEndpoint` 参与渠道 ID 哈希（`internal/modelchannel/identity.go:83` 的 `BuildChannelID`），修改会改变该渠道的 ChannelID；`providerFallback.primaryChannelID` / `candidateChannelIDs` 引用的是旧 ID。应用配置保存路径会自动重映射（`internal/backend/server/config/types.go:311`–`:328` 的 `deriveChannelIDRemap` / `applyChannelIDRemap`）；若直接手改 YAML 而不经应用保存，必须手工同步 fallback 引用，否则校验会报“引用了不存在的渠道”。
- **建议操作方式**：通过应用配置界面/API 修改并保存，让自动重映射生效；若手改 YAML，先备份并同步更新所有引用该渠道的 fallback 配置。
- **影响范围**：两个渠道的全部流量（无论 primary 还是 fallback 候选）改走 Chat Completions；两渠道不再使用 Responses 的 encrypted reasoning 回放；同一条 fallback 链上不再保留 Responses 形态的 DeepSeek 候选；其他 provider 渠道不变。
- **备份**：修改前复制 `$HOME/.cursor-local-assistant-v2/config.yaml` 为带日期的备份文件（含密钥，权限 600，仅本机留存，不提交）。
- **回退**：恢复备份文件；或把 `openAIEndpoint` 改回 `/v1/responses` 并恢复 fallback 引用（同样需经保存路径触发 ID 重映射）。
- **生效与验收**：由主控确认配置热加载/重载方式；变更后观察“原渠道 429 → fallback DeepSeek → 携带工具历史的下一轮”不再出现同类 400，并补跑 `go test ./internal/backend/agent/model` 回归。

## Fallback 全链路测试（本地 mock，不代表真实服务恢复）

新增 `TestFallbackHTTP429ToDeepSeekChatReplaysToolHistory`，经过真实 `FallbackAwareRouter → Router → OpenAIAdapter` 链路（上游由 `httptest` 模拟）：

- primary 渠道返回 429；
- fallback `ResolvedChannel`：`Provider=openai`、`OpenAIEndpoint=/v1/chat/completions`、`ReasoningEffort=xhigh`；
- 请求消息：user → assistant（1 个 `probe` 工具调用）→ tool 结果。

断言：primary 确实被调用；fallback 请求路径为 `/v1/chat/completions`；assistant 的 `tool_calls` 保留 id/name/arguments；assistant 显式携带 `"reasoning_content":""`；tool 结果与 `tool_call_id` 配对；`TurnFinished.finish_reason=stop`，文本增量拼合为 `OK`。

```sh
go test ./internal/backend/agent/model -run '^TestFallbackHTTP429ToDeepSeekChatReplaysToolHistory$' -count=1 -v
# PASS
```

夹具说明：`applyChannelToRequest`（`router.go:270`）用渠道配置的 `ReasoningEffort` 覆盖请求值；首次运行因夹具未设置该字段而缺少 `reasoning_content`，补上后通过。这是既有设计（生产渠道均带 reasoningEffort），不是实现缺陷。

覆盖边界：该测试只证明本地路由、请求构造与流式输出在 mock 上游上的行为，**不代表真实 DeepSeek 服务恢复**，也不替代真实 429/fallback 生产链路和 P5 真实入口验收。

### 回归

```sh
go test ./internal/backend/agent/model -count=1
# ok  	cursor/internal/backend/agent/model	6.026s
go test ./internal/backend/agent/model -count=1 -run 'TestSanitizeProviderMessagesForTarget|TestRouterStreamSanitizesOpaqueMetadataAgainstResolvedTarget|TestCheckFallbackCompatibility|TestFallbackEnabled_SkipsIncompatibleCandidate|TestOpenAIResponsesRequestsReasoningSummary' -v
# 全部 PASS（含 ReasoningSignatureBlocked、OpenAIResponsesReasoningAnyDirection、OpaqueMetadata 隔离等）
```

### ChannelID 旧/新与 fallback 引用核对（只读）

| 渠道 | 旧 ChannelID（`/v1/responses`） | 旧引用次数 | 新 ChannelID（`/v1/chat/completions`） | 新引用次数 |
|---|---|---|---:|---|---:|
| xhigh（实际 400 来源） | `7f0ef29ceb6128b9` | 1 | `3592a9e26e566719` | 0 |
| high | `a44b59c5c844692f` | 1 | `1d68ec591a9b4fe7` | 0 |

配置尚未变更，两个新 ID 均未被任何 `providerFallback` 引用；变更后必须由配置保存路径重映射，或手改时同步更新 `primaryChannelID` / `candidateChannelIDs`。引用计数来自 `providerFallback` 的 `primaryChannelID` 与 `candidateChannelIDs`；未打印凭据与 baseURL。

## B-lite：DeepSeek Responses 明文 reasoning_text 回放

### 只读确认

- `Message.ReasoningContent` 是明文推理字段（`types.go:67`）。
- Responses 流同时处理 `response.reasoning_summary_text.delta` 与 `response.reasoning_text.delta`，进入 thinking delta（`openai.go:1715`）。
- 跨渠道 sanitize 只清 `ReasoningSignature` / `ReasoningSignatureSource` / `ReasoningOrigin` / `OpenAIResponses*`，**不清 `ReasoningContent`**（`router.go:537`），明文在跨渠道后保留。
- 当前序列化只对带 OpenAI Responses 签名的 assistant 回放 encrypted reasoning item，item 不含 `content`/`reasoning_text`（`openai.go:2315`、`:2299`）。

### RED 测试

新增 `TestOpenAIResponsesDeepSeekReplaysPlainReasoningText`（`BaseURL=https://api.deepseek.com`，经 rewrite transport 捕获请求体）与 `TestOpenAIResponsesEncryptedReasoningReplayUnchanged`。

RED 输出（实现前）：

```text
--- FAIL: TestOpenAIResponsesDeepSeekReplaysPlainReasoningText/plain_reasoning_content
    missing reasoning replay item: {... "input":[user, function_call, function_call_output] ...}
--- FAIL: TestOpenAIResponsesDeepSeekReplaysPlainReasoningText/tool_call_without_reasoning
--- PASS: TestOpenAIResponsesEncryptedReasoningReplayUnchanged
```

### 合成探针（2 次，外部调用累计 8 次）

目标 DeepSeek 官方 `/v1/responses`，`reasoning_effort=xhigh`，带工具定义与合成 assistant tool_calls 历史；reasoning item 为 `content:[{type:"reasoning_text",text:...}]`、`summary:[]`、不带 `encrypted_content`。

| 探针 | reasoning_text | HTTP | 错误类别 | 结论 |
|---|---|---:|---|---|
| 1 | `""`（空串） | 400 | reasoning_text 校验 | 不接受空串 |
| 2 | `"synthetic reasoning"` | 200 | 无错误 | 接受非空明文 |

结论：仅对非空明文 `ReasoningContent` 回放；无明文 reasoning 的工具历史不回放空 item（否则会重复触发 400）。

### 实现（最小改动，仅 `internal/backend/agent/model/openai.go`）

- `streamResponses` 调用 `normalizeOpenAIResponsesInputForTarget`，目标判断为 `shouldReplayDeepSeekPlainReasoning(baseURL, req)`：host 精确匹配 `api.deepseek.com` 且 thinking 开启。
- `normalizeOpenAIResponsesInput` 保留为 `plainReasoning=false` 的包装，现有调用与测试不变。
- plain 分支：assistant 且 `ReasoningContent` 非空时，回放 `{"type":"reasoning","content":[{"type":"reasoning_text","text":<明文>}],"summary":[]}`，不带 `encrypted_content`；去重 key 按明文。
- OpenAI 目标仍走原 encrypted reasoning 分支；跨渠道 opaque metadata 隔离逻辑未改。

### 回归

```sh
go test ./internal/backend/agent/model -run 'TestOpenAIResponsesDeepSeekReplaysPlainReasoningText|TestOpenAIResponsesEncryptedReasoningReplayUnchanged|TestNormalizeOpenAIResponsesInput|TestOpenAIDeepSeekToolHistoryReasoningReplayGap|TestFallbackHTTP429ToDeepSeekChatReplaysToolHistory' -count=1 -v
# 全部 PASS
go test ./internal/backend/agent/model -count=1
# ok  	cursor/internal/backend/agent/model	5.848s
go test ./internal/backend/agent/model -count=1 -run 'TestSanitizeProviderMessagesForTarget|TestRouterStreamSanitizesOpaqueMetadataAgainstResolvedTarget|TestCheckFallbackCompatibility|TestOpenAIResponsesRequestsReasoningSummary|TestReasoningOriginFromRequest' -v
# 全部 PASS
```

### 覆盖边界

- RED/回归测试为本地 mock 链；探针为绕过 BYOK 的合成协议请求。二者均**不代表真实 429/fallback 生产链路恢复**，不替代 P5 真实入口验收。
- B-lite 只覆盖“历史含非空明文 `ReasoningContent`”。若历史只有 OpenAI encrypted reasoning（跨渠道 sanitize 后无明文），不会回放 reasoning item，同类 400 仍可能发生；这是本方案的已知剩余缺口。
- 配置未修改、未重启 BYOK、未提交。

### 实际失败历史取证（只读 diagnostics）

定位到 9 个唯一 `model_call_id`（对应 9 条 400 事件）。逐个统计同一 `model_call_id` 的 `provider_response` 与 reasoning 安全字段：

- 9 个 call 的 `provider_response` 非零状态序列均为 `400,429,429,429`（3 次 429 + 1 次 400）。
- 每个 call 有 2 条含 `reasoning_bytes` 的事件（`provider_stream_finished`、`model_call_final`），**值均为 0**。
- 除 `reasoning_bytes` 外，diagnostics 没有记录历史消息 reasoning 长度的字段。

结论：**无法证明**实际失败历史是否含非空明文 `ReasoningContent`。原因：`reasoning_bytes` 只统计本次调用收到的流式 reasoning；这 9 次调用全部以 429/400 结束，没有成功流，历史消息的 reasoning 长度未被持久化到 diagnostics。

### Ark /responses reasoning 累加锚点

通用 OpenAI Responses 适配器（Ark 的 `/v1/responses` 渠道走同一路径）：

- `openai.go:1715` 处理 `response.reasoning_summary_text.delta` / `response.reasoning_text.delta`，调用 `emitThinkingDelta`；
- `openai.go:1253` 发出 `ModelEventKindThinkingDelta`；
- `actor.go:1101` 累加 `stream.ProviderAccumulatedReasoning += event.Text`；
- `actor.go:1236` 在工具调用完成时写入 `invocation.ReasoningContent`；
- `service.go:2351` / `:2364` 的 `appendToolResultWithEvidence` 经 `newToolResultEntry` 把 `reasoningContent` 写入历史工具结果 payload（`:3155`）；
- `service.go:2804` / `:2813` 的 `flushAssistantText` 把同一 reasoning 写入助手消息历史。

结论：Ark /responses 路径**会**把 reasoning_text/summary 增量累加为 `ProviderAccumulatedReasoning` 并写入历史 `ReasoningContent`；这类历史满足 B-lite 的回放条件。

### B-lite 覆盖评估

- **能覆盖**：历史含非空明文 `ReasoningContent` 的跨渠道请求（来自 Chat `reasoning_content`、Anthropic thinking，或 Ark/OpenAI Responses 经上述累加写入的明文）。
- **仍会漏**：历史只有 OpenAI encrypted reasoning（`ReasoningSignatureSource=OpenAIResponses`，无明文）；跨渠道 sanitize 后无 `ReasoningContent`，B-lite 不回放，同类 400 仍可能出现。
- 实际昨日 9 次失败属于哪类：**无法证明**（上述诊断字段不足）。因此不能宣称 B-lite 已修复这 9 次；需真实入口/P5 验证，或经主控批准补充“历史消息 reasoning 长度”安全诊断后再判定。

### B-lite 修正一：明文原文保真与去重 key 纳入轮次标识

主控复核指出两处边界问题，本轮完成修正并补回归：

1. **回放原文保真**：`openAIResponsesReasoningItem` 的 plain 分支不再对 `ReasoningContent` 做 `TrimSpace`，`reasoning_text.text` 使用原始明文；判空仍由 `shouldIncludeOpenAIResponsesReasoningItem` 用 `TrimSpace` 完成。理由是 provider 可能要求回放文本与原始明文逐字一致。
2. **去重 key 纳入轮次标识**：`openAIResponsesReasoningReplayKey` 的 plain 分支由“仅明文文本”改为 `deepseek + 原始明文 + owner` 的复合 key；`owner` 优先取 `ToolCalls[0].ID`，无 tool call 时退回 `message:<输入稳定序号>`（循环索引）。不同轮次即使明文相同也不会互相吞掉，同一消息的多段 reasoning 仍只回放一次。

新增/调整回归：

- `TestOpenAIResponsesDeepSeekReplaysPlainReasoningText/padded_reasoning_content`：明文带前后空格，断言回放文本与原文完全一致。
- `TestOpenAIResponsesDeepSeekReasoningKeySeparatesToolCallTurns`：两条相邻 assistant 消息、相同明文、不同 `tool_call_id`（`call_1` / `call_2`），断言产生 2 个 reasoning item 且文本一致。

RED（修正前）：

```text
go test ./internal/backend/agent/model -run 'TestOpenAIResponsesDeepSeekReplaysPlainReasoningText|TestOpenAIResponsesEncryptedReasoningReplayUnchanged|TestOpenAIResponsesDeepSeekReasoningKeySeparatesToolCallTurns' -count=1 -v
# padded_reasoning_content: reasoning part text = "padded reasoning"，want "  padded reasoning  " -> FAIL
# TestOpenAIResponsesDeepSeekReasoningKeySeparatesToolCallTurns: reasoning items = 1，want 2 -> FAIL
```

GREEN（修正后）：

```text
go test ./internal/backend/agent/model -run 'TestOpenAIResponsesDeepSeekReplaysPlainReasoningText|TestOpenAIResponsesEncryptedReasoningReplayUnchanged|TestOpenAIResponsesDeepSeekReasoningKeySeparatesToolCallTurns' -count=1 -v
# 全部 PASS

go test ./internal/backend/agent/model -count=1
# ok  	cursor/internal/backend/agent/model	6.240s
```

约束不变：未追加外部探针（累计仍为 8 次）、未修改运行配置、未重启 BYOK、未提交。

### 集成级回归：真实 fallback 链路中的 DeepSeek Responses 明文 reasoning 回放

目的：证明 `shouldReplayDeepSeekPlainReasoning` 在真实 `FallbackAwareRouter → Router → OpenAIAdapter` 链路中拿到正确的渠道 `baseURL` / `ReasoningEffort`，而不只是在测试里直调适配器。

测试：`TestFallbackHTTP429ToDeepSeekResponsesReplaysPlainReasoningText`（`openai_fallback_chat_test.go`）。

构造与断言：

- primary（httptest）返回 429；fallback 渠道 `BaseURL=https://api.deepseek.com`、`OpenAIEndpoint=/v1/responses`、`ReasoningEffort=xhigh`，两端点 family 均为 responses，满足 fallback 兼容性门禁。
- 通过测试专用 `deepSeekHostRewriteTransport` 仅在传输层把 `api.deepseek.com` 重写到本地捕获 httptest；渠道与请求中的 baseURL 保持官方域名，确保适配器内的 host 判定输入真实。
- 历史为 user + assistant（非空明文 `ReasoningContent="synthetic reasoning"` + `call_probe`）+ 配对 tool 结果。
- 断言 fallback 请求路径为 `/v1/responses`；input 中存在 `reasoning` item，`content[0].type=reasoning_text`、文本与原文一致，且无 `encrypted_content`；`function_call` / `function_call_output` 配对保留；流式完成输出 `OK` 且恰有 1 个 `TurnFinished`。

结果：

```text
go test ./internal/backend/agent/model -run 'TestFallbackHTTP429ToDeepSeekResponsesReplaysPlainReasoningText' -count=1 -v
# --- PASS

go test ./internal/backend/agent/model -count=1
# ok  	cursor/internal/backend/agent/model	5.843s
```

覆盖边界：该测试为本地 mock 链（primary 429 + 本地捕获服务），证明的是路由/序列化/回放接线正确，**不代表真实 DeepSeek 服务或生产 429→fallback 链路已恢复**。未改实现、未追加外部探针、未改配置、未重启、未提交。

### 历史消息 reasoning 长度安全诊断（2026-12-09）

目标：为后续 400 失败补充可判定的安全字段，回答“失败历史是否含非空明文 `ReasoningContent`”。

- 实现位置：`internal/backend/agent/model/fallback_router.go` 的 `provider_fallback_attempt` 事件；统计逻辑在 `fallback_history_reasoning.go`。选择该事件是因为此前 9 次 400 的实际诊断锚点就是 `provider_fallback_attempt`，且改动完全位于 model 包，不触碰 WS-B 正在修改的 forwarder。
- 安全字段（仅计数与字节长度，不含正文、hash、工具参数或任何业务文本）：
  - `history_messages`
  - `history_assistant_messages`
  - `history_plain_reasoning_messages`
  - `history_plain_reasoning_bytes`
  - `history_plain_reasoning_max_bytes`
- 判定口径与 B-lite 一致：assistant 消息的 `ReasoningContent` 经 `TrimSpace` 非空才计入；字节数按原始字符串长度（UTF-8 字节）。
- 测试：`fallback_history_reasoning_test.go` 覆盖混合角色、空白-only、UTF-8 与单元统计；另用真实 `FallbackAwareRouter → Router → OpenAIAdapter` 429→fallback 链断言 `provider_fallback_attempt` 事件字段，并扫描事件字段确认不含 reasoning 正文。

验证：

```text
go test ./internal/backend/agent/model -run 'TestAnalyzeFallbackHistoryReasoning|TestFallbackAttemptRecordsHistoryReasoning' -count=1 -v
# PASS

go test ./internal/backend/agent/model -count=1
# ok  	cursor/internal/backend/agent/model	6.003s

go vet ./internal/backend/agent/model
# exit 0，无输出
```

边界：该诊断只对新增事件生效，无法回溯证明昨日 9 次 400 的历史；现有 `bin/local-build-20261209/cursor-byok` 构建于诊断加入之前，不包含该字段，若用于真实流量观测需重新构建（需用户授权）。未安装、未重启、未改配置、未提交。

### 近真实 router 验证：429→fallback→官方 DeepSeek Responses（2026-12-09）

目标：验证“primary 429 → `providerFallback` 选中官方 DeepSeek Responses 渠道 → 工具历史（reasoning + tool call/output）回放 → 最终成功”这一整条分支。**证据层级：近真实 router harness，不是 Cursor 客户端真实入口，也不代表生产运行实例已恢复。**

代码版本与隔离：

- 代码：共享工作树分支 `feat/long-session-continuity`，基提交 `908ff4f` + 未提交工作树（含 B-lite 与历史 reasoning 诊断）；运行的是 `go test -tags probe_manual` 编译的临时测试二进制，`_test.go` 不进入任何产品产物。
- 隔离：临时 `HOME` / `TMPDIR` / `XDG_CONFIG_HOME` + 真实 `~/.cursor-local-assistant-v2/config.yaml` 的副本；未启动桌面第二实例，未使用 Cursor Agent CLI（隔离 HOME 下认证不可用，且认证旁路不可用）。运行中的 BYOK PID 79154、端口 18090 与真实配置全程未触碰。
- 真实外部调用硬上限：候选渠道在临时配置中 `baseURL` 改为 `http://api.deepseek.com`，per-adapter `outboundProxy` 指向本地 `127.0.0.1:18201`；本地正向代理只接受 `POST http://api.deepseek.com/v1/responses`，最多向 `https://api.deepseek.com` 转发 2 次，第 3 次在本地直接 400 拒绝。计数在出口完成，不依赖提示词。
- 临时配置的渠道计划：probe 适配器 `providerFallback` primary `be3661e48e1894ba`（本地 mock，`http://127.0.0.1:18200`，前 2 次 429）→ candidate `b7bb00f0a551155b`（官方 DeepSeek，`deepseek-flash`，xhigh，`/v1/responses`）；预算 `maxHttpAttempts=2`、`maxAttemptsPerChannel=1`、`maxWaitSeconds=1`，所以每次模型调用 = mock 1 次 + DeepSeek 1 次。
- 探针代码：临时 `internal/backend/agent/model/probe_manual_test.go`（build tag `probe_manual`，运行后已删除），加载临时配置的 `config.Manager`，构建 `NewFallbackAwareRouter(NewRouter(manager), manager)`；turn1 要求模型调用 `probe` 工具，turn2 携带 turn1 真实产生的 assistant 文本/thinking/tool call + 配对 tool 结果 + 用户续轮。

结果（命令：临时测试二进制 `-test.run '^TestManualDeepSeekFallbackProbe$' -test.v`，exit 0，3.11s）：

```text
PLAN fallback=true channels=2 ids=[be3661e48e1894ba b7bb00f0a551155b] budget=2/1/1
TURN1 finish="tool_calls" text_bytes=0 thinking_bytes=88 tool_call=true tool="probe"
TURN2 finish="completed" text_bytes=10 contains_done=true

mock.log:
{"seq":1,"path":"/v1/responses","status":429,...}
{"seq":2,"path":"/v1/responses","status":429,...}

proxy.log:
{"seq":1,"allowed":true,"upstream_status":200,"reasoning_items":0,"reasoning_text_nonempty":0,"function_calls":0,"function_outputs":0,...}
{"seq":2,"allowed":true,"upstream_status":200,"input_items":5,"reasoning_items":1,"reasoning_text_nonempty":1,"function_calls":1,"function_outputs":1,...}
```

三项判定：

| 验证项 | 是否证实 | 证据 |
|---|---|---|
| mock 429 注入 | 是 | mock 收到 2 次 `POST /v1/responses`，均返回 429（seq 1、2） |
| fallback 选中官方 DeepSeek 并成功 | 是 | 代理各记录 1 次转发，`upstream_status=200`（2/2）；共转发 2 次，未触发第 3 次的本地 400 封顶 |
| 工具历史回放（reasoning_text + function_call/output 配对） | 是 | turn2 请求 `reasoning_items=1`、`reasoning_text_nonempty=1`、`function_calls=1`、`function_outputs=1`；turn1 为真实工具调用（`synthetic_tool_call=false`），reasoning 88 bytes 来自 turn1 thinking；turn2 无错误，finish `completed` 且文本含 `PROBE-DONE` |

覆盖边界：

- 本证据证明真实 `FallbackAwareRouter → Router → OpenAIAdapter` 路由与序列化链路在真实 DeepSeek 出口上完成 429→fallback→工具历史续轮，且 B-lite 明文 `reasoning_text` 确实出现在 fallback 请求中。
- **不证明** Cursor 客户端真实入口、真实 BYOK 运行实例或生产流量已完成同等链路；也不证明历史只有 OpenAI encrypted reasoning 或无非空明文的场景。
- 全程未改真实配置、未重启 BYOK、未读写真实会话、未 commit/push。清理核对：真实配置 SHA256 `5db5d164...`、应用二进制 SHA256 `be87fb7b...` 均与探针前一致；PID 79154 仍在 `127.0.0.1:18090` 监听；自建 mock/代理已停止，临时目录与临时测试文件已删除。

### 真实 Cursor Agent CLI 验证：429→fallback→官方 DeepSeek Responses（2026-12-09）

目标：在**真实 Cursor Agent CLI**（真实 HOME）→ 隔离 BYOK Host HTTP 入口（18190）→ mock primary 429 → 官方 DeepSeek Responses candidate（真实出口）→ 工具调用续轮这条链路上取证。该次**未达成最终成功**，如实记录如下。

环境与命令：

- 代码：分支 `feat/long-session-continuity`，基提交 `908ff4f` + 未提交工作树（含 B-lite 与历史 reasoning 诊断）；用当前源码编译临时 Host 测试二进制（build tag `probe_manual`），运行后删除，不进入产品产物。
- 隔离 Host：临时 `HOME`/`TMPDIR`/`XDG_CONFIG_HOME` + 真实 config 副本；`backendListenAddr=127.0.0.1:18190`、`proxyListenAddr=127.0.0.1:18180`；`NewHost(store, nil)` + `Start()`，是真实 BYOK HTTP 服务。
- 临时配置：probe 适配器 `200eeb1603858bff`（`probe-logical-5e06c7f7cd0906c0 [BYOK] XHigh`），`providerFallback` primary `6e7a5c9cfd422ccb`（mock `127.0.0.1:18200`，前两次 429，第三次 400 作为保护）→ candidate `b7bb00f0a551155b`（官方 DeepSeek `deepseek-flash`、xhigh、`/v1/responses`，`baseURL=http://api.deepseek.com`、`outboundProxy=127.0.0.1:18201`）；预算 `2/1/1`。
- 出口硬上限：本地正向代理只接受 `POST http://api.deepseek.com/v1/responses`，最多向 `https://api.deepseek.com` 转发 2 次，第 3 次本地 400；日志只记状态与字段计数。
- CLI：`~/.local/bin/cursor-agent`（2026.11.13-eacade1），真实 HOME，`CURSOR_API_ENDPOINT=http://127.0.0.1:18190`。
  ```text
  CURSOR_API_ENDPOINT=http://127.0.0.1:18190 CURSOR_AUTH_TOKEN=probe-local-token \
    cursor-agent -p --output-format stream-json --model 200eeb1603858bff \
    --workspace <tmp>/ws --force --trust "<读取 answer.txt 并原样回答的合成提示>"
  ```
- 认证：真实 HOME 下 CLI 未取得可用凭据（`Authentication required`）；改用合成 `--auth-token` 访问隔离 Host（Host 无控制面鉴权），未读取真实凭据。CLI 尝试把该合成凭据写入 macOS keychain，被环境拒绝（`errSecInteractionNotAllowed`，security exit 36），会话继续。

结果（CLI session `70e2a9ed-b218-4348-ba39-96f05a8cf009`）：

- `--list-models` 已命中隔离 Host，并列出 `200eeb1603858bff - probe-logical-5e06c7f7cd0906c0 [BYOK]`，证明端点覆盖生效；该步无模型调用。
- 模型调用 3 次：call1 `3594d30f`（Read 工具）、call2 `e2178d38`（Glob 工具）、call3 `33c9c97c`（失败）。
- mock：`seq1=429`、`seq2=429`、`seq3=400`。
- 代理：仅 2 次转发，`upstream_status=200`（2/2）；第 3 次未到达代理（mock 400 先拦截），代理上限未被突破。
- 第 1 次出口请求：`input_items=5`、无工具历史；第 2 次出口请求：`input_items=8`、`function_calls=1`、`function_outputs=1`、`reasoning_items=0`、`reasoning_text_nonempty=0`。
- 时序：call1 未产生 reasoning；call2 产生 23 个 thinking 事件。call2 的 reasoning 若要回放，需由 call3 携带，但 call3 被 mock 的第三次 400 拦截，未到达代理，因此**本次真实客户端未观察到 reasoning_text 回放**。
- Host fallback 事件 3 条：2 条 `rate_limited → switch_channel`，1 条 `status_4xx → fail_fast`（错误摘要 `probe mock exhausted`，来自本地保护性 mock）。
- CLI 退出码 1，无 `result` 事件；输出中合成值 `PROBE-ANSWER-4C1D` 命中 0；`invalid_request_error`、`backend_unavailable`、`reasoning_text` 字符串均为 0，但 Host 诊断记录了 1 次 `http_status=400`（本地 mock 第 3 次响应），最终 result 未成功。

三项判定：

| 验证项 | 是否证实 | 证据 |
|---|---|---|
| mock 429 注入 | 是 | mock 收到 2 次 429（seq 1、2） |
| fallback 选中官方 DeepSeek 并成功 | 是（针对已发生的 2 次调用） | Host 2 条 `rate_limited → switch_channel`；代理 2/2 `upstream_status=200`；第 3 次未转发 |
| 工具历史回放 | **部分** | 第 2 次出口请求含 `function_calls=1`、`function_outputs=1`，工具调用/结果配对证实；但 `reasoning_items=0`，reasoning_text 回放本次未观察（call1 无 reasoning；call2 的 reasoning 只能由被拦截的 call3 回放） |
| Cursor 最终 result success | **否** | CLI exit 1、无 `result` 事件、输出不含合成值；第三次模型调用被本地 mock 400 拦截 |

安全与清理：

- 未变：真实配置 SHA256 `b11f8d84...`、应用二进制 SHA256 `dc76d691...`、Cursor settings `cd3aefca...`、`agent-cli-state.json` `e6f84a13...`；PID 1365 仍在 `127.0.0.1:18090`/`18080` 监听。
- **已变**：`~/.cursor/cli-config.json` SHA256 由 `06705bba...` 变为 `03e7eac4...`。这是真实 CLI 在本次运行中自行写入的状态（未主动编辑、未读取其内容）；keychain 写入被拒绝。该副作用按工单要求如实报告，需用户复核/决定是否恢复。
- 临时 Host、mock、代理已停止（18190/18200/18201 无监听）；临时测试文件与临时目录已删除；未 commit。

证据边界：本次是**真实 Cursor 客户端**尝试，但未达到最终成功；真实外部 DeepSeek 调用恰为 2 次且均 200。它与上一节“近真实 router 验证”不同：上一节证实了 reasoning_text 回放（合成历史），本节证实了真实客户端的 429→fallback 前两次调用与工具配对，但未观察 reasoning_text 回放与最终成功。整体仍为 `verified-partial`。

#### 补证成功：真实 Cursor CLI 两次调用完成 reasoning_text 回放与最终成功（2026-12-09）

授权：用户明确新增且仅限 **2 次**真实 DeepSeek 调用；出口硬封顶，不增加重试预算、不追加调用。

构造：

- 真实 `cursor-agent`（2026.11.13-eacade1，真实 HOME）→ `CURSOR_API_ENDPOINT=http://127.0.0.1:18190` 隔离 Host（临时 HOME/config 副本，`backendListenAddr=127.0.0.1:18190`、`proxyListenAddr=127.0.0.1:18180`）。
- probe 模型 `7f709f71c7258fef`（`probe-logical-da44707181e0a70f [BYOK] XHigh`，modelID `deepseek-fallback-probe-da44707181e0a70f`）；primary mock `777cfab0bcd12d77`（`127.0.0.1:18200`，前两次 429、第三次保护性 400）；candidate 官方 DeepSeek（`deepseek-flash`、xhigh、`/v1/responses`，临时 `baseURL=http://api.deepseek.com`、`outboundProxy=127.0.0.1:18201`）；预算 `2/1/1`。
- 出口代理最多向 `https://api.deepseek.com` 转发 2 次，第 3 次本地 400；日志只记状态与字段计数。
- 合成 workspace：唯一文件 `answer-391.txt`，内容 `WS-A-REAL-429-OK-5C7E`。prompt 要求“先在 thinking 中计算并核对 17×23，再仅调用一次 Read 读取 `answer-<product>.txt`；禁止 Glob/搜索/列目录/读其他文件/写文件；拿到内容只输出字符串”。
- 命令（真实 HOME + 隔离端点；`--list-models` 已先确认端点与模型可见，该步无模型调用）：
  ```text
  CURSOR_API_ENDPOINT=http://127.0.0.1:18190 CURSOR_AUTH_TOKEN=probe-local-token \
    cursor-agent -p --output-format stream-json --model 7f709f71c7258fef \
    --workspace <tmp>/ws --force --trust "<上述合成提示>"
  ```

结果（CLI session `4ee28539-b51c-48ff-8547-1be45a367e23`，exit 0）：

- mock：恰好 2 次 `POST /v1/responses`，均 429；无第三次调用，保护性 400 未触发。
- 代理：恰好 2 次转发，`upstream_status=200`（2/2）。
  - 第 1 次出口请求：`input_items=5`、无工具历史、`reasoning_items=0`（首次请求无历史，符合预期）。
  - 第 2 次出口请求：`input_items=8`、`reasoning_items=1`、`reasoning_text_nonempty=1`、`function_calls=1`、`function_outputs=1`。
- call1：thinking 增量 188 个事件、文本合计 793 bytes（**仅计数，未记录/未输出正文**），随后 Read 工具 started/completed；call2 完成最终回答。
- CLI result：`subtype=success`、`is_error=false`、`duration_ms=4258`，输出包含合成值 `WS-A-REAL-429-OK-5C7E`（`result_len=21`）。
- 错误计数：`invalid_request_error`、`backend_unavailable`、`reasoning_text`、`"400"`、`status_4xx` 在 CLI stream/stderr 中均为 0；未发生任何 400。

判定：本次补齐了**真实 Cursor 客户端**上的 `reasoning_text` 回放 + 最终成功（合成 2 次调用场景）：call1 产生 reasoning 与 Read 工具调用，call2 出口请求携带非空 `reasoning_text` 与 function_call/output 配对，上游 200，Cursor result success 且输出含合成字符串。真实外部 DeepSeek 调用恰 2 次，未超授权。

安全与清理：

- 未变：真实配置 `b11f8d84...`、应用二进制 `dc76d691...`、Cursor settings `cd3aefca...`、`agent-cli-state.json` `e6f84a13...`；PID 1365 仍在 `127.0.0.1:18090`/`18080` 监听。
- `~/.cursor/cli-config.json` 由 CLI 自行更新：运行前 SHA256 `03e7eac4...`、运行后 `a03d6a56...`。使用运行前副本做逐路径对比（不输出值）：变更路径为 `.model.modelId`、`.model.displayModelId`、`.model.displayName`、`.model.displayNameShort`、`.selectedModel.modelId`，新增 `.modelParameters.7f709f71c7258fef`，`modelSelectionHistory` 长度 9→10；`authInfo` 子树哈希未变。未恢复/覆盖真实配置；keychain 写入仍被拒绝（`errSecInteractionNotAllowed`）。
- 本次遗留的 cursor-agent worker（PID 26130，cwd 指向已删除的临时 workspace）已停止；`~/.cursor/projects/tmp-fbprobe-*` 已删除；临时 Host/mock/代理已停止（18190/18200/18201 无监听）；临时测试文件与临时目录已删除。
- 按工单要求**未删除 chat 目录**：本次合成会话记录保留在 `~/.cursor/chats/4272f03e26d86611290cec7a168559e1/4ee28539-...`；上一轮残留的 `~/.cursor/chats/74a7d1d438b30db3da7e1404e1cccd7c/70e2a9ed-...` 仍在。
- 未 commit。

边界：本证据是真实 Cursor CLI + 隔离 Host + 真实 DeepSeek 出口的**合成 2 调用场景**；不证明生产流量、长会话、子代理结果回传或真实运行实例上的 429 触发。整体仍为 `verified-partial`。
