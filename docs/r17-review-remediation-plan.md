# R17 复审整改：可逐步执行的开发实施方案

> **先读此页，再读配套设计。不要从任务标题直接开始改代码。**

- 日期：2026-12-16；版本：1.1-draft（独立模拟后修订）。
- 方案状态：`planned`；配套设计状态：`review-required`，**等待用户确认，不是已获实现授权**。
- 设计真源：[r17-review-remediation-design.md](r17-review-remediation-design.md)。本文件只编排实施、测试和证据，不重新定义数据/并发合同。
- 项目根目录：`/Users/yaogj/works/ccspace/cursor-byok-main`。用户要求的 `/docs` 在此解释为该仓库 `docs/`，不是操作系统根目录。
- 活动任务：继续使用 `task/todo.md` 的 `repo-review-fixes-r11-r18`。下文 WP 是任务内部执行顺序，不是另建七套 Todo。

## 1. 完整链路状态与总路线图

### 1.1 当前用户能做什么、尚不能承诺什么

已有同请求换轮、取消批次、桥发号与墓碑实现；既有本机测试/构建证据有效。但是，旧对象删除重建、跨请求取消来源、后台 shell 身份、旧 Task 恢复、SwitchMode 提交、压缩失败等路径仍有审查缺口；新增交错测试还实际出现 20/20 同步超时。因此不能把“本机已完整收口”作为当前结论，也不能据此发布。

链路状态：

- 请求→actor→provider/工具：已有实现及部分入口测试，`verified-partial`。
- 来源隔离→回执归属→历史提交→终态：本方案修复点尚未实施，`planned`。
- macOS 本机候选：已有构建与签名证据，但只对应旧源码，整改后需要重新生成。
- Windows 真机、真实桌面、远端工作流：保持原 `pending`，不由本方案自动执行。
- 整链最低交付结论：**`verified-partial`，不是 accepted**。

### 1.2 执行顺序

| 阶段 | 内部工作包 | 结果 | 依赖 |
|---|---|---|---|
| 准入 | WP-00 | 冻结基线、建立证据、确认设计与授权 | 用户批准设计和本方案 |
| 测试修正 | WP-01 / FIX-07 | 交错 gate 在触发前安装，测试稳定且断言有效 | WP-00 |
| 来源隔离 | WP-02 / FIX-01 | 删除旧对象后不能再发布/写入新对象 | WP-01 |
| 取消隔离 | WP-03 / FIX-02 | 取消目标身份和代次在选择时绑定 | WP-02 |
| 回执归属 | WP-04 / FIX-03 | 后台 shell 不再按数字冒认身份 | WP-03 |
| 合法恢复 | WP-05 / FIX-04 | retired Task 可精确持久恢复且不改新轮执行 | WP-04 |
| 持久一致性 | WP-06 / FIX-05 | SwitchMode 单批提交后才改模式/删 pending | WP-02、WP-05 |
| 失败闭环 | WP-07 / FIX-06 | 压缩写失败明确终止，零虚假活跃任务 | WP-02、WP-06 |
| 本机复核 | WP-08 / DOC-01 | 必要回归、独立复核、候选和状态证据 | WP-01～07 |
| 平台验收 | 原三项平台任务 | Windows/桌面/远端各自真实证据 | 另行环境/授权；不阻塞文档交付，不允许借此宣称整体完成 |

共享 `actor.go/service.go/stream_source.go/checkpoint_memory.go`，**默认串行**。不得把这张表直接并行派给多个会同时编辑这些文件的执行者。

### 1.3 第一优先动作

获批后先建立证据目录并修 FIX-07，使测试同步可信；随后先关闭两个 P1 来源问题。不先做全量测试、不先重建候选、不先美化文档。

## 2. 执行者总规则

### 2.1 开工门禁

以下全部满足才能写业务代码：

- [ ] 用户已明确批准配套设计中的 D-01、D-05、D-06 选择和本实施顺序；只要求写方案不算批准。
- [ ] 设计独立实现模拟无未关闭阻塞；Design Readiness 更新为 approved 的依据明确。
- [ ] 已完整读本方案、设计、原 R17 计划、CONTRIBUTING 对应规则，以及当前 worktree 状态。
- [ ] 当前 HEAD 与基线一致；如果不同，先对照差异并由主控确认，不能覆盖更新。
- [ ] 源码包含当前 15 个未跟踪实现/测试文件；未跟踪不等于可删除。
- [ ] HOME/USERPROFILE/history 隔离；Go cache 路径在修改 HOME 前保存。
- [ ] 没有与其他执行者同时修改共享文件；没有真实客户端/账号/外部服务参与。

若不满足，输出“阻塞项、影响 WP、已核实事实、最小下一步”，停止，不自行补外部授权。

### 2.2 一次一个行为测试

每个缺陷按以下固定节奏：

1. 读本 WP 指定代码和测试；把预期失败写成具体断言。
2. 一次新增一个测试/子场景，用当前源码运行，保存 RED 日志与 exit code。
3. RED 必须失败在业务断言；编译失败、测试没找到、fixture 卡死不能当作业务反例。FIX-07 的 gate 超时是其测试缺陷本身的已知反例，不能拿它证明其他缺陷。
4. 只实现使该测试通过的设计内改动；gofmt 仅本次 Go 文件。
5. GREEN 后运行受影响既有测试。再进入下一场景。
6. 若新测试在未修源码上已 PASS，记录“覆盖补证”，不要伪造 RED；核对是否命中指定分支。
7. 同一问题修完停止追加无关优化。遇到与设计矛盾的真实代码，停止该 WP，交主控修设计。

