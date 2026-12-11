# 真实 GUI/CLI fork 请求形态只读核查（WS-B）

- 日期：2026-12-10；活动任务：`subagent-runtime-stability-20261209`（沿用，不新建 Todo）。
- 范围：只读核查真实 Cursor GUI/CLI 的 fork/resume 请求形态，重点核对 `pre_fetched_blobs`、父会话标识与 fork 字段；对照既有 2026-11-20 真机 fork 验收和 2026-12-10 CLI 恢复验收。
- 边界：未启动 GUI 自动化、未操作真实 Cursor 会话、未访问真实模型/网络、未运行 login、未安装/重启/改配置、未 commit/push。真实 DB/trace 只读取字段是否存在、计数、固定枚举与时间；未输出或检查提示词、正文、Blob 内容、凭据、会话 ID。
- 证据分级：**A=本轮只读直接核实**（静态代码/schema、state 元数据、日志计数、DB schema）；**B=历史书面记录的直接观测**（原始抓包已不可复核）；**C=基于证据的推断**；**D=未知**。

## 0. 结论摘要

| 问题 | 结论 | 等级 |
|---|---|---|
| Q1 GUI fork 的 `pre_fetched_blobs` 是否直接观测过 | 有一次历史直接观测记录（2026-11-20 根因样本：字段 36 缺失、预取 0），但原始抓包已清理、本轮无法复核；两次通过的 fork 未开 full 抓包，未直接记录预取数量 | B / C |
| Q2 CLI `--resume` 与 GUI fork 是否同一请求形态 | 共享 `AgentRunRequest` + `ConversationState` 导入链，但不是同一入口/语义；CLI 无显式 fork 不能外推到 GUI | A / C |
| Q3 只读材料能否找到 GUI fork 构造预取或父标识的证据 | 有代码级构造证据：已查看的 GUI 3.29.15 workbench/daemon 本地 `AgentRunRequest` 构造点不填 `pre_fetched_blobs`；字段 36 仅按运行选项条件传递。无运行时字段级日志/DB 载荷可复核 | A / C |
| Q4 无预取时“干净 Host + 无本地库”路径 A 失败是否预期 | **条件性“是”**：在客户端确无预取的前提下，失败符合 §19.3m 读侧合同；路径 A 本身是超出产品合同的客户端快照自足性研究验收 | A / C |
| Q5 仍无法判断的版本/入口/压缩父会话差异 | 见 §6；给出最小、安全的后续取证建议，本轮未执行任何需要真人点击或改真实环境的步骤 | D |

## 1. 版本、材料与字段语义

### 1.1 版本与来源

| 项 | 值 / 路径 |
|---|---|
| Cursor GUI | 3.29.15（`CFBundleShortVersionString`） |
| Cursor CLI | 2026.11.13-eacade1（`~/.local/share/cursor-agent/versions/2026.11.13-eacade1/`） |
| GUI 主 bundle | `/Applications/Cursor.app/Contents/Resources/app/out/main.js`、`out/vs/workbench/workbench.desktop.main.js`、`out/vs/workbench/workbench.glass.main.js` |
| GUI agent bundle | `extensions/cursor-agent-{host,exec,worker}/dist/main.js`、`extensions/cursor-agent-host/dist/agent-host-daemon/dist/bin/daemon.cjs` |
| CLI bundle | 版本目录下 94 个 `*.js`（含 `index.js` 与分块） |
| 既有验收 | `docs/prd_cursor_byok_系统架构与核心业务数据流.md` §19.3m（2309–2318 行）；`docs/process.md` 78–91 行；`docs/features/subagent-runtime-stability/evidence/real-cursor-recovery.md` |

### 1.2 字段归属（proto 语义，仅记录定义，不推断行为）

