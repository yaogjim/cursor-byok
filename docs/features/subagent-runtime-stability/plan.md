# Subagent 运行稳定性修复计划

**状态：分阶段实施计划。问题一已定位到协议兼容缺口，可进入验证与最小修复；问题二已确认本地交互超时/502 现象，但阻塞根因未闭合，`Design Readiness=not-ready`，只允许先做诊断与隔离复现。**

- 基线：分支 `feat/long-session-continuity`，提交 `908ff4f`（v2.1.0）
- 日期：2026-12-09
- 整合负责人：主控 pane（Herdr Core `t10`；原 legacy `w5:p1` 不再作为可见执行入口）
- 执行：同一可见界面的 Herdr Core 子终端 WS-A `t18` / WS-B `t19`，按本计划工单推进
- 问题一证据：`evidence/issue1.md`（执行 pane 维护）
- 问题二证据：`evidence/issue2.md`（执行 pane 维护）
- 日志时区说明：本机日志为 PST；“昨天”指 PST 2026-12-08 08:00–2026-12-09 08:00（北京时间 2026-12-09 全天）

## 0. 结论摘要

完整目标链路是：

```text
Cursor 发起 Subagent
  -> BYOK 建立子会话与执行上下文
  -> 模型调用（含工具循环）持续完成
  -> 子任务结果落盘并回传父会话
  -> Cursor 确认接收
```

当前两个独立缺陷分别破坏其中两段：

1. **模型继续执行段**：备用渠道切到 DeepSeek `/responses` 后，thinking 模式要求回传的 `reasoning_text` 未被序列化，导致确定性的 HTTP 400。根因已定位，优先验证改用 DeepSeek Chat Completions 是否可完整承载“自身工具循环”和“跨渠道历史”两类输入。
2. **本地交互与结果交付段**：Cursor 到 BYOK 的 BidiAppend 出现大量约 60 秒的 `backend_unavailable`，以及后端自身 502 和 `pending exec not found`。现象已确认，但现有日志不足以证明卡在 request sequence、stream actor、跨 actor 等待还是存储持锁；必须先补安全诊断并在隔离环境复现，再做定向修复。

本计划不把“Subagent 能启动”当作完成，也不把“不再出现 502”当作业务验收。最终验收必须看子任务从启动、工具执行、结果回传到父会话确认的完整链路。

## 1. 目标、范围与非目标

### 1.1 目标

| ID | 目标 | 可观察结果 |
|---|---|---|
| G1 | fallback 后模型调用不再因 DeepSeek thinking 回放格式被确定性拒绝 | 原渠道 429 后切到 DeepSeek，携带工具历史的下一轮可以继续；不再出现同类 `reasoning_text` 400 |
| G2 | 本地 BidiAppend 不在无证据的情况下长时间卡住或伪装成通用 502 | 能区分传输超时、后端业务错误、request sequence 等待、actor 排队和存储阻塞；复现用例有明确结论 |
| G3 | 子任务结果可靠回到父会话 | 结果不重复、不静默丢失；迟到/重复结果有确定处理；`pending exec not found` 可解释 |
| G4 | 修复有完整链路证据 | 单测、集成/契约、隔离复现和真实入口验收分别对应，不以单测替代运行证据 |

### 1.2 范围

- DeepSeek Responses/Chat 两条协议路径的 reasoning 回放兼容性验证与最小修复。
- BidiAppend 安全诊断字段、隔离复现用例、基于复现结果的定向修复。
- 相关的回归测试、证据记录和计划/Todo 状态更新。

### 1.3 非目标

- 不重写通用 Responses 适配器，不为未验证的 provider 增加兼容层。
- 不把 Subagent 自动重调度接上真实执行路径；当前 `EvaluateSubagentReschedule` 未接线，不能当作已有恢复保障。
- 不调整长会话接力方向（`docs/features/long-session-continuity/` 为另一条工作线，本计划不修改其文档与实现）。
- 不把存储全面改为异步或数据库，不扩大为性能重构。
- 不通过放宽超时、无条件重试、忽略 `pending exec not found` 或提前返回 200 掩盖问题。
- 不提交、不推送、不重启用户正在使用的 BYOK、不修改真实业务数据。

## 2. 问题一：DeepSeek Responses thinking 回放不兼容

### 2.1 已确认事实

- 昨天日志中同一 `model_call_id` 先出现原渠道 429，随后 fallback 到 `api.deepseek.com` 的 `/responses`，返回 HTTP 400 `invalid_request_error`。
- 错误信息明确要求 thinking 模式回传 `reasoning_text`。
- 共确认 9 次此类模型调用失败；这是模型调用数，不等同于 9 个独立 Subagent，也不能解释全部 Subagent 失败。
- 当前 Responses 序列化只构造 `encrypted_content`、`id`、`summary`，不构造 `content[].reasoning_text`：`internal/backend/agent/model/openai.go:2299`。
- 只有存在 `ReasoningSignature` 且来源为 OpenAI Responses 的消息才进入 reasoning item 回放：`internal/backend/agent/model/openai.go:2315`。
- Chat Completions 路径已有 `reasoning_content` 处理：`internal/backend/agent/model/openai.go:2075`。
- 跨渠道会清理不兼容的 provider opaque metadata：`internal/backend/agent/model/router.go:487`。该隔离边界应保留，不能靠携带其他渠道签名绕过 DeepSeek 校验。

### 2.2 根因链

```text
原模型渠道 429
  -> fallback 在同一 model call 内切换渠道
  -> 目标为 DeepSeek /responses
  -> 请求携带 assistant / tool 历史继续执行
  -> DeepSeek thinking 模式要求回传 reasoning_text
  -> BYOK 的 Responses 序列化不产生 reasoning_text
  -> 400，模型调用终止，Subagent 无法继续
```

根因不是“DeepSeek 偶发不稳定”，而是：**当前通用 Responses 适配器不能完整表达 DeepSeek thinking 模式的 reasoning 回放契约；fallback 把这个兼容缺口触发了。**

### 2.3 候选方案

