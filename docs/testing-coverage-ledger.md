# 自动化覆盖清单（核查记录）

本清单配合 [按改动选择自动化回归测试](testing.md) 使用：对 [过程记录](process.md) 的 R01–R18、长会话与 Tab/隐私路线图、[缺口台账](../task/todo.md) 逐项核对“有没有对应断言”，并给出选测理由和扩测条件。它记录的是**测试代码的存在与本轮定向运行结果**，不是真机或真实服务商的验收结论。

## 阅读约定

- **状态**：`已有断言` 仓库里有独立预期的离线用例；`部分覆盖` 只覆盖其中一部分行为；`缺失` 没找到对应断言；`待决策` 产品策略尚未定，不写成预期；`超出本次范围` 需要真机、真实账号/模型或授权。
- “历史通过”（process.md 中当时的退出码）不计作本次通过。只有“本轮实测”列写了命令和耗时的才是 2026-12-16 本次运行结果。
- 计划新增的测试文件已随 HEAD `758bf1d` 提交，无需再依赖未提交工作区；`node --test scripts/test-scenarios.test.mjs` 为选测器自身的独立验证。
- 耗时均为 macOS arm64、依赖与缓存已准备、单次墙钟时间，仅作量级参考，不是跨机器保证。链接警告 `ld: ... built for newer 'macOS'` 与测试结果无关。
- 所有新增用例只用本机模拟接收方、合成数据和 `t.TempDir()`，不读个人配置，不含真实凭据；“请求前缀”用例验证的是出站请求的结构，**不是真实缓存命中率**。

## 1. 逐项覆盖（R01–R18）

