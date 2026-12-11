# 缺失 Blob 读取契约与候选影响核查（WS-A）

- 日期：2026-12-10；活动任务：`subagent-runtime-stability-20261209`（沿用）。
- 范围：只读取证与定向测试；不改产品代码、协议、5 秒 timer、配置、真实会话；未 commit/push；未重启 PID 1365；未读取真实提示词/正文/Blob 内容/凭据。
- 候选源码哈希（复算与工单一致）：
  - `internal/backend/forwarder/file_store.go` = `f90422ec0de06aa8c81908bc3530f7abb3c7310c19eeb83fccf5235da550eec5`
  - `internal/backend/forwarder/runtime_summary.go` = `ff3ff98ae2991df626aca66d346025ecab1c14c2ecb09d994a6c5b42970e831f`
- 结论摘要：
  1. 读侧来源顺序固定为请求预取 → 本机内容库；预取校验失败在构建 resolver 时整体失败，不会被本机内容掩盖；本机读取错误/哈希不符一律按“未命中”处理，最终统一表现为 `missing imported …`，错误不区分“缺失”与“损坏”。
  2. 写侧在每个待发送 checkpoint `SetBlob` 之前同步 `ContentBlobStore.Put`，失败只记安全诊断、不阻断对话；全部 Required ACK 后才发布 checkpoint，超时/拒绝/取消不发布不完整快照。服务端没有按 ID 向客户端拉取的 GetBlob/回填实现。
  3. `missing imported …` 在模型调用前返回；导入失败不更新调用者元数据、不写持久历史；已成功 Put 的不可变节点可能成为无索引孤儿，但不构成空历史或部分历史。
  4. 当前候选未直接修改 checkpoint Blob 留存或导入来源规则；元数据同步仍位于发布上游，不据此推断所有写入失败或时序下发布行为均不受影响。
  5. Design AC-3 路径 A 的“干净 Host、无本地 Blob”条件超出 PRD §19.3m 的产品合同；该路径 FAIL 属客户端快照自足性缺口，不证伪“同 Host 本机留存 + 回退”的切片闭环。Design 本身未修改。

## 1. 导入解析的来源顺序与失败边界

**固定顺序**：`importedBlobSources.resolve` 先查请求预取，命中即返回；未命中且本机 resolver 已挂载时才查本机（`internal/backend/forwarder/imported_blobs.go:55-68`）。预取与本机同 ID 内容不做比较，预取命中优先。

| 环节 | 行为 | 锚点 |
|---|---|---|
| 预取构建 | 空 `items` 返回 nil；`nil` 项或空 ID 项直接跳过；ID 长度 ≠ 32 或 SHA-256 与 Value 不符时**整体返回错误**；合法项复制保存 | `imported_blobs.go:20-39` |
| 本机 resolver 挂载 | 仅 `contentBlobStoreReady`（store 非 nil 且 root 非空）时挂载；否则 local 为 nil | `imported_blobs.go:482-484`、`token_usage.go:52-55` |
| 本机读取 | `ContentBlobStore.Get` 对文件内容再次计算 SHA-256；文件不存在、读失败或哈希不符均返回错误 | `content_blob_store.go:83-100` |
| 本机错误处理 | `contentBlobResolver.resolve` 把 `Get` 的任何错误折叠为 `false`，不向导入层传播底层原因 | `imported_blobs.go:79-92` |

**关键边界**：

- 预取校验失败发生在 `newImportedBlobStore`（`token_usage.go:48-51`），早于 resolver 构建，因此**不会**回退本机同 ID 内容。测试 `TestImportedConversationStateFailurePreservesEntireConversation/corrupt-hash` 与 `TestImportedConversationStateStructuredFailuresPreserveConversation/bad-blob-hash` 覆盖“预取校验失败 → 整体失败”（均 PASS）；“本机存在同 ID 正确内容仍不回退”只有代码顺序，无组合测试（见 §7）。
- 本机内容损坏与缺失在导入层不可区分：`Get` 哈希校验失败 → resolver false → 调用方报 `missing imported …`。这是有意的安全折叠（不把损坏字节送入模型），代价是诊断只能看到“缺失”。**现有测试只覆盖 ContentBlobStore.Put 的 ID 不符与 Get 正常路径，没有“本机存在但损坏 → 导入报 missing”的专门测试**（见 §7）。
- 预取项 ID 长度非法若未被 state 引用，也会使整个导入失败；nil/空 ID 项被跳过，state 中的空引用（root/turn/plan/todo）同样按空条目跳过，不报 `missing imported …`。

