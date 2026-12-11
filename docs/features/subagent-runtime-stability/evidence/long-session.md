# 长会话运行稳定性验证（真实 Cursor CLI + 隔离 Host + 本地 mock 上游）

- 日期：2026-12-09
- 工单：`/tmp/ws-a-long-session.md`
- 模型：`long-probe-83e4034e`（ChannelID `646b82965bcc02b1`，Responses 端点，xhigh）
- 会话：Cursor Agent CLI session `05ff3d5e-38df-464b-ad4c-30864d894a78`
- 结论：36/36 轮成功，未出现挂起、模型路径 4xx/5xx、重复/缺失结果或未配对工具；第 12 轮 Task/`generalPurpose` 子代理请求与回传成功；历史从 5 个 input item 单调增长到 239 个，所有请求仍携带 T01 token；未触发压缩/摘要请求。**证据层级为“真实 Cursor CLI + 真实 BYOK 转发链 + 本地 mock 上游”，不代表真实 DeepSeek、生产流量、自动压缩或迟到/重复结果处理已验收。**

## 1. 边界与隔离

- 真实入口：真实 HOME 的 `cursor-agent` 2026.11.13-eacade1，`CURSOR_API_ENDPOINT=http://127.0.0.1:18190`，真实 HOME 仅用于 CLI 自身认证状态；模型请求经隔离 Host 转发。
- 隔离 Host：由临时编译的 `host_probe.test` 从临时配置副本启动，监听 `127.0.0.1:18190`；`--list-models` 确认模型可见为 `646b82965bcc02b1 - long-probe-83e4034e [BYOK]`。
- 临时配置：仅含 probe 渠道，`providerFallback` 关闭，顶层 outbound proxy 关闭，gateway 关闭；`proxyListenAddr=127.0.0.1:18180` 全程未监听。
- 上游：本地 mock `127.0.0.1:18200`，只接受 `/v1/responses`；36 轮共 49 次模型请求全部到达该 mock，**零外部模型调用**。真实 DeepSeek/其他 provider 未配置、未调用。
- 工作区：`/tmp/wsalong-83e4034e/ws`，合成文件 `turn-01.txt`…`turn-36.txt`（内容 `WS-LONG-83e4034e-Tnn`）与 `recall.txt`；无真实业务内容。
- 硬上限：36 个 CLI 轮次、100 次 mock 请求。实际 36 / 49，均未超限。T01、T02 是 36 轮中的前两轮 smoke，不额外增加轮次。

## 2. 轮次设计

- T01 为首轮（无 `--resume`）；T02–T36 均以 `--resume 05ff3d5e-...` 启动新进程，验证跨进程续接。
- 每 3 轮（T03、T06…T36）为工具轮：mock 先返回 `Read` 调用，CLI 执行后带 `function_call_output` 续轮，mock 再返回最终 token。
- T12 为 Task 轮：父请求触发 `Task`（`subagent_type=generalPurpose`），子代理独立发起 1 次模型请求（无 `ROUND` 标记），父会话收到子代理结果后续轮并完成。
- T24 为历史回看轮：要求回看第 1 轮 token；mock 对 round 24 输出回显 T01 token。
- 每轮 mock 先输出 14 段、共 7168 bytes 的合成 reasoning filler（仅计数，不记录正文），再输出 `LONG-83e4034e-Tnn-OK`。工具轮因两次模型调用出现 28 段/14336 bytes。
- 每轮 CLI 进程 30 秒超时；超时、非 success、token 缺失、工具未配对、错误关键词任一命中即停止。实际无命中。

## 3. 逐轮结果