| 编号 | 用户行为 | 适用改动（选测理由） | 正常 / 失败场景与测试入口 | 状态 | 扩测条件 | 本轮实测 |
| --- | --- | --- | --- | --- | --- | --- |
| R01 | 升级后旧数据迁移，不丢未知文件 | 改 `internal/appdata`、配置路径、迁移 | `internal/appdata`（26 个测试）：冲突保留、链接、并发目标、失败重试 | 已有断言；Windows 仅交叉编译 | 改平台专属替换行为：在对应平台跑同一合同测试 | 随组：`appdata requestlog bridge`，约 11 s（三包合计） |
| R02 | 同一首包重投、取消后重送不串轮 | 改 `forwarder` BidiAppend/序号 | `BidiAppend|BidiRun|AppendSequence|SequenceDuplicate|Rewind` 共 46 个 | 已有断言 | 改 actor/并发：对相关用例 `-race -count` | 本轮未单独跑；整包 `forwarder` 通过（见 §4） |
| R03 | 长度截断、原生 `incomplete` 不被报成成功/失败 | 改网关、模型适配器终态/用量 | `internal/gateway`（55）、`internal/backend/agent/model` | 已有断言 | 改重发/fallback：加 forwarder 续写与诊断用例 | `gateway` 8.9 s、`agent/model` 6.5 s |
| R04 | 续写请求的历史前缀稳定、尾部指令唯一 | 改历史回放/续写/压缩 | `Continuation|PromptReplay|PromptContext|Prefix` 共 67 个；新增 §3 的出站前缀用例 | 已有断言；真实缓存命中率不证明 | 改请求投影：加 `agent/prompt`、`agent/model` | 整包通过 |
| R05 | 保存设置不被旧快照覆盖 | 改 `appState.js` 保存 | `test-config-save-race.mjs`、`test-config-projection.mjs` | 已有断言 | 改持久化字段：加 `internal/client`、`backend/server/config` | `npm --prefix frontend test` 17 项 5.4 s |
| R06 | 日志尾部追加不漏 | 改 `internal/requestlog` | 包内 32 个测试：跨块、跨日、坏行、并发追加 | 已有断言 | 改索引/分页/汇总：前后端一起跑；并发加 `-race` | `requestlog` 6.1 s |
| R07 | 先发后到的报表不覆盖新结果 | 改首页统计状态 | `test-home-metrics-race.mjs`、`test-request-list.mjs` | 已有断言 | 改时间区间/图表：加 `homeMetrics.test.js` | 同前端套件 |
| R08 | 四语文案无空值、占位符一致 | 改 i18n 目录 | `test-i18n-catalog.mjs`、`test-i18n-reactivity.mjs` | 已有断言；母语复核超出范围 | 改扫描/构建：加 `npm run build` | 同前端套件 |
| R09 | 请求列表默认索引与空列表分页 | 改 `internal/bridge` 列表 | `TestListRequest*`（5） | 已有断言 | 改公共分页字段：加前端列表测试 | `bridge` 0.4 s |
| R10 | 窗口默认/最小尺寸与窄窗口布局 | 改布局/窗口常量 | `test-ui-density.mjs` | 已有断言；真实桌面窗口超出范围 | 改色值不跑 Go | 同前端套件 |
| R11 | 保存 A 不丢 B | 改模型卡保存 | `test-model-single-save.mjs` | 已有断言 | 改模型 ID/默认模型：加 Go 配置包 | 同前端套件 |
| R12 | 异步预读时输入不被旧快照覆盖 | 改模型编辑组件 | `test-model-editor-component.mjs`（内存 Vue 组件） | 已有断言；真实桌面界面未用 | 同 R11 | 同前端套件 |
| R13 | 半截参数/图片项的终态正确 | 改 Responses 适配器 | `go test ./internal/gateway -run 'TestGatewayResponsesRealOpenAIAdapter'` | 已有断言 | 同 R03 | 同 R03 |
| R14 | 取消后续写只带正确历史 | 改取消与续写 | `TestStreamContinuationCancelReusesFlushRulesAndNextCompile`、`TestCancelWithoutContinuationStillPersistsFullOutputAndSignature` | 已有断言 | 改落盘/切换：加会话隔离与恢复组 | 整包通过 |
| R15 | 24 小时查询含昨日分片、时区边界 | 改日志时间过滤 | `internal/requestlog` 时区/夏令时用例 | 已有断言 | 同 R06 | 同 R06 |
| R16 | 统一入口发现全部前端测试 | 改前端测试入口 | `frontend/scripts/run-tests.mjs`：11 脚本 + 6 个 `node:test` | 已有断言 | 改依赖/构建：加 `npm run build` | 5.4 s |
| R17 | 流换轮、取消、回执、子任务、SwitchMode 不串 | 改 forwarder actor/broker/落盘/协议身份 | `TestR17*` 共 81 个，分布在 `r17_review_*_test.go`、`bidi_append_interleave_test.go`、`cancel_batch_test.go`、`compaction_generation_test.go`、`receipt_identity_test.go`、`stream_source_test.go` 等 | 已有断言 | 改并发/落盘：相关用例 `-race -count`；改消息身份：加 `agent/bridge/...`、`agent/core` 与整个 forwarder 包 | 整包 `./internal/backend/forwarder` 通过，155.8 s |
| R18 | 空流/429 下的 fallback 重发行为 | 改 fallback/托管工具 | `agent/model` `^TestR18`（3 个），**仅刻画现状，不是修复验收** | 部分覆盖（策略未改，GAP-18） | 需用户授权改 fallback 判定 | 通过，含在 `agent/model` 6.5 s |

## 2. 路线图与缺口台账（task/todo.md GAP-01..19）