### 2.3 禁止的快捷修复

- 不增加 Sleep/延长超时/循环重跑直到通过，掩盖 gate 问题。
- 不用 `store=nil` 代替必须落盘的失败/重开场景。
- 不只修 TextDelta 而漏掉 thinking、tool、checkpoint 和终态同类出口。
- 不让旧异步命令重新读新 generation 变合法；不把 superseded 变 nil 后继续。
- 不通过删除所有旧 pending/墓碑修回执问题；不丢掉合法恢复。
- 不在工具响应持久化前删 pending/发 completed；不在写失败后无条件清理新代状态。
- 不清空历史、覆盖用户文件、重建父会话或增加 WAL 假装跨文件回滚。
- 不执行 `git reset --hard`、`git clean`、裸 stash、checkout 整个脏文件；不提交/推送。

## 3. WP-00：基线、证据与状态准入

**目标/范围**：保留当前工作区、审核设计选择、建立本次证据目录，不改业务行为。

### 3.1 必读与登记

1. `git status --short`、`git diff --stat`、`git diff --cached --stat`、`git rev-parse HEAD`。
2. 读取 `task/todo.md` 和原计划 frontmatter：方案获批进入执行时，把 `r17-generation-commit`、`r17-receipt-identity`、`r17-followup-local` 由 completed 改为 in_progress；另三项代码阶段不连带重开；平台三项仍 pending。
3. 在原任务下登记 WP 内部顺序与该方案链接。旧 PASS 记录保留并注明“整改前证据”，不把未做过的整改写成完成。
4. `docs/process.md` 新小节记录当前审查结论和证据目录；DOC-01 的误报纠正引用设计 §2，不删除历史复盘依据。

### 3.2 隔离环境命令

以下是将来执行时的模板，本次方案编写没有执行这些测试。用 bash 一次执行环境建立块：

```bash
set -euo pipefail
ROOT=/Users/yaogj/works/ccspace/cursor-byok-main
cd "$ROOT"
ORIGINAL_GOPATH=$(go env GOPATH)
ORIGINAL_GOCACHE=$(go env GOCACHE)
ORIGINAL_GOMODCACHE=$(go env GOMODCACHE)
EVID=$(mktemp -d /tmp/r17-review-fix.XXXXXX)
mkdir -p "$EVID/home" "$EVID/logs" "$EVID/baseline" "$EVID/candidate"
{
  printf 'export ROOT=%q\n' "$ROOT"
  printf 'export EVID=%q\n' "$EVID"
  printf 'export HOME=%q\n' "$EVID/home"
  printf 'export USERPROFILE=%q\n' "$EVID/home"
  printf 'export GOPATH=%q\n' "$ORIGINAL_GOPATH"
  printf 'export GOCACHE=%q\n' "$ORIGINAL_GOCACHE"
  printf 'export GOMODCACHE=%q\n' "$ORIGINAL_GOMODCACHE"
  printf 'export GOFLAGS=%q\n' '-mod=readonly'
  printf 'export GOPROXY=off\nexport GOSUMDB=off\n'
} > "$EVID/env.sh"
git rev-parse HEAD > "$EVID/baseline/head.txt"
git status --short > "$EVID/baseline/status.txt"
git diff --binary > "$EVID/baseline/unstaged.patch"
git diff --cached --binary > "$EVID/baseline/staged.patch"
git ls-files --others --exclude-standard > "$EVID/baseline/untracked.txt"
go version > "$EVID/baseline/go-version.txt"
printf '证据目录：%s\n' "$EVID"
```

- 每次新 shell 都 `source` 本次明确记录的 `env.sh`，不能假设上次 export 仍存在；只 source 自己刚写的文件。
- 离线缺依赖时停止并报 env gap，不擅自联网安装。
- patch 不含未跟踪正文；另在 `$EVID/baseline` 保存所有将修改的文件副本（包括未跟踪文件），或使用主控批准的逐文件备份。不得把 patch 当完整备份。
- 证据包含源码可能敏感，只保存在本机，不上传。

### 3.3 单命令日志模板

```bash
# 已 source 本次 env.sh；当前目录为 ROOT。
set -o pipefail
set +e
go test -count=1 -timeout=120s ./internal/backend/forwarder \
  -run '^TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun$' \
  2>&1 | tee "$EVID/logs/wp01-red.log"
rc=${PIPESTATUS[0]}
set -e
printf 'wp01-red EXIT=%s\n' "$rc" >> "$EVID/status.txt"
# RED 预期非零，但必须人工确认失败断言；GREEN 必须 rc=0。
```

不要以 tee 的退出码代替 go test；不要用一次最终脚本 exit 0 代表所有步骤成功。

**验收**：源码/工作区基线、未跟踪文件备份、环境、设计批准记录均可查。

**文档/回退**：只更新准入状态与证据链接；本阶段无业务回退。已有改动不动。

## 4. WP-01：修复测试同步（FIX-07）

**目标**：提供能可靠命中“派发前换代”窗口的测试。设计：D-07。

**文件**：仅 `internal/backend/forwarder/review_followup_test.go`；除非发现现有 gate helper 真缺陷，不改生产 hook。

### 执行步骤

