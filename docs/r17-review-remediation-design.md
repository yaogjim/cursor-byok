# R17 复审整改设计：来源隔离、回执恢复与失败一致性

- 日期：2026-12-16
- 文档版本：1.1-draft（已按首次独立模拟修订五处关键合同）
- Design Readiness：`approved`（2026-12-16）：用户确认执行计划并指派 WP-00 进入执行，按执行计划约定视为批准 §11.1 三项选择与本实施顺序；§11.3 独立实现模拟 5 项阻塞全部 closed。依据记录见 `/tmp/r17-review-fix.hrz56Z/baseline/approval.txt` 与 `docs/process.md` WP-00 小节。
- 本设计对应交付状态：`in_progress`（WP-00 准入已完成，业务实现自 WP-01 起）；现有 R17 整体交付仍为 `verified-partial`。
- 执行入口：[具体实施方案](r17-review-remediation-plan.md)。需求来源是原 R17 计划，不新建一套产品需求。
- 适用源码：HEAD `e29bccc07db5ef98666f11bc387e493cb0434449` 加编写时工作区中的 31 个已跟踪修改、15 个未跟踪文件。不得只 checkout HEAD 后照做；整改对象包含未提交实现。
- 本文中“新增接口/字段/测试名”均为**拟实施内容**；“当前函数”才表示仓库已有。行号是本版本核实位置，执行时按函数名定位。

## 1. 目标、完整链路与边界

### 1.1 用户目标与业务链路

用户经 `BidiAppend` 发起一轮 → actor 处理命令 → provider 产生文本/工具 → 客户端返回工具或交互结果 → 历史持久化并投影 checkpoint → 返回唯一终态。换轮、取消、旧流删除重建、迟到回执及存储失败都不得使这条链路污染另一轮、误认工具或永久等待。

本轮补齐四处业务能力：

1. 旧来源在换轮或删除后不能发布到新流，也不能把旧取消重新绑定给新任务。
2. 后台 shell 不接受错误身份；能够唯一恢复的旧 Task 结果不被静默丢失。
3. SwitchMode 只有在提交成功后才改变活跃模式；压缩请求写失败必须有明确失败结果，不能假装摘要任务仍在运行。
4. 测试真正控制交错，状态声明与证据一致。测试/文档是上述链路的支撑，不代替真实客户端验收。

### 1.2 权威来源与继承关系

- [原 R17 计划](../.cursor/plans/cursor-byok_v2.4.0_二次审查与改进计划：r17_剩余问题与跨平台验收_68218a60.plan.md)：§2 可控交错；§3 来源绑定、写入、事件与终态；§5.2 身份匹配和合法恢复；§6 分层验收；§7 完成判定。
- [CONTRIBUTING.md](../CONTRIBUTING.md)：§“主控与子任务交付协作”，尤其 94–100 行的验证、独立评审与完成核对。
- [task/todo.md](../task/todo.md)：沿用 `repo-review-fixes-r11-r18`，不另建活动任务真值。
- [docs/process.md](process.md)：保留历史执行证据；新结果追加，不将旧 PASS 改写为新代码 PASS。
- [子任务稳定性设计](features/subagent-runtime-stability/design.md)：本文不改其持久化结果恢复语义；具体身份规则以已核实的 `SubagentRunStore.FindDispatch` 和现有恢复测试为约束。
- 实施方案只引用本文 D-01～D-07 契约，不另定义身份、失败语义或锁序。与原计划的差异仅为将遗漏路径落实到代码和测试；不改变公开协议。

### 1.3 非目标和硬边界

- 不改 protobuf、HTTP/RPC 对外格式、用户配置、历史 schema、发布触发条件或默认关闭的续写开关。
- 不增加依赖、数据库、事务日志、后台修复服务、跨进程发号系统或新的并发架构。
- 不做通用重构，不把本次七项整改扩大为 forwarder 全面重写。
- 不承诺跨文件断电原子性、任意旧回执的无限期识别、跨进程编号绝不歧义。
- 只使用合成数据、临时 HOME/USERPROFILE/history、本地模型替身；不读写真实账号数据，不启动已安装客户端，不改代理/证书。
- 不 commit/push，不触发远端任务，不安装/发布。Windows 真机、真实桌面和远端验收仍由原计划单独阻塞。
- 原过程记录中的其他风险（例如广泛字段引用、run 落盘窗口）不是本次 review 已验证发现，不自动当作缺陷修复。若实施所需边界确实依赖这些路径，提交具体反例与最小扩展建议，不能自行扩大范围。

## 2. 事实盘点与问题编号

`verified-code` 表示代码和调用关系已读取；由其推导的失败序列不是运行复现。`verified-runtime` 才表示执行过相应测试。以下分类不得在交付时混用。

| ID | 级别 | 问题与代码锚点 | 证据等级 | 对应原任务 |
|---|---|---|---|---|
| FIX-01 | P1 | 旧流删除重建后，`Publish(requestID)` 重新查到新对象；`broker.go:518`、`actor.go:1422` | verified-code；失败序列由调用链推导 | r17-generation-commit |
| FIX-02 | P1 | 跨请求取消选择目标后不绑定 source，入队才取新代；`actor.go:2253`、`:399` | verified-code | r17-generation-commit |
| FIX-03 | P2 | missing shell 以未知 exec_id＋数字降级匹配；`await_shell_tool.go:633`、`:959` | verified-code | r17-receipt-identity |
| FIX-04 | P2 | receiptRetired 先返回，截断 durable Task 恢复；`service.go:1435` | verified-code | r17-receipt-identity |
| FIX-05 | P2 | SwitchMode 先删除 pending、先改内存、分批落盘；`interaction_tools.go:98–136`、`:170` | verified-code | r17-generation-commit |
| FIX-06 | P2 | 压缩摘要先激活、写失败只 cancel、不终止；`compaction.go:450–492` | verified-code；既有缺陷未闭合 | r17-followup-local |
| FIX-07 | P2 | Task 交错测试在启动 provider 后才装 gate；`review_followup_test.go:50–57` | verified-runtime：`-cpu=1 -count=20`，20/20 gate 超时，102.137s，exit 1 | r17-followup-local |

