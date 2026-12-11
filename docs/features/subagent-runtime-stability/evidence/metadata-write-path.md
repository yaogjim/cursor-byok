# 元数据写路径 Gate 0 与 AC-1 RED 证据

- 日期：2026-12-10
- 范围：`design.md` D2、`plan.md` §6 的 G2/G3；工单 `/tmp/ws-a-metadata-fastpath.md`。
- 状态：Gate 0 已完成；AC-1 RED 见文末（本节先记录 Gate 0 判定）。
- 数据边界：只使用仓库合成数据与 `t.TempDir()` 临时 history root；未读取或写入 `~/.cursor-local-assistant-v2/history`；未调用真实模型/API；未修改产品代码、配置或运行实例；未 commit/push。

## Gate 0 结论

**判定：`implementable`（无兼容性阻塞证据）**。

仓库内没有受支持流程或测试依赖“元数据同步透明重建/覆盖缺失文件”，也没有流程或测试依赖“元数据同步顺带重试 transcript”。当前代码确实存在这些副作用，但它们没有被任何合同、测试或正常入口当作必须行为使用；D2 要求改为无写入拒绝或只写 state，不会使现有受支持链路失去其依赖的行为。

同时确认 D2 与现状存在以下**行为差异**（属于本切片要改的语义，不是 Gate 0 阻塞）：

1. 两份文件齐全时，`syncConversationRecord` 当前每次都会经 `CreateConversation` 重写 `context.json`、同步 transcript，再经 `UpdateConversationMeta` 再写一次 state。
2. 仅缺 `state.json` 时，当前实现把目录当作新会话，**会用空 context 覆盖孤立历史**。
3. 仅缺 `context.json` 时，当前实现把缺失当作合法空历史，重写 state 并生成空 context。
4. schema、嵌入会话 ID、三处版本当前都不校验；读取时静默归一化，写入时静默改写。
5. transcript 只在 `writeConversationLocked` 内同步；`UpdateConversationMeta` 本身不同步。

## 1. 调用点枚举

### 1.1 `syncConversationRecord`

- 定义：`internal/backend/forwarder/runtime_summary.go:107`。
- 直接调用者：
  - `updateConversationMetaAndCheckpoint`：`checkpoint_memory.go:129`，调用在 `checkpoint_memory.go:142`。
  - `syncSummarySnapshot`：`runtime_summary.go:172`，调用在 `runtime_summary.go:176`。
- 上层入口：`syncSummaryCarryForward`（`runtime_summary.go:157`）在 `service.go`、`actor.go`、`compaction.go`、`token_usage.go`、`interaction_tools.go`、`write_tool.go`、`patch_edit_tool.go`、`tool_error_completion.go`、`shell_recovery.go`、`completion_evidence_gate.go` 中多处调用；`updateConversationMetaAndCheckpoint` 也在上述模块使用。它是正常 run、工具结果、压缩和 provider 完成路径中的高频元数据写点。
- 生产代码中没有任何其他 `syncConversationRecord` 调用者。

### 1.2 `CreateConversation`

- 定义：`file_store.go:110`。
- 生产调用者只有 `syncConversationRecord`（`runtime_summary.go:115`）。
- 其余调用都在 `internal/backend/forwarder` 的测试中（如 `subagent_idempotent_test.go`、`stage_diagnostics_test.go`、`execution_evidence_test.go`、`imported_history_test.go`、`long_session_result_consistency_test.go`、`bidi_stage_repro_test.go` 等），没有跨包生产调用者。
- 正常 run 不依赖它初始化：`handleRunIntent` 在进入热路径前用 `SaveConversationWithEntries` 持久化会话（`service.go:853` 附近）。

### 1.3 `UpdateConversationMeta`

- 定义：`file_store.go:295`。
- 生产调用者：
  - `syncConversationRecord`（`runtime_summary.go:124`）。
  - `artifactRecorder.persistLatestRequestPrefix`（`artifacts.go:110`，调用在 `artifacts.go:114`），只更新 `LatestRequestPrefix`，错误被显式忽略。
- 测试直接调用若干，未发现对缺失文件重建的断言。

## 2. 文件状态矩阵的现状行为

证据均来自 `file_store.go` 实现；本阶段未新增探针。