| 方案 | 内容 | 优点 | 缺点/风险 | 结论 |
|---|---|---|---|---|
| A. 切换到 Chat Completions | 将目标 DeepSeek 渠道端点改为 `/chat/completions`，复用现有 `reasoning_content` 通路 | 改动小、可回退；现有代码已支持 | **已证伪（2026-12-09）**：`providerFallback` 校验要求候选与当前适配器同类型且同协议端点（`config/types.go:749` `fallbackChannelsCompatible`），dk-HA 链同时包含 Ark Responses 渠道，无法只切两个 DeepSeek 官方候选；整链切换需先验证 Ark Chat 兼容性 | 不采用原单渠道切端点方案 |
| B. 完整支持 DeepSeek Responses reasoning | 解析明文 reasoning、持久化、按序回放，并与 OpenAI encrypted reasoning 分离 | 保留 Responses 端点 | 影响解析、存储、请求序列化和流式路径，范围大 | 仅当 A 不可行再设计；已收窄为 B-lite 明文回放验证 |
| B-lite. DeepSeek Responses 明文 reasoning_text 回放 | 仅在 DeepSeek 官方 Responses 目标上，把既有明文 `ReasoningContent`（含空串）回放为 `reasoning` item 的 `reasoning_text`；保留 OpenAI encrypted 路径不变 | 改动集中在序列化；不改变渠道拓扑 | 需要证明 DeepSeek 接受空串/跨渠道明文；若要求原生文本则不可行 | **当前优先验证** |
| C. 排除该渠道 | 不允许 DeepSeek Responses 作为此类历史的 fallback | 风险最低 | 不修复能力，只减少触发面 | 兜底，不作为主方案 |

**关键判断：不能把“Chat 代码会发送 `reasoning_content`”直接当成“DeepSeek 会接受所有 fallback 历史”。** 必须验证两类输入：

1. DeepSeek 自身多轮工具调用：thinking + tool call -> tool result -> 继续；
2. 跨渠道切入的历史：包含 assistant/tool 历史、没有 DeepSeek 原生 reasoning 的请求。

若第 2 类不通过，则方案 A 不成立，不能把该渠道继续作为此类历史的通用 fallback。

### 2.4 实施步骤

#### A1. 代码级 RED 证据

- 在模型适配器测试中构造“assistant 消息含工具调用历史 + Responses 目标”的请求，断言当前输出缺少 DeepSeek 所需的 reasoning 回放内容；同时断言 Chat 路径产生 `reasoning_content`。
- 只证明当前请求构造与协议缺口，不把本地测试当作 DeepSeek 真实兼容性。
- 产物：失败测试或明确的缺口断言、测试输出、证据写入 `evidence/issue1.md`。

#### A2. 受控真实兼容性探针

- 只读加载现有 DeepSeek 渠道配置，不修改、不打印密钥；使用**纯合成、无业务内容、最小 token**的请求。
- 最多 2–3 次调用，模拟真人节奏，不并发压测。
- 分别验证 2.3 的两类输入；记录 HTTP 状态、错误类别和是否被接受。
- 若凭据不可用、渠道不是直连 DeepSeek、或需要修改运行中配置，停止并报告，不擅自绕过。

#### A3. 最小修复

- A2 两类通过后曾计划把目标 DeepSeek 渠道端点切换为 Chat Completions；2026-12-09 主控实施时被 `providerFallback` 协议端点一致性校验阻止（`config/types.go:749`），配置已回滚。**A 方案（仅切两个候选）不成立。**
- 现转入 **B-lite**：仅当 A2 与新增 DeepSeek Responses 明文回放探针通过后，在模型适配器序列化层为 DeepSeek 官方 Responses 目标回放 `reasoning_text`（空串或既有明文），不改 OpenAI encrypted reasoning、不改跨渠道 opaque 隔离。
- 若 B-lite 探针失败：停止方案 A/B-lite，提交证据与影响面，转方案 C（排除候选）或整链 Chat（需补 Ark 探针与用户确认）。
- 若选择代码级修复：只允许在模型适配器范围内实现，保持跨渠道 opaque metadata 隔离不变。

### 2.5 验收标准

- 原渠道 429 -> fallback DeepSeek -> 携带工具历史的下一轮可以继续，不再出现同类 400。
- DeepSeek 自身多轮工具循环通过。
- 跨渠道历史输入通过，或明确证明不通过并已停止方案 A。
- OpenAI Responses 原有 encrypted reasoning 回放回归通过。
- 确定性协议 400 不再被无意义重复尝试。

## 3. 问题二：BidiAppend 超时、502 与结果回传异常

### 3.1 已确认事实

| 现象 | 已核实结果 | 能说明什么 |
|---|---:|---|
| BidiAppend `backend_unavailable` | 444 条，涉及 45 个请求标识 | 本地代理到后端的交互大量失败；不等于 444 个子任务失败 |
| 耗时分布 | 中位数约 60.6 秒；244 条集中在 60–61 秒 | 与本地 HTTP transport 的 60 秒响应头超时高度吻合 |
| 后端 handler 自身 502 | 39 条 | 除代理等待失败外，还有后端业务处理错误 |
| `pending exec not found` | 5 条 | 部分回传消息到达时执行状态无法匹配 |
| 系统磁盘写入诊断 | 存在大量写入告警 | 存储压力是待验证因素；`.diag` 是磁盘写入诊断，不是应用崩溃报告 |
| 进程退出 | 已找到的退出记录为正常退出 | 不能据此认定 BYOK 崩溃导致断线 |

本地代理的 `ResponseHeaderTimeout` 为 60 秒：`internal/mitm/service.go:218`。现有 `backend_forward_finished` 事件没有持久化足以区分失败类型的安全错误分类，因此不能把所有 `backend_unavailable` 都归为同一种超时，也不能仅凭耗时反推具体阻塞函数。

### 3.2 待验证假设

| 假设 | 机制 | 可证伪预测 | 最小探针 |
|---|---|---|---|
| A. 同步持久化占住 stream 锁与 actor | `appendConversationEntries` 持有 `stream.mu` 时调用 `store.AppendEntries`（`internal/backend/forwarder/checkpoint_memory.go:78`）；`updateConversationMetaAndCheckpoint` 同样持锁同步持久化（同文件 `:129`）；文件存储重写会话文件（`internal/backend/forwarder/file_store.go:479`、`:858`） | 若为主因，失败窗口应能观察到存储耗时上升，并与 actor 命令耗时、BidiAppend 等待时间对应；若存储很快而请求仍卡住，则该假设不足 | 注入慢存储，观察 BidiAppend/取消/结果回传是否被拖住 |
| B. actor 间同步等待形成阻塞链 | 一个 actor 处理命令时同步等待另一个 actor（`internal/backend/forwarder/actor.go:251`）；同会话取消路径会触发跨 stream 操作（`internal/backend/forwarder/actor.go:1802`） | 若为主因，应看到当前 actor 停在等待另一 actor 的命令完成，而目标 actor 又被存储或其他操作占住 | 构造两个同会话 stream 的取消交错，检查是否形成循环等待 |
| C. append sequence 缺号或前序未完成导致等待 | 后续消息停在 sequence 门口，尚未进入业务 handler | 若为主因，失败请求的大部分时间应耗在 sequence acquire，而非 actor 或存储阶段 | 构造缺号、重复、前序取消，检查等待能否释放及状态是否正确 |