附带 DOC-01：纠正完成声明、假阳性风险说明和源码清单描述，不计为第八个业务缺陷。`clearPendingProviderCompletionAtGeneration` 在 `actor.go:2388` 已同锁保护；此前“提前清理污染新轮”是分析遗漏，不应再修一遍。源码引用数也不等于 race 数量。

已核实可复用能力：

- `stream_source.go`：actor 当前来源、generation 检查与固定快照；当前没有对象退役标记。
- `broker.go`：broker 生命周期单调分配 generation；`OpenStream` 复用同对象；`RemoveIfIdle` 删除终态/占位对象；发布和终态已在 stream 锁内入 backlog。
- `checkpoint_memory.go:103`：`commitConversationEntries(stream, conversationID, entries, generation, bound, update, onCommit)` 同 stream 锁内落盘并更新镜像，`onCommit` 已持锁。
- `file_store.go:630–640`：先写 context、再写 state；state 写失败时 context 可以已经写入。不能继承提交助手注释中“失败两者都不落盘”的错误承诺。
- `subagent_store.go:435`：FindDispatch 要求精确非空 exec_id；非零 message_id 必须一致；有 conversation 时比较父会话，否则比较父 request。不是两者同时相等。
- `subagent_recovery.go:191`：已有 prepare、幂等父历史提交、首终态胜出；末尾活跃镜像刷新仍需来源保护。
- `newR17Harness`、`r17StageGate`、`reopenStore`、`cancel_batch_test.go` 的存储故障夹具可复用。

## 3. 共享设计约束

### 3.1 内部身份，不增加外部字段

- 来源身份为 **目标 `*ActiveStream` 对象＋捕获时 request_id＋固定 generation**，适用时再加 provider/compaction/timer token。
- generation=0 合法；不得以 `generation != 0` 代表已绑定。
- `streamSource{generation,bound}` 可继续使用，不需要把整个对象序列化进去；来源对象作为内部参数传递。不得只传 request_id 丢掉对象身份。
- actor 内来源取已经登记的 `ActorCommandGeneration`，不是随时读取 `stream.Generation`；异步任务沿用启动时 source。
- 外部新命令可在首次确定目标流时捕获当前来源；已运行的旧命令不能因进入另一个 helper 而升级成新来源。
- 主路径返回 `errStreamSourceSuperseded` 表示后续步骤必须停止。actor 继续沿用 `supersededCommandResult`：旧 run 返回可重试的旧命令错误，非 run 迟到事件静默忽略。不能用普通 nil 让调用方继续启动任务。

### 3.2 锁与提交顺序

1. 同时需要两把锁时，只有 `broker.mu → stream.mu` 顺序。
2. 存储提交沿用 `stream.mu → conversation store lock`；不持 broker 全局锁做磁盘 IO。
3. 源对象感知的发布/终态原语：在 broker 读锁内确认 request 对应 expected 指针，**立即释放 broker 锁，再等待 expected stream 锁**；随后复核 Detached、固定代次和终态并写入。正确性依靠删除必须先在该对象锁内设置不可逆 Detached：若发布先拿到流锁，发布线性化在删除前；若删除先发生，后来的发布必被 Detached 拒绝。不得拿流锁后重新取 broker 锁。
4. 需要同时修改注册表和对象的 OpenStream/RemoveIfIdle，采用明确的重试取锁协议：先取 broker 写锁，查当前对象；对象不存在时可直接创建；对象存在时用 `stream.mu.TryLock()`，成功才在两锁内复核并修改。TryLock 失败则释放 broker 锁，仅以 `stream.mu.Lock(); stream.mu.Unlock()` 等该对象当前临界区结束，然后从查注册表重新循环。不能持 broker 锁阻塞等待 stream 锁，也不能拿 stream 锁再拿 broker 锁；不使用 Sleep 轮询。删除在同时持有两锁时先置 Detached 再移除注册项。expected 对象被替换时返回 superseded/未删除，不操作替换对象。该协议也用于 D-02 最终目标捕获需要双锁的路径；纯快照允许按第3条先查指针、放 broker 锁、再查 Detached 与属性。
5. 不持锁投递 mailbox、等 channel、调用 provider、投影 checkpoint、回调 broker 或执行可能再次拿同一流锁的函数。
6. `onCommit` 只执行短小的内存赋值和 `...Locked` 操作；不能调用 `markInteractionCompleted` 等自加锁函数。
7. 合法的“提交先发生”允许旧记录留在新轮前；“失效先发生”禁止旧操作新增写入。不是把所有旧历史删掉。

### 3.3 单批与故障重试的保证范围

- 一次 `AppendEntriesWithUpdate` 解决应用层提交顺序及同键重试，不保证 context/state 两文件断电原子。
- 失败可能已经写 context；不得通过删除 context/state、恢复旧快照或重建真实会话假装回滚。
- 同进程 pending 尚在时，使用稳定幂等键重试，必须修复 state，并且不重复历史。
- 未经成功重试的进程崩溃恢复不在本次承诺内，尤其不能宣称 Mode 会从历史自动重建。若产品要求这一保证，应停止 FIX-05，另评审恢复合同，不能临时增加 WAL。

## 4. D-01：旧流对象退役与来源感知发布（FIX-01）

### 4.1 根因与可观察错误