| 状态 | 现状行为 | 关键锚点 |
|---|---|---|
| 两份文件齐全 | `CreateConversation` 读 state+context 后经 `writeConversationLocked` 重写 context、重写 state、按 `AgentTranscriptsFolder` 同步 transcript；随后 `UpdateConversationMeta` 再写一次 state。一次 `syncConversationRecord` 通常产生 2 次 state 写、1 次 context 写、0 或 1 次 transcript 写。 | `file_store.go:518`、`file_store.go:529`、`file_store.go:533` |
| 两份均缺失 | `readConversationLocked` 返回 `nil`；`CreateConversation` 按原逻辑初始化两份文件，随后再写一次 state。D2 要求保留该分支的旧初始化语义。 | `file_store.go:482`、`file_store.go:437` |
| 仅缺 `state.json`，`context.json` 存在 | `readConversationLocked` 把 state 缺失读作“无会话”，`CreateConversation` 新建空会话并经 `writeContextLocked` 用空 Items **覆盖孤立 context**，再创建 state；不报错。 | `file_store.go:482-492`、`file_store.go:558-566` |
| 仅缺 `context.json`，`state.json` 存在 | `readContextLocked` 把缺失读作空 Entries；`CreateConversation` 生成空 context 并重写 state；随后 `UpdateConversationMeta` 再写 state；不报错。 | `file_store.go:503-510`、`file_store.go:558-566` |
| 文件损坏（state/context 解码失败） | 解码错误从 `readConversationLocked`/`readContextLocked` 返回，尚未进入写阶段，两个文件字节不变。 | `file_store.go:490-493`、`file_store.go:511-514` |
| schema 不一致 | 读取时 `normalizeLoadedConversation` 无条件把 `SchemaVersion` 设为当前值 1；无校验、无错误，下一次写入落盘为 1。 | `file_store.go:849-853` |
| 嵌入会话 ID 不一致 | `normalizeLoadedConversation` 只补空 ID，不校验已有 ID；`CreateConversation` 保留错 ID 重写；`syncConversationRecord` 的闭包随后用内存值覆盖 state 的 `ConversationID`，`writeContextLocked` 用目录 ID 重写 context ID。无错误，属于静默修正。 | `file_store.go:854-857`、`runtime_summary.go:130`、`file_store.go:560-564` |
| 三处版本（`state.context_version`、`context.version`、Entries 最大 `seq`）不一致 | 无校验；每次写 state/context 都按 Entries 重算版本，静默覆盖原值。 | `file_store.go:550-553`、`file_store.go:560-565`、`file_store.go:625-626` |

`CreateConversation` 对已存在会话的 update 闭包只补空 `Mode`，不会把调用方的 Entries 写入磁盘；`syncConversationRecord` 随后的闭包也不复制 Entries。因此“旧镜像覆盖历史”在当前实现中并未发生，D2 的并发要求主要是防止新实现引入该风险。

## 3. transcript 依赖核对

- 唯一同步入口：`writeConversationLocked` 调用 `syncCursorTranscriptBestEffort`（`file_store.go:529`、`file_store.go:569`）。
- `UpdateConversationMeta` 只写 state，不同步 transcript（`file_store.go:295-333`）。
- `syncConversationRecord` 的 transcript 写入来自它调用的 `CreateConversation`，不是 `UpdateConversationMeta`。
- 真实历史写入 `AppendEntries`、`AppendEntriesWithUpdate`、`AppendEntriesToExistingWithUpdate`、`SaveConversationWithEntries`、`ReplaceEntries` 都会走 `writeConversationLocked`，即使删掉元数据路径的 transcript 副作用，真实历史追加仍会同步 transcript。
- 测试侧：`AgentTranscriptsFolder` 只出现在 `transcript_adapter_test.go`；`TestConversationFileStoreSyncsCursorTranscript` 由 `SaveConversationWithEntries` 驱动，不断言元数据同步。其余测试未构造 transcript 目录，也未在元数据同步后断言 transcript。
- **结论：未发现流程或测试依赖“元数据同步重试或修复 transcript”。**

## 4. 初始化与缺父会话

- 正常 run 在 `handleRunIntent` 内先 `SaveConversationWithEntries`（或 rewind 的 `ReplaceEntries`）建立两份文件，再进入 stream/provider 热路径。
- subagent durable handoff 的缺父恢复使用 `AppendEntriesToExistingWithUpdate`（`file_store.go:175`），按设计返回 `errConversationNotFound`，不会走 `syncConversationRecord`，因此 D2 的缺件拒绝不会传播到该恢复语义。
- 归档/清理代码不直接删除 state/context；仓库内没有生产代码在运行中制造单文件缺失（外部删除、旧格式或人工操作才会产生）。

## 5. schema/版本历史与残余风险