三个机制可能叠加，也可能只命中一个。**在复现结果出来前，不修改阻塞行为，不用“错误变少”倒推根因。**

### 3.3 实施步骤

#### B1. 安全诊断

只记录安全元数据，不记录提示词、工具正文、API key、原始请求体或业务文本：

- 代理转发错误分类：响应头超时、上游超时、连接拒绝、连接重置、请求取消、其他；附规范化路由与耗时。
- BidiAppend 阶段：sequence 等待、actor 排队、命令执行；记录等待/执行耗时与请求关联标识。
- 超过阈值的 actor 命令：命令类型、阶段、耗时；不记录命令内容。
- 慢存储操作：类别、耗时、写入字节数；不记录会话内容。
- `pending exec not found`：结果/控制消息类别、stream 阶段、是否迟到或已恢复。
- 所有字段必须进入实际持久化诊断及其白名单，不能只调用最终被脱敏器清空的日志接口。

#### B2. 隔离复现

在隔离临时目录与合成数据上建立最小复现，不接触真实会话：

1. 注入慢存储，观察 BidiAppend、取消和结果回传是否被拖住。
2. 构造两个同会话 stream 的取消交错，检查跨 actor 等待是否可终止。
3. 构造 append 缺号、重复、前序取消，检查等待释放与状态正确性。
4. 每个用例必须有超时断言；能稳定复现“卡住/无限等待/错误结果”才算命中，不能只验证“没有崩溃”。

#### B3. 定向修复（门禁后）

只有 B2 明确命中一个或多个机制后才进入：

| 命中机制 | 修复方向 | 必须守住的语义 |
|---|---|---|
| 持锁持久化阻塞 | 缩小锁范围或减少同一业务边界内的冗余保存 | 不能让旧快照覆盖新状态；不能把未持久化结果提前宣布成功 |
| actor 相互等待 | 调整跨 actor 控制消息的投递与完成确认，消除循环等待 | 新旧 stream 切换仍需有明确顺序，不能“异步取消后不管” |
| sequence 等待无法退出 | 接通取消/终止后的等待释放，并明确异常返回 | 不能跳过缺失消息、乱序处理工具结果或提前返回假成功 |
| 迟到/重复结果误报 | 用稳定执行标识识别重复、迟到和真正未知结果 | 不丢合法结果、不重复写入父会话、不吞掉真实状态错误 |

### 3.4 验收标准

- 修复后子任务启动、工具执行、结果回传、父会话确认能完整贯通。
- 慢存储、取消、重复消息、迟到结果分别得到确定结果。
- 同一结果不重复提交，也不静默丢失。
- 大历史会话不会把其他控制消息无限期堵住。
- 协议拒绝、后端业务错误和本地传输超时能被清楚区分。

## 4. 阶段计划

| 阶段 | 目标 | 范围 | 验收 | 测试/证据 | 文档 | 回退 |
|---|---|---|---|---|---|---|
| P0 计划基线 | 固定问题、证据与分工 | 本计划、Todo | 计划可追踪、边界明确 | 代码锚点与日志证据已记录 | 本文件、`task/todo.md` | 删除本计划不影响代码 |
| P1 问题一验证 | 证明协议缺口与 Chat 路径可行性 | A1–A2 | RED 证据 + 两类探针结论 | 单测/契约测试 + 受控真实探针 | `evidence/issue1.md` | 不改运行配置；探针无副作用 |
| P2 问题一最小修复 | 消除同类 400 | A3 | 2.5 全部通过 | 回归测试 + fallback 链路验证 | 更新证据与计划状态 | 恢复原端点配置；保留测试 |
| P3 问题二诊断与复现 | 把未知缩小到具体阻塞机制 | B1–B2 | 诊断字段可持久化；至少一个复现或明确阴性证据 | 单测 + 隔离复现用例 | `evidence/issue2.md` | 仅诊断代码，可单独回退 |
| P4 问题二定向修复 | 修复已命中的阻塞机制 | B3 | 3.4 通过 | 复现用例转绿 + 相关包回归 | 更新证据与计划状态 | 按机制独立回退；不做大重构 |
| P5 全链路验收 | 证明业务链路恢复 | 两个工作流合并后 | 真实入口子任务完成并回传父会话 | 近真实/真实入口证据 | 过程记录与计划收口 | 保留上一可用版本 |

**推进顺序：** P1 -> P2 可与 P3 并行，但 P4 必须等 P3 的复现结论；P5 必须等两个工作流都达到可验收状态。并行仅限文件与运行状态不冲突的部分。

## 5. 分工与共享资源边界

### 5.1 主控 pane（`w5:p1`）

- 负责完整目标、设计判断、工单拆分、证据复核与最终验收。
- 不直接编辑源码、不执行实现性命令；只读检查代码、日志、测试输出和 diff。
- 对“修复方案是否成立”“是否需要扩大范围”“能否宣称完成”作最终判断。

### 5.2 WS-A 执行 pane

- 负责问题一的 A1–A3 验证与最小修复实现。
- 可修改：`internal/backend/agent/model/**`、相关测试；只读 `internal/backend/server/config/**` 与运行配置。
- 不修改：`internal/backend/forwarder/**`、`internal/mitm/**`、`internal/observability/**`、其他工作流文档。
- 证据写入：`docs/features/subagent-runtime-stability/evidence/issue1.md`。

### 5.3 WS-B 执行 pane

- 负责问题二的 B1–B3 诊断、复现与门禁后的定向修复。
- 可修改：`internal/backend/forwarder/**`、`internal/mitm/**`、`internal/observability/**`、相关测试。
- 不修改：`internal/backend/agent/model/**`、其他工作流文档。
- 证据写入：`docs/features/subagent-runtime-stability/evidence/issue2.md`。

### 5.4 共享边界

- 同一工作树并行；禁止提交、推送、重启运行中的 BYOK、修改真实会话数据或运行配置。
- 禁止修改 `docs/features/long-session-continuity/`。
- 新增依赖、跨工作流文件改动、需要真实凭据或生产环境时，停止并报告主控。
- 诊断字段必须遵守现有脱敏和白名单机制；不确定时先读契约与测试。

## 6. 追踪矩阵

G2/G3/G4 的长会话减负候选与独立验收标准见 [修订设计 D1–D5](design.md)。用户后续已授权实施D2；仓内兼容核查、AC-1及候选checkpoint自动化通过，当前切片 `verified-partial`（未安装）。AC-2未进入正式性能对照；AC-3后续真实CLI隔离验收中，路径B（注入ACK延迟后的本地历史恢复）通过，路径A（客户端快照到干净Host恢复）失败：客户端ACK后续请求仍无预取Blob正文，干净Host报缺失导入Blob；负对照通过。不能外推GUI/fork或安装版。设计门禁保留研究缺口，不把授权当作事实证明。详细实施/验收证据仅见 `evidence/metadata-write-path.md` §10–11、`evidence/bidi-tail-acceptance.md` §5.1、`evidence/real-cursor-recovery.md`。

