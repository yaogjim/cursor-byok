# 零模型事件 + 原始字节恢复（选项 A）独立复核

- 日期：2026-12-10
- 范围：只读复核 `runStreamWithZeroEventRecovery` 新门禁、`hasOpenAIProviderHostedToolRisk`、预恢复诊断字段、forwarder 接线与新增/修改测试；主动构造绕过用例。
- 方法：代码与测试只读审查 + 新增对抗性测试（仅测试文件）+ 独立复跑离线测试。未调用真实模型/API、未读写真实配置/会话、未构建/安装/重启、未 commit/push。
- 结论分级：**[事实]** 代码/测试直接支持；**[推断]** 由事实推出；**[未知]** 当前材料无法证明。

## 0. 复核结论

**常见路径可用，但“托管工具安全”这一承重声明不成立。** 对“OpenAI Responses + 仅 function 工具 + HTTP 2xx + 有字节 + 零 ModelEvent”这一现场形态，新门禁按预期工作；但门禁存在三处可复现的绕过面，其中两处会让**实际发出的请求包含 provider 托管工具**却仍然发起第二次请求，一处会让 **L1 零字节预事件重发完全绕过该门禁**：

| ID | 严重度 | 结论 | 证据 |
|---|---|---|---|
| F1 | **阻断** | `hasOpenAIProviderHostedToolRisk` 只检查 `req.Tools` / `RequestBodyOverride`，不检查 `OpenAIExtraParamsJSON` 合并后的**最终请求体**；extra params 可注入 `web_search` 等托管工具，恢复仍被允许 | `openai.go:1019`、`1025`；`TestReviewGapResponsesExtraParamsHostedToolBypassesRecoveryGate` |
| F2 | **阻断** | 门禁只识别 OpenAI Responses 端点；Anthropic 的 provider 托管 server tool（如 `web_search_20250305`）经 extra params / override 注入时完全不经过门禁，恢复仍被允许 | `openai_image_generation.go:24-27`；`anthropic.go:298`；`TestReviewGapAnthropicExtraParamsHostedToolBypassesRecoveryGate` |
| F3 | **阻断（既有路径，门禁未覆盖）** | L1 `retryAfterPreEventFailure`（零字节预事件重发）在 `streamOnce` 内部先于 L2 门禁执行，且**没有**调用 `hasOpenAIProviderHostedToolRisk`；零字节 + 托管工具（如图片生成）仍会重发请求。实现文档所述“零字节路径仍受托管工具门禁约束”只对 L2 零字节路径成立，L1 不在此范围 | `retry.go:724-789`；`TestReviewGapZeroBytePreEventRetryBypassesHostedToolGate` |
| F4 | 中 | 请求侧门禁看不到**响应流中未请求的托管 output item**（如 `web_search_call`）；适配器对未知 item 类型不产生 ModelEvent，恢复仍被允许 | `openai.go:1529-1545`；`TestReviewGapResponsesUnrequestedHostedItemDoesNotBlockRecovery` |
| O1 | 低（可观测性） | 预恢复字段在单次恢复内不被第二次 attempt 覆盖；但 `StreamDiagnostics` 在 fallback 渠道间共享，后续渠道的 L1 调用会**最后写入覆盖**触发原因/pre 字段，代码注释“首次尝试”不准确 | `router.go:247-273`、`fallback_router.go:188`、`stream_diagnostics.go:344-366` |
| R1 | 非缺陷 | 零字节 L2 恢复现在也被托管工具门禁阻断；这是实现文档声明的行为变化，非回归 bug | `TestReviewZeroByteRecoveryNowBlockedByHostedToolRisk` |

**平台判断**：`Design Readiness` 对“托管工具安全”应保持 **`not-ready`**；对“仅 function 工具的 OpenAI Responses 常见路径”为 `verified-partial`（离线合成测试通过，生产二进制未重建/重启）。不建议在当前门禁范围下宣称 F1–F3 已闭合。归因上：F1/F2/F4 在“有字节”场景是本次把恢复扩展到 raw bytes 后**新增的暴露面**（旧实现遇到原始字节直接终止，不会二次请求）；F2 的零字节变体在旧 L2 零字节恢复中已存在；F3 是既有 L1 重发路径，本次门禁未覆盖它，不因本次改动而变差，但不能据此宣称整体“无托管工具副作用”。

## 1. 复核问题逐条回答

### ① 是否存在“有字节但零 ModelEvent、却被允许恢复”且已产生副作用、上游执行托管工具或非 2xx 的场景？

- **非 2xx**：没有发现允许路径。有原始字节时门禁要求 `200 <= HTTPStatus < 300`，状态缺失/为 0 也阻断（`retry.go:283-288`）；非 2xx 响应在适配器层于包装 body 之前就返回 `HTTPStatusError`（`openai.go:1085-1092`），不会进入 raw-byte 恢复。单测覆盖 503/缺失状态（`retry_test.go:1374-1423` 更新后的边界用例）。[事实]
- **本地副作用**：没有发现允许路径。适配器 `wrappedSink` 在调用下行 sink 之前置 `modelEventObserved=true`（`retry.go:253-257`），forwarder sink 在 actor 内同步发布/history/dispatch（`service.go:2000-2020`、`actor.go:1096-1321`）。零 ModelEvent 时本地无 broker 发布、无 history append、无工具派发。[事实]
- **上游托管工具执行**：**是，存在可复现路径**：
  - F1 / F2：实际请求体含 hosted tool，恢复仍发起；若第一次已执行/计费托管工具（web search、code interpreter、image generation 等），第二次会重复。
  - F4：响应已回报 `web_search_call` item，但请求侧门禁不可见，恢复仍发起。
  - F3 是零字节变体：不是“有字节”，但同样违反“无托管工具才恢复”的安全意图；图片生成可在零字节时已在服务端启动。