1. 读 `TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun`、`r17StageGate`、`r17Gate.arrive/open`。
2. 保存原测试 `-cpu=1 -count=1` 的失败日志；已有 review 的 20 次失败可作为补充，不需要再故意等 100 秒。
3. 将 gate 创建移到首次 `r17Append` 前，仍在 harness 建立之后。其余 provider handler、换代和 run 目录断言不删除。
4. 保持 gate.entered 等待后再调用 `r17StartSecondTurn`；确认 generation 已增长后才 gate.open。
5. 保留 cleanup 解锁；测试结束等待旧 handler 结算，避免误以为尚未发生的异步写入不存在。
6. 运行下述绿色验证，失败即停，不继续 WP-02。

```bash
go test -count=20 -cpu=1 -timeout=180s ./internal/backend/forwarder \
  -run '^TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun$'
go test -race -count=5 -timeout=180s ./internal/backend/forwarder \
  -run '^TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun$'
```

**验收**：20 次单核和 5 次 race 全通过；暂停点确实命中；旧 Task run 为零；新轮正常终态。禁止删掉最后持久化断言。

**文档**：记录 RED 失败原因与 GREEN 命令；不宣称已修复来源隔离。

**回退**：仅撤销本 WP 的测试行改动；保留失败证据，任务不能标完成。

## 5. WP-02：阻断已删除对象与重查新对象（FIX-01）

**目标**：来源绑定从 provider/actor 一直传到发布、终态和提交边界。设计：D-01、共享约束 §3。

**主要文件**：`types.go`、`stream_source.go`、`broker.go`、`actor.go`；发布接线落点见设计 §4.3；测试建议新增 `r17_review_source_test.go`，避免继续往超大测试文件堆所有新场景。

### 5.1 先写三组测试

拟新增顶层测试名（测试文件在 forwarder 包，复用现有 harness）：

1. `TestR17ReviewRemovedProviderCannotPublishToReplacement`：两个子场景，旧事件已过 token 检查/旧 actor 已退出；通过 provider sink 和 actor 投递，不直接只调 Publish。
2. `TestR17ReviewRemovedSourceRejectsMutations`：表驱动 Publish、Complete、Fail、Cancel、历史提交、actor 重建；覆盖 generation=0、同对象换代和不同对象重建，带当前来源合法对照。
3. `TestR17ReviewOldCleanupCannotRemoveReplacement`：旧 cleanup source/sequence 与新对象数值重合，旧 callback 不删除新对象。

### 5.2 核心失败场景操作顺序

1. harness 正常首次请求；本地 provider 输出标记 `old-only-marker`，在 `commandStageProviderTokenPassed` 暂停；hook 必须先安装。
2. 保存旧 stream 指针、source、generation、已有 backlog 前缀。通过 broker 当前取消接口取消旧流，并确保无订阅者后 `RemoveIfIdle` 真返回 true。
3. 同 request 新建流，断言指针不同；填入可辨识新状态 `new-only-marker`、新 Mode、pending、checkpoint。新对象保持可接收事件，而非终态，以免终态过滤掩盖缺陷。
4. 放行旧事件并等待旧 sink 返回。新对象所有快照不变；不能只检查没有 data race。
5. 独立发送新来源事件，证明修复不是把全部消息丢掉。
6. 真实 store 重开确认旧指针失效后没有额外历史；保留失效前已合法历史。

### 5.3 实现顺序

1. 增加 `Detached`，修正删除临界区及所有 source 判定；先跑对象退役原语测试。
2. 增加四类 source-aware broker 原语，严格按设计§3.2先查指针、释放 broker 锁再等流锁，并用不可逆 Detached 证明删除边界；OpenStream/RemoveIfIdle 使用 TryLock 失败后释放 broker、在锁外等待、重新查询的协议。不得让发布线程持 broker 读锁等 A 流慢磁盘，间接堵住 B 流。补 `TestR17ReviewRemovedSourceRejectsMutations` 的三方并行子场景：A 持流锁慢写、发布者等待 A、B 创建/发布仍能完成。允许专用短 helper，不建立通用锁框架。
3. 将延迟 terminal cleanup 改为捕获 expected/source/sequence，删除前按同一协议复核。
4. actor 出队把 expected stream 写入内部 intent；来源判定比较 expected 指针；`ensureStreamActor` 拒绝 Detached。生产 `streamForIntent` 在首次选中目标时返回固定 source，后续跨请求取消等待不改变它。
5. 改造 publishCheckpoint/tool completed/terminal helper 签名，逐个调用者透传 expected/source；异步任务保留启动 source。
6. 逐文件迁移设计 §4.3 清单。编译报错用于发现遗漏，但编译通过不代表所有 request-only 调用消失。
7. 按设计§4.2“首次 run 与已落盘恢复固定合同”实施：SaveConversationWithEntries/ReplaceEntries 在 expected 锁内复核并写入；成功后锁外立即 markPersisted；startPersistedRun 不再无条件 OpenStream，改为来源绑定刷新；Bidi recoverable 投递 `streamCommandResumeRun` 并沿用一次 settle。增加真实 BidiAppend 写前删除、写后删除、重复恢复子场景，保留旧合法落盘不重复。不得自行把整个 run handler 放进 broker/stream 大锁。
8. 记录接线清单，运行已有来源/取消/订阅/序号重传测试。

### 5.4 检查命令与人工复核