| 字段 | 所属消息 | 定义 | 说明 |
|---|---|---|---|
| `pre_fetched_blobs = 17` | `agent.v1.AgentRunRequest` | `proto/agent_v1.proto:76-110` | 本地 run 请求的预取 Blob 列表 |
| `transcript_parent_conversation_id = 36` | `agent.v1.AgentRunRequest` | 同上 | 可选父会话标识 |
| `PreFetchedBlob { id, value }` | `agent.v1` | `proto/agent_v1.proto:4329-4342` | `id`/`value` 均为 bytes |
| `pre_fetched_blobs = 17` | `agent.v1.PrewarmRequest` | `proto/agent_v1.proto:4376-4392` | **同名字段，非 AgentRunRequest**；不能仅凭字段名归因 |
| `fork_from = 14` / `fork_turns = 15` | `agent.v1.CreateAgentArgs` | `proto/agent_v1.proto:1376-1391` | agent 创建参数，不在 `AgentRunRequest` 中 |
| `forked_context = 30` | `agent.v1.UserMessage` | `proto/agent_v1.proto:7985-8030` | 用户消息的可选字符串；无 proto 注释说明其 fork 语义 |
| `pre_fetched_blobs` | `aiserver.v1` 多个云/分页接口 | `proto/aiserver_v1.proto`（15350、16879、40681、41764、41777、41806 等） | 云 agent/状态/分页路径，不是本地 `AgentRunRequest` |

**关键边界**：`AgentRunRequest` 顶层没有 `fork_from`、`fork_turns`、`forked_context`。`fork_from`/`fork_turns` 属于 `CreateAgentArgs`（agent 创建），不在本地 `AgentRunRequest` 中；`forked_context` 属于 `UserMessage`，只能作为 action 内的嵌套字段出现，不是 run 请求的顶层 fork 字段。不能把“应用包里出现 fork 字段”直接解释为“本地 fork 请求携带这些字段”。

## 2. Q1：GUI fork 的预取是否被直接观测，以及 2026-11-20 通过的依据

### 2.1 直接观测的边界

- **有一次历史直接观测记录**：PRD §19.3m 记载本机真实 fork 请求的 `AgentRunRequest` 未携带字段 36，且 `pre_fetched_blobs` 数量为 0；这是该次样本的结论，明确不外推到所有客户端版本（`docs/prd_cursor_byok_系统架构与核心业务数据流.md:2313`）。`docs/process.md:81` 同样记载“真实 fork 样本未携带 `transcript_parent_conversation_id`，预取 Blob 为 0”。
- **但原始抓包已不可复核**：本轮只读检查只看到两个 2026-11-20 09:xx 的 trace 目录（09:23 的 `events.jsonl` 545,231 bytes、09:44 的 `events.jsonl` 0 bytes）；09:54/09:59 的 fork 子会话没有对应 trace 目录或已被清理。未找到保留的请求字段级抓包。因此该事实只能作为**历史书面记录的直接观测（B）**，不能在本轮重新验证。
- **两次通过的 fork 未直接观测预取数量**：`docs/process.md:90` 明确写“两轮真机验收均未开启 full 抓包，未直接记录 fork 请求的 `pre_fetched_blobs` 数量”。因此，“两次通过样本的预取为 0”不是直接观测，不能写成已核实。

### 2.2 为什么 2026-11-20 仍判定通过

通过判定的对象是**产品切片**（同 Host 本机留存 + 读侧本机回退），不是“客户端快照自足”。支持“本机回退实际生效”的事实组合如下（均为 C 级推断，不是 wire 级直接观测）：

1. **同客户端此前的 fork 根因样本预取为 0**：同一 Cursor 客户端在修复前的 fork 请求已被记录为字段 36 缺失、预取 0；因此客户端预取不能解释修复后的导入成功（但两次通过样本的预取仍未被直接观测）。
2. **换用包含本机留存/回退修复的新构建后导入成功**：同一客户端、同一父会话内容，修复后新父 fork 与旧父刷新后 fork 均成功；全量应用日志未出现 `missing imported`。若客户端预取仍为 0，则成功不能由预取解释，只能来自 Host 本机留存/读侧回退或请求中的其它内联内容；父 Blob 本机留存、子会话导入原文匹配与 cache_read 增量支持本机回退实际参与，但不能只凭这些事实证明每个字节都来自本机。
3. **父 Blob 只在本机留存**：父会话检查点 Blob 在投递前落本机内容库；新父样本 5 次 `checkpoint_blob_dispatch` 与 5 个本地 Blob 文件数量/时间对应；旧父样本 21 次 dispatch、内容库 337→360→368。子会话导入的父 assistant 文本与父请求逐字节一致/作为子串存在，cache_read 高于父请求；这些证明导入包含父历史原文，而不是空图或占位。
4. **本轮补充的 state 元数据**：当前只读扫描 1,422 个真实 history `state.json`，其中 2026-11-20 且有 `imported_turn_ids` 的子会话共 3 个；三者均 `parent_conversation_id` 长度 0、`parent_tool_call_id` 长度 0、`root_conversation_id` 等于自身、`mode=agent`，`imported_turn_ids` 分别为 1/4/5，`created_at` 为 09:54:48Z、09:59:28Z、09:59:37Z。该时间与导入数与 `docs/process.md:88-89` 记录的三个 fork 子会话吻合；它支持“Host 记录中没有父会话 ID，fork 历史靠客户端导入与本机 Blob”，但不直接证明 wire 请求的预取数量。