- **非语义事件/usage**：SSE 注释、`response.created`、`message_start`、usage-only 帧不产生 ModelEvent，允许恢复；它们没有本地副作用，但第一次 attempt 的 usage 会丢失（费用不可知），与上一份分析一致。[事实]
- **14 字节部分帧**：不会与第二次响应拼接；每次 `streamOnce` 新建 scanner（`openai.go:1573-1575`、`anthropic.go:574-575`），且恢复不复用第一次 body/accumulator。[事实]

### ② 托管工具判定能否被其它托管工具或 Responses 内建项绕过？

**能，且不止一种：**

1. **`req.Tools` 中的任意非 `function` 类型会被拦截**：`openAIHostedToolTypeRisk` 对 `type` 缺失/空视为 function，非字符串或非空且非 `function` 一律视为风险（`openai_image_generation.go:49-60`）。这覆盖 `web_search`、`file_search`、`code_interpreter`、`computer_use_preview`、`mcp`、`image_generation`、`custom` 等原始工具项。[事实]
2. **`RequestBodyOverride` 中的 `tools` 会被拦截**：支持 `[]any`、`[]map[string]any`、`[]json.RawMessage`，无法解析/元素非对象/非 function 类型均视为风险（`openai_image_generation.go:62-84`、`95-118`）。[事实]
3. **`OpenAIExtraParamsJSON` 不被检查（F1）**：请求体构建顺序是先放 `requestBody.Tools`，再 `ApplyOpenAIExtraParams` 覆盖同名 key（`openai.go:967-1025`）。extra params 可把 `tools` 整体替换为 `[{"type":"web_search"}]`；`enforceOpenAIResponsesImageGenerationToolPolicy` 只过滤 `image_generation`，其它 hosted 类型原样保留。门禁在 `streamOnce` 之前读取 `req`，看不到最终 `bodyMap`。对抗测试证实两次实际请求都含 `web_search`，但 `stream_recovery_attempts=1`。[事实]
   - 注：extra params 注入 `image_generation` 会被 `enforceOpenAIResponsesImageGenerationToolPolicy` 删除（`openai_image_generation.go:140-166`），因此图片生成不在 F1 的注入面内；但 web_search/file_search/code_interpreter/mcp 等不在过滤范围。
4. **Anthropic 完全不在门禁内（F2）**：`hasOpenAIProviderHostedToolRisk` 在端点 shape 非 `responses` 时直接返回 false（`openai_image_generation.go:24-27`）。Anthropic 的正常工具构造只读取 `function` 描述符（`anthropic.go:248-272`），不会把 server tool 透传；但 `AnthropicExtraParams` / `RequestBodyOverride` 可以写入 `tools:[{"type":"web_search_20250305",...}]`，并在 `anthropic.go:298` 合并后原样发出。恢复函数是共享的，Anthropic 的零事件/有字节失败会直接进入恢复。对抗测试证实两次请求都含 `web_search_20250305`，`stream_recovery_attempts=1`。[事实]
5. **未请求的响应内建项（F4）**：`applyOutputItem` 只处理 `reasoning`、`function_call`、`image_generation_call`，其它 item 类型走 default 返回 nil（`openai.go:1529-1545`）。若 provider/网关在响应中返回 `web_search_call` 等 item，ModelEvent 仍为 0；请求侧门禁无法知道服务端已执行托管工具，恢复被允许。测试证实 `PreRecoverySSEType=response.output_item.added` 仍恢复。[事实]
6. **OpenAI Chat Completions 残余面**：Chat 路径 `requestBody.Tools = req.Tools` 原样发送（`openai.go:459-462`），门禁对非 Responses 端点返回 false；Chat Completions 官方 schema 只有 function 工具，但兼容网关可能接受非 function 工具。当前无证据证明本项目支持的网关上可执行，列为残余风险而非阻断。[未知/推断]
7. **`image_generation` 注入路径本身被正确覆盖**：`shouldExposeOpenAIResponsesImageGeneration` 为 true 时门禁返回风险；原始/override 中的 `image_generation` 也被拦截。现有正负测试覆盖。[事实]

### ③ 恢复请求与第一次是否可能不一致（Tools/Messages/RequestBodyOverride/缓存字段）？

未发现反例；对已测路径为一致：

- 恢复复用同一个 `req`（`retry.go:297`）；适配器 payload 由同一份 `Messages`/`Tools` 重建；输入归一化函数遍历输入并构造新 map，没有写回 `req.Messages`（`openai.go:2187-2290`、`anthropic.go:1220`）。[事实]
- `RequestBodyOverride` 在每次 attempt 内先 `cloneRequestBodyOverride`（JSON round-trip），第一次 attempt 不会改写原 map（`openai.go:439`、`967`；`anthropic.go:237`、`289`；`request_override.go:10-23`）。[事实]
- extra params 每次从同一 JSON 字符串重放，`applyExtraParams` 为确定性赋值；`openai.go:1019`、`anthropic.go:298`。[事实]
- `prompt_cache_key` 由稳定的 `ConversationID` 派生（`openai.go:257-266`）；Codex 亲和只写 `prompt_cache_key`（`openai.go:2638-2645`）；payload 构建闭包未发现时间/随机字段。[事实]
- 新测试对 Responses（含 extra params）与 Anthropic 两次请求体做 SHA-256 比较，均相等；已有 Chat 用例也做同样断言（`openai_stream_test.go` 中 `TestOpenAIChatPartialFrameRecoversOnceWithoutConcat`）。[事实]
- 未覆盖：`RequestBodyOverride` 与 extra params 同时存在、Codex managed 请求、图片内容重编码（`relocateImages`）的非平凡组合。代码上没有发现变异路径，但未逐组合跑测试。[推断/测试缺口]