当前旧 callback 操作旧指针时，旧对象的 generation/token 仍相符；`Publish` 又通过 request_id 取新指针，因此两个各自看似合法的检查拼成一次错误写入。只让 broker 分配不同代号不能解决调用方未传旧代号的问题。仅在 actor 入队时比较也不能覆盖 handler 已运行后的删除。

### 4.2 采用方案

**建议新增内部字段** `ActiveStream.Detached bool`，仅在本对象从 broker 移除时由 broker 在锁内置 true，永不重置。新建对象默认 false。不是终态字段：终态流在保留期内仍可被订阅/查询，只有真正删除才 Detached。

- 将 Detached 拒绝纳入 `commandSupersededLocked`、`generationRejectsLocked`、`sourceRejectsLocked`、`streamSource.matchesLocked`、`beginActorCommand`、`streamGenerationMatches`、`ensureStreamActor`。已退役对象不能创建新 actor，也不能提交历史。
- `RemoveIfIdle` 的两个删除分支使用同一小型 locked 删除路径；定时清理捕获 expected 对象、generation 和现有 cleanup sequence，不能按 request_id 再找任意新对象。公开 `RemoveIfIdle(requestID)` 的外部即时调用可保留；延迟清理必须用带 expected 的内部变体。
- 新增 source-aware broker 原语（名称可按以下使用）：`publishAtSource(expected, source, event)`、`completeAtSource(expected, source, ...)`、`failAtSource(expected, source, event)`、`cancelAtSource(expected, source, ...)`。输入 source 必须绑定；对象不存在、非注册对象、Detached、代次不符均返回 superseded；当前终态重复请求按既有幂等规则不再发第二个 end。
- 仅保留供“刚收到的外部管理请求”或既有测试使用的 request-only 包装器。生产 actor/provider/compaction/checkpoint/工具/定时器不得再通过它们发布写入。
- `publishCheckpoint*`、`publishToolCallCompleted`、`finishFailedTurnAfterCheckpoint` 等上层 helper 必须接收 expected/source，不能在 helper 入口按 request_id 重查并重新捕获来源。
- 现有 `publishBrokerEventAtSource` 归并到上述同一写入边界，不再采取先 `source.live()`、后 request-only 发布的两步检查。
- `InboundIntent` 增加不导出的 expected stream 字段，由 actor 出队注入。`streamIntentGenerationMatchesLocked` 在绑定时同时比较对象身份；旧 intent 经 request_id 查到新对象也必须拒绝。直接 handler 单测没有绑定字段的兼容路径不得作为生产新入口。

**首次 run 与已落盘恢复的固定合同（本缺陷必要接线，不由执行者临时决定）：**

1. 已核实 `dispatchInboundIntentWithSettle → streamForIntent → OpenStream(turnSeq=0)` 在 actor 之外先建/换代；`bootstrapRuntimeConversation` 只加载与组装内存；真正首次写入在 `handleRunIntent` 的 SaveConversationWithEntries/ReplaceEntries；`startPersistedRun` 目前再次 OpenStream；`BidiAppend` 的 recoverable 分支直接调用 resumePersistedRun。必须同时覆盖这四处。
2. 新增内部 `openStreamWithSource`，在 OpenStream 创建/刷新对象的同一临界区返回对象和 source；既有 OpenStream 可包装它丢弃 source。`streamForIntent` 的生产版本返回对象＋source。已有对象的 metadata/exec 等入口按 §3.2 的短注册表快照和 stream 锁在选中目标时捕获 source。`dispatchInboundIntentWithSettle` 投递的 command.source 必须使用该捕获值，跨请求取消等待结束后也不能重新取代次。
3. `handleRunIntent` 先使用 intent.expected/source；bootstrap/构造可在锁外。真正 SaveConversationWithEntries 或 ReplaceEntries 前，在 expected stream 锁内复核来源、Detached、非终态并保持流锁直到该次存储调用返回；不能调用 broker。内存 store=nil 分支遵循同一边界。现有 rewind 内容、首次 turn 计算和存储幂等语义不变。写成功后释放流锁，**无论随后是否换代，立即执行既有 markPersisted(turnSeq)**；已写事实不能被改成“未写”。回调在锁外执行。
4. `startPersistedRun` 接收 expected/source，禁止无条件 OpenStream。添加 `refreshPersistedRunAtSource` 内部操作，在流锁内检查对象未 Detached、来源相同、非终态，然后更新本次已落盘 turn/Mode/模型上下文/CheckpointConversation 和既有初始化字段；不再次递增 generation，不创建对象。发布 checkpoint/启动 provider 在解锁后继续沿用 source；任何重新加锁的步骤均复核。首次建流仍由步骤2负责。
5. recoverable 是一个**新的外部恢复请求**，不是旧 callback。`BidiAppend` recoverable 分支使用相同选择入口捕获一次对象/source，投递新增内部 `streamCommandResumeRun`（携带原 persistedTurn）给 actor，由其调用来源绑定的 resumePersistedRun；恢复只读校验原 request/turn 后复用步骤4，不追加历史。等待 actor settle 后才 Complete/Fail 序号票据；调用方 ctx 提前取消不能重复结算。其 superseded 结果按 run 类返回错误以归还恢复权，不能静默成功。沿用既有 postStreamCommandWaitSettled 的一次结算实现，不另建账本。
6. 需要两个新增子场景：首次写前删除重建则零写入且不启动；首次写后删除重建则保留一次旧合法写入并保持票据 persisted，新对象不被刷新；同首包再发只能恢复、不重写。这些子场景纳入 `TestR17ReviewRemovedSourceRejectsMutations`，不靠单独 helper 测试替代真实 BidiAppend。

以上固定了来源建立—首次持久化—流激活—恢复的顺序；若发现 bootstrap 新增了未列出的写入，属于代码基线变化，停止而不是扩大锁。