**结论**：2026-11-20 的通过是“本机回退生效”的强推断，证据链完整到可以支持产品切片验收；但它不是“GUI fork 请求预取为 0”的二次直接观测，也不能据此宣称客户端快照自足。`docs/process.md:90` 的证据边界应继续保留。

## 3. Q2：CLI `--resume` 与 GUI fork 是否同一请求形态

### 3.1 可核实项

- **共享请求类型**：CLI 真实 `--resume` 样本与 GUI 2026-11-20 样本都走 `AgentRunRequest`，都携带 `ConversationState`；CLI 样本为 1 turn / 6 root messages / `prefetched_blobs=0`（`evidence/real-cursor-recovery.md:52`）。
- **CLI 无显式 fork 入口**：既有 CLI `--help` 检查只见 `--resume`/`--continue` 一类续接入口，没有显式 fork 命令；这是 CLI 入口事实，不覆盖内部 IPC。
- **GUI 子会话状态**：三个 2026-11-20 GUI fork 子会话的 state 中父字段为空、root 等于自身、`imported_turn_ids` 非空（1/4/5），Host 记录形态表现为“新子会话 + 导入 turn”；这些 state 未记录父 ID，不能据此判断 wire 请求是否携带字段 36。
- **GUI 本地 run 构造**：GUI 3.29.15 的 workbench 本地 `AgentRunRequest` 构造点（1 处）与 daemon 本地构造点（3 处）均不设置 `preFetchedBlobs`；详见 §4。
- **CLI 真实干净 Host 失败**：CLI `--resume` 指向干净 Host B 时，携带 `ConversationState` 但 `prefetched_blobs=0`，Host 报 `missing imported turn blob`（`evidence/real-cursor-recovery.md:47-55`）。

### 3.2 不可核实项

- GUI fork 是否在所有版本/所有入口都走上述本地 `AgentRunRequest` 构造点；GUI 还可能有云后台 composer/handoff 路径（`StartBackgroundComposerFromSnapshotRequest` 支持预取），其请求形态不同。
- GUI fork 是否在其它版本/条件下发送非空 `pre_fetched_blobs` 或字段 36。
- CLI 是否存在未暴露在 `--help` 的内部 fork IPC/功能开关；`--resume` 样本不能覆盖。
- `fork_from`/`fork_turns` 是否被 GUI 云 agent 创建路径使用；它们不在本地 `AgentRunRequest` schema 中，不能出现在本地 run 请求里。
- `forked_context` 是否在真实 fork 中承载任何历史/父标识；proto 只定义 `UserMessage` 可选字符串，静态代码显示它被拼入用户 turn 文本（`renderUserTurnText`），不是 Blob 预取或父 ID 字段。
- 两次通过样本的实际预取数量、压缩父会话、跨机器恢复。

### 3.3 结论

**不是同一请求形态，不能从 CLI 无 fork 外推到 GUI。** 可安全表述为：

> CLI `--resume` 是同一会话的续接请求，真实样本携带 `ConversationState`、预取为 0；GUI fork 是“新子会话 + 导入父 turn”的入口，Host 记录中父字段为空、导入 turn 非空。两者共享 `AgentRunRequest` 导入链，但入口语义、子会话生命周期和可选字段填充不同；CLI 样本只能证明 CLI 续接路径，不证明 GUI fork 路径。