### ④ 预恢复字段是否被第二次 attempt 覆盖、是否会泄露正文？

- **单次恢复内不被覆盖**：`BeginStreamRecoveryAttemptWithTrigger` 在 `resetAttemptLocked` 之前保存字节数/SSE 类型/HTTP 状态/attempt/close cause（`stream_diagnostics.go:344-366`）；`resetAttemptLocked` 和 `BeginHTTPAttempt` 不清除这些字段（`stream_diagnostics.go:299-337`）。forwarder 测试在 `BeginStreamRecoveryAttemptWithTrigger` 后调用 `BeginHTTPAttempt` 并记录第二次 attempt，断言 pre 字段保持不变（`provider_stream_final_test.go:609-648`）。[事实]
- **跨渠道会最后写入覆盖（O1）**：`applyChannelToRequest` 复制整个 `StreamRequest`（含 `StreamDiagnostics` 指针），fallback 各渠道共享同一诊断对象（`router.go:247-273`、`fallback_router.go:188`）。若渠道 A 发生一次恢复（例如 zero-byte L2）后仍可 fallback，渠道 B 的 L1 预事件重发会再次调用 `BeginStreamRecoveryAttemptWithTrigger(PreEventEOF)`，覆盖 A 的 `RecoveryTrigger`/pre 字段；`StreamRecoveryAttempts` 则累计为 2。字段语义因此是“最后一次恢复的恢复前状态”，不是“首次尝试”。这是可观测性偏差，不是安全绕过。[事实/推断]
- **不泄露正文**：新字段只有计数、枚举、HTTP 状态/attempt、SSE 事件类型和 close cause（`actor.go:904-913`）；`PreRecoverySSEType` 与既有 `last_sse_event_type` 同源，都是协议事件类型，不是 payload 正文。未发现新字段携带 tool 参数、请求体、Blob key 或凭据。[事实]
  - 边界：事件类型由 provider 控制且未截断；恶意 provider 理论上可塞长字符串，但这不是本次新增的暴露面（既有字段已存在）。[事实/残余]

### ⑤ 对既有行为是否有回归风险？

- **零字节 L2 路径**：现在也受托管工具门禁约束（`retry.go:262` 在 raw/zero 分支之前）。这是实现文档明确声明的行为变化；`TestReviewZeroByteRecoveryNowBlockedByHostedToolRisk` 固化了该行为。对仅 function 工具的请求，零字节恢复逻辑不变。[事实]
- **L1 零字节路径**：除新增 `RecordClose` 与 `recordDecision`/pre 字段外，重发条件、次数、预算未改（`retry.go:724-789`）；但正因未接门禁，它是 F3 的绕过面。[事实]
- **fallback**：raw-byte 恢复失败后，`channelSafety.RawBytesObserved` 仍为 true，`output_observed` 阻断切渠道（`fallback_router.go:243-250`）；实现文档声称“恢复失败不再切渠道”对 raw-byte 场景成立。zero-byte 恢复失败后仍可能按既有逻辑 fallback，属既有行为。[事实]
- **continuation**：未改动；零 text/零 reasoning 仍被 `no_persisted_text_or_reasoning` 阻断（`stream_continuation.go:191-193`）。[事实]
- **错误分类**：`StreamTruncatedError{RawBytesObserved:true}` 仍为 `stream_decode` / 不可重试；`retry_test.go` 仅把旧契约“raw bytes observed”改为“raw bytes without 2xx status”，与新行为一致。[事实]
- **预算**：恢复请求消费共享 fallback attempt（`retry.go:381`）并设 `FallbackMaxAttempts=1`（`retry.go:296`）；`HTTPAttempt < maxAttempts` 时该渠道至少还剩一次额度，未发现“先通过门禁、实际却无预算发请求”的路径。字段 `http_attempt` 在恢复 attempt 内重置为 1，需配合 `pre_recovery_http_attempt` 解读（`retry.go:358`）。[事实/推断]
- **测试结果**：`go test ./internal/backend/agent/model/` 与 `go test ./internal/backend/forwarder/` 全量通过；新对抗测试 `-race` 通过。详见 §3。[事实]

## 2. 关键代码锚点

- L2 合取门禁：`internal/backend/agent/model/retry.go:244-297`（托管工具检查 `262`；raw bytes 判定 `266-273`；2xx 检查 `283-288`；一次性预算 `294-296`）。
- L1 预事件重发（无托管工具门禁）：`internal/backend/agent/model/retry.go:724-789`。
- 托管工具风险：`internal/backend/agent/model/openai_image_generation.go:23-118`；图片注入：`openai.go:967-1000`；extra params：`openai.go:1019`；图片过滤：`openai.go:1025`、`openai_image_generation.go:140-166`。
- Anthropic extra params / override：`internal/backend/agent/model/anthropic.go:237`、`289`、`298`；工具构造仅 function：`anthropic.go:248-272`。
- 预恢复字段与重置：`internal/backend/agent/model/stream_diagnostics.go:299-337`、`344-366`、`466-474`。
- forwarder 接线：`internal/backend/forwarder/types.go:359-367`；`actor.go:706-763`、`889-934`、`1023`、`1053`。
- fallback 共享诊断：`internal/backend/agent/model/router.go:247-273`；`fallback_router.go:188-193`。
- 对抗测试：`internal/backend/agent/model/zero_output_recovery_review_test.go`。

## 3. 独立复跑与新增测试

环境（离线，复用本机模块缓存）：

```bash
HOME=$(mktemp -d) GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off \
  GOFLAGS=-mod=readonly GOPATH=/Users/yaogj/go \
  GOMODCACHE=/Users/yaogj/go/pkg/mod GOCACHE=/Users/yaogj/Library/Caches/go-build
```