### 4.3 必须检查的接线表

按以下文件内已有 broker 发布/终态调用逐个改，不能只修 TextDelta：

- `actor.go`：文本、思考、思考完成、partial tool、工具事件；actor 创建与来源登记。
- `service.go`：exec 输出、工具派发、工具完成、成功终态、失败终态、取消；checkpoint 发布 helper。
- `checkpoint_blobs.go`：blob 写请求、ready checkpoint、失败终态动作。
- `interaction_tools.go`、`write_tool.go`、`patch_edit_tool.go`、`tool_error_completion.go`：工具事件。
- `compaction.go`：summary started/completed、hook 派发和异步来源发布。
- `stream_source.go`、`checkpoint_memory.go`：失效判断与提交边界。

每个调用点填写“来源在哪里捕获、如何传递、在哪里消费”；不用为了通过搜索把方法改名隐藏旧调用。未携带来源的生产写入点必须逐项解释或修正。

### 4.4 验收

- 通过真实 actor/provider 替身，在 token 检查之后暂停旧 TextDelta；取消并 RemoveIfIdle；同 request 创建新对象；放行旧命令。新对象 backlog、history、Mode、pending、provider 次数、终态数均不变化。
- 另覆盖 callback 尚未入队/旧 actor 已退出的情况，旧对象不被重新启用。
- 对 source-aware Publish/Complete/Fail/Cancel 做同对象换代、删除重建、generation=0 和当前合法来源正反例；新流正常完成一次。
- 退役旧指针调用真实存储提交助手：新建 store 重读确认新增历史为零。
- 清理回调持有旧对象时不得删除重建后的对象，哪怕 cleanup sequence 数值相同。
- 已有订阅连续性、旧 run 序号重传、慢存储不同流并行测试保持通过。

### 4.5 替代方案与代价

仅加入口检查改动最小，但无法覆盖已执行 handler；只加 Detached 不阻止 request-only 发布重查新对象；持 broker 锁贯穿 handler 会串行化 IO 并有锁反转风险，均不采用。选定方案改动多个调用点，这是最大成本；不增加新调度层，接口只在 Go 内部改变，可按补丁回退。

## 5. D-02：选择取消目标时固定来源（FIX-02）

### 5.1 根因

`OtherConversationRequestIDs` 返回字符串列表，后续 Get、在途检查、入队分别发生；`commandEnvelopeGeneration` 对未绑定 source 在入队时取当前 generation。选择 A 的决定被套到后来 B 的状态上。

### 5.2 设计和实现约束

- 保留 `OtherConversationRequestIDs` 作候选枚举，不把枚举结果当最终授权。
- 每个候选只做一次最终目标捕获：按 §3.2 先在 broker 读锁内取得 expected 指针后释放，再持 expected stream 锁确认未 Detached、conversation_id 等于原目标会话、request_id 不等 keep、非终态且有在途工作；同时捕获 `boundStreamSource(expected.Generation)`。释放全部锁。删除必须先标记 Detached，因此无需在持流锁时回查 broker。
- 将在途谓词提取为 `streamHasInFlightWorkLocked`，原包装器调用它，避免锁内调用再次加锁的函数。原“空占位不取消”语义保持。
- 之后 `streamCommandCancel` 必须带 `source`，Intent 带目标 conversation_id。只投递到捕获的 expected 对象；删除/换代时由 D-01 拒绝。
- 沿用 `postStreamCommandWaitContextEnqueue` 的“先入队、再按 ctx 等待”。不得把跨 actor 取消移回 run handler 内，也不得持锁等待。
- 在“最终快照完成、入队之前”增加一个实例级测试 stage，锁外调用。禁止将 hook 放在绑定之前。

### 5.3 验收

捕获会话 A/request R 后暂停：① R 同对象换为 B；② R 删除后重建；③ R 同会话新代。放行后均不得取消替换任务。未换代对照必须取消一次；keep request、纯占位、其他会话不取消。请求 ctx 已取消仍正确投递原目标命令，不得丢失；双向并发回归 `TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther` 不死锁。

## 6. D-03：后台 shell 身份与 pending 身份同口径（FIX-03）

### 6.1 根因

`classifyExecReceipt` 对未知 exec_id 不会认定 current，但 `observeMissingShellExecClientMessage` 经 `backgroundShellIDForMessageLocked` 再按数字猜测，将输入的错误 exec_id 重新登记到旧 shell，绕过了首次分类。

### 6.2 匹配合同

只修改后台已存在记录的匹配与使用，不改变合法 spawn 创建后台 shell 的业务流程。保持当前 verdict 枚举，不增加协议字段。

| 输入 | 判定与副作用 |
|---|---|
| 非空 exec_id 精确命中后台记录，message_id=0 | 可接受；使用记录的 canonical 身份 |
| 非空 exec_id 命中，非零数字与该记录 OriginalMessageID 相等 | 可接受 |
| 非空 exec_id 未命中，即使数字命中 | unknown/completed/retired 按已有规则处理；绝不修改 shell，不登记该 exec_id |
| exec_id 命中但非零数字不等于记录编号 | identity_conflict，返回原类错误；不得完成工具 |
| 仅数字，能证明唯一后台记录且无当前其他工具/退役歧义 | 可接受；使用该记录完整身份，不从输入拼接 PendingExec |
| 仅数字存在重复归属或旧新歧义 | ambiguous；诊断后忽略，无副作用 |
| 两个身份都空/均未知 | 不创建记录，保持现有 missing 行为 |

“近期完成编号”可能正是同一后台工具的前台阶段已结束，不能一律拒绝，否则会吞掉合法后台 Exit；也不能把相同编号当作同一工具的证明。采用以下**确定的有限证据补充**：