- `conversationSchemaVersion`、`ContextVersion`、文件内 `schema_version` 均由提交 `c083be5`（v0.3.8）引入；仓库历史中没有第二个会话 schema 版本值。
- 早于 v0.3.8 的 state 文件可能没有 `schema_version`/`context_version`。当前实现靠归一化把它们静默升级；D2 要求“当前 schema 才走快路径”，这类旧记录会被拒绝并要求人工核查。
- 仓库内没有声明支持 schema 0/旧格式的合同、fixture 或测试，因此这不是“受支持会话依赖透明恢复”的证据；但它是安装面兼容风险，需主控在 `decision-gap` 中确认。若真实安装面仍存在大量 pre-v0.3.8 记录，需另行决策，不能由本切片自动迁移。

## 6. 基线命令与结果

在 `/Users/yaogj/works/ccspace/cursor-byok-main` 执行：

```bash
GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go test ./internal/backend/forwarder -run 'TestConversationFileStoreSyncsCursorTranscript|TestCompactionRecoveryThroughRunIntentHTTP|TestRecoverSubagentTerminalPrepared_MissingParentConversationPreserved|TestAppendSubagentToolResultIdempotent_MissingParentConversationPreserved|TestNativeCheckpointProjectionAcknowledgementsThroughBidiAppend' -count=1 -v
```

结果：`PASS`，`ok cursor/internal/backend/forwarder 4.421s`。

| 测试 | 结果 |
|---|---|
| `TestNativeCheckpointProjectionAcknowledgementsThroughBidiAppend` | PASS (0.02s) |
| `TestCompactionRecoveryThroughRunIntentHTTP`（6 个子用例） | PASS (3.72s) |
| `TestAppendSubagentToolResultIdempotent_MissingParentConversationPreserved` | PASS (0.03s) |
| `TestRecoverSubagentTerminalPrepared_MissingParentConversationPreserved` | PASS (0.03s) |
| `TestConversationFileStoreSyncsCursorTranscript` | PASS (0.01s) |

这些测试均使用 `t.TempDir()` 派生 history root（如 `transcript_adapter_test.go:129`、`subagent_idempotent_test.go:671`、`subagent_idempotent_test.go:851`、`compaction_append_only_test.go` 的 `testOverflowRecoveryStream`），未访问真实 history。

## 7. 与 D2 的冲突清单

| D2 要求 | 现状 | 是否阻塞 |
|---|---|---|
| 完整会话只写一次 state，context/transcript 0 次 | 2 次 state、1 次 context、0/1 次 transcript | 否；这是待实现的行为变化 |
| 仅 state 缺失时拒绝，孤立 context 字节不变 | 覆盖为空 context 并创建 state | 否；无流程/测试依赖 |
| 仅 context 缺失时拒绝，state 字节不变 | 生成空 context 并重写 state | 否；无流程/测试依赖 |
| corrupt/ID/schema/版本不一致返回可区分错误且不写 | corrupt 报错；其余静默归一化/修正 | 否；现有 error taxonomy 需要新定义 |
| 元数据快路径不重试 transcript | 现状每次经 CreateConversation 重试 | 否；真实历史写入仍同步 transcript |
| 两份均缺失保留旧初始化语义 | 已符合 | 否 |

## 8. Gate 0 判定

- 没有证据表明受支持会话依赖透明重建/覆盖或依赖元数据同步修复 transcript。
- D2 的缺件拒绝会改变损坏/旧格式会话的恢复方式，但对正常 run（先写两份文件）无影响；符合设计已声明的保守语义。
- 残余风险是 pre-v0.3.8 旧 schema 记录与新的错误分类合同，需主控确认，不构成当前 Gate 0 阻塞。
- **允许进入 AC-1 RED。**

## 9. AC-1 RED 测试与当前实现输出

- 新增文件（唯一代码改动）：`internal/backend/forwarder/metadata_sync_fastpath_test.go`。
- 未修改任何既有测试，未新增产品接缝或生产钩子；观察使用现有 `ConversationFileStore.observe`（`file_store.go:49`）。
- 所有 fixture 使用 `t.TempDir()` 历史根，未读写真实 `~/.cursor-local-assistant-v2/history`。

执行命令：

```bash
GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go test ./internal/backend/forwarder -run 'TestMetadataSyncFastPath' -count=1 -v
```

结果：`FAIL cursor/internal/backend/forwarder 1.328s`（符合 RED 预期）。