## 2. 写侧留存时机、门禁与 GetBlob 缺口

**生产链路**：`publishCheckpointWithTerminalAction`（`service.go:2728-2747`）→ `ProjectCheckpointProjection` → `queueCheckpointProjectionWithTerminal`（`checkpoint_blobs.go:91`）。投影 Blob 由图 `projectCheckpointTurnBlobs` 加入（`projector.go:1240-1295` 起：user message、conversation step、工具结果等），`state.Turns` 引用这些 ID；root prompt messages 在该默认投影中为内联编码（`projector.go:875-880`）。

| 事实 | 行为 | 锚点 |
|---|---|---|
| 留存对象 | 本次待发送、尚未 confirmed 且不在 pending 表中的 `projection.Blobs`；同流 confirmed/pending 去重 | `checkpoint_blobs.go:110-136` |
| 留存时机 | 每条 `broker.Publish(SetCheckpointBlobMessage)` **之前**同步执行 `persistCheckpointBlobLocally` → `ContentBlobStore.Put`，使用原 ID/原 bytes | `checkpoint_blobs.go:149-162`、`182-187` |
| 写失败 | 只记录 `checkpoint_blob_local_persist`（`blob_count=1`，无 key/正文/底层错误文本），**仍继续投递 SetBlob**，不阻断本轮对话 | `checkpoint_blobs.go:149-154`、`189-194` |
| 存储未初始化 | 直接返回 nil、跳过留存，保持旧调用路径可用 | `checkpoint_blobs.go:182-186` |
| ACK 门禁 | 遍历 `PendingCheckpoint.Required`，全部 confirmed 才发布 checkpoint | `checkpoint_blobs.go:196-211`、`255-287` |
| 超时 | 5 秒 timer 到期记 `checkpoint_blob_timeout`，`finishAfterCheckpointSyncFailure` 丢弃 pending checkpoint，但保留成功/失败终态 | `checkpoint_blobs.go:166-176`、`304-338` |
| 客户端拒绝 Required Blob | 记 `checkpoint_blob_result` rejected，跳过快照并继续终态 | `checkpoint_blobs.go:239-248` |

**本机 Put 与 ACK 无依赖**：Put 在 `Publish` 前完成，不等待客户端 ACK；客户端之后拒绝 ACK 也不会删除已留存内容（内容寻址、不可变）。即“本地留存”与“客户端可见快照”是两个独立事实。

**其他 ContentBlobStore 写入点**（不属于 checkpoint 发布，但影响后续 fork 的可回退性）：

- 导入成功前 `persistImportedTurnGraph` 把已解析的 turn/summary 节点写入本机（`token_usage.go:118-129`、`imported_blobs.go:291-304`）；Put 失败则导入失败。
- exec 桥结果 `persistExecContentBlobs`（`service.go:1202`、`1265-1278`）。

**GetBlob/回填路径**：协议中确有 `KvServerMessage.get_blob_args` / `KvClientMessage.get_blob_result`（`proto/agent_v1.proto:3258-3273`），但 Go 服务端 `internal/`、`cmd/` 没有任何读取/处理这些字段的实现（grep `GetBlobArgs|GetBlobResult|GetBlobForAgentKV` 仅命中 proto 与 `gen/` 生成的 client 代码）。因此现有服务端**不存在**“按 ID 向客户端拉取缺失 Blob 并回填”的路径；PRD §19.3m 也明确选择本机内容库而非新增客户端 `GetBlob` 协议（`docs/prd_cursor_byok_系统架构与核心业务数据流.md:2317`）。

## 3. `missing imported …` 的触发点与失败行为