- 保留当前 `RecentCompletedExecs map[uint32]time.Time`，新增并行内部 `RecentCompletedExecIdentities map[uint32]completedExecIdentity`，value 包含 `ExecID string、ToolCallID string、Generation uint64、CompletedAt time.Time`。`markExecCompleted` 在同一流锁内用真实 pending 写入二者，且先确认该 pending 仍是同一个当前工具；不得从回执输入构造此身份。
- 身份 map 与现有完成 map 同时过期、换代/初始化清理；不得有独立更长保留期，条数不得超过现有完成 map。补齐 `receipt_identity.go` 和 `recentlyCompletedExecExists` 等所有现有删除点。
- 仅数字匹配时，扫描 `BackgroundShells` 实际记录，筛选 OriginalMessageID 相等者，要求恰好一条；不能只读 ByMessageID 索引。若有当前 pending，则它的 ExecID/ToolCallID 必须与该 shell 原身份均相等；否则 ambiguous。若有退役 pending/墓碑/区间摘要，同编号视为 ambiguous。
- 若该编号仍在近期完成 map，必须同时有未过期身份记录，且后台记录和完成记录的 ExecID/ToolCallID 均非空、分别相同，Generation 与当前流相同、CompletedAt 与完成 map 一致，才证明是同一工具的前台完成；缺失/空身份/不匹配一律 ambiguous。旧测试只手填时间时必须按 ambiguous 验证，不能伪造合法来源。
- 若没有近期完成证据、没有任何其他归属证据，唯一后台记录允许纯数字兼容；来源中的旧新代隔离仍由 D-01 保证。这不承诺跨进程歧义消除。

精确 exec_id 命中时不因同编号旧摘要一刀切拒绝，但非零数字仍须与 canonical 记录一致。

### 6.3 实现落点

- 在 `receipt_identity.go` 增加针对已有后台 shell 的 locked 分类函数，返回 verdict、reason 和从记录复制的 canonical pending/shell 身份；复用已有 verdict 类型。
- `await_shell_tool.go` 的 missing ShellStream 路径在同一 stream 锁内完成“来源复核→分类→应用”，不能先返回裸指针再解锁后修改。
- 带 exec_id 时，`backgroundShellIDForMessageLocked` 不再在查询失败后回退数字；其现有四处调用做正向兼容测试。双编号一致性由上述分类函数判定，不能只修 helper 的一行 return。
- observer 不可用 `message.GetExecId()` 为已知 shell 创建新别名；所有写入采用原记录身份。
- `service.go` missing 分支需要传播身份冲突错误；保留 unknown、completed、retired 原有外部结果，不把 unknown 全部当成功。

### 6.4 验收

真实 `handleExecResult`/actor 路径覆盖表中每一行；至少验证 Exit、Stdout 和 stream_close/控制路径不旁路。错误输入前后比较 shell 状态、ExitCode、stdout、两个索引与 pending，完全不变。合法后台化→前台 pending 移除→后台 Exit 必须仍完成；不是仅测试分类函数。

## 7. D-04：退役 Task 的精确 durable 恢复（FIX-04）

### 7.1 根因和语义边界

“不能用旧回执完成新工具”不等于“不得保存旧工具已经产生的合法结果”。当前 receiptRetired 在恢复入口之前返回，将两种语义混为一谈。

本设计允许将旧结果写入其**原父会话的既有历史**，条目的 request/turn/model/tool 均来自 durable record；不会把结果认作新 pending，不启动新 provider、不重新派发 Task、不触发新轮 reconcile。

### 7.2 实现顺序

1. `handleExecResult` 保持当前 receiptCurrent 正常路径与 identity_conflict/ambiguous 拒绝策略。
2. 对 `receiptRetired`，仅当消息为现有 SubagentResult 或 ForceBackgroundSubagentResult 类型时，先尝试精确 durable 恢复；没有可信匹配仍按既有 stale 忽略。不要对 shell/read 等普通旧回执开放恢复。
3. `receiptUnknown/receiptCompleted` 已有恢复入口继续保留；不可为了修本条删除既有跨 request 能力。
4. `FindDispatch` 必须维持：非空 exec_id 精确相等；非零 message_id 精确相等；有可信 conversation 时父会话一致，否则父 request 一致；唯一匹配；不把 request 与 conversation 两者都强制相等。
5. live stream 的 conversation 在 D-01 来源复核下锁内取快照；有外来 ConversationID 且不同，拒绝。即便后续换代，durable 恢复仍只能使用这个已验证身份快照和旧 record，不能重新取新会话去找 dispatch。
6. 复用 prepare→父历史幂等追加→MarkParentCommitted；父会话不存在不重建；首终态胜出。无需为这条路径新增存储格式。
7. 历史提交成功后，活跃 checkpoint 镜像刷新必须再次检查捕获的 expected/source/conversation；若已换代/删除，仅跳过刷新，不撤销已经合法保存的旧结果。若仍有效，按 stream→conversation 锁序重读最新历史并替换镜像，避免用较早快照覆盖新历史。
8. 任何情况下都不删除/完成新 pending，不改 Mode、ProviderActive、PendingProviderAction、取消状态，不调用 `reconcileStream`。允许原会话历史追加旧身份的结果，不承诺已经发出的新 provider 请求会自动吸收它。

### 7.3 验收

- 同 request 换一代，精确旧 Task 结果确实命中 receiptRetired 分支仍能持久化；换多代进入墓碑后同样成功。
- 从新建 store 读回，结果和既有恢复批次条目只出现一次，归属旧 request/turn/model/tool；不是只统计单个 tool_result。
- 同结果重复、并发重复、不同终态竞争：沿用首终态胜出，工具派发数不增加。
- 跨 request 同父会话仍成功；错会话、错 exec_id、错非零数字、歧义、缺失父会话不写入。
- 在 durable 恢复后、镜像刷新前换代/删除：durable 结果保留，新流镜像和执行状态不被旧 callback 改写。