| 测试 / 子用例 | 当前结果 | 实际输出与原因 |
|---|---|---|
| `TestMetadataSyncFastPath_CompleteConversationWritesStateOnly/non_empty_history` | FAIL | `conversation_state writes = 2, want 1`；当前实现先 `CreateConversation` 再 `UpdateConversationMeta`，各写一次 state。 |
| `TestMetadataSyncFastPath_CompleteConversationWritesStateOnly/legal_empty_history` | FAIL | `conversation_state writes = 2, want 1`；合法空历史同样被写两次。 |
| `.../missing_state_context_only` | FAIL | `syncConversationRecord() error = nil, want distinguishable rejection`；当前实现把孤立 context 当新会话覆盖。 |
| `.../missing_context_state_only` | FAIL | `syncConversationRecord() error = nil, want distinguishable rejection`；当前实现生成空 context 并重写 state。 |
| `.../corrupt_state` | PASS | `decode conversation state ... unexpected end of JSON input`；错误在写前返回，文件字节未变。 |
| `.../corrupt_context` | PASS | `decode conversation context ... unexpected end of JSON input`；错误在写前返回，文件字节未变。 |
| `.../state_conversation_id_mismatch` | FAIL | 返回 nil；当前实现保留错 ID 并静默写回。 |
| `.../context_conversation_id_mismatch` | FAIL | 返回 nil；当前实现用目录 ID 重写 context ID。 |
| `.../state_schema_mismatch` | FAIL | 返回 nil；`normalizeLoadedConversation` 静默改为 schema 1。 |
| `.../context_schema_mismatch` | FAIL | 返回 nil；同上。 |
| `.../state_context_version_mismatch` | FAIL | 返回 nil；写入时按 Entries 重算版本。 |
| `.../context_version_mismatch` | FAIL | 返回 nil；同上。 |
| `.../three_way_version_disagreement` | FAIL | 返回 nil；三处版本不一致未校验。 |
| `TestMetadataSyncFastPath_StateWriteFailureKeepsOldStateAndMirror` | FAIL | 错误外显、旧 state 保留、`stream.CheckpointConversation` 未被替换均通过；失败点是 `context.json changed despite rejected metadata sync`——当前实现先重写 context 再写 state，快路径应完全不碰 context。 |
| `TestMetadataSyncFastPath_ConcurrentParentResultAppendPreserved` | PASS | 24 条父结果追加与 12 次元数据同步并发后，24 个 commit key 各 1 条，条目数 25，`NextEntrySeq` 未回退。当前实现已在同一会话锁内读磁盘，未出现旧镜像覆盖。 |
| `TestMetadataSyncFastPath_HistoryAppendStillSyncsTranscript` | FAIL | `metadata sync transcript writes = 1, want 0`；当前 `CreateConversation` 顺带同步 transcript。后续真实 `AppendEntries` 的 transcript 断言已通过。 |

### 未能表达或需后续确认的点

1. **错误分类可区分性**：测试按 `incomplete / corrupt / identity / version` 四组收集代表错误并断言组间消息不同；由于当前实现除 corrupt 外均不报错，该组间断言尚未真正执行。实现阶段定义错误分类后需复跑确认。
2. **写失败注入的可移植性**：本机（darwin）用 `chflags uchg state.json` 让 rename 目标不可替换，已验证可稳定触发写失败；非 darwin 环境会 `Skip`。若要求 Linux CI 也覆盖，最小接缝建议是给 `ConversationFileStore` 增加包内可注入的 state 写入函数（仅测试替换，不进生产配置），本阶段未新增。
3. **旧 schema 兼容**：见 §5；RED 测试只覆盖“当前 schema 以外必须拒绝”，未覆盖 pre-v0.3.8 旧记录的迁移期望，因为设计明确不承诺自动修复，需主控在 `decision-gap` 中确认。

### 本阶段文件变更

- 新增：`docs/features/subagent-runtime-stability/evidence/metadata-write-path.md`（本文件）。
- 新增：`internal/backend/forwarder/metadata_sync_fastpath_test.go`。
- 未修改产品代码、配置、既有测试或运行实例；工作区其余已修改文件属于进入本工单前的现状，未由本阶段改动。

## 10. 候选 GREEN 实施与验证（2026-12-10）

用户已确认按 D2 实施：保留旧 schema 的明确拒绝/保全，不做迁移。主控已核对冻结副本 `file_store`/`runtime_summary` 哈希与实施前工作区一致。

### 10.1 产品修改

只修改两个文件，未改动其他调用者或全局读取/创建语义：