新增测试（仅测试文件，已通过）：

- `TestReviewGapResponsesExtraParamsHostedToolBypassesRecoveryGate`：Responses + extra params 注入 `web_search`；两次请求体均含 `web_search`，SHA-256 相等，`stream_recovery_attempts=1`。**F1**
- `TestReviewGapAnthropicExtraParamsHostedToolBypassesRecoveryGate`：Anthropic + extra params 注入 `web_search_20250305`；两次请求体均含 server tool，SHA-256 相等，`stream_recovery_attempts=1`。**F2**
- `TestReviewGapZeroBytePreEventRetryBypassesHostedToolGate`：Responses + 图片生成意图；第一次 200 零字节 EOF，L1 直接重发，两次请求体均含注入的 `image_generation`，`recovery_trigger=pre_event_eof`。**F3**
- `TestReviewGapResponsesUnrequestedHostedItemDoesNotBlockRecovery`：请求不含托管工具，响应先给 `web_search_call` item 再 EOF；零 ModelEvent 且恢复发生，`pre_recovery_last_sse_event_type=response.output_item.added`。**F4**
- `TestReviewZeroByteRecoveryNowBlockedByHostedToolRisk`：零字节 L2 + 图片生成意图，断言不恢复。**R1（行为变化）**

复跑结果：

```text
go test -race ./internal/backend/agent/model/ -run 'TestReview' -count=1   -> PASS (5 tests)
go test ./internal/backend/agent/model/ -count=1                           -> ok  cursor/internal/backend/agent/model  6.172s
go test ./internal/backend/forwarder/ -count=1                             -> ok  cursor/internal/backend/forwarder  115.630s
```

说明：上述 ReviewGap 用例目前断言的是**当前实现允许恢复**的现状，属留证用 characterization test；若门禁修复，应把期望改为“不发起恢复请求”，不要保留当前断言。

现有测试覆盖与缺口（复核结论）：

- 覆盖较好：`retry_zero_output_recovery_test.go` 覆盖了 direct `req.Tools`/override 的 image_generation 门禁、non-2xx、缺失状态、model event、budget、context、terminal/idle、JSON syntax；`openai_stream_test.go` / `anthropic_test.go` 覆盖了 Chat/Responses/Anthropic 的 14 字节部分帧恢复、请求体 hash 相等、预恢复字段；`provider_stream_final_test.go` 覆盖了 forwarder 投影、预字段不被 `BeginHTTPAttempt` 覆盖、HTTP 200 错误文案；`retry_test.go` 更新了 raw bytes 安全边界。
- 未覆盖（本次新增测试补齐）：extra params 合并后的最终请求体（F1）、Anthropic server tool（F2）、L1 零字节重发（F3）、响应中未请求的 hosted item（F4）、跨 fallback 渠道的 pre 字段最后写入（O1）。

## 4. 建议的最小修复方向（未实施）

1. **把托管工具门禁下沉到所有重发点**：L1 `retryAfterPreEventFailure` 与 L2 都必须检查同一风险事实。可选做法：在 `retryingStreamBody` 构造时传入“hosted risk”标志，或在 `doProviderRequest` 重发前统一检查；不能只在 `runStreamWithZeroEventRecovery` 检查。
2. **按最终序列化请求体判定，而不是 `req.Tools`**：在 `streamResponses` / `streamAnthropic` 完成 override + extra params + 图片策略 + Codex 过滤之后，用与发送前相同的 `bodyMap` 检查 `tools`；同时覆盖 Anthropic server tool 类型（任何非客户端 function/custom 工具都视为风险）。`hasOpenAIProviderHostedToolRisk` 当前的名字和放置点都会诱导“只查 req”的误用。
3. **响应侧防御**：在诊断中记录已观察到的 output item 类型（例如 `last_output_item_type`、`hosted_item_observed`），恢复前若看到任何未知/托管 item 类型则阻断。这能覆盖 F4，且不依赖请求侧可枚举的工具集合。
4. **可观测性（O1）**：若需要“首次”语义，pre 字段改为 first-writer-wins（仅当未设置时写入），或额外记录 `recovery_trigger_history` 计数；若不改，文档/注释应明确“最后一次恢复的恢复前状态”。
5. Chat Completions 的非 function 工具面（F6）建议在协议层拒绝或在恢复前保守阻断；需确认目标网关是否支持此类工具后再定。

以上均为设计建议；本次未改产品代码。

## 5. Design Readiness 与结论

- **“选项 A 常见路径（OpenAI Responses，仅 function 工具，2xx + 有字节 + 零事件）”：`verified-partial`。** 门禁、一次性预算、独立 decoder、输入一致性、诊断字段均有代码与离线合成证据；生产实例仍未重建/重启。
- **“选项 A 对 provider 托管工具安全”：`not-ready`。** F1（extra params 最终请求体）、F2（Anthropic server tool）、F3（L1 零字节重发）是可复现的阻断项；F4 是响应侧残余风险。修复前不应宣称“实际请求不含托管工具”这一安全条件成立。
- **不明结论**：F1/F2 的实际费用后果取决于目标 provider 是否在两次请求中都执行托管工具；本地 mock 只能证明请求被发出，不能证明真实计费。F4 取决于 provider/网关是否会在未请求时返回托管 item；OpenAI 正规端点不应如此，但兼容网关不可排除。[未知]

## 6. 本次未做的事

- 未修改任何产品代码；只新增测试文件 `internal/backend/agent/model/zero_output_recovery_review_test.go`。
- 未运行真实 provider、未读写真实配置/会话/凭据、未构建/安装/重启、未 commit/push。
- 未修改共享 `task/todo.md`、`plan.md`、`process.md`、PRD/Design；由主控统一整合。

## 7. WS-A 加固后最终定向复核（2026-12-10）