## 4. Q3：本机只读材料中的构造证据

**直接回答**：能证明应用包中存在相关字段定义和本地 `AgentRunRequest` 构造点，且已查看的 workbench/daemon 本地构造点不填 `pre_fetched_blobs`；不能从日志/DB/trace 证明 GUI fork 在运行时实际构造了预取或父会话标识。

### 4.1 应用包字符串计数

对 GUI 3.29.15 的 7 个主要 bundle 逐文件统计（`grep -a -o -F`，仅计数字符串，不读取业务正文）：

| bundle | `pre_fetched_blobs` / `preFetchedBlobs` | `transcript_parent_conversation_id` / `transcriptParentConversationId` | `fork_from` / `forkFrom` | `fork_turns` / `forkTurns` | `forked_context` / `forkedContext` |
|---|---:|---:|---:|---:|---:|
| `out/main.js` | 6 / 0 | 0 / 0 | 1 / 0 | 1 / 0 | 1 / 0 |
| `workbench.desktop.main.js` | 8 / 17 | 1 / 2 | 3 / 0 | 1 / 0 | 1 / 0 |
| `workbench.glass.main.js` | 8 / 17 | 1 / 2 | 3 / 0 | 1 / 0 | 1 / 0 |
| `cursor-agent-host/dist/main.js` | 8 / 8 | 1 / 5 | 2 / 0 | 1 / 0 | 1 / 0 |
| `cursor-agent-exec/dist/main.js` | 6 / 6 | 1 / 12 | 3 / 4 | 3 / 5 | 3 / 9 |
| `cursor-agent-worker/dist/main.js` | 6 / 0 | 0 / 0 | 1 / 0 | 1 / 0 | 1 / 0 |
| `agent-host-daemon/dist/bin/daemon.cjs` | 8 / 8 | 2 / 22 | 3 / 4 | 3 / 19 | 3 / 12 |

**计数不能单独证明构造**：这些字符串大量来自 protobuf message schema、云 agent 流响应、后台 composer 与序列化/脱敏代码。必须结合构造点判断。

### 4.2 构造点核查（静态代码）

| 路径 | 事实 | 判定 |
|---|---|---|
| workbench | 定义 `agent.v1.AgentRunRequest` schema，含 `no:17 pre_fetched_blobs` 与 `no:36 transcript_parent_conversation_id`；全文只有 **1** 处 `AgentRunRequest` 构造（`new m_o(...)`） | 该构造对象显式传 `conversationState`、`transcriptParentConversationId:u.transcriptParentConversationId` 等，**不含 `preFetchedBlobs`** |
| workbench | 9 处 `preFetchedBlobs:` 对象字面量 | 全部位于云 agent 流消息（`StreamConversationResponse`/`initialState`/`cloudAgentState`）、后台 composer 提交/handoff 或 mock fixture；不在本地 `AgentRunRequest` 构造中 |
| daemon | 3 处 `new AgentRunRequest` | 三处均不含 `preFetchedBlobs`；主构造点的字段 36 从 `options2.transcriptParentConversationId` 条件传入；`preFetchedBlobs` 仅出现在 message 类构造器/云 schema |
| exec | `preFetchedBlobs` 出现在 `StartBackgroundComposerFromSnapshotRequest` 与云流 schema | 后台 composer 请求支持预取，但它不是本地 `AgentRunRequest` |
| exec/daemon | 已查看的 `forkFrom:`/`forkTurns:` 对象字面量与编解码上下文只出现在 `CreateAgentArgs` 的序列化/脱敏函数 | 未发现进入本地 `AgentRunRequest` 构造 |
| exec/daemon | `forkedContext` 主要作为 `UserMessage` 字段；已查看的渲染路径将其拼入用户 turn 文本（`renderUserTurnText`） | 不是预取/父 ID 字段 |
| CLI | 94 个 `*.js`；`preFetchedBlobs:` 2 处，位于“从 Blob store 收集内容并检查 `Conversation is too large to transfer`”的 transfer/handoff 函数 | CLI 存在预取构造能力，但 `--resume` 真实样本为 0；不能把 transfer 路径外推到 resume |
| CLI | 类名被压缩，未能用 `new AgentRunRequest` 定位构造点 | 不据此断言 CLI 无构造；以真实 `--resume` 字段观测为准 |