- `internal/backend/forwarder/file_store.go`
  - 新增错误分类哨兵：`errConversationRecordIncomplete`、`errConversationRecordCorrupt`、`errConversationRecordIdentity`、`errConversationRecordVersion`。
  - 新增 `syncConversationMetadata`：在单会话锁内读取原始 `state.json`/`context.json`，在归一化前校验 schema、嵌入会话 ID、`state.context_version`、`context.version` 与 Entries 最大 `seq`；完整记录只调用 `writeConversationMetaLocked` 写一次 state，不写 context、不触发 transcript。
  - 单文件缺失、损坏、身份或版本不一致时返回可区分错误，不写任何文件。
  - 两份均缺失时在同一把锁内走 `initializeConversationMetadataLocked`，保留原初始化语义（空历史、version 0、两个文件均创建）。
  - `CreateConversation`、`UpdateConversationMeta`、`readConversationLocked` 等既有方法未改。
- `internal/backend/forwarder/runtime_summary.go`
  - `syncConversationRecord` 保留 mode 校验和原有逐字段赋值闭包（含字段清空），改为调用 `syncConversationMetadata`；不再先 `CreateConversation` 再 `UpdateConversationMeta`。

### 10.2 产品文件哈希（修改前后）

| 文件 | 修改前 SHA-256 | 修改后 SHA-256 |
|---|---|---|
| `internal/backend/forwarder/file_store.go` | `769b49cc8cabf5bc41c4dfc4e475f782bf6fc1cb476dc588b7b0287d470eb7be` | `490b4e9e8e1ea5151d3ffb10742df7353485580e0280f324583f46d144e86ccc` |
| `internal/backend/forwarder/runtime_summary.go` | `3c48041f316d831cd934d2cb838028e919ad290616290c2cb8f1975eb247bdc3` | `ff3ff98ae2991df626aca66d346025ecab1c14c2ecb09d994a6c5b42970e831f` |

测试文件 `metadata_sync_fastpath_test.go` 在 GREEN 阶段新增了两份均缺失初始化与错误分类断言，修改前哈希 `1576d155cbeab96aeda2f3de0fb2d6ae78ceeeb1552da4d9b49ace6cfec29681`，修改后 `5827c302dad11883147a6bb442ad6aa88f891e96411ac0c47f26404a94dab366`。

`file_store.go` 工作区差异包含进入本工单前已存在的修改；本阶段新增内容为第 10.1 节所列方法与哨兵。

### 10.3 定向 RED 转 GREEN

```bash
GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go test ./internal/backend/forwarder -run 'TestMetadataSyncFastPath' -count=1 -v
```

结果：`PASS`，`ok cursor/internal/backend/forwarder 32.703s`。全部子用例通过：

- `CompleteConversationWritesStateOnly/non_empty_history`：state 写 1 次、context/transcript 0 次；字段清空、序号校正、loop、Plan/Todo、token/压缩状态通过与重读断言。
- `.../legal_empty_history`：合法空历史（version 0）只写一次 state，context 字节不变。
- `InitializesBothMissingFiles`：两份均缺失时创建两个文件，空历史/version 0/序号 1/loop idle，父字段与 token 正确。
- `RejectsIncompleteCorruptAndMismatchedRecords`：11 个子用例全部拒绝且字节不变；`errors.Is` 分别命中 incomplete / corrupt / identity / version 哨兵；组间错误消息可区分。
- `StateWriteFailureKeepsOldStateAndMirror`：darwin `chflags uchg` 注入 rename 失败；错误外显、旧 state 保留、context 字节不变、`stream.CheckpointConversation` 未被替换。
- `ConcurrentParentResultAppendPreserved`：24 条父结果追加与 12 次元数据同步并发后，24 个 commit key 各 1 条，条目数 25，序号未回退。
- `HistoryAppendStillSyncsTranscript`：元数据同步 transcript 写 0 次；真实 `AppendEntries` 后 transcript 更新，最后一行是新的用户消息。

### 10.4 回归与受影响面包

前轮 5 项回归（工单指定）加同回合压缩：

```bash
GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go test ./internal/backend/forwarder -run 'TestConversationFileStoreSyncsCursorTranscript|TestCompactionRecoveryThroughRunIntentHTTP|TestRecoverSubagentTerminalPrepared_MissingParentConversationPreserved|TestAppendSubagentToolResultIdempotent_MissingParentConversationPreserved|TestNativeCheckpointProjectionAcknowledgementsThroughBidiAppend|TestSameTurnCompactionThroughRunIntentHTTP' -count=1 -v
```

结果：`PASS`，`ok cursor/internal/backend/forwarder 53.660s`。`TestSameTurnCompactionThroughRunIntentHTTP` 4 个子用例全部通过；其余 5 项均通过。

工单原样的 5 项回归命令（不含同回合压缩）也在 GREEN 后单独复跑：`PASS`，`ok cursor/internal/backend/forwarder 7.734s`。

token/checkpoint 受影响面定向：