本节只复核 WS-A 加固相对选项 A 的新增变化，不重复验证选项 A 已有的一次性预算、请求体一致性、continuation 等实现。加固实现说明见同目录 `zero-output-recovery-hardening.md`。本次复核未修改产品代码，未调用真实 provider，未构建/重启/提交。

### 7.1 逐项结论

| 项 | 结论 | 精确锚点 | 证据 |
| --- | --- | --- | --- |
| F1：OpenAI 最终请求体（extra params / override / Chat / Responses） | **fixed** | `openai.go:441`、`970`（override）；`:479`、`:1022`（extra params）；`:486`、`:1032`（按最终 body 记录）；`openai_image_generation.go:24`、`50`、`72`（分类器） | `TestReviewResponsesExtraParamsHostedToolBlocksRecovery`、`TestOpenAIChatExtraParamsHostedToolBlocksRecovery`、`TestOpenAIProviderHostedToolRiskInFinalBody` |
| F2：Anthropic 最终请求体 server tool | **fixed** | `anthropic.go:50`（分类器）；`:276`、`:328`（override/JSON round-trip）；`:337`（extra params）；`:346`（最终 body 记录） | `TestReviewAnthropicExtraParamsHostedToolBlocksRecovery`、`TestAnthropicProviderHostedToolRiskInFinalBody` |
| F3：L1 零字节预事件重发 | **fixed** | `retry.go:750-755`；抑制原因 `hosted_tool_present`；决策 `retryDecisionNoRetryStreamHostedTool`（`retry.go:38`，`retry_observe.go:86`） | `TestReviewZeroBytePreEventHostedToolBlocksRetry`；`hits=1`、无 text delta、`StreamRecoveryAttempts=0`、`RetrySuppressionReason=hosted_tool_present` |
| F4：响应侧未请求的 hosted/未知 output item | **fixed（限已解析 item）** | `openai.go:1535`（message 放行）；`:1550-1553`（default 置位）；L2 检查 `retry.go:269` | `TestReviewResponsesUnrequestedHostedItemBlocksRecovery`；`hits=1`、`HostedItemObserved=true` |
| O1：pre 字段 first-writer-wins | **fixed** | `stream_diagnostics.go:389-407`（仅首次捕获 pre 字段，`streamRecoveryAttempts` 每次自增）；`:521-523`（Snapshot） | `TestProviderStreamRecoveryPreFieldsFirstWriterWins`；两次触发后首次字段不变、`StreamRecoveryAttempts=2` |
| debug recorder 白名单 | **fixed / 已接线** | `turn_diagnostics.go:75-82` 包含 `recovery_trigger`、5 个 `pre_recovery_*`、`hosted_tool_present`、`hosted_item_observed`；`debug_recorder.go:466` 固定列表包含 `retry_suppression_reason` | `recovery_diagnostics_whitelist_test.go:8-61`；新字段进入 `Event.Fields`，`body/tool_name/tool_args/authorization/api_key` 被丢弃 |
| 零字节 hosted 被 L1 抑制后的 fallback | **open（范围外残余，既有路径）** | `fallback_router.go:247-257`、`:314-334`；`recovery_policy.go:81-87`；`provider_failure.go:167-191`；`types.go:249-370`（`FallbackSafetyInfo` 无 hosted 字段） | 代码路径核实；未跑跨渠道 E2E，见 §7.6 |

说明：此前会话中一度怀疑 `turn_diagnostics.go` / `debug_recorder.go` 白名单没有接入新字段，系对文件旧片段的误判；当前文件已包含上述键，并有新增白名单测试覆盖，故结论改为 **fixed**。另发现加固证据 §6 的“修改文件”表未列 `internal/backend/forwarder/turn_diagnostics.go` 与 `recovery_diagnostics_whitelist_test.go`，但工作区实际包含这两处改动；属证据文档遗漏（不影响代码结论），建议主控补记。

### 7.2 最终 body 门禁覆盖矩阵

| 路径 | 最终 body 定型顺序 | 检查点 | 测试 |
| --- | --- | --- | --- |
| OpenAI Chat Completions | `RequestBodyOverride` → `requestBodyToMap` → `ApplyOpenAIExtraParams` → `enforceOpenAIOutputLimit` → `enforceOpenAIChatCompletionsImageGenerationToolPolicy` | `openai.go:486` | `TestOpenAIChatExtraParamsHostedToolBlocksRecovery`：hits=1，实际 body 含 `web_search` |
| OpenAI Responses | `RequestBodyOverride` → `requestBodyToMap` → `ApplyOpenAIExtraParams` → 输出/图片策略 → `filterCodexResponsesBody` → `applyCodexAffinityToBody` | `openai.go:1032` | `TestReviewResponsesExtraParamsHostedToolBlocksRecovery`；`TestOpenAIResponsesFunctionToolsOnlyRecoversOnce` 作正向对照 |
| Anthropic Messages | `RequestBodyOverride` / 正常构造 → `cloneRequestBodyOverride`（JSON round-trip，`request_override.go:10-24`）→ `applyAnthropicThinkingConfig` → `ApplyAnthropicExtraParams` → 输出预算覆盖 | `anthropic.go:346` | `TestReviewAnthropicExtraParamsHostedToolBlocksRecovery`；`TestAnthropicPartialFrameRecoversOnceWithoutConcat` 作正向对照 |
| L1 预事件零字节重发 | `streamOnce` 开头 `RecordProviderHostedToolPresence(false)`（`openai.go:404`、`anthropic.go:256`）；body 定型后写真实值 | `retry.go:750-755` | `TestReviewZeroBytePreEventHostedToolBlocksRetry` |
| L2 零事件 raw-byte 恢复 | 同上；`HostedItemObserved` 由响应侧置位 | `retry.go:264-273` | `TestRunStreamWithZeroEventRecoveryHostedToolFactGate`、`TestReviewZeroByteRecoveryNowBlockedByHostedToolRisk` |