后续只读核查确认：§19.3m 只承诺本机内容库可回退；A 的干净 Host 条件是客户端自足性取证，不是本机 fork 的回归判据。当前 GUI 静态证据与历史零预取样本一致，但未新增 GUI 运行样本；A 仍未通过，B 故障注入通过的结论不变。当次证据见 [GUI/fork](evidence/gui-fork-observation.md) 与 [Blob 读取契约](evidence/blob-read-contract.md)。

未完成缺口已登记台账，见 `task/todo.md`「未完成缺口台账（2026-12-10）」；构建/安装/发布由用户另行处理。v2.2.0 单会话的断线收尾与后续 HTTP 200 流提前结束另记 GAP-16/17（[现场证据](evidence/interrupted-resume-stream-decode.md)），不归入暂停追查的 GAP-05（60 秒/502）。

| 链路环节 | 目标锚点 | 设计/证据锚点 | 任务 | 预期证据 | 当前状态 |
|---|---|---|---|---|---|
| fallback 后模型继续执行 | G1 | §2；`openai.go:2299`、`:2315`、`:2075`；`router.go:487` | A1–A3 | 400 复现测试、两类探针、fallback 回归 | A 方案被配置校验证伪；B-lite 已实现并通过适配器/真实路由本地回归；已随 2026-12-09 构建安装运行；真实入口一次 Task 续轮成功，未触发 429 fallback；2026-12-09 近真实 router 验证 mock 429→官方 DeepSeek Responses 成功，工具历史 reasoning_text + function_call/output 回放证实；2026-12-09 真实 Cursor CLI 首次触发 429 fallback：2/2 真实 DeepSeek 调用成功，工具配对证实，但第三次调用被本地 mock 400 拦截，reasoning_text 回放未观察、最终 result 未成功；随后用户授权新增 2 次调用补证成功：mock 2×429→官方 DeepSeek 2/2 200，call1 thinking+Read，call2 出口 reasoning_items=1/reasoning_text_nonempty=1/function_call=1/function_output=1，result success 且输出含合成值，真实调用恰 2 次 |
| 本地 BidiAppend 不长时间卡住 | G2 | §3；`mitm/service.go:218` | B1–B3 | 诊断字段、复现用例与耗时证据 | B1/B2 验收；B3 已实现并通过定向/全包/-race；已安装运行；线上根因未闭合；2026-12-09 真实长会话诊断截至 07:19Z 采样 790 条 `bidi_stage_timing` 全部 >5s（p50 6.2s、p99 12.6s、最大 14.2s，>30s/60s 为 0），另有 2 次 `checkpoint_blob_timeout`；会话继续但延迟明显，不能宣称“不卡顿”；后续固定窗口诊断见 `evidence/bidi-latency.md`：715 个慢 append，actor 执行与 sequence 等待级联有证据，provider_event 内部慢点未拆分；checkpoint 共 3 次超时，见 `evidence/checkpoint-timeout.md`，不能外推线上 60s/502 |
| 子任务结果回传父会话 | G3 | §3；`checkpoint_memory.go:78`、`:129`；`actor.go:251`、`:1802` | B1–B3 | 慢存储/取消/重复消息用例、结果一致性断言 | B3 取消/顺序/重复回归通过；已安装运行；2026-12-09 真实 Cursor CLI 长会话 36 轮（本地 mock 上游）中 Task 子代理结果回传父会话一次，工具配对与历史增长无异常；2026-12-09 本地长会话压力测试（240 条目/200 在线/24 迟到/288 派发）验证 224 个唯一结果各恰好一次、无静默丢失、诊断字段可用；2026-12-09 真实 DeepSeek 子会话采样中 303/303 工具结果配对、另一会话 326 调用/325 结果（1 个在途 Shell）、无重复 ID；仍不代表真实流量下的迟到/重复结果验收 |
| 完整 Subagent 链路 | G4 | §4 P5 | P5 | 真实入口启动、执行、回传、确认 | 真实入口合成 Subagent 成功一次（2026-12-09）；2026-12-09 真实 Cursor CLI 长会话 36 轮（本地 mock）完成跨进程续接与 Task 子代理回传；真实 DeepSeek 429→fallback 已补证；结果一致性已有本地长会话压力证据（见 §7）；2026-12-09 真实运行实例（用户授权只读）观测到 2 个真实 DeepSeek `generalPurpose` 子会话、各 2 次自动压缩、4 次真实摘要调用完成、压缩后上下文约 243k→23–27k 并继续 602 次真实调用/0 模型错误；但 BidiAppend 5–14.2s、2 次 checkpoint blob timeout，语义目标保真、生产流量、自动压缩后的恢复/并发与线上 60s/502 仍未验收 |

模型输入等价回归（2026-12-10）已补：旧路径与新快路径经真实Run编译器产出的9条消息逐条逐序一致，无字段归一化，含反空比较器（`evidence/metadata-write-path.md` §12）。用户同意减负语义；GUI fork验收缺口保留，由用户自行在真实Cursor补充。

同机GUI fork后续正反对照在Phase 0被阻断，未执行功能验收：独立实例未接入本地mock，外层sandbox仍有真实控制面/扩展市场外联，且发送报认证错误。不能证明真实模型调用为0；禁止沿原隔离方式继续重试。env/auth缺口及安全边界偏差见 [本轮证据](evidence/same-host-gui-fork.md)。原有CLI结果不变，整体仍 `verified-partial`。

## 7. 证据与完成状态