```bash
GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go test ./internal/backend/forwarder -run 'TestUpdateConversationTokenState|TestCheckpointBlobSyncWaitsForAcknowledgementsBeforePublishingNonTerminalCheckpoint|TestCheckpointAcknowledgesSubagentOnlyAfterCheckpointPublished|TestManualCompactionNoopWaitsForCheckpointBeforeTerminal|TestSameTurnLayoutStoreCheckpointAndContinue' -count=1 -v
```

结果：`PASS`，`ok cursor/internal/backend/forwarder 0.966s`，9 个用例/子用例全部通过。

### 10.5 负载与耗时说明

- 首次全量快路径运行时机器负载较高（`uptime` 1 分钟均值 4.44，5 分钟 8.75，15 分钟 20.04），出现单用例 7s、并发用例 24s 的膨胀；单独复跑 `non_empty_history` 为 0.14s。该耗时与负载相关，未做受控归因，不作为性能证据。
- 本阶段没有运行耗时基准，也没有与 WS-B 同时安排基准；以上耗时只作为测试完成记录，不作为性能证据。
- 未执行构建安装、未改配置、未重启、未发外部模型/API 调用、未 commit/push。

### 10.6 实施后仍存在的边界

- pre-v0.3.8 或无 `schema_version` 的旧记录会被明确拒绝并原样保全，不做迁移；这是用户已确认的 D2 语义。
- 状态推导失败（如 structured state 解码失败）沿用现有错误传播，尚未单独分类；不属于缺件/身份/版本矩阵。
- 写失败注入用例仅 darwin 运行；Linux CI 会 Skip，报告如实标注。

## 11. 隐私合同修正（主控代码审查，2026-12-10）

### 11.1 问题与修正

主控审查指出：首次 GREEN 的 `syncConversationMetadata` 把 `stateErr`、`contextErr`、`json.Unmarshal` 原始错误以及嵌入的 `ConversationID` 原值直接拼进返回错误，可能把文件路径、任意文件字符串或错误 ID 送入日志/对外错误。

仅在本次新增方法内修正：

- 新增 `conversationRecordMetadataError(kind, stage)`，错误固定为 `<安全类别>: stage=<固定阶段>`；保留 `%w` 哨兵，`errors.Is` 语义不变。
- 固定阶段：`state_read`、`context_read`、`state_missing`、`context_missing`、`state_decode`、`context_decode`、`state_schema`、`context_schema`、`state_identity`、`context_identity`、`version`。
- 错误中不再包含：文件路径、原始 OS/JSON 错误字符串、文件内容、嵌入或目标的会话 ID、schema/version 数值。
- 未改全局错误类型、既有 `CreateConversation`/`UpdateConversationMeta`/`writeConversationMetaLocked` 的错误传播；本轮范围只覆盖新增方法的自造错误。

### 11.2 新增断言

新增 `TestMetadataSyncFastPath_ErrorsDoNotLeakRecordDetails`，三个子用例：

- `identity_mismatch_does_not_echo_id`：合成恶意嵌入 ID（`SECRET-embedded-id-/private/canary`），断言错误命中 identity 哨兵，且不含该 ID、目标 conversation ID、临时 history 根路径或 `conversation_id` 字段名。
- `corrupt_json_does_not_echo_parser_error`：损坏 JSON 内含 `SECRET-FILE-CONTENT` 标记，断言错误命中 corrupt 哨兵，且不含该标记、`unexpected end of JSON input`、`schema_version`、目标 ID 或根路径。
- `state_read_error_does_not_echo_os_error`：把 `state.json` 做成目录触发读取失败，断言错误命中 corrupt 哨兵，且不含 `is a directory`、目标 ID 或根路径。
- 三个子用例还共同断言错误包含固定 `stage=` 分类。

### 11.3 复跑与最新哈希

```bash
GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go test ./internal/backend/forwarder -run 'TestMetadataSyncFastPath' -count=1 -v
```

结果：`PASS`，`ok cursor/internal/backend/forwarder 0.877s`；新增 3 个子用例与既有快路径/拒绝/写失败/并发/transcript 用例全部通过。按主控要求未再运行其他昂贵测试。

| 文件 | 隐私修正后 SHA-256 |
|---|---|
| `internal/backend/forwarder/file_store.go` | `f90422ec0de06aa8c81908bc3530f7abb3c7310c19eeb83fccf5235da550eec5` |
| `internal/backend/forwarder/runtime_summary.go` | `ff3ff98ae2991df626aca66d346025ecab1c14c2ecb09d994a6c5b42970e831f`（本轮未改） |
| `internal/backend/forwarder/metadata_sync_fastpath_test.go` | `f85c94426d8b94cac053382a967b1ef9c953669659c902ce45bdd660bddef53e` |