| GAP | 本次处理 | 现状 |
| --- | --- | --- |
| GAP-04 `RunSSE.Send` 失败未注入 | 已补 `runsse_send_failure_test.go` | 已有断言：响应写端失败时 `RunSSE` 返回错误并释放该订阅，不终止流、不进入 checkpoint 同步失败分支，其它会话不受影响；与发布失败（`checkpoint_timing_fixture_test.go` 的发布失败对照）是不同分支 |
| GAP-08 Blob 损坏、预取优先级、空预取 | 已补 `imported_blob_sources_test.go` | 已有断言：本机损坏→按缺失折叠且有本机兜底时会话保留；预取优先于本机；nil/空 ID 预取项被安全跳过；错误长度 ID 被拒；必需引用缺失经 `BidiAppend` 不启动模型、不写盘 |
| GAP-09 缺引用图的 GUI 表现 | 离线部分同 GAP-08 | 离线模型启动边界已断言；桌面 GUI 表现 **超出本次范围** |
| GAP-10 写失败注入仅 darwin | 已补 `metadata_sync_portable_failure_test.go` | 已有断言（可移植：通过存储注入点在不破坏文件的前提下模拟读/写失败，不依赖 `chflags`/ACL）：失败后 state/context 字节不变且旧状态可读、流镜像不变，临时文件无残留，修复后重试可提交。仍未覆盖断电和 `context.json`/`state.json` 跨文件原子性 |
| GAP-14 等价证据不含请求序列化 | 已补 `request_prefix_http_test.go` | 已有断言：本机 HTTP 接收方捕获连续两轮出站请求，第二轮前缀字节稳定、工具定义稳定、动态提示只在最新一轮的末尾；对 `tool_catalog` 变异（第 3 次变异）能使其失败。**不**证明真实缓存命中；工具只测了 Edit 类夹具 |
| GAP-01/02/03/05/06/07/11/13 | 未处理 | 需要真机、真实流量、授权或发布，**超出本次范围** |
| GAP-12/15 | 未处理 | 产品决定/范围说明，不写成自动化失败 |
| GAP-16/17/19 | 未处理 | 仍为 `verified-partial`；真实样本和 Codex/畸形 item 用例未补 |
| GAP-18 | 未处理 | **待决策**：fallback 判定需用户授权修改，R18 只刻画现状 |

### 新发现（未改生产代码）

- **F-1**：导入时若本机某 Blob 已损坏、同 ID 的内容又由预取提供，读取阶段能取到预取内容，但落盘阶段重新校验本机副本时失败，请求整体失败（fail-closed）。这与“预取优先”的读取契约不一致，是否算缺陷需产品决定。现已在 `TestImportedCorruptPrefetchIsNotMaskedByValidLocalCopy` 的 `local-corrupt-same-id-fails-closed-at-persist` 子用例中**按现状刻画**，没有改动生产代码；若将来修正，这个子用例应随修复一起更新。

### 通道切换：导入诊断、取消来源与并发不变量（2026-12-20）

方案见 [features/通道切顺/切换通道方案改进2.md](features/通道切顺/切换通道方案改进2.md)。