**结论（Q3）**：对 GUI 3.29.15，**有代码级证据表明本地 `AgentRunRequest` 构造不填充 `pre_fetched_blobs`**；在已查看的 workbench/daemon 本地构造与 runOptions 代码中，字段 36 按运行选项条件传递，没有从 fork 父会话 ID 推导它的静态路径。父标识的静态来源在 daemon 中表现为 `transcriptWriter.parentConversationId` / 调用方 `options`，更像子会话/转录父链，而不是主会话 fork 的父 ID；真实子会话 state 的父字段为空与此一致。以上仍是静态代码 + 单次历史样本，不能替代真实 GUI fork 的字段级运行时观测。

合并历史样本与静态构造，最合理的表述是：**2026-11-20 本地 GUI fork 的请求形态为 `pre_fetched_blobs=0`、字段 36 缺失/未由 fork 父 ID 填充**；该结论不外推到云后台 composer、其它 GUI 入口或其它版本。

### 4.3 运行时日志、trace、DB

| 材料 | 检查 | 结果 |
|---|---|---|
| Cursor GUI 日志 | `~/Library/Application Support/Cursor/logs` 共 1,297 个文件（91MB）；`grep -r -a -F` 检索 `pre_fetched_blobs`/`preFetchedBlobs`/`transcript_parent_conversation_id`/`transcriptParentConversationId`/`fork_from`/`fork_turns`/`forked_context` | 0 个文件命中；basic 日志无字段级请求载荷 |
| BYOK 日志/trace | `~/.cursor-local-assistant-v2/logs` 共 46 个文件、12 个 trace 目录；同样检索上述字段 | 全部 0 命中；2026-11-20 09:54/09:59 fork 子会话无对应 trace 目录或已清理，原始字段级抓包不可复核 |
| Cursor 状态库 | `~/Library/Application Support/Cursor/User/globalStorage/state.vscdb` 只读打开；仅 `.tables`、`PRAGMA table_info`、`count(*)` | 表：`ItemTable`、`composerHeaders`、`cursorDiskKV`、`remoteAgentHeaders`；`composerHeaders` 1,465 行，schema 列无父会话/fork 请求字段（有 `isSubagent`、`subagentTypeName`、`checkpointAt` 等）；`remoteAgentHeaders` 0 行；未读取 `value` 列或 `cursorDiskKV` 内容，不能据此断言其中不含请求字段/正文 |
| 真实 history state | 1,422 个 `state.json`；只读取并输出字段存在性、长度、计数、时间 | 3 个 2026-11-20 且有 `imported_turn_ids` 的子会话：父字段长度 0、root=self、imported=1/4/5、21 个 key；未输出其它字段内容、会话 ID/正文 |

## 5. Q4：无预取时“干净 Host + 无本地库”路径 A 失败是否预期

### 5.1 证据链

1. **读侧合同固定顺序**：`importedBlobSources.resolve` 先查请求预取，未命中且本机 resolver 挂载时才查本机；预取校验失败不被本机内容掩盖；所有来源缺失/不可解析时统一报 `missing imported …`（`evidence/blob-read-contract.md` §1–§3；代码 `imported_blobs.go:55-68`、`token_usage.go:48-55`）。
2. **没有按 ID 向客户端拉取的 GetBlob/回填路径**：协议存在 `get_blob_args`/`get_blob_result`，但 Go 服务端未实现；PRD §19.3m 明确选择本机内容库而非新增客户端 `GetBlob`（`blob-read-contract.md` §2；PRD 2317）。
3. **跨机器恢复不在产品合同**：§19.3m 明确“不承诺刷新后所有旧 fork 自动恢复”“跨机器恢复、GetBlob 接线不属于本切片”（PRD 2316–2317）。
4. **CLI 真实干净 Host 反例**：CLI `--resume` 携带 `ConversationState` 但 `prefetched_blobs=0`；干净 Host B 报 `missing imported turn blob`；同一客户端 `--list-models` 成功、Host A 正常 200/0 退出，排除认证/环境失败（`real-cursor-recovery.md:47-55`）。
5. **GUI 历史样本**：2026-11-20 根因样本记录字段 36 缺失、预取 0（B 级，原始抓包不可复核）；两次通过样本未直接记录预取数量。
6. **GUI 静态构造**：已查看的 3.29.15 workbench/daemon 本地 `AgentRunRequest` 构造点不填 `preFetchedBlobs`；云后台 composer 路径则支持预取。因此“GUI 本地 fork 不带预取”有代码级支持，但入口仍需运行时确认。
7. **负对照**：同一干净 Host、无快照输入的全新会话不能恢复合成标记（`real-cursor-recovery.md:59-62`）。