§10.2 记录的是首次 GREEN 候选哈希；隐私修正后的最新值以本节为准。

## 12. 减负前后模型输入完全一致回归（2026-12-10）

### 12.1 目标与约束

- 只新增测试 `internal/backend/forwarder/metadata_model_input_equivalence_test.go`；产品代码零修改。
- 对照路径：
  - A（旧）：测试内 `metadataOldSyncConversationRecord` 逐行复刻 `git show HEAD:internal/backend/forwarder/runtime_summary.go` 的旧实现（HEAD=`908ff4f`）：`CreateConversation` + `UpdateConversationMeta` 逐字段闭包。
  - B（新）：`(&Service{store: store}).syncConversationRecord` → `syncConversationMetadata`。
- 模型输入取自真实 Run 路径编译器 `DefaultPromptCompiler.Compile`：`NewPromptCompiler(NewHistoryProjector(), NewToolCatalog(), NewReminderInjector(), nil)`，固定 `AGENT_MODE_AGENT`、`test-model`、固定 `latestUserText`。未退化为 `ProjectPromptReplay`，比较范围未缩小。
- 隔离：两个独立 history root，同一份夹具；测试内 `transcriptTestFolder` 设置 HOME，测试进程外部 HOME 隔离并复用本机 GOPATH/GOMODCACHE/GOCACHE；不访问网络/真实模型/真实会话。

### 12.2 夹具要点

- 多轮 user/assistant 文本；Unicode（`café ☕`、`🎉`、中文）；两轮重复文本 `重复文本`。
- `tool_call` + `tool_result`：Edit 工具，`tool-call-1`，含 protojson ToolCall、arguments、结果文本。
- reasoning：assistant_text 与 tool_call 均含 `reasoning_content`、`reasoning_signature`、`reasoning_signature_source=anthropic`、`reasoning_item_id`、`reasoning_status`、`reasoning_summary`。
- `model_message` 含 `content_parts`：text + image（`image/png`，8 字节 data）。
- `runtime_state`：`plan_text` + 2 个 todo；经 `refreshConversationRuntimeState` 进入 state，不投影为模型消息。
- state 初态含 token/压缩字段、`ImportedTurnIDs`；update 更新 token/压缩并有意清空 `ParentConversationID`、`ParentToolCallID`、`SubagentTypeName`、`LatestRequestPrefix`、`LastProviderCall`。
- 条目 `CreatedAt` 固定为 `2023-11-14T22:13:20Z` 起的秒级序列（避免两个 root 的 seed 时刻差异破坏同一初态）；`appendEntriesInPlace` 只在零值时填充当前时间。

### 12.3 比较字段与归一化

- 消息比较：`metadataCompareModelMessages` 对 `[]modeladapter.Message` 做逐条逐序 `reflect.DeepEqual`，**无字段归一化**。覆盖 `Role`、`Content`、`ContentParts`（含 `Image.MIMEType/Path/Data`）、`ReasoningContent/Signature/SignatureSource`、`OpenAIResponsesReasoningID/Status/Summary`、`ReasoningOrigin`、`ToolCalls`（ID/Index/Type/Function/Responses 元数据）、`ToolCallID`、`Name`、`SourceTurnSeq`。
- state 比较：`metadataModelInputComparableState` 对 `ConversationFile`（含 `Entries`、`CurrentPlanText`、`CurrentTodos`）做 JSON 快照；仅排除：
  - `CreatedAt`/`UpdatedAt`：隔离 root 的 seed/写入时刻不同，不参与 provider 请求；
  - `AgentTranscriptsFolder`：两个隔离 root 下的 transcript 路径天然不同。
- 初态 A/B 的 `Entries` 与可比 state 均断言相等。
- 投影后 `user_message` 被真实 Run 路径包装为 `<user_query>\n...\n</user_query>`；这是编译器既有行为，不是比较归一化。重复覆盖断言按子串计数，A/B 比较仍逐字节全结构。
- `runtime_state` 不进入 `Compile` 的 Messages；plan/todo 语义通过 state 快照比较。

### 12.4 断言与结果