| 错误类别（固定文本） | 触发位置 | 条件 |
|---|---|---|
| `missing imported turn blob` | `imported_blobs.go:133`、`token_usage.go:270` | turn 为 32 字节引用且所有来源都未命中 |
| `missing imported root message blobs` | `token_usage.go:231` | root 全为引用、全部未命中，且没有 turns 可回退 |
| `incomplete imported root message blobs` | `imported_blobs.go:519` | root 引用部分命中、部分缺失 |
| `mixed inline and referenced root messages` | `imported_blobs.go:504` | root 同时含内联 JSON 与 32 字节引用 |
| `missing imported user message blob` / `conversation step blob` | `imported_blobs.go:196`、`802`、`820` | 具名子节点（user message / step）引用未命中 |
| `missing imported summary blob` / `summary archive blob` | `imported_blobs.go:375` | 摘要/归档父引用未命中 |
| `missing imported archive core message blob` | `imported_blobs.go:426` | 归档内 CoreMessage 引用未命中 |
| `missing imported plan blob` / `todo blob` | `imported_blobs.go:734`、`756` | plan/todo 为 32 字节引用且未命中（即使 protobuf 能把该 32 字节解析成空对象也拒绝，`imported_history_test.go:1166-1169`） |

**失败行为**：

- 导入在 `bootstrapRuntimeConversation` 中、`handleRunIntent` 拉起 provider 之前执行；错误直接返回（`runtime_summary.go:51-57`、`service.go:832-835`）。真实 HTTP 入口测试 `assertImportedHistoryFailureThroughBidiAppend` 断言：请求返回内部错误、provider 未被启动、持久会话 JSON 逐字节不变（`imported_history_test.go:407-479`）。
- `importConversationState` 只在全部解析/校验成功后更新 `TokenDetailsUsedTokens`、`ImportedTurnIDs`、`NextTurnSeq`（`token_usage.go:130-136`）；失败不修改调用者结构（`TestImportedConversationStateFailurePreservesEntireConversation`）。
- 导入成功前先 `persistImportedTurnGraph`（`token_usage.go:118-129`）。若多个节点中途 Put 失败，**已成功的不可变 Blob 可能留在本机**，但元数据不更新、历史文件不写入；该内容无索引、不被引用，不构成空历史或部分历史。
- 导入触发条件为“本地会话无 Entries 且请求带 ConversationState”（`runtime_summary.go:51-57`）；本地已有 Entries 时不会用 fork 状态覆盖，因而不存在“导入写空已有历史”的路径。

## 4. 组合真值表

| # | 请求预取 | 本机内容库 | 结果 | 证据 |
|---|---|---|---|---|
| 1 | 有效且覆盖引用 | 任意（不参与） | 使用预取；不比较本机同 ID | 代码 `imported_blobs.go:60-63`；`TestImportedConversationStateRestoresBlobOnlyForkAndCheckpointPrefix` PASS |
| 2 | 无或未命中 | 有效且通过 SHA | 使用本机 | `TestImportedConversationStateResolvesBlobsFromLocalContentStore`、`...ThroughBidiAppend` PASS |
| 3 | 无或未命中 | 缺失 | `missing imported …` | `TestImportedConversationStateRejectsUnresolvedBlobTurn`、`...RejectsMissingTurnChildWithCompleteRoot`、`...MissingChildStopsBidiAppendWithoutWrites` PASS |
| 4 | 无或未命中 | 存在但读失败/哈希不符 | 按未命中处理 → `missing imported …`（不暴露损坏原因） | 代码 `content_blob_store.go:83-100` + `imported_blobs.go:79-92`；**无专门测试** |
| 5 | 存在但 ID 长度/SHA 校验失败 | 即使本机有同 ID 正确内容 | 整体导入失败（`prefetched blob … failed SHA-256 validation` / `id length`），不回退本机 | 代码 `imported_blobs.go:29-35`、`token_usage.go:48-51`；`...StructuredFailuresPreserveConversation/bad-blob-hash`、`...FailurePreservesEntireConversation/corrupt-hash` PASS |
| 6 | 含 nil/空 ID 项 | 任意 | 该项跳过；state 中的空引用（root/turn/plan/todo）同样跳过，不报 missing | 代码 `imported_blobs.go:26-28`、`126-130`、`366-379`；无专门测试 |
| 7 | root 引用部分缺失 | 任意 | `incomplete imported root message blobs` | `...FailurePreservesEntireConversation/partial-root` PASS |
| 8 | root 引用全缺，但有 turns | 任意 | 回退 turns 解码（不报 missing root） | `TestImportedConversationStateFallsBackFromBlobRootPromptsToTurns` PASS |
| 9 | root 全缺且无 turns | 任意 | `missing imported root message blobs` | `TestImportedConversationStateRejectsBlobRootPromptWithoutTurnFallback`（既有测试，本次未单跑） |
| 10 | 内联 root 与 32 字节引用混合 | 任意 | `mixed inline and referenced root messages` | `...FailurePreservesEntireConversation/mixed-root` PASS |
| 11 | 无 | 存储未初始化（root 空） | local 不挂载；全部引用缺失 → `missing imported …` | 代码 `imported_blobs.go:482-484`、`token_usage.go:52-55`；`TestImportedConversationStateStorageFailurePreservesMetadata` PASS（Put 阶段失败分类） |
| 12 | 无 | 有效（同 Host 正常 fork） | 成功导入父 turn/消息并进入模型请求 | 真机记录 `docs/process.md:85-89`；`...ThroughBidiAppend` PASS |
| 13 | 无 | 干净 Host 无本地 Blob | 无法恢复 → `missing imported turn blob` | `evidence/real-cursor-recovery.md:47-55`（真实客户端 `prefetched_blobs=0`） |