```bash
rg -n 'broker\.(Publish|Complete|FailEvent|Cancel|publishForGeneration|cancelForGeneration)\(' \
  internal/backend/forwarder -g '*.go' -g '!**/*_test.go'
rg -n 'boundStreamSource\(|currentStreamGeneration\(' \
  internal/backend/forwarder -g '*.go' -g '!**/*_test.go'
go test -count=1 -timeout=180s ./internal/backend/forwarder \
  -run '^(TestR17ReviewRemoved|TestR17ReviewOldCleanup|TestR17StaleCommand|TestR17BrokerGeneration|TestR17BidiAppendDequeued|TestR17Dequeued)'
```

搜索结果逐条分类：合法外部即时入口、只读用途、已迁移、仍遗漏。不是要求所有字符串为零；不得删除管理接口来制造零结果。

**验收**：三组新测试 RED→GREEN；源对象、generation、token 均有正反例；无旧来源生产写入旁路；没有 broker 锁覆盖磁盘 IO，没有反向锁。

**文档**：记录来源接线表与未覆盖场景。当前 WP 完成不等于 `generation-commit` 全部完成，还依赖 WP-03、06。

**回退**：按 WP-02 基线逐块撤销本轮 source 接线，不能还原整个已有脏文件；依赖 WP 尚未开工时回退，已开工则一起撤销本轮依赖改动。

## 6. WP-03：取消目标捕获与入队（FIX-02）

**目标**：取消的是选择时的任务，不是入队时碰巧的新任务。设计：D-02。

**文件**：`actor.go`、必要的 broker 目标捕获 helper、`interleave_test_hooks.go`；测试建议 `r17_review_cancel_source_test.go`。

### 步骤

1. 新增 `TestR17ReviewCrossRequestCancelKeepsCapturedSource`：捕获会话 A/request R 后用新测试 stage 暂停，OpenStream 同对象换 B，然后放行。修前断言 B 错误变 canceled，修后 B 不变。
2. 将同场景扩为删除重建和同会话换代子场景；不要只证明不同会话比较有效。
3. 提取 locked 在途判断，最终捕获同时检查注册对象、会话、keep、非终态、在途和 generation。
4. 在锁外 stage 暂停；发送 command.source，不改 enqueue-first 语义。
5. 新增 `TestR17ReviewCrossRequestCancelControls`：未换代取消一次、keep/其他会话/空占位不取消、ctx 已取消仍投递原目标。
6. 运行已有并发双 run 回归，确认没有把取消移回会死锁的位置。

```bash
go test -count=10 -cpu=1,4 -timeout=180s ./internal/backend/forwarder \
  -run '^(TestR17ReviewCrossRequestCancel|TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther)'
```

**验收**：取消控制组仍有效，旧 source 组新任务状态/历史/终态数全部不变；无死锁；不得用“不再发送所有跨请求取消”通过。

**文档/回退**：记录捕获点与 hook 命中；仅回退本 WP cancel 捕获改动，不撤销已验收的 D-01 基础。

## 7. WP-04：后台 shell 精确匹配（FIX-03）

**目标**：错误身份不修改后台工具，同时合法后台结果不被吞。设计：D-03。

**文件**：`receipt_identity.go`、`await_shell_tool.go`、`service.go` missing 结果/控制和 markExecCompleted 路径、`types.go`、`broker.go`/run 初始化中的完成证据清理；测试建议 `r17_review_shell_identity_test.go`。

### 步骤

1. 新增 `TestR17ReviewBackgroundShellReceiptIdentity`，先仅写未知 exec_id＋已有数字的 Exit 子场景：实际 handler 处理后，shell 的 Status、ExitCode、两个索引应不变。修前必须看到错误变化。
2. 增加正确 exec_id/数字、仅 exec_id、双编号冲突、仅数字唯一、数字歧义、空身份子场景。使用两条后台记录构造真实歧义，不依赖 map 覆盖后“看似唯一”。
3. 实现 locked 后台分类器，返回 canonical pending；拒绝时不得把输入 exec_id 注册成别名。按 D-03 增加与现有近期完成时间表同生命周期的精确身份表，markExecCompleted 用真实 pending 写入；所有过期/换代/初始化删除同步两表。数字输入遇到完成时间但没有可验证同工具身份时必须 ambiguous。
4. 修改数字 fallback helper，并逐个检查它的四处现有调用，保证 force background 与正常 stdout/exit 不回归。补近期完成属于自身/属于另一工具/只有时间无身份三个子场景；只有第一种允许纯数字继续完成。
5. handler 传播 conflict，unknown/completed/retired 的不修改行为符合设计表。
6. 新增 `TestR17ReviewBackgroundShellLifecycleStillCompletes`：正常启动→后台化→前台 pending 移除→迟到 Stdout/Exit；断言正常完成、数字兼容路径没有被一刀切关闭。另覆盖控制消息。

```bash
go test -count=1 -timeout=180s ./internal/backend/forwarder \
  -run '^(TestR17ReviewBackgroundShell|TestClassifyExecReceipt|TestExecReceiptAfterRecordEviction|TestR17InterleaveExecControl)'
```

**验收**：错误输入零状态差异；合法后台流仍完成；冲突有可诊断 reason；没有新增协议字段或改变数字发号。

**文档/回退**：保存输入身份、分类与副作用断言，不保存真实命令内容。回退本 WP 身份分类/observer 接线，保留测试与证据。

## 8. WP-05：退役 Task 恢复（FIX-04）

**目标**：旧 Task 的合法结果只进入其原历史，不成为新轮工具结果。设计：D-04。

**文件**：`service.go`、`subagent_recovery.go`，必要时仅复用 `subagent_store.go` 查询不改身份规则；测试建议扩 `subagent_idempotent_test.go` 或新 `r17_review_subagent_recovery_test.go`。

