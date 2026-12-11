# 长会话 Bidi 减负与 checkpoint 验收设计

- 日期：2026-12-10；范围：本功能 [Plan §1.1 / §6](plan.md#6-追踪矩阵) 的 G2、G3、G4；沿用现有活动任务 `subagent-runtime-stability-20261209`。
- `Design Readiness=not-ready`（AC-2/AC-3 研究缺口未闭合）；D2 后续已获用户实施授权，切片 `delivery_status=verified-partial`：快路径已接线、AC-1与checkpoint定向自动化通过，未安装、无性能改善或真实恢复验收结论。执行状态只在 Plan/Todo 与证据记录维护，本文件保留设计及验收合同。原有稳定性任务整体仍为 `verified-partial`。

## D1. 目标与事实

目标链路：Cursor 提交工具结果 → Bidi 保序接收 → BYOK 只提交一次父会话结果 → RunSSE 发布可用 checkpoint 或明确降级 → Cursor 父会话可继续，且能从对应入口恢复。首轮只缩短这条链上的同步元数据写路径，不重做持久化、压缩、fallback 或 checkpoint 协议。

- **真实观测**：[Bidi 定向证据](evidence/bidi-latency.md) 记录 715 个去重慢 append，最高 14.249s；部分慢 actor 命令占住队列，后续请求继续等前序释放 sequence ticket。日志只有慢样本，未识别 `provider_event` 内部主因。窗口未见此前的 60s/502。[checkpoint 证据](evidence/checkpoint-timeout.md) 记录三次超时；`dispatch → ACK 被服务端处理` 不是传输耗时或客户端签收。
- **代码已核实**：`internal/backend/forwarder/runtime_summary.go:107` 的 `syncConversationRecord` 先走 `CreateConversation`，即使已有记录也可能重写 `context.json` 并同步 transcript，再走只写 state 的 `UpdateConversationMeta`。`actor.go:1538` 起的 provider 完成路径会经过多个元数据写点。真实历史仍由 `AppendEntries`、`SaveConversationWithEntries`、`ReplaceEntries` 等落盘；普通 run 在进入热路径前初始化会话（`service.go:853`）。
- **推断**：删掉全量重写可减少写入及 transcript 投影；仍须读/解码完整历史、推导状态和生成 checkpoint，降多少尾延迟未知。对照若只证明少写，不证明延迟改善，则不宣称修复卡顿。
- **沿用合同**：系统架构 [§14.7.5 Durable Handoff](../../prd_cursor_byok_系统架构与核心业务数据流.md#1475-durable-handoff-架构) 与 [§19.3m Fork](../../prd_cursor_byok_系统架构与核心业务数据流.md#193m-fork-导入缺失-blob-的本机闭环2026-11-20仅限本切片)。保留既有父结果 commit key、每流 actor 与 append 顺序、SetBlob ACK 之后发布、取消与成功/失败终态顺序。没有角色、UI、协议、配置、格式或 schema 变更；不迁移、不清理真实数据。

## D2. 元数据写路径合同

**落点**：`syncConversationRecord` 继续校验 mode，并保留现有逐字段赋值（包括有意清空字段），将完整记录的读取、判断、更新与写入交给现有 `ConversationFileStore`。不全局改写 `CreateConversation` / `UpdateConversationMeta` 的其他调用者，不用调用方先查存在再写；复用同一会话锁、`normalizeLoadedConversation`、`writeConversationMetaLocked` 与现有原子 state 写入。锁内读磁盘最新 Entries 作为事实，不用 stream 快照的 Entries 覆盖；不新设字段合并规则。沿用先写成功、再替换 stream 内存镜像的顺序（`checkpoint_memory.go:129`）。

**快路径资格**在归一化前按原始 envelope 判定：两文件存在且可读可解码，使用当前 schema，嵌入的会话 ID 均与目标一致，`state.context_version`、`context.version` 与从 Entries 算出的最大 `seq` 一致。当前 schema 的空历史可以合法走快路径（版本均为 0）。不得靠归一化补出来的字段判定文件完整。

| 输入或失败 | 首轮拟定行为 | 必须证明 |
|---|---|---|
| 已有完整会话，含合法空历史 | 在原锁内只写一次 state；保留字段清空、序号校正、loop、Plan/Todo 及 token/压缩状态的既有语义 | 每次 `context.json`、transcript 写入次数为 0，原字节不变；state 重读字段正确 |
| 两份文件均不存在 | 不走快路径，沿用原初始化行为；存在性判定与选择初始化之间不得释放会话锁 | 与旧行为同初始语义；无第二份并行初始化；该分支不传播给 durable handoff 的缺父会话恢复 |
| 仅 `state.json` 缺失，`context.json` 仍在 | 返回可区分的不完整记录错误，不读作新会话、不创建或覆盖原历史 | 孤立 context 字节不变，不生成 state |
| 仅 `context.json` 缺失，`state.json` 仍在 | 同样返回不完整记录错误；不把缺失等同合法空历史，也不猜测如何重建 | state 字节不变，不生成空 context |
| 文件不可读、解码失败、会话 ID/schema 不匹配或三处版本不一致 | 返回可区分的错误；不在热路径修复、覆盖或迁移 | 现有文件字节不变；不把读错误记成成功/缺失 |
| 写 state 失败或状态推导失败 | 沿用现有原子写及错误传播；失败不替换 stream 内存镜像，不以本次更新成功继续发布 | 注入 rename 前失败时旧 state 保留；rename 后目录同步失败是提交是否耐久不明，允许下一次从磁盘重读，不声称磁盘必然未变；新旧路径都不回滚已有 Entries |
| 真实历史追加/替换（含工具结果、压缩、rewind） | 保留既有持久化与 transcript 同步；元数据快路径不顺手重试 transcript | 先模拟 transcript 一次失败，再在下一次历史写入确认恢复完整投影及原有隐私过滤；若依赖元数据同步即时修复 transcript，阻塞本方案，不静默删除该副作用 |

**待确认的语义**：前述缺失单文件/版本不一致的无写入拒绝，较当前某些分支会隐式补空或修正版本更保守；收益是保护尚存历史，代价是受损或旧格式会话可能在此路径中断，需走现有独立恢复入口或人工核查，**不承诺自动修复**。先用现有测试 fixture/隔离旧格式样本核对正常路径及中断后版本分布；若受支持的正常会话大量不符合快路径、或有既有兼容合同要求透明恢复，停止并重新评审，不扩大成全局恢复重构。该语义在确认前不得编码。日志只使用固定错误分类，不含文件内容、原始错误字符串、Blob key 或凭据。

**并发与回滚**：快路径和原历史写使用同一存储锁；用并发父结果追加断言历史与 commit key 不被旧镜像覆盖，不把既有共享元数据字段冲突纳入本轮重构。确需回退时回退本切片代码，不改、不降级、不搬迁历史文件；不通过回退后的旧代码试图修复孤立文件。任何候选测试均使用独立 history root，不与运行实例共写。

## D3. checkpoint 保持不变，诊断只用于判别剩余问题

- broker 接受 `SetBlob`、服务端 `RunSSE.Send` 返回、客户端 ACK Blob、broker 发布 checkpoint、Cursor 实际接收并使用快照是不同事实。当前 `MarkAcknowledged` 发生在 checkpoint 入 backlog 后，不是客户端签收（`checkpoint_blobs.go:255`）。timeout 可跳过本轮快照，但不能回滚父结果、把 `parent_committed` 误标为 acknowledged，或放宽全 Required ACK 才发布的规则。
- 5 秒是**同一投影 timer 的配置期限**；新投影可能复用 pending Blob 并重置 timer token；到期后还要排队，旧 token 可能失效（`checkpoint_blobs.go:91`、`actor.go:1741`）。不改期限、排序、入队、重连 replay 或终态清理；不承诺终态后用同 request 重放 checkpoint。
- 隔离对照才全量计时，优先用测试观察点；不为试验增加生产逐 append 日志或新队列。对启用比较的 checkpoint 记录 broker enqueue、`Send` 起/止及结果、ACK 在取票前的 handler 入口时间、取得 ticket、actor 投递/开始/处理，以及 timer 设定/重置、到期、投递、执行和失效。保留取票前时刻，解码后回填类型/ACK ID，不为测量预先处理 ACK。关联使用进程内流实例及数字 Blob request ID；append 带序号及本次入口标识，发送尝试带订阅实例/游标，timer 带 token。发送失败、缺 ACK、重放无法唯一配对分开记；`Send` 返回与 ACK 入站可能交叉，不强制顺序、不把跨端时间差当 RTT。只采阶段、时间、计数、固定枚举及临时关联号，不采业务数据。
- 若减写未改善 Bidi 尾延迟，按实测的读/解码、状态推导、checkpoint 投影/编译或发送/actor 排队排序，只选一项进入下一轮设计。不存在证据时不改 5 秒、不插队、不异步写。若端到端超时未改善，即便 Bidi 变快也不能写成 checkpoint 已修复。

## D4. 验收合同：三个独立判定

下列数值是**待确认的隔离实验判定线**，不是线上 SLO，也不是当前测得结果。制定目的是让 A/B 有可否决条件，不用运行完才挑一条有利指标。

| ID / 追踪 | 必须执行 | 通过条件与失败归属 |
|---|---|---|
| **AC-1 写路径正确性**（G2/G3） | 先用 D2 的文件状态矩阵做特征测试；对完整会话从 `syncConversationRecord` 驱动实际 store，计数所有真实 I/O（不限 slow 阈值），注入写入失败，并做并发父结果追加/重读。定向复用 transcript、压缩恢复、缺父会话、长会话结果测试。 | 完整会话每次 state 写 1 次、context/transcript 写 0 次；历史和 transcript 原字节不变；真正历史写入后的 transcript 投影和复读、压缩标记、序号、字段清空等都正确。每个预期 parent commit key 恰有 1 条持久 tool result，重复/迟到不重派工具。异常矩阵全部满足，写失败不以本次成功继续。任一违反即拒绝候选，性能不能抵消。 |
| **AC-2 Bidi 尾延迟**（G2） | 隔离 Host + mock provider，走真实 HTTP `BidiAppend → sequence → actor → RunSSE`；用约 3 MB / 6 MB 两档合成历史，每档固定 Entries 分布、工具循环、SetBlob 的初始条件、外部请求到达脚本，ACK 由收到 Blob 后按同一规则产生，不固定绝对到达时刻。每档预热另计，至少 5 组交替顺序的 A/B 配对，每组每版本 ≥200 个计划 append；每次从同一初态副本运行。测量相同，主机与 Go 构建条件相同，性能数据不用 `-race`。 | 每档独立判定。基线至少 3/5 轮的全量 `handler_total` p99 ≥5s，且这些轮次各有至少一条可关联的 actor 占用 → 后续 sequence 等待链；不靠给被删除操作人为加 sleep 达标。预先计划的 append 都进分母，另报未进入、取消、失败，不丢尾样本。正式判定用预先指定的 5 组，不从额外探索轮选优。每组各算全量完成请求的 nearest-rank p95/p99；分别取 5 组 p99 配对绝对降幅和相对降幅的中位数，须同时 ≥500ms、≥20%，且至少 4/5 组 p99 下降。每组 p95 退化量减去当组允许值 `max(50ms, 基线 p95 的 10%)`，其中位数须 ≤0。若有未进入/未完成，或候选新增错误、取消，则不能用完成样本的分位数判通过。报告全量 p95/p99、actor/sequence 分解、成功数、超时数与未完成数；checkpoint 超时率按需要等待 ACK 的投影 timer 周期计，重置/被替代/取消单列，不能拿 append 数作分母。未复现、重复结果不稳定或没过阈值：只可报告 AC-1 减写得到证明，不验收卡顿改善。 |
| **AC-3 checkpoint 与恢复**（G3/G4） | 先在可控 HTTP fixture 驱动真实取票、actor timer 和 RunSSE：正常全 ACK；ACK 到达后在后端排队导致 timeout；新投影替换旧 token；重复/迟到 ACK、取消、发送失败/活跃流重连；覆盖成功和失败终态。再用隔离真实 Cursor 单独验收两条恢复路径，mock 模型、合成标记、独立数据；既有测试只作辅助。 | 自动化断言不提前发布、全 ACK 后且终态前只发布一份对应快照；已失效 timer 不清新投影；超时/拒绝/取消不发布不完整快照、不重复终态，父结果保留且未误确认。**路径 A**：Cursor 侧证据表明确实取得本轮快照，恢复/fork 请求消费该快照并让父任务看到预定历史和唯一结果；必须排除仅从服务端本地历史继续的假阳性。**路径 B**：实际跳过发布后，下一请求使用 BYOK 本地历史恢复同一结果，工具没有重派；不要求终态流同 request 重放。只看到 `Send`、`MarkAcknowledged` 或「继续聊天」不足；若不能隔离真实客户端或辨明恢复来源，只能标 `verified-partial`。 |

### AC-3 的恢复来源如何判定

- **A / 客户端快照**：隔离 Cursor 收到本轮 checkpoint 后，从它发出的恢复/fork 请求提取该快照独有的引用，和本轮发布内容做内存匹配；再导向干净的隔离 Host，用不同的 fork 会话 ID，确保没有源会话本地 Entries、没有可替代的本地 Blob 正文；用同一夹具做不携带本轮快照输入的负对照，不能恢复该轮合成标记。若客户端不随请求携带足够内容，不代填预取或手工构造客户端请求来换取通过，记录客户端验收缺口。原始引用、正文不进入证据文件，只记录是否匹配、是否命中本地回退和标记断言。
- **B / 本地历史**：保留原隔离 Host 已提交的数据；证实本轮有 skip 且无对应快照发布，下一请求的客户端状态不含对应新增结果，验证服务端从既有持久会话读回该结果后续轮成功，结果与工具副作用计数仍为 1。两条路径用不同 fixture，不把 A 的客户端导入归因给 B，也不把 B 的本地续聊归因给 A。

AC-3 是**不回归验收**，不是“修复 5 秒超时”的声明。即使三项通过，也只验收当前候选、两个合成负载与真实客户端样本；此前 60s/502、生产分布、真实会话语义保真及长会话接力仍独立跟踪。

## D5. 设计门禁与下一步

- 预期承接：G2 → D2/AC-1 + D4/AC-2；G3/G4 → D2/D3/AC-1/AC-3。只在设计获批后形成子 pane 实施工单。主控负责确认异常语义和最终判定；执行 pane 负责基线、实现和回归，真实候选环境由独立验收覆盖。
- 反向走查：正常 run 先初始化两个文件，后续 token/usage 更新写 state，历史追加原样 → ACK 齐全发布快照 → 父会话恢复；最高风险是孤立 history 被新建覆盖，故拒绝该写入；其次是写 state 失败或 timer 抢先，分别阻止本次成功提交、沿用快照降级；回滚只换实现，不改数据。无需迁移、新角色或 UI。
- `research-required`：用 fixture 确认现有支持的会话 schema/缺件/版本分布与 transcript 的既有恢复预期，建立可重复真实 HTTP 基线并确认隔离 Cursor 的快照来源可验证。基线测不出卡顿不否定减写，但阻塞性能验收；端上不可见则阻塞真实恢复验收。既有结果压力用例绕过 sequence，既有 timeout 用例直接调用 handler，不能替代这两项。
- `decision-gap`：待确认 D2 的异常保全规则及 D4 的实验阈值。
- Design Gate（D1–D5，2026-12-10）：独立评审者只按本文模拟完整记录写入/发布与缺件、rename 后同步失败、timeout 后恢复。指出缺件拒写兼容性阻塞实施、客户端快照来源不可辨阻塞验收。主控补入 AC-3 双路径与负对照；仍须以隔离样本验证可行性。无 schema/角色/UI 变更；已走查持久化、并发、错误与回滚。Verdict：`not-ready`；不是功能验证。
- 用户 2026-12-10 授权按本设计实施；按 Gate 0 取证 → AC-1 RED → 候选实现 → AC-2/AC-3 验收顺序推进（见 `task/todo.md` 与过程记录）。授权不把 `research-required` 变为已核实：Gate 0 若发现兼容冲突仍须停止。仍不授权改真实配置、重启运行实例、真实模型调用、提交或部署。