### 5.2 判定

**在“GUI 本地 fork 请求确无预取”这一前提下，路径 A 失败是预期合同行为，不是 Host 导入回归。** 更准确地说：

- 它证明**客户端快照不自足**：客户端携带了 turn 结构与可见最终文本，但没有携带被引用 Blob 正文；
- 它不证伪“同 Host 本机留存 + 读侧本机回退”的产品切片；
- 路径 A 的“干净 Host、无本地 Blob”条件本身超出 §19.3m 的产品承诺，属于 Design AC-3 的研究验收（`blob-read-contract.md` §6；Design `design.md:54`）。

**不能写成**：“GUI fork 一定不带预取，所以路径 A 永远失败是正常的。” 目前只有一次历史 wire 样本 + 静态构造证据；GUI 的不同入口/版本仍可能走云后台 composer 或其它构造路径。

### 5.3 反证条件

出现以下任一情况，应推翻“预期合同行为”的判断并转查导入/消费缺陷：

1. 真实 GUI fork 请求被观测到**非空且覆盖被引用 Blob 的 `pre_fetched_blobs`**（至少一个非空 `value`，且引用可解析），干净 Host 仍报 `missing imported …` → 预取消费/导入 bug。
2. 字段 36 是否存在不构成反证：现有 resolver 不依赖父 ID，父会话 ID 也不能代替被引用的 Blob 正文。
3. 若同一个 Host 的实际 resolver 已挂载，报错所指的精确引用在该 resolver 使用的本机库中存在且 SHA-256 校验通过，却仍报该引用缺失，才应进一步排查本机回退或引用解析（与“干净 Host”条件不同）。
4. GUI 本地 fork 的 `AgentRunRequest` 构造被运行时证明**包含预取**，与 3.29.15 静态构造结论冲突 → 版本/入口差异，需按新样本重判。
5. 负对照失败（无快照输入也能恢复标记）→ 恢复来源不可辨，路径 A 证据失效。

**不构成反证**：父会话已压缩/投影变化导致旧引用图无法重建（§19.3m 明确允许失败）；跨机器恢复失败（不在合同）；干净 Host 无本地库且客户端无预取（正是路径 A 条件）。

## 6. Q5：仍无法判断的差异与最小安全取证建议

### 6.1 仍无法判断

| 类别 | 未知项 |
|---|---|
| 版本 | 仅 GUI 3.29.15、CLI 2026.11.13-eacade1 单版本；其它版本是否填充字段 17/36 未知 |
| 入口 | GUI 的 fork 是本地 agent run、云后台 composer/handoff、还是其它菜单/命令入口；本地与云路径的请求形态可能不同 |
| 请求字段 | GUI 本地 fork 是否在所有条件下都不发预取；字段 36 的真实语义是“转录父链”还是“会话 fork 父 ID”；`forked_context` 是否在 fork 中承载内容 |
| 样本 | 两次 2026-11-20 通过样本的实际预取数量未直接记录；原始根因抓包已清理 |
| 压缩父会话 | 父会话压缩/投影变化后 fork 的引用图、失败模式、是否显式报错，均无真实样本；仍为 data gap |
| 跨机器 | 干净 Host/跨机器恢复不在产品合同；无产品承诺 |
| CLI 内部 | 是否存在未暴露的 fork IPC/功能开关；`--resume` 样本不能覆盖 |
| 运行时 | basic 日志无字段级载荷；DB 无请求载荷列；无 GUI 字段级 trace |

### 6.2 最小、安全的后续取证建议（本轮均未执行）