### 步骤

1. 先读现有跨 request、错身份、重复/首终态测试及 `FindDispatch`。写下它是“conversation 优先，否则 request”的事实，不改成两个同时匹配。
2. 新增 `TestR17ReviewRetiredSubagentResultPersists`：真实派发并建立 durable run，未回结果就同 request 换轮，确认旧 pending 归属上一代且分类为 retired，投递精确结果，fresh store 应找到旧身份结果。修前失败应是结果缺失，不是 fixture 没进入 retired。
3. 同测试增加墓碑、多轮、ForceBackgroundSubagentResult 子场景。
4. 在 receiptRetired 分支只对两类子任务消息尝试恢复。恢复错误向上传播；没有匹配保持 stale 忽略。
5. 锁内捕获当前流可信会话和 source；恢复函数不得中途重取新会话来认定旧 dispatch。
6. durable 提交完成后，source-aware 刷新镜像；换代则跳过，禁止 reconcile/重新派发/修改新 pending。
7. 新增 `TestR17ReviewRetiredSubagentIdentityAndIdempotency`：错会话/错 exec/错数字/歧义/缺父会话；同结果重复与首终态竞争；检查整个恢复批次，不仅 tool_result 数量。
8. 新增 `TestR17ReviewSubagentRecoveryRefreshRespectsSource`：恢复提交后刷新前暂停并换代，新代内存不变，旧 durable 结果保留。

```bash
go test -count=1 -timeout=180s ./internal/backend/forwarder \
  -run '^(TestR17ReviewRetiredSubagent|TestR17ReviewSubagentRecovery|TestLateSubagentResult|TestAppendSubagentToolResultIdempotent|TestRecoverSubagentTerminalPrepared|TestR17SubagentPrepared)'
```

上述旧测试前缀已核对 `subagent_idempotent_test.go`，覆盖跨请求、身份拒绝、首终态和持久恢复。执行时仍用 `go test -list` 核对发现列表；不能用零匹配证明通过。

**验收**：同 request retired 与跨 request 两条恢复均可用；结果归属旧身份且只一次；新轮执行状态不变；只有 durable 精确匹配能恢复。

**文档/回退**：记录“历史合法追加”和“新轮执行状态不变”的区别。只回退新增 retired routing/source-aware 刷新，不删已落盘合成测试证据，更不能删真实 run 数据。

## 9. WP-06：SwitchMode 提交与失败重试（FIX-05）

**目标**：批准的模式与历史一致，存储失败不丢 pending、不先宣布完成。设计：D-05。

**文件**：`interaction_tools.go`、`checkpoint_memory.go`、`types.go`、`broker.go`/run 初始化中的 prepared 清理，必要的无 IO tool result 构造；测试建议 `r17_review_switch_mode_test.go`。

### 9.1 前置核对

- 现有 `commitConversationEntries` 的 `onCommit` 已持锁，不得再调用 markInteractionCompleted。
- store 是真实双文件；故障注入复用 `cancel_batch_test.go` 写前/context 后 state 失败方法。
- 本方案不承诺未经重试的崩溃恢复。用户若不同意此边界，WP-06 不得编码。

### 9.2 TDD 顺序

1. `TestR17ReviewSwitchModeCommitBeforeCompletion`：批准/拒绝正常路径；通过 actor 消费响应；拦截提交前检查 pending 存在、Mode 旧值、没有 completed。提交成功后检查三条主记录/适用 evidence、Mode、pending 与一次完成。
2. 第一个失败子场景：context 写前失败，响应返回错误；Mode/镜像/pending 不能提前变化，completed/provider 启动为零。
3. 实现专用 SwitchMode 分支、prepared batch、固定幂等键和 locked precondition。原其他 interaction 流程不顺手改。
4. 用 `commitConversationEntries` 一批写结果/模式/提示，update 改持久 Mode，onCommit 改内存并移 pending/prepared；发布移到提交之后。此后 completed/summary/checkpoint/reconcile 的非 superseded 错误必须由 SwitchMode 专用分支执行 D-05§8.3(5) 的来源绑定失败收口，不依赖 actor 默认处理。
5. `TestR17ReviewSwitchModeWriteFailureRetry`：写前失败、context 成功/state 失败两个子场景，恢复存储后重传相同响应；fresh store 计数不增，state Mode 修复。对半写第一次新建 store 读取结果如实断言“context 可已写、state 旧”，不是误写为全回滚。
6. `TestR17ReviewSwitchModeConflictAndSupersede`：prepared 后不同目标/批准结果被拒；提交前换代不触新代；成功重复不重复落盘；非法目标不消费 pending。
7. 全量列出所有 commitConversationEntries 调用，新增 precondition 参数现有调用传 nil；把错误注释改为真实跨文件边界。不能把 applied=true 且 err!=nil 当成功，必须同时检查。
8. 验证 prepared map 换代/删除/成功清理，无无限增长；不为旧进程数据补写新格式。
9. 在 `TestR17ReviewSwitchModeCommitBeforeCompletion` 增加提交成功后 summary/投影/排队失败子场景：fresh store 仍为新模式，pending 已消费，最终恰好一个 failed end；handler 级重传 missing 或外部终态入口忽略均不得新落盘/新模型/第二终态。再加失败收口前换代对照，不能失败新流。