| 轮次 | CLI 结果 | 耗时 ms | 工具（started/completed） | 本轮 mock 请求 | 末次 input_items | 末次 body_bytes | 期望 token |
|---|---|---:|---|---:|---:|---:|---|
| T01 | exit 0 / success | 1781 | - | 1 | 5 | 38874 | PASS |
| T02 | exit 0 / success | 1029 | - | 1 | 11 | 40917 | PASS |
| T03 | exit 0 / success | 1640 | read / read | 2 | 19 | 43421 | PASS |
| T04 | exit 0 / success | 1142 | - | 1 | 25 | 45474 | PASS |
| T05 | exit 0 / success | 934 | - | 1 | 31 | 47527 | PASS |
| T06 | exit 0 / success | 1468 | read / read | 2 | 39 | 50031 | PASS |
| T07 | exit 0 / success | 1339 | - | 1 | 45 | 52084 | PASS |
| T08 | exit 0 / success | 1423 | - | 1 | 51 | 54137 | PASS |
| T09 | exit 0 / success | 1536 | read / read | 2 | 59 | 56641 | PASS |
| T10 | exit 0 / success | 1085 | - | 1 | 65 | 58694 | PASS |
| T11 | exit 0 / success | 1299 | - | 1 | 71 | 60747 | PASS |
| T12 | exit 0 / success | 1952 | task / task | 2 + 1* | 79 | 63655 | PASS |
| T13 | exit 0 / success | 1561 | - | 1 | 85 | 65708 | PASS |
| T14 | exit 0 / success | 1275 | - | 1 | 91 | 67761 | PASS |
| T15 | exit 0 / success | 2209 | read / read | 2 | 99 | 70265 | PASS |
| T16 | exit 0 / success | 1273 | - | 1 | 105 | 72318 | PASS |
| T17 | exit 0 / success | 1450 | - | 1 | 111 | 74371 | PASS |
| T18 | exit 0 / success | 2247 | read / read | 2 | 119 | 76875 | PASS |
| T19 | exit 0 / success | 1502 | - | 1 | 125 | 78928 | PASS |
| T20 | exit 0 / success | 1467 | - | 1 | 131 | 80981 | PASS |
| T21 | exit 0 / success | 2435 | read / read | 2 | 139 | 83485 | PASS |
| T22 | exit 0 / success | 1486 | - | 1 | 145 | 85538 | PASS |
| T23 | exit 0 / success | 1567 | - | 1 | 151 | 87591 | PASS |
| T24 | exit 0 / success | 2655 | read / read | 2 | 159 | 90121 | PASS |
| T25 | exit 0 / success | 1908 | - | 1 | 165 | 92195 | PASS |
| T26 | exit 0 / success | 1729 | - | 1 | 171 | 94248 | PASS |
| T27 | exit 0 / success | 2496 | read / read | 2 | 179 | 96752 | PASS |
| T28 | exit 0 / success | 1748 | - | 1 | 185 | 98805 | PASS |
| T29 | exit 0 / success | 2429 | - | 1 | 191 | 100858 | PASS |
| T30 | exit 0 / success | 2369 | read / read | 2 | 199 | 103362 | PASS |
| T31 | exit 0 / success | 1828 | - | 1 | 205 | 105415 | PASS |
| T32 | exit 0 / success | 2251 | - | 1 | 211 | 107468 | PASS |
| T33 | exit 0 / success | 2220 | read / read | 2 | 219 | 109972 | PASS |
| T34 | exit 0 / success | 2341 | - | 1 | 225 | 112025 | PASS |
| T35 | exit 0 / success | 1781 | - | 1 | 231 | 114078 | PASS |
| T36 | exit 0 / success | 2451 | read / read | 2 | 239 | 116582 | PASS |

\* T12 另含子代理独立模型请求 1 次（不带 `ROUND` 标记），已在总数中单列。

- 36 轮总耗时 63,306 ms，平均 1,758.5 ms，最大 2,655 ms（T24），无轮次接近 30 秒超时。
- 36 轮均为 `subtype=success`、`is_error=false`；每轮结果恰含 1 次期望 token，无缺失、无重复。
- 12 个工具轮（含 T12 Task）全部 `started`/`completed` 一一配对，无未配对工具。

## 4. mock 请求与历史增长

- mock 请求总数 49（上限 100）：
  - 普通最终回答 22；
  - 工具调用请求 12；
  - 工具续轮请求 12；
  - 子代理请求 1（T12）；
  - mock v1 阶段 T01/T02 共 2。
- 历史 `input_items` 从 T01 的 5 单调增长到 T36 的 239；请求体从 38,874 bytes 增长到 116,582 bytes。
- T24：工具调用请求 157 items / 89,754 bytes，续轮请求 159 items / 90,121 bytes，两次请求均 `has_t01_token=true`；CLI 结果同时含 `LONG-83e4034e-T24-OK` 与 `LONG-83e4034e-T01-OK`。该 T01 回显由 mock 在 round 24 主动附加，**证明历史请求仍携带早期 token，不冒充模型语义回忆**。
- T36 请求仍 `has_t01_token=true`，说明 36 轮内未丢失第 1 轮内容。
- 无 `kind=aux` 请求，未观察到压缩/摘要调用；本证据不能证明真实 DeepSeek 长会话的自动压缩行为。
- 49 次请求的 `reasoning_items` 均为 0、`has_filler=false`：mock 只发送 `reasoning_text.delta`，适配器向 CLI 展示 thinking，但未将其持久化为可回放 reasoning item。因此本次**不验证 reasoning 回放**；该缺口已由 `evidence/issue1.md` 的真实 DeepSeek 两调用补证单独覆盖。