| 行为 | 测试 | 状态 |
| --- | --- | --- |
| 导入事件携带 `turn_index`、`stream_generation`、`planned_channel_id`；`planned_channel_id` 取自 resolver 当前计划选中的渠道 ID（只代表计划，实际渠道见 provider 终态事件的 `actual_channel_id`），不含 URL/密钥 | `import_diagnostics_test.go`：`TestImportBlobResolvedEventsReportSourceAndDeduplicate`、`TestImportFailureEventCarriesTurnIndexAndGeneration` | 已有断言 |
| `conversation_import_blob_resolved`：每个唯一 Blob 恰好一条，覆盖 `prefetched`/`local`/`inline`，重复引用汇总进 `reference_count`；**没有静默上限**（100 个附件即 100 条事件，`emitted_attachment_event_count` 与 `resolved_attachment_count` 恒等）；事件不含内容、密钥或 URL | `TestImportBlobResolvedEventsReportSourceAndDeduplicate`、`TestImportBlobResolvedEventsAreNotCapped`、`TestImportedBlobSourcesReportOrigin` | 已有断言 |
| 诊断关闭时不累积附件报告、不发事件 | `TestImportDiagnosticsOffDoesNotAccumulateOrEmit` | 已有断言 |
| `CancelOrigin` 只由可信服务端入口设置；原生 `CancelAction.reason` 是自由文本，空值和任意文案均不作为来源证据（`unknown_cancel`）；`import_failed` 为 `not_applicable` | `TestClientCancelActionWithoutEvidenceIsAlwaysUnknown`、`TestCancelDiagnosticPrefersTypedOriginOverReasonText`、`TestImportFailureTerminalIsNotACancelSource` | 定向实测通过 |
| native root 图片仍被严格拒绝；失败带脱敏的 `part_type`/`part_fields`（固定词表） | `TestNativeRootRejectionReportsSanitizedPartDiagnostics`（解析器未放宽，`TestImportedConversationStateNativeToolFailuresPreserveConversation` 不变） | 已有断言；放宽解析器需真实 payload，**待取样** |
| A→B→C 同 request_id 连续换代（非真实换渠道）：旧 provider 迟到的文本/完成事件不改变当前代次；最终只有最新一轮输出与终态 | `request_generation_isolation_test.go`：`TestSameRequestGenerationRapidSwitchOnlyLatestGenerationSurvives` | 已有断言 |
| 旧代次取消晚于新代次启动：被忽略并留下 `request_cancel_ignored(generation_mismatch)`，新流保持 active | `TestSameRequestGenerationStaleCancelAfterNewGenerationIsIgnoredWithDiagnostic` | 已有断言 |
| 用户停止后立即同 `request_id` 重试：旧代次只有一个 canceled 终态，迟到 completed（重试前/后）不覆盖，新代次正常完成 | `TestSameRequestGenerationUserStopThenImmediateRetry`（2 个子用例） | 已有断言 |
| 上游 completed 与 cancel 同时到达：单一终态，provider/model_call 终态事件各一次；completed 先到则取消命中 `already_terminal` | `TestSameRequestGenerationCancelAndProviderCompletedRaceYieldsSingleTerminal`、`TestSameRequestGenerationCancelAfterCompletedIsIgnored` | 已有断言 |
| provider 层在每次真正向某个渠道发起调用前触发 `OnChannelResolved`：单渠道 1 次、fallback 每个尝试渠道 1 次（含 `attempt_index`/`fallback_from`）；全部失败保留最后尝试渠道；已有输出后不切换；托管凭据重试不重复上报；回调 panic 不影响请求；回调不含密钥/URL | `internal/backend/agent/model/channel_resolution_test.go`：`TestChannelResolution*` | 已有断言 |
| forwarder 只接受当前 provider pass、当前 generation 的渠道回调；旧 pass/旧代迟到回调、已退役流一律丢弃；新 pass/新代从零开始，不继承旧渠道 | `channel_facts_test.go`：`TestRecordResolvedChannelRequiresCurrentTokenGenerationAndAttachment`、`TestProviderTerminalChannelFactsDoNotLeakIntoNextTurn`、`TestLateChannelCallbackFromOldGenerationDoesNotOverwriteNewGeneration` | 已有断言 |
| `provider_stream_finished`/`model_call_final` 输出 `actual_channel_id/name`、`actual_provider(_model)`、`channel_attempt_index`、`fallback_used`、`fallback_from_channel_id`；fallback 成功显示最终渠道，失败终态保留最后尝试渠道，未上报时为 `not_recorded`（不回落到计划渠道）；网关透传回调 | `TestProviderTerminalFieldsReportActualChannelNotPlanned`、`TestProviderTerminalEventsReportFallbackSuccessChannel`、`TestProviderTerminalEventsKeepLastAttemptedChannelOnFailure`、`TestProviderGatewayForwardsOnChannelResolved` | 已有断言 |
| 导入事件只含 `planned_channel_id`，不出现裸 `channel_id` 或 `actual_*`，计划与实际不混用 | `TestImportBlobResolvedEventsReportSourceAndDeduplicate` | 已有断言 |