1. **隔离 Host 字段级元数据探针**：在本地 mock + 隔离 HOME/Host/前端 user-data 下，对 `AgentRunRequest` 只记录布尔/计数/长度（字段 17 项数与非空数、字段 36 是否存在及长度、`UserMessage.forked_context` 是否存在及长度、ConversationState turn/root 计数），不记录正文、Blob key、ID 或凭据。用一次真实 GUI fork 触发；需要真人点击，且必须先确认 GUI 的全部模型流量指向隔离 Host，**本轮不执行**。
2. **CLI `--resume` 补记字段 36**：在既有隔离 gate 上增加字段 36 存在性/长度布尔观测，仍用本地 mock、不访问真实模型；可安全执行，但本轮未做。
3. **静态构造点矩阵**：对 GUI/CLI 各版本、各入口 bundle 搜索所有 `AgentRunRequest` 构造对象，检查是否出现 `preFetchedBlobs`；同时区分 `StartBackgroundComposerFromSnapshotRequest`/`PrewarmRequest` 等云路径。只读、无真人操作，可作为下一步。
4. **入口归类**：静态追踪 GUI fork 菜单/命令到本地 run 还是云后台 composer；确认 `fork_from`/`fork_turns` 只在 `CreateAgentArgs` 云创建路径使用，避免把云 fork 形态套到本地 fork。
5. **压缩父会话合成夹具**：在隔离 Host 用合成压缩/旧引用图构造 fork，验证明确失败、不空历史请求模型；不接触真实历史。
6. **跨机器**：仅在产品范围变更时另行设计；当前 §19.3m 明确不属于本切片。

## 7. 本轮改动与只读命令

**改动文件（仅此一个）**：

- `docs/features/subagent-runtime-stability/evidence/gui-fork-observation.md`（新建）

**未改动**：产品代码、配置、真实 Cursor 会话、主控文档（PRD/process/plan/todo/design）、应用包、DB、logs/traces；未安装/重启/commit/push。

**只读命令（代表）**：

```bash
# 版本
defaults read /Applications/Cursor.app/Contents/Info.plist CFBundleShortVersionString

# 单个 bundle 字段计数（对 7 个主要 bundle 循环；仅计数，不输出正文）
APP=/Applications/Cursor.app/Contents/Resources/app
grep -a -o -F 'pre_fetched_blobs' "$APP/out/main.js" | wc -l

# GUI 日志字段名检索（仅文件命中数）
grep -r -a -l -F 'pre_fetched_blobs' "$HOME/Library/Application Support/Cursor/logs" | wc -l

# BYOK 日志/trace 字段名检索（仅命中数）
grep -r -a -o -F 'transcript_parent_conversation_id' "$HOME/.cursor-local-assistant-v2/logs" | wc -l

# DB 仅 schema/行数，不读行内容
sqlite3 "file:$HOME/Library/Application Support/Cursor/User/globalStorage/state.vscdb?mode=ro" \
  ".tables" "PRAGMA table_info(composerHeaders);" \
  "select count(*) from composerHeaders;"

# 构造点与 state 元数据：Python -I 以 bytes 方式读取 bundle，统计
# new AgentRunRequest / preFetchedBlobs: / transcriptParentConversationId 的计数与邻接；
# 遍历 state.json 仅输出 created_at/mode/imported 数量/父字段长度/root 是否等于自身；
# 脚本未落盘，未输出任何正文/ID。
```

## 8. 证据边界

- 本文件的“静态构造不填预取”只针对 GUI 3.29.15 的 workbench/daemon 本地 `AgentRunRequest` 构造点；不覆盖所有 GUI 入口、云后台 composer、其它版本。
- 2026-11-20 的“预取 0/字段 36 缺失”是历史书面记录的直接观测，但原始抓包已清理；两次通过样本未直接记录预取数量，仍按 `docs/process.md:90` 的边界表述为推断。
- 未输出或检查任何提示词、正文、Blob 内容、凭据、会话 ID；DB 未读取 `value` 列；日志仅做字段名计数。
- 未访问网络/真实模型；未运行 login；未启动 GUI 自动化；未操作真实 Cursor 会话。