## 5. 工具与子代理

- 12 个工具轮次（T03、T06、T09、T12、T15、T18、T21、T24、T27、T30、T33、T36）全部成功；Read 轮与 Task 轮均无 `pending exec not found`、无 `timed_out`、无 `backend_unavailable`。
- T12 Task：
  - 父请求（seq 15）77 items / 63,120 bytes，mock 返回 `Task` 调用，参数含 `description`、`prompt`（`SUBTASK=12-SUB`）、`subagent_type=generalPurpose`；
  - 子代理请求（seq 16，无 ROUND 标记）独立到达 mock，mock 返回 `LONG-83e4034e-SUB-OK`；
  - 父续轮请求（seq 17）79 items / 63,655 bytes，含 `function_call`/`function_call_output` 且 `subagent_token_seen=true`；
  - CLI 观察到 `task` started/completed 各 1 次，最终 `success`，结果含 `LONG-83e4034e-T12-OK`。
- 结论：Task 工具的“父调用 → 子代理独立模型请求 → 结果回父 → 父续轮”在本地 mock 协议下贯通；未验证真实 DeepSeek 子代理、后台子代理、子代理工具循环或多子代理并发。

## 6. 异常与耗时检查

- CLI 侧：36 轮 `exit=0`、`subtype=success`、`is_error=false`；`invalid_request_error`、`backend_unavailable`、`pending exec not found`、`timed_out`、`status_4xx`、`status_5xx` 关键词计数均为 0。
- 模型路径：49 次 `provider_response` 全部 `status=completed`；无重试决策原因，无 fallback 切换（probe 为单渠道）。
- Host 辅助路由（非模型路径）：
  - `GetDefaultModelForCli` 502 × 37（每个 CLI 进程启动 1 次，含 `--list-models`）；
  - `ListMarketplaces` 404 × 36；
  - `GetDeploymentIntegrationAvailability` 404 × 36。

  这些是隔离 Host 未实现的 Cursor 原生控制面能力，CLI 均继续运行并成功完成 36 轮；**不属于 `/v1/responses` 模型路径 4xx/5xx**。
- `pending_exec_observation` 12 条（每个工具轮 1 条）：`disposition=ignored_stale_control`、`kind=stream_close`、`phase=waiting_external`。代码路径 `internal/backend/forwarder/service.go:1295` 将重连客户端的 heartbeat/stream_close 视为幂等噪声并返回 nil（`shouldIgnoreStaleExecControl`，同文件 `:3742`），未进入 `missing_control` 或 `pending exec not found` 分支。该警告在本运行中未造成失败，但属于需持续观察的降级观测。
- 耗时：CLI 单轮最大 2,655 ms；Host `request_finished` 最大 1,880 ms，>1 s 14 条，>5 s / >10 s 均为 0；`model_call_final` 最大 371 ms。本构建/运行未产生 `bidi_stage_timing`、`actor_command_timing` 或 `stage_timing` 字段（全日志 0 命中），**相关 actor/阶段耗时无法从本次证据给出**。

## 7. 副作用、清理与真实环境

- `~/.cursor/cli-config.json` 被 CLI 自行更新：SHA256 `a03d6a56...` → `d03791da...`；变更路径 8 个：
  `model.modelId`、`model.displayModelId`、`model.displayName`、`model.displayNameShort`、`selectedModel.modelId`、新增 `modelParameters.646b82965bcc02b1`、`modelSelectionHistory` 10→11、`privacyCache.updatedAt`。
  `authInfo` 子树哈希前后一致；未恢复、未覆盖。运行前备份位于临时根 `state/cli-config.before.json`（SHA256 `a03d6a56...`，随临时根销毁）。未发现其他路径变化；`privacyCache.updatedAt` 无法区分 CLI 自身写入与用户操作，但除此之外无并发修改迹象。