## 8. D-05：SwitchMode 单批提交后更新内存（FIX-05）

### 8.1 当前错误顺序

当前为“删 pending→写 tool_result→发 completed→改内存 Mode→写会话 Mode→另批写 mode metadata/prompt_context”。任何中间失败都可能留下不可重试或部分完成。

### 8.2 采用方案与数据合同

仅为 SwitchMode 成功/拒绝响应建立专用提交分支，不顺手改所有 interaction。

- 先验证响应，捕获 expected/source、pending 的 InteractionID/MessageID/ToolCallID/ModelCallID、conversation/request/turn、原 mode。验证无效不删 pending。
- 用现有构造器生成原样 `tool_result`；成功时再追加 `newModeMetadataEntry`、`newModeChangePromptContextEntry`。保留 ToolCall 编码、reasoning、ModelCallID 和现有结果文案；若正常 tool result 构造包含适用 evidence，则同批保留，不能复制一个丢字段的简化版。
- 允许只提取一个无 IO 的结果条目构造 helper，由原 appendToolResult 和新分支共用；不建立通用事务框架。
- 稳定操作键建议为 `switch-mode:` + SHA-256(JSON 数组 `[conversationID, requestID, turnSeq, interactionID, toolCallID, modelCallID]`)。每条 HistoryEntry 使用 `base + ':result' / ':mode' / ':prompt'`；适用 evidence 使用独立固定后缀。只使用已有 IdempotencyKey 字段，无 schema 变更；不得加入 UUID、当前时间或 attempt 序号。
- 同一 pending 的首次有效响应固定其目标/拒绝结果和批次：在内存保存该小型 prepared batch，重试复用，不因下一次不同响应重算。建议内部 map `PendingSwitchModeCommits`，键 InteractionID，value 含 source generation、固定 entries、targetMode/approved 和 pending 身份；生命周期与当前 pending 一致，换代清理、成功删除。它只解决同进程失败重试，不增加磁盘日志。
- 冲突重传（同 InteractionID、不同目标/批准结果）返回错误，不覆盖第一次 prepared batch，不偷偷切到另一个模式；编码时只比较业务内容，排除时间戳。

### 8.3 原子边界和处理顺序

1. 在 stream 锁内复核来源与仍是同一 pending，登记/读取 prepared batch；不修改 Mode，不删 pending。
2. 调用 `commitConversationEntries`，传固定 generation、entries 和 update 回调；成功响应在 update 设置 `ConversationFile.Mode=targetAlias`，拒绝响应不改模式。
3. 在同一个提交临界区再次验证 pending 身份。实现方式：为提交助手提供只做校验的可选 locked precondition，现有调用 nil 不变；或者专用 SwitchMode 提交函数复用其 locked 实现。**本方案选前者**，不允许调用方在外面 Lock 后再调自加锁提交函数。
4. `onCommit` 才设置 `stream.Mode`（仅批准时）、调用 `removePendingInteractionLocked`、删除 prepared batch、更新时间；需要重建执行 evidence 时使用 locked 版本。不能调用自加锁 `markInteractionCompleted`。
5. 解锁后才发一次 completed、刷新 summary/checkpoint，并沿用原恢复/完成策略。来源已经失效则停止后续发布，成功提交过的旧条目保留。**提交成功后的所有非 superseded 错误**（completed 发布、summary 同步、checkpoint 投影/排队、reconcile）必须由此专用分支在仍有原 source 的作用域明确调用 source-aware `failStreamIfNonTerminal` 收口，而不是交给当前不会自动终止同步 interaction 的 actor 通用错误分支。返回原始错误；失败收口自身再次出错时以 D-01 的 failAtSource 直接终止同来源作为兜底，两个路径使用同一终态幂等检查。checkpoint 已排队时仍按确认/超时完成失败终态。不要再次尝试同一个 SwitchMode 事务，不回滚已提交 Mode。
6. 删除此分支旧的独立 `applyApprovedSwitchMode` 保存和二次 mode 历史追加；其他调用者若存在应保持原行为，不盲目删除共享函数。

### 8.4 失败状态与重试

| 失败点 | 内存/pending | 磁盘可能状态 | 后续 |
|---|---|---|---|
| 响应无效/身份不符 | 不变 | 不变 | 返回错误 |
| 已换代/Detached | 不碰替换代状态 | 本次不新增 | superseded |
| context 写前失败 | Mode 不变，pending/prepared 保留 | 无本批新增 | 同响应重传可重试 |
| context 成功、state 失败 | Mode 不变，pending/prepared 保留；不发 completed | 本批历史可能已存在，state 仍旧 | 固定键重试，补 state、无重复 |
| 提交成功 | Mode/镜像更新，pending/prepared 删除 | 模式与本批记录一致 | 再发布完成 |
| 成功后 summary/checkpoint/传输失败 | 不回滚已提交 Mode/结果，不恢复 pending；清理本代执行等待并转失败终态 | 成功历史保留 | 专用分支按§8.3(5)负责失败收口；重传不得再次落盘/启动 |

对于已成功移除 pending 的重复 SwitchMode 响应，handler 按现有交互错误语义返回 missing；若外部入口已识别流终态则沿用既有静默忽略，不能新增一次恢复/模式事务。无论哪层返回，都不得改 Mode、加历史、启动 provider 或发第二个终态；此时原处理已经正常结束或由§8.3(5)明确失败收口，不能继续悬空。本次不增加无限期 completed interaction 账本，也不宣称网络事件 exactly-once。验收“completed 一次”是单次成功 actor 处理中的事件，不是跨断线全局一次。

