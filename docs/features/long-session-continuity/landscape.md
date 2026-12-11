# 外部方案核实：长会话记忆、压缩与任务接力

调研日期 2026-12-03/04 UTC。方法：只读抓取官方文档、论文与 GitHub 页面/API；未安装或运行 agentmemory，未做真实 CLI 长任务实验。星数、版本、日期均为抓取时页面值。本文保留当时的调研及方案判断，不单独构成实施方案。原文关于确认账本、确认入口和三张表的建议已被 [当前设计 D8](design.md#d8-静默接力与发布默认值) 取代；静默接力是否需要独立持久状态，仍待取证。不引入 Beads 或独立记忆进程的决定不变。

## 1. 结论先行

- **agentmemory 有参考价值，但不是可直接接入的答案。** 它是面向编码 Agent 的本地优先记忆服务器，成熟度和文档都不错；但它解决的是“跨会话记住发生过什么”，不是“在多次压缩中保住用户确认的目标、验收和授权”。
- 外部方案共同指向一条分工：**摘要续对话，外置状态续任务，运行证据判完成。** 三者不能互相替代。
- 值得吸收的机制：pinned slots、版本链/失效不删除、actions + crystals、预算化检索、离线幂等回放。
- 应拒绝的机制：全量捕获每条 prompt/tool call、按相似度自动覆盖目标、把向量检索当默认、引入独立记忆服务作为权威源。
- 最大新增风险是 **memory poisoning**：记忆卡是数据，不是指令；外部项目普遍没有强防御，我们必须自己加边界。

## 2. agentmemory 核实

**身份。** `rohitg00/agentmemory`，Apache-2.0，2026-02-25 创建；抓取时 30,755 stars、2,752 forks、826 commits；最新 release `v0.9.34`（2026-11-28），最近提交 `da093fa`（2026-11-30）。定位是“persistent memory for AI coding agents”，本地 server + hooks/MCP/REST，默认 loopback `3111`，viewer `3113`，数据默认在用户目录而非仓库。

**它是什么 / 不是什么。** 它记录 Agent 会话并让后续会话检索；一条共享 server 可供 Claude Code、Codex、Cursor、Gemini CLI、OpenCode 等接入。它不是 harness 的压缩器：不替代模型上下文窗口，也不决定某次请求保留哪些历史；它在 session start 注入一块记忆，并靠 hooks 捕获事件。

**数据模型（文档明确列出）：**

| 类型 | 内容 | 生命周期/注入 |
|---|---|---|
| Observations | 每条 prompt 与 tool call | hooks 自动捕获；原始事件会被 retention 清理 |
| Memories | 持久事实/决定 | 可手动保存或由 LLM 蒸馏；被 supersede 后退出索引 |
| Lessons | 应反复应用的规则 | 置信度随强化上升、未使用按周衰减；召回按 relevance×confidence×recency |
| Procedures | 至少跨两次会话复现的流程 | 仅 consolidation 生成，需 LLM |
| Actions | Agent 创建/完成的工作项 | 有依赖、frontier、lease、checkpoint；完成才可结晶 |
| Crystals | 已完成工作的摘要（叙述、结果、文件、教训） | 只从 `done` actions 生成；比原始 observation 活得久 |
| Slots | 小型、限长的文本块（persona、project context 等） | 默认关闭；`AGENTMEMORY_SLOTS=true`；session start 最先注入 |

源码里另有 working / episodic / semantic / procedural 四层：working 是工具观察，episodic 是会话摘要，semantic 是带置信度/来源/强度的事实，procedural 是带触发条件/步骤/频次的过程；后两层由 consolidation 提炼并衰减。文档的“对象类型”和源码的“记忆层级”是两套视角，不应混成一套字段。

**源码核对后的重要修正：** ① session start 注入默认**关闭**；启用后 Cursor 收到 `additional_context`，预算默认 2,000，但打包按近期摘要/重要观察选块，不等于每次混合搜索。② Actions 的 `status` 是直接赋值，未见“用户确认目标 + 验收证据”绑定为完成条件。③ 所谓冲突处理包含 TTL 和词集相似度 >0.9 时淘汰较旧者，不是判真伪。④ 默认存储在用户数据目录的 `state_store.db`（可选 Redis），文档明确“An accepted write is not necessarily on disk yet”。⑤ 官方基准是 BM25 完整来源 recall@5 84.7%，但小型编码样本 14/15、grep 15/15，且“do not exercise the daemon”，不能当接力验收。

**写路径。** Hooks/MCP 把事件发到 `POST /agentmemory/observe`；先做 secret scrubber，再做合成压缩（无 LLM）或 LLM 蒸馏；BM25 索引立即更新，向量索引只在有 embedding 时更新；失败时 hook 写本地 offline spool，下次启动重放，事件 ID 幂等。Session 结束后触发 summarize/consolidate，生成 facts、procedures、crystals，并做 decay sweep。

**读路径。** `mem::context` 在 session start 按固定顺序组装：pinned slots → project profile → 最多 10 条 lessons（项目级优先）→ 最近 session 摘要；总预算 `TOKEN_BUDGET` 默认 **2000**，装不下的块**整块丢弃，不截断**。搜索是 BM25 + vector + graph 的组合，按流归一化并做 session diversity cap。

**版本与冲突。** 相似的新 memory 会 supersede 旧记录：新版成为 v2 并链接 v1；被 supersede 的版本退出搜索索引，但版本链仍保存在存储中。Actions 的 `done` 会解除依赖；crystals 只读 `done`/`cancelled` 的 actions。注意：这是**相似度驱动的自动覆盖**，适合事实/偏好，不适合用户目标或授权。

**跨 Agent 与治理。** 一个 server、一个共享 secret；写入按 project 与 `agentId` 归属，默认共享；所谓 `isolated` 是可覆盖的检索过滤，**不是租户权限**。团队模式通过 HTTPS server 共享。官方安全页明确：共享同一实例凭据的客户端**没有独立权限**；scrubber 覆盖 API key、bearer token、PEM、URL 内凭据，但“pattern matching does not anonymize all personal or confidential information”；**没有文档化的 prompt-injection / memory-poisoning 防御**；只有显式 team share 被审计。Cursor 集成有桌面插件指南，但未实测 Cursor CLI + 本地 BYOK 路径。

**判断。** 它的 slots、actions、crystals、supersede chain、2000-token 预算、整块丢弃、offline spool 都是经过产品化的好机制；但它的权威模型是“Agent 可写、相似度可覆盖”，与我们要的“用户确认、旧版失效但可查、Agent 不能自批”相反。因此**借机制，不接依赖**。

**可复核来源：** [仓库与身份](https://github.com/rohitg00/agentmemory)、[v0.9.34 启动 hook](https://github.com/rohitg00/agentmemory/blob/v0.9.34/src/hooks/session-start.ts)、[actions 写入](https://github.com/rohitg00/agentmemory/blob/v0.9.34/src/functions/actions.ts)、[auto-forget](https://github.com/rohitg00/agentmemory/blob/v0.9.34/src/functions/auto-forget.ts)、[状态存储与持久性](https://github.com/rohitg00/agentmemory/blob/main/docs/reliability/state-storage.md)、[官方召回基准](https://github.com/rohitg00/agentmemory/blob/main/docs/benchmarks/2026-10-28-retrieval-evaluation.md)、[Cursor 集成](https://github.com/rohitg00/agentmemory/tree/main/integrations/cursor)。`main` 链接可能随上游变化，版本化源码链接优先。

## 3. Harness 对照

以下区分产品文档、源码与适用入口；支持某项机制不等于证明长任务行为可靠。表内源码为调研时版本，不推定本机已安装同版。

| Harness | 已核实的压缩与恢复 | 独立状态 / 记忆 | 对本项目的启示与边界 |
|---|---|---|---|
| **Claude Code** | [官方上下文文档](https://code.claude.com/docs/en/context-window)：自动压缩及 `/compact`；历史改为结构化摘要。压缩后从磁盘重新注入根规则、自动记忆与 Plan Mode 计划；最多回读 5 个文件，超过 5,000 tokens 的文件只给路径引用；先前 hook 内容通常被摘要化，`SessionStart(compact)` 可再注入 | [记忆文档](https://code.claude.com/docs/en/memory)：用户维护项目规则，Agent 维护自动记忆；二者不等于当次任务审批 | **计划从磁盘恢复，而不是只靠摘要**。但文件选择、上限和规则重载不保证所有早期约束或文档正文完整；不同于本项目的 Cursor BYOK 路径 |
| **Codex CLI** | [本地压缩源码](https://github.com/openai/codex/blob/8e5955ebab2f6a9d8a7d531cd2791d478d44b5ac/codex-rs/core/src/compact.rs)：摘要与选留用户消息，压缩输入超限时移除最旧历史项；远端压缩细则未核实 | [目标存储源码](https://github.com/openai/codex/blob/8e5955ebab2f6a9d8a7d531cd2791d478d44b5ac/codex-rs/state/src/runtime/goals.rs)：独立 `thread_goals` 表，含 objective、status、预算与用量；`expected_goal_id` 检查旧目标更新 | **已存在独立目标存储**，不能说所有 harness 都只靠摘要。这里未证明目标只能由用户写、每次模型输入如何呈现，或完整验收绑定 |
| **Cursor / CLI** | [官方发布说明](https://cursor.com/docs/release-notes)：CLI 有 `/summarize` 与后台摘要；IDE 3.24 称触顶续跑时逐字保留最新请求。CLI 阈值、保留策略是否同 IDE 未核实 | [官方实践文章](https://cursor.com/blog/agent-best-practices)：IDE 计划可保存到 `.cursor/plans/`；CLI 同等行为未核实。CLI 发布说明另称支持 prompt hooks，但不能据此推定有压缩 hook | 本机 CLI `2026.11.13-eacade1` 已核版本；不能把后续版本或 IDE 能力当本机实证。部分 CLI 文档跳转异常，**以本地 forwarder 代码和真实请求取证为准** |
| **Gemini CLI** | [配置](https://geminicli.com/docs/reference/configuration/)及[命令](https://geminicli.com/docs/reference/commands)：按上下文比例触发，默认 0.5，支持 `/compress`；[源码](https://github.com/google-gemini/gemini-cli/blob/d2d10b90a3213704c77c31b58cbb5669cfdadecd/packages/core/src/context/chatCompressionService.ts)生成 `state_snapshot` 并保留近期约 30% | [Plan Mode](https://geminicli.com/docs/cli/plan-mode/)写 Markdown 计划；[记忆工具](https://geminicli.com/docs/tools/memory)维护 Markdown；[PreCompress](https://geminicli.com/docs/hooks/reference)可记录状态，不能修改压缩本身 | 文件状态与历史摘要分离。保留尾段不能自动保证旧目标或精确证据仍有效；provider 溢出恢复未核实 |
| **Aider** | [选项](https://aider.chat/docs/config/options.html)控制历史 token 软阈值；[源码](https://github.com/Aider-AI/aider/blob/main/aider/history.py)用 `summary + tail`，必要时再压 | 可恢复聊天历史、加载[约定文件](https://aider.chat/docs/usage/conventions.html)；[repo map](https://aider.chat/docs/repomap.html)帮助定位代码，不是任务账本 | repo map 类索引解决“去哪找”，不解决“哪版目标有效”；独立任务权威及完成门禁未核实 |
| **OpenHands** | [SDK condenser](https://docs.openhands.dev/sdk/guides/context-condenser)：超过配置大小后保留开头与近期事件，中段替换为 LLM 摘要；旧 CLI 另有 `/condense` | [task tracker 源码](https://github.com/OpenHands/software-agent-sdk/blob/083399c021bb5f50f06d3383b149ed676a71a025/openhands-tools/openhands/tools/task_tracker/definition.py)保存 `TASKS.json`；[持久记忆](https://docs.openhands.dev/sdk/guides/persistent-memory)可选且默认关闭，由 Agent 维护文件 | 支持“任务外置 + 摘要历史”的分层方向；SDK 能力不能直接外推到所有 OpenHands CLI 版本 |

**据此修正原判断：** 外置计划和目标并非本方案独创，也不能把其他 harness 描述成“只有摘要”。当前值得验证的差异是：在我们实际的 Cursor CLI → BYOK 请求链上，是否能让有效目标、证据版本和来源在压缩后稳定可见；不是再造一个通用记忆平台。

## 4. 记忆层项目对照

| 项目 | 抓取时活跃度 | 核心机制 | 对任务接力的启示 |
|---|---|---|---|
| **Mem0** | 70,029 stars，Apache-2.0，push 2026-11-27 | 存蒸馏后的事实而非逐字对话；LLM 四步抽取（查重、抽事实、去重+embedding、实体）；**默认叠加**，新事实可与旧事实共存，UPDATE/DELETE 只在应用显式调用时发生；scope 为 `user_id`/`agent_id`/`run_id`；SQL 为真源 + 向量 + 实体；检索融合语义/关键词/实体/时间 | 目标/授权不应靠“新事实自动覆盖旧事实”；显式失效比自动相似合并安全。事实可以叠加，权威不能。 |
| **Letta / MemGPT** | 25,641 stars，Apache-2.0，push 2026-10-18 | 经典 API 用 core memory blocks：常驻上下文，含 `label`/`description`/`value`/`limit`；默认 Agent 可写，`read_only:true` 可锁；多个 Agent 可共享同一 block；并发写为 last-write-wins。Letta Code 另用 Git 记忆文件 | 采用“常驻、限长、只读权威块”；必须加修订号/回执，避免 last-write-wins 覆盖用户确认。 |
| **Zep / Graphiti** | 33,293 stars，Apache-2.0，push 2026-12-04 | 每个事实带 validity window（何时为真、何时被取代）；双时间轴（事件时间 vs 系统记录时间）；矛盾时旧事实“失效不删除”，仍可查询；episodes 保留来源 | 任务修订和证据卡采用“失效不删除 + 可查历史”；旧目标标 `superseded`，不物理删除。 |
| **LangMem** | 1,808 stars，MIT，push 2026-11-16 | 区分 hot-path（对话中立即写，增加延迟）与 background（会话结束后提炼）；语义记忆分 collections（可检索知识）与 profiles（当前状态单文档）；另有 episodic/procedural；层级 namespace | 用户确认走 hot path（不能延迟/丢），证据提炼可走 background；当前任务用 profile 式单文档，而不是一堆碎片。 |
| **Cognee** | 33,829 stars，Apache-2.0，push 2026-12-03 | 知识图谱 + 向量 + 代码索引；`remember`/`recall`/`improve`/`forget`；session 知识可桥接进图；没有任务进度/计划状态 | 知识记忆 ≠ 任务状态；不要把“记住了代码结构”当成“知道做到哪”。 |
| **TencentDB-Agent-Memory** | 31,336 stars，MIT（README；GitHub API 标 NOASSERTION），push 2026-12-04 | 四层：L0 原始对话、L1 原子事实/约束、L2 场景知识、L3 画像；Skill（版本、触发边界、步骤、验证规则）、Wiki、CodeGraph；Memory Proxy 以 base URL 注入；ACL：private/team/restricted/agent，默认 private；三服务 + Node 22 + 两组 LLM 参数 | 分层和 ACL 可借鉴；proxy 注入与 BYOK 架构同形；但三服务/双 LLM 参数对当前范围过重，不接依赖。 |

**共同点与证据边界。** 这些项目主要解决“记什么、怎么检索、怎么失效”，其中 agentmemory 和 TencentDB 还有 actions/tasks/skills。Letta 的只读块等机制可以承载受保护状态，因此不能断言它们无法实现用户权威；但本次未核实任何一个在我们的实际链路上默认提供“用户确认 → 修订绑定 → 压缩后恢复 → 同对象证据验收”的完整合同。我们的候选设计要求：**目标语义只接受可核验的用户确认，Agent 只能附证据和执行进度；证据卡必须带来源与信任级别；每次模型调用从有效状态重建，而不是只依赖 session start 注入。** 这些是待验证的设计要求，不是已证明优于外部项目的结果。

## 5. 长任务外部状态模式

### 5.1 Anthropic 的长任务 harness

官方文章 [Effective harnesses for long-running agents](https://www.anthropic.com/engineering/effective-harnesses-for-long-running-agents) 把工作拆成 initializer 与 coding agent：首次会话建立 `init.sh`、`claude-progress.txt`、初始 git commit 和一份 200+ 项的 feature list（JSON，初始 `passes:false`）；后续每轮先跑 `pwd`、读 git log 与 progress、启动服务并做冒烟验证，再从清单里挑“最高优先级且未完成”的一项。关键设计目标是让新上下文“quickly understand the state of work”。作者明确说选 JSON 是因为模型**更不容易**像改 Markdown 那样乱改 JSON；并禁止删除/修改测试来“过关”。这直接支持：任务状态应是机器可校验的 JSON，进度日志与任务清单分开，git/证据是交接的一部分。

### 5.2 OpenAI 的 durable project memory

[Run long-horizon tasks with Codex](https://developers.openai.com/blog/run-long-horizon-tasks-with-codex) 记录了一套四文件做法：`documentation.md` 是“shared memory and audit log”，记录里程碑状态、决定、运行/演示命令和未决问题；`plans.md` 把目标拆成“一个 loop 能完成的里程碑”，每个里程碑带验收标准和验证命令，并规定“验证失败先修再走”；`implement.md` 是 runbook，明确 plan 是 source of truth、改动不得扩 scope。成功标准不是“能编译”，而是“符合 spec 且真的工作”。

### 5.3 Spec Kit 与验收清单

[GitHub Spec Kit](https://github.github.io/spec-kit/quickstart.html) 把 `spec.md`、`plan.md`、`tasks.md` 分阶段生成；评审者勾需求清单，但文档明确勾选**不代表实现完成**。可借鉴的是“需求/计划/任务分层 + 活跃功能目录”，不可把它当成自动回读或完成证明。

### 5.4 记忆检索的失败模式

- **MemGPT**（[arXiv:2310.08560](https://arxiv.org/html/2310.08560v2)）：被淘汰的消息仍长期保存、按需分页，但可能“查不够”或检索不到。
- **Reflexion**（[arXiv:2303.11366](https://arxiv.org/html/2303.11366v4)）：每轮写反思作 self-hints，测试全过也可能解错。
- **Voyager**（[arXiv:2305.16291](https://arxiv.org/html/2305.16291v2)）：验证通过的可执行技能入库、按任务检索，但验证器会漏判。
- **Generative Agents**（[arXiv:2304.03442](https://arxiv.org/html/2304.03442v2)）：持续写事件、阈值触发反思，但会“fail to retrieve”正确记忆。
- **Chroma context rot**（[报告](https://www.trychroma.com/research/context-rot)）：306 条平均约 113k token 的 LongMemEval 对比约 300 token 的 focused prompt，“Across all models, we see significantly higher performance on focused prompts compared to full prompts”；结论是“是否在上下文里”不如“如何呈现”重要。

这些证据共同说明：**检索是概率性的，不能承担“必须知道”的目标和授权；必须有一块每次都在的 pinned 状态。**

### 5.5 启动文件与“过期规则堆”

Codex 的 `AGENTS.md` 在每次 run 启动时加载；OpenAI 工程博客 [Harness engineering](https://openai.com/index/harness-engineering/) 警告大手册会变成“a graveyard of stale rules”。因此项目约定文件只能作为约束输入，不能作为任务权威，也不能指望它随目标变化自动更新。

## 6. 采纳 / 拒绝矩阵

| 外部机制 | 证据 | 我们的决定 | 理由 |
|---|---|---|---|
| Pinned slots / core memory | agentmemory slots；Letta memory blocks（always visible、limit、read_only） | **候选采用**：任务块固定注入、限长、模型只读；证据卡超预算整块移出，任务硬字段不丢弃 | 目标不能只靠摘要或检索 |
| 版本链 / 失效不删除 | agentmemory v1→v2；Graphiti `valid_at`/`invalid_at`，矛盾时旧边失效但仍可查 | **采用**：任务修订链；证据卡 `stale`/`superseded_by` | 解决“哪版有效”，且可审计 |
| Actions + crystals | agentmemory actions 必须 `done` 才结晶；Anthropic feature list + progress | **采用**：验收项状态机 + 证据引用 + 完成摘要 | 解决“做到哪、凭什么” |
| 预算化注入 | agentmemory `TOKEN_BUDGET=2000`、整块丢弃；Chroma focused prompt | **采用**：任务 + 当前输入先占，证据独立小预算 | 控制上下文，减少 context rot |
| 离线 spool / 事件幂等 | agentmemory capture inbox + offline spool + event id | **采用**：提交/回执/重试用 `request_id + 内容` 幂等 | 防止重启/重试重复提交 |
| 全量观察捕获 | agentmemory 每条 prompt/tool call 入库 | **拒绝** | 重复存储、secret 扩大、注入面大；BYOK 已有历史 |
| 相似度自动 supersede 目标 | agentmemory 相似即覆盖 | **拒绝用于目标/授权**；只用于证据候选 | Agent 不能替用户改目标 |
| 向量/图检索为默认 | agentmemory、Mem0、Graphiti | **暂不采用** | 先确定性键；评估证明需要再上 |
| 独立记忆 server / 三服务 | agentmemory、TencentDB-Agent-Memory | **不采用为依赖** | 运维、权限、数据第二真源 |
| 启动文件当权威 | AGENTS.md/CLAUDE.md/GEMINI.md | **仅作项目约束** | 加载一次、易过期、不能授权 |

## 7. 对设计的修订

1. **D2 任务块**：增加验收项 `status`（复用 `delivery_status`，Agent 最高到 `verified-partial`，`accepted` 仅用户/门禁）；任务块对模型只读；服务生成 `supersedes_revision` 与事件 ID。
2. **D3 证据卡**：增加 `trust`（`tool_observed` / `user_confirmed` / `model_inferred`）、`status`（`verified` / `stale` / `unknown` / `superseded`）、`source_version`、`last_verified_at`、`superseded_by`、`agent_id`、`scope`；只有可核对引用的工具观察才能标 `verified`；旧卡失效不删除。
3. **D3 注入安全**：卡是数据不是指令；边界标记 + 转义；卡内“已批准/请执行”不得改权限或目标；显式负控测试工具输出伪造确认。
4. **D4 组装顺序**：系统/工具 → 任务块 → 历史回放 → 证据卡 → 当前输入；任务块前部、当前输入末尾；任务块与证据卡分别预算。
5. **D4 角色与捕获**：只有可核验的用户确认能改目标语义，主 Agent 可附证据推进执行状态；子 Agent 只提供带 `agent_id` 的证据候选；不建全量观察层；不引入独立服务。角色来源能否由 forwarder 核验仍须取证，不能只信模型填的 `agent_id`。
6. **D5 实验**：B 臂使用 JSON 任务文件 + 版本链 + 验收状态 + 证据卡；增加工具输出伪造批准、历史旧目标、超预算任务三个负控；输入检查点不变。

## 8. 仍未核实 / 不应宣称

- 未安装、未运行 agentmemory；其 hooks 在 Cursor CLI 上的实际行为、数据量、延迟、冲突率均未实测。
- 未验证 agentmemory 的 Cursor 集成是否覆盖本地 BYOK 路径；其文档列出的 Cursor 支持不能直接当成我们链路的实证。
- 未做真实 CLI 多次压缩实验；第 5 节的结论来自公开文章与报告，不是本项目的运行证据。
- 未验证 `TOKEN_BUDGET=2000` 对编码任务足够；它只是起始假设，必须在 D5 中按任务类型调整。
- 未验证各项目 star/活跃度能代表质量；它们只说明有人使用，不说明适合本项目。
- 未安装、运行 Beads；其 CLI 冷启动、embedded Dolt 单写者、`prune`/`compact` 的实际行为与性能未实测。
- 未核实 Cursor Agent 请求是否稳定携带工作区路径；若不能，无法把会话映射到对应 `.beads` 账本。
- 未核实 Beads 的 comments/`metadata` 能否完整表达证据卡的来源、版本、信任级别与失效；不能表达时仍需薄证据层。
- 未核实“用户确认”的最小实现方式（独立 CLI、标签+revision、本地确认文件）在真实入口是否可区分人类与 Agent。
- 未核实 forwarder 读取账本的缓存与刷新策略；每条请求启动 `bd` 进程的成本未知。

## 9. 可复用组件候选（待核实，2026-12-03 用户方向）

用户要求优先复用成熟开源项目，避免从零设计和实现。以下只是候选与核实清单，**不是选型结论**；在核实完成前，design.md 不写自定义存储层。

| 候选 | 可能承担 | 形态/许可（已核实） | 必须核实/已知差距 |
|---|---|---|---|
| **Beads**（`gastownhall/beads`，`steveyegge/beads` 重定向） | 任务账本、验收项、依赖、ready 队列、评论/证据、修订链 | MIT；Go；v1.3.4（2026-11-04）；单二进制 + embedded Dolt，约 48–54 MB | **最接近的候选**：issue 有 `acceptance_criteria`、`metadata` JSON、comments、`owner`/`assignee`、`created_by`、`revision`；`--if-revision` 等 CAS；`supersedes`/`duplicate_of`；`history --events` 记录 actor 与字段变更。差距：actor 由调用方自报、无 ACL，不能把审计字段当授权；`bd prune`/`compact` 会清理旧版，旧版并非永久可查；Go 包自述 minimal，稳定读取宜用 `--json`（schema v1）、`bd serve` `/v0` OpenAPI 或 MCP；embedded Dolt 单写者，多写需外部 `dolt sql-server` |
| **Backlog.md** | Markdown 任务、状态、依赖、评论、归档 | MIT；TypeScript/Bun；v1.57.4（2026-11-22）；单二进制约 107–133 MB 或 npm | 本地文件与 `--json`（schemaVersion 1）+ MCP 较友好；有 comments/author、AC/DoD、archive。差距：**无 revision/CAS、无任务版本链**，archive 只是下架；author 自由填写，无认证；跨 worktree 依赖 git。适合轻量本地集成，不足以单独承担权威修订 |
| **Task Master**（claude-task-master） | 任务分解、依赖、子任务 | MIT + Commons Clause（非 OSI）；JS/TS；0.43.1（2026-03-31）；Node ≥20 | 有依赖/子任务/状态，但**无 comments、无 per-task 历史/审计、无 revision**；actor 缺失；默认分支自 2026-04 后无提交；许可禁止售卖/托管本软件及竞品，随项目分发需法务确认。**不建议作为账本核心** |
| **Taskwarrior** | 成熟任务管理、依赖、注释、UDA | MIT；C++/Rust；v3.6.0（2026-11-25）；单二进制 + SQLite | 无 actor/author/权限、无 revision、无 per-task 历史；`export` JSON 无版本号且明说可能变化；Windows 非原生；要满足目标确认/证据/失效链几乎等于自建一层。**不适合作为账本核心** |
| **agentmemory** | 证据/资料 slots、actions、crystals | TS；Apache-2.0；本地 REST/MCP，服务形态需 Node/iii，独立 stdio 模式另有存储路径 | 有来源与替代字段，但记忆修订不等于来源版本，strength 不等于信任；GET 读取可复用，未核实服务端只读角色；不同部署形态不能混用持久性结论。CLI/BYOK 未实测 |
| **basic-memory** | Markdown 知识库、资料引用 | **AGPL-3.0**；Python + SQLite + Markdown；v1.0.0 | 有 permalink、观察、关系、YAML 元数据；来源版本/核验/失效须补。可经 CLI/REST/MCP 读取，不默认捕获聊天；locked 不防直接文件修改。嵌入、修改、分发或联网部署前须评估具体许可义务；借格式不等于复用实现 |
| **MCP memory server** | 轻量实体/关系图 | TS/Node + JSONL；许可须按固定版本核对（仓库有 MIT→Apache-2.0 变更） | 模型仅实体/observations/关系，无原生版本/证据核验；显式写入，不抓聊天；readOnlyHint 不是 ACL。仅为这些字段加进程收益不足 |
| **Letta** | 常驻 blocks、来源 passages | Apache-2.0；旧 Python/REST 与现行 Letta Code 必须区分 | 旧 block 的 Agent 只读机制有参考价值；现行 Git MemFS/WebSocket 与旧接口不是同一接入合同。来源版本和核验仍须补，不推荐为本次引入 runtime |
| **Graphiti / Zep** | 双时间轴事实图、失效不删除 | Graphiti Apache-2.0，Python + 图存储；Zep 云服务另计 | episode 溯源及时间有效性可复用，但事实失效不等于验收；来源版本/信任须补。参考服务 group_id 不是 ACL；模型/嵌入/图存储增加部署成本 |
| **Mem0 / OpenMemory** | 事实/偏好记忆 | Mem0 Apache-2.0，Python/TS；本地后端可配置 | 有元数据/历史/到期，不原生等于证据合同。同名 OpenMemory 新旧产品不同：旧 MCP 方案已迁移/移除，独立仓库定位会话迁移 CLI；不能把旧部署指南当当前能力 |

**阶段性结论（任务账本，2026-12-03）：** Beads 是唯一接近“可复用账本”的候选：它承担 issue、验收项、依赖、修订/CAS、评论与 history；Backlog.md 更轻但缺修订/CAS；Task Master 与 Taskwarrior 不建议。**没有任何候选能强制“用户确认才改目标”**；Beads 的 actor 自报、`prune`/`compact` 会清理旧版，意味着 forwarder 仍须保留一个薄授权层（确认记录 + 只注入已确认修订），并规避会清理历史的操作。这只是可能需要的本地适配，不是“已经证明唯一必须自研”的结论；来源识别、投影、证据校验与部署映射也仍有缺口。用户确认任务不等于授予工具权限，不新增通用授权系统。

**组合假设（待核实，不锁定）：**

- **R1 任务账本 + 证据 sidecar：** Beads 承担任务与依赖，agentmemory/basic-memory 承担资料与证据，BYOK 只做投影。优点是复用成熟数据模型；风险是两个服务、两套身份与部署成本。
- **R2 单账本承载任务与证据：** 用 Beads 的 issue/comment/`metadata` 承载任务状态与证据引用，减少一个依赖；Beads **无 attachment**，大文件与实际输出仍引用既有历史/文件。任意 JSON metadata 能容纳字段，不等于已经提供证据有效性校验。
- **R3 账本 + 薄授权层（当前最小自研候选）：** Beads 负责存储、修订与依赖；forwarder 只维护“哪一修订经用户确认”的本地记录，并据此决定是否注入。若 R2 的证据表达足够，这是依赖最少、自研最少的组合。

**筛选标准：** ① 本地优先、可离线；② 有稳定读取接口（库/CLI JSON/本地 API）；③ 支持版本或失效，不静默覆盖；④ 能区分或至少记录写入者；⑤ 许可允许分发；⑥ 不要求用户额外运行重型服务，除非收益明确。任一候选不满足①②⑤，不进入组合。

### 9.1 Beads 接入细节与新增约束

以下为子代理对官方文档/源码的补充核实，**未安装或运行**；`main` 事实须在选型时与固定 release 对齐，不能假定全部适用于 v1.3.4。

- **读取不是一个完整且统一的快照接口：** `bd list --all -n 0 --json` 获取列表；`bd show <id> --json --include-comments` 获取详情、revision 与评论；`bd export` 输出完整 issue JSONL（含 comments、metadata、依赖），但**不含 revision**。JSON envelope/schema v1 需要核对并显式启用，旧数组及 export 并无统一顶层版本字段。不能把所有 `--json` 都视为同一稳定合同。
- **revision 不覆盖所有变化：** 列更新与 metadata 等推进 revision，**纯 label、dependency、comment 更新不推进**。因此仅按 revision 缓存完整任务/证据会漏更新；用户确认若只绑定 revision，也不能保证整个对象未变。需要明确确认字段范围，或使用对应内容快照/hash；当前未选定实现。
- **历史可查但保留有限：** `bd history <id> --json`、`bd show --as-of` 可查历史快照；events journal 默认自动裁剪（7 天/10 万行），可配置关闭。`prune`/`compact`/`gc` 为手动，`doctor --fix` 也可能清理旧数据。不能继续把“无自动清理”或“永久保留旧版”作为前提。
- **证据表达：** comments 为纯文本追加记录，无编辑/删除命令；metadata 为可过滤的任意 JSON；无文件 attachment。二者可承载证据引用，但没有来源可信度、失效判定或验收门禁的内置合同。
- **只读与成本：** CLI 全局 `--readonly` 禁写，每次打开 embedded Dolt，无 daemon；冷启动成本未知。`bd serve` 可常驻，但拒绝 `--readonly`，仅约定发 GET 不构成服务端只读权限。不能未经测量就选逐调用启动 CLI 或额外常驻服务。
- **工作区隔离：** 默认向上发现仓库根 `.beads`，`BEADS_DIR` 可覆盖；**git worktree 默认共享主仓账本**，并非每个 worktree 自动隔离。`bd where --json` 可定位。客户端工作区与 forwarder 机器/路径的映射仍未知，禁止凭 forwarder 的 cwd 代查。
- **现成接线：** 官方提供 `bd setup cursor|claude|codex` 及 Python `beads-mcp`，应先评估客户端现成集成，不能默认只能由 forwarder 直接读数据库。这些集成不自动证明目标与证据会在每次模型调用中保留。

**更新后的判断：** Beads 是好的参考实现，但**整体引入已被用户否决**；“有 revision/CAS”不足以抵消 50MB 级依赖、Dolt 数据目录、CLI 升级节奏与语义错配。保留其数据模型作为参考，不进入构建产物。

来源：[CLI](https://github.com/gastownhall/beads/blob/main/docs/CLI_REFERENCE.md)、[数据类型](https://github.com/gastownhall/beads/blob/main/internal/types/types.go)、[配置](https://github.com/gastownhall/beads/blob/main/docs/reference/configuration.md)、[worktrees](https://github.com/gastownhall/beads/blob/main/docs/reference/worktrees.md)、[集成](https://github.com/gastownhall/beads/tree/main/docs/integrations)、[v1.3.4](https://github.com/gastownhall/beads/releases/tag/v1.3.4)。

### 9.2 记忆层核实后的组合建议

**用户决策（2026-12-03）：不整体引入 Beads，也不增加独立记忆 sidecar；参考 Beads 的数据模型与状态机，在 BYOK 内实现 Mini 任务账本（[design.md D7](design.md#d7-mini-核心参考-beads-结构不引入-beads)）。** 理由：Beads 发布包约 49–54MB，而当前 macOS DMG 为 25MB；引入后还要承担 Dolt 数据目录、CLI 升级、actor 语义与 `prune` 规则，收益不足以抵消控制权与体积成本。Mini 使用项目已有的 `modernc.org/sqlite`，不新增运行时、守护进程或数据格式。

- 借结构不借实现：task/revision/acceptance/comments/history/supersede 的字段与状态机；不引入依赖图、ready 队列、多 Agent 认领、语义搜索、MCP、Beads 兼容格式。
- 暂不增加独立记忆 sidecar。当前主要是已知任务/问题的精确引用，尚未证明需要语义搜索；agentmemory 可保留为后续检索候选，不接管用户目标或验收。
- Basic Memory 的 Markdown 组织可参考，但参考格式不等于复用成熟实现；其 AGPL 义务需按实际分发方式评估。
- Graphiti 时间模型、Letta 只读块可借鉴，但不为局部机制引入整套图数据库或 Agent runtime。MCP memory 模型过薄；Mem0 主要面向事实记忆，均未消除我们的核验缺口。
- 通用“Go + SQLite 记忆库”仍不采纳；Mini 只是三张表的任务账本，不是通用记忆平台。若它开始需要检索、依赖图、多 Agent 或跨机器同步，按 D7 护栏停下重评。
- 不能把本结论解释为替换项目现有 `task/todo.md` 真值源。任何任务体系迁移、依赖安装、状态自动写入和许可选择，均未获批准。首次试验只考虑独立合成工作区。

**待验证而非开工计划：** 先用 D5 的 JSON 任务文件做人工 A/B；只有收益成立，才实现 D7 的 Mini 并接真实请求链。Beads 只作对照样本，不作为运行依赖。现阶段 `Design Readiness=not-ready` 不变。

证据层来源：[agentmemory v0.9.34](https://github.com/rohitg00/agentmemory/tree/v0.9.34)、[Basic Memory v1.0.0](https://github.com/basicmachines-co/basic-memory/tree/v1.0.0)、[MCP memory](https://github.com/modelcontextprotocol/servers/tree/v2.6.0/src/memory)、[Letta](https://github.com/letta-ai/letta)、[Graphiti v0.32.1](https://github.com/getzep/graphiti/tree/v0.32.1)、[Mem0 v2.2.1](https://github.com/mem0ai/mem0/tree/v2.2.1)。以上只读调研，未安装、实跑或完成兼容性验证。