- 36 轮 CLI stderr 均有同一条 keychain 保存失败提示（`errSecInteractionNotAllowed`，security exit 36），CLI 明确继续使用已有凭据；本次未向 keychain 写入凭据。
- 真实环境未变：产品配置 `~/.cursor-local-assistant-v2/config.yaml` SHA256 `b11f8d84...`；应用二进制 `/Applications/cursor-byok.app/Contents/MacOS/cursor-byok` SHA256 `dc76d691...`；Cursor `settings.json` SHA256 `cd3aefca...`；`agent-cli-state.json` SHA256 `e6f84a13...`；真实实例 PID 1365 仍监听 `127.0.0.1:18080/18090`。未修改产品代码、未重启真实实例。
- 清理：临时探针测试文件 `internal/backend/probe_manual_test.go` 已删除；隔离 Host、mock、残留 cursor-agent worker（PID 62238）均已停止；`18190/18200/18180` 已无监听；`~/.cursor/projects/tmp-wsalong-83e4034e-ws` 已删除；临时根 `/tmp/wsalong-83e4034e` 在证据落盘后销毁。
- 保留：Cursor chat 目录 `~/.cursor/chats/18be8299e0b68dbf59ccd532ab3719a2/05ff3d5e-38df-464b-ad4c-30864d894a78`（2 个文件，约 12 MB），按要求未删除。

## 8. 覆盖结论与缺口

- 已覆盖：真实 Cursor CLI 跨进程 resume、36 轮同会话稳定运行、历史单调增长、Read 工具循环、Task/子代理一次请求与回传、无挂起/超时/模型路径 4xx/5xx/重复 token/未配对工具。
- 未覆盖：
  - 真实 DeepSeek Responses（本次为本地 mock）；
  - 生产流量与真实业务内容；
  - 自动压缩/摘要触发；
  - 迟到、重复、丢失工具结果的注入；
  - 多子代理并发、后台子代理、子代理自身工具循环；
  - `bidi_stage_timing`/`actor_command_timing` 阶段耗时（本次构建无该字段）；
  - reasoning item 回放（mock 未产生 reasoning item，见 §4）。
- 因此本任务仍为 `verified-partial`：长会话运行稳定性获得了真实客户端层的合成证据，但不能替代真实 DeepSeek/生产入口验收，也不改变 G1/G2/G3/G4 中其他未闭合项。

## 9. 真实 DeepSeek 长会话与自动压缩观测（2026-12-09）

授权与边界：用户明确授权读取本机 Cursor 数据库中的会话内容和 BYOK 日志，用于验证真实 DeepSeek 长会话与自动压缩。本节只使用**元数据、事件计数、token/字节数、状态与耗时**；未读取、记录或输出提示词、工具参数、工具结果正文、业务代码或用户正文。只读访问，未修改真实会话、配置或运行实例，未重启、未 commit。

### 9.1 真实会话与规模

- 观测窗口 `2026-12-10T06:09Z–07:19Z`（本地 2026-12-09 22:09–23:19）；运行实例 PID 1365 的 app session `20261210T052307.438270Z-cf23b9f727da`。
- `daca4cc7-524e-4af5-8326-238c9b4e5fba`：Cursor `composerHeaders` 中 `isSubagent=1`、`subagentTypeName=generalPurpose`，与主会话 `4919196a-...` 同一 workspace；`composerData.modelConfig.modelName=7f0ef29ceb6128b9`（BYOK `deepseek-flash-kq`），采样时 Cursor 侧 `contextTokensUsed=214,963/270,000`（79.6%），BYOK `state.json` 为 195,800/270,000；上下文 1,825 个 item；303 个唯一工具调用 / 303 个唯一结果。
- `fb7f6d9c-0133-4304-a38a-b3b75dc8d303`：同样为 `generalPurpose` 子代理、同一 workspace、同一 BYOK 模型；采样时 Cursor 侧 145,543/270,000（53.9%），BYOK 136,663/270,000；上下文 1,895 个 item；326 个工具调用 / 325 个结果，其中 1 个 `Shell` 调用在 07:19:40Z 仍为在途（`current_loop_status=waiting_tool`），不按丢失计。
- Cursor transcript 文件分别为 299 / 326 行（1 条 user + 298 / 325 条 assistant）；仅统计行数与角色，未读取正文。
- Cursor `composerData` 的 `status` 采样时为 `aborted`，但 BYOK `state.json` 持续更新、模型调用继续；该状态语义未被解释，不作为通过或失败依据。

### 9.2 自动压缩事件

两个真实 DeepSeek 会话各发生 2 次自动压缩，均为 `trigger=auto`、`request_source=current_turn_compaction`，`context_window_size=270,000`、`reserve_tokens=27,000`（触发点约为 90%），`preserve_current_turn_inputs=true`：

| 会话 | compaction_request seq / 时间 | context_tokens | messages_to_compact | summary seq / 长度 | 第二次请求 seq / 时间 |
|---|---|---:|---:|---|---|
| daca | 498 / 06:20:15.991Z | 243,191 | 213 | 500 / 3,969 chars | 1085 / 06:43:43.299Z（246,827，160 条，summary 4,433 chars） |
| fb7f | 588 / 06:24:09.682Z | 244,368 | 235 | 590 / 4,287 chars | 1437 / 06:56:42.559Z（244,350，278 条，summary 5,441 chars） |