### 8.5 验收

真实 actor interaction 响应链路覆盖批准、拒绝、无效目标、换代、写前失败、context/state 半写、同响应重试、冲突重传、成功重复。**提交失败时**不得出现 completed，不得启动恢复模型；提交成功后才发生下游失败时，可以已有一次工具 completed，但必须最终失败收口，不能再发第二个工具 completed 或启动重试事务。成功后 fresh store 的 Mode、tool_result、mode metadata、prompt_context 一致，计数固定。重开未经重试的半写会话只用于记录已知边界，不能期待自动修复通过。

## 9. D-06：压缩请求提交成功才激活摘要（FIX-06）

### 9.1 根因

pre-compact hook 已被标记完成；摘要函数在落盘前把流设为 active。落盘失败既未启动 goroutine，也未恢复/终止；同步 exec_result/exec_control 的 actor 错误分支不会自动 fail。

### 9.2 选择的业务行为

**本方案建议：普通存储错误明确失败本轮，不自动重跑 hook、不后台重试摘要；来源失效只忽略旧操作。** 这是需要确认的失败策略，不由低推理执行者临时选择。

### 9.3 实现

- `handlePreCompactTerminal` 在锁内读取 PendingCompaction 时，同时固定原指针 `expectedPlan`、`CurrentCompactionToken` 为 `expectedToken` 和 source，并克隆 localPlan；把这四项一起传入摘要启动 helper，不能拿旧 clone 到 helper 后再把它绑定到新的 PendingCompaction。直接入口 `startPendingCompactionSummary` 也须在同一次锁内获取这组凭据。helper 先验证来源、非终态和指针/token；summary model call ID 只生成在局部，不提前写流字段。指针只作同一内存 plan 身份比较，不持久化。
- 使用 `commitConversationEntries` 的 locked precondition（D-05 同一入口）固定来源提交 `newCompactionRequestEntry(localPlan)`。**在真正落盘的同一临界区**要求：来源有效、非终态、PendingCompaction 指针等于 expectedPlan、CurrentCompactionToken 等于 expectedToken、该 plan 的 SummaryModelCallID 为空。onCommit 才递增 token，并设置 CurrentModelCallID、ProviderActive、ProviderCancel、PendingProviderAction、SummaryModelCallID、Phase/UpdatedAt；token 与 goroutine 参数在此处固定。
- precondition 的业务不应用情况必须与存储错误区分：同代已取消/完成、plan 已替换、重复 hook 已有摘要 ID/token 不符时，返回“未应用、无错误”，外层直接取消本地 ctx 后结束，不 fail、不落盘、不启动；来源过期继续按 superseded。提交助手的 precondition 建议签名 `func() (apply bool, err error)`，nil 表示沿用原行为；调用方必须分别处理 `!applied` 与 err。D-05 的 pending 身份失效按 superseded/冲突返回，不误当普通存储错误。
- 在真正启动 goroutine 前再检查 expected/source/token/context；若检查后立即被取消，runner 自身也必须在外部 provider 调用前检查 ctx/source。不得等持锁完成外部调用；已在线性化点合法启动后才被取消的调用按既有取消处理，不承诺物理零竞态窗口。
- `applied=false` 或 superseded：仅 cancel 此函数创建的局部 ctx，不清理新代 PendingCompaction，不 fail 新流。
- 普通存储错误：再次同来源加锁，只有非终态、PendingCompaction 仍为 expectedPlan、token 仍为 expectedToken 且尚无 SummaryModelCallID 时，才清除本代 PendingCompaction、ProviderActive/ProviderCancel（如仍归本次）及阻挡 reconcile 的 pending action；若同代已取消或 plan 已替换则不清理/不 fail。锁外 cancel 本地 ctx；需要失败时在原 source 作用域调用受 D-01 保护的现有 failStream/failActiveStream 链。保留原始 IO error，错误记录写不进去也不能掩盖它。
- **存储错误的唯一收口责任与传播合同**：只有本摘要启动 helper 可以决定本次错误是否应终止原 plan。普通存储错误返回拟新增内部包装 `compactionStartSettledError{cause error}`，提供 `Error()`/`Unwrap()` 保留原 IO 因果；该类型表示“失败收口已负责处理，或原 plan 已失效而明确无需收口”，不表示客户端已经收到 end。`handlePreCompactTerminal`、exec_result/exec_control、drive/reconcile 的相关调用链只透传，不再对该类型调用 failStream。`settleActorCommandError` 必须在 `!hasResult` 和通用 provider/compaction 自动失败分支之前用 `errors.As` 识别并直接返回该错误，绝不二次失败。其他通用失败入口若接收来自此链的错误，也应先识别；不得把任意 IO error 都包装成此类型。对无等待者的异步命令保留原错误诊断，但不产生额外终态。调用方仍收到非 nil 错误，不能伪装成功。来源 superseded 和普通未应用分支继续沿用此前规则，不强行包装成磁盘失败。
- 错误清理到真正失败入队之间的同代替换窗口用一个内部布尔字段明确关闭：新增 `CompactionStartFailureClaimed`，默认 false、仅随新 generation 初始化为 false；复核 expectedPlan/token 后，在同一流锁内置 true 并清理本 plan，随后锁外完成失败 checkpoint/end。`beginPendingCompaction` 在安装 plan 前、`driveProvider` 在启动 provider 前、`reconcileStream` 在选择下一动作前均同锁检查此字段，true 时不再产生新工作，返回本代现有失败已接管的内部结果，不再触发自动失败。此结果复用上文 settled error（cause 为原错误或固定“compaction failure already claimed”诊断），不另建恢复状态机。已先替换的 plan 不置此字段；新 generation 可以正常取代，后续旧失败仍受 source 保护。测试必须覆盖失败认领先发生/plan 替换先发生两种顺序；不能仅检查后解锁再无条件 fail。
- 失败终态允许沿既有 checkpoint blob 确认/5 秒超时链路完成；必须验证最终只有一个 failed end，不能把函数返回当作客户端已收到终态。
- context 部分写入时保留诊断历史，不删除 compaction_request；不启动摘要，不重建会话。下一次用户操作是否恢复由既有流程承担，不新增后台补偿。
- 复查 `driveProvider` 的 compacted 返回分支：本次失败后不得被调用方重设为等待摘要/active。只修与上述错误返回和新激活顺序直接相关的接线。