```bash
go test -count=1 -timeout=180s ./internal/backend/forwarder \
  -run '^(TestR17ReviewSwitchMode|TestCancelBatch|TestR17StaleCommandHistory|TestClassifyInteractionReceipt)'
```

**验收**：正常与失败顺序符合 D-05；内存只有提交成功后改变；固定批次同进程重试收敛；fresh store 模式与三条主记录一致；拒绝切换不生成模式提示；无死锁。

**文档/回退**：记录半写限制和错误返回，不把“单批”写成“事务”。回退只恢复本轮 SwitchMode 路径/内部 prepared，不删已存在历史；如更改期间出现新真实数据，停止回退操作交主控。

## 10. WP-07：压缩写失败闭环（FIX-06）

**目标**：摘要请求未提交时不启动摘要，失败后不是永远 compacting。设计：D-06。

**文件**：`compaction.go`、`types.go`、`actor.go` settle/reconcile、`broker.go` 新代重置、直接受影响 `service.go` 失败收口/driveProvider 分支，D-01 来源接口；测试建议扩 `compaction_generation_test.go` 或新 `r17_review_compaction_failure_test.go`。

### 步骤

1. 新增 `TestR17ReviewCompactionRequestFailureTerminates`，通过真实 precompact hook 回执进入，不直接只调 summary helper。先测 ExecResult 写前失败：summary provider 次数为零，最终 failed 一次，PendingCompaction 清空。
2. 扩充 ExecControl 入口、context 成功/state 失败、blob 确认和 blob 超时子场景。不要以函数返回 error 代替终态断言。
3. 将 summaryID/plan/context 先放局部；保存 expectedPlan 原指针和 expectedToken。复用 D-05 的 locked precondition，在同一提交锁内检查来源、非终态、同 plan、同 token、SummaryModelCallID 为空；成功 onCommit 才激活，锁外启动。同代取消/替换 plan/重复 hook 是不应用，不是磁盘错误，不得 fail 已取消流。
4. applied=false 只取消本地 context；普通存储错误仅在仍是同 source＋同 plan/token＋非终态时清理并认领失败。按 D-06 增加 `CompactionStartFailureClaimed` 及 begin/drive/reconcile 三处禁止继续工作的接线，并随新 generation 重置。错误以 `compactionStartSettledError` 保留原 IO 因果，相关上层与 `settleActorCommandError` 在通用失败分支前识别，禁止二次 fail；同代 plan 已替换的情况只报原错误，不能经过上层再终止新 plan。
5. `TestR17ReviewCompactionSupersededFailureDoesNotFailNewTurn`：提交前或错误收口前换代/删除，替换流无失败事件、无清理副作用；再加同代 plan 替换子场景，让原 IO 包装错误真实经过上层和 actor settle，替换 plan 保持运行。另测失败认领先发生时，同代后续 begin/drive/reconcile 不产生新任务而失败终态仍正常完成。
6. `TestR17ReviewCompactionSuccessStartsOnce`：成功提交后摘要一次；重复 hook 不重复启动；首次检查后、提交前同代取消/替换 plan 必须零新增请求/零摘要、不重新 active；提交成功后启动前取消不产生有效摘要结果。取消路径保留唯一 canceled end，不能再追加 failed end。
7. 检查调用方不会把失败状态重新设回 compacting/provider active；不改变其他压缩算法和历史格式。

```bash
go test -count=1 -timeout=180s ./internal/backend/forwarder \
  -run '^(TestR17ReviewCompaction|TestR17PreCompact|TestR17CompactionSummary|TestCompaction)'
```

**验收**：普通写失败可观察到唯一失败终态、无假活跃摘要；旧源失败不影响新代；成功对照运行一次；半写历史保留不伪回滚。

**文档/回退**：明确失败原因、两种 hook 入口、checkpoint 确认与超时的证据。回退本 WP 激活/失败顺序，保留源码来源基础，不改真实存储。

## 11. WP-08：分层验收、候选与状态收口

**目标**：以新源码对应的新证据关闭本地整改，不复用旧产物冒充新版。

### 11.1 先确认测试被真正发现

本方案拟新增的 16 个顶层测试如下；若获批设计导致必要改名，先同步此列表，不允许偷偷漏项：

```text
TestR17ReviewRemovedProviderCannotPublishToReplacement
TestR17ReviewRemovedSourceRejectsMutations
TestR17ReviewOldCleanupCannotRemoveReplacement
TestR17ReviewCrossRequestCancelKeepsCapturedSource
TestR17ReviewCrossRequestCancelControls
TestR17ReviewBackgroundShellReceiptIdentity
TestR17ReviewBackgroundShellLifecycleStillCompletes
TestR17ReviewRetiredSubagentResultPersists
TestR17ReviewRetiredSubagentIdentityAndIdempotency
TestR17ReviewSubagentRecoveryRefreshRespectsSource
TestR17ReviewSwitchModeCommitBeforeCompletion
TestR17ReviewSwitchModeWriteFailureRetry
TestR17ReviewSwitchModeConflictAndSupersede
TestR17ReviewCompactionRequestFailureTerminates
TestR17ReviewCompactionSupersededFailureDoesNotFailNewTurn
TestR17ReviewCompactionSuccessStartsOnce
```

另有修复后的既有 Task gate 测试，共 17 个本轮直接门禁。16 是本方案测试名约定，不是声称当前仓库已有这些用例。每个子场景数由测试表明确，不能删子场景凑顶层数量。

```bash
go test -list '^TestR17Review' ./internal/backend/forwarder
```