覆盖要点：

1. **override / extra params 都在检查点之前**：三条路径的最终 body 都先经过 `RequestBodyOverride`、JSON round-trip、extra params 合并和各自的策略函数，再调用 `RecordProviderHostedToolPresence(...)`。因此不是按 `req.Tools` 判定，而是按实际将要 `json.Marshal` 的 `bodyMap` 判定；`recordLLMRequestArtifact` 只序列化记录，不改写 body（`artifacts.go:14-52`）。
2. **Chat 图片生成工具会被策略删除**：`enforceOpenAIChatCompletionsImageGenerationToolPolicy`（`openai_image_generation.go:97-115`）在最终检查前移除 `type=image_generation`，所以 Chat 最终 body 不含该托管工具，`HostedToolPresent=false` 是事实而非漏判；Chat 侧未发现 `modalities` 等 tools 之外的托管图片生成字段（`openai.go` 中无 `modalities` 命中）。
3. **Anthropic 正常客户端工具无 `type`**：正常构造的 `[]anthropicTool` 经 `cloneRequestBodyOverride` 变为通用 `map[string]any`，分类器把缺失/空 `type`、`function`、`custom` 视为客户端；版本化 server tool type（如 `web_search_20250305`、`bash_20250124`）视为风险。
4. **L2 的托管事实先于 raw-byte/2xx/预算判断**：`retry.go:264-273` 在读取 raw bytes、2xx、预算之前检查 `HostedToolPresent || HostedItemObserved`，任一为 true 直接返回，不触发 `BeginStreamRecoveryAttemptWithTrigger`。
5. **事实生命周期**：`resetAttemptLocked`（`stream_diagnostics.go:344-367`）只重置 `hostedItemObserved` 和 `retrySuppressionReason`，**不重置** `hostedToolPresent` 与 `preRecoveryCaptured`；`streamOnce` 开头显式把 `hostedToolPresent` 置 false，保证 fallback 换渠道/第二次构造 body 不沿用旧事实。两个生产适配器的 `Stream()` 都会在诊断为 nil 时创建空诊断（`openai.go:395-397`、`anthropic.go:247-249`），所以生产链路不会因 nil 跳过 L2 事实门禁。

### 7.3 L1 / L2 实现摘录

L2（`retry.go:264-273`）：

```go
if req.StreamDiagnostics != nil {
    snapshot = req.StreamDiagnostics.Snapshot()
    // 托管工具/未知 output item 的事实由适配器按最终序列化请求体与响应流写入；
    // 任一为 true 都禁止发起第二次请求，避免重复 provider 侧副作用。
    if snapshot.HostedToolPresent || snapshot.HostedItemObserved {
        return err
    }
}
```

L1（`retry.go:750-755`）：

```go
if body.retry.diagnostics.Snapshot().HostedToolPresent {
    body.mu.Unlock()
    body.retry.diagnostics.RecordRetrySuppression("hosted_tool_present")
    body.recordDecision(retryDecisionNoRetryStreamHostedTool, truncatedErr)
    return truncatedErr
}
```

L1 的检查位置在 `body.rawBytes`、`ctx.Err()` 之后，`canRetry` / 恢复次数 / 预算之前。已有 raw bytes 或 context 取消时本来就不会重发；剩余可重发路径统一被 hosted 事实拦截。`retryDecisionNoRetryStreamHostedTool` 在 `retry_observe.go:86` 归入 error/failed，不会被误记为成功。

### 7.4 forwarder 投影与终态顺序

`applyProviderStreamDiagnostics`（`actor.go:706`）搬运：

- `RecoveryTrigger`、`PreRecoveryByteCount`、`PreRecoverySSEType`、`PreRecoveryHTTPStatus`、`PreRecoveryHTTPAttempt`、`PreRecoveryCloseCause`（`actor.go:758-763`）；
- `HostedToolPresent`、`HostedItemObserved`（`actor.go:764-765`）；
- 非空 `RetrySuppressionReason` 覆盖默认值（`actor.go:766-768`）。

`handleProviderDoneEvent` 的顺序是：`applyProviderTerminalErrorStats`（`:1443` 错误分支 / `:1463` 截断分支，可能写入默认 `RetrySuppressionReason`）→ `applyProviderStreamDiagnostics`（`:1470`，用 `hosted_tool_present` 覆盖）→ `recordProviderTerminal`（`:1500`）。因此最终 `provider_stream_finished` 的 `retry_suppression_reason` 是 `hosted_tool_present`，不会被默认值覆盖。`recordProviderTerminal`（`actor.go:1017-1031`）有 `ProviderTerminalRecorded` 幂等门禁；取消路径 `service.go:1034` 也在记录前调用 `applyProviderStreamDiagnostics`。

终态字段见 `providerTerminalFields`：`actor.go:913-920` 输出 `recovery_trigger`、5 个 `pre_recovery_*`、`hosted_tool_present`、`hosted_item_observed`；`:938` 输出既有 `retry_suppression_reason`。

### 7.5 测试断言已改为“不重发”