| 取消来源是 per-generation 的 `CancellationState`：取消 intent **入队时**（actor 仍忙时）同步提交，先到先得，换代清空，旧代/会话不匹配/终态的取消不提交；`ReasonCode` 为固定枚举 | `cancellation_test.go`：`TestCancellationCommitIsFirstWinsAndGenerationScoped`、`TestCancelReasonCodeIsFixedEnum`、`TestCancelIntentCommitsSourceAtEnqueueWhileActorIsBusy`、`TestCommittedCancelSourceWinsOverLaterCancelIntent`、`TestOrphanCancelCommitsClientDisconnectSource`、`TestStaleGenerationCancelDoesNotTouchNewGenerationCancellationState` | 已有断言 |
| provider 终态 `cancel_source`：已提交来源（仅当错误表现为取消）→ typed 超时（connect/first_event/call/idle，`errors.As`）→ `DeadlineExceeded` 为 `provider_timeout`；无来源的 `context.Canceled` 为 `context_canceled`（不再记用户取消）；普通 provider 失败为 `not_applicable`；`Attribution` 取值不变 | `TestProviderTerminalCancelSourceUsesCommittedSourceAndTypedTimeouts`、`TestProviderTerminalEventsReportCancelSource`（7 个子用例） | 已有断言 |
| `channel_switch` 只由服务端抢占路径判定：旧流已上报实际渠道，且新请求的计划渠道已知、与之不同；旧实际渠道缺失、相同或新计划未知均为 `request_superseded` | `TestSupersedeCancelSourceNeverFabricatesChannelSwitch` | 定向实测通过 |
| 取消时固定同代实际渠道：回退取最后一个已上报渠道，未解析留空；迟到回调不能让请求终态、provider 结束和模型调用终态的实际渠道不一致 | `TestCancelTerminalCapturesFallbackChannelAndRejectsLateCallback`、`TestLateFallbackBetweenProviderTerminalAndCancelDoesNotSplitChannelFacts`、`TestCancelTerminalWithoutResolvedChannelLeavesActualChannelEmpty`、`TestNewGenerationCancelTerminalDoesNotInheritOldResolvedChannel` | 定向实测通过 |
| 真实换渠道并发：同会话新请求取消旧请求；迟到的完成、文本和关闭事件不污染新请求；快速连续切换时，模拟上游请求、运行时和终态诊断记录的实际渠道一致 | `TestRealChannelSwitchCancelsOldRequestAndIsolatesLateEvents`、`TestRapidRealChannelSwitchesRecordActualChannelsAndIsolateLateEvents` | 定向实测通过 |
| 取消与 provider completed 竞争只出一个终态：取消先到则迟到 completed 不落盘；completed 先到则迟到取消不产生取消终态也不提交取消状态 | `TestCancelWinsRaceAgainstLateProviderCompletedOnlyOneTerminal`、`TestLateCancelAfterProviderCompletedProducesNoCancelTerminal` | 已有断言 |
| 历史导入检查点（读取预取 blob 后、root messages 后、model entries 后、每个 turn 前、每个 blob 写入前、返回前、持久化提交前）：取消命中即中止，终态为 `canceled`（不是 `import_failed`），发一次 `conversation_import_failed(error_category=canceled, cancel_source=…)`、不发 `conversation_import_completed`、不写 entries、不调用 provider；排队的取消命令不再被当作有效取消 | `import_cancel_test.go`：`TestImportCancelAtEachCheckpointCommitsCanceledTerminalWithoutHistory`（9 个子用例）、`TestImportCancelReportsCommittedSourceNotReasonText` | 已有断言 |
| 孤儿 blob 约定：中止时已写入的内容寻址 blob 保留（不关联会话，之后重试直接复用），会话无任何条目；中止不修改调用者的会话元数据 | 上述 9 个子用例断言孤儿 blob 数（0/0/0/0/0/1/2/3/3）；`TestImportCancelThenRetryOnNewGenerationSucceedsAndReusesOrphans`、`TestImportCheckpointAbortLeavesConversationMetadataUntouched` | 已有断言 |
| 导入期间换代：旧导入静默退出（`conversation_import_failed(superseded)`），不提交终态、不动新一代；导入成功后到达的取消走普通取消路径（有 control 条目）；没有导入的普通运行不受“持久化前复核取消”影响；检查点不改变未取消时的导入结果 | `TestImportSupersededByNewGenerationExitsSilently`、`TestCancelAfterImportCompletedUsesNormalCancelPath`、`TestRunWithoutImportIsNotAffectedByPrePersistCancellation`、`TestImportCheckpointWithoutCancellationDoesNotChangeResult` | 已有断言 |