- 测试名：`TestMetadataFastPathPreservesModelInput`（A/B 主测试）、`TestModelInputComparatorDetectsReorder`（反空比较器）。
- 消息条数 9；`StableMessageCount=6`；A/B 完整消息列表逐条逐序相等。
- 反空断言：`metadataModelInputAssertNotVacuous` 断言 system、工具调用、工具结果、call/result 顺序、call/result ID 一致、图片 content part、两条重复 user 消息均实际出现；A/B 初态非空。
- 反空比较器子测试：对真实 A 消息列表交换两条、修改内容，均返回不一致；独立 `TestModelInputComparatorDetectsReorder` 再覆盖 reorder/content_change/missing_message/identical。
- B 的 `state.json` 写入 1 次；`context.json` 0 次；transcript 0 次；B 的 context/transcript 字节与初态完全一致。
- A 的旧路径确实触发全量 context 重写（context 写次数 ≥1，context 字节 `changed=true`），证明 oracle 走的是旧行为；A 的 entries/plan/todo 语义保持不变。
- A/B 最终 state 快照相等（清空字段、token/压缩更新、ImportedTurnIDs、plan/todo、sequence/loop 字段一致）。
- 结论：在本夹具覆盖范围内，D2 快路径与旧路径的模型输入完全一致；未发现不一致，未调整 A/B 比较断言掩盖差异。

测试编写过程中出现过三处测试自身问题，均已定位并修正，不涉及放宽 A/B 比较：

1. A/B 两次 seed 的条目 `CreatedAt` 由 `appendEntriesInPlace` 填为各自当前时间，初态全等断言失败；改为夹具固定条目时间，A/B 比较标准未变。
2. 额外断言“旧路径执行后整个 state 等于初态”错误地把 update 本应修改的 token/压缩字段计入；改为只比较旧路径前后的 entries/plan/todo，A/B state 比较仍是全量快照。
3. 精确匹配 `Content == "重复文本"` 失败，因为真实编译器把 user_message 包装为 `<user_query>`；改为按子串统计重复 user 消息，A/B 逐字节全结构比较未变。

### 12.5 命令、退出码与耗时

新测试：

```bash
HOME=$(mktemp -d) GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOFLAGS=-mod=readonly \
GOPATH=/Users/yaogj/go GOMODCACHE=/Users/yaogj/go/pkg/mod GOCACHE=/Users/yaogj/Library/Caches/go-build \
go test ./internal/backend/forwarder -run 'TestMetadataFastPathPreservesModelInput|TestModelInputComparatorDetectsReorder' -count=1 -v
```

结果：`PASS`，`ok cursor/internal/backend/forwarder 0.590s`，退出码 0；主测试 0.07s，独立测试 0.00s；8 个顶层/子测试 PASS，42 个显式断言点。

既有快路径组：

```bash
HOME=$(mktemp -d) GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOFLAGS=-mod=readonly \
GOPATH=/Users/yaogj/go GOMODCACHE=/Users/yaogj/go/pkg/mod GOCACHE=/Users/yaogj/Library/Caches/go-build \
go test ./internal/backend/forwarder -run 'TestMetadataSyncFastPath' -count=1 -v
```

结果：`PASS`，`ok cursor/internal/backend/forwarder 0.825s`，退出码 0（wall 3s）；7 个顶层测试 + 16 个子用例全部通过。

`go vet ./internal/backend/forwarder`：退出码 0。
`gofmt -l`（新测试文件、`metadata_sync_fastpath_test.go`、`file_store.go`、`runtime_summary.go`）：无输出，退出码 0。

### 12.6 文件与哈希

| 文件 | SHA-256 |
|---|---|
| `internal/backend/forwarder/metadata_model_input_equivalence_test.go` | `cdb55a1b26ee9b9a50a3e87c6bd4e729bf48d26c41e85b230779dd0a41bed1a3` |
| `internal/backend/forwarder/file_store.go` | `f90422ec0de06aa8c81908bc3530f7abb3c7310c19eeb83fccf5235da550eec5`（本轮未改） |
| `internal/backend/forwarder/runtime_summary.go` | `ff3ff98ae2991df626aca66d346025ecab1c14c2ecb09d994a6c5b42970e831f`（本轮未改） |

测试文件 525 行；新增 2 个顶层测试 + 6 个子测试。

### 12.7 缺口

- 本测试验证的是 `Compile` 产出的消息列表与 state 语义，不覆盖真实 provider 请求序列化、网络发送或 provider 侧缓存命中。
- 夹具为合成数据；未使用真实会话（受工单约束）。工具调用仅覆盖 Edit 一种；未覆盖全部工具类型。
- 旧路径 oracle 是 HEAD 代码的测试内复刻；若未来产品改动旧路径实现，该复刻需同步，但不影响当前结论。
- `runtime_state` 本身不进入 Compile Messages；plan/todo 的模型可见性若由 `DerivePromptContexts` 等其它路径注入，不在本测试比较范围；本测试固定比较 `Compile` 的返回消息。