将发现列表与上表逐项对照，再跑 `-v` 或 `-json`，逐项确认 PASS；没有 `go test` 失败不代表没有 SKIP。

### 11.2 必跑本机矩阵

每步单独日志和 exit code；只有受影响代码稳定后集中跑一次。若失败，修范围内根因后只复跑受影响层；末次代码变化后必须补充有效证据。

```bash
# 新增交错/失败测试的调度稳定性
go test -count=10 -cpu=1,4 -timeout=10m ./internal/backend/forwarder \
  -run '^TestR17Review'

# 原 R17 与新整改逻辑竞态
go test -race -count=5 -timeout=15m ./internal/backend/forwarder \
  -run 'TestR17|TestBidiAppend'

# 共享 forwarder 最终回归
go test -race -count=1 -p 1 -timeout=15m ./internal/backend/forwarder

# 根模块契约/编译/静态检查
go test -count=1 -p 1 -timeout=20m ./...
go vet -p 1 ./...

# 改动影响的 bridge/core 及 agent 调用链
go test -race -count=1 -p 1 -timeout=15m ./internal/backend/agent/...

git diff --check
git diff --cached --check
```

- 模块、前端、构建配置未变且源码/依赖指纹一致时，三个独立模块与前端既有 PASS 可复用，登记适用性；不要每个 WP 重跑全部。
- 如果 Go 导出绑定、前端资源、依赖或模块接口确实变化，先判断是否越界，再补相应 `npm run build`/`yarn test` 和模块测试。未变部分没有必要重复。
- 全包竞态测试成功不证明没有逻辑时序错误，仍须保留各交错断言。

### 11.3 独立审查

由未参与对应实现者复查本轮 diff 与 17 个门禁，限定问题：

1. 旧来源是否仍能通过 request-only helper 重查新对象；删除后旧指针是否可写历史。
2. 锁序、onCommit 重入锁、持锁 mailbox/provider/磁盘全局串行问题。
3. 回执是否仍可旁路；合法 Task/后台 shell 恢复是否被过度拒绝。
4. SwitchMode partial write 重试和压缩失败终态是否真的到达真实入口。
5. 测试是否装 gate 太晚、直接 handler 绕开生产来源、只查内存未查新 store。

只审新 diff 与未关闭风险，不重复全仓无限审查。任何 P1/P2 未关闭则 local 不 completed；报告要区分新增回归与既有同范围未解决问题。

### 11.4 源码指纹与候选构建

先固定源码清单，再构建，最后重复清单；文档和产物单列，避免旧脚本 `-not -name 'docs/process.md'` 实际没排除却声称排除。

将下列 Python 片段分别在构建前后运行，输出文件分别命名 `source-before.sha256` 与 `source-after.sha256`。脚本只读仓库、输出到终端，由 shell 重定向到证据目录：

```python
import hashlib
import pathlib
import subprocess

root = pathlib.Path.cwd()
raw = subprocess.check_output([
    'git', 'ls-files', '-z', '--cached', '--others', '--exclude-standard'
])
paths = sorted(set(p.decode('utf-8') for p in raw.split(b'\0') if p))
for name in paths:
    # 文档/计划和候选单列，不冒充源码；包括所有跟踪与未跟踪的代码。
    if name.startswith(('docs/', 'task/', '.cursor/plans/', 'bin/')):
        continue
    path = root / name
    if not path.is_file():
        print(f'MISSING  {name}')
        continue
    print(hashlib.sha256(path.read_bytes()).hexdigest() + '  ' + name)
```

使用 `python3 -I` 执行。`MISSING` 需对照基线，不能当正常哈希；`cmp` 两份清单必须相同。另记录完整 git status 和文档 diff。

macOS arm64 候选命令（从现有 Taskfile 核实，仍在隔离环境）：

```bash
APP_VERSION=$(go run ./scripts/release version -config ./build/config.yml)
test "$APP_VERSION" = '2.4.0'
GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 \
  CGO_CFLAGS='-mmacosx-version-min=10.15' \
  CGO_LDFLAGS='-mmacosx-version-min=10.15' \
  MACOSX_DEPLOYMENT_TARGET=10.15 \
  go build -tags production -trimpath -buildvcs=false \
  -ldflags="-w -s -X cursor/internal/buildinfo.Version=$APP_VERSION" \
  -o "$EVID/candidate/cursor-byok" .
file "$EVID/candidate/cursor-byok"
go version -m "$EVID/candidate/cursor-byok"
shasum -a 256 "$EVID/candidate/cursor-byok"
codesign --verify --strict "$EVID/candidate/cursor-byok"
codesign -dv --verbose=4 "$EVID/candidate/cursor-byok"
```

- 若版本已变，不改回 2.4.0，也不无视断言；报告基线变化。
- 不执行二进制 `--version`，此程序会启动 GUI。只检查构建参数和产物元数据。
- 写新证据目录，不覆盖旧候选。需要更新 `bin/review2-macos-arm64/cursor-byok` 时由主控先核验并授权替换，不自动覆盖。
- 记录字节大小、完整 SHA-256、thin/universal、架构、Go 版本与签名类型。ad-hoc 不是开发者证书签名。

### 11.5 收口文档与状态

只在相应验收全部成立后更新：