这里“缺图”指内容引用图不完整（缺 turn 或子节点等），不是特指缺少图片附件。缺子节点有 HTTP 失败保全证据；尚无桌面 GUI 的受控失败样本（§7）。

## 5. 当前候选对 Blob 留存/导入来源的影响

**结论：未直接改动 Blob 留存与导入规则；不是对所有运行时发布行为无影响的保证。**

- 哈希复核：两文件当前 SHA-256 与工单给定值逐字相同（见文首）。
- `git diff` 两文件 diff 全文检索 `blob`（不区分大小写）无命中；检索 `LoadConversation|ImportedTurnIDs` 无命中，说明未改读取/导入路径。
- `file_store.go` 的 hunk 只落在：错误哨兵、锁等待观测包装、新增 `syncConversationMetadata`/初始化、`ReplaceEntries`/`mutateConversation` 的锁调用替换、state/context/transcript 写观测、`writeJSONFileAtomicCount`；不触碰 `.blobs`、`ContentBlobStore`、checkpoint 投影或导入解析。
- `runtime_summary.go` 唯一 hunk 在 `syncConversationRecord`：保留 mode 校验与逐字段赋值，改为调用 `syncConversationMetadata`；`bootstrapRuntimeConversation`（导入触发点）未改。
- 调用关系：`syncConversationRecord` 只在 `updateConversationMetaAndCheckpoint`（`checkpoint_memory.go:129-148`）与摘要快照路径调用，位于 bootstrap 之后，只同步元数据；与 `queueCheckpointProjectionWithTerminal` 的 Blob Put、`importConversationState` 的 resolver 构建无交集。D2 快路径不写 context/transcript，也不改动 `projection.Blobs`。

## 6. Design AC-3 路径 A 判定

- **产品合同**：PRD §19.3m 读侧合同为“请求预取 → 本机内容存储”，本机读取校验 SHA-256，全部缺失时明确失败（`docs/prd_cursor_byok_系统架构与核心业务数据流.md:2315`）。存量恢复限制明确“不承诺刷新后所有旧 fork 自动恢复；父会话已压缩/引用图无法重建时仍失败”（同文件 `2316`）。取舍明确“跨机器恢复、GetBlob 接线……不属于本切片”（同文件 `2317`）。验证合同只承诺“新父会话与旧父刷新后的 fork 均已在本机真实 Cursor 通过”（同文件 `2318`）。
- **Design 验收条件**：AC-3 路径 A 要求“隔离 Cursor 收到本轮 checkpoint 后……再导向干净的隔离 Host，用不同的 fork 会话 ID，确保没有源会话本地 Entries、没有可替代的本地 Blob 正文”（`docs/features/subagent-runtime-stability/design.md:54`）。该条件同时要求客户端随请求携带足够快照内容，属于对**客户端快照自足性**的研究验收，不是 §19.3m 承诺的产品能力。
- **判定**：产品合同**未承诺**“无源 Host/无本地 Blob 也能仅凭客户端请求恢复”。路径 A 的干净 Host 条件超出 §19.3m 产品合同；其 FAIL 的直接原因是真实客户端恢复请求 `prefetched_blobs=0`、只携带 turn 结构与可见最终文本（`evidence/real-cursor-recovery.md:47-55`），Design `design.md:54` 末句已预置“客户端不随请求携带足够内容 → 记录客户端验收缺口”的分支。因此路径 A FAIL 不证伪“同 Host 本机留存 + 读侧回退”的切片闭环；同 Host 正例见 `docs/process.md:85-89` 与本次 `...ThroughBidiAppend` PASS。Design 本身未修改。