- `evidence/issue1.md`：问题一代码锚点、RED 测试、探针记录、修复与回归。
- `evidence/issue2.md`：问题二诊断字段、复现用例、耗时分布、命中假设与修复验证。
- `evidence/real-cursor-recovery.md`：2026-12-10 WS-B真实Cursor CLI 2026.11.13-eacade1 + 隔离候选Host/mock验收；A失败（缺Blob正文），B故障注入恢复通过，工具副作用与持久结果各1。主控核对候选源码hash一致、原始请求布尔观测与timeout/skip事件；未重复执行客户端。mock累计16次，无真实模型调用，真实配置hash不变，临时进程已停止。仅构建隔离Host验收程序，未生成/安装生产应用；GUI/fork、RunSSE.Send失败注入及性能改善仍未验收。
- `evidence/long-session.md`：真实 Cursor CLI + 隔离 Host + 本地 mock 上游的 36 轮长会话运行稳定性验证；§9 为真实运行实例的 DeepSeek 长会话与自动压缩观测（只读元数据）。
- `evidence/bidi-latency.md`、`evidence/checkpoint-timeout.md`：本机 2026-12-09 定向诊断（日志 UTC 2026-12-10 06:09–07:30），分别覆盖 G2 的 actor/sequence 级联等待与 G3/G4 的 checkpoint 降级边界。固定窗口 715 个慢 append / 1,118 条阶段事件，仅为超过阈值样本；共 3 次 checkpoint timeout。产品代码未改；执行 pane 的新增 checkpoint 诊断测试及 11 个既有用例通过，主控核对测试断言与证据边界。已确认测试中的超时不删除已保存数据、下一轮可补齐；真实客户端快照接收、全量结果无丢失仍未证明。provider_event 内部慢点与线上 60s/502 根因未闭合，保持 verified-partial。
- 交付状态按 `planned -> contract-ready -> implemented-not-wired -> wired-not-verified -> verified-partial -> accepted` 推进；当前整体为 `verified-partial`：B-lite/B3 已安装运行，真实入口一次合成 Subagent 成功；429→fallback 已在真实客户端合成场景补证；长会话运行稳定性已在真实 CLI + 本地 mock 下验证 36 轮；结果一致性已有本地长会话压力证据；真实 DeepSeek 长会话与自动压缩已在运行实例观测（2 子会话/4 次真实摘要/602 次调用/0 模型错误），但语义目标保真、Bidi 延迟与 checkpoint timeout 影响、恢复/并发、生产流量与线上 60s/502 根因仍未验收。
- 2026-12-09 进展：A1 缺口断言与 A2 六次合成外部探针完成；初选 high 不是实际 400 来源，主控纠正并由 WS-A 复核，实际来源为 xhigh `7f0ef29ceb6128b9`。high 分别验证工具续轮及跨渠道历史，xhigh 以合并历史续轮验证两种形态，均 HTTP 200；没有非空 reasoning 样本，详见 `evidence/issue1.md`。本地 `FallbackAwareRouter → Router → OpenAIAdapter` 的 429→Chat 工具历史回放测试通过，模型包回归通过；**该测试只证明本地 mock 链，不代表真实服务恢复**。
- 2026-12-09 A3 实施结果：主控按计划备份后仅修改两个 DeepSeek 官方候选的 `openAIEndpoint` 与 fallback ID，热加载被 `providerFallback` 协议端点一致性校验拒绝（`config/types.go:749`）；随后立即用备份恢复配置并确认恢复为 `/v1/responses` 与旧 ChannelID。运行中的 BYOK 未重启。A 方案（单候选/双候选切 Chat）不成立，转 B-lite 验证。
- B1 诊断接线、真实临时 diagnostics JSONL 落盘、实际写入字节数、MITM `transport_error_kind` 已由主控验收。B2 接受为机制证据：慢存储持锁、跨 actor 同步取消窗口、真实 BidiAppend 取消后仍持 sequence ticket 均命中；昨日 60s/502 线上根因未闭合，不得写成已归因。B3 已实现并本地回归通过：run 取消前移到派发前、占位/空闲 stream 跳过互取消、BidiAppend 等待监听请求 ctx、cancel 命令先入队再按 ctx 有界等待、测试钩子改为 Service 实例原子指针；`go test`、`go test -race`、`go vet` 由执行端与主控复跑通过。已知残余：若旧 stream 已有排队 run 但 phase 仍为 Idle，可能被跳过取消而与后发 run 并存；需真实流量观测。
- B-lite 已实现并本地回归通过：仅 `api.deepseek.com` Responses 目标回放非空明文 `reasoning_text`；空串探针 400、非空合成文本 200；原文不 trim、去重 key 含轮次标识；适配器单测与真实 `FallbackAwareRouter → Router → OpenAIAdapter` 集成测试通过。已知残余：历史只有 OpenAI encrypted reasoning 或无非空明文时仍可能同类 400，昨日 9 次失败无法证明落在可覆盖集合；需 P5 真实入口验证或补充“历史消息 reasoning 长度”安全诊断。
- 2026-12-09 本地构建交付（用户选择：只构建产物，不安装）：既有 `task build` 会先 `clean:dist` 并触发 `install:frontend:deps`（`yarn install --frozen-lockfile`），不符合“不清理既有产物/不安装”约束，未采用；改用 `build/darwin/Taskfile.yml` 中既有的底层 `go build` 参数在独立新目录生成产物：
  - 命令：`env GOOS=darwin CGO_ENABLED=1 GOARCH=arm64 CGO_CFLAGS="-mmacosx-version-min=10.15" CGO_LDFLAGS="-mmacosx-version-min=10.15" MACOSX_DEPLOYMENT_TARGET=10.15 GOFLAGS=-mod=readonly GOPROXY=off go build -tags production -trimpath -buildvcs=false -ldflags="-w -s -X cursor/internal/buildinfo.Version=2.1.0" -o bin/local-build-20261209/cursor-byok .`，退出码 0。
  - 产物：`/Users/yaogj/works/ccspace/cursor-byok-main/bin/local-build-20261209/cursor-byok`，65,369,874 bytes，Mach-O 64-bit executable arm64（thin），SHA256 `d78c8a9cb31055136b6e35ebf1bc78f3df63d30d66284324fc072862a8a87a46`，Go 1.26.1，`-tags=production`、`-trimpath=true`，嵌入构建时已有的 `frontend/dist`。
  - 包含未提交工作树变更：是。构建直接使用当前工作树源码，包括已修改的 `internal/backend/agent/model/openai.go`、`internal/backend/forwarder/{actor,file_store,service,transcript_adapter}.go`、`internal/mitm/service.go`，以及未跟踪的非测试文件 `internal/backend/forwarder/stage_diagnostics.go`；`_test.go` 不进入二进制。
  - 安全静态检查：`file`、`lipo -info`、`shasum -a 256`、`go version -m`、嵌入路径字符串检查；未启动程序。既有 `bin/macos-arm64.dmg` 未覆盖（SHA256 `57da9eee...` 保持不变）；`git status` 无构建引入的新改动。未安装、未启动、未重启 BYOK、未做外部探针、未读写真实会话、未改用户配置、未 commit/push。整体仍 `verified-partial`，真实入口未验收。