| 用例 | 断言（关键行） | 当前结果 |
| --- | --- | --- |
| `TestReviewResponsesExtraParamsHostedToolBlocksRecovery` | `gotHits != 1` → fail（`:103-105`）；实际 tools 含 `web_search`（`:106-108`） | PASS |
| `TestReviewAnthropicExtraParamsHostedToolBlocksRecovery` | `gotHits != 1` → fail（`:174-176`）；实际 tools 含 `web_search_20250305`（`:177-179`） | PASS |
| `TestReviewResponsesUnrequestedHostedItemBlocksRecovery` | `gotHits != 1` → fail（`:234-236`）；`HostedItemObserved=true`（`:241-243`） | PASS |
| `TestReviewZeroByteRecoveryNowBlockedByHostedToolRisk` | `calls != 1` → fail（`:273-275`） | PASS |
| `TestReviewZeroBytePreEventHostedToolBlocksRetry` | `gotHits != 1` → fail（`:343-345`）；0 text delta（`:349-357`）；`StreamRecoveryAttempts=0`、`RetrySuppressionReason=hosted_tool_present`（`:358-364`） | PASS |
| `TestOpenAIChatExtraParamsHostedToolBlocksRecovery` | `hits != 1` → fail（`:179-181`） | PASS |
| `TestRunStreamWithZeroEventRecoveryHostedToolFactGate` | hosted：`calls=1`、attempts=0；非 hosted：`calls=2`、attempts=1（`:250-258`） | PASS |
| `TestOpenAIResponsesFunctionToolsOnlyRecoversOnce` | `hits=2`、两次 body SHA-256 相等（`:118-123`） | PASS（正向对照，确认未过度阻断） |
| `TestOpenAIChatPartialFrameRecoversOnceWithoutConcat` / `TestAnthropicPartialFrameRecoversOnceWithoutConcat` | 仅客户端工具的既有恢复仍发生 | PASS（正向对照） |

RED 依据：加固证据 `zero-output-recovery-hardening.md` §3 记录了先改期望、不改产品代码时的输出——F1/F2/F4/L1 四个用例均为 `hits = 2, want 1`，即旧实现确实会二次请求；§5 记录了 `ReviewGap*` 改名为 `TestReview*Blocks*`、期望从“允许恢复”改为“只发 1 次”。当前实现下上述断言全部通过，说明测试不再断言旧漏洞。

实际运行（离线，复用本机模块缓存；只跑相关子集，未跑全包）：

```bash
HOME=$(mktemp -d) GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off \
  GOFLAGS=-mod=readonly GOPATH=/Users/yaogj/go \
  GOMODCACHE=/Users/yaogj/go/pkg/mod GOCACHE=/Users/yaogj/Library/Caches/go-build
```

```text
go test ./internal/backend/agent/model/ -run 'TestReview|TestOpenAIProviderHostedToolRiskInFinalBody|TestAnthropicProviderHostedToolRiskInFinalBody|TestOpenAIResponsesFunctionToolsOnlyRecoversOnce|TestOpenAIChatExtraParamsHostedToolBlocksRecovery|TestRunStreamWithZeroEventRecoveryHostedToolFactGate' -count=1 -v
... PASS
ok  	cursor/internal/backend/agent/model	0.561s

go test -race ./internal/backend/agent/model/ -run 'TestReview|TestOpenAIProviderHostedToolRiskInFinalBody|TestAnthropicProviderHostedToolRiskInFinalBody|TestOpenAIResponsesFunctionToolsOnlyRecoversOnce|TestOpenAIChatExtraParamsHostedToolBlocksRecovery|TestRunStreamWithZeroEventRecoveryHostedToolFactGate' -count=1
ok  	cursor/internal/backend/agent/model	1.446s

go test -race ./internal/backend/agent/model/ -run 'TestOpenAIChatPartialFrameRecoversOnceWithoutConcat|TestAnthropicPartialFrameRecoversOnceWithoutConcat' -count=1 -v
--- PASS: TestAnthropicPartialFrameRecoversOnceWithoutConcat (0.01s)
--- PASS: TestOpenAIChatPartialFrameRecoversOnceWithoutConcat (0.00s)
ok  	cursor/internal/backend/agent/model	1.394s

go test -race ./internal/backend/agent/model/ -run 'TestIsFallbackEligibleError_RawBytesObservedBlocks' -count=1 -v
--- PASS: TestIsFallbackEligibleError_RawBytesObservedBlocks (0.00s)
    --- PASS: .../stream_decode_no_bytes (0.00s)
    --- PASS: .../stream_decode_with_bytes (0.00s)
ok  	cursor/internal/backend/agent/model	1.339s

go test -race ./internal/backend/forwarder/ -run 'TestProviderStreamDiagnosticsProjectsFinalRecoveryAttempt|TestProviderStreamRecoveryPreFieldsFirstWriterWins|TestDebugRecorderKeepsRecoveryAndHostedDiagnosticFields' -count=1 -v
--- PASS: TestProviderStreamDiagnosticsProjectsFinalRecoveryAttempt (0.00s)
--- PASS: TestProviderStreamRecoveryPreFieldsFirstWriterWins (0.00s)
--- PASS: TestDebugRecorderKeepsRecoveryAndHostedDiagnosticFields (0.01s)
ok  	cursor/internal/backend/forwarder	1.661s
```

说明：`TestReview` 子集输出较长，上面只摘录末尾汇总行；每个用例的 PASS 行已在 §7.5 表内逐一核对。未运行 `internal/backend/agent/model` 或 `internal/backend/forwarder` 全包，避免重复加固文档 §4.3 已记录的全包结果。

### 7.6 “零字节 hosted 被 L1 抑制后 fallback 仍可能切换渠道”的归属

**机制核实（代码路径）**：