- **已知限制**：原生协议既没有可信的用户停止来源字段，也没有显式的目标渠道字段。原生取消仍照常生效，但来源保留 `unknown_cancel`；服务端无法确认渠道切换时记录 `request_superseded`。导入期间（`Phase=idle`、无 provider）的请求不被 `streamHasInFlightWork` 视为在途工作，所以同会话新 run 不会取消正在导入的旧请求；客户端的显式取消与断连取消在导入期间会生效。导入内存阶段已完成但持久化前被取消时，`conversation_import_completed` 已发出（导入阶段本身确实完成），取消只体现在终态事件上。
- **预先存在的问题（已修复，与本改动无关）**：`TestRecordTurnUsageSnapshotWritesRequestIndexRow`、`TestRecordTurnUsageSnapshotRecordsProviderErrorStatus` 的夹具曾把时间写死为 2026-11-17，超出请求索引 30 天保留期后整包失败；已改为相对当前时间的夹具（独立提交），详见 [基线失败清单](features/通道切顺/基线失败清单.md)。
- **本次实测（macOS arm64）**：`go test ./internal/backend/... -count=1 -timeout=8m` 全部通过（其中 forwarder 165.785 秒）；[测试指南](testing.md#通道切换改动的合并前检查)列出的 forwarder 定向 `-race` 通过（26.932 秒）；Host 单核调度压力测试 1000 次通过（16.883 秒）；`node --test scripts/test-scenarios.test.mjs` 15 项通过。仍未在已安装客户端或外部模型服务上验收。
- 历史实测：`go test -race -count=20 -run TestSameRequestGeneration ./internal/backend/forwarder` 通过；相关导入/取消/R17 用例 `-race -count=3` 通过。

## 3. 隐私与路由合同

| 合同 | 测试 | 状态 |
| --- | --- | --- |
| 审计输出只含元数据；接收方收到的请求字节与发送方完全一致 | `internal/backend/server/upstream/audit_privacy_contract_test.go`：`TestHandleDirectAuditOutputIsMetadataOnlyAndReceiverGetsExactBytes`（含字段白名单与正文、提示、路径、UUID、金丝雀的反向断言） | 已有断言；变异（把请求体写入 `ErrorMessage`）使 3 个用例失败，已还原 |
| 范围外请求不写审计；解码失败只写 `decode_error` 不转储正文；审计关闭时照常转发且不写任何文件 | 同文件另 3 个用例 | 已有断言 |
| Tab 中继只送到路由表选定目标；路由表外 404 且任何接收方都收不到；上游用中继配置的凭据而非客户端自带的；`Proxy-Authorization` 与内部追踪头不外发；中继日志不含正文、查询值、凭据；日志文件 `0600`、目录 `0700` | `cursor-tab-server/main_privacy_test.go`：`TestRelayForwardsOnlyToSelectedTargetWithConfiguredCredentialAndKeepsLogMetadataOnly`、`TestFormatBearerAuthorizationDoesNotDoublePrefixConfiguredToken` | 已有断言；变异（保留客户端 `Authorization`）使其失败，已还原 |
| Cookie 等其余客户端头、查询字符串是否应转发或脱敏 | 不断言 | **待决策**：中继目前原样转发查询字符串；其余头的外发策略未定。这些用例不会因补测试而改变产品路由 |
| 真实 Cursor 客户端经隐私路径的端到端外发 | 无 | **超出本次范围**（需要真机/隔离环境授权） |

## 4. 本轮实测（2026-12-16，macOS arm64，`-count=1`）

| 命令 | 结果 | 耗时 |
| --- | --- | --- |
| `go test ./internal/backend/forwarder`（整包） | 通过 | 155.8 s（`real`，2:40 含编译） |
| `go test -race -count=10 -run 'TestRunSSESendFailure\|Imported\|MetadataSyncPortable\|TestTwoTurnOutbound' ./internal/backend/forwarder` | 通过 | 约 43 s（测试）/ 50 s（含编译） |
| `go test -race ./internal/backend/server/upstream` | 通过 | 约 3.3 s |
| `go test ./internal/backend/server/upstream -run TestHandleDirect -v` | 5 个用例全部通过 | 0.6 s |
| `(cd cursor-tab-server && go test ./...)` | 3 个用例通过 | 0.4 s |
| `go test ./internal/appdata ./internal/requestlog ./internal/bridge ./internal/gateway ./internal/backend/agent/model ./internal/audit ./internal/mitm` | 通过 | 约 11 s（requestlog 6.1、gateway 8.9、model 6.5、audit 1.3、mitm 1.5） |
| `npm --prefix frontend test` | 17 项通过（11 脚本 + 6 个 `node:test`） | 约 5.4 s |
| `go vet ./internal/backend/forwarder ./internal/backend/server/upstream`；`(cd cursor-tab-server && go vet ./...)`；`gofmt -l` | 无输出 | — |

## 5. 仍然没有的东西

- 真实 GUI、安装包、真实账号与模型、真实 Windows、跨机器恢复。
- 真实缓存命中率、真实流量下的迟到/重复结果。
- 选测入口与代表性场景实跑见 [testing.md](testing.md)；其独立验证为 `node --test scripts/test-scenarios.test.mjs`。