## 7. 仍缺的证据

- **GUI 实际请求字段**：真实 `cursor-agent` 2026.11.13-eacade1 单版本单样本；GUI fork 是否发送 `pre_fetched_blobs`、是否携带 `transcript_parent_conversation_id` 未验证，不能由 CLI `--resume` 外推（`evidence/real-cursor-recovery.md:91-95`）。
- **缺图显式失败**：§19.3m 的桌面 GUI 验收未覆盖引用图不完整；既有 BidiAppend 测试和本轮之前 CLI 干净 Host 的失败不能替代该桌面入口。
- **压缩父会话/旧引用图**：存量父会话压缩后投影变化时，刷新不保证补齐原图（PRD §19.3m `2316`；`docs/process.md:90` data gap）。
- **跨机器/干净 Host 恢复**：不属于本切片合同（PRD §19.3m `2317`），无产品承诺。
- **本机存在但损坏 → 导入报 missing**：只有静态代码路径，无专门测试（test gap）。
- **预取优先于本机同 ID、预取损坏不被本机掩盖**：只有代码顺序锚点，无“两边都有内容”的组合测试（test gap）。
- **预取 nil/空 ID 项**：只有代码路径，无专门测试（test gap）。
- 本次只跑定向测试，未跑 forwarder 全包、未跑真实客户端、未构建安装。

## 8. 验证命令与结果

环境：隔离 `HOME`（`mktemp -d /tmp/ws-a-blob-home.XXXXXX`），显式复用本机 `GOPATH=/Users/yaogj/go`、`GOMODCACHE=/Users/yaogj/go/pkg/mod`、`GOCACHE=/Users/yaogj/Library/Caches/go-build`；`GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOFLAGS=-mod=readonly`；`-count=1`。机器负载 1.66（1 分钟）。

1）读/写契约主定向集：

```text
go test ./internal/backend/forwarder/ -run '^(TestCheckpointPublishPersistsProjectionBlobsLocally|TestCheckpointPublishSurvivesLocalBlobPersistFailure|TestImportedConversationStateResolvesBlobsFromLocalContentStore|TestImportedConversationStateResolvesLocalBlobsThroughBidiAppend|TestImportedConversationStateFailurePreservesEntireConversation|TestImportedConversationStateStructuredFailuresPreserveConversation|TestImportedConversationStateRestoresBlobOnlyForkAndCheckpointPrefix|TestImportedConversationStateFallsBackFromBlobRootPromptsToTurns|TestImportedConversationStateRejectsUnresolvedBlobTurn|TestImportedConversationStateRejectsMissingTurnChildWithCompleteRoot|TestImportedTurnGraphMissingChildStopsBidiAppendWithoutWrites|TestContentBlobStorePutGetIsIdempotent|TestContentBlobStoreRejectsMismatchedID|TestImportedConversationStatePersistsReferencedTurnGraph|TestImportedConversationStateStorageFailurePreservesMetadata)$' -count=1 -v
```

- 退出码 0；15 个顶层测试 + 17 个子用例（`FailurePreservesEntireConversation` 6、`StructuredFailuresPreserveConversation` 11）全部 PASS；`ok cursor/internal/backend/forwarder 0.860s`。

2）checkpoint ACK 门禁与超时补充集：

```text
go test ./internal/backend/forwarder/ -run '^(TestCheckpointBlobSyncWaitsForAcknowledgementsBeforePublishingNonTerminalCheckpoint|TestCheckpointBlobTimeoutDoesNotFailSuccessfulTurn|TestCheckpointBlobSyncPublishesCheckpointBeforeSuccessfulTerminal)$' -count=1 -v
```

- 退出码 0；3 个测试全部 PASS；`ok cursor/internal/backend/forwarder 0.493s`。

## 9. 改动文件

- 仅新增本文件 `docs/features/subagent-runtime-stability/evidence/blob-read-contract.md`。
- 未修改产品代码、测试、设计、计划、过程记录或任务文件；未 commit/push。