1. L1 门禁返回 `newStreamTruncatedError(provider, cause)`（`retry.go:731`），此时 `RawBytesObserved=false`；`IsRecoverableTruncatedStreamError` 对 `Err=io.EOF` 返回 true（`retry.go:657-669`；`isRetryableStreamReadError` 包含 `io.EOF`）。
2. `classifyProviderFailure` 对零字节可恢复 `StreamTruncatedError` 给出 `Switchable: true`（`provider_failure.go:167-191`）。
3. `streamWithFallback` 的阻断条件只有：`channelSafety.OutputObserved()`（无字节/无 model event/无 side effect）、context done、`isFallbackEligibleError`、预算（`fallback_router.go:247-275`）。`BlocksReplayOrSwitch` 只包含 output/build（`recovery_policy.go:81-87`），`FallbackSafetyInfo` 没有 hosted 字段（`types.go:249-370`），`isFallbackEligibleError` 也不读取 `StreamDiagnostics`（`fallback_router.go:314-334`）。
4. 因此，L1 抑制后错误会以“零输出、可恢复截断”进入 fallback 判定，**可能切换到下一渠道**；下一渠道的适配器会重新构造并发送包含同一托管工具的请求。

补充事实：`fallback_router_test.go:445-456` 的既有用例 `TestIsFallbackEligibleError_RawBytesObservedBlocks/stream_decode_no_bytes` 明确断言零字节 `StreamTruncatedError` 的 `eligible=true`（有字节才阻断）；该测试不在本次 diff 中，本次 `-race` 复跑仍 PASS。这证明“零字节截断允许 fallback”是加固前就存在的、被测试固定的行为，不是本次加固新增的判定。

**新增还是既有**：

- **既有路径，不是本次新增**。`git diff --name-only` 中没有 `fallback_router.go`、`recovery_policy.go`、`internal/backend/agent/model/types.go`；本次加固没有新增或修改 fallback 逻辑。
- 加固前，L1 会对零字节预事件失败重发同渠道；如果这次重发仍是零字节，错误同样以零输出、可恢复截断进入同一 fallback 判定（`HTTPAttempts` 不参与 `BlocksReplayOrSwitch`，`HTTPAttempts==0` 也不成立），所以“跨渠道重复托管调用”在加固前就存在。若 L1 重发成功，则不会 fallback；加固后 L1 不再重发，fallback 在该场景也会被触达，**既有路径的暴露面可能扩大**，但 fallback 判定和安全事实本身未变。
- **分类：open / 范围外残余（既有路径）**，与加固证据 §9.4 一致，也受工单“不改 fallback 路由”的授权限制。它不阻断“本次新增 L1/L2 raw-byte 恢复门禁”的窄结论；但会阻断任何“托管工具绝不会第二次执行”的宽结论。
- **未验证**：本次未构造两渠道 router 的端到端用例，未验证真实 fallback 链；`[未验证]` 仅指运行链，代码路径为 `[事实]`。按授权未改 fallback、未新增产品代码。

### 7.7 残余与未闭环项

1. **fallback 跨渠道重复托管调用**：open，范围外既有路径；见 §7.6。不改 fallback 的前提下不能声称全链安全。
2. **F4 只覆盖 `applyOutputItem` 可见 item**：若 provider 只发 `response.web_search_call.searching` 等未解析事件而不发 output item，当前不会置位；加固证据 §9.1 已列为残余。
3. **Anthropic `type=custom` 伪装**：分类器把 `custom` 视为客户端工具；若兼容网关把托管工具伪装为 `custom`，当前不阻断；§9.2。
4. **Codex managed 路径无专门集成测试**：判定点在 Codex 过滤之后，代码路径相同，但没有构造 Codex managed 请求做端到端断言；§9.8。
5. **未知但无害的 output item 会被保守阻断**：例如未来新增的纯展示 item 未列入 `message/reasoning/function_call/image_generation_call`，会降低恢复可用性，但不增加副作用风险；§9.6。
6. **首次请求副作用不可撤销**：门禁只阻止第二次请求；第一次请求可能已在 provider 侧执行/计费；§9.5。
7. **生产未验证**：未重新构建/安装/重启，运行实例仍是旧二进制；未调用真实 OpenAI/Anthropic/兼容网关，未在 Cursor GUI 验证；§10.1-10.4。
8. **fallback / continuation 完整链未验证**：§10.7-10.8。
9. **F4 对已知 `image_generation_call` 的畸形响应未单独取证**：该类型走 `applyOutputItem` 的已知分支（`openai.go:1542-1549`），正常路径由请求侧 `HostedToolPresent` 或 `emitImageGenerationStarted` 产生的 ModelEvent 阻断 L2；本次未构造“无 ID、无 image data、无 ModelEvent”的畸形 item 验证 F4 是否仍覆盖。属测试缺口，未观察到现实 provider 会这样返回。
10. **加固证据 §6 修改文件清单不完整**：未列 `turn_diagnostics.go` 和白名单测试，实际工作区包含这两处改动；代码已接线并有测试，属文档证据遗漏，不是产品缺口。

### 7.8 最终结论

**可以仅声称：本次新增的 raw-byte 恢复安全门禁通过。** 精确范围是：

- 在 OpenAI Chat Completions、OpenAI Responses、Anthropic Messages 三条生产适配器链路上，L2 零事件 raw-byte 恢复与 L1 零字节预事件重发都以**最终序列化请求体**的托管工具事实、以及**响应侧已解析的未知 output item** 事实为准；
- 离线 `httptest` 合成流证明：托管工具/托管 item 存在时只发 1 次请求，仅 function 工具时仍允许既有的 1 次恢复；
- 预恢复字段 first-writer-wins、forwarder 投影顺序、debug recorder 白名单均已接线并有测试。

**不能声称**：

- “托管工具没有被执行/计费第二次”——fallback 跨渠道和首次请求副作用仍在；
- “fallback 不会切换渠道”——见 §7.6；
- “所有 provider 事件类型都已覆盖”——F4 仅覆盖已解析 item；
- “生产已验证”——未重建/重启、未调用真实 provider；
- “整条恢复链已 accepted”——当前证据层级是 `verified-partial`，不是 `accepted`。

本次复核只追加本文件，未改产品代码、未调用真实 API/配置/会话、未构建/重启/提交。