- 2026-12-09 真实 Cursor Agent CLI 验证（429→fallback→官方 DeepSeek Responses，未达成最终成功）：真实 HOME 的 `cursor-agent`（2026.11.13-eacade1）经 `CURSOR_API_ENDPOINT=http://127.0.0.1:18190` 命中隔离 Host；probe 模型 `200eeb1603858bff`，primary 本地 mock 前两次 429，candidate 官方 DeepSeek 经本地代理硬封顶。`--list-models` 确认端点覆盖；agent 任务触发 3 次模型调用：前 2 次 mock 429→fallback→DeepSeek 200（代理 2/2 200），第 3 次被 mock 保护性 400 拦截。第 2 次出口请求含 `function_call=1`/`function_call_output=1`，但 `reasoning_items=0`（call1 无 reasoning；call2 的 reasoning 只可能由被拦截的 call3 回放）。CLI exit 1、无 result 事件、输出不含合成值。真实外部 DeepSeek 调用恰 2 次；mock 429 注入与 fallback 选中官方 DeepSeek 已证实，工具历史仅有配对证据、reasoning_text 回放未观察，最终成功未达成。副作用：`~/.cursor/cli-config.json` 被 CLI 自行更新（SHA256 `06705bba...`→`03e7eac4...`），未读取/未主动编辑；keychain 写入被拒绝；真实配置/应用/Cursor settings/PID 1365 未受影响。详见 `evidence/issue1.md`。
- 2026-12-09 真实 Cursor Agent CLI 补证（用户授权新增 2 次真实调用，已完成）：真实 HOME 的 `cursor-agent` 经 `CURSOR_API_ENDPOINT=http://127.0.0.1:18190` 命中隔离 Host；probe 模型 `7f709f71c7258fef`（xhigh Responses），primary 本地 mock 前两次 429，candidate 官方 DeepSeek 经本地代理硬封顶 2 次。合成 workspace 仅含 `answer-391.txt`（内容 `WS-A-REAL-429-OK-5C7E`），prompt 要求先在 thinking 中计算 17×23、再仅调用一次 Read、禁止 Glob/搜索/写文件、最后只输出文件内容。结果：mock 恰好 2 次 429（无第三次）；代理 2/2 转发且 `upstream_status=200`；第 2 次出口请求 `input_items=8`、`reasoning_items=1`、`reasoning_text_nonempty=1`、`function_calls=1`、`function_outputs=1`；call1 thinking 188 个增量/793 bytes（仅计数，未记录正文）+ Read 工具，call2 完成最终回答；CLI `subtype=success`、`is_error=false`、4258ms、输出含合成值；错误关键词均为 0，未发生 400。真实外部 DeepSeek 调用恰 2 次。该次补齐了**真实 Cursor 客户端 reasoning_text 回放 + 最终成功**（合成 2 调用场景），仍不代表生产流量、长会话或子代理结果回传。副作用：`~/.cursor/cli-config.json` 被 CLI 自行更新（`03e7eac4...`→`a03d6a56...`），变更路径 `.model.modelId`/`.model.displayModelId`/`.model.displayName`/`.model.displayNameShort`/`.selectedModel.modelId`、新增 `.modelParameters.7f709f71c7258fef`、`modelSelectionHistory` 9→10，`authInfo` 未变；未恢复/覆盖。真实配置/应用/Cursor settings/PID 1365 未受影响；chat 目录按要求未删除。详见 `evidence/issue1.md`。
- 2026-12-09 近真实 router 验证（429→fallback→官方 DeepSeek Responses）：真实 `FallbackAwareRouter → Router → OpenAIAdapter` + 临时配置副本；primary 本地 mock 前两次 429，candidate 官方 DeepSeek（`deepseek-flash`、xhigh、`/v1/responses`）经本地出口代理硬封顶 2 次真实转发。结果：mock 2/2 429；代理 2/2 `upstream_status=200`；turn1 真实工具调用（thinking 88 bytes）；turn2 请求含 `reasoning_items=1`、`reasoning_text_nonempty=1`、`function_call=1`、`function_call_output=1`，最终 `completed` 且无错误，外部调用恰好 2 次。该证据为近真实 router harness，**不是 Cursor 客户端真实入口**，也不代表生产运行实例已恢复；真实配置/应用哈希与 PID 79154 未受影响。详见 `evidence/issue1.md`。
- 2026-12-09 长会话运行稳定性验证（真实 Cursor CLI + 隔离 Host + 本地 mock 上游）：真实 HOME 的 `cursor-agent` 经 `CURSOR_API_ENDPOINT=http://127.0.0.1:18190` 命中隔离 Host，probe `long-probe-83e4034e`（ChannelID `646b82965bcc02b1`，xhigh Responses），上游为本地 mock `18200`，零外部模型调用。36 轮（T01 新建会话，T02–T36 全部 `--resume 05ff3d5e-...` 跨进程续接）全部 `exit=0`/`subtype=success`/`is_error=false`，每轮期望 token 恰 1 次、无重复或缺失；总耗时 63,306 ms，最大 2,655 ms（T24），无 30 s 超时。12 个工具轮（每 3 轮一次）`started`/`completed` 全部配对；T12 `Task`/`generalPurpose` 触发父调用→子代理独立请求→结果回父→父续轮，子代理 token 在父续轮请求中可见；T24/T36 请求仍携带 T01 token，历史 `input_items` 5→239、请求体 38,874→116,582 bytes，未出现 `aux` 压缩/摘要请求。mock 共 49 次请求（上限 100），`provider_response` 49/49 `completed`，模型路径无 4xx/5xx、无 `backend_unavailable`/`timed_out`/`pending exec not found`；12 条 `pending_exec_observation` 均为代码内明确容忍的 `ignored_stale_control`（stream_close 幂等噪声，`service.go:1295`、`:3742`），未进入 `missing_control`。Host 辅助路由 `GetDefaultModelForCli` 502 × 37、`ListMarketplaces`/`GetDeploymentIntegrationAvailability` 404 × 36，均为隔离 Host 未实现的 CLI 原生控制面能力，不属于模型路径。本次未产生 `bidi_stage_timing`/`actor_command_timing` 字段，actor/阶段耗时不可得；mock 未产生 reasoning item，本次不验证 reasoning 回放。副作用：`~/.cursor/cli-config.json` 被 CLI 自行更新 `a03d6a56...`→`d03791da...`，变更 8 个路径（模型选择、`modelParameters.646b82965bcc02b1`、`modelSelectionHistory` 10→11、`privacyCache.updatedAt`），`authInfo` 未变，未恢复；36 轮均有 keychain 保存失败提示但 CLI 继续；真实配置/应用/settings/`agent-cli-state`/PID 1365 未变；探针测试文件、Host、mock、worker 与临时 project 目录已清理，chat 目录按要求保留。该证据只代表真实客户端 + 本地 mock 的长会话稳定性，不代表真实 DeepSeek、生产流量、自动压缩或迟到/重复结果处理。详见 `evidence/long-session.md`。
- 2026-12-09 真实 DeepSeek 长会话与自动压缩观测（用户授权只读 Cursor DB/BYOK 日志；仅元数据，不读正文）：真实运行实例两个 `generalPurpose` 子会话 `daca4cc7-...`、`fb7f6d9c-...`（Cursor `isSubagent=1`，模型 `7f0ef29ceb6128b9`，`deepseek-flash-kq`，`/v1/responses`）。各发生 2 次自动压缩（`trigger=auto`、`request_source=current_turn_compaction`、窗口 270,000、reserve 27,000、触发点约 243k–247k）：4 次摘要调用全部为真实 DeepSeek Responses，输入 9,541–14,220 / 输出 1,370–1,818 tokens，7,073–8,730 ms，`completed`、无错误；压缩布局 prefix/tail 正常推进（0→492→1077、0→582→1429），`preserve_current_turn_inputs=true`，摘要 3,969–5,441 chars。压缩后首批普通调用 `prompt_tokens_total` 降至 23,036/26,546（daca）与 23,581/23,672（fb7f），随后继续增长；两会话合计 602 次真实 DeepSeek 调用、0 error（4 次摘要 completed，598 次 tool_calls），p95 约 12.7/13.1 s，最大 46.2 s（输出 8,134 tokens，无错误）。工具结果：daca 303/303 配对、fb7f 326 调用/325 结果（采样时 1 个在途 Shell），无重复 ID。降级：截至 07:19Z 采样 790 条 `bidi_stage_timing` 全部 >5 s（p50 6.2 s、p99 12.6 s、最大 14.2 s，>30/60 s 为 0）；`actor_command_timing` 最大 10.1 s；`session_store_io` 3.67 MB / 4.3 s；06:30 两个会话各 1 次 `checkpoint_blob_timeout`（missing 1、ack unmatched）。未出现 502/60 s 或 `backend_unavailable`/`timed_out`/`pending exec not found`；06:09 启动阶段 6 次 525/404 属控制面。整体仍 `verified-partial`：压缩后的语义目标保真、真实最终任务、恢复/fork、并发、Bidi 延迟/checkpoint 影响与线上 60s/502 根因未验收。详见 `evidence/long-session.md` §9。
- 2026-12-09 历史 reasoning 长度安全诊断已实现（用户选择先补诊断）：`provider_fallback_attempt` 事件新增 `history_messages`、`history_assistant_messages`、`history_plain_reasoning_messages`、`history_plain_reasoning_bytes`、`history_plain_reasoning_max_bytes`，仅含计数与字节长度；统计口径与 B-lite 一致（assistant `ReasoningContent` 经 TrimSpace 非空才计入）。单元测试与真实 429→fallback 链事件断言通过，model 包回归与 `go vet` 通过；详细证据见 `evidence/issue1.md`。该诊断只对后续事件生效，无法回溯昨日 9 次失败；现有 `bin/local-build-20261209/cursor-byok`（20:37 安装）不包含该改动；2026-12-09 21:23 语言切换安装的构建已包含，可进行真实观测（仍需真实流量）。
- 2026-12-09 20:37 用户确认更新运行实例（覆盖此前“只构建不安装”选择）：完整备份 `/Applications/cursor-byok.app` 到 `/Applications/cursor-byok.app.bak-20261209-203714`；SIGTERM 停止旧 PID 83616（7 条已建立连接中断）；替换 `Contents/MacOS/cursor-byok`，ad-hoc 重签并通过 `codesign --verify --deep --strict`；新 PID 79154 启动，监听 `127.0.0.1:18080`/`18090`。已安装二进制签名后 SHA256 `be87fb7b4229048b4c9676a7c74568a17f06cac4cb1723e67e34d7ce3c2d23bc`（构建产物 `d78c8a9c...` 因重签改写签名而不同）。配置文件与会话历史未改动；未 commit/push。
- 2026-12-09 20:40 真实入口合成验证（Cursor Agent CLI → BYOK `127.0.0.1:18090`，模型 `deepseek-flash-kq [BYOK] XHigh`，session `3431ebca-e837-4344-a2dd-7383a1d25fa9`，request `7c93424f-e35f-4a21-a464-00df6810cd7c`）：隔离工作区仅含 `answer.txt`；父代理发起 Task/Subagent（`generalPurpose`，model `7f0ef29ceb6128b9`，mode `TASK_MODE_AGENT`），子代理返回 `SUBAGENT_OK_42`，Task result `success`、`isBackground=false`、agentId `1b2f7b36-ab52-4b08-b0bf-b9b17a191f7e`；整体 result `success`，`is_error=false`，耗时 5.288s，usage output 27 tokens / cacheRead 9088；输出中 `reasoning_text`、`invalid_request_error`、`400`、`429`、`backend_unavailable`、`timed_out` 计数均为 0。该次证明“DeepSeek Responses + thinking + Task 工具调用后继续生成”真实链路成功一次；未触发 429/fallback，不能证明 B-lite 的 429→官方 DeepSeek 分支；未覆盖长会话、结果重复/丢失与 60s/502。
- 2026-12-09 21:23 语言切换安装（用户授权）：构建 `bin/local-build-20261209-lang/cursor-byok`（构建 SHA256 `28a14cce...`，含当前工作树 B3 与 reasoning 诊断），完整备份 `/Applications/cursor-byok.app.bak-20261209-212252-lang`，PID 79154 → 1365，监听 18080/18090，安装后 SHA256 `dc76d691...`。该安装不改变本工作流验证结论；真实 Cursor 入口 429→fallback 仍未验收。
- 2026-12-09 长会话/结果一致性本地压力审计（不修改产品代码）：新增唯一测试 `internal/backend/forwarder/long_session_result_consistency_test.go`，使用 240 条合成历史条目、200 个在线 subagent run、24 个迟到 run，共 288 次派发（含 40 个在线重复、24 个迟到重复）。结果：224 个唯一结果各恰好 1 条 `tool_result`，无重复/无静默丢失；所有 run 进入终态且 `result.json` 完整；`bidi_stage_timing`、`actor_command_timing`、`session_store_io`、`pending_exec_observation` 在长会话负载下可用且字段未越白名单。非 `-race` 测试 22.70s（在线唯一批最大 19.12s），`-race` 163.83s（最大 2m25.27s，无 DATA RACE）；定向相关测试合集 28.553s；`go vet ./internal/backend/forwarder` 通过。该证据只代表本地 file store 压力，不代表真实 Cursor 长会话或生产流量；`transport_error_kind` 属 MITM 跨层，未由本测试覆盖；大规模结果突发下延迟随会话规模增长，已记录为风险而非缺陷。详见 `evidence/issue2.md`「长会话/结果一致性覆盖审计」。
- 当前整体为 `verified-partial`：B-lite/B3 已安装运行，真实入口合成 Subagent 成功一次；429→fallback 已在真实客户端合成场景补证；长会话运行稳定性已在真实 CLI + 本地 mock 下验证 36 轮；结果一致性已有本地长会话压力证据（240 条目/200 在线/24 迟到/288 派发）；但真实 DeepSeek 长会话、自动压缩、真实流量下的结果一致性、生产流量与线上 60s/502 根因仍未验收；21:23 安装的构建已包含 19:07 后新增诊断，验证结论不变。
- 2026-12-10 流截断错误提示修正（WS-A，`internal/backend/forwarder/service.go` + 2 个测试文件）：真实故障 `HTTP 200 + 14 bytes + EOF` 的终态详情原为 `stream_decode (no HTTP status)`，与 `additionalInfo.http_status=200` 矛盾。新增受限补全：仅当错误自身无 HTTP 状态、终态统计为数字状态且分类为 `stream_decode` 时输出 `stream_decode (HTTP 200; response stream incomplete)`；`closeStreamWithProviderError` 与 `failStream` 两处均取终态统计，其余分类文案不变，不泄露正文。主控复跑定向组 PASS（0.551s），WS-A 包级 117.168s PASS；运行实例未重建，生产未生效。证据 `evidence/stream-error-detail-fix.md`。相关缺口 GAP-17 的“文案误导”部分在代码层收紧，端到端待安装后验证。
- 2026-12-10 安全重试只读分析（WS-B，`evidence/safe-stream-retry-analysis.md`）：现场三层恢复（低层 body 重发、适配器零事件恢复、渠道 fallback）均因“已见原始字节”阻断；最小落点为适配器 `runStreamWithZeroEventRecovery` 在零模型事件 + 有字节时发一次全新请求（同一输入快照、新 scanner、最多一次、不切渠道、不 continuation），前提是新增“实际请求不含 provider 托管工具（Responses `image_generation`）”门禁；HTTP 200 后上游已计费不可证。`Design Readiness=not-ready`，待用户决定是否启用自动重发、是否设更短恢复时限（选项 A/B/C）。未实现、未启用。
- 2026-12-10 选项 A 实现与加固（用户选 A，WS-A 实施、WS-B 独立复核）：`runStreamWithZeroEventRecovery` 在“零模型事件 + 可恢复截断”基础上，允许有原始字节时用同一 `StreamRequest` 再发一次全新请求，条件是最后一次 HTTP 为 2xx、未恢复过、HTTP 预算未耗尽、无 provider 托管工具/未知 output item。WS-B 复核发现 extra params 注入、Anthropic server tool、L1 零字节重发、响应侧未知 item、pre 字段后写覆盖等绕过面；加固后按**最终序列化请求体**判定（OpenAI Chat/Responses、Anthropic 三条链），L1/L2 共用同一事实，响应侧未知 item 置 `hosted_item_observed`，pre 字段 first-writer-wins。主控复跑 model/forwarder 相关组 PASS，并补测 debug recorder 白名单。可声称范围仅限三条适配器链 L1/L2 同渠道重发的离线合成门禁（`verified-partial`）；不能声称托管工具绝不第二次执行（零字节 hosted 抑制后 fallback 仍可切渠道，GAP-18）、生产已验证或整链 accepted。证据 `evidence/zero-output-recovery-implementation.md`、`evidence/zero-output-recovery-hardening.md`、`evidence/zero-output-recovery-review.md`。
- 2026-12-09 的安装/重启是用户当次明确授权的一次性操作；后续安装、重启、发布仍需新的明确授权。保持不读写真实会话、不提交。
- 任何“已修复”声明必须对应同层证据：单测不能证明真实 DeepSeek 兼容；隔离复现不能证明真实 Cursor 入口；`backend_unavailable` 减少不能证明结果不丢失。