- 4 次压缩摘要均由真实 DeepSeek Responses 生成：`model=deepseek-flash`、`provider=openai`、`endpoint=/v1/responses`、`channel=deepseek-flash-kq`、`runtime_model=7f0ef29ceb6128b9`；`finish_reason=completed`、`error=""`；输入 9,541–14,220 tokens、输出 1,370–1,818 tokens、耗时 7,073–8,730 ms。
- 压缩布局 `version=1`，`prefix_start/prefix_end/tail_start` 正常推进（daca 0→492→1077；fb7f 0→582→1429），`source_digest` 64 字符，`pinned_inputs` 8/7 个；摘要长度 3,969–5,441 字符。
- 压缩后首批普通模型调用的 `prompt_tokens_total` 从约 243k–247k 降至 23,036 / 26,546（daca）和 23,581 / 23,672（fb7f），随后继续增长；均为 `finish_reason=tool_calls`、无错误。说明压缩投影已应用且会话继续。

### 9.3 真实模型调用与结果配对

- 两个会话合计 **602 次真实 DeepSeek 调用**（288 + 314；截至 07:19Z 采样），全部 `model=deepseek-flash`、`endpoint=/v1/responses`；0 条 `error`；4 条 `finish_reason=completed`（压缩摘要），其余 598 条为 `tool_calls`。
- 单次耗时 p95 约 12.7 / 13.1 秒；最大 46,151 ms（fb7f，输出 8,134 tokens、`tool_calls`、无错误）和 29,575 ms（daca，输出 3,988 tokens、`tool_calls`、无错误），均未达到 60 秒超时。
- 工具配对：daca 303/303、无重复 ID；fb7f 326 调用 / 325 结果，采样时唯一缺口为在途 `Shell`，无重复 ID、无已完成结果丢失。`tool_call` 的 `reasoning_origin` 全部指向 `openai / deepseek-flash / openai_responses:api.deepseek.com / completed`。
- 当前 diagnostics 未见 `backend_unavailable`、`timed_out`、`pending exec not found` 或 502/60 秒事件；06:09 启动阶段有 6 次 525（控制面/Cpp 编辑历史等）和 404 控制面，未落在模型响应路径。

### 9.4 延迟与降级观测（未判为通过）

- `bidi_stage_timing` 在截至 07:19Z 的采样窗口内 790 条，全部 >5 秒：p50 6,200 ms、p99 12,599 ms、最大 14,249 ms；>10 秒 20 条，>30 秒/60 秒 0 条。按请求：daca 410 条、最大 11,613 ms；fb7f 358 条、最大 14,249 ms。
- `actor_command_timing` 16 条，全部 >5 秒，最大 10,123 ms；`session_store_io` 一次 `conversation_context` 写入 3,666,667 bytes，耗时 4,308 ms。
- 06:30:01Z / 06:30:06Z 各出现 1 次 `checkpoint_blob_timeout`（`missing_blob_count=1`、`checkpoint_result=timeout`），随后 `checkpoint_blob_result=unmatched`、`checkpoint_blob_sync_skipped`；分别属于 daca / fb7f。会话继续运行，未观察到已完成结果丢失，但该降级可能影响快照/恢复，需后续定向核查。
- 这些是**真实长会话的延迟与降级证据**，不能据此宣称“无卡顿”；也不能据此归因线上 60s/502。

### 9.5 结论与缺口

- 已获得真实 DeepSeek 长会话与自动压缩的运行证据：2 个真实 `generalPurpose` 子会话、各 2 次自动压缩、4 次真实 DeepSeek 摘要调用全部完成、压缩后上下文从约 243k 降至约 23–27k 并继续数百次真实调用、0 模型错误、工具结果在采样时无重复/丢失（fb7f 1 个在途除外）。
- 仍未验收：压缩后的**语义目标/硬约束保真**（本节未读取业务正文，不能证明“没有把讨论当改口/没有恢复旧目标”）；真实用户最终任务是否成功；长会话下 BidiAppend 5–14 秒延迟与 checkpoint blob timeout 的影响；自动压缩后的 recovery/fork；多子代理并发；生产流量与线上 60s/502 根因。
- 因此整体仍为 `verified-partial`，不因“真实自动压缩发生且模型继续”而升级为 `accepted`。