### 9.4 验收

通过真实 pre-compact ExecResult 和 ExecControl 收尾入口各覆盖存储失败；调用到目标分支、有真实文件写入证据。断言摘要 provider 调用为零、PendingCompaction 清除、ProviderActive=false、最终一个 failed end。同来源成功对照摘要只启动一次；提交前换代时旧错误不失败新流；blob 确认与超时两条失败终态路径分别验证。

## 10. D-07：先安装同步点再触发工作（FIX-07）

- `TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun` 中，将 `r17StageGate(...commandStageExecBeforeRegistration)` 放到首次 `r17Append` 之前。
- started 通道仅证明 provider 已启动，不能证明工具尚未通过 registration。保留 gate.entered→换代→gate.open 的明确顺序。
- 清理继续使用 `t.Cleanup(gate.open)`；不通过延长 5 秒超时、固定 Sleep、重试失败测试或跳过 `-cpu=1` 解决。
- 测试通过必须同时满足：确实进入 gate；换代已发生；旧 handler 已结束；fresh store/子任务目录中旧 Task run 数为零；新轮正常终态。不能只修成“不超时”。
- 该测试自身只证明最终派发前窗口，不能用来代替 FIX-01/02 的来源路径测试。

## 11. 决策、缺口与 Design Gate

### 11.1 建议批准时一并确认的三项选择

1. D-01 使用对象退役＋源对象感知内部原语，不重写 actor，不扩大锁到整个 handler。代价是多个内部调用点需透传来源。
2. D-05 保证同进程重试收敛，不保证未经重试的半写崩溃自动恢复；不增加磁盘事务日志。若必须保证后者，本设计不得开工。
3. D-06 磁盘失败明确终止本轮，而非无限等待或隐式自动重试。已有合法历史保留。

这些选择均只在方案内提出；用户本次要求“写方案”不等于已经批准实现。外部环境和凭据授权仍独立。

### 11.2 验证与兼容适用性

- 适用：身份/状态/并发/持久化/失败/幂等/恢复/接口内部兼容/资源有界/本地证据。
- UI 布局、角色权限、新数据库 schema、迁移：N/A，本次不修改；真实 UI/桌面业务链验收不是 N/A，而是原计划环境缺口。
- 新内部 Detached/prepared batch 不持久化；prepared 数量受当前 SwitchMode pending 数约束，换代/完成清理，不设无依据新容量阈值。
- Context7：本方案依据仓库业务代码和已有测试，不涉及第三方 API 新用法；当前未使用该工具，不宣称查询过外部文档。

### 11.3 独立实现模拟记录

- 版本与时间：v1.0-draft 首轮模拟、v1.1-draft 定向复查，2026-12-16。
- 评审者：未参与主要设计的独立 general-purpose 评审代理；完整读取两份方案，首轮仅定向核对必要代码；后续只复读修订文档。未编写实现、未运行开发测试。
- 适用项：来源/对象生命周期、并发/锁序、持久化/幂等/恢复、内部接口、失败终态、验证和回退。schema迁移、UI布局、角色权限不变，N/A；目标平台验收依然是环境缺口，不是N/A。
- 正常链：请求→文本/工具→模式提交→checkpoint→终态可推演；取消目标捕获和Task持久身份/镜像隔离可推演。
- 失败/并发链：删除重建、A慢存储/B建流、SwitchMode半写重试和提交后失败、压缩检查后同代取消/换plan与原错误经actor返回，均有明确状态和测试承接。
- 回退：只撤销本轮代码增量，保留基线脏改动和已写历史；不将代码回退视为半写数据回滚。

首轮5项合同阻塞及处置：

| 模拟中需要临场决定的事项 | v1.1修订锚点 | 独立复查 |
|---|---|---|
| 持broker锁等流锁间接阻塞不同流 | §3.2：释放broker后等流锁，注册表修改TryLock重试；三方并行反例 | closed |
| 首次run落盘/第二次OpenStream/恢复来源不明确 | §4.2：固定六步，恢复入actor，一次settle | closed |
| 纯数字后台回执与近期完成记录无法证明同工具 | §6.2：精确完成身份表、同生命周期、确定判据、缺证据ambiguous | closed |
| SwitchMode提交后投影失败可能永远等待 | §8.3–8.4：专用分支负责失败收口，重传不重启事务 | closed |
| 压缩同代取消/换plan及上层二次fail | §9.3：locked precondition、源头plan凭据、settled error、失败认领；WP-07双顺序测试 | closed |

最终模拟 verdict：**本轮提出的5项文档阻塞全部closed**，没有把口头解释留给执行者补设计。这里只证明这些合同经独立实现模拟闭合，不代表源码已修改、测试通过或平台验收。

Design Readiness 已于 2026-12-16 更新为 `approved`：用户确认执行计划并指派 WP-00 进入执行，按执行计划约定视为批准 §11.1 三项选择与本实施顺序；独立实现模拟 5 项阻塞全部 closed（见上表），批准与准入记录见 `/tmp/r17-review-fix.hrz56Z/baseline/approval.txt`、`docs/process.md` 的 WP-00 小节及 `task/todo.md` 的 R17 复审整改执行登记。