## 8. 停止与升级条件

执行 pane 遇到以下任一情况必须停止受影响操作并报告，不得自行扩大范围：

- 需要修改运行中的 BYOK 配置、重启服务或使用真实会话/业务数据。
- 需要真实 API 调用超出“合成内容、最小 token、2–3 次”的探针上限。
- 发现根因与已确认事实冲突，或复现用例无法稳定建立。
- 修复必须跨出本工作流允许路径，或需要新增依赖/大重构。
- 诊断字段可能泄露提示词、工具正文、密钥或业务文本。
- 其他工作流正在修改同一文件或共享状态。

## 9. 未决问题

| 问题 | 影响 | 处理 |
|---|---|---|
| DeepSeek Chat 是否接受跨渠道历史（无原生 reasoning） | 决定方案 A 是否成立 | A2 受控探针，未通过则停止 A |
| BidiAppend 卡点具体在哪一层 | 决定 P4 修复范围 | B1/B2 诊断与复现，未命中不修 |
| `pending exec not found` 是普通结果还是控制消息 | 决定结果一致性处理 | B1 分类记录 + B2 复现 |
| 真实 Cursor Subagent 全链路如何验收 | 决定 P5 证据强度 | 两个工作流修复后，由主控组织真实入口验收 |

## 10. 版本记录