- `r17-generation-commit`：WP-02、03、06 的设计目标和关联回归全部通过且独立复查无阻塞。
- `r17-receipt-identity`：WP-04、05 全通过。
- `r17-followup-local`：WP-01、07、08 全通过，源码与候选指纹一致；可仅声明“本轮七项整改的本机验收完成”。
- 原取消批次/墓碑任务保持专项结论；本方案引入的回归若影响它们，必须先修复后保留 completed。
- Windows、桌面、远端仍 pending；整体仍 verified-partial，不因本机收口改变。

DOC-01 具体编辑要求：

1. 在 `task/todo.md` 的原任务追加最新裁定，明确此前 completed 过早、现有新状态和本方案链接；历史日志保留。
2. `docs/process.md` 只保留一份详细执行证据，包含命令、exit、失败断言、源码/候选、未覆盖范围；其他文档引用。
3. 纠正 `clearPendingProviderCompletion` 误报：注明内部已同锁 guard，是此前分析遗漏，不是这次又修好了。
4. 纠正“排除两份文档”的旧指纹说明：当时清单实际包含它们，测试时 before/after 相同仍有效；不要因此抹掉真实 PASS。
5. `docs/lessons.md` 只沉淀两条可复用模式：同步点须先于触发安装；运行通过不等于覆盖所有承诺，发布入口必须携带来源对象而非仅 request_id。已有同义条目则更新不重复。

**回退**：不覆盖旧候选，无部署回退；代码只按本次 WP 备份逐块撤销，不触及之前 46 项改动。任何失败保留证据，不能用回退后旧 PASS 冒充新方案通过。

## 12. 五层追踪与验收清单

| 用户链路目标 | 原计划需求 | 设计 | 执行包 | 必须取得的证据 |
|---|---|---|---|---|
| 旧流不污染替换流 | §3 来源绑定/事件终态 | D-01 | WP-02 | 真 actor/provider 删除重建反例＋合法新事件对照＋fresh store |
| 取消不误伤后来的任务 | §3 确定目标时绑定 | D-02 | WP-03 | 捕获后换代/删除交错＋正常取消＋双向并发 |
| 回执不完成错误 shell | §5.2 不降级猜测 | D-03 | WP-04 | handler 身份矩阵＋真实后台生命周期 |
| 旧 Task 合法结果不丢失 | §5.2 保留合法恢复 | D-04 | WP-05 | retired 分支＋durable 重开/幂等＋新代无执行副作用 |
| 模式结果与持久状态一致 | §3 成功才更新内存 | D-05 | WP-06 | 真文件两故障点＋同响应重试＋拒绝/冲突/换代 |
| 压缩失败不永久等待 | §3 延迟路径/失败终态 | D-06 | WP-07 | 两个 hook 入口＋零摘要＋唯一失败 end |
| 测试和完成声明可信 | §2 检查点、§6/7 | D-07、设计§2 | WP-01/08 | 单核20次＋race＋独立复核＋新源码候选匹配 |

每行状态在实施前均为待实施/待补证。表内测试名、命令、步骤不是已经完成的证据。

### 12.1 执行者每个 WP 的返回格式

```text
WP：
代码基线：HEAD + 工作区指纹
实际修改文件：
实现的设计条款：D-xx
RED：命令、exit、失败测试和具体断言（或说明覆盖补证）
GREEN：命令、exit、实际发现/通过/失败/跳过数
真实入口：BidiAppend / actor / handler / helper（如实区分）
持久化：是否真实写入、是否由新 store 读回
状态/副作用：新代/旧代分别发生什么
未完成项：feature / test / data / env / permission-secret / product-decision gap
回退材料：
下一步：
本 WP 是否满足验收：是/否，不能只写“已完成”
```

### 12.2 必须停下升级的情况

- 设计无法消除错误而必须增加公开字段、持久化 schema、事务日志、依赖或权限。
- 出现新轮污染、工具重复执行、真实数据修改或跨对象历史覆盖。
- 来源接线需要在全局 broker 锁内跑存储/provider，或互相取消产生死锁。
- 对半写重试、首终态胜出、跨 request 恢复需临时重新决定语义。
- 所需测试不能命中目标分支，只有 timeout/编译错；不得强行宣布根因已复现。
- 依赖缺失需网络、缺真实环境、远端授权或安装权限。
- 发现超范围问题：只报告具体触发条件，不搭车修。

## 13. 方案交付与独立模拟记录

本轮用户授权的是编写方案，故当前没有修复代码、没有执行上述开发测试、没有将原任务状态改成整改已完成。

- 设计版本：v1.1-draft。
- 作者事实校准：已读取 broker/actor/source/回执/交互/存储/恢复/压缩相关代码与现有测试；持久化三条路径由独立只读调查补充事实，不是实现授权。
- 运行事实：沿用上一轮 review 已执行的 FIX-07 单核20次失败；其他缺陷是代码链路确认，不宣称运行复现。
- 独立实现模拟：已完成首轮和针对修订的复查。发现的锁等待、首次run/恢复、shell数字归属、SwitchMode提交后失败、压缩plan/错误传播5项合同阻塞均经文档修订并独立确认为closed。完整记录只保留在[设计§11.3](r17-review-remediation-design.md#113-独立实现模拟记录)，不复制评审日志。
- 文档静态检查：本地引用目标存在；代码围栏成对；12段bash示例通过`bash -n`；Python清单示例可编译；16个拟新增顶层测试名唯一；现有回归前缀已对源码静态核对；新增文档空白格式检查通过。上述不等于运行测试，所有开发/构建命令仍待执行。
- 待用户确认：设计§11.1三项选择及本文执行范围。当前仍planned/review-required；确认后才允许从WP-00进入实现。