- v0.4（2026-12-09）：Cursor Agent CLI 经 BYOK 真实入口完成一次合成 Subagent（Task/`generalPurpose`，模型 `deepseek-flash-kq [BYOK] XHigh`，结果 `SUBAGENT_OK_42`，5.288s，无 400/429/`backend_unavailable`）；状态由 `wired-not-verified` 调整为 `verified-partial`。未触发 429 fallback，未覆盖长会话、结果一致性与 60s/502。
- v0.3（2026-12-09）：用户确认将 19:07 构建安装到 `/Applications/cursor-byok.app` 并重启（先完整备份、重签、校验，新 PID 79154）；状态由 `verified-partial` 调整为 `wired-not-verified`。该构建包含 B-lite/B3，不含随后新增的历史 reasoning 长度诊断；真实入口、真实结果回传与线上根因仍未验收。
- v0.2（2026-12-09）：A3 单候选/双候选切 Chat 被 `providerFallback` 协议端点一致性校验证伪，配置尝试后已回滚；新增 B-lite 明文 `reasoning_text` 回放并完成适配器/真实路由本地回归。B1/B2 验收，B3 完成实现与本地测试；整体仍 `verified-partial`，线上根因与真实入口未闭合。
- v0.1（2026-12-09）：初始计划。记录问题一协议缺口、问题二现象与三假设，确定 A/B 两个执行工作流、阶段门禁和证据边界。
