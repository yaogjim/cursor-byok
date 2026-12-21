# 项目实施进展

> 本文档记录项目当前状态、待完成事项、版本完成情况和时间线，是面向维护者的进展摘要。
> 详细实施阶段、逐步要求、路径范围和验收标准以 `[task/todo.md](../task/todo.md)` 为准。
> 每个阶段通过验收后，必须在同一次收尾中更新 `task/todo.md` 的执行结果和本文档的进展归档；没有验证证据的事项不得标为完成。
> 当前状态依据：仓库、Git 历史、项目计划及 2026-08-22 / 2026-08-24 / 2026-08-25 / 2026-08-26 会话运行记录。

## 一、待完成的内容

### v2.6.0 发布（2026-12-21）

- 版本来源：`build/config.yml` 的 `info.version` 由 2.5.0 升至 2.6.0；执行 `PATH="$HOME/go/bin:$PATH" task common:update:build-assets` 同步 `build/darwin/Info.plist`、`Info.dev.plist`、`build/windows/info.json`、`wails_tools.nsh`、`wails.exe.manifest`、`build/linux/nfpm/nfpm.yaml`；`go run ./scripts/release version -config ./build/config.yml` 输出 2.6.0，回读 `build/` 均为 2.6.0、无 2.5.0 残留；`release-notes.md` 重写为 v2.6.0。
- 随本次发布的内容：默认开启启动更新检查并以 Markdown 呈现更新说明；渠道切换与取消按代次隔离并记录实际渠道与回退；历史导入校验附件引用、支持取消与检查点保护；补充结构化诊断事件、测试基础设施与场景脚本、通道切换方案和评审文档。发布提交 `8201d51` 共 46 个文件，连同此前 9 个未推送提交一并推送 `main`。
- 验证：本次未传 `--build`，本机未编译或打包；本次发布提交 `git diff --check` 通过，未复跑测试。功能验证记录见对应提交与文档；已安装桌面端与外部模型服务尚未实机验收。
- 发布动作：推送 `main`（`df374c7..8201d51`），创建并推送注释 tag `v2.6.0`（指向 `8201d51`），由 tag 触发远端 CI 构建 macOS arm64/amd64、Windows、Linux 安装包并发布 GitHub Release。本机未构建安装包、未安装。远端 CI 运行 [50774513067](https://github.com/yaogjim/cursor-byok/actions/runs/50774513067) 结论 `success`；GitHub Release [v2.6.0](https://github.com/yaogjim/cursor-byok/releases/tag/v2.6.0) 已发布，共 9 个资产（macOS arm64 tar.gz/DMG、macOS amd64 tar.gz、Windows zip/安装包、Linux tar.gz/deb/rpm、`update.json`）。发布记录文档随后以独立提交推送，tag 未移动。
- 已知缺口不因发布改变：`release-notes.md` 的升级须知和未实机验收项继续有效；详见 `task/todo.md`。

### v2.5.0 发布（2026-12-17）

- 版本来源：`build/config.yml` 的 `info.version` 由 2.4.0 升至 2.5.0；用 `wails3 task common:update:build-assets` 同步 `build/darwin/Info.plist`、`Info.dev.plist`、`build/windows/info.json`、`wails_tools.nsh`、`wails.exe.manifest`、`build/linux/nfpm/nfpm.yaml`，回读均为 2.5.0、`build/` 下无 2.4.0 残留；`release-notes.md` 重写为 v2.5.0。
- 随本次提交的内容：R11–R18 二次审查缺陷修复与 R17 复审整改（流切换/取消/回执/子任务/压缩的来源代次隔离与失败收口、后台 shell 与退役 Task 身份、SwitchMode 提交失败收口）、按改动选择测试的文档与 `task test:select` 命令、隐私与路由合同测试、Windows CI 迁移定向测试，以及对应回归测试与发布记录；本次共提交 84 个文件：已跟踪修改 48 个（含 7 个 `build/` 版本镜像与 `release-notes.md`）与新增文档/测试/脚本 36 个。`GAP-04` 测试与 `cursor-tab-server/main_privacy_test.go` 等原有并行工作区文件随本次一并提交，不改变其原有验收归属。
- 验证：本次未传 `--build`，未编译或打包；`git diff --check` 通过。行为验证沿用此前本机记录（2026-12-16/17）：R17 七项整改后根模块 `go test -count=1 -p 1 ./...` 38 包 `ok`、`go vet -p 1 ./...` 退出 0，forwarder/exec/interaction/core 与 agent 包 `-race` 通过，前端 17 个测试入口与 `npm run build` 通过；本次仅更新版本元数据、发布说明与文档，未复跑。
- 发布动作：提交并推送 `main`，打注释 tag `v2.5.0` 并推送，由 tag 触发的远端 CI 构建 macOS arm64/amd64、Windows、Linux 安装包并发布 GitHub Release。本机未构建安装包、未安装。
- 已知缺口不因发布改变：R17 与 R11–R18 整体仍为 `verified-partial`；真实 Windows 真机迁移、桌面端真实链路、远端非发布工作流与产物未验收；GAP-18 fallback 策略待决策；日俄译文未做母语复核；首包幂等账本不跨进程，迁移最终校验与删除之间仍无法原子排除外部进程改写。详见 `task/todo.md` 与 `release-notes.md`。

### v2.4.0 二次审查实施与验证（R11–R18）

基线 `f9d3190`，macOS arm64，Go 1.26.1。Go 验证先固定原缓存路径，再使用临时 `HOME` / `USERPROFILE`；模型流量仅发往本机模拟服务。另有非本轮的构建配置及文档改动，原样保留。

| 工单 | 修前现象或基线 | 本轮局部验证 |
| --- | --- | --- |
| R11 | 隔离副本用 `HEAD` 的 `appState.js` 运行 `node scripts/test-model-single-save.mjs` 退出 1：保存 A 后磁盘列表只剩 A。 | 同一脚本修后退出 0：待删除 B 和合法网关映射保留，显式保存整页才提交；覆盖未保存排序、复制/新增、身份变化、目标缺失和拒写。 |
| R12 | `node scripts/test-model-editor-component.mjs` 退出 1：异步预读期间输入 B 被旧快照 A 覆盖；回归补测还发现旧测试成功结果吞掉本次异常。 | 同一脚本退出 0：真实 Vue 组件经内存接口覆盖预读、写入、回读、改回原值、失败、双击、本次测试异常和提交版本识别。未使用已安装桌面界面。 |
| R13 | `go test -count=1 -p 1 ./internal/gateway -run 'TestGatewayResponsesRealOpenAIAdapter(Incomplete\|.*ImageItem)'` 对应两组定向用例修前均退出 1：半截参数导致错误终态，未完成图像项仍发送工具完成事件。 | 修后 Gateway 和模型适配器全包、定向及局部 `go vet` 退出 0；保留唯一明确 `response.incomplete`、正文、用量和完整工具，断线仍失败；正常无参工具、正常图像和 Chat Completions 原语义保留。 |
| R14 | `/tmp/r14-red.log`：四种续写子用例失败，普通取消对照通过。 | `TestStreamContinuationCancelReusesFlushRulesAndNextCompile` 和 `TestCancelWithoutContinuationStillPersistsFullOutputAndSignature` 在最终定向合跑退出 0；覆盖部分重合、完全重合、待匹配、失配、重开历史与真实编译；被抑制的推理不携带签名。 |
| R15 | 正时区固定时钟的 24 小时查询漏掉昨日分片；定向测试退出 1。 | `go test -count=1 -p 1 ./internal/requestlog` 退出 0；列表、汇总和模型选项使用相同时间边界，覆盖 UTC、正负偏移、夏令时、边界和跨日 20 万条预算；清理未扩大到额外日期。 |
| R16 | `src` 下 6 个 `node:test` 文件单独通过，但原统一入口不发现它们。 | `npm run build`、`yarn test` 退出 0，共 17 个测试入口（11 个脚本、6 个 `node:test` 文件）；两类临时失败样本均返回非零并继续执行其余用例。四语共 815 键无空值。趋势图固定用默认口径，概况开关仅影响概况卡片，未改后端统计。 |
| R17 | `/tmp/r17-red.log`：保留订阅同编号换轮的三个场景失败，相同首包去重对照通过。独立复核另发现旧轮次状态和待处理工具可能跨代。 | 最终 `go test -count=1 -p 1 ./internal/backend/forwarder -run 'TestR17\|TestBidiAppendSameRequestID\|TestStreamContinuationCancelReusesFlushRulesAndNextCompile\|TestCancelWithoutContinuationStillPersistsFullOutputAndSignature\|TestBidiRunRedelivery' -v` 退出 0（11.830s）。覆盖已结束、仍在流式、迟到事件、重复首包、旧取消命令和旧工具结果。保留订阅及旧代工具记录；仅有 `message_id` 的控制消息仍有同 ID 歧义，且需要补换代与运行中命令交错、旧记录回收的验证。 |
| R18 | `go test -count=1 -p 1 ./internal/backend/agent/model -run '^TestR18' -v` 退出 0（刻画现状，并非修复验收）：两个本机渠道分别收到托管工具 2xx 空流 `1/1`、无工具空流 `2/1`、明确 429 `2/1` 次请求。 | 仅新增测试，策略未改。建议在托管工具请求已发出且首渠道有 2xx 但没有明确终态时禁止跨渠道重发，无工具维持原行为；明确拒绝的 429 是否保留切换应单独按供应商契约确认。代价是部分空流请求会直接失败。计数证明请求发生重发，不证明工具已重复执行。 |
| 迁移补验 | 保留未知条目的跨平台用例已存在；本轮新增旧根仅含可迁移内容的完整收尾用例。 | `go test -count=1 -p 1 ./internal/appdata -run 'TestEnsureAssistantHomePortable' -v` 退出 0（macOS）；目标字节一致，旧空根已消失，重复运行稳定。Windows 真机未验证，不改清理策略。 |

- 本机候选：`bin/review2-macos-arm64/cursor-byok`，版本注入 `2.4.0`，`production` 标记，Mach-O arm64，`codesign --verify --strict` 退出 0，SHA-256 `c189ad8345f756933c36ee9757878eeb366369afb154f7bccd20246b91d71253`。只生成二进制，不修改已有安装包，不启动、不安装、不发布。
- Go 全量验收：首次 `go test -count=1 -p 1 ./...` 遇到 `internal/app` 链接磁盘空间不足；空间恢复后原命令复跑退出 0，38 个测试包通过。`go vet -p 1 ./...` 和 `cursor-tab-server`、`tools/cursor-cli-model-pool`、`tools/log-analyzer` 的 `go test -count=1 -p 1 ./...` 均退出 0。运行日志位于 `/tmp/cursor-byok-review2.8MKT0g/`；同一候选独立复跑 `yarn test` 退出 0、17 个入口全部执行。
- 请求日志的首次竞态检查发现测试夹具修改全局 `time.Local` 会与异步清理冲突。改为每个日志存储实例使用自己的时区，测试不再写全局时区。修订后请求日志普通全包及竞态全包分别退出 0（`/tmp/cursor-byok-r15-fix-normal.log`、`/tmp/cursor-byok-r15-fix-race.log`），生产二进制已用修订后的源码重建。
- 逐包竞态验收命令为 `go test -race -count=1 -timeout=15m -p 1`；appdata、bridge、gateway、模型、配置、forwarder 六包退出 0，其中 forwarder 446.017s。请求日志修订后退出 0；随后 app、backend、bridge、gateway、requestlog 普通全包复测及根模块 `go vet` 退出 0（`rebuild.status` 与 `post-r15-*.log`）。
- 尚未验收：Windows 原生迁移、真实桌面端保存与发送路径、其他目标平台、远端工作流、日俄母语复核。R17 残留的协议与并发边界不因用例通过而视为消除。

#### 第二轮评审后的收口（R17）

- 修前/修后证据：修前定向 4 个用例退出码 1（`/tmp/r17_red2.log`）：`TestR17BrokerGenerationNotReusedAfterRemoveIfIdle`（重建流复用了代号 0）、`TestR17CancelSideEffectsDoNotLeakIntoNewGeneration`（新代 pending completion 被旧代污染）、`TestR17SupersededRunCommandFailsSequenceAndRetryExecutesOnce`（被跨代丢弃的 run 命令仍被确认为成功）、`TestR17BrokerNewGenerationResetsTurnFieldsAndIsolatesPendingTools`（仅带 `message_id` 的回执在旧代仍保留同编号时匹配了新代 pending）。修后同组定向用例退出码 0（`/tmp/r17_green2.log`）。
- 本轮实现：① broker 级单调代号：`ActiveStream.Generation` 不再在流删除后从 0 重来，`StreamBroker.nextGeneration` 单调分配，`OpenStream` 与换代重置都经 `allocateGenerationLocked`/`reserveGenerationLocked`；回归来源是旧流删掉后用同一 `requestID` 重建时，旧 bound 取消意图能命中新流。② `handleCancelIntent` 改为代次租约：锁内采集本代快照，锁外写回前逐项校验代次，覆盖中断输出、取消条目、pending checkpoint 清理、pending provider completion、provider 终态、`TurnPhaseCanceled` 和 model_call final；历史追加走 `appendConversationEntriesAtGeneration`，保持按条目顺序稳定追加（前缀缓存规范）。③ 被跨代丢弃的 `run` 命令改返回 `errStreamCommandSuperseded`，BidiAppend 的 settle 走 `Fail` 回滚而不是 `Commit`，重传仍能只执行一次；`exec_result`/`interaction_result` 保持静默忽略语义不变。④ 仅带 `message_id` 的旧 exec 回执不再匹配新代同编号 pending（旧代仍有记录或已回收墓碑时保守忽略；带 `exec_id` 不受影响）。⑤ 测试加强：generation 断言改为相对基线；固定 sleep 改为信号/actor 屏障；旧 provider 取消回调在回调内获取 `stream.mu` 以暴露锁内回调死锁；墓碑上界改用真实数字 interaction ID 验证最旧淘汰、最新保留。
- 全包回归与修复：修后定向通过后，forwarder 全包先出现回归失败 `TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther`（`bidi_stage_repro_test.go:276`，`req-b 命令未按 FIFO 入队：[run]`，日志 `/tmp/cursor-byok-review2.8MKT0g/round3-forwarder.log`）。根因是该测试手工构造的 `streamCommandEnvelope` 未填 `generation`，零值被新代次校验判为跨代丢弃；同时夹具以 `turnSeq=1` 预创建占位流，而 run 以 `turnSeq=0` 打开会触发换代。修复只补 `generation: currentStreamGeneration(stream)` 并新增 `seedReproStreamWithTurn` 把夹具对齐生产的 `turnSeq=0`，未放宽代次校验、未改断言。修复后定向单测退出码 0、forwarder 全包退出码 0、`go vet ./internal/backend/forwarder` 退出码 0（日志 `/tmp/cursor-byok-r3-fXLdoC/logs-fix/`：`single-test.log`、`full-test.log`、`vet.log`）。
- 根模块复验：`go test -count=1 -p 1 ./...` 退出码 0（38 个可见包全 ok、无失败、无 ENOSPC，日志 `/tmp/cursor-byok-review2.8MKT0g/full-root.log`）；`go vet -p 1 ./...` 退出码 0（`/tmp/cursor-byok-review2.8MKT0g/full-vet.log` 为空）。
- 竞态复验：`GOFLAGS=-mod=readonly go test -race -count=1 -p 1 -timeout=15m ./internal/backend/forwarder ./internal/requestlog` 退出码 0，`ok cursor/internal/backend/forwarder 435.717s`、`ok cursor/internal/requestlog 62.276s`，日志 `/tmp/cursor-byok-review2.8MKT0g/race-final.log`，无 ENOSPC。
- 原生二进制重建：构建方式取自 `build/darwin/Taskfile.yml`（版本来自 `go run ./scripts/release version -config ./build/config.yml`，输出 2.4.0），实际命令 `GOFLAGS=-mod=readonly go build -tags production -trimpath -buildvcs=false -ldflags="-w -s -X cursor/internal/buildinfo.Version=2.4.0" -o bin/review2-macos-arm64/cursor-byok .`；`CGO_ENABLED=1`、`MACOSX_DEPLOYMENT_TARGET=10.15`，`go version go1.26.1 darwin/arm64`，构建退出码 0、约 6 秒，日志 `/tmp/cursor-byok-review2.8MKT0g/r17-native-build.log`。新产物为 Mach-O 64-bit arm64，65684370 字节（约 62.6 MiB），SHA-256 `32ef28702f2bbae359566651fd7f698c92311f794c93f91f031578ecabaf8f74`；旧产物 SHA-256 `c189ad8345f756933c36ee9757878eeb366369afb154f7bccd20246b91d71253`（65651250 字节）。主程序不解析命令行参数、直接启动 GUI，因此未用 `--version` 启动；版本确认方式为检查注入值与二进制内 `strings -a` 可见的 `v2.4.0`。`codesign --verify --strict` 退出码 0、无输出；`codesign -dv` 显示 `Signature=adhoc`、`flags=0x20002(adhoc,linker-signed)`，即链接器 ad-hoc 签名，不是开发者证书签名，也不是未签名。构建前可用磁盘 1.6 GiB、构建后 1.4 GiB，全程无 ENOSPC。
- R17 残余风险（本轮未解决，不得写成已消除）：
  - `handleProviderEvent` 及 exec/metadata 等长 handler 只在入口校验代次，进入 handler 后若发生换代仍可能写入新代（与 provider token 校验后的窗口同源）；本轮未构造该交错的测试。严重性中，取决于窗口命中。
  - 取消落盘是两次独立 append（中断输出、取消控制条目），换代恰好发生在两次之间会留下“旧轮已写中断输出、缺取消元数据”；旧条目仍在换代前落盘，不污染新轮顺序。
  - 撤销代号只在同一 `request_id` 内保证不复用；对象内 `Generation++` 的数值可能与其他流的代号重合，当前所有比较都绑定同一流对象，不产生错误匹配，但未来若按代号跨流关联需修改。
  - 仅带 `message_id` 且新轮合法复用同编号的旧回执会被保守忽略。
  - 墓碑每条 exec 记录可能占两个 key，128 上限实际保留的旧工具数少于 128，超出后最迟到的回执返回 not found 而非静默成功（有界性代价）。
  - `TestR17SupersededRunCommandFailsSequenceAndRetryExecutesOnce` 的 hook 位于 actor 两次校验之后，实际命中 `handleRunIntent` 入口校验分支；actor 出队即丢弃走 `supersededCommandResult` 的分支未直接覆盖（两条路径最终同为 Fail）。
  - `TestR17CancelSideEffectsDoNotLeakIntoNewGeneration` 设 `store=nil`，未覆盖真实 `AppendEntries` 持久化分支。

#### R17 后续：可控交错测试与修前反例（r17-followup-repro，2026-12-15）

基线：HEAD `e29bccc`，开始时工作区干净（计划写作时的“未提交 R11–R18”已提交）。以上历史记录保持原样；以下为新增证据，不替代上文。

- 新增测试同步点（仅测试使用，生产路径恒为 nil）：`interleave_test_hooks.go` 提供 `actorDequeueTestHook`（actor 收到信封后、首次代次比较前）与 `commandStageTestHook`；调用点为 `actor.go` 出队处、`handleProviderEvent` 令牌通过后、`handleTimerEvent` 令牌校验并清除后，`service.go` 的 `handleExecResult` 选中待处理项后、`handleMetadataIntent` 构造快照条目后。没有改变任何生产行为。
- `newR17Harness` 补齐 `USERPROFILE`、保存历史目录并提供 `reopenStore()`（新建文件存储实例读回磁盘）。新用例在 `bidi_append_interleave_test.go`，用实例级一次性通道（`r17Gate`）暂停和放行，清理时无条件放行；超时只用于报告卡死。
- 修前结果（`go test -count=1 ./internal/backend/forwarder -run 'TestR17(Dequeued|BidiAppendDequeued|SequenceGate|PersistedRun|Interleave|RealStore)' -v`，日志 `/tmp/r17-followup/red2.log`；对 4 个失败用例加 `-race -count=5` 复跑，5/5 同样失败且无竞态报告，`/tmp/r17-followup/red-race.log`）：
  - **失败（复现窗口）**：`TestR17InterleaveProviderEventAfterTokenCheckDoesNotPublishIntoNewGeneration`（旧 provider 文本在令牌通过后被发布到新代事件流）；`TestR17InterleaveExecResultAfterPendingSelectedDoesNotWriteIntoNewGeneration`（旧 exec 回执在换代后写入 1 条 `tool_result`）；`TestR17InterleaveMetadataAfterSnapshotDoesNotMutateNewGeneration`（流模式被旧 metadata 改成 `PLAN`）；`TestR17InterleaveTimerAfterValidationDoesNotStartModelInNewGeneration`（旧定时器在新轮用户消息落盘前替新代启动模型）。
  - 通过（覆盖补证，不是修前失败）：`TestR17DequeuedOldRunIsRejectedBeforeExecutionHook`（命中 `supersededCommandResult`，settle 恰一次且 `errors.Is(errStreamCommandSuperseded)`，执行钩子 0 次、历史与模型调用均为 0，同序号重传后再重复发送恰一轮历史一次模型启动）、`TestR17BidiAppendDequeuedOldRunReportsErrorAndRetryRunsOnce`（调用方取消后账本保持占用直到命令真实收口，之后释放并可重传执行一次）、`TestR17DequeuedOldNonRunCommandsReturnSilently`（cancel/metadata/exec_result 三类静默返回 nil，不进入执行钩子，不改新轮状态）、`TestR17SequenceGateBlocksDifferentFirstPacketWhileOldRunInFlight`（序号门对照；负向观察为 250ms 有界窗口，只会漏判不会误报）、`TestR17InterleaveOpenStreamInjectionControlSequenceGate`、`TestR17PersistedRunWithPostPersistFailureOnlyRecovers`、`TestR17RealStoreCancelPersistsInterruptedOutputAndControlAtCurrentGeneration`（store 非空，快照后路径命中 1 次，新实例读回 1 条中断输出与 1 条取消控制条目）、`TestR17RealStoreStaleCancelWritesNothingAfterGenerationChange`（同路径换代后磁盘上两类条目均为 0，仅有新轮回复）。通过组 `-race -count=10` 退出 0（`/tmp/r17-followup/green-race.log`）。
  - 观察：定时器用例若只断言模型启动总数为 2 会被漏判——旧定时器抢先启动的那次占用了新轮本应启动的那次，总数不变；因此改为断言每次启动都带新轮用户文本。
- 全包：`go vet ./internal/backend/forwarder` 退出 0；`go test -count=1 -p 1 ./internal/backend/forwarder` 退出 1，仅上述 4 个新用例失败，其余全部通过（140.0s，`/tmp/r17-followup/pkg.log`）。这 4 个失败是下一阶段修复的验收门禁，不是回归；修复前不得把 forwarder 全包写成通过。
- 新发现（未修复，需在“固定来源代次”阶段处理）：首版序号门对照用例让第一轮 provider 自然收尾，`-race` 报出 `handleProviderDoneEvent`（`continuationShouldFusePartial`，`actor.go`）与 `flushAssistantText` 对流字段的无锁读，和 `OpenStream` 换代重置（`resetStreamContinuationForNewTurnLocked`、`resetStreamForNewGenerationLocked`）的写之间存在数据竞态。该用例改为让第一轮阻塞到被换代取消（存在 happens-before）后不再触发，因此当前测试集不覆盖这一竞态，需另写针对性用例。
- 未覆盖：真实桌面端、Windows、远端工作流；工具回执编号与墓碑、取消历史一次提交、文件存储故障重试仍属后续阶段。

#### R17 固定命令来源代次（r17-generation-commit，2026-12-15）

范围：provider、exec、metadata、定时器、检查点以及成功/失败终态写入在“入口已通过代次检查后换代”的窗口内被拒绝。不改公共协议、配置与历史格式；锁序保持 `broker.mu → stream.mu`，不持流锁回调 broker 或等待旧模型退出，`OpenStream` 不等待旧处理器。未提交、未推送。

- 机制（`stream_source.go` 新增，其余为接线）：
  - actor 出队后在 `stream.mu` 内复核代次并登记“当前命令来源”（`ActorCommandActive/ActorCommandGeneration`），命令结束清除；异步任务（provider、压缩、定时器、孤立订阅取消）在启动/调度/判定孤立的同一临界区内固定来源代次，回调投递沿用，代号 0 合法。
  - 写入原语在各自的 `stream.mu` 临界区内再判断：事件发布、历史追加/提交、检查点替换与排队、相位、定时器登记/清除/认领、provider 终态记录、`Complete`/`FailEvent`/`cancelForGeneration`。已换代返回 `errStreamSourceSuperseded`，调用链据此中止后续步骤；actor 折叠为 `supersededCommandResult`（run 命令仍报 `errStreamCommandSuperseded`），不当作失败。
  - 成功/失败终态：状态变更与唯一结束事件入队在同一临界区，订阅者在锁外通知；旧命令不得终止新一轮。
  - 历史提交点：`commitConversationEntries` 在同一临界区内完成“代次校验 → 落盘（含可选元数据更新）→ 内存镜像 → onCommit”；`handleMetadataIntent` 改为一次提交，模式仅在提交成功后改写。压缩结果落盘（`applyCompactionPlan` 存储分支）同样在校验后的同一临界区内写入。
  - 定时器：令牌比较与删除和代次校验同一临界区（`claimStreamTimer`）；孤立订阅取消沿用定时器固定的代次，换代后不能取消新轮。
  - 数据竞态：续写判定、助手文本冲刷、成功收尾、provider 错误收尾读取流标识字段改为持锁快照（`streamIdentitySnapshot`），与 `OpenStream` 换代重置互斥。
  - 未绑定/无 actor 登记的直接调用（既有单测）行为不变；`broker.Cancel`（停机）有意不做隐式代次隔离，避免把非 actor 调用误判为旧命令。
- 修前反例（沿用上文 r17-followup-repro 的记录：4 个门禁用例修前失败，日志 `/tmp/r17-followup/red2.log`，`-race -count=5` 复跑 5/5 同样失败）：provider 事件发布进新代、exec 回执向新代写入 `tool_result`、metadata 把新代模式改成 `PLAN`、旧定时器替新轮启动模型。
- 修后（均在本次工作区，退出码实测）：
  - `go build ./...` 退出 0；`go vet ./internal/backend/forwarder` 退出 0；`gofmt -l internal/backend/forwarder` 无输出。
  - 4 个门禁用例及其余 R17 组：`go test -count=1 ./internal/backend/forwarder -run TestR17` 退出 0（2.0s，实现完成后首次运行）。
  - `go test -count=5 -race ./internal/backend/forwarder -run 'TestR17|TestBidiAppend'` 退出 0（69s），无竞态报告。
  - 新增 `stream_source_test.go`：旧命令的终态（`Complete`/`FailEvent`/`failStream`/`Publish`）被拒且新代状态与 backlog 不变；旧命令及显式绑定旧代次的历史提交被拒且 `onCommit` 不执行；旧命令不能认领/清除/覆盖新代同名定时器令牌；`actorCommandSource` 无 actor 时为未绑定；`streamIdentitySnapshot` 与 `OpenStream` 并发（`-race` 退出 0）；旧 provider 自然收尾与同 `request_id` 新轮 `OpenStream` 同时发生（8 轮，`-race -count=3` 退出 0，新轮回复恰一次且位于末尾）。
  - 全包：`go test -count=1 -p 1 ./internal/backend/forwarder` 退出 0（140.5s，含新增用例）；`go test -count=1 -p 1 ./internal/backend/...` 退出 0（12 个有测试的包全部 ok）。
- 命中的分支：provider 令牌通过后换代、exec 选中待处理项后换代、metadata 快照后换代、定时器校验清除后换代（四个门禁）；出队即丢弃（`supersededCommandResult`）与入口校验（`handleRunIntent`）两条路径；终态/历史/检查点/定时器原语的旧命令拒绝分支；旧代自然收尾与新轮 `OpenStream` 的并发。
- 未覆盖（不得外推为已验证）：
  - 新增的“旧 provider 自然收尾 × OpenStream”用例未在撤销修复的代码上做修前红灯确认（此前该竞态由首版序号门对照用例用 `-race` 发现，见上文“新发现”）；其在本机 8×3 次通过只说明未再观测到竞态，不能证明窗口被穷尽。
  - `shell_recovery`、隐藏 patch/write 回执、`persistDerivedPromptContexts`、`syncConversationContextWindowTokens` 等路径依赖上述被保护原语的隐式校验，未逐条构造交错用例；压缩存储分支的换代拒绝只靠代码审查与原语测试，无专门交错用例。
  - 按代次固定的 shell 恢复定时器在非 actor 调用点调度时取调度瞬间的代次，若调度前恰好换代，定时器带新代次触发，但其对应的旧待处理项已被淘汰，不会作用于新轮（逻辑推断，无交错用例）。
  - 取消历史一次提交与文件故障重试、工具回执编号与墓碑、真实桌面端/Windows/远端工作流仍属后续阶段。

#### R17 取消历史一次提交（r17-cancel-batch，2026-12-15）

范围：`handleCancelIntent` 把中断输出与 `control/canceled` 取自同一份快照，合成一个批次只调用一次 `appendConversationEntriesAtGeneration`（单次 `AppendEntriesWithUpdate`）。沿用既有幂等键、续写过滤、推理签名与 `replay_policy`；无有效输出只写取消条目，无检查点不写历史；写入失败直接返回错误，此前不清除待处理状态、不宣布取消。不改公共协议、配置与历史格式，未提交、未推送。未改 `file_store.go`：故障场景下同键重试已能自愈，无需存储层修复。

- 修前反例（临时还原为两次提交后运行同组用例，随后已恢复修复）：`TestCancelCommitsInterruptedOutputAndControlAsOneBatch`（写入 context/state 各 2 次，期望 1/1）、`TestCancelBatchStateWriteFailureAfterContextWrittenRetriesWithoutDuplicates`（半写后 context 仅 3 条，期望整批 4 条）、`TestR17CancelBatchThenNextTurnKeepsAppendOnlyPrefix`（真实 BidiAppend 链路取消写入 2 次）三个失败。其余用例（仅取消、无检查点、幂等/重叠、写前失败、写入先完成的换代顺序）为覆盖补证，修前同样通过，不是修前红灯。
- 新增 `cancel_batch_test.go`（8 个用例，用存储写入观察点计数，不改生产代码接缝）：一次批次（计数 1/1、两条相邻、键与 `replay_policy` 正确）；仅取消；无检查点零写入；重复取消/完全重叠输出（先持久化同键中断输出再取消、重放整批新增 0 条）；写前失败（`context.json` 被目录替换：返回错误、流未终态/未标记取消、内存镜像不前进、两份文件字节不变，修复后同键重试恰一对）；历史已写但状态写失败（在 context 写完的观察点把 `state.json` 换成目录，再还原旧 state 模拟半写：返回错误、整批已在 context.json、重试后无重复、state/context 版本与最大序号一致、流镜像含两条）；真实 `BidiAppend` 取消后开新轮（取消快照是最终历史的逐条前缀，两条在新轮首条用户消息之前，第二轮真实编译消息顺序为 首问 → 中断输出（仅一份）→ 次问）；取消提交写完 context 后门控暂停、此时投递新轮（提交持流锁，换代只能在整批之后），新轮条目全部在取消批次之后。
- 命中分支：取消同代次提交；两种合法顺序里“写入先完成”由上两条真实链路用例覆盖，“换代先完成则旧取消不写”沿用 `TestR17RealStoreStaleCancelWritesNothingAfterGenerationChange` 与 `TestR17CancelSideEffectsDoNotLeakIntoNewGeneration`（磁盘 0 条）。
- 同时发现并修复一个生产数据竞态（门控用例 `-race` 报出）：`discardPendingCheckpointAtGeneration` 在锁外调用 `recordCheckpointBlobEvent`，后者无锁读 `stream.RequestID/ConversationID`，与同 request_id 换轮的 `OpenStream` 并发写冲突。新增 `recordCheckpointBlobEventFor`，取消路径改用锁内已取得的标识；其余调用点行为不变。
- 修后命令：`go vet ./internal/backend/forwarder` 退出 0；`gofmt -l` 无输出；`go test -race -count=10 -run 'TestCancelCommits|TestCancelWithout|TestCancelBatch|TestR17CancelBatch|TestR17RealStore' ./internal/backend/forwarder` 退出 0（10.6s）；`go test -race -count=1 -timeout=15m -p 1 ./internal/backend/forwarder` 退出 0（462s，日志 `/tmp/fwd_race.txt`）。此前一次全包 race 失败即上述竞态，修复后复跑通过。
- 未覆盖（不得外推）：单批只解决换代造成的拆分，不证明跨 `context.json`/`state.json` 两个文件的断电原子性；半写状态为测试内构造（观察点替换文件），未做真实断电或磁盘满注入；迟到检查点确认仅依赖既有幂等键与定时器/检查点代次校验，无针对取消批次的专门交错用例；Windows 上“重命名到目录失败”的行为未实测；真实桌面端与远端工作流未验证。

#### R17 工具回执身份（r17-receipt-identity，2026-12-15）

范围：桥编号分配、登记冲突、回执判定与墓碑。不改公共协议、配置与历史格式；未提交、未推送；只用合成数据与本地替身。

- **分配**：`internal/backend/agent/core/message_id.go` 新增 `MessageIDAllocator`（内部 `uint64` 水位，输出 `[1, MaxUint32]`，CAS 递增，耗尽返回 `ErrMessageIDExhausted` 且不动水位）。exec 桥 15 个 `Open*`（含 `OpenExecuteHook`）与交互桥 5 个 `open*` 改为取号失败即返回错误、不产出消息。此前两处是 `atomic.Uint32.Add(1)`，仅跳过 0，回绕后会与在途或已退役编号重合；正常使用下 40 亿级编号不会回绕，所以这是边界加固，不是已复现的线上缺陷。
- **登记**：新增 `receipt_identity.go`。`reservePendingExecLocked`/`reservePendingInteractionLocked` 在同一临界区先检查再登记：exec_id 已登记或在墓碑；编号被任一代次现存项持有、在墓碑/区间摘要中或近期刚完成；缺少标识。冲突返回错误且不改状态。派发处先做无副作用预检（子任务落盘前），再在真实登记处复检，失败走既有 `completePreDispatchToolError`；交互走可恢复工具错误；压缩前置 hook 的登记同样使用。未做“冲突时在桥层重新分配”，选择了“派发前明确失败”，因为编号不回绕后冲突只可能来自异常复用。
- **统一判定**：`classifyExecReceipt`（exec 结果与控制消息）与 `classifyInteractionReceipt` 在一次 `stream.mu` 内给出 `current/retired/completed/ambiguous/identity_conflict/unknown`，并带诊断原因。规则：带 exec_id 只按 exec_id 认定当前项，不降级为按编号猜；exec_id 未知时编号只用于“忽略”判断；仅数字时必须当前代次恰一项且无同号旧代记录/墓碑/区间/近期完成项，否则为歧义，不改任何待处理项；exec_id 命中而非零编号不一致为冲突，显式报错且不完成任何工具。`handleExecResult`、`handleExecControl`、`handleInteractionResult` 各只判定一次；`stalePending*Exists`、`selectPending*` 退化为薄封装。未知编号上的 `throw`、缺失结果仍报原有错误，没有被统统改成成功；证据耗尽时记录 `unknown` 分类日志（仅类别与编号）。
- **墓碑**：`retired_pending_ledger.go` 替换原“key 集合”。每个退役工具一条记录（含所属代次、exec_id/交互号、数字编号），两个索引指向同一条；exec 与交互各 128 条（此前每个 exec 占两个 key，实际仅约 64 个工具）；淘汰只移除仍指向该记录的索引，并把编号并入有界（64）精确区间摘要，只合并相邻编号、不跨空洞，超限淘汰最早更新的区间。**行为变化**：被淘汰记录的“仅数字”回执现由区间摘要继续识别为旧包（此前返回 not found）；被淘汰的 exec_id 仍无证据，保持原有缺失处理。
- 测试：新增 `receipt_identity_test.go`（账本 127/128/129 条、重复编号双索引淘汰、区间合并与上界、长期搅动内存上界；判定表 15 行；区间摘要；登记冲突 7 种且不改状态；入站处理的歧义/冲突/未知；交互响应；派发层重号与分配耗尽）及 core、exec、interaction 三个 `message_id_test.go`（接近上限、耗尽、不回绕、并发唯一）。既有 `TestR17RetiredPendingTombstonesIgnoreOlderGenerationReceiptsWithBound` 随结构改为按记录数断言，并把“被淘汰的交互号不再识别”改为“由区间摘要识别、区间外不泄漏”。
- 修前反例：登记冲突用例在临时去掉冲突检查后失败（7 个子用例均得 `error=nil`，且既有记录被覆盖），已恢复。判定表中“exec_id 未知不降级”“同号当前+近期完成为歧义”“exec_id 与编号不符为冲突”是新语义，**没有**对旧实现做修前红灯运行，不算修前复现；原有 stale/tombstone 用例未改语义并全部通过。
- 修后命令：`go vet -p 1 ./internal/backend/...` 退出 0；`gofmt -l internal` 无输出；`go test -count=1 -p 1 ./internal/backend/...` 退出 0（12 个包 ok，日志 `/tmp/r17_receipt_full.log`）；定向 `-race`（`TestRetiredLedger|TestClassifyExec|TestClassifyInter|TestReservePending|TestExecResultAndControlIdentity|TestInteractionResponseIdentity|TestHandleToolInvocation|TestR17|TestBidiAppend` 加 core/bridge 包）退出 0。`GOFLAGS=-mod=readonly go test -race -count=1 -p 1 -timeout=15m ./internal/backend/forwarder ./internal/backend/agent/...` 退出 0（forwarder 469.9s，8 个包 ok、`step` 无测试文件，日志 `/tmp/r17_receipt_race_full.log`）。
- 未覆盖（不得外推）：无协议扩展或持久化发号记录，不承诺跨进程重启后无歧义，也不承诺无限期识别旧回执（区间摘要同样有界）；未对真实客户端验证 exec_id 与编号不符的兼容样本，冲突分支仅对非零且双方都有编号的情形生效；交互响应没有“近期完成”记录，重复响应仍报 not found（沿用原行为）；未做真实桌面端、Windows 真机与远端工作流验证；未运行前端与独立模块测试（本任务未改动）。

#### R17 本机收口核验与 Windows CI 准备（r17-followup-local，2026-12-15）

范围：核对当前工作区与最新本机验收证据、复核候选产物指纹、记录 Windows CI 准备与待验边界。未改代码、客户端、提交、推送、触发远端或启动安装；未把独立审查标为完成。

- **快照与源码一致性**：`git rev-parse HEAD` 与 `git rev-parse origin/main` 同为 `e29bccc07db5ef98666f11bc387e493cb0434449`；工作区非干净，`git status --porcelain=v1` 共 44 项（31 个已跟踪文件修改 + 13 个新增未跟踪），暂存区为空，`git diff --check` 退出 0。`/tmp/r17-current.BoQO7k` 的 `head.txt` 同值；对当前工作区重放 `shasum -a 256 -c /tmp/r17-current.BoQO7k/source-files.sha256`，1007 个文件全部 `OK`；`source.fingerprint` 与 `source.fingerprint.after` 同为 `f13b5c262d40645a41d09cc4a163cbcf8adda1ac81022a89fbe5395fdb055509`；`git-status-before.txt` 与当前状态列表一致，且与 `git-status-after.txt` 相同。以下结果对应当前源码与工作区。本记录写入后仅 `docs/process.md` 与 `task/todo.md` 两个文档文件相对该哈希清单变化，代码与工作流文件仍全部匹配。
- **隔离环境**：测试与构建使用 `HOME=/tmp/r17-current-home.jDRAmC`、`USERPROFILE` 同值，保留 `GOPATH=/Users/yaogj/go`、`GOCACHE=/Users/yaogj/Library/Caches/go-build`、`GOMODCACHE=/Users/yaogj/go/pkg/mod`、`GOFLAGS=-mod=readonly`；脚本为 `/tmp/r17-current.BoQO7k/run-tests.sh` 与 `run-build.sh`，`status.txt` 各步骤均 `EXIT=0`、`build.status` 为 0。
- **最新本机测试与静态检查**：
  - `go test -count=1 -p 1 -timeout=20m ./...` 退出 0（227.00s）；`root-test.log` 为 38 个包 `ok`、0 个 `FAIL`，另有 10 个包 `[no test files]`。日志含 Go 链接器警告 `object file ... was built for newer 'macOS' version (14.0) than being linked (11.0)`，测试退出码仍为 0。
  - `go vet -p 1 ./...` 退出 0（2.49s，`root-vet.log` 为空）。
  - `go test -race -count=1 -p 1 -timeout=15m` 四个包全部退出 0，日志无 `DATA RACE` 记录：forwarder 447.21s（日志 `ok ... 442.976s`）、exec 2.37s（1.623s）、interaction 2.73s（2.211s）、core 1.69s（1.381s）。该次竞态运行范围仅这四个包，不外推到其他包。
- **候选重建与产物指纹**：`run-build.sh` 以 `GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 CGO_CFLAGS=-mmacosx-version-min=10.15 CGO_LDFLAGS=-mmacosx-version-min=10.15 MACOSX_DEPLOYMENT_TARGET=10.15` 执行 `go run ./scripts/release version -config ./build/config.yml`（退出 0，输出 `2.4.0`）及 `go build -tags production -trimpath -buildvcs=false -ldflags="-w -s -X cursor/internal/buildinfo.Version=2.4.0" -o bin/review2-macos-arm64/cursor-byok .`（退出 0，6.42s）。产物路径 `bin/review2-macos-arm64/cursor-byok`，65750770 字节，SHA-256 `1f782266eb091658a548c50677e7590153d7752dcaf01e0b20a01dd5a825bc40`（本次复核当前文件同值），替换前旧产物 SHA-256 `076dfd549bbc9b0ad06e528337e2439053ba3578124bfe17815b46859f2d0cf7`（65734226 字节）。`file`/`lipo`/`otool -hv` 显示 Mach-O 64-bit executable arm64、thin、PIE；`codesign --verify --strict` 退出 0（`valid on disk`、`satisfies its Designated Requirement`）；`codesign -dv` 显示 `Signature=adhoc`、`flags=0x20002(adhoc,linker-signed)`、`Identifier=a.out`、`CDHash=722c17aaa7156cb5603b610d465da563a58ba003`；`strings -a` 含 `2.4.0`/`v2.4.0` 行（版本注入值由脚本退出码确认）。未启动或安装该二进制，未验证 GUI。
- **Windows CI 准备（当前源码/文档事实）**：`.github/workflows/build.yml` 当前改动在 Windows 作业的“生成 proto 代码”之后、“构建 Windows 发布资产”之前新增“运行 appdata 迁移定向测试”步骤，执行 `go test -count=1 -v -run '^TestEnsureAssistantHomePortable(Complete)?Migration$' ./internal/appdata` 并用 `grep -Eq "^--- PASS: ${test_name} \\("` 检查 `TestEnsureAssistantHomePortableMigration` 与 `TestEnsureAssistantHomePortableCompleteMigration` 均命中且通过，否则失败；两个测试位于 `internal/appdata/migrate_portable_test.go`。本机低成本核验（隔离 `HOME`/`USERPROFILE=/tmp/r17-appdata-home.3VE7sx`、原 Go 缓存，日志 `/tmp/r17-windows-prep-appdata.log`）同一命令退出 0，两条 `--- PASS` 均匹配（0.02s、0.01s，包 0.553s）。这只证明测试名、命令与通过检查在本机 macOS 上成立；该工作流步骤尚未在 Windows 运行器或远端执行，未改变发布触发条件。
- **待验边界与未完成项**：独立审查证据不在本次核验中，保持未完成，由主控补充。真实 Windows 真机（旧根句柄、完整迁移、释放后重试、“重命名到目录失败”等）、真实桌面端链路（真实 `RunSSE`、`BidiAppend`、流中换轮、工具回执、取消后重开与下一轮历史）、获授权远端非发布工作流与产物均尚未验证；此前各 R17 子任务记录的未覆盖边界（跨 `context.json`/`state.json` 断电原子性、跨进程重启后的编号歧义与有界识别、无专门交错用例的路径等）仍适用，本机测试与构建结果不能替代上述验收。

#### R17 压缩路径代次保护与末次收口（2026-12-16）

- **P2 修复与独立复核**：独立评审最后一处 P2 由另一执行者修复，改动仅 `internal/backend/forwarder/compaction.go` 与新增 `internal/backend/forwarder/compaction_generation_test.go`；独立复核者复查确认关闭两处无锁读及迟到摘要追加，并核对 precompact `publishCheckpoint` 当前生产调用在 actor 内使用隐式旧代拒绝。新增两条测试：`TestR17PreCompactHookSnapshotAndStaleBeginRejected`、`TestR17CompactionSummaryAppendRejectedAfterGenerationSwitch`。修前反例（修复/复核方报告）：旧 `beginPendingCompaction` 继续解码新代检查点、旧 summary 返回 nil。
- **已确认修后结果**：`/tmp/r17_compaction_new_race10_final.log`（新增两条 `-race -count=10`，`ok cursor/internal/backend/forwarder 2.249s`；`/tmp/r17_compaction_new_race10.log` 记录两条测试各 10 次 PASS）、`/tmp/r17_compaction_race_green.log`（定向 `-race -count=2`，`ok ... 12.283s`，两条各 2 次 PASS）、`/tmp/r17_compaction_targeted_skip.log`（定向普通，`ok ... 8.494s`）；forwarder `go vet` 退出 0（交付报告，未找到单独日志）。
- **保留基线证据**：`/tmp/r17-current.BoQO7k`（2026-12-15，38 包 ok、四个包 `-race`、候选 SHA-256 `1f782266...`）是压缩修复前的历史快照，不再代表当前源码的最新验证结果；当前工作区已包含 P2 修复及测试。
- **末次收口启动记录（历史，2026-12-16 00:02 -0800 检查；后续已完成，见下节）**：主控脚本以隔离 `HOME/USERPROFILE=/tmp/r17-close.xQJ6xn/home`、原 Go 缓存执行，证据目录 `/tmp/r17-close.xQJ6xn`；`head.txt` 为 `e29bccc07db5ef98666f11bc387e493cb0434449`；排除 `docs/process.md` 与 `task/todo.md` 的 `source-files.sha256` 与当前工作区全部一致，清单指纹 `7dc7a42baf25cbfac1e9a59d8422aa5f4c80271f39fdfc72c89671fe922b368d`。`status.txt` 已写入 `diff EXIT=0`、`diff-staged EXIT=0`；`forwarder.log` 为空，`go test -race -count=1 -timeout=15m -p 1 ./internal/backend/forwarder`（PID 68019，父 shell 67988）仍在运行；后续 `vet`、版本查询、`build`、源码指纹 `cmp`、`file`、`codesign`、`mv` 替换 `bin/review2-macos-arm64/cursor-byok`、`hash` 尚未执行或未写入 `status.txt`，结果未确认。目标路径当前仍是 2026-12-15 23:05 的旧候选（65750770 字节，SHA-256 `1f782266eb091658a548c50677e7590153d7752dcaf01e0b20a01dd5a825bc40`），不得标为含 P2 修复的最新版；待脚本完成后再核验新 SHA、源码清单、架构与签名。
- **平台验收（仍未验收，单列）**：真实 Windows 真机迁移、真实桌面端/客户端链路、获授权远端非发布工作流与产物均未验证；macOS 本机单测、竞态、构建及进行中的收口脚本不能替代。独立复核已确认上述 P2 关闭；整体交付核对仍由主控完成，未将独立审查整体标为完成。

#### R17 复审缺陷修复与最终本机收口（r17-followup-local，2026-12-16）

- **独立复核发现与处置**：独立复核指出 3 项 P2、4 项 P3，均属“命令来源代次/锁内快照”范围，已完成修复并留回归用例；不改协议、配置、历史格式、发布条件与默认关闭的续写开关，未提交、未推送、未触发远端、未安装/启动客户端。
  - P2-1 子任务派发：`handleToolInvocation` 原先在最终代次复核前执行 `subagentRuns.CreateRun`，且身份字段锁外读取；`CreateRun` 失败或换代后遗留已登记待处理项/持久化记录。现于同一 `stream.mu` 临界区完成最终代次复核、`reservePendingExecLocked` 与 `CreateRun`，身份字段同锁快照，持久化失败回滚待处理项；`removePendingExec` 仅在未换代时清理。
  - P2-2 shell 观察与缺失回执：四个 shell observer（`await_shell_tool.go`）在持有 `stream.mu` 内检查 `commandSupersededLocked()`；`handleExecResult` 缺失分支与 `handleExecControl` 在 observer 后复核代次并返回 `errStreamSourceSuperseded`，不再落入忽略/缺失或调度分支；`markExecTransportClosed` 同样拒绝被取代命令。
  - P2-3 解锁读取与数据竞态：`checkpoint_blobs.go`（排队发布/就绪发布/同步失败/事件记录）、`service.go`（exec/metadata/background shell/recover/exec dispatch/append tool result）、`interaction_tools.go`、`shell_recovery.go`、`tool_error_completion.go`、`write_tool.go`、`patch_edit_tool.go` 改为锁内快照局部变量；`activeStreamReasoningOrigin` 加 `stream.mu`。
  - P3-1 `removePendingExec`/`removePending` 清理前检查代次，被取代时保留旧待处理项供迟到回执判定。
  - P3-2 `recoverShellWithoutTerminal` 与 `recoverNonStreamingExecAfterStreamClose` 检查 `markExecCompleted` 返回值，false 返回 `errStreamSourceSuperseded`。
  - P3-3 `recordTurnFinalizedSnapshot` 在 `stream.mu` 内检查代次并持锁完成 usage 查询/写入，被取代返回 `errStreamSourceSuperseded` 且不写 usage。
  - P3-4 隐藏 Write/PatchEdit 的 `OpenExec` 错误改为走 `finishWriteOperation`/`finishPatchEditOperation` 生成可恢复工具错误结果，不再以原始错误中断导致 started 无 completed。
- **修前反例与修后回归**：新增 `internal/backend/forwarder/review_followup_test.go` 5 个用例，修前全部失败：`TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun`（换代后仍留下 1 个 subagent run 目录）、`TestR17InterleaveShellObservationAfterPendingSelectedDoesNotMutateNewGeneration`（新代出现 `BackgroundShells["777"]`）、`TestR17HiddenWriteExhaustedMessageIDsFinishAsToolError` 与 `TestR17HiddenPatchEditExhaustedMessageIDsFinishAsToolError`（返回 `bridge message id space exhausted` 且无 completed 工具结果）、`TestR17SupersededTurnFinalizedUsageIsNotRecorded`（返回 nil 并写入 usage）。修复后同组 5 个用例 `go test -count=1 -timeout=120s ./internal/backend/forwarder -run '^TestR17(...)$'` 退出 0（`ok cursor/internal/backend/forwarder 0.914s`）。随后补充缺失/控制分支 observer 后复核（无新增专用交错用例，本轮只做定向与全包回归）。
- **隔离矩阵**：证据目录 `/tmp/r17-review2-final.d0SaZZOm`，隔离 `HOME/USERPROFILE` 为该目录 `home/`，保留原 Go 缓存与 `GOFLAGS=-mod=readonly`，HEAD `e29bccc07db5ef98666f11bc387e493cb0434449`，工作区 46 项（31 个跟踪修改 + 15 个未跟踪），暂存区空；源码清单指纹 `48bb693846815db821651392a90d57157bf66ce0cd7331cb76a57a9cf740f96e`，`source-cmp EXIT=0`（DOC-01 纠正：旧说明称“排除 `docs/process.md`、`task/todo.md`”，复核确认当时清单实际包含这两份文档；测试时 before/after 相同，故该次 PASS 与 `source-cmp EXIT=0` 仍有效，不因说明不准确抹掉真实 PASS），前后 `git status` 一致（收口登记文档、更新计划状态并替换候选后重放该清单，1135 项 `OK`，仅这四个预期文件变化，未改任何代码文件）。步骤及 `status.txt`：`git diff --check`、`git diff --cached --check` 退出 0；`go test -race -count=5 -timeout=15m ./internal/backend/forwarder -run 'TestR17|TestBidiAppend'` 退出 0（83.773s，无 `DATA RACE`）；`go test -race -count=1 -p 1 -timeout=15m ./internal/backend/forwarder` 退出 0（441.924s，无 `DATA RACE`）；`go test -count=1 -p 1 -timeout=20m ./...` 退出 0（38 包 ok、0 FAIL、10 无测试文件）；`go vet -p 1 ./...` 退出 0（日志为空）；`go test -race -count=1 -p 1 -timeout=15m ./internal/backend/agent/...` 退出 0（7 个有测试的包 ok，`step` 无测试文件）；`cursor-tab-server`、`tools/cursor-cli-model-pool`、`tools/log-analyzer` 三独立模块 `go test -count=1 -p 1 ./...` 均退出 0；前端 `npm run build` 与 `yarn test` 退出 0（17 个测试入口：11 个脚本、6 个 `node:test` 文件）。
- **候选重建**：按 `build/darwin/Taskfile.yml` 以隔离 `HOME/USERPROFILE`、`GOOS=darwin GOARCH=arm64 CGO_ENABLED=1`、macOS 10.15 目标运行 `go run ./scripts/release version -config ./build/config.yml`（输出 `2.4.0`）与 `go build -tags production -trimpath -buildvcs=false -ldflags="-w -s -X cursor/internal/buildinfo.Version=2.4.0" ...`，退出 0（5.651s）。产物 `bin/review2-macos-arm64/cursor-byok`，65767282 字节，SHA-256 `275023f1b122a48e77ac934b290d33b438eeb91d5b996e2c99f9088c2eb030bc`，Mach-O 64-bit executable arm64（thin、PIE），`strings -a` 含 `v2.4.0`，`codesign --verify --strict` 退出 0，`Signature=adhoc`、`flags=0x20002(adhoc,linker-signed)`、`CDHash=d594064d41579bde4ee1c7755a4d9157ddfac40e`；`go version -m` 为 `go1.26.1`。替换前候选为 `/tmp/r17-close.xQJ6xn` 构建的 `0962e5cefe3be88e775b283d15d4a500d31937ad0162a19ab501cf71b20d9ef0`（65717586 字节）；更早 `1f782266...` 为压缩修复前历史候选。未启动/安装/发布候选。
- **残余风险（仍未关闭，不得外推为已消除）**：
  - 更广泛的锁外字段读取未穷尽：forwarder 非测试 Go 文件仍有 177 处 `stream.<字段>` 引用，未逐处确认持锁；本轮仅关闭复审定位点和同调用链。
  - `service.go` `failActiveStream`（约 3521 行）原登记称“在代次复核前调用 `clearPendingProviderCompletion(stream)`，换代窗口可能清理新一代待完成 provider completion”；DOC-01 纠正：`clearPendingProviderCompletionAtGeneration` 已在 `actor.go` 的 `stream.mu` 临界区内调用 `generationRejectsLocked` 做同锁 guard，`clearPendingProviderCompletion(stream)` 包装同样经过该校验，此前判断是分析遗漏，不是本轮又修复一次，不作为未修复缺陷。
  - `service.go` `failStream`（约 3487-3493 行）仅对 `errStreamSourceSuperseded` 立即返回，其他 `appendConversationEntries` 写失败仍继续 `failActiveStream`（既有行为）。
  - `compaction.go` `startPendingCompactionSummaryAtSource`（约 450-491 行）在追加 summary request 前已改写 `CurrentCompactionToken/CurrentModelCallID/ProviderActive/ProviderCancel/Phase/PendingCompaction`，追加失败或被拒时只 `cancel()`，未回滚内存状态。
  - `service.go` `driveProvider` 的 compacted 分支（约 2122-2145 行）在 `maybeCompactBeforeProvider` 后直接改写 `ProviderActive/ProviderCancel/UpdatedAt` 并设置相位，未再复核代次。
  - `handleMetadataIntent` 先调用 `observeBackgroundShellAction`/`observeBackgroundTaskCompletionAction` 记录内存动作，再做快照提交；提交被换代拒绝时内存动作是否归入新轮依赖后续 `OpenStream` 重置，未专门验证。
  - `handleRunIntent`（约 943-1021 行）只在入口复核代次，`store` 落盘期间若换代仍可能写入历史；无交错用例。
  - 测试覆盖：P3-1/P3-2 与缺失回执 observer 后复核无专用交错用例；5 个新增用例中部分直接调用 handler（非 actor 路径）；真实桌面端、Windows、远端与跨文件断电原子性等前文未覆盖边界继续适用。
- **平台验收（仍未验收，单列）**：`r17-windows-validation` 需真实 Windows 账户 + 临时 NTFS 目录（含旧根句柄/释放后重试，仅在复现后调整收尾并复验）；`r17-desktop-validation` 需获授权的隔离桌面、预配置测试客户端和本地模型替身；`r17-remote-validation` 的 Windows 定向测试步骤已在工作流中，但远端核验需授权且同一候选/提交已在远端后核对非发布工作流与产物。本机矩阵、候选重建不能替代上述验收；整体仍为 `verified-partial`。

#### R17 复审整改准入与基线冻结（WP-00，2026-12-16）

- **审查结论**：R17 二次复审发现 7 项代码缺陷（FIX-01～FIX-07），含两项 P1：FIX-01 旧流删除重建后按 request_id 重新查到新对象（`broker.go`、`actor.go`），FIX-02 跨请求取消在最终入队时才取新代次（`actor.go`）；另有 FIX-03 后台 shell 数字降级匹配、FIX-04 receiptRetired 截断 durable Task 恢复、FIX-05 SwitchMode 先删 pending/先改内存再分批落盘、FIX-06 压缩摘要先激活后落盘的写失败不终止、FIX-07 Task 交错测试 gate 安装过晚（既有运行记录 `-cpu=1 -count=20`，20/20 gate 超时，102.137s，exit 1）；附带 DOC-01 文档纠正。缺陷证据等级与代码锚点见 [复审整改设计 §2](r17-review-remediation-design.md) 与 [实施方案](r17-review-remediation-plan.md)。整体交付仍为 `verified-partial`，不是 accepted。**本文此前 R17 各节（`r17-followup-repro` 至 `r17-followup-local`）的通过/收口记录均保留为整改前证据**，不代表本轮复审整改已实施或完成。
- **设计批准与准入记录**：用户确认执行计划并指派 WP-00 进入执行；按执行计划约定，确认本计划即视为批准设计 §11.1 的 D-01（对象退役 `ActiveStream.Detached`＋源对象感知内部原语，不重写 actor、不扩大锁到整个 handler）、D-05（同进程固定键重试收敛，不保证未经重试的半写崩溃自动恢复、不做 WAL）、D-06（普通存储错误明确终止本轮，不自动重跑 hook/后台重试、已有合法历史保留）三项选择与 WP-00→WP-01→……→WP-08 实施顺序。设计 §11.3 独立实现模拟首轮 5 项合同阻塞均已 closed，无未关闭阻塞；Design Readiness 据此更新为 approved。批准记录保存在 `/tmp/r17-review-fix.hrz56Z/baseline/approval.txt`。
- **基线冻结**：HEAD `e29bccc07db5ef98666f11bc387e493cb0434449`（与设计基线一致），暂存区为空；`git status --short` 共 48 项（31 个已跟踪修改 + 17 个未跟踪，其中 15 个为实现/测试文件、2 份为整改设计与实施方案文档），Go 版本 `go1.26.1 darwin/arm64`。证据目录 `/tmp/r17-review-fix.hrz56Z` 保存 `baseline/head.txt`、`status.txt`、`staged.patch`、`unstaged.patch`（305315 字节）、`untracked.txt`、`go-version.txt`；patch 不作完整备份。对全部 48 项及 `docs/lessons.md`、`internal/backend/forwarder/subagent_recovery.go`、原 `.cursor/plans/...r17...plan.md` 共 51 个文件做逐文件备份至 `baseline/files/`，`backup-files.sha256`、`backup-source.sha256` 与 `logs/wp00-backup-verify.log` 记录 51/51 `OK`。
- **隔离环境**：`$EVID/env.sh` 在修改 HOME 前记录原 Go 路径 `GOPATH=/Users/yaogj/go`、`GOCACHE=/Users/yaogj/Library/Caches/go-build`、`GOMODCACHE=/Users/yaogj/go/pkg/mod`；设置 `HOME=USERPROFILE=/tmp/r17-review-fix.hrz56Z/home`、`GOFLAGS=-mod=readonly`、`GOPROXY=off`、`GOSUMDB=off`。每个新 shell 只 `source` 本次 `env.sh`；后续每条命令独立日志，用 `PIPESTATUS` 取 `go test` 真实退出码，不擅自联网安装依赖。
- **状态登记**：`task/todo.md` 中 `r17-generation-commit`（WP-02/03/06）、`r17-receipt-identity`（WP-04/05）、`r17-followup-local`（WP-01/07/08）由 completed 降为 in_progress，并登记内部 WP 顺序与方案链接；`r17-followup-repro`、`r17-cancel-batch`、`r17-retired-records` 保持 completed，`r17-windows-validation`、`r17-desktop-validation`、`r17-remote-validation` 保持 pending。原计划 frontmatter 同步这三项为 in_progress。旧 PASS 记录内容保留并标注“整改前证据”。
- **DOC-01 误报纠正（引用设计 §2）**：`clearPendingProviderCompletionAtGeneration` 在 `actor.go:2388` 已由同锁 guard 保护，此前“提前清理会污染新轮”是分析遗漏，不是本轮又修复一次；旧“排除两份文档”的源码清单说明与实际不符（当时清单实际包含它们，before/after 相同仍有适用性），本轮 WP-08 按 DOC-01 一并纠正，历史复盘依据不删除。更正只是记录事实，不影响既有测试 PASS 的有效性，也不把未做的整改写成完成。
- **本阶段结项核验**：对 `baseline/files/` 的 51 个备份逐文件比对，仅 4 个获准更新的状态/设计文档（`task/todo.md`、`docs/process.md`、`docs/r17-review-remediation-design.md`、原 `.cursor/plans/...r17...plan.md`）与基线不同，其余 47 个文件逐字节一致；`docs/r17-review-remediation-plan.md` 未修改，暂存区 diff 与基线一致；`git diff --check` 与 `git diff --cached --check` 退出 0。证据日志为 `$EVID/logs/wp00-verify.log` 与 `$EVID/logs/wp00-content-verify.log`。
- **本阶段范围与回退**：WP-00 只冻结基线、逐文件备份、建立隔离环境与证据目录、登记 todo/process 与准入状态；未改业务代码、未运行开发测试/构建、未提交/推送/安装/发布。无业务回退；任何后续回退按本备份逐块撤销，不覆盖已有工作区改动。

#### R17 复审整改测试同步（WP-01 / FIX-07，2026-12-16）

- **改动范围**：仅修改 `internal/backend/forwarder/review_followup_test.go`。`TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun` 在首次 `r17Append` 之前安装 `commandStageExecBeforeRegistration` gate；随后按 `gate.entered` → `r17StartSecondTurn` 并确认流代次已增长 → `gate.open` 的顺序推进。放行后等待旧 provider handler 结束（渠道在 `ctx.Done()` 之后关闭），确认新轮进入正常 `completed` 终态，并在重新打开的存储与 `_subagents` 目录中断言旧 Task 未持久化任何 run 条目；未改生产 hook。
- **测试同步修正**：该用例在终态前还会发出非终态检查点 Blob。测试侧改为按 Blob 请求编号升序确认待写 Blob，避免终态检查点的 Blob 先被确认后流立即完成、旧 Blob 的迟到 ACK 被终态入口忽略而留下 pending 项（原共享 `r17WaitTerminal` 的 map 迭代顺序会偶发触发该测试夹具挂起）。
- **RED 失败原因**：原用例先启动 provider 才安装 gate，工具调用可能在 gate 安装前通过预登记阶段；基线日志 `$EVID/logs/wp01-red.log` 报 `Task tool invocation did not reach the pre-registration stage`（5.07s）。既有复审记录另有 `-cpu=1 -count=20` 20/20 gate 超时（102.137s，exit 1）。
- **GREEN 验证命令与结果**（隔离环境 `source /tmp/r17-review-fix.hrz56Z/env.sh`，日志位于 `/tmp/r17-review-fix.hrz56Z/logs/`，均 `EXIT=0`）：
  - `go test -count=20 -cpu=1 -timeout=180s ./internal/backend/forwarder -run '^TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun$'` → `ok cursor/internal/backend/forwarder 3.583s`（`wp01-green-20cpu1.log`）。
  - `go test -race -count=5 -timeout=180s ./internal/backend/forwarder -run '^TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun$'` → `ok cursor/internal/backend/forwarder 2.771s`（`wp01-green-race5.log`）。
- **边界**：本 WP 只补齐“派发前换代”窗口的可控同步与断言，不修复也不宣称已验收 FIX-01/FIX-02 的来源隔离；整体 R17 复审整改仍未完成。

#### R17 复审整改来源隔离（WP-02 / FIX-01，2026-12-16）

- **范围与边界**：执行 WP-02 / FIX-01（D-01、设计 §4.2 六步、§4.3 接线表、§4.4 验收）；未开始 WP-03 及之后工作包，未改公共协议/schema/WAL/依赖，未联网、未使用真实账号/客户端/网络，未提交/推送/安装。`r17-generation-commit` 仍为 `in_progress`（还依赖 WP-03、06），整体交付仍为 `verified-partial`。
- **修改文件（18 个源码/测试文件 + `docs/process.md`）**：`types.go`、`stream_source.go`、`broker.go`、`actor.go`、`service.go`、`stream_continuation.go`、`checkpoint_blobs.go`、`checkpoint_memory.go`、`interaction_tools.go`、`write_tool.go`、`patch_edit_tool.go`、`tool_error_completion.go`、`compaction.go`、`shell_recovery.go`、`completion_evidence_gate.go`、`execution_evidence.go`、`await_shell_tool.go`、`interleave_test_hooks.go`（追加两个测试 hook）；新增 `r17_review_source_test.go`。
- **实现要点与锚点**：
  - **对象退役（D-01）**：`ActiveStream.Detached`（`types.go:172`）只在 `detachAndDeleteLocked`（`broker.go:551`）中于 broker.mu + stream.mu 下先置不可逆 `true` 再移除注册项；`RemoveIfIdle` 与 `removeIfIdleForStream` 共用 TryLock 重试协议（`broker.go:588`、`:615`）；延迟终态清理按 expected 对象 + generation + sequence 复核（`broker.go:511` 起）。`stream_source.go` 的 `matchesLocked`、`commandSupersededLocked`、`generationRejectsLocked`、`sourceRejectsLocked`、`beginActorCommand`、`ensureStreamActor` 均纳入 Detached；旧对象无法重建 actor 或提交历史。
  - **源感知原语**：`openStreamWithSource`（`broker.go:45`）在创建/刷新临界区返回对象与 source；`publishAtSource`/`completeAtSource`/`failAtSource`/`cancelAtSource`（`broker.go:951` 起）按“读锁取指针→放锁→等流锁→复核 expected 注册身份/Detached/代次/终态”执行，不持 broker 锁做 IO；`lockExpectedAtSource`（`broker.go:934` 附近）要求 source 绑定且对象仍是注册对象。`publishAtSource` 另加防第二个 End 闸门：非终态事件携带 `End:true` 直接返回错误且不入队；流已终态时任何 `publishAtSource`（含 `End:true`）忽略并返回 nil，不追加事件；合法终态仍经 `completeAtSource/failAtSource/cancelAtSource` 的唯一状态转换产生一个 End，终态重复请求幂等；普通生产事件路径扫描均不传 `End:true`，由 `TestR17ReviewRemovedSourcePublishAtSourceDoesNotEmitEnd` 正反验证。request-only `Publish/Complete/FailEvent/Cancel` 仅保留给外部即时请求与旧测试。
  - **actor / intent 来源**：`InboundIntent` 增加不导出 expected 字段与绑定代次，actor 出队注入；`streamForIntent` 返回对象+source（`actor.go:267`）；`streamGenerationMatches`/`streamIntentGenerationMatchesLocked` 比较对象身份；`handleStreamCommand` 将 timer/compaction 经 `handlerSourceForStream(stream)` 绑定后调用 AtSource 版本（`actor.go:754` 附近），不再经旧 request-only 分发。`scheduleStreamTimer` 在持锁且通过 superseded 检查后捕获 source（`actor.go:2259`）；`scheduleOrphanCancelActor(expected, reason)` 改为 expected 对象+锁内 Detached 检查后捕获 source（`actor.go:2379`）。
  - **首次 run / 恢复固定合同（§4.2）**：`handleRunIntent` 在 expected 流锁内复核来源、Detached 与非终态后调用存储提交，成功后锁外立即 `markPersisted`（`service.go:975`、`:1045` 附近）；`startPersistedRun` 改为 `refreshPersistedRunAtSource`（`service.go:1146`），不再次 OpenStream、不递增 generation；`BidiAppend` recoverable 经 `dispatchRecoverableRunWithSettle` 投递 `streamCommandResumeRun`（`actor.go:257` 附近）并在 actor 调用 `resumePersistedRunAtSource`（`service.go:1272`），沿用 `postStreamCommandWaitSettled` 一次结算；真实入口 `run_first_write_before_delete_rebuild_writes_nothing`、`run_after_write_delete_rebuild_keeps_persisted_ticket` 子场景覆盖。
  - **调用点迁移**：provider 文本/思考/工具事件、exec/控制/交互结果、checkpoint 发布与 blob、工具（interaction/write/patch/edit/shell/await/error completion）、压缩 started/completed/失败/手工完成、成功与失败终态、执行证据重建、历史追加与完成门禁落盘均改为 expected/source 版本；`publishCheckpointAtSource`、`publishCheckpointWithCompletionAtSource`、`publishCheckpointWithTerminalActionAtSource`（`service.go:3660`–`:3674`）及 `publishToolCallCompletedAtSource`、`finishFailedTurnAfterCheckpointAtSource` 等接收 expected/source；`appendConversationEntriesAtSource` 统一在流锁内校验来源。`driveProviderAtSource` 把 source 传入 `maybeCompactBeforeProvider`/`finishManualCompactionNoopAtSource`/`persistDerivedPromptContexts`/`observeShellStreamClose`/`markExecTransportClosed`/`recordExecDispatchMetadata`/`flushAssistantText`/`flushFailedProviderOutput`；`trySpawnStreamContinuation` 接收并透传 source 至 flush 与 `requestProviderActionAtSource`；`completeManualCompactionTurn`、`completeSuccessfulTurn`、完成门禁 helper 均接收 source；`finishDeferredTurnAfterInteraction` 直接调用 `completeSuccessfulTurnAtSource`。
  - **主控补充复核点**：① `Subscribe`（`broker.go:358`）改为循环：取到对象后在加 `stream.mu` 前设测试 hook，持锁后复核 `Detached`，已退役则重新解析当前注册对象，绝不挂到退役对象；② RunSSE（`service.go` 的 `releaseRunSSESubscription`，`:684`）保存订阅时返回的 `subscribedStream`，断连只对 expected 做 `unsubscribeFromStream`（`broker.go:417`）+ 按 expected 安排孤儿取消 + `removeIfIdleForStream(expected)`，不再按 requestID 重查替代对象；③ `publishAtSource` 的 End 闸门如上。三者均在标题含 `TestR17ReviewOldCleanup` 或 `TestR17ReviewRemoved` 的确定性交错测试中先 RED 后 GREEN；保留公开 `RemoveIfIdle(requestID)`、`Cancel`/`CancelActiveProviders` 的即时管理语义与合法终态迟到 ACK（`handleCheckpointBlobResultAtSource` 等仍按期望对象/来源接收迟到 blob ACK，终态重复请求不二次发 End）。`expectedRegistered` 按生产 RequestID 不变式仅查 `broker.streams[trim(expected.RequestID)] == expected`，已删除遍历全表兜底；键与对象不对应按 superseded 拒绝（见下方收口项），未为旧夹具削弱 source 原语。
- **RED→GREEN 证据**（隔离环境 `source /tmp/r17-review-fix.hrz56Z/env.sh`，日志 `$EVID/logs/`，状态 `$EVID/status.txt`）：
  - RED 主体：`wp02-red-main.log` `EXIT=1`（0.735s），3 个顶层测试均失败：`TestR17ReviewRemovedProviderCannotPublishToReplacement`、`TestR17ReviewRemovedSourceRejectsMutations`、`TestR17ReviewOldCleanupCannotRemoveReplacement`（报 `old cleanup callback removed or replaced the new stream object`）。
  - RED 补充交错：`wp02-red-runssesub.log` `EXIT=1`（0.490s），`TestR17ReviewOldCleanupCannotAffectReplacementViaRunSSE` 两个子测试失败（`Subscribe target = ... want replacement`、`old RunSSE disconnect cleanup removed or replaced the new stream object`）与 `TestR17ReviewRemovedSourcePublishAtSourceDoesNotEmitEnd` 失败（`publishAtSource(non-terminal, End=true) error = nil, want rejection`）。
  - GREEN 定向：`wp02-green-runssesub-1.log` `EXIT=0`；`wp02-green-targeted-2.log` `EXIT=0`；计划 §5.4 正则 `TestR17ReviewRemoved|TestR17ReviewOldCleanup|TestR17StaleCommand|TestR17BrokerGeneration|TestR17BidiAppendDequeued|TestR17Dequeued` 的 `wp02-plan-targeted.log` `EXIT=0`（0.933s，12 个顶层/16 个子测试 PASS，0 FAIL，0 SKIP），包含慢存储三方并行、首次写前/写后删除重建、同对象换代与重建拒绝、generation=0 合法对照、订阅竞态复核与 RunSSE 清理隔离；`wp02-related-regression.log` `EXIT=0`（7.503s：`TestAppendSequenceIdentityDeduplicatesRetransmittedRun`、`TestR17SupersededRunCommandFailsSequenceAndRetryExecutesOnce`、`TestReproSlowStoreBlocksBidiAppendCancelAndResult`、`TestCheckpointTimingFixtureReconnectReplaysBacklog`）。
  - GREEN 全包回归：`wp02-full-forwarder-2.log` `EXIT=0`（142.576s，主控补充修复后）；最终 helper 迁移后 `wp02-full-forwarder-3.log` `EXIT=0`（144.330s）；`wp02-migrate-targeted.log` `EXIT=0`。早期 `wp02-structural-targeted.log` 因正则只匹配顶层名产生 `[no tests to run]`，虽退出 0 但不计为通过证据，已由 `-2` 与 `wp02-plan-targeted.log` 取代。
- **§5.4 扫描逐条分类**：
  - `wp02-plan-scan-1.log`（`rg -n 'broker\.(Publish|Complete|FailEvent|Cancel|publishForGeneration|cancelForGeneration)\(' ...`，`EXIT=0`）4 条均在 `broker.go`：`:650` 的 `Publish` 包装内部调用 `publishForGeneration`；`:753` 的 `Fail` 包装内部调用 `FailEvent`；`:800` 的 `Cancel` 包装内部调用 `cancelForGeneration`；`:880` 的 `CancelActiveProviders` 作为停机/主动取消外部即时入口调用 `Cancel`。均属**合法外部即时/旧测试包装器**；生产 handler 无直接调用，其中 `Fail`/`Cancel`/`Publish` 包装的方法体本身已改为 source/终态安全实现（Complete/FailEvent/Cancel 的 request-only 语义仅限外部即时调用）。
  - `wp02-plan-scan-2.log`（`rg -n 'boundStreamSource\(|currentStreamGeneration\(' ...`，`EXIT=0`）全量分类：`actor.go:303/320` `streamForIntent` 首次捕获（持流锁查 Detached/终态）；`actor.go:406/421` `currentStreamGeneration` 定义与 `commandEnvelopeGeneration` 只读兼容回退（绑定了 `command.source` 的命令一律用固定 source；未绑定只出现在旧直接测试或 WP-03 待改的 `cancelOtherConversationActors`，不是发布旁路）；`actor.go:737` 恢复命令使用 actor 注入的 `intent.streamGeneration`；`actor.go:2259` 定时器在锁内校验后捕获；`actor.go:2392` 孤儿取消在 expected 锁内捕获；`broker.go:137/178` `openStreamWithSource` 创建/刷新临界区返回 source；`broker.go:745/781/836` request-only Complete/FailEvent/Cancel 包装为外部即时调用安排终态清理 source；`stream_source.go:34/109/191/207/209` 来源定义、`intentStreamSource`、`actorCommandSource` 与 `handlerSourceForStream`（后者仅直接 handler 测试兼容回退）；`service.go:985/1009` `handleRunIntent` 直接 handler 兼容路径/actor 来源绑定。扫描未发现生产旧发布写入旁路。
  - 残留旧 helper 盘点（`wp02-scan-final.log`）：旧 `appendConversationEntries` 仅剩 `service.go:1587` `persistInterruptedProviderOutput`（无生产调用者，仅既有测试直接调用并保留旧签名）；`completeSuccessfulTurn`、`driveProvider`、`handleToolInvocation`、`handleSubagentEmptyStopAfterToolResult`、`handleAwaitShellToolInvocation`、`handleCheckpointBlobResult`、`queueCheckpointProjection(WithTerminal)`、`handleTimerEvent`、`handleCompactionEvent`、`finishManualCompactionNoop`、`persistCompletionGateRetry/Diagnostic`、`requestProviderAction`、`reconcileStream` 的旧签名入口仅作旧测试兼容包装；生产调用点分别改走对应 `*AtSource`/`*AtGeneration` 版本。`cancelOtherConversationActors` 的最终目标捕获与来源绑定按计划归 WP-03（FIX-02），本 WP 未改其语义。
- **未覆盖与边界**：本 WP 仅做离线本机包级普通测试与全包回归，未在 WP-02 阶段重跑 `-race` 矩阵/根模块/前端/候选构建（计划归 WP-08）；未验证真实桌面端、Windows、远端与真实存储故障注入；`cancelOtherConversationActors` 来源捕获、SwitchMode 单批提交、压缩写失败闭环等仍由后续 WP 负责，不宣称 `generation-commit` 或整体整改完成。
- **备份与回退**：`$EVID/baseline/wp02/files/` 含 21 个基线副本（含 `docs/process.md`、新增 `r17_review_source_test.go.absent.txt`、18 个源码/测试文件及收口时追加的 `execution_evidence_test.go`/`completion_evidence_gate_test.go` 基线）及 `MANIFEST.sha256`。`execution_evidence.go` 基线在工作区原本 clean，按 `HEAD` 重建并记录；`await_shell_tool.go` 用 `HEAD` + `baseline/unstaged.patch` 对应文件 hunk 重建，SHA-256 `218f19b5...` 与 WP-00 `baseline/backup-files.sha256` 记录一致；`stream_continuation.go` 由 WP-00 `baseline/files/` 基线副本补入（哈希 `a8d4faca...` 一致）；`interleave_test_hooks.go` 基线为会话开始时未跟踪版本。`wp02-backup-manifest-verify.log`、`wp02-backup-stream-continuation.log` 与 `wp02-closeout-manifest-verify.log` 均 `OK`（收口后 21/21）。回退须按该逐文件基线与当前工作区取增量撤销，不还原整个已有脏文件；证据目录保留全部 RED/GREEN 与扫描日志。
- **主控收口复核：删除 `expectedRegistered` 遍历兜底（2026-12-16）**：
  - **生产 RequestID 不变式核对**：生产代码中 `ActiveStream.RequestID` 仅在 `broker.openStreamWithSource` 创建对象时设置为规范化注册键（`broker.go` 创建路径），不存在创建后改写流对象的路径；`OpenStream` 刷新现有对象只更新会话/turn/模式等字段，不替换 key 或 RequestID。测试中唯一剩余写入点是新增的拒绝测试自身构造的键对象不匹配场景；真实业务无键对象错位约束。
  - **实现修正**：`broker.go` 的 `expectedRegistered` 删除遍历 `broker.streams` 的兜底，改为唯一校验 `broker.streams[strings.TrimSpace(expected.RequestID)] == expected`；键与对象不对应一律返回 `false`，由调用方按 `errStreamSourceSuperseded` 拒绝，不扩合同。
  - **测试夹具修正（保留原行为断言）**：`execution_evidence_test.go` 的 `TestAppendToolResultCrossTurnSameToolCallIDIsNotDeduped` 不再直接改写 `stream.RequestID/TurnSeq`，改为按 `OpenStream("request-2", same conversation, turnSeq=2)` 注册正确 request key 的替代流并克隆前一轮检查点会话后追加第二轮，仍断言跨轮同 tool_call_id 证据 2 条且 EvidenceID 不同；`completion_evidence_gate_test.go` 的 `cloneCompletionGateStream` 不再把 `request-restart-1` 对象伪造成原 RequestID，改为在 broker.mu+stream.mu 下先 detach/移除原对象，再按原 request key `OpenStream` 创建新对象并载入会话快照（保留 restart 不重复提醒断言）。
  - **新增拒绝对照（不增加顶层门禁）**：现有 `TestR17ReviewRemovedSourceRejectsMutations` 下新增 `key_object_mismatch_rejected`，注册键与对象 `RequestID` 不对应时 `publishAtSource/completeAtSource/failAtSource/cancelAtSource` 均返回 `errStreamSourceSuperseded` 且快照不变。RED 日志 `wp02-closeout-red-keymismatch.log` `EXIT=1`（`publish with mismatched request key error = <nil>, want errStreamSourceSuperseded`）；移除兜底与修正夹具后 `wp02-closeout-green-probe-3.log` `EXIT=0`。
  - **最新验证日志**：`wp02-closeout-execution-evidence.log` `EXIT=0`（0.830s，`execution_evidence_test.go` 全部 45 个顶层 PASS，0 FAIL，0 SKIP）；`wp02-closeout-plan-targeted.log` `EXIT=0`（0.939s，12 个顶层 + 27 个子测试 PASS，0 FAIL，0 SKIP）；`wp02-closeout-full-forwarder.log` `EXIT=0`（144.373s）；`wp02-closeout-final-check.log`：`gofmt -l` 无输出、`git diff --check` 退出 0。
  - **门禁分类统计（不混计）**：计划 WP-08 原 17 项合同门禁中，WP-02 阶段已落地并执行的为原 WP-02 三项顶层门禁 `TestR17ReviewRemovedProviderCannotPublishToReplacement`、`TestR17ReviewRemovedSourceRejectsMutations`、`TestR17ReviewOldCleanupCannotRemoveReplacement`（3 个顶层 + 22 个子测试，共 25 个 PASS 节点）；其余 13 项属于 WP-03～WP-07 尚未实现，本 WP 不宣称 17 项全通过。主控补充的两个额外回归 `TestR17ReviewOldCleanupCannotAffectReplacementViaRunSSE`、`TestR17ReviewRemovedSourcePublishAtSourceDoesNotEmitEnd` 单独统计为 2 个顶层 + 2 个子测试（4 个 PASS 节点），不计入原 17 项合同门禁、不作为其替代。同一日志其余 7 个既有定向回归（BrokerGeneration 1、Dequeued 3、StaleCommand 3，含 3 个子测试，共 10 个 PASS 节点）同样单列。


- **主控验收与 WP-03 启动（2026-12-16）**：主控独立复核 WP-02 通过（严格 request key→expected 指针、业务断言 RED、最终计划定向与全包 PASS、`git diff --check`），确认原 17 项合同门禁结构为 WP-01 已有 1 项 + WP-02 原 3 项 + 后续 13 项，WP-02 补充的 2 个回归单列且不替代原门禁；据此授权执行 WP-03 / FIX-02。`task/todo.md` 未追加新 Todo，`r17-generation-commit` 保持 `in_progress`，WP-02 备份与增量保留。

#### R17 复审整改取消目标捕获（WP-03 / FIX-02，2026-12-16）

- **范围与基线**：仅执行 WP-03 / FIX-02（设计 D-02 §5、实施方案 §6）；基线仍为 `e29bccc07db5ef98666f11bc387e493cb0434449` 叠加既有 WP-02 增量，未开始 WP-04 及之后工作包。未改公开协议/schema/WAL/依赖，未联网、未使用真实账号/客户端/真实环境，未 commit/push/安装；`task/todo.md` 未改。
- **实现与代码锚点**：
  - `actor.go:2413` `cancelOtherConversationActors` 保留 `OtherConversationRequestIDs` 作候选枚举，不再把枚举结果当最终授权；每个候选先通过 `broker.Get` 在短 broker 读锁取得 expected 指针并释放（`actor.go:2423`），再仅持 expected 流锁做一次最终目标捕获：未 `Detached`、`ConversationID` 等于原目标会话、`RequestID` 不等于 keep、非终态（状态与 phase）且 `streamHasInFlightWorkLocked` 为真，同时在同一流锁内捕获 `boundStreamSource(expected.Generation)`，释放流锁后不再重新捕获。
  - `actor.go:2451` 实例级测试 stage `notifyCancelTargetCaptured(expected, source)` 在最终快照（expected+source）完成、取消命令已构造、入队之前于锁外调用；`actor.go:2454` 继续使用 `postStreamCommandWaitContextEnqueue` 的“先入队、再按请求 ctx 有界等待”，未移回 run handler，未持锁等待；`errStreamSourceSuperseded` 按删除/换代拒绝路径静默忽略。`streamCommandCancel` 现在携带 `source`（`actor.go:2438` 捕获、`actor.go:2440` 命令构造）与 `Intent.ConversationID=normalizedConversationID`，只投递到捕获的 expected 对象。
  - `actor.go:2474` 提取 `streamHasInFlightWorkLocked`（仍检查终态状态、`ProviderActive`、非空闲 `Phase`、`PendingProviderAction`、当前代 pending exec/interaction），`actor.go:2464` 原包装器加锁后委托它，保持“空占位不取消”语义；最终捕获不再调用会重复加锁的包装器。
  - `service.go:1485` `handleCancelIntent` 在流锁内额外校验非空目标 `ConversationID` 与当前流 `ConversationID` 一致，防止同一对象同 generation 仅切换会话（`OpenStream` 刷新已有对象但未换代）后被旧取消误伤；与 D-01 的 `sourceRejectsLocked`、`expectedStream` 身份检查共同构成执行边界。取消命令仍可拒绝同对象换代、删除重建和同会话新代。
  - `service.go:291` 增加实例级 `cancelTargetCapturedTestHook` 字段；`interleave_test_hooks.go:115/117/128` 定义 hook 类型、设置与通知函数，生产路径恒为 nil、不改变行为。
  - 新增测试 `internal/backend/forwarder/r17_review_cancel_source_test.go:155` `TestR17ReviewCrossRequestCancelKeepsCapturedSource`（三个子场景：`same_object_switches_to_other_conversation`、`deleted_and_recreated`、`same_conversation_new_generation`）与 `:356` `TestR17ReviewCrossRequestCancelControls`（五个对照：`not_superseded_cancels_exactly_once`、`keep_request_not_canceled`、`other_conversation_not_canceled`、`placeholder_not_canceled`、`canceled_context_still_delivers_cancel`）。
- **RED / GREEN 证据**：
  - RED：为让测试在修前编译并停在预期窗口，先加入实例级 seam 并在旧 `cancelOtherConversationActors` 入队前临时调用（无 source 绑定；仅 RED 临时状态，GREEN 已移至绑定之后）。`$EVID/logs/wp03-red-cancel-target.log` `EXIT=1`：`same_object_switches_to_other_conversation` 失败，替换会话 B 被错误改为 `status=canceled phase=canceled`，backlog 多出 abort 与 `end=true code=canceled`，并落盘 B 的取消历史；`same_conversation_new_generation` 失败，新代被错误取消并落盘；`deleted_and_recreated` 修前因 WP-02 的 `Detached`/`ensureStreamActor` 拒绝已不触碰重建对象（保留为防回退“按 request_id 重查”回归守卫）；五个对照在该 RED 运行中保持通过。
  - GREEN 定向：`$EVID/logs/wp03-green-targeted-1.log` `EXIT=0`（1.098s）。计划要求命令 `go test -count=10 -cpu=1,4 -timeout=180s ./internal/backend/forwarder -run '^(TestR17ReviewCrossRequestCancel|TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther)'` 日志 `$EVID/logs/wp03-count10-cpu1-4.log` `EXIT=0`（12.927s，无死锁/超时）。
  - 取消/并发相关回归：`$EVID/logs/wp03-cancel-targeted-v.log` `EXIT=0`（11.110s，63 个 RUN 节点全部 PASS，0 FAIL，0 SKIP；含全部既有 `.*Cancel.*`、预创建流并发回归与新增用例）。新增两个顶层门禁的 3+5 个子场景全部通过：主测试 1 顶层+3 子测试，对照 1 顶层+5 子测试（10 个 PASS 节点）；`TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther` 1 个顶层 PASS。
  - 全包回归：`$EVID/logs/wp03-full-forwarder.log` `EXIT=0`（149.772s，`ok cursor/internal/backend/forwarder`）。
  - 最终检查：`$EVID/logs/wp03-final-check.log` `EXIT=0`：`gofmt -l` 无输出、`git diff --check` 退出 0、`go test -list '^TestR17ReviewCrossRequestCancel'` 发现新两个顶层测试；`$EVID/logs/wp03-list-cancel-tests.log` `EXIT=0`。
- **真实入口层级、fresh store 与副作用**：主场景通过真实 `BidiAppend` 新 run 派发 → `dispatchInboundIntentWithSettle` → `cancelOtherConversationActors`，在新 run 的 actor 入队前由 stage 暂停，随后分别用真实 `OpenStream` 切会话、真实 `Cancel`+`RemoveIfIdle` 删除重建（检查旧对象 `Detached`）、真实 `OpenStream` 同会话换代；放行后替换对象状态/phase/backlog/检查点快照完全不变，ProviderCancel 0 次，使用 `reopenStore()` 从磁盘读回确认目标会话无取消历史（替换对象与“同会话新代”均无旧请求的 interrupted/canceled 条目）。对照通过生产 `cancelOtherConversationActors` 真实 broker/actor/handler/store 路径验证：未换代取消恰好 1 次（1 个 canceled end、1 组 interrupted+canceled 写入、ProviderCancel 1 次，重复调用不增），keep request 不被取消而另一请求被取消，其他会话与空占位不取消且未命中捕获 stage，ctx 已取消仍最终投递并完成原目标取消。
- **门禁分类统计（不混计）**：原 17 项合同门禁中本 WP 落地 `TestR17ReviewCrossRequestCancelKeepsCapturedSource` 与 `TestR17ReviewCrossRequestCancelControls` 2 个顶层（含 8 个子场景，共 10 个 PASS 节点）；累计已落地 6/17（WP-01 1 + WP-02 3 + WP-03 2），其余 11 项属 WP-04～WP-07，未宣称 17 项全通过。`TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther` 为计划要求的并行回归（1 个顶层 PASS），单列不计入原 17 项；WP-02 的 2 个额外回归保持单列。
- **备份与回退**：`$EVID/baseline/wp03/files/` 保存修改前 `actor.go`、`service.go`、`interleave_test_hooks.go`、`docs/process.md` 4 个基线副本及 `MANIFEST.sha256`，`$EVID/baseline/wp03/absent.txt` 记录 `r17_review_cancel_source_test.go` 修改前不存在；WP-02 备份目录未受影响。回退只撤销本 WP 的取消目标捕获、handler 会话校验、hook 与新增测试，不撤销已验收的 D-01 基础；操作须按逐文件基线取增量，不还原整个已有脏文件。证据日志全部保留在 `$EVID/logs/`，退出码追加在 `$EVID/status.txt`。
- **未覆盖与边界**：本 WP 仅做离线本机 forwarder 包级普通测试（含计划要求的 `-count=10 -cpu=1,4` 与取消/并发定向回归），未在 WP-03 阶段重跑全仓 `-race`/根模块/前端/候选构建（计划归 WP-08）；未验证真实桌面、Windows、远端与真实存储故障注入；未开始 WP-04 后台 shell 身份分类、WP-05 退役 Task 恢复、WP-06 SwitchMode 提交、WP-07 压缩请求写失败闭环。`r17-generation-commit` 仍为 `in_progress`，整体交付仍为 `verified-partial`。

#### R17 复审整改后台 shell 身份匹配（WP-04 / FIX-03，2026-12-16）

- **范围与基线**：仅执行 WP-04 / FIX-03（设计 D-03 §6、实施方案 §7）；基线仍为 `e29bccc07db5ef98666f11bc387e493cb0434449` 叠加既有 WP-02/03 增量，未开始 WP-05 及之后工作包。不改公开协议/schema/WAL、不新增依赖，未联网、未使用真实账号/客户端/真实环境，未 commit/push/安装；`task/todo.md` 未改，`r17-receipt-identity` 仍为 `in_progress`。
- **实现与代码锚点**：
  - `types.go:253/268` 在 `ActiveStream` 增加与 `RecentCompletedExecs` 并行的内部 `RecentCompletedExecIdentities map[uint32]completedExecIdentity`（`ExecID/ToolCallID/Generation/CompletedAt`）；`broker.go:121/172/273` 与 `service.go:1245` 在流创建/刷新、换代重置与持久化 run 刷新处同时初始化/清空两张完成表。`receipt_identity.go:228-255` `activeRecentCompletedExecAtLocked` 与 `pruneExpiredRecentCompletedExecsLocked` 同步过期清理两张表并删除孤立身份项；`service.go:5015` `recentlyCompletedExecExists` 复用同一清理逻辑。
  - `receipt_identity.go:257-478` 新增扫描 `BackgroundShells` 实际记录（不信任 `BackgroundShellsByMessageID` 索引）的 `backgroundShellIDsByExecIDLocked`、`backgroundShellIDsByMessageIDLocked`、`backgroundShellCanonicalPending`、`pendingMatchesBackgroundShellIdentity` 与 locked 分类器 `classifyBackgroundShellReceiptLocked`：精确 exec_id 命中校验非零数字与 canonical `OriginalMessageID`，不等返回 `receiptIdentityConflict`；精确命中不因同号墓碑/近期完成拒绝。仅数字要求恰好一条后台记录，检查同号当前/退役 pending、墓碑/区间摘要、以及活跃近期完成身份（缺失、时间为零或与完成表不一致、Generation 不同、后台或完成 ExecID/ToolCallID 为空或不一致均 ambiguous）；无活跃近期完成且无其他歧义时才允许纯数字兼容。顶层 `classifyExecReceiptLocked` 的仅数字分支也在当前 pending 与同号后台记录身份不一致或多条后台记录时判 ambiguous。
  - `await_shell_tool.go:674` `observeMissingShellExecClientMessage` 在同一 `stream.mu` 内依次做来源复核（`sourceRejectsLocked || commandSupersededLocked`）、后台分类与 `observeShellStreamForShellLocked:710` 应用，不再返回裸指针后锁外修改；`observeMissingBackgroundShellExecClientMessage:495` 及 `observeMissingBackgroundShellSpawnResultLocked:516`/`observeMissingForceBackgroundShellResultLocked:542` 覆盖缺失 spawn/force 结果，目标 shell 不存在时不创建、身份冲突/歧义不修改状态。`applyBackgroundShellIdentityLocked:978` 只补全缺失的 canonical 身份字段并按记录 canonical 值建索引，不把回执输入的 exec_id/message_id 登记为新别名；`backgroundShellIDForMessageLocked:1032` 带 exec_id 时只精确扫描实际记录，不再回退数字索引（现有 spawn 失败与流观察调用点及已被分类器取代的缺失 ShellStream 调用均按此口径核对）。
  - `service.go:1623` `handleExecResult` 的 `!found` 分支顺序调整为：顶层 identity_conflict 返回原错误、ambiguous 诊断后忽略；再调用 ShellStream/后台 shell missing observer，传播冲突、忽略歧义；再处理占位退休/stale、late subagent、近期完成忽略与未知缺失。`handleExecControl` 未新增写入路径（无 pending 时控制消息不修改 `BackgroundShells`，由控制路径用例验证）。`service.go:4966` `markExecCompletedAtSource` 同一流锁内先确认传入 pending 仍是 `PendingExecs` 中当前代次且身份相同的同一个工具（`samePendingExecTool:5009` 比较 trim 后 ExecID、MessageID、ToolCallID），否则返回 false 且零副作用；通过后移除当前 pending，并仅用该真实当前 pending 写入完成时间与身份两表，不从回执输入构造身份。
  - 新增测试 `internal/backend/forwarder/r17_review_shell_identity_test.go`：`TestR17ReviewBackgroundShellReceiptIdentity:263` 覆盖 20 个真实 `dispatchInboundIntent`→`handleExecResult` 子场景（未知 exec_id 的 Exit/Stdout/Backgrounded、精确 exec_id 单独/带数字、双编号冲突、仅数字 canonical 扫描与重复/冲突/退役/近期完成三态及 CompletedAt/Generation/空身份校验、空身份不建记录、精确 exec_id 优先于退役编号与其他工具近期完成）；`TestR17ReviewBackgroundShellLifecycleStillCompletes:739` 用真实 `testExecutionEvidenceStream` 与 execBridge 验证后台化后前台 pending 移除、迟到仅数字 Stdout/Exit 仍正常完成且 stream_close/heartbeat/throw 控制消息前后快照不变；`TestR17ReviewBackgroundShellForegroundStillCompletes:833`、`TestR17ReviewBackgroundShellForceBackgroundPreservesCanonicalIdentity:890`、`TestR17ReviewBackgroundShellCompletionIdentityLifecycle:939` 分别补证前台 shell 正常终态、force background 不覆盖 canonical 身份且不建别名、完成身份表写入/同步清理/换代重置及过期/不匹配 pending 拒绝。后 3 个顶层测试与后补 6 个 ReceiptIdentity 子场景为覆盖补证，不声称修前 RED。
- **RED / GREEN 证据**：
  - RED：`$EVID/logs/wp04-red-unknown-exec-state.log` `EXIT=1`：未知 exec_id 携带同号数字的 Exit 在修前把已有 `BackgroundShells[17]` 从 running 改成 completed，写入 ExitCode/Cwd 并更新 LastActivity/CompletedAt（状态真实变化，非断言缺失）。扩展到首批子场景的 `$EVID/logs/wp04-test-compile.log` `EXIT=1`（16 个 RUN 节点，11 FAIL/5 PASS）：unknown exec_id Exit/Stdout、双编号冲突、仅数字 canonical 扫描、重复后台记录、其他工具近期完成、仅时间无身份、空工具身份、退役编号诊断、当前 pending 身份冲突等 10 个子测试失败（另顶层测试因业务断言失败），4 个正向子场景与 lifecycle 在修前通过；失败同时看到错误输入改写 `BackgroundShells[17]` 或缺少 ambiguous 诊断。
  - GREEN 定向：实现后 `$EVID/logs/wp04-green-attempt1.log` `EXIT=0`（38 PASS 节点，含既有 `TestClassifyExecReceipt*`、`TestExecReceiptAfterRecordEvictionDispositions`、`TestR17InterleaveExecControlAfterPendingSelectedDoesNotTouchNewGeneration`）；覆盖补证 `$EVID/logs/wp04-extended-tests.log` `EXIT=0`（25 PASS 节点）；计划定向命令 `go test -count=1 -timeout=180s ./internal/backend/forwarder -run '^(TestR17ReviewBackgroundShell|TestClassifyExecReceipt|TestExecReceiptAfterRecordEviction|TestR17InterleaveExecControl)'` 日志 `$EVID/logs/wp04-plan-targeted.log` `EXIT=0`（47 PASS 节点，0 FAIL，0 SKIP）。
  - 全包回归首轮 `$EVID/logs/wp04-full-forwarder.log` `EXIT=1`（144.742s）暴露两个既有恢复测试 `TestRecoverNonStreamingExecAfterStreamCloseDoesNotWriteEvidence`、`TestRecoverShellWithoutTerminalDoesNotWriteSuccessEvidence` 直接调用恢复兼容包装器且未在 `stream.PendingExecs` 登记 pending；按 WP-04 当前 pending 约束被正确拒绝（`stream command source superseded by newer generation`）。随后先备份 `execution_evidence_test.go`，仅将这两个夹具改为先 `registerPendingExecLocked` 登记真实 pending（`MessageID 501/502`、对应 ExecID/ToolCallID），并在 lifecycle 测试补“已移除/身份不匹配 pending 拒绝且零副作用”断言；`$EVID/logs/wp04-recovery-fixture-targeted.log` `EXIT=0`，最终定向 `$EVID/logs/wp04-plan-targeted-3.log` `EXIT=0`（49 PASS，0 FAIL，0 SKIP），全包 `$EVID/logs/wp04-full-forwarder-2.log` `EXIT=0`（144.970s，`ok cursor/internal/backend/forwarder`）。
- **真实入口层级、fresh store 与新旧代副作用**：新增主场景均从 `dispatchInboundIntent` 进入真实 `handleExecResult`/`handleExecControl`，经同一流锁内的来源复核、后台分类与 canonical observer 应用；完成后断言 shell 状态/ExitCode/stdout/两个索引/pending/两张完成表/UpdatedAt/Generation/Detached 在错误与歧义前后完全一致。生命周期测试使用真实 `markExecCompleted` 写入完成身份，并验证合法后台流迟到 Stdout/Exit 与控制消息不旁路。本 WP 变更全部是内存流身份/完成证据与既有 handler 回执路径，未新增持久化字段或文件契约，因此未做 fresh store 读回（验收对象是内存流状态与真实 handler 行为）。新旧代方面：`advanceGenerations` 同步清空两张完成表；observer 来源复核拒绝已换代/Detached 流写入；过期/不匹配 pending 的完成请求被拒绝且不修改现有状态，既有跨代/交错回归在全包中通过。
- **门禁分类统计（不混计）**：原 17 项合同门禁中本 WP 落地 `TestR17ReviewBackgroundShellReceiptIdentity`（含 20 个子场景）与 `TestR17ReviewBackgroundShellLifecycleStillCompletes` 2 个顶层；累计已落地 8/17（WP-01 1 + WP-02 3 + WP-03 2 + WP-04 2），其余 9 项属 WP-05～WP-07，未宣称 17 项全通过。新增的 `TestR17ReviewBackgroundShellForegroundStillCompletes`、`TestR17ReviewBackgroundShellForceBackgroundPreservesCanonicalIdentity`、`TestR17ReviewBackgroundShellCompletionIdentityLifecycle` 及两个既有恢复测试的夹具修正单列为补证/回归，不计入原 17 项、不替代原门禁。
- **备份与回退**：`$EVID/baseline/wp04/files/` 保存修改前 `receipt_identity.go`、`await_shell_tool.go`、`service.go`、`types.go`、`broker.go`、`docs/process.md` 6 个基线副本；全包回归后追加备份 `execution_evidence_test.go` 基线，共 7 条 SHA-256 记入 `$EVID/baseline/wp04/MANIFEST.sha256`；`$EVID/baseline/wp04/absent.txt` 记录 `r17_review_shell_identity_test.go` 修改前不存在。回退只按该逐文件基线撤销本 WP 的身份分类、完成表/observer 接线、handler 顺序与夹具修正，不撤销已验收的 WP-02/03 基础，不还原整个已有脏文件；证据日志全部保留于 `$EVID/logs/`，退出码追加在 `$EVID/status.txt`。
- **未覆盖与边界**：本 WP 仅做离线本机 forwarder 包级普通测试（计划定向与全包回归），未在 WP-04 阶段重跑全仓 `-race`/根模块/前端/候选构建（计划归 WP-08）；未验证真实桌面、Windows、远端与真实存储故障注入；未开始 WP-05 退役 Task 恢复、WP-06 SwitchMode 提交、WP-07 压缩请求写失败闭环。整体交付仍为 `verified-partial`。

#### R17 复审整改退役 Task 精确恢复（WP-05 / FIX-04，2026-12-16）

- **范围与基线**：仅执行 WP-05 / FIX-04（设计 D-04 §7、实施方案 WP-05）；基线仍为 `e29bccc07db5ef98666f11bc387e493cb0434449` 叠加既有 WP-01～WP-04 已验收增量，未开始 WP-06 及之后工作包。不改公开协议/schema/WAL、不新增依赖，未联网、未使用真实账号/客户端/真实环境，未 commit/push/安装；`task/todo.md` 未改，`r17-receipt-identity` 仍为 `in_progress`，整体交付仍为 `verified-partial`。
- **实现与代码锚点**：
  - `subagent_recovery.go:190` 新增 `isRecoverableSubagentResultMessage`，仅识别 `SubagentResult` 与 `ForceBackgroundSubagentResult`；`subagent_recovery.go:197/205/229` 新增 `subagentRecoverySnapshot`、锁内构造辅助 `buildSubagentRecoverySnapshotLocked` 与 `captureSubagentRecoverySnapshot`：固定 `stream/source/requestID/conversationID`，stream 非空时要求绑定来源并在 `stream.mu` 内复核 `sourceRejectsLocked || commandSupersededLocked`（被来源复核拒绝返回 `errStreamSourceSuperseded`），外部 intent `ConversationID` 非空且与 live stream 当前会话不一致时返回 `subagent result conversation mismatch`，之后恢复全程只用该固定快照，不中途重取新流/新会话。旧 `recoverLateSubagentResult:243` 保留兼容入口，仅开始时从 broker 取一次当前流；若取得流后在流锁内观察到已 `Detached`（`Get` 放锁与获取流锁之间可发生合法 `RemoveIfIdle`），按无活跃流降级，仅以原 intent `RequestID/ConversationID` 继续精确 durable 恢复，不重新查询 broker replacement、不刷新已退役或替代流镜像；锁对象 `lockedStream` 与选中指针分离，避免对 nil 指针解锁。`recoverLateSubagentResultAtSource:276` 供已持 expected stream/source 的真实 handler 使用。
  - `subagent_recovery.go:289` `recoverLateSubagentResultWithSnapshot` 保持既有 `FindDispatch` 规则不变（非空 exec_id 精确、非零 message_id 精确、有可信会话优先按父会话否则按父 request、唯一匹配、不强制两者同时相等），复用既有 `prepareRecoveredSubagentTerminal` → `recoverSubagentTerminalPrepared` 幂等父历史追加（tool_result、handoff metadata、execution evidence）→ `MarkParentCommitted` 链路；父会话不存在时不重建并落 `awaiting_parent_resume`；首个终态胜出；ForceBackground 保留既有 canceled 覆盖语义；未改存储格式。
  - `subagent_recovery.go:368` 新增 `refreshSubagentRecoveryCheckpoint`：提交成功后先经 `interleave_test_hooks.go:29-32` 的 `commandStageSubagentRecoveryCommitted`（另加兼容入口锁外阶段 `commandStageSubagentRecoveryLegacyAfterLookup` 供确定性交错测试），再在 `stream.mu` 内复核来源绑定、`sourceRejectsLocked`、`commandSupersededLocked`、会话一致性与终态；已换代/删除/来源失效/会话变化时只跳过镜像刷新（不撤销已 durable 提交的旧结果），仍有效时重读最新父会话替换 `CheckpointConversation` 并 `rebuildStreamExecutionEvidenceLocked`。不删除或完成新 pending，不改 `Mode/ProviderActive/PendingProviderAction`/取消状态，不调用 `reconcileStream`，不重派 Task。
  - `service.go:1639/1714/1722` 的 `handleExecResult` terminal subagent 分支、`receiptRetired` 分支与既有 unknown/completed 恢复入口统一改走 `recoverLateSubagentResultAtSource`：`receiptRetired` 仅对 `SubagentResult/ForceBackgroundSubagentResult` 先尝试精确 durable 恢复，无匹配仍按 `ignored_stale_generation` 忽略，普通旧 shell/read 不进入恢复；stream 为空的早期入口仍保留旧包装 `recoverLateSubagentResult`。
  - 新增测试 `internal/backend/forwarder/r17_review_subagent_recovery_test.go`：`TestR17ReviewRetiredSubagentResultPersists:554` 覆盖上一代 pending、多轮后墓碑、ForceBackground 三个子场景；`TestR17ReviewRetiredSubagentIdentityAndIdempotency:741` 覆盖外部/流内错误会话拒绝、错误 exec/message 身份 stale、dispatch 歧义、父会话缺失不重建、重复与 8 并发幂等、prepare cancel 首终态胜出、ForceBackground 首终态胜出、跨 request 同父会话成功；`TestR17ReviewSubagentRecoveryRefreshRespectsSource:1393` 通过提交后 stage 暂停覆盖换代后跳过刷新与流删除重建后不触碰 replacement 两个场景，并通过兼容入口锁外 stage `r17RunLegacyRecoveryDetachAfterLookup:1237` 覆盖 Get 后旧流被合法 `RemoveIfIdle` 退役、同 request 创建替代流时原 request 回退与原 ConversationID 回退两个确定性交错场景。
- **RED / GREEN 证据**：
  - 先以 `$EVID/logs/wp05-list-tests.log`（`go test -list '^(TestLateSubagentResult|TestAppendSubagentToolResultIdempotent|TestRecoverSubagentTerminalPrepared|TestR17SubagentPrepared)' ...`，`EXIT=0`）核对命中 19 个既有相关测试（`TestLateSubagentResult*` 5、`TestAppendSubagentToolResultIdempotent_*` 8、`TestRecoverSubagentTerminalPrepared_*` 5、`TestR17SubagentPreparedThenGenerationSwitchControlsParentCommit` 1），确认旧前缀回归确实被发现。
  - RED：`$EVID/logs/wp05-red-retired-persist.log` `EXIT=1`：`TestR17ReviewRetiredSubagentResultPersists/previous_generation` 在真实 `BidiAppend` 派发、换代并投递 retired `SubagentResult` 后，fresh store 读回 `fresh run status = dispatched, want parent_committed`（分类断言已命中 `receiptRetired`/`exec_id_prior_generation_record`，但旧实现直接 stale 忽略，确认是业务断言失败而非编译/超时）。后续 `$EVID/logs/wp05-identity-idempotency-1.log` `EXIT=1` 仅因两个新增夹具的流快照比较把首次派发启动 actor 的初始化差异（`Phase ""→idle`、`ActorMailbox false→true`）也算入变化；新增 `r17AssertSnapshotUnchangedExceptCheckpointAndActor` 归一化该夹具断言后 `$EVID/logs/wp05-identity-idempotency-2.log` `EXIT=0`，未改生产逻辑，不记为业务 RED。墓碑、ForceBackground、身份/幂等与刷新场景是在核心实现后补充的覆盖补证，不声称各自拥有独立修前 RED。**主控暂缓验收后的缺陷修复 RED**：先加入锁外 stage `commandStageSubagentRecoveryLegacyAfterLookup` 并在修复 nil 解锁前运行新增交错子测试，`$EVID/logs/wp05-followup-red-legacy-detach.log` `EXIT=1`：`legacy_entry_detach_after_lookup_request_fallback` 在真实 `dispatchInboundIntent` 兼容入口中，hook 于 `broker.Get` 返回后合法调用 `RemoveIfIdle` 退役旧终态流并创建同 request 替代流，随后旧代码把 `stream` 置 nil 后仍执行 `stream.mu.Unlock()`，触发 `panic: runtime error: invalid memory address or nil pointer dereference`，栈定位 `subagent_recovery.go:254`，0 PASS、1 FAIL、0 SKIP，确认确定性命中主控指出的崩溃路径。
  - GREEN：`$EVID/logs/wp05-green-retired-persist-1.log` `EXIT=0`（持久化主场景通过）；`$EVID/logs/wp05-persist-subtests-1.log` `EXIT=0`（1 顶层 + 3 子测试 PASS）；`$EVID/logs/wp05-identity-idempotency-2.log` `EXIT=0`（1 顶层 + 10 子测试 PASS）；`$EVID/logs/wp05-refresh-source-1.log` `EXIT=0`（1 顶层 + 2 子测试 PASS）；计划定向命令 `go test -count=1 -timeout=180s ./internal/backend/forwarder -run '^(TestR17ReviewRetiredSubagent|TestR17ReviewSubagentRecovery|TestLateSubagentResult|TestAppendSubagentToolResultIdempotent|TestRecoverSubagentTerminalPrepared|TestR17SubagentPrepared)'` 日志 `$EVID/logs/wp05-plan-targeted-1.log` `EXIT=0`（22 顶层 PASS、42 子测试 PASS、0 FAIL、0 SKIP，3.557s）；全包 `$EVID/logs/wp05-full-forwarder-1.log` `EXIT=0`（151.158s，`ok cursor/internal/backend/forwarder`，780 顶层 PASS、467 子测试 PASS、0 FAIL、1 SKIP 为既有 `TestBidiLatencyBench`）；静态核对 `$EVID/logs/wp05-static-check-2.log` `EXIT=0`（`gofmt -l` 4 个 Go 文件输出为空、`git diff --check` 通过、WP-05 基线备份 4/4 与 `MANIFEST.sha256` 一致）。**复核修正 GREEN**：修复后 `$EVID/logs/wp05-followup-green-legacy-detach.log` `EXIT=0`（新增两个交错子测试 PASS）；`$EVID/logs/wp05-followup-refresh-all.log` `EXIT=0`（刷新测试 1 顶层 + 4 子测试 PASS）；计划定向回归 `$EVID/logs/wp05-followup-plan-targeted-1.log` `EXIT=0`（22 顶层 PASS、44 子测试 PASS、0 FAIL、0 SKIP，3.624s）；全包回归 `$EVID/logs/wp05-followup-full-forwarder-1.log` `EXIT=0`（151.920s，780 顶层 PASS、469 子测试 PASS、0 FAIL、1 SKIP 为既有 `TestBidiLatencyBench`）；复核静态核对 `$EVID/logs/wp05-followup-static-check.log` `EXIT=0`（`gofmt -l` 无输出、`git diff --check` 通过、`wp05` 与 `wp05-followup` 两组基线备份各 4/4 与 `MANIFEST.sha256` 一致）。
- **真实入口层级、fresh store 与新旧代副作用**：主场景以真实 `BidiAppend` 启动本地 provider 替身，provider 发出 `Task` 工具事件并由真实 `handleToolInvocationAtSource` 调用 `OpenExec`/`CreateRun` 建立 durable run 与 pending；再以真实 `BidiAppend` 推进第二轮/第三轮 generation，经真实 `dispatchInboundIntent` → actor → `handleExecResult` 投递 `SubagentResult`/`ForceBackgroundSubagentResult`，不直接调用恢复函数。fresh store 读回使用 `harness.reopenStore()` 与新建的 `NewSubagentRunStore(harness.historyDir)` 从磁盘校验：旧 Task 的 `tool_result`、`subagent_handoff_recovery` metadata、`execution_evidence` metadata 各恰 1 条，逐项校验 request/turn/model/tool/root/parent 身份、幂等键=父提交键、metadata 中 parent 身份与 terminal category、evidence `ToolKind=task` 与终态状态，以及 fresh run `status=parent_committed` 与 envelope payload/category 匹配（成功/canceled）。父会话缺失场景 fresh `LoadConversation` 为 `(nil,nil)` 且未重建、run 为 `awaiting_parent_resume`。新旧代副作用：旧 pending 在换代后保留旧代标识、多轮后进入墓碑并从 `PendingExecs` 移除，新代 `Mode=PLAN`、`ProviderActive=true`、`PendingProviderAction=start`、sentinel pending、backlog 与 checkpoint sentinel 在恢复提交后保持不变；提交后有效流仅 checkpoint 镜像被替换为 fresh store 最新会话，换代或删除重建时 replacement 快照（含 sentinel checkpoint）完全不变，同时旧 durable 恢复批次仍恰一次；provider 调用数与旧 Task tool_call 均未增加，确认未重派 Task、未 reconcile；8 并发与重复投递幂等，prepare cancel / ForceBackground 首终态未被迟到 success 覆盖；错误会话/exec/message/歧义/缺失父会话路径均未写入恢复条目且未污染新代状态。新增的兼容入口 Get 后退役交错场景中，旧终态流被合法 `RemoveIfIdle` 置 `Detached` 并从 broker 移除后，同 request 创建了不同会话且带 `Mode=PLAN`、`ProviderActive=true`、`PendingProviderAction=start`、sentinel pending 与 checkpoint sentinel 的替代流；恢复按原 intent request/会话回退后，fresh store 读回旧父会话恰 3 条恢复条目（tool_result/handoff/evidence 各一次）且 fresh run 为 `parent_committed`，替代会话 fresh 条目为 0，旧退役流与替代流快照（含 checkpoint sentinel）均保持不变，provider 调用为 0，证明未重查 replacement、未刷新旧退役流或替代流，也未重派 Task。
- **门禁分类统计（不混计）**：原 17 项合同门禁中本 WP 落地 `TestR17ReviewRetiredSubagentResultPersists`、`TestR17ReviewRetiredSubagentIdentityAndIdempotency`、`TestR17ReviewSubagentRecoveryRefreshRespectsSource` 3 个顶层（含 17 个子场景，共 20 个 PASS 节点；主控暂缓验收后新增的 2 个 Get 后退役交错子场景并入既有刷新门禁测试，不新增顶层门禁）；累计已落地 11/17（WP-01 1 + WP-02 3 + WP-03 2 + WP-04 2 + WP-05 3），其余 6 项属 WP-06/WP-07，未宣称 17 项全通过。计划定向中的 19 个既有相关回归单独统计，不计入原 17 项、不替代合同门禁。
- **备份与回退**：`$EVID/baseline/wp05/files/` 保存修改前 `service.go`、`subagent_recovery.go`、`interleave_test_hooks.go`、`docs/process.md` 4 个基线副本，`MANIFEST.sha256` 记录原始与备份成对 SHA-256（备份 4/4 校验一致）；`$EVID/baseline/wp05/absent.txt` 记录 `r17_review_subagent_recovery_test.go` 修改前不存在；WP-04 备份未被覆盖。主控暂缓验收后的修复另建 `$EVID/baseline/wp05-followup/files/` 备份修改前 `subagent_recovery.go`、`interleave_test_hooks.go`、`r17_review_subagent_recovery_test.go`、`docs/process.md` 4 个副本及 `MANIFEST.sha256`（不覆盖 WP-05 原始基线）。回退只按对应逐文件基线撤销本 WP 增量，不撤销已验收的 WP-01～WP-04 基础，不还原整个已有脏文件；证据日志全部保留在 `$EVID/logs/`，退出码追加在 `$EVID/status.txt`。
- **未覆盖与边界**：本 WP 仅做离线本机 forwarder 包级普通测试（计划定向与全包回归），未在 WP-05 阶段重跑全仓 `-race`/稳定性矩阵/根模块/前端/候选构建（计划归 WP-08）；未验证真实桌面、Windows、远端与真实存储故障注入；未开始 WP-06 SwitchMode 单批提交、WP-07 压缩请求写失败闭环。交付状态仍为 `verified-partial`，停在 WP-05 验收点。

#### R17 复审整改 SwitchMode 单批提交（WP-06 / FIX-05，2026-12-16）

- **范围与基线**：仅执行 WP-06 / FIX-05（设计 D-05 §8、实施方案 §9）；基线仍为 `e29bccc07db5ef98666f11bc387e493cb0434449` 叠加既有 WP-01～WP-05 已验收增量，未开始 WP-07 及之后工作包。不改公开协议/schema/WAL、不新增依赖，未联网、未使用真实账号/客户端/真实环境，未 commit/push/安装；`task/todo.md` 未改，整体交付仍为 `verified-partial`。
- **实现与代码锚点**：
  - `types.go:242/272/287` 为 `ActiveStream` 新增内部 `PendingSwitchModeCommits`（键 InteractionID）及 `switchModePendingIdentity`、`pendingSwitchModeCommit`（generation、会话/请求/turn、批准/目标/结果文案、pending 身份、深拷贝 Entries/ToolCall）。`broker.go:109/171/276` 与 `service.go:1219` 负责初始化/刷新；换代 `resetStreamForNewGenerationLocked` 清空，`service.go:3521` `removePendingInteractionLocked` 同步删除，成功 `onCommit` 删除。该 map 仅为进程内重试状态，无磁盘格式变更、不上报旧进程数据。
  - `interaction_tools.go:206` 固定稳定基础键 `switch-mode:` + SHA-256(JSON 数组 `[conversationID, requestID, turnSeq, interactionID, toolCallID, modelCallID]`)；`:213` 严格校验 SwitchMode 响应结构；`:239` `prepareSwitchModeCommit` 在 `stream.mu` 内复核来源与同一 pending，首次有效响应固定整批 prepared（复用 `buildToolResultHistoryEntries` 与现有构造器，保留 ToolCall 编码、reasoning、ModelCallID 与适用 evidence；批准追加 mode metadata 与 mode_change prompt_context，赋 `:result`/`:evidence`/`:mode`/`:prompt` 固定键；拒绝仅结果条目），冲突重传返回错误且不覆盖，未消费 pending。
  - `interaction_tools.go:336` `handleSwitchModeInteractionResult`：验证响应/目标 → prepared → 单次 `commitConversationEntries`（update 仅批准时设持久 `ConversationFile.Mode=targetAlias`；onCommit 内仅批准设 `stream.Mode`、`removePendingInteractionLocked`、删除 prepared、更新时间与执行 evidence；locked precondition 在同一提交临界区复核 Detached/来源/命令代次、当前 pending 身份及 prepared 一致性）→ 解锁后一次 `publishToolCallCompletedAtSource` → `syncSummaryCarryForwardAtSource` → `publishCheckpointAtSource` → 按原恢复策略（switch_mode 自动恢复，不进入 terminal completion 记忆）→ `reconcileStreamAtSource`；每步 superseded 直接停止，非 superseded 错误交 `failSwitchModeCommitAfterFailure`（`:466`）按原 source 调用 `failStreamIfNonTerminalAtSource` 收口失败终态，收口自身非 superseded 失败时以 `broker.failAtSource` 兜底并保留原始错误；提交失败直接返回，不 fail 流、Mode 不变且 pending/prepared 保留。
  - `checkpoint_memory.go:117` `commitConversationEntries` 新增可选 `precondition func() (apply bool, err error)`（代次校验后、写盘前持 `stream.mu` 调用；false 返回 `(nil,false,nil)`、err 返回 `(nil,false,err)`；nil 保持既有语义）；注释明确单批不是跨文件事务、可能 context 已写而 state 未写。全量调用点已核对：`checkpoint_memory.go:108`、`service.go:2271`、`stream_source_test.go` 两处传 `nil`，仅 SwitchMode 分支传 locked precondition。`service.go:3153/3175` 抽出无 IO `buildToolResultHistoryEntries` 供原工具结果追加与 SwitchMode 共用，保留原命令覆盖与 evidence 行为。
  - 测试接缝披露：`service.go:292-317` 新增仅测试注入的 `checkpointQueueTestHook`（投影与 token 改写后、Blob 排队前调用；生产恒为 nil），只用于提交后排队失败与失败收口前换代两个对照；未新增公共 API/持久字段。
  - 新增 `internal/backend/forwarder/r17_review_switch_mode_test.go`：`TestR17ReviewSwitchModeCommitBeforeCompletion` 覆盖 approved、rejected、invalidResponses（nilResponse/wrongOneof/switchResponseNilResult/approvedNilPayload/rejectedNilPayload）、summaryFailureAfterCommit、projectionFailureAfterCommit、queueFailureAfterCommit；`TestR17ReviewSwitchModeWriteFailureRetry` 覆盖 preWriteFailureRetry、contextWrittenStateFailureRetry；`TestR17ReviewSwitchModeConflictAndSupersede` 覆盖 conflictAfterPreparedWriteFailure、invalidTarget、preCommitSupersede、preparedClearedOnSupersede、failureClosureSupersede、successDuplicate 及 precondition 合同子场景 commitPreconditionContract。
- **RED / GREEN 证据**：
  - RED（修前业务断言失败，无编译失败/超时）：`wp06-red-commit-before-completion.log` `EXIT=1`（1 节点通过仅 nilResponse 覆盖，10 节点失败：approved 旧实现 `context writes = 3, want single batch 1`；rejected 固定键全 0；invalidResponses 四个结构错误 dispatch 返回 nil；summaryFailure 旧 fresh store mode=`agent` want `plan`；projectionFailure 固定键全 0）；`wp06-red-write-failure-retry.log` `EXIT=1`（0 通过/3 节点失败：写前与半写失败都先移除 pending，`ok=false`）；`wp06-red-conflict-supersede.log` `EXIT=1`（2 个覆盖子测试通过：preCommitSupersede/preparedClearedOnSupersede；4 节点失败：conflict/invalidTarget 错删 pending、successDuplicate 固定键为 0）；`wp06-red-summary-failure-recheck.log` `EXIT=1`（0 通过/2 节点失败，改用磁盘 state 故障注入后复现 summary 失败旧实现未持久 mode）。RED 日志均无 SKIP。
  - GREEN：计划定向命令 `go test -count=1 -timeout=180s -v ./internal/backend/forwarder -run '^(TestR17ReviewSwitchMode|TestCancelBatch|TestR17StaleCommandHistory|TestClassifyInteractionReceipt)'` → `$EVID/logs/wp06-directed.log` `EXIT=0`（4.168s，8 顶层 PASS、含子测试共 28 PASS、0 FAIL、0 SKIP；`TestR17ReviewSwitchMode*` 3 顶层共 23 PASS）。专项最终汇总 `$EVID/logs/wp06-green-all-switch-mode-r2.log` `EXIT=0`（4.354s，3 顶层 PASS、23 PASS、0 FAIL、0 SKIP）；中间分项 `$EVID/logs/wp06-green-commit-before-completion-r2.log` `EXIT=0`、`$EVID/logs/wp06-green-write-failure-retry-r3.log` `EXIT=0`、`$EVID/logs/wp06-green-conflict-supersede.log` `EXIT=0`。
  - 全包回归：`go test -count=1 -timeout=300s ./internal/backend/forwarder` → `$EVID/logs/wp06-full-forwarder-package.log` `EXIT=0`（148.061s，`ok`）；为核对无隐式 SKIP 再以 `-v` 运行 `$EVID/logs/wp06-full-forwarder-verbose.log` `EXIT=0`（148.222s，783 顶层 PASS、含子测试共 1272 PASS、0 FAIL、1 SKIP 为既有 `TestBidiLatencyBench`）。静态检查：`go vet ./internal/backend/forwarder` `$EVID/logs/wp06-go-vet.log` `EXIT=0`；`gofmt -l` 显式文件列表 `$EVID/logs/wp06-gofmt-check-r2.log` `EXIT=0` 且无输出（前一条 `wp06-gofmt-check` `EXIT=2` 是 zsh 未拆分文件列表的命令包装错误，未执行格式检查，已以显式列表重跑）；`git diff --check` 对 WP-06 变更文件（含 `docs/process.md`）`EXIT=0`。
- **真实入口层级、fresh store 与新旧代副作用**：主路径经真实 `BidiAppend` 启动本地 provider 替身发出 SwitchMode 工具事件并等待 pending 登记/结算，再经真实 `dispatchInboundIntent` → actor → `handleSwitchModeInteractionResult` 消费响应（重复与 precondition 场景另走同一 `handleInteractionResult` 直接入口）；设置阶段通过真实 `kv_result` 确认 pass1 挂起 checkpoint Blob，避免终端流不再处理 ACK。fresh store 用 `harness.reopenStore().LoadConversation` 从临时 HOME/USERPROFILE/history 磁盘读回，核对 Mode、`switch-mode` 固定键 result/mode/prompt 各 1 且总 3、tool_result 的 Arguments/ReasoningContent/ToolCall protojson、mode metadata 与 mode_change prompt_context 内容、版本一致。成功/拒绝/失败后 pending 与 prepared 清理；写前与 context 已写/state 失败时 pending/prepared 保留且无 completed；冲突不覆盖 prepared；preCommit/preparedCleared/failureClosure 换代后替换流 snapshot 与持久状态不变、旧 prepared 清空；提交后 summary/投影/排队失败保留已提交 Mode/固定历史并最终唯一 failed end，重发 handler 返回 missing、外部终态入口静默忽略，无第二 completed/新 provider/落盘。
- **门禁分类统计（不混计）**：原 17 项合同门禁中本 WP 落地 `TestR17ReviewSwitchModeCommitBeforeCompletion`、`TestR17ReviewSwitchModeWriteFailureRetry`、`TestR17ReviewSwitchModeConflictAndSupersede` 3 个顶层（20 个子测试，共 23 个 PASS 节点）；累计已落地 14/17（WP-01 1 + WP-02 3 + WP-03 2 + WP-04 2 + WP-05 3 + WP-06 3），其余 3 项属 WP-07，未宣称 17 项全通过。计划定向中的 5 个既有相关回归单列，不计入原 17 项；commitPreconditionContract 为接口合同覆盖子场景，不新增顶层门禁。
- **备份与回退**：`$EVID/baseline/wp06/files/` 保存修改前 `interaction_tools.go`、`checkpoint_memory.go`、`types.go`、`broker.go`、`service.go`、`stream_source_test.go`、`docs/process.md` 7 个基线副本及 `MANIFEST.sha256`（备份路径 7/7 校验一致）；`$EVID/baseline/wp06/absent.txt` 记录 `r17_review_switch_mode_test.go` 修改前不存在；WP-01～WP-05 备份未覆盖。回退只按对应逐文件基线撤销本 WP 增量（含新增测试文件归零），不撤销已验收 WP-01～WP-05 基础、不还原整个已有脏文件；证据日志全部保留在 `$EVID/logs/`，退出码追加在 `$EVID/status.txt`。
- **未覆盖与边界**：单批提交只约束“一次存储提交调用、固定幂等键与 onCommit 内存状态”，不将跨 context.json/state.json 两个文件包装成事务或断电原子性；context 成功/state 失败后磁盘可能为新历史+旧 state，同响应重试依赖固定键跳过已有条目并补写 state/Mode 才能收敛，fresh store 在重试前只能如实断言该半写状态；不承诺未经重试的崩溃恢复、不增加 WAL/公开 schema、不宣称跨断线全局 exactly-once。本 WP 仅做离线本机 forwarder 包级普通测试（定向与全包），未在 WP-06 阶段重跑全仓 `-race`/稳定性矩阵/根模块/前端/候选构建（计划归 WP-08）；未验证真实桌面、Windows、远端与真实存储故障注入；未开始 WP-07 压缩请求写失败闭环。交付状态仍为 `verified-partial`，停在 WP-06 验收点。

#### R17 复审整改压缩请求提交成功才激活摘要（WP-07 / FIX-06，2026-12-16）

- **范围与基线**：仅执行 WP-07 / FIX-06（设计 D-06 §9、实施方案 WP-07）；基线仍为 `e29bccc07db5ef98666f11bc387e493cb0434449` 叠加既有 WP-01～WP-06 已验收增量。未启动 WP-08，不改公开协议/schema/WAL、不新增依赖，未联网、未使用真实账号/客户端/真实环境，未 commit/push/安装；`task/todo.md` 未改，整体交付仍为 `verified-partial`，停在 WP-07 验收点。
- **实现与代码锚点**：
  - `types.go:228` 新增内部布尔 `ActiveStream.CompactionStartFailureClaimed`；`broker.go:281` 在 `resetStreamForNewGenerationLocked` 中随新 generation 归零；`stream_source.go:207` 抽出已持锁的 `handlerSourceLocked`，供直接入口在同一次流锁内固定来源。
  - `compaction.go:467` `handlePreCompactTerminalAtSource` 在锁内同时固定原 `expectedPlan` 指针、`expectedToken`、来源并克隆 `localPlan`（写入 hook guidance），不再把本地 clone 赋给 `stream.PendingCompaction`；直接入口 `startPendingCompactionSummary:503` 同样在单次锁内取来源、expected plan/token 与本地 clone。`compaction.go:535` 统一 helper 使用 `commitConversationEntries(..., update=nil, onCommit, precondition)`：提交前校验来源/非终态/指针/token/SummaryModelCallID 为空；onCommit 才递增 token 并激活 `CurrentModelCallID`、`ProviderActive/ProviderCancel`、`PendingProviderAction`、`SummaryModelCallID`、`Phase/UpdatedAt`；`localPlan` 携带本次局部生成的 summary model call ID 进入 `newCompactionRequestEntry` 但不提前写流字段。preAppend hook 在锁外；提交前 precondition 对同代终端、plan 替换、重复 hook、token 不符返回未应用无错误；`!applied` 外层区分 superseded（裸返回）与同代取消（清本代原 plan 后返回 nil），不改写替换 plan 或新代；postCommit hook 后在锁内再次复核来源、claimed、计划/token/当前 model call、局部 ctx 和终态才启动 goroutine。
  - `compaction.go:667` `settleCompactionSummaryStartFailureAtSource` 处理普通存储错误：先复核来源；若已换代返回未包装 `errStreamSourceSuperseded`；若同代已取消/完成、指针/token 已变或已有 summary ID，仅取消局部 ctx 并返回 `compactionStartSettledError{cause}`（保留原始 IO，不清理不 fail）；仅非终态且仍属本 plan 时在同锁内置 `CompactionStartFailureClaimed=true`、清除本代 `PendingCompaction` 及本次 provider 活动/阻挡 pending action，锁外 cancel 并沿既有 `failStreamAtSource` → checkpoint blob 确认/5 秒超时链收口，错误记录写失败不掩盖原 IO。`compaction.go:64` 新增 `compactionStartSettledError`（`Error`/`Unwrap`）。`compaction.go:2723` 摘要 attempt 在 hook 后、调用外部 provider 前于锁内复核来源/claimed/ctx/终态/current model call。
  - 错误消费链：`actor.go:660` `settleActorCommandError` 在 superseded、`!hasResult` 和通用 provider/compaction 自动失败分支之前用 `errors.As` 直接透传 settled error；`actor.go:835` `reconcileStreamAtSource`、`actor.go:794` `requestProviderActionAtSource`、`service.go:2319` `driveProviderAtSource`（初始、compacted 分支、最终启动 provider 前）及 `compaction.go:394` `beginPendingCompaction`（两处锁内）均在产生新工作前检查 `CompactionStartFailureClaimed` 并返回 claimed settled error；`service.go:2452` compacted 分支在 claimed 时不重置状态为等待摘要/active。`service.go:3722/3911` `failStreamIfNonTerminalAtSource`/`failStreamAtSource` 将 settled error 直接透传；`service.go:2457` driveProvider compactErr settled 直接透传而不二次设置失败相位/自动失败。
  - 测试接缝披露：`compaction.go:46-60` 新增仅测试注入的 `compactionSummaryPreAppendTestHook`、`PostCommit`、`BeforeProvider`、`RunnerFinished`、`compactionStartFailureCleanupTestHook`（生产恒为 nil），用于确定性注入同代取消/plan 替换/换代、提交后取消、runner 启动后 provider 调用前取消与失败清理前交错；不新增公共 API/持久字段。
  - 新增 `internal/backend/forwarder/r17_review_compaction_failure_test.go`：`TestR17ReviewCompactionRequestFailureTerminates` 覆盖 real ExecResult context 写前失败经 blob ACK、ExecControl Throw context 失败经真实 5 秒超时、state 半写保留诊断历史、同代 plan 替换先发生、同代 cancel 先发生、claimed 阻塞 begin/reconcile/drive 直到新 generation、settled error 不触发异步/通用失败；`TestR17ReviewCompactionSupersededFailureDoesNotFailNewTurn` 覆盖 preAppend 换代、preAppend 同代 plan 替换、cleanup 前换代；`TestR17ReviewCompactionSuccessStartsOnce` 覆盖成功摘要仅启动一次与重复回执、preAppend 同代取消、post-commit cancel、runner 调 provider 前取消。
- **RED / GREEN 证据**：
  - RED（修前业务断言失败，无编译失败/超时）：`wp07-red-initial-r2.log` `EXIT=1`（5 个失败子测试：context 写前失败仍保留 `PendingCompaction`、ExecControl 失败仍保留 pending、state 半写仍保留 pending、同代 plan 替换前 token 1→2、同代取消前 token 1→2；2 个子测试 `preAppendGenerationSwitchRealExecResult` 与 `execResultSuccessStartsSummaryOnce` 旧实现已通过，记为覆盖/回归补证而非 RED）。`wp07-red-interleavings.log` `EXIT=1`（11 个失败子测试，均命中断言：settled error 类型/原 IO 保留、cleanup plan 替换/取消、claimed 阻塞、异步通用失败、cleanup 换代、runner 取消前仍调用 provider 1 次等；`postCommitCancelBeforeGoroutineStarts` 旧实现未失败，记为覆盖补证）。RED 日志无编译错误或超时。
  - GREEN：最终定向命令 `go test -count=1 -timeout=180s ./internal/backend/forwarder -run '^(TestR17ReviewCompaction|TestR17PreCompact|TestR17CompactionSummary|TestCompaction)'` → `$EVID/logs/wp07-final-directed.log` `EXIT=0`（12.431s，`ok`）；同命令 `-v` 复跑 `$EVID/logs/wp07-final-directed-verbose.log` `EXIT=0`（30 顶层 PASS、48 子测试 PASS、0 FAIL、0 SKIP）。新增 3 个顶层门禁详细计数 `$EVID/logs/wp07-final-new-verbose.log` `EXIT=0`（3 顶层 PASS、14 子测试 PASS、共 17 PASS、0 FAIL、0 SKIP；其中真实 5 秒 timeout 子测试耗时 5.15s，ACK 子测试未等待超时直接完成）。全包回归 `go test -count=1 -timeout=300s ./internal/backend/forwarder`：`$EVID/logs/wp07-final-forwarder-package.log` `EXIT=0`（157.182s，`ok`）；此前首轮全包 `wp07-green-forwarder-package.log` `EXIT=1` 仅因既有 `TestOverflowRecoveryCancelDoesNotStartResume` 期望同代取消后清掉 pending，已按 D-06 同代取消仅清本代原 plan 修复（`wp07-regression-overflow-cancel.log` `EXIT=0`），随后 `wp07-green-forwarder-package-r2.log` 与最终 `wp07-final-forwarder-package.log` 均 `EXIT=0`。
  - 静态检查：`go vet ./internal/backend/forwarder` → `$EVID/logs/wp07-final-go-vet.log` `EXIT=0`；`gofmt -l` 显式修改 Go 文件列表无输出且 `git diff --check` 对代码文件 → `$EVID/logs/wp07-final-gofmt-diffcheck-code.log` `EXIT=0`；更新本文档后全变更列表 `git diff --check`（含 `docs/process.md`）→ `$EVID/logs/wp07-final-diffcheck-all.log` `EXIT=0`。
- **真实入口层级、fresh store 与新旧代副作用**：测试经真实 `BidiAppend` 两轮（首轮普通 turn、第二轮 `/summarize keep decisions`）由生产 `beginPendingCompaction` 打开真实 `execute_hook_pre_compact` pending exec，再经真实 `dispatchInboundIntent` 的 `ExecClientMessage`/`ExecClientControlMessage`（ExecResult/ExecControl Throw）进入 `handleExecResult`/`handleExecControl` → `handlePreCompactTerminalAtSource` → commit/收口链；换代用真实 `broker.OpenStream`，Blob ACK 走真实 `kv_result` actor 命令，5 秒超时走真实定时器，provider 为零调用/调用计数来自本地 provider 替身，所有存储读写位于临时 HOME/USERPROFILE/history。fresh store 用 `harness.reopenStore().LoadConversation` 从磁盘读回：成功时 `compaction_request` 1 条含同一 `summary_model_call_id`、`compacted_summary` 1、`compaction_failed` 0；context 写前失败无 `compaction_request`；state 半写后 context 保留恰 1 条含 `summary_model_call_id` 的诊断请求、stale state 未变、fresh store 仍读取 1 条且无 `compacted_summary`。副作用：成功摘要 provider 调用恰 +1、主 provider 不再调用、重复回执不重启；存储失败摘要 provider 调用 0、token/model call 不改、pending 清空、ProviderActive=false、ACK 与超时路径最终各唯一 failed end；同代 plan 替换先发生保留新 planB 且不置 claimed/不清/不 fail；cleanup 前换代返回 superseded、旧失败不触碰新代；post-commit 取消保留已提交 request 与 token 递增但未启动 goroutine；runner 取消前未调用 provider；claimed 后 begin/reconcile/drive 均返回内部 settled error 且不新增 exec/phase/pass/provider/end，新 generation 归零 claimed。
- **门禁分类统计（不混计）**：原 17 项合同门禁中本 WP 落地 `TestR17ReviewCompactionRequestFailureTerminates`、`TestR17ReviewCompactionSupersededFailureDoesNotFailNewTurn`、`TestR17ReviewCompactionSuccessStartsOnce` 3 个顶层（14 个子测试，共 17 个 PASS 节点）；累计已落地 17/17（WP-01 1 + WP-02 3 + WP-03 2 + WP-04 2 + WP-05 3 + WP-06 3 + WP-07 3）。WP-01～WP-06 已由主控验收，WP-07 本轮定点及全包 PASS 仍待主控验收与独立复核，不宣称 WP-08 或整体交付通过。计划定向中的既有回归单独统计，不计入原 17 项门禁。
- **备份与回退**：`$EVID/baseline/wp07/files/` 保存修改前 `actor.go`、`broker.go`、`checkpoint_blobs.go`、`checkpoint_memory.go`、`compaction.go`、`compaction_generation_test.go`、`service.go`、`stream_source.go`、`types.go`、`docs/process.md` 10 个副本及 `MANIFEST.sha256`（10/10 `shasum -a 256 -c` 校验一致）；`$EVID/baseline/wp07/absent.txt` 记录 `r17_review_compaction_failure_test.go` 修改前不存在；WP-01～WP-06 备份未覆盖。最终实际变更文件为 `compaction.go`、`types.go`、`broker.go`、`actor.go`、`service.go`、`stream_source.go`、新增 `r17_review_compaction_failure_test.go` 与 `docs/process.md`（其余备份文件未改）；回退只按对应逐文件基线撤销本 WP 增量（新增测试文件归零），不撤销已验收 WP-01～WP-06 基础、不还原整个已有脏文件；证据日志保留在 `$EVID/logs/`，退出码追加在 `$EVID/status.txt`。
- **未覆盖与边界**：D-06 的提交只是单次存储提交调用与 onCommit 激活，不把 context.json/state.json 包装成跨文件事务或断电原子性；不承诺未经重试的崩溃恢复或跨断线全局 exactly-once；`compaction_request` 与流内存镜像在 state 半写时保留半写证据且不自动修复。同代取消/plan 替换/换代及 post-commit 取消只验证单次线性化窗口，不承诺物理零竞态窗口。本 WP 仅做离线本机 forwarder 包级普通测试（定向、新增 verbose 与全包回归），未启动 WP-08，未在 WP-07 阶段重跑稳定性/`-race` 矩阵/根模块/前端/候选构建；未验证真实桌面、Windows、远端与真实存储故障注入。交付状态仍为 `verified-partial`，停在 WP-07 验收点，等待主控验收并安排独立复核。

#### R17 复审整改复核补验第 2 项：exec_result 迟到恢复固定首次选择身份（WP-08 补验，2026-12-16）

- **范围与边界**：仅执行复核补验第 2 项（actor.go `exec_result` 目标选择失败/无可用流及 actor 中断后的迟到恢复）。未触碰补验第 1 项实现文件、第 ③/④ 项、WP-08 最终四项统一矩阵、候选构建或任务收口；未改公开协议/schema/WAL、未新增依赖，未联网、未使用真实账号/客户端/真实环境，未 commit/push/安装。整体交付仍为 `verified-partial`，停在复核点等待主控复核。
- **实现与代码锚点**：
  - `actor.go` 新增 `streamIntentTarget`（`stream`、`source`、`recoverySnapshot`、`recoveryCaptured`、`recoveryErr`）及 `streamForIntentTarget`；原 `streamForIntent` 保留为同语义包装供其他入口使用。`streamForIntentTarget` 在既有 `stream.mu` 临界区内对 `exec_result` 调用 `captureSubagentRecoverySelectionSnapshotLocked`：固定首次选择可观测的流对象、绑定 source 代次与 `stream.ConversationID`，外部 intent `ConversationID` 非空且不一致时固定为 `subagent result conversation mismatch`；终态流仍返回不可用目标但保留已捕获快照，缺失/`Detached` 流保持原错误分支且不捕获替代流；非 `exec_result` 与 run/metadata 路径不变。
  - `subagent_recovery.go` 新增 `captureSubagentRecoverySelectionSnapshotLocked`、`subagentRecoveryIntentSnapshot` 与 `recoverLateSubagentResultFromSelection`：首次选择已捕获时只用该快照（捕获错误原样返回），无可用流时沿用 intent 的 request/conversation 匹配合同调用既有 `recoverLateSubagentResultWithSnapshot`，恢复全程不再次 `broker.Get`、不采用同 request 替代会话、不放宽 `FindDispatch`。`FindDispatch`、幂等父历史提交、fresh-store 行为与 `refreshSubagentRecoveryCheckpoint` 终态/换代拒绝逻辑均未改；旧 `recoverLateSubagentResult` 仅保留兼容入口并复用 intent 快照辅助。
  - `actor.go` 两处生产调用点（`(err != nil || stream == nil) && exec_result` 与 `errProviderLoopInterrupted && streamCommandExecResult`）改调 `recoverLateSubagentResultFromSelection(intent, target)`；select 分支、`commandKindForIntent` 错误分支、非 `exec_result` 无流分支、恢复未接管后的 `err`/`stream == nil` 结算分支均保持原逻辑。选择失败分支在恢复前通知测试阶段 `commandStageExecResultSelectionFailedBeforeRecovery`，actor 中断分支在恢复前通知 `commandStageExecResultInterruptedBeforeRecovery`（`interleave_test_hooks.go`，生产恒为 nil）。
  - 新增 `internal/backend/forwarder/r17_review_exec_recovery_lookup_test.go`：`TestR17RecoveryLookupTerminalStreamReplacementIsNotAdopted`（终态旧父流 → 首次选择钩子删除旧流并打开另一会话替代流及同 exec/message 陷阱记录）、`TestR17RecoveryLookupMissingStreamUsesRequestContract`（旧流已移除无注册流 → 钩子后出现另一会话替代流，旧合法回执须按 request 合同恢复）、`TestR17RecoveryLookupActorInterruptedReplacementIsNotAdopted`（阻塞 cancel 命令后排队真实 `exec_result`，actor 取消中断后钩子换另一会话替代流）、`TestR17RecoveryLookupSettlesOnce`（无流/终态流恢复、终态流外部会话不匹配、未匹配回执忽略四子例）、`TestR17RecoveryLookupActorInterruptedSettlesOnce`。全部经真实 `BidiAppend` protobuf `ExecClientMessage`、`broker.OpenStream/Cancel/RemoveIfIdle`、actor 取消命令闸门与生产 dispatch 路径；fresh store `reopenStore().LoadConversation` 断言旧父会话恰恢复 3 条唯一批次、替代会话 0 条、替代流快照 `reflect.DeepEqual` 不变、陷阱 run 未进入 committed/terminal_prepared/awaiting/acknowledged 且无结果信封、provider 调用 0。
  - 既有测试兼容调整：`r17_review_subagent_recovery_test.go` 的 `r17RunLegacyRecoveryDetachAfterLookup` 原经 dispatch 触发旧 `recoverLateSubagentResult` broker 查询后 detach 钩子；生产 dispatch 不再执行第二次查询后，改为直接调用兼容入口 `recoverLateSubagentResult(intent)` 保留该 WP-05 兼容入口回归断言，未向生产 dispatch 恢复旧查询。
- **RED / GREEN 证据**：
  - RED：`$EVID/logs/wp08-fix2-red-primary.log` 退出 1（修前真实 dispatch 业务断言失败，无编译失败/超时）：终态替换与 actor 中断两例均显示旧回执被写入替代会话、陷阱 run 变 `parent_committed` 并写结果信封、替代流镜像被改、旧父会话 0 条且状态仍 `dispatched`；缺流用例首轮因测试夹具对已移除旧流重复 `RemoveIfIdle` 报错，修正夹具后单独重跑 `$EVID/logs/wp08-fix2-red-missing.log` 退出 1，修前返回 `invalid_argument: request is not active`、旧父会话 0 条、run 仍 `dispatched`（合法回执丢失）。
  - GREEN：定向 `$EVID/logs/wp08-fix2-green-primary.log` 退出 0（0.856s）；settle/错误分支 `$EVID/logs/wp08-fix2-green-settle-errors.log` 退出 0（0.667s）；actor 中断 settle `$EVID/logs/wp08-fix2-green-interrupted-settle.log` 退出 0（0.589s）。不重复结算断言：无流/终态恢复与未匹配回执均 dispatch nil 且 settle 恰 1 次 nil；终态外部会话返回 conversation mismatch 且 dispatch/settle 同一错误、不写恢复条目；actor 中断先由投递路径 settle 恰 1 次 `errProviderLoopInterrupted`，合法恢复 dispatch 返回 nil。settle 用例为改动后不变量回归，不单独声明为修前失败用例。
  - 回归与静态检查：相关既有集合重跑 `$EVID/logs/wp08-fix2-affected-existing-rerun.log` 退出 0（39.362s）；定向 `-race`（含第 1 项 `TestR17Recovery*`、subagent recovery、retired subagent、`BidiAppend`/`BidiRunRedelivery`、persisted/idempotent 等）`$EVID/logs/wp08-fix2-targeted-race.log` 退出 0（28.620s）；前轮唯一失败两子测试已通过兼容入口调整恢复且其日志 `wp08-fix2-affected-existing.log` 保留为调整前事实。`go test -count=1 -timeout=300s ./internal/backend/forwarder` 全包非 race `$EVID/logs/wp08-fix2-forwarder-full.log` 退出 0（168.497s）；`go vet ./internal/backend/forwarder` `wp08-fix2-go-vet.log` 退出 0；`gofmt -l` `wp08-fix2-gofmt.log` 无输出；`git diff --check` `wp08-fix2-diff-check.log` 退出 0。以上为定向/按风险回归，不替代四项完成后统一最终矩阵。
- **备份与回退**：`$EVID/baseline/wp08-fix2/files/` 保存修改前 `actor.go`、`subagent_recovery.go`、`interleave_test_hooks.go`、`docs/process.md` 及追加备份的 `r17_review_subagent_recovery_test.go` 5 个副本与 `MANIFEST.sha256`（`wp08-fix2-backup-verify-r2.log` 5/5 `OK`）；`$EVID/baseline/wp08-fix2/absent.txt` 记录 `r17_review_exec_recovery_lookup_test.go` 修改前不存在；未覆盖此前 WP-01～WP-07 与第 1 项备份。回退按逐文件基线撤销本项增量（新增测试归零），不撤销既有已验收增量或整份脏文件；日志保留 `$EVID/logs/`，退出码追加 `$EVID/status.txt`。
- **未覆盖与边界**：仅验证离线本机临时 HOME/USERPROFILE/history、本地替身与可控交错，不证明真实 Cursor/桌面端/Windows/真实 provider 或存储故障注入；未执行第 ③/④ 项、四项后最终矩阵与候选构建/安装/收口；其他错误/settle 分支未改由代码差异与上述定向回归核对，未增加真实网络探针。整体交付仍为 `verified-partial`。

#### R17 复审整改复核补验第 3 项：后台 shell spawn 成功来源取证（WP-08 补验，2026-12-16）

- **结论（停止，不改代码）**：仅执行第 3 项取证，未改生产/测试代码，未写 RED/GREEN，未构建候选。无法从本地代码、协议契约与已有测试闭合“`BackgroundShellSpawnResult` success 在无当前 pending 且无已有 `BackgroundShells` 记录时合法可达”和“本地已有唯一可信 spawn 身份证据”两项承重事实，按主控授权停止并提交取证。未触碰第 ④ 项/AwaitShell、四项统一矩阵、任务收口、提交/推送；离线证据在 `$EVID/logs/wp08-fix3-evidence.log`。
- **主控裁定（2026-12-16）**：第 3 项在现有本地服务契约内不构成已证实回归，保持严格身份行为，不改代码。协议存在字段但没有本地生产派发/可信 pending 链；WP-00 仅证明旧代码曾信任回执自报字段；真实客户端时序列为桌面验收未知（未验证，不得写成已验证），如未来出现受信证据另设设计，不拦本地候选其余门禁。
- **协议与发送侧证据**：
  - `proto/agent_v1.proto:2083-2124,2151-2193` 中 `ExecClientMessage.background_shell_spawn_result=16` 与 `ExecServerMessage.background_shell_spawn_args=16` 成对；仓库内客户端调查契约 `.agents/skills/coding-guidance/SKILL.md:159-196` 明确结果面一一对应 `background_shell_spawn_args -> background_shell_spawn_result`、`shell_stream_args -> shell_stream`，客户端上行消息由业务逻辑主动构造，无通用自动 ack。该说明引用的 `cursor-always-local/dist/main.js` 未被本仓库跟踪，真实客户端按授权不可接触。
  - 非测试/非生成 Go 生产代码穷举无 `BackgroundShellSpawnArgs` 或 `ExecServerMessage_BackgroundShellSpawn*` 构造；全仓库非生成测试也无 `BackgroundShellSpawn` 构造或引用。`internal/backend/agent/bridge/exec/bridge.go:83-117,642-686` 的 `OpenExec` 工具表只有 `Shell`→`openShell`（发送 `ShellStreamArgs`）与 `ForceBackgroundShell`（发送 `ForceBackgroundShellArgs`），不存在 `background_shell_spawn` pending/exec kind。
  - `ApplyExecClientMessage` 的 `"shell"` pending 仅接受 `ShellStream`（`bridge.go:254-258`），没有 spawn result 分支；若带现有 shell pending 收到 spawn result 会报 `shell stream payload is required`，其余 pending kind 也不会把它作为合法 spawn 完成。故当前本地不存在能产生“发送 `BackgroundShellSpawnArgs` → 等待其 result”的合法调用链。
- **原登记、pending 移除与可信身份**：
  - 正常合法后台化走 `ShellStream_Backgrounded`：`await_shell_tool.go:657-731` 在 found pending 路径先用真实 pending 创建 `BackgroundShells[shellID]` 并写入 canonical 身份，随后 `markExecCompletedAtSource` 移除 pending 并写入 `RecentCompletedExecs/Identities`；在 pending 仍存在时收到 `observeBackgroundShellSpawnResultLocked` success 也由真实 pending 登记（`:568-574`）。既有生命周期门禁 `r17_review_shell_identity_test.go:739` 走的就是 `ShellStream_Backgrounded`，并验证 pending 移除后迟到数值 Stdout/Exit 仍完成。
  - pending 移除点只有终态完成/恢复（`markExecCompletedAtSource`、`removePendingExecLocked`）和控制/流关闭回收。非后台化终态（Exit/Rejected/PermissionDenied/Throw/超时恢复）移除 pending 后不产生合法后台记录，也没有保留完整 canonical pending：`RecentCompletedExecIdentities` 只有 ExecID/ToolCallID/Generation/CompletedAt（`types.go:311-316`），无 ArgsJSON/ModelCallID；`retiredPendingRecord` 只有 Generation/ID/Number（`retired_pending_ledger.go:18-25`）。
  - 无当前 pending 且 `BackgroundShells[shellID]==nil` 时，`classifyBackgroundShellReceiptLocked` 只能给 unknown/completed/retired/ambiguous，无可提供 canonical pending 的本地可信身份证据。当前 `observeMissingBackgroundShellSpawnResultLocked`（`await_shell_tool.go:516-525`）在记录不存在时返回 `handled=false` 且无副作用；若按回执 `exec_id/message_id/shell_id` 创建或登记别名，即 D-03 §6.3 与本次授权禁止的“按回执自报字段重建/输入拼接 PendingExec”，并会放宽错误身份门禁。
- **WP-00 基线对比**：`git show HEAD:internal/backend/forwarder/await_shell_tool.go` 的 WP-00 快照 `:487-548` 中，`observeMissingBackgroundShellExecClientMessage` 用 `message.GetId()/GetExecId()` 伪造 `PendingExec{ExecKind:"shell"}` 后调用旧 `observeBackgroundShellSpawnResultLocked`，其 success 分支无条件创建/回写 `BackgroundShells` 并登记两个索引。该行为正是 WP-04/D-03 要移除的“未知回执自建身份”，不能仅凭旧代码接收未知输入就证明该序列合法可达。
- **已有测试锚点与离线证据**：既有 WP-04 定向测试重跑 `$EVID/logs/wp08-fix3-existing-wp04-tests.log` `rc=0`（0.747s）；但其中无 `BackgroundShellSpawnResult` 正向/负向样本。完整只读取证（协议、生产构造点、bridge 分发、WP-00 对比、当前 missing 分支、pending/可信身份结构、既有测试与 D-03/WP-04 锚点）见 `$EVID/logs/wp08-fix3-evidence.log` `rc=0`。
- **未闭合未知**：① 真实 Cursor 客户端是否会在未收到 `background_shell_spawn_args` 或前台 pending 已移除后，合法地主动/迟到发送 `BackgroundShellSpawnResult` success；按授权不接触真实客户端，本地无可核实样本。② 若该序列确实合法，代理侧应以哪份既有本地状态作为唯一可信 spawn 身份——当前无完整 canonical pending，从回执重建被 D-03 禁止，新增 ledger/schema/长期记录不在授权内。③ 是否存在本次穷举未覆盖的其他本地旧调用链；本次已覆盖生产构造点、bridge 分支、测试与仓库文档，未发现其他锚点。
- **方案（待主控决定，不自行扩边界）**：A. 保持当前严格行为——只在已有 `BackgroundShells` 记录上按 D-03 匹配，记录不存在时不创建/不改写，符合 D-03“只修改后台已存在记录的匹配与使用”。B. 若后续取得真实客户端合法调用证据，先补齐真实发送 `BackgroundShellSpawnArgs` 的服务端 pending 链路与对应 bridge 支持，使其成为有可信真实 pending 的 spawn；这是新范围，需另立设计与验收。C. 若后续 trace 证明存在无 pending 的合法迟到结果，需另行设计可信身份来源及生命周期，现有状态不足；不得从回执字段或仅凭 `RecentCompletedExecIdentities` 重建，且不得新增长期记录。当前不采用 B/C，不进行候选/第 4 项。
- **备份与边界**：仅有 `docs/process.md` 记录变更，修改前备份于 `$EVID/baseline/wp08-fix3/files/docs/process.md`，`MANIFEST.sha256` 校验 `wp08-fix3-backup-verify.log` `OK`，`absent.txt` 为空；未覆盖此前任何备份。所有命令在隔离环境离线执行，退出码追加 `$EVID/status.txt`；整体交付仍为 `verified-partial`。

#### R17 复审整改复核补验第 4 项：旧 AwaitShell 锁外读终端文件后按初始来源锁内复核（WP-08 补验，2026-12-16）

- **范围与边界**：仅执行第 4 项（旧 AwaitShell 锁外读终端文件后的来源复核）。未触碰第 1/2/3 项实现与裁定、WP-08 最终四项统一矩阵、候选构建/安装、任务收口或提交/推送；未改公开协议/schema/WAL、未新增依赖，未联网、未使用真实账号/客户端/真实环境。所有命令在隔离环境离线执行（临时 HOME/USERPROFILE/history/终端目录与本地 provider 替身）；整体交付仍为 `verified-partial`。
- **实现与代码锚点**：
  - `internal/backend/forwarder/await_shell_tool.go`：`handleAwaitShellToolInvocationAtSource` 改调 `awaitShellSnapshotAtSource(stream, source, args) (awaitShellResult, error)`，沿用 handler 入口固定的同一 stream/source，不重新查 broker 或捕获新代；非处理后错误直接向上返回，不按普通结果继续。`awaitShellSnapshotAtSource` 对 nil/未绑定来源返回 `errStreamSourceSuperseded`；空 shell_id 路径也用 `failIfSourceSuperseded` 复核；调用刷新后再次加 `stream.mu`，在同一锁内按初始来源复核 `sourceRejectsLocked || commandSupersededLocked` 后才读取状态、推进 `AwaitStdoutOffset/AwaitStderrOffset` 并写 `stream.UpdatedAt`。
  - `refreshBackgroundShellFromTerminalFileAtSource`：先在同一流锁内按初始来源复核并快照 `TerminalsFolder`，释放流锁后再执行 `readTerminalShellFileSnapshot`（文件 IO 全程不持流锁）；读完后（含文件不存在/空 `ok=false` 分支）重新加流锁并首先复核同一初始来源，失效立即返回 `errStreamSourceSuperseded`，不创建缓存、不写 `ExitCode`/输出偏移/更新时间。复核通过后才在同一个 `stream.mu` 临界区内执行既有 `ensureBackgroundShellStateLocked` 及 Command/CWD/PID/CreatedAt/StdoutBuffer/Status/ExitCode/CompletedAt/LastActivityAt/`stream.UpdatedAt` 写入；未改动后台 shell 生命周期、身份分类或其他 shell 恢复逻辑，非全面重构。
  - `internal/backend/forwarder/interleave_test_hooks.go`：新增测试阶段常量 `commandStageAwaitShellTerminalFileRead`，在 `await_shell_tool.go` 锁外读取终端文件之后、重新加锁复核之前调用 `notifyCommandStage`（生产 hook 恒为 nil，仅一次原子读取）。
  - 新增 `internal/backend/forwarder/r17_review_await_shell_source_test.go`：经真实 `BidiAppend` → actor → 本地 provider `ModelEventKindToolLikeCompleted` → `handleToolInvocationAtSource` → `AwaitShell` 接线，并用阶段 gate 确定暂停在终端文件读取之后。换代用例在真实 `broker.OpenStream` 换代后，于暂停边界按新代状态布置新轮缓存/索引/固定 `UpdatedAt`（actor 串行下真实新轮激活的 map 重置排在旧 AwaitShell 命令之后，无法与该锁外窗口并发；该布置与既有 replacement 装饰测试同边界）：覆盖“新轮无该 shell”“新轮已有同 shell 且带新输出缓冲/偏移”“新轮已有同 shell 且空缓冲”三子例；放行后断言 `r17SnapshotShellIdentity`（BackgroundShells/索引/PendingExecs/RecentCompleted*/UpdatedAt/generation/Detached）、backlog 完整文本与 fresh store `reopenStore().LoadConversation` 历史全部不变，且旧终端输出 marker 未进入历史或 backlog。另一直接 handler 用例断言旧 source 返回 `errStreamSourceSuperseded` 且新代状态零变更。同代三正对照经真实工具接线与两轮 provider 落盘验证：终端文件读取刷新（Command/CWD/PID/输出/ExitCode/CompletedAt/偏移/历史）、运行中超时（TimedOut=true/StillRunning/偏移推进/不写终态）、既有终态（保留 completed/ExitCode 0/不超时/偏移与历史）。
  - **同名 shell 对象替换核对**：同代内生产代码对 `stream.BackgroundShells[shellID]` 的所有写入均为 `state == nil` 时才新建（`await_shell_tool.go:618-622,747-751,1049-1053`），无 delete、无覆盖非 nil 同名对象；索引只经 canonical 身份登记。跨代/新轮仅 `service.go:1320-1322` 在新持久化 run 激活时整体重置三张 shell 表（新建 map），`broker.go:121-135,191-193` 与 `service.go:1273-1280` 只做 nil map 初始化；新轮同 shell_id 使用新对象属于既有新轮隔离语义，旧来源已由初始 source 锁内复核拒绝，无法触碰新轮对象。未发现同代同名对象替换的反例或未定义业务规则，未扩合同、未改生命周期代码。
- **RED / GREEN 与验证证据**：
  - 备份校验：`wp08-fix4-backup-verify.log` rc=0（`$EVID/baseline/wp08-fix4/MANIFEST.sha256` 3/3 文件校验；`absent.txt` 记录新测试文件当时不存在）。
  - RED：修改生产代码前执行新测试，`$EVID/logs/wp08-fix4-red-await-shell.log` 退出 1（业务断言失败，无编译错误/超时）：三子例分别显示旧 handler 在新代 `BackgroundShells[42]` 不存在时创建缓存；已有新缓冲状态被写入旧 `Status=completed`/`ExitCode`/旧终态时间并推进偏移、`UpdatedAt`；空缓冲状态被注入旧终端输出 marker、旧 `ExitCode` 与偏移；直接 handler 同样改写新代状态。同代三正对照修前即 PASS。
  - GREEN：修复后 `$EVID/logs/wp08-fix4-green-await-shell.log` 退出 0（1.869s；3 个顶层用例/6 个子测试共 9 个 PASS 节点：3 个换代子例、直接 handler、3 个同代对照）；相关既有回归（既有 AwaitShell 证据/实例测试、WP-04 `TestR17ReviewBackgroundShellReceiptIdentity`、`TestR17InterleaveShellObservationAfterPendingSelectedDoesNotMutateNewGeneration`）`$EVID/logs/wp08-fix4-await-shell-related.log` 退出 0（2.001s）。
  - 定向 race：`$EVID/logs/wp08-fix4-targeted-race.log` `go test -race ./internal/backend/forwarder -run 'TestR17ReviewAwaitShell|TestHandleAwaitShell|TestBuildAwaitShellProtoResult|TestAppendAwaitShell|TestR17ReviewBackgroundShellReceiptIdentity|TestR17InterleaveShellObservationAfterPendingSelectedDoesNotMutateNewGeneration' -count=1` 退出 0（3.791s，无 race）。`gofmt -l` 对 3 个变更/新增 Go 文件无输出，`$EVID/logs/wp08-fix4-gofmt.log` 退出 0；`git diff --check` 结果见 `$EVID/logs/wp08-fix4-diff-check.log`。
- **备份与回退**：`$EVID/baseline/wp08-fix4/files/` 保存本项修改前 `docs/process.md`、`await_shell_tool.go`、`interleave_test_hooks.go` 3 个基线副本及 `MANIFEST.sha256`；`$EVID/baseline/wp08-fix4/absent.txt` 记录 `r17_review_await_shell_source_test.go` 修改前不存在；未覆盖此前 WP-01～WP-07 或第 1/2/3 项及此前已验收复核备份。回退只按该逐文件基线撤销本项增量（新增测试归零、仅保留基线与当前工作区差分），不撤销既有已验收增量或整份脏文件；证据日志保留 `$EVID/logs/`，退出码追加 `$EVID/status.txt`。
- **未覆盖与边界**：仅验证离线本机临时目录、本地 provider 替身与确定性 gate；不证明真实 Cursor 客户端/桌面端/Windows/真实 provider 或存储故障注入；未执行 WP-08 最终四项统一矩阵、候选构建、安装或任务收口。旧来源到达新代后的事务级零影响限于 `AwaitShell` 单个 handler 的缓存/offset/状态/历史/事件写点；未宣称其他 shell 路径或整体整改已完成。整体交付仍为 `verified-partial`。

#### R17 复审整改复核补验第 2 项剩余旁路：actor 绑定 exec_result handler 首次信任快照恢复（WP-08 补验，2026-12-16）

- **范围与边界**：仅执行 WP-08 独立复审第 2 项剩余旁路：真实 actor 已通过 `beginActorCommand`、即将或正在进入 `handleExecResult` 时，原流终态后移除或同 request 被替换。未重启 WP-08 最终矩阵、未构建候选、未关闭三项任务、未提交/推送或安装。GAP-04 的 `internal/backend/forwarder/runsse_send_failure_test.go` 属另一项已停止写入的工作，全程保留原样（9672 bytes，SHA-256 `4cd1b1bbd392193df05f8913b11fb0cf6ea1257df4f9664d0dbddd2f76984003`），不修改、不移动、不删除、不归入 R17 整改成果，未为其修复范围外问题；未改公开协议/schema/WAL、未新增依赖，未联网、未使用真实账号/客户端/真实环境，全部验证在隔离临时 HOME/USERPROFILE/history 与本地替身下离线执行。整体交付仍为 `verified-partial`；第 3 项真实客户端时序仍为桌面验收未知。
- **实现与代码锚点**：
  - `types.go:728-733`：`InboundIntent` 新增未导出字段 `execRecoverySnapshot/execRecoveryCaptured/execRecoveryErr`，仅在进程内随生产 actor 命令传递，不改变任何外部契约。
  - `actor.go:218-222`：`dispatchInboundIntentWithSettle` 在投递正常 actor 命令前，把首次 `streamForIntentTarget` 已捕获的 exec_result 恢复快照及捕获错误写入 intent；选择失败和 actor 中断的既有 `recoverLateSubagentResultFromSelection` 路径保持不变。
  - `subagent_recovery.go:253-269`：新增 `recoverBoundLateSubagentResult`，仅对 `SubagentResult/ForceBackgroundSubagentResult` 使用首次选择快照（或兼容无快照绑定调用的 intent 身份）执行既有 `recoverLateSubagentResultWithSnapshot`；不重查 broker、不采用替代流、不放宽 `FindDispatch`、不改变 durable 提交/首终态胜出/幂等语义。既有 `refreshSubagentRecoveryCheckpoint` 已复核对象来源、会话与终态，因此在旧流移除、同对象换代或终态时只跳过镜像刷新，不触碰替代流/新代内存。
  - `service.go:1718-1732` 保留无生产绑定字段的直接/旧测试调用兼容路径（仍按原 `broker.Get` 与 at-source 恢复）；`:1743-1768` 新增生产绑定 `handleBoundExecResult`：入口只使用 `intent.expectedStream`、固定 `source`、`streamGenerationMatchesIntent` 与 `failIfSourceSuperseded`，不按 request 查 broker；来源失效时，可恢复 Task 沿首次可信快照精确恢复，非 Task 与未匹配回执返回 `errStreamSourceSuperseded`（actor 对 exec_result 按既有 `supersededCommandResult` 折叠为 nil stale）。共享处理体返回 `errStreamSourceSuperseded` 且消息为可恢复 Task 时，在同一次命令结算内沿同一快照再尝试恢复一次，覆盖 `failIfSourceSuperseded`、source-checked durable 写入、publish/checkpoint/reconcile 等中后段失效出口，避免末端再次丢失合法 Task 回执；若在线路径已先完成 `parent_committed`，恢复的幂等合同不产生重复批次。`handleExecResultAtSource:1770` 将原 terminal、`receiptRetired`、missing 三处 at-source 恢复收敛为参数化回调，其余非 Task 分支（歧义、身份冲突、缺失错误等）逻辑与返回错误不变。
  - 新增 `internal/backend/forwarder/r17_review_exec_recovery_handler_test.go`：`TestR17RecoveryHandlerBoundActorAfterBeginCommand` 用真实 `BidiAppend` protobuf `ExecClientMessage` 与 `actorCommandTestHook` 停在 `beginActorCommand` 之后，覆盖旧流终态移除+新对象替代、旧流终态后同对象同 request 换代复用两个确定性交错；`TestR17RecoveryHandlerBoundActorLateSourceExitStillRecoversTask` 在 `commandStageExecPendingSelected` 与 `commandStageExecObservation` 暂停 handler 后移除/替换，覆盖中后段失效出口；`TestR17RecoveryHandlerBoundActorSettlesOnce` 用 `dispatchInboundIntentWithSettle` 统计同一交错下 settle 恰一次；`TestR17RecoveryHandlerBoundCurrentTaskReceiptStillCommitsOnline` 用真实 BidiAppend + provider Task 事件建立 pending/durable run，再以真实 BidiAppend seq=2 投递合法当前回执作在线 handoff 正对照；`TestR17RecoveryHandlerBoundNonTaskKeepsStaleAndErrorSemantics` 覆盖非 Task 来源失效静默 stale（旧流与新替代流状态/历史零变更）及有效流未知 exec 仍返回既有 `pending exec not found` 错误。测试夹具全部临时目录与本地 provider 替身。
- **RED / GREEN 与验证证据**：
  - 备份校验：`$EVID/baseline/wp08-fix5/files/` 保存修改前 `types.go`、`actor.go`、`service.go`、`subagent_recovery.go`、`docs/process.md` 5 个副本及 `MANIFEST.sha256`，`absent.txt` 记录 `r17_review_exec_recovery_handler_test.go` 修改前不存在；校验日志 `$EVID/logs/wp08-fix5-backup-verify.log`，未覆盖既有备份。
  - RED：首次编译 `$EVID/logs/wp08-fix5-red-handler-compile.log` 退出 1，仅因新增测试把 `json.RawMessage` 直接传给 `strings.TrimSpace` 的夹具类型错误，修正后重跑。业务 RED `$EVID/logs/wp08-fix5-red-handler.log` 与 `$EVID/logs/wp08-fix5-red-handler-final.log` 退出 1（无编译错误/超时，业务断言失败）：`terminal_removed_replaced_new_object`、`terminal_replaced_same_object_new_generation`、`after_pending_selected`、`after_observation`、`settles_once` 均在真实入口交错后显示旧父会话 fresh 条目 0、run 状态仍 `dispatched`（合法 Task 回执被丢弃），确认修复前原实现按 request 查 broker 后因换代身份不符返回 nil。上述 final 日志同时记录正对照用例原先把 `tool_result` JSON 载荷误当纯文本断言；修正夹具断言后，修复前 `$EVID/logs/wp08-fix5-red-positive-check.log` 退出 0 确认当前合法在线 Task 回执正对照修前即 PASS，非 Task 两子例在 `red-handler-final` 中修前即 PASS（覆盖/回归补证，不声称为 RED）。
  - GREEN：修复后 `$EVID/logs/wp08-fix5-green-handler.log` 退出 0（handler 新增 5 个顶层/8 个子场景全部 PASS）；`$EVID/logs/wp08-fix5-green-targeted.log` 退出 0（3.596s，定向回归含 `TestR17RecoveryLookup*`、`TestR17ReviewRetiredSubagentResultPersists`、`TestR17ReviewRetiredSubagentIdentityAndIdempotency`、`TestR17ReviewSubagentRecoveryRefreshRespectsSource`、`TestR17InterleaveExecResult*`、`TestR17NewTurnIgnoresOldPendingExecResult`、`TestR17DequeuedOldNonRunCommandsReturnSilently`、tombstone、shell delta 与 canonical shell 等）；`$EVID/logs/wp08-fix5-race-targeted.log` 退出 0（5.665s，同集合 `-race` 无竞态）；`$EVID/logs/wp08-fix5-stability-handler-count5.log` 退出 0（3.163s，新 handler 测试 `-count=5` 稳定）。静态与边界校验见 `$EVID/logs/wp08-fix5-static-and-boundary.log`（`gofmt -l` 无输出、定向 `git diff --check` 通过、GAP-04 复核 SHA-256/大小不变）。以上均为离线定向/按风险验证，不替代最终矩阵或真实桌面验收。
- **真实入口、fresh store 与副作用核对**：交错均由真实 `BidiAppend` → actor 执行路径（新对象替代与同对象换代均为真实 `broker.Cancel/RemoveIfIdle/OpenStream`）触发。fresh store 经 `harness.reopenStore().LoadConversation` 与新建 `NewSubagentRunStore(harness.historyDir)` 读回：旧父会话恰 1 份恢复批次（`tool_result`、`subagent_handoff_recovery`、`execution_evidence` 各 1 条，幂等键/身份/结果信封与 category 匹配），run 为 `parent_committed`；替代会话 fresh 条目 0，同 exec/message 的替代会话陷阱 run 未提交、无结果信封；替代流快照（含 sentinel pending/checkpoint/backlog/actor 字段）前后 `reflect.DeepEqual` 不变，新对象与同对象换代两例均不刷新替代引擎/新代会话；provider 调用 0、未重派 Task。`settle_once` 通过 `dispatchInboundIntentWithSettle` 回调计数断言恰 1 次 nil；合法当前 Task 对照经真实 BidiAppend seq=2 断言 fresh 旧会话仅 1 份在线 `subagent_handoff` 批次（无 recovery handoff）、run `parent_committed`、结果信封/幂等键一致、pending 移除、checkpoint 镜像匹配 fresh store、provider 调用不增加；非 Task 来源失效后 BidiAppend 返回 nil stale，旧流与新替代流快照/双方历史均零变更，有效流未知 exec 仍返回既有 missing 错误且零写入。限制：settle 次数由 dispatch settle 回调观测，真实 BidiAppend 路径由单次 CAS 语义与该业务测试共同验证；未覆盖真实客户端/Windows/真实存储故障。
- **备份与回退**：按 `$EVID/baseline/wp08-fix5/files/` 逐文件基线与 `MANIFEST.sha256` 可撤销本项对 `types.go`、`actor.go`、`service.go`、`subagent_recovery.go`、`docs/process.md` 的增量，新增测试文件 `r17_review_exec_recovery_handler_test.go` 可归零；不回滚此前已验收整改/复核增量，不还原整份已有脏文件；不触碰或纳入 GAP-04 文件。所有新日志保留在 `$EVID/logs/wp08-fix5-*`，退出码追加 `$EVID/status.txt`；既有 `wp08-final-matrix-*` 日志与停止状态保持不变，本次停在交付点等待独立复核。

#### WP-08 最终本机验收、独立复核四项裁定与 DOC-01 文档纠正（2026-12-16）

- **范围与最终状态**：仅完成 WP-08 最终回归矩阵、macOS arm64 本地候选核验与 DOC-01 文档收口；未改业务源码/测试或 `.cursor` 外部计划，未复制、运行或安装候选，未执行 `git add`/`git commit`/`git push`，未触真实客户端/网络/账号。整体交付仍为 `verified-partial`；仅在本轮七项整改的本机验收范围内将 `task/todo.md` 的 `r17-generation-commit`、`r17-receipt-identity`、`r17-followup-local` 恢复 `completed`（依据 [整改计划 §11.5](r17-review-remediation-plan.md)），Windows/真实桌面/远端保持 `pending`。此前 R17 各节 PASS/收口记录均保留为**整改前证据**，不冒充新方案通过；WP-01～WP-07 实现与定向证据见上方各节，以下集中列最终验收与四项独立复核裁定。
- **独立复核四项裁定及修正**：
  - **第 1 项（修正，已通过）**：旧 recoverable 票据恢复目标与磁盘校验期间绑定边界。`actor.go`/`broker.go`/`service.go`/`types.go` 固定目标对象/source 与 binding revision，由 actor 只读校验落盘 turn 后复用流；失效旧票据、校验期间新轮注册/替换/流出现均拒绝且不重置当前活动流，当前无注册流时仅在只读校验通过后条件创建；新增 `r17_review_recovery_test.go` 6 个顶层用例。RED：`wp08-fix1-red-primary.log` 退出 1（`TestR17RecoveryInvalidOldTicketDoesNotResetActiveTurn`：`invalid old recoverable ticket mutated replacement state`）；`wp08-fix1-red-interleave-newturn.log` 退出 1（`TestR17RecoveryNewTurnDuringDiskCheckIsNotRebound`：`recovery bound/reset a new turn selected while disk validation was in flight`）；`wp08-fix1-red-absent-appeared.log` 退出 1（`TestR17RecoveryStreamAppearingDuringAbsentDiskCheckIsNotRebound`：`recovery rebound/reset a stream that appeared while disk validation was in flight`）。修前覆盖对照 `wp08-fix1-replacement-baseline.log`、`wp08-fix1-absent-valid-baseline.log` 退出 0（合法恢复/替换覆盖，不冒充 RED）。GREEN：`wp08-fix1-green-recovery-3.log` 退出 0（5 用例）与 `wp08-fix1-terminal-valid.log` 退出 0（`TestR17RecoveryTerminalStreamStillRecovers`）；`wp08-fix1-affected-existing.log`、`wp08-fix1-race-targeted.log`、`wp08-fix1-full-forwarder.log`（153.947s）、`wp08-fix1-race-full-forwarder.log`（457.503s）、`wp08-fix1-diffcheck-gofmt.log` 均退出 0。首轮 `wp08-fix1-green-recovery.log` 退出 1 为 `TempDir RemoveAll cleanup ... directory not empty`（`testing.go:1464`），修正测试收尾后复跑通过。备份位于 `$EVID/baseline/wp08-fix1/`（修改前副本、`MANIFEST.sha256` 与新增测试 `absent.txt`），未覆盖旧备份。
  - **第 2 项（修正，已通过）**：`exec_result` 迟到恢复固定首次选择身份。`actor.go`/`subagent_recovery.go` 固定首次选择流对象/来源/request 合同，恢复不再次 `broker.Get`、不采用同 request 替代会话；新增 `r17_review_exec_recovery_lookup_test.go` 5 个顶层用例，既有兼容入口回归调整见上方第 2 项补验小节。RED：`wp08-fix2-red-primary.log` 退出 1（`replacement conversation mutated by old receipt recovery`、`replacement trap run adopted old receipt: status=parent_committed`、`fresh old conversation entries = 0, want exactly recovery batch of 3`）；`wp08-fix2-red-missing.log` 退出 1（合法回执返回 `invalid_argument: request is not active`、旧父会话 0 条、run 仍 `dispatched`）。GREEN：`wp08-fix2-green-primary.log`、`wp08-fix2-green-settle-errors.log`、`wp08-fix2-green-interrupted-settle.log` 退出 0；`wp08-fix2-affected-existing-rerun.log` 退出 0（39.362s）、`wp08-fix2-targeted-race.log` 退出 0（28.620s）、`wp08-fix2-forwarder-full.log` 退出 0（168.497s）、`wp08-fix2-go-vet.log`/`wp08-fix2-gofmt.log`/`wp08-fix2-diff-check.log` 退出 0。独立复核发现 actor 已绑定 handler 仍按 request 查 broker 的剩余旁路，由“第 2 项剩余旁路（fix5）”修正并复核关闭：新增 5 个顶层 handler 用例；`wp08-fix5-red-handler-final.log` 退出 1（`fresh old conversation entries = 0, want exactly recovery batch of 3`、`fresh run status = dispatched, want parent_committed`），`wp08-fix5-red-positive-check.log` 退出 0（合法在线回执正对照修前即通过，不冒充 RED）；`wp08-fix5-green-handler.log`、`wp08-fix5-green-targeted.log`、`wp08-fix5-race-targeted.log`、`wp08-fix5-stability-handler-count5.log`、`wp08-fix5-static-and-boundary.log` 均退出 0。实现锚点、真实入口/fresh store 与备份详见上方 fix2/fix5 两节。
  - **第 3 项（不改代码，取证裁定）**：后台 shell spawn 成功来源取证。现有本地服务契约不存在 `BackgroundShellSpawnArgs` 生产派发与可信 pending 链，WP-00 仅证明旧代码曾信任回执自报字段；主控裁定保持严格身份行为，不按回执字段自建/重建身份。`wp08-fix3-evidence.log` 与 `wp08-fix3-existing-wp04-tests.log` 退出 0，无生产/测试代码改动。真实 Cursor 客户端是否会在无 pending 时主动/迟发 `BackgroundShellSpawnResult` success 仍为**桌面验收未知（未验证）**，不得写成已验证；若未来取得受信证据另立设计，不拦本地候选其余门禁。
  - **第 4 项（修正，已通过）**：旧 AwaitShell 锁外读终端文件后按初始来源锁内复核。`await_shell_tool.go`/`interleave_test_hooks.go` 重新持 `stream.mu` 后先按初始 source 复核，失效返回 `errStreamSourceSuperseded` 且不写缓存/偏移/状态/历史；新增 3 个顶层/6 个子测试。RED：`wp08-fix4-red-await-shell.log` 退出 1（`stale AwaitShell after generation switch created BackgroundShells[42]`、新代缓冲/空缓冲被写入旧终态与输出、直接 handler 同样改写新代状态）。GREEN：`wp08-fix4-green-await-shell.log` 退出 0（9 个 PASS 节点）；`wp08-fix4-await-shell-related.log`、`wp08-fix4-targeted-race.log`、`wp08-fix4-gofmt.log`、`wp08-fix4-diff-check.log` 退出 0。实现、同代同名对象核对与备份见上方第 4 项补验小节。
  - **第 2 项剩余旁路（fix5，修正，已通过）**：actor 绑定 `exec_result` handler 首次信任快照恢复；`types.go`/`actor.go`/`subagent_recovery.go`/`service.go` 将首次选择快照随生产 actor 命令传递，来源失效时沿同一快照精确恢复合法 Task 回执，不重查 broker、不触碰替代流或新代内存；新增 `r17_review_exec_recovery_handler_test.go` 5 个顶层/8 个子场景。RED 与 GREEN 命令/退出码见上条及上方 fix5 小节；`wp08-fix5-green-handler.log` 退出 0、定向/`-race`/`-count=5` 稳定性均退出 0。`wp08-fix5-red-handler-compile.log` 首次编译退出 1 仅因夹具把 `json.RawMessage` 传给 `strings.TrimSpace`，修正后重跑业务 RED（无编译错误/超时）；`wp08-fix5-red-positive-check.log` 与 rev 后非 Task 两子例为修前即通过覆盖/回归补证。
- **最终回归矩阵（fix5 后固定源码快照）**：证据前缀 `$EVID/logs/wp08-final-matrix-r2-*`，汇总 `wp08-final-matrix-r2-final-summary.log` `final_status=ALL_PASS`（2026-12-16 23:16:07–23:38:24 -0800）。每条命令统一 `source $EVID/env.sh` 离线执行（隔离 `HOME/USERPROFILE`、原 Go 缓存、`GOFLAGS=-mod=readonly`、`GOPROXY=off`、`GOSUMDB=off`；HEAD `e29bccc07db5ef98666f11bc387e493cb0434449`、main、暂存 0；go1.26.1 darwin/arm64、Node v25.6.1、Yarn 1.22.22）。源码清单 850 行、SHA-256 `def054ce98be76ad1e4c0ee1dbc88df3e2eb2f26b3c996e68d60be6c5bc89037`，起止 `source_cmp_exit=0`、每步 `manifest_py_exit=0`/`source_cmp_exit=0`/`git_status_cmp_exit=0`、最终 `git status` 前后一致。步骤与真实退出码：
  - 原 17 直接门禁：`go test -v -count=1 -timeout=10m ./internal/backend/forwarder -run '^(TestR17ReviewRemovedProviderCannotPublishToReplacement|TestR17ReviewRemovedSourceRejectsMutations|TestR17ReviewOldCleanupCannotRemoveReplacement|TestR17ReviewCrossRequestCancelKeepsCapturedSource|TestR17ReviewCrossRequestCancelControls|TestR17ReviewBackgroundShellReceiptIdentity|TestR17ReviewBackgroundShellLifecycleStillCompletes|TestR17ReviewRetiredSubagentResultPersists|TestR17ReviewRetiredSubagentIdentityAndIdempotency|TestR17ReviewSubagentRecoveryRefreshRespectsSource|TestR17ReviewSwitchModeCommitBeforeCompletion|TestR17ReviewSwitchModeWriteFailureRetry|TestR17ReviewSwitchModeConflictAndSupersede|TestR17ReviewCompactionRequestFailureTerminates|TestR17ReviewCompactionSupersededFailureDoesNotFailNewTurn|TestR17ReviewCompactionSuccessStartsOnce|TestR17InterleaveProviderTaskBeforeRegistrationDoesNotPersistSubagentRun)$'` 退出 0（16s）；解析汇总 `python3 -I /tmp/r17-review-fix.hrz56Z/matrix-r2-parse.py gates17 '/tmp/r17-review-fix.hrz56Z/logs/wp08-final-matrix-r2-gates17-verbose.log' '/tmp/r17-review-fix.hrz56Z/logs/wp08-final-matrix-r2-gates-mapping.log' 'wp08-final-matrix-r2'` 退出 0：`wp08-final-matrix-r2-gates17-summary.log` 记 17/17 顶层 PASS once、101 个子测试 PASS、skip/fail/missing/unexpected 均 0（含原 WP-01～WP-07 与原 Task gate 逐项命中）。
  - 补充 24 项：`go test -v -count=1 -timeout=10m ./internal/backend/forwarder -run '^(TestR17ReviewAwaitShellHandlerStaleSourceReturnsSupersededWithoutMutation|TestR17ReviewAwaitShellSameGenerationControls|TestR17ReviewAwaitShellStaleGenerationAfterTerminalFileReadHasNoImpact|TestR17ReviewBackgroundShellCompletionIdentityLifecycle|TestR17ReviewBackgroundShellForceBackgroundPreservesCanonicalIdentity|TestR17ReviewBackgroundShellForegroundStillCompletes|TestR17ReviewOldCleanupCannotAffectReplacementViaRunSSE|TestR17ReviewRemovedSourcePublishAtSourceDoesNotEmitEnd|TestR17RecoveryAbsentStreamStillRecovers|TestR17RecoveryInvalidOldTicketDoesNotResetActiveTurn|TestR17RecoveryLookupActorInterruptedReplacementIsNotAdopted|TestR17RecoveryLookupActorInterruptedSettlesOnce|TestR17RecoveryLookupMissingStreamUsesRequestContract|TestR17RecoveryLookupSettlesOnce|TestR17RecoveryLookupTerminalStreamReplacementIsNotAdopted|TestR17RecoveryNewTurnDuringDiskCheckIsNotRebound|TestR17RecoveryReplacementDuringDiskCheckIsNotRebound|TestR17RecoveryStreamAppearingDuringAbsentDiskCheckIsNotRebound|TestR17RecoveryTerminalStreamStillRecovers|TestR17RecoveryHandlerBoundActorAfterBeginCommand|TestR17RecoveryHandlerBoundActorLateSourceExitStillRecoversTask|TestR17RecoveryHandlerBoundActorSettlesOnce|TestR17RecoveryHandlerBoundCurrentTaskReceiptStillCommitsOnline|TestR17RecoveryHandlerBoundNonTaskKeepsStaleAndErrorSemantics)$'` 退出 0（5s）；解析汇总 `python3 -I /tmp/r17-review-fix.hrz56Z/matrix-r2-parse.py extras24 '/tmp/r17-review-fix.hrz56Z/logs/wp08-final-matrix-r2-extras24-verbose.log' '/tmp/r17-review-fix.hrz56Z/logs/wp08-final-matrix-r2-gates-mapping.log' 'wp08-final-matrix-r2'` 退出 0：`wp08-final-matrix-r2-extras24-summary.log` 记 24/24 顶层 PASS（8 个 `R17REVIEW_EXTRA` + 11 个 `RECOVERY_EXTRA` + 5 个最新 `HANDLER_GROUP`）、18 个子测试 PASS、`latest_handler_group_pass=5/5`、skip/fail/missing/unexpected 均 0；与 17 项分列，不混计。
  - 稳定性：`go test -count=10 -cpu=1,4 -timeout=10m ./internal/backend/forwarder -run '^TestR17Review'` 退出 0（320s）；`… -run '^TestR17RecoveryHandler'` 退出 0（13s）。
  - 竞态：`go test -race -count=5 -timeout=15m ./internal/backend/forwarder -run 'TestR17|TestBidiAppend'` 退出 0（187s，包含最新 handler 组）；`go test -race -count=1 -p 1 -timeout=15m ./internal/backend/forwarder` 退出 0（492s，无 `DATA RACE`）。
  - 根模块与静态：`go test -count=1 -p 1 -timeout=20m ./...` 退出 0（271s）；`go vet -p 1 ./...` 退出 0（3s）；`go test -race -count=1 -p 1 -timeout=15m ./internal/backend/agent/...` 退出 0（28s）；`git diff --check` 与 `git diff --cached --check` 均退出 0。各步骤原始命令见 `wp08-final-matrix-r2-final-summary.log`、`…-steps.tsv` 与 `…-commands.log`。
  - 复用与新增边界：`wp08-final-matrix-r2-source-reuse-check.log` 记旧证据文件哈希 6/6 匹配且 PASS 标记成立；既有模块/前端/依赖文件 235 项 `changed=0 missing=0`、构建配置 36 项 `changed=0 missing=0`；但初次矩阵后外部并行新增未跟踪测试 `cursor-tab-server/main_privacy_test.go`（SHA-256 `d1d9ae473bd479c5b9523f3ff2ca9bbb9299513ce92969962a54099d26077733`），保留原样、不计 R17，且旧 `cursor-tab-server` PASS 证据仅覆盖既有 235 项文件、不覆盖该新增测试。GAP-04 文件 `internal/backend/forwarder/runsse_send_failure_test.go` 保留原样（9672 bytes、SHA-256 `4cd1b1bbd392193df05f8913b11fb0cf6ea1257df4f9664d0dbddd2f76984003`），纳入源码快照与 forwarder 全包自然测试，但不是 R17 成果、不计 R17 功绩。
- **macOS arm64 本地候选（已获主控验收）**：证据前缀 `$EVID/logs/wp08-candidate-r2-*`，`wp08-candidate-r2-summary.log` 记 `final_status=ALL_PASS`。版本探针 `go run ./scripts/release version -config ./build/config.yml` 输出 `2.4.0`（退出 0）；按 `build/darwin/Taskfile.yml` 与计划 §11.4 执行 `env GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 CGO_CFLAGS='-mmacosx-version-min=10.15' CGO_LDFLAGS='-mmacosx-version-min=10.15' MACOSX_DEPLOYMENT_TARGET=10.15 go build -tags production -trimpath -buildvcs=false -ldflags="-w -s -X cursor/internal/buildinfo.Version=2.4.0" -o "$EVID/candidate/cursor-byok" .` 退出 0（8s）。产物路径 `/tmp/r17-review-fix.hrz56Z/candidate/cursor-byok`（构建前不存在且目录为空），65916450 bytes，SHA-256 `2c84e1f9ab3606abb529382f6f7dbaddf8c8409978d7a2a47f2f435487eed465`；`file` 为 `Mach-O 64-bit executable arm64`，`lipo -info` 为 thin arm64，`go version -m` 为 `go1.26.1`（`-tags=production`、`-trimpath=true`、`CGO_ENABLED=1`、`GOARCH=arm64`、`GOOS=darwin`）。`codesign --verify --strict` 退出 0；`codesign -dv --verbose=4` 显示 `Format=Mach-O thin (arm64)`、`flags=0x20002(adhoc,linker-signed)`、`Signature=adhoc`、`TeamIdentifier=not set`、`Info.plist=not bound`、`CDHash=7cf971dfc07ca29cee782fe1cf46e5e082a448dd`，即 ad-hoc/linker-signed 伪签名而非开发者证书签名，未自行增强签名。**未运行二进制、未执行 `--version`、未复制到其他位置、未安装/打包/发布**。嵌入前端 `main.go` 的 `//go:embed all:frontend/dist` 对应 9 个既有文件与旧 manifest 逐项匹配、构建前后 dist 清单 cmp 0，`build/appicon.png` 等 4 个图标与旧 manifest 匹配，旧模块/前端证据哈希 6/6 匹配。候选源码 before/after 与矩阵最终清单一致（850 行、`def054ce…`，三份清单 cmp 0）、构建前后 `git status` 一致且暂存 0、GAP-04 未变；旧候选 `/tmp/r17-review2-final.d0SaZZOm/cursor-byok` 与 `bin/review2-macos-arm64/cursor-byok` 前后 SHA-256 均为 `275023f1b122a48e77ac934b290d33b438eeb91d5b996e2c99f9088c2eb030bc`，before/after cmp 退出 0，未被覆盖。
- **DOC-01 文档纠正与备份**：修改前三份文档备份于 `$EVID/baseline/wp08-doc01/files/`（`task/todo.md`、`docs/process.md`、`docs/lessons.md`）并写 `MANIFEST.sha256`；`wp08-doc01-backup-verify.log` 3/3 `OK`，未覆盖旧备份。纠正 `clearPendingProviderCompletionAtGeneration` 误报：该函数在 `actor.go` 的 `stream.mu` 临界区内调用 `generationRejectsLocked` 做同锁 guard，`clearPendingProviderCompletion` 包装同样经过校验；此前“提前清理会污染新轮”是分析遗漏，不是本轮又修复一次。纠正旧“排除两份文档”指纹说明：当时清单实际包含 `docs/process.md` 与 `task/todo.md`，测试时 before/after 相同，故旧 `48bb6938…` PASS 与 `source-cmp EXIT=0` 仍有效，不抹掉真实通过。`docs/lessons.md` 仅新增两条可复用模式（同步点先于触发安装；运行通过不等于覆盖所有承诺，发布入口必须携带来源对象而非仅 `request_id`）。本次文档收口只改三份文档，未改业务源码/测试或 `.cursor` 外部计划。
- **未覆盖与边界**：以上仅为离线本机 macOS arm64、隔离临时目录与本地替身验证；未验证真实 Windows 真机、真实桌面/客户端链路与获授权远端，未触真实 provider/网络/账号或存储故障注入，未证明跨文件断电原子性、真实客户端第 3 项时序（桌面验收未知）及其他前文未覆盖边界。候选为 ad-hoc 签名且未运行/安装/发布，不能替代平台验收或整体交付；`r17-windows-validation`、`r17-desktop-validation`、`r17-remote-validation` 仍 `pending`，整体交付仍为 `verified-partial`。三项恢复 `completed` 仅指本轮七项整改的本机验收完成。

### 全项目审查缺陷修复验证（R01–R10）

工作区基于 `194a446`；修复现随 v2.4.0 提交（见下方「v2.4.0 提交与 macOS 构建」）。以下结果均来自临时用户目录、公开入口的本地模拟或浏览器中的内存接口。独立评审覆盖 R01–R04；发现的取消后重复落盘、代次结算、原生截断用量和续写状态复用问题已修正并复测。

| 工单与改动位置 | 修前可观察失败 | 修后证据与边界 |
| --- | --- | --- |
| R01 `internal/appdata` | 用旧 `migrate.go` 执行公开入口回归，未知文件消失，冲突、链接和并发目标反例失败 | `go test -count=3 ./internal/appdata` 退出 0；迁移、同内容收尾、冲突保留、失败重试、链接和未知数据保留均有字节断言。Windows 仅做交叉编译检查；最终校验与删除之间仍无法原子排除外部进程改写。 |
| R02 `internal/backend/forwarder` 首包序号 | 相同首包重启序号；取消已入队命令的 HTTP 等待后立即重送，原实现再次派发并写入 | `go test -race -count=5 -timeout=5m -run 'BidiRunRedelivery\|AppendSequence\|SequenceDuplicate\|BidiAppendCancel\|Rewind' ./internal/backend/forwarder` 退出 0；覆盖重复、`1→2→原1→3`、取消、单一恢复执行权和精确落盘轮次。本账本不跨进程；同代次、同身份、整包相同按重传处理，未在已安装客户端验证明确重新生成场景。 |
| R03 `internal/gateway`、模型适配器 | 长度截断被报为 `completed`，包装的原生 `incomplete` 被报为 `failed` 或丢失已解析用量 | Gateway 全包及 `go test -count=1 -run 'OpenAI\|Anthropic' ./internal/backend/agent/model` 退出 0；本地模拟上游经真实适配器和转发包装层，只发送一次 `response.incomplete`，保留部分正文与已知用量。取消、普通失败、完整工具和 Chat Completions 兼容。 |
| R04 `internal/backend/forwarder` 续写及投影 | 普通/原生回放带旧操作提示；同一调用标识的重新编译或复用流用例失败 | `go test -race -count=2 -run 'Continuation\|PromptReplay\|PromptContext\|Prefix' ./internal/backend/forwarder` 退出 0；真实编译器验证每个续写请求恰一条尾部指令，后续普通请求恢复工具，稳定消息前缀不变。未测真实供应商缓存命中率。 |
| R05 `frontend/src/state/appState.js` | 保存期间输入 `light` 被回读的 `dark` 覆盖 | `test-config-save-race.mjs`、`test-config-projection.mjs` 退出 0；四分区、跨分区、失败、重复点按、生成模型标识均有断言。浏览器实际编辑设置并保存，回读后保留新输入和未保存状态。 |
| R06 `internal/requestlog` | 200,001 条正序追加时漏掉最后一条及唯一筛选项 | 全包和竞态检测通过；首页包含最后记录，筛选项包含对应供应商和模型，上限仍为 200,000，跨块、跨日、坏行及并发追加测试通过。同机该样本中位数：列表 693.7→658.0 ms，筛选项 581.5→620.1 ms，分配变化约 0.07 MB/次。超过单行大小限制的行跳过，原实现会报查询错误。 |
| R07 `frontend/src/state/appState.js`、`frontend/src/views/Home.vue` | 先发后到的报表覆盖后发结果，且未标记过期 | `test-home-metrics-race.mjs`、`test-request-list.mjs` 退出 0；浏览器依次点击 24 小时和 30 天，迟到的 24 小时返回后仍显示 30 天，无错误提示。 |
| R08 `frontend/src/i18n` | 英语 6 条、日语和俄语各 287 条空值 | `npm run build`、目录校验和响应式用例退出 0；四语各 809 键，空值及占位符不匹配为 0，8 个内存错误样本均被拒绝。浏览器实际切换四语，保存文案和已有草稿保持正确；未做母语复核。 |
| R09 `internal/bridge/request_list_test.go` | 合成默认索引记录进入本应为空的测试 | `go test -count=3 -run TestListRequest ./internal/bridge` 退出 0；默认索引有数据和无数据两种条件下，注入的空索引均保持空列表和有效分页。 |
| R10 `frontend/scripts/test-ui-density.mjs` | 旧断言期待默认高度 650 | 完整脚本退出 0；默认 `980×700`、最小 `980×640`，错误高度和只提供最小尺寸均被拒绝，原窄窗口布局断言保留。 |

- 统一入口：`yarn test` 按名字运行 9 个脚本；注入失败的临时脚本返回非零且列出脚本名，后续成功不会掩盖失败。Linux 构建在发布资产上传前运行该入口和扫描目录一致性检查；发布依赖、权限、触发条件不变，未触发远端构建。
- 本地矩阵：根模块 `go test -count=1 ./...`、`go vet ./...`、三个独立模块、前端构建和 `git diff --check` 通过。后续最终工作区按 `-race -p 1` 逐包串行复跑 `internal/appdata`、`internal/bridge`、`internal/gateway`、`internal/requestlog`、`internal/backend/forwarder`，五个包均退出 0、无 `DATA RACE`；此前并行复测桥接测试因磁盘空间不足（链接器 `errno=28`）未启动，串行复测已消除该环境阻塞。`go vet ./...`、三个独立模块与 `git diff --check` 亦通过（磁盘余量约 1.4–1.5 GiB）。最终候选仍待已安装桌面应用、其他目标平台及远端工作流验收；没有读写真用户数据、安装应用或发布。

- 交付补验：在最终工作区隔离 `HOME`、`USERPROFILE`，用 `go test -count=1 -run 'Legacy|ListRequestsWithoutIndex|GatewayResponses|BidiRunRedelivery|Continuation' ./internal/appdata ./internal/bridge ./internal/gateway ./internal/backend/forwarder` 复测，四个包均退出 0。此结果不替代整组竞态检测和目标平台验收。

- 最终验收矩阵（2026-12-14 独立复跑，与实现者环境分离）：基线仍为 `194a446`，工作区 32 个已跟踪文件修改 + 12 个新增文件未提交，Go 1.26.1 darwin/arm64、Node 25.6.1、Yarn 1.22.22。Go 命令在 `mktemp -d` 隔离 `HOME`/`USERPROFILE` 下执行并沿用原 `GOPATH`/`GOCACHE`/`GOMODCACHE`，前端命令使用真实 HOME。逐项结果：`go test -count=1 -p 1 ./...` 退出 0（38 个包 `ok`、无 `FAIL`）；`go vet ./...` 退出 0；`go test -race -count=1 -timeout=15m -p 1` 逐包串行：`internal/appdata` 1.938s、`internal/bridge` 1.625s、`internal/gateway` 9.948s、`internal/requestlog` 41.622s、`internal/backend/forwarder` 438.041s，五个包均退出 0、`DATA RACE` 计数 0，全程未出现 `errno=28`/`ENOSPC`；三个独立模块 `cursor-tab-server`（1 包）、`tools/cursor-cli-model-pool`（10 包/72 用例）、`tools/log-analyzer`（12 包/86 用例）退出 0，无 skip；前端 `yarn test` 退出 0 且 9 个 `test-*.mjs` 单独运行亦各自退出 0，`npm run build` 退出 0（146 modules，dist 12 MB，仅有 chunk 体积等非致命告警）；`git diff --check` 无输出。复跑全程未修改仓库文件、未提交、未安装依赖、未触发远端构建，`git status --short` 前后一致（44 条）。磁盘全程约 0.5–1.4 GiB：一次 `go vet` 误在隔离 HOME 内解析缓存路径触发重复下载（已停止并回收），修正后按原缓存路径重跑通过，属环境操作失误而非代码问题。剩余未验收项与上一条相同：已安装桌面应用、Windows/Linux 与远端工作流、日俄母语复核。

### Subagent 运行稳定性构建、安装与真实入口验证（2026-12-09）

- 构建：采用既有底层 `go build` 方式生成 `bin/local-build-20261209/cursor-byok`（2.1.0，arm64，65,369,874 bytes，SHA256 `d78c8a9cb31055136b6e35ebf1bc78f3df63d30d66284324fc072862a8a87a46`），未重新安装前端依赖。构建证据索引：`docs/features/subagent-runtime-stability/plan.md` §7。该 20:37 安装已于 21:23 被语言切换安装替换；新构建基于当前工作树，包含 B3 与 reasoning 诊断，验证状态不变。
- 安装：用户确认“现在更新并重启”。完整备份 `/Applications/cursor-byok.app` 到 `/Applications/cursor-byok.app.bak-20261209-203714`，停止旧 PID 83616，替换二进制并 ad-hoc 重签（`codesign --verify --deep --strict` 通过），新 PID 79154 已启动并监听 `127.0.0.1:18080`/`18090`。签名后二进制 SHA256 `be87fb7b4229048b4c9676a7c74568a17f06cac4cb1723e67e34d7ce3c2d23bc`（与构建产物不同仅因重签改写签名）。配置文件与会话历史未改动，未提交。
- 真实入口验证（2026-12-09 20:40）：Cursor Agent CLI → BYOK `127.0.0.1:18090`，模型 `deepseek-flash-kq [BYOK] XHigh`；隔离工作区仅含合成 `answer.txt`，父代理发起 Task/Subagent（`generalPurpose`，model `7f0ef29ceb6128b9`），子代理返回 `SUBAGENT_OK_42`，Task result `success`、`isBackground=false`；整体 result `success`、`is_error=false`，5.288s；输出中 `reasoning_text`、`invalid_request_error`、`400`、`429`、`backend_unavailable`、`timed_out` 计数均为 0。该次证明“DeepSeek Responses + thinking + Task 工具调用后继续生成”真实链路成功一次；未触发 429/fallback，未覆盖长会话、结果重复/丢失与 60s/502。整体状态 `verified-partial`。
- 历史 reasoning 长度诊断：`provider_fallback_attempt` 新增 5 个安全字段（计数/字节长度，不含正文），统计口径与 B-lite 一致；定向/全包测试与 `go vet` 通过。证据索引：`docs/features/subagent-runtime-stability/plan.md` §7、`evidence/issue1.md`。诊断不回溯既有 9 次失败；19:07 生成的原安装构建不含该字段，2026-12-09 21:23 语言切换安装的构建已包含，可进行真实观测。
- 近真实 router 验证（2026-12-09）：mock primary 429 → `providerFallback` → 官方 DeepSeek Responses（真实出口）完成 turn1 工具调用与 turn2 工具历史（reasoning_text + function_call/output）续轮，证实路由/序列化接线。证据唯一位置 `docs/features/subagent-runtime-stability/evidence/issue1.md` 末节；不代表 Cursor 客户端真实 429 链、真实 BYOK 运行实例或生产流量通过。

### 真实 DeepSeek 长会话与自动压缩观测（2026-12-09）

- 用户授权只读本机 Cursor 会话数据库与 BYOK 日志；仅使用元数据、事件计数、token/字节数与耗时，未读取或输出提示词、工具参数/结果正文、业务代码或用户正文；未修改真实会话/配置，未重启、未 commit。
- 观测到两个真实 `generalPurpose` 子会话 `daca4cc7-...`、`fb7f6d9c-...`（Cursor `isSubagent=1`，模型 `7f0ef29ceb6128b9`，`deepseek-flash-kq`，`/v1/responses`），各发生 2 次自动压缩（`trigger=auto`、`current_turn_compaction`、270k 窗口/27k reserve、约 243k–247k 触发）。4 次摘要调用均为真实 DeepSeek Responses，输入 9,541–14,220 / 输出 1,370–1,818 tokens，7.1–8.7 s，`completed`、0 error；压缩后 `prompt_tokens_total` 从约 243k 降至 23,036/26,546 与 23,581/23,672，会话继续。
- 两会话合计 602 次真实 DeepSeek 调用、0 error（4 次摘要 completed，598 次 tool_calls）；p95 约 12.7/13.1 s，最大 46.2 s（无错误）。工具结果：daca 303/303 配对，fb 326 调用/325 结果（采样时 1 个在途 Shell），无重复 ID。
- 降级：窗口内 790 条 `bidi_stage_timing` 全部 >5 s（p50 6.2 s、p99 12.6 s、最大 14.2 s，>30/60 s 为 0）；`actor_command_timing` 最大 10.1 s；`session_store_io` 3.67 MB/4.3 s；06:30 两会话各 1 次 `checkpoint_blob_timeout`（missing 1、ack unmatched）。未见 502/60 s、`backend_unavailable`、`timed_out`、`pending exec not found`；06:09 启动阶段 6 次 525/404 属控制面。
- 结论：真实 DeepSeek 长会话与自动压缩已发生且模型继续，但压缩后的语义目标保真、真实最终任务、恢复/fork、并发、Bidi 延迟与 checkpoint 影响、生产流量与线上 60s/502 根因未验收；整体仍 `verified-partial`。证据唯一位置：`docs/features/subagent-runtime-stability/evidence/long-session.md` §9；跟踪矩阵与任务状态见同计划 §6/§7 与 `task/todo.md`。

### Bidi 延迟与 checkpoint 超时定向诊断（本机 2026-12-09）

- 用户要求由子 pane 执行；WS-A 完成慢日志口径/actor-sequence 等待归因，WS-B 完成 3 次 checkpoint timeout 时间线及隔离回归。日志窗口为 UTC 2026-12-10 06:09–07:30，不与本机日期混用。
- 结论与缺口、固定提取命令、测试命令和输出只保留在 `docs/features/subagent-runtime-stability/evidence/bidi-latency.md`、`evidence/checkpoint-timeout.md`；跟踪状态见功能 plan §6/§7 与 `task/todo.md`。主控检查新增测试断言，并要求纠正跨管线时间差、压缩因果与 ACK 到达/处理口径。
- 当前可解释部分 5–14s 延迟的 actor/sequence 级联及 checkpoint 超时降级边界；不能证明真实客户端快照无缺口、全量结果无丢失或线上 60s/502 根因。产品代码未修改，未重启、未改配置、未新增模型调用、未提交；整体仍 `verified-partial`。

- 2026-12-10 评审后方案已修订，验收拆为减写正确性、真实 HTTP 尾延迟对照和客户端/本地恢复双路径；细则与独立设计模拟见 [Bidi 减负设计](features/subagent-runtime-stability/design.md)。随后用户授权子pane实施，已完成仓内兼容核查、元数据快路径接线与AC-1；主控发现并返工新增错误的隐私泄露风险，修正后通过。候选checkpoint时序7/7与go vet通过。AC-2基线smoke未复现，停止正式对照；AC-3真实Cursor双路径仍缺证据。详细命令/结果唯一位置为 `features/subagent-runtime-stability/evidence/metadata-write-path.md` §10–11、`evidence/bidi-tail-acceptance.md` §5.1。未安装/重启/改配置/提交，切片verified-partial，不能宣称真实卡顿已修。

- 2026-12-10 真实恢复续验：WS-B完成隔离真实Cursor CLI + 候选Host/mock。路径B故障注入后的本地历史恢复通过；路径A到干净Host恢复失败（客户端请求缺预取Blob正文），负对照通过。主控抽核候选源码hash、原始请求布尔观测与timeout/skip事件；详细证据唯一位置 `features/subagent-runtime-stability/evidence/real-cursor-recovery.md`，状态见Plan §6/§7及Todo。未改产品行为、未安装重启、未访问真实模型，临时进程已停止；AC-3仍verified-partial，不代表GUI/fork或卡顿改善通过。

- 2026-12-10 GUI/fork 与缺失 Blob 只读核查：WS-A 核实预取优先、本机校验回退、引用缺失时不启动模型；定向测试通过。WS-B 对照历史运行样本与 GUI 静态构造，未新增 GUI 运行样本。A 未通过是干净 Host 自足性缺口，不证伪 §19.3m 同机回退；未改产品代码或协议。证据见 `features/subagent-runtime-stability/evidence/blob-read-contract.md`、`gui-fork-observation.md`，状态仍 `verified-partial`。

- 2026-12-10 同机GUI fork正反对照在Phase 0阻断，两项均未执行。sandbox-exec未守住Electron外联边界，实际访问真实控制面和扩展市场，本地mock未接线，不能宣称真实模型0次。临时进程已停止；主控核对9334/18390端口释放、原有Cursor/BYOK存活，执行方配置hash复核不变。详细事实只见 `features/subagent-runtime-stability/evidence/same-host-gui-fork.md`；env/auth缺口、整体verified-partial；暂停GUI重试，不擅改系统网络或启用真实账号。后续根因分析确认：外联经系统代理127.0.0.1:7890（被`localhost:*`放行），`CURSOR_API_ENDPOINT`不覆盖工作台端点，认证错误是端点未改写下游；可复用路径为`--test-backend-url`+`disableHttp2`+具体端口fail-closed，但尚未运行验证，VM/防火墙类改动需用户授权（分析证据 `features/subagent-runtime-stability/evidence/gui-isolation-network-root-cause.md`、`gui-endpoint-auth-root-cause.md`）。教训：隔离HOME/user-data不等于网络隔离；curl的sandbox验证不能替代Electron完整进程树的fail-closed网络隔离验证，首次观测外联即停止交互。

- 2026-12-10 模型输入等价回归：用户要求证明减负不降低模型理解质量。WS-A 新增测试，用改前 HEAD 实现作旧路径 oracle，与新快路径分别经真实 `Compile` 生成模型消息，逐条逐序一致（9 条，无归一化），B 仅写 state 且 context/transcript 原字节不变；含反空比较器。主控复跑通过；证据 `features/subagent-runtime-stability/evidence/metadata-write-path.md` §12。未改产品代码、未提交；整体仍 `verified-partial`。

- 2026-12-10 缺口登记：GAP-01～GAP-15 已集中登记于 `task/todo.md`「未完成缺口台账（2026-12-10）」；构建/安装/发布由用户另行处理，GUI fork 验收由用户自行真机测试后反馈。整体仍 `verified-partial`，补齐前不得把对应能力写成 accepted。

- 单会话续办取证（本机 2026-12-10，v2.2.0）：第一次客户端连接取消，随后出现末尾工具无配对结果与 checkpoint 降级；同一会话续办，未见历史丢弃；第二次为上游链路返回 HTTP 200 后提前 EOF，错误详情与附加状态不一致。详见 [现场证据](features/subagent-runtime-stability/evidence/interrupted-resume-stream-decode.md)，已登记 GAP-16/17，与待复现的 60 秒/502 分开；只读核查和文档登记，未改行为。

### 流截断错误提示修正与安全重试分析（2026-12-10；verified-partial）

- 用户要求“先修错误提示，再分析安全重试方案，由子 pane 执行”。WS-A 修复了真实故障（HTTP 200 + 14 字节 + EOF）下 `detail=stream_decode (no HTTP status)` 与 `additionalInfo.http_status=200` 矛盾的终态文案：仅在错误自身无 HTTP 状态、统计已知数字状态且分类为 `stream_decode` 时，改为 `stream_decode (HTTP 200; response stream incomplete)`；`closeStreamWithProviderError` 与 `failStream` 两处终态生成链均使用终态统计；5 个既有/新增文案用例（524/401/无响应/有状态截断/无状态截断）保证不退化且不泄露正文。改动仅 `service.go` 与两个测试文件。主控独立复跑定向组 PASS（0.551s）；WS-A 报告包级 117.168s PASS。运行实例仍是旧二进制，生产未生效；证据唯一位置 `evidence/stream-error-detail-fix.md`。
- WS-B 只读分析结论（`evidence/safe-stream-retry-analysis.md`）：现场是 2xx 响应体在完成标记前结束，14 字节使低层 body 重试、适配器零事件恢复、渠道 fallback 三层同时被“已见原始字节”门禁挡住；可恢复落点是适配器 `runStreamWithZeroEventRecovery` 在零模型事件 + 有字节时再发一次全新请求（新 scanner、同一输入快照、最多一次、不切渠道、不 continuation），但必须新增“实际请求不含 provider 托管工具（如 Responses `image_generation`）”门禁，且 HTTP 200 后上游是否计费不可证明。Design Readiness=`not-ready`，需用户决定是否启用该自动重发及尾延迟上限。主控抽核了 L2 门禁、raw-byte guard、`image_generation` 注入条件与诊断对象每逻辑调用重建事实，判断成立。
- 未改重试/fallback/continuation 行为；未调用真实模型、未构建/安装/重启、未提交；整体仍 `verified-partial`。
- 2026-12-10 选项 A（用户确认）：WS-A 实现“HTTP 2xx + 有原始字节 + 零模型事件”时的一次性新请求恢复，并补恢复触发原因、预恢复字段与 forwarder 投影；WS-B 独立复核发现 extra params 最终请求体、Anthropic server tool、L1 零字节重发、响应侧未知 item、预字段覆盖等绕过面。加固后三条适配器链按最终序列化请求体判定托管工具，L1/L2 共用事实，响应未知 item 保守阻断，预字段 first-writer-wins；WS-B 逐项复核为 fixed，主控复跑相关测试并补测 debug recorder 白名单。可声称范围仅限三条链路 L1/L2 同渠道重发的离线合成门禁（`verified-partial`）；fallback 跨渠道、真实 provider/GUI 与首次请求副作用仍在，登记 GAP-18/19。未构建/安装/发布、未重启、未提交、未调真实模型。

### 界面语言切换启用（2026-12-09；accepted，用户原生确认）

- 用户要求启用设置页「界面语言」；覆盖 UI 重设计 2026-11-19「语言选择器继续禁用」决策，沿用现有四语（zh-CN/en-US/ja-JP/ru-RU）即时切换与本机 localStorage 持久化，不增加功能或后端语义。
- 本地验证：选择器启用；四语切换后可见正文、组件属性与 aria-label 即时更新；刷新保持；`document.lang`、localStorage、`locale:changed` 正确；无 locale 相关控制台错误（浏览器预览存在无 Wails 后端的环境噪声）。`test:config-projection`、`test:i18n-reactivity`、`npm run build` 通过。
- 构建与安装（2026-12-09 21:22–21:23）：前端门禁通过并生成 dist（含新文案与 en 译文，构建 3.19s）；按 subagent plan §7 参数构建 `bin/local-build-20261209-lang/cursor-byok`（arm64 thin，65,369,874 bytes，构建 SHA256 `28a14ccec6ba939c3665c59645c7cf8b0269d46d52372d51eb753754cde601f8`，go1.26.1，`-tags=production`/`-trimpath`，版本 2.1.0）。完整备份到 `/Applications/cursor-byok.app.bak-20261209-212252-lang`（备份二进制 SHA256 `be87fb7b...`）；停止旧 PID 79154，替换并 ad-hoc 重签（`codesign --verify --deep --strict` 通过），新 PID 1365 于 21:23:06 启动，监听 `127.0.0.1:18080`/`18090`；安装后二进制 SHA256 `dc76d691acbac7985535cba29d0ce55249fcd1bba9931650093b6af29c6ae1d4`。config 与 Cursor settings 哈希未变；未读写真实会话、未提交。
- 用户原生验收（2026-12-09）：用户在运行实例设置页实际切换语言，确认语言切换正常；原生交互缺口关闭。自动化原生点击/aria-label/localStorage 证据未补，但浏览器四语验证与用户原生确认共同满足本次开关功能验收。
- 状态：`accepted`——实现、接线、浏览器四语验证、构建安装、运行实例启动与用户原生确认均完成；`~/.cursor-local-assistant-v2/config.yaml` 与 Cursor `settings.json` 哈希与安装前一致；未读写真实会话、未提交。已知内容缺口（不阻塞开关功能）：en/ja/ru 部分既有条目译文为空回退中文，属既有翻译覆盖问题，未做大规模翻译。
- 证据索引：`docs/features/ui-redesign/evidence/language-switch.md`（§7 为属性/aria-label 修复轮，§8 为构建安装记录）。

### v2.4.0 提交与 macOS 构建（2026-12-14）

- 版本来源：`build/config.yml` 的 `info.version` 由 2.3.0 升至 2.4.0；`build/darwin/Info.plist`、`Info.dev.plist`、`build/windows/info.json`、`build/windows/nsis/wails_tools.nsh`、`build/windows/wails.exe.manifest`、`build/linux/nfpm/nfpm.yaml` 同步为 2.4.0，`build/` 下无 2.3.0 残留。本机 `~/go/bin` 下有 wails3 v3.0.0-alpha.74，但未加入 PATH，按 v2.3.0 记录沿用同一手工同步方式改字段，回读 `go run ./scripts/release version -config ./build/config.yml` 输出 2.4.0。
- 随本次提交的内容：R01–R10 全项目审查缺陷修复（旧数据迁移只清理内容核实后的源文件、首包幂等的代次边界、Responses `incomplete` 终态与用量、旧续写指令按 `source` 排除出投影、前端保存与趋势竞态、请求日志尾部倒序分块扫描、多语言空值补齐、统一前端测试入口与 Linux 构建扫描一致性门禁），本次提交共 52 个文件（40 个已跟踪文件修改 + 12 个新增文件，含 7 个 `build/` 版本镜像与两份记录文档）；`release-notes.md` 重写为 v2.4.0。
- 验证：`go test -count=1 -p 1 ./...` 38 包 `ok`、无 `FAIL`；`go vet ./...` 退出 0；五个受影响包 `-race -p 1` 逐包串行复跑全部退出 0、`DATA RACE` 为 0；三个独立模块退出 0；前端 `yarn --cwd frontend test` 9 个脚本全部通过；`git diff --check` 无输出。其中 `go test` 全量与 `-race` 矩阵来自 2026-12-14 独立环境复跑记录；本次 `--build` 另外实际执行了 `go vet ./...`、`yarn --cwd frontend test`、`git diff --check` 与 macOS arm64 完整构建。
- 构建（传 `--build`，目标 macOS）：`task build:darwin:arm64` 成功，前端 146 modules 构建 3.19s，`go build -tags production -trimpath` 以 `buildinfo.Version=2.4.0` 链接，产出 `bin/macos-arm64.dmg`（25 MB，SHA256 `1297b48ca6453f51fc3a0dc7a82badce8b7f9df151c7e8e01fd4293e2d35a9a3`）。挂载回读 `CFBundleShortVersionString`/`CFBundleVersion` 均为 2.4.0，二进制 65,636,336 bytes arm64，`codesign --verify --deep --strict` 通过。构建前后 `frontend/src/i18n/generated/catalog.json` 与三个 locale 文件哈希一致，未产生需提交的扫描差异。未安装、未重启运行实例。
- 本次未推送、未打 tag、未发布：用户只传了 `minor --build macos`，未传 `--push` / `--release`；三平台安装包与 Release 未由远端 CI 生成。
- 已知缺口不因本次提交改变：已安装桌面应用真实链路、Windows/Linux 目标平台、远端发布工作流与日俄母语复核均未验收；首包幂等账本不跨进程；迁移最终校验与删除之间仍无法原子排除外部进程改写。详见 `release-notes.md`「明确限制」。

### v2.3.0 发布（2026-12-10）

- 版本来源：`build/config.yml` 的 `info.version` 由 2.2.0 升至 2.3.0；`build/darwin/Info.plist`、`Info.dev.plist`、`build/windows/info.json`、`wails_tools.nsh`、`wails.exe.manifest`、`build/linux/nfpm/nfpm.yaml` 同步为 2.3.0，`build/` 下无 2.2.0 残留。本机未安装 wails3，按既有生成格式手工同步同一字段。
- 随本次提交的内容：①流截断终态文案修正（`stream_decode (HTTP 200; response stream incomplete)`，`closeStreamWithProviderError`/`failStream` 两处取终态统计）；②零输出安全重发（`runStreamWithZeroEventRecovery` 的“零模型事件 + 可恢复截断 + 2xx + 预算 + 无托管工具”同渠道一次新请求，L1/L2 共用门禁）；③托管工具判定按最终序列化请求体（OpenAI Chat/Responses、Anthropic 三链）与响应未知 item 的 `hosted_item_observed`；④终态流诊断 8 个新键与 first-writer-wins 的 pre 字段；⑤主窗口默认高度 650 → 700；⑥README/README_EN 按当前功能重写、20 张截图刷新、6 篇新证据文档、GAP-01～GAP-19 台账；`release-notes.md` 重写为 v2.3.0。
- 验证：本次未传 `--build`，未编译安装包、未安装、未重启；复跑 `go build ./...`、`go vet`（model/forwarder/app）与 `go test ./internal/backend/agent/model/... ./internal/backend/forwarder/... ./internal/app/...` 均通过，`git diff --check` 与暂存区复核通过。前端本次无改动，未复跑前端门禁。
- 本次推送并打 tag `v2.3.0`（用户显式传 `--release`，隐含 `--push`），三平台安装包与 Release 由 tag 触发的远端 CI 构建。
- 已知缺口不因发布改变：流截断与零输出恢复均仍为 `verified-partial`，运行实例未承载、真实样本未验证；托管工具可能经 fallback 二次执行（GAP-18），未识别 item / Anthropic `custom` 伪装 / Codex managed / 畸形 `image_generation_call` 未覆盖（GAP-19）。详见 `task/todo.md`「未完成缺口台账（2026-12-10）」与 `release-notes.md`「明确限制」。

### v2.2.0 发布（2026-12-10）

- 版本来源：`build/config.yml` 的 `info.version` 由 2.1.0 升至 2.2.0；`build/darwin/Info.plist`、`Info.dev.plist`、`build/windows/info.json`、`wails_tools.nsh`、`wails.exe.manifest`、`build/linux/nfpm/nfpm.yaml` 同步为 2.2.0，`build/` 下无 2.1.0 残留。本机未安装 wails3，按既有生成格式手工同步同一字段。
- 随本次提交的内容：①会话元数据同步快路径（`syncConversationMetadata` 单锁只写 state，异常记录拒绝写入）、transcript 短写检测；②诊断扩展（`session_store_io`、`actor_command_timing`、派发阶段计时、`provider_fallback_attempt` 历史 reasoning 长度字段、MITM `transport_error_kind` 枚举）；③派发与取消顺序（run 前跨 actor 取消、只取消有在途工作的 stream、取消命令先入队再按 ctx 有界等待、测试钩子改为实例原子指针）；④DeepSeek Responses 明文 `reasoning_text` 回放与轮次去重 key；⑤界面语言切换启用与 `test:i18n-reactivity`；⑥长会话接力设计草案（`Design Readiness=not-ready`，不授权实施）、子会话稳定性设计/计划/证据、`docs/lessons.md` 与语言切换证据；`release-notes.md` 重写为 v2.2.0。
- 验证：本次未传 `--build`，未编译、未安装；仅执行 `git diff --check` 与暂存区复核。各切片此前的 `go test` / `go vet` / 前端 `test:config-projection`、`test:i18n-reactivity`、`npm run build` 结果记录在本文档、`task/todo.md` 与对应证据文件中，本次未复跑。
- 本次未推送、未打 tag：未传 `--push` / `--release`。运行实例仍为 2.1.0 构建，不含本版本快路径与诊断改动。
- 已知缺口不因发布改变：子会话稳定性仍为 `verified-partial`，真实 GUI fork、尾延迟改善、线上 60s/502 根因、压缩后语义保真均未验收；旧 schema（`<v0.3.8`）会话在快路径被拒绝且不自动迁移。详见 `task/todo.md`「未完成缺口台账（2026-12-10）」。

### v2.1.0 发布（2026-12-03）

- 版本来源：`build/config.yml` 的 `info.version` 由 2.0.0 升至 2.1.0；`build/darwin/Info.plist`、`Info.dev.plist`、`build/windows/info.json`、`wails_tools.nsh`、`wails.exe.manifest`、`build/linux/nfpm/nfpm.yaml` 同步为 2.1.0，`build/` 下无 2.0.0 残留。本机未安装 wails3，按既有生成格式手工同步同一字段；CI 的 `wails3 task common:update:build-assets` 一致性校验仍是发布门禁。
- 随本次提交的内容：B·Paper UI 重设计首个发布版本（feat/ui-redesign e722d3c 经 b4fd24c 合入 main）——四页重排、四套配色、窗口 980×650、i18n 补齐；`release-notes.md` 标题更新为 v2.1.0。v2.0.0 未单独打 tag，其内容随本版本一并发布。
- 验证：2026-12-03 已在合并提交 b4fd24c 上复跑 `go build ./...`、Go 受影响包测试（forwarder / appearance / bridge / config / app，隔离 HOME）、前端五项门禁、`npm run build` 与 `git diff --check`，全部通过；本次仅改版本元数据与文档，未再复跑。
- 本次未编译：未传 `--build`，未在本机构建安装包；macOS、Windows、Linux 安装包由 tag 触发的远端 CI 构建。
- 已知缺口不因发布改变：UI 重设计仍为 verified-partial（原生截图、真实数据写盘、桌面全主题未覆盖），详见上文「UI 重设计落地」。

### v2.0.0 合入 main 的集成验证（2026-12-03）

- 合并源：feat/ui-redesign e722d3c（v2.0.0），merge-base 6fa008e；main 侧含 v1.95.0/v1.96.0 两项 forwarder 修复。
- 冲突解决：10 个非源码文件；build 版本元数据取 2.0.0；release-notes 取 v2.0.0 并补充 v1.95.0/v1.96.0；process/todo 并集保留。
- 验证：go build、Go 受影响包测试、前端五项门禁、npm run build、git diff --check 全部通过（实际命令与结果见本节）。
- 状态：UI 重设计仍为 verified-partial，不因合并提升；未推送、未打 tag。

### UI 重设计落地（B · Paper，2026-11-19；verified-partial，桌面验收已完成安全范围）

**P12（2026-11-23）**：按用户确认示意由执行Pane实施，主控完成只读代码/截图/原始读数复核与独立门禁复跑，展示范围通过。三Tab、总览活跃度、标题精简、保存栏归内容列；返工热力图高度与说明字号后，默认650七行/月标/图例完整同屏，640仅约8px内部滚动。唯一详细证据与验收边界见 `docs/features/ui-redesign/evidence/p12.md` §8，整体verified-partial、未提交。原生截图/输入、真实数据写盘及桌面全主题仍缺；取证剪贴板未恢复的副作用已披露。

**P12总览追加（2026-11-23）**：按用户选择增加近30天摘要，月份按周列定位，图例对齐网格右缘，删除服务卡下横线。修复摘要初版撑高Hero的回归后，前端门禁/构建与六组浏览器矩阵通过；默认650完整、最小640内部滚动。唯一详细证据为 `docs/features/ui-redesign/evidence/p12.md` §9；整体verified-partial，真实数据、其他语言/跨年边界、最终摘要原生布局未覆盖；本轮未重打DMG、未提交。

**P11 追加反馈（2026-11-22）**：总览删除右栏、Hero 三列重排、总览左置/分析 Tab 右对齐；长请求仅在统计内容区内部滚动；模型/设置保存栏采用接入卡片页脚令牌。24 组浏览器检查与 50 条合成请求验证、六条前端门禁通过，证据集中 `docs/features/ui-redesign/evidence/p11.md`。本轮未重跑原生桌面或真实数据，verified-partial、未提交。订阅独立卡已确认保留并压缩，覆盖下文旧待决描述。另修正此前把缓存读取成本称为节省金额的错误摘要，已删除，不改指标算法。

**P9/P10 真机反馈（2026-11-22）**：P9 改默认暖白、Hero 合并、导航竖条/接入滚动/模型底栏修复；P10 改默认窗口 980×650、服务轻分组、总览/趋势/活跃度/请求四 Tab（总览默认、请求筛选分页切回保持）、命中率字号 40–48px、删除右栏系统代理明细、订阅账号区局部紧凑化。执行 pane 实施，主控独立复跑门禁（test-ui-density/feedback/request-list/config-projection、check-contrast、build、go build、三包 test、diff --check 全绿）并实测：980×650 四 Tab 点击与真实键盘切换、页码 3/筛选保持、接入 codex 滚到底可见 03、控制台无页面错误；真实隔离桌面确认默认 980×650、默认总览、重入默认总览、三尺寸无横向溢出。主控返工两处：重复点击当前 Tab 重复请求、Hero 无数据时大片空白（补节奏摘要，复用既有轮次与缓存节省估算）。证据 `docs/features/ui-redesign/evidence/p9.md`、`evidence/p10.md`。缺口：无桌面原生截图权限、未用真实订阅/后端数据、订阅授权卡是否合并属信息架构待用户确认。P9/P10 未提交，整体 verified-partial。

- 范围：P0 基线 → P1 令牌与四配色 → P2 外观/配色端到端（Go 窗口底色 + 前端 + 设置控件）→ P3 外壳导航 → P4 设置单列文档 → P5 总览（真实字段 + 右栏）→ P6 模型页来源归组 → P7 接入页两组 rail → P8 非桌面收口。
- 协作：主控 pane 拆分、下发工单（`docs/features/ui-redesign/work-orders/`）、逐阶段代码/截图复核与文档收口；执行 pane 按工单 TDD 实施、留证；两处范围/口径争议（缓存节省金额、`clientApi` 参数透传、API 密钥 rail 项）由主控裁定并记入 plan P4/P5 与 execution。
- 验证：Go build + 三包测试绿；六条前端命令（含 216 项对比度）与构建绿；四页 × 8 组合 32 次读数与 1440/980 无页面横向溢出；孤儿组件与 `color-mix` 清零；控制台仅已知无后端错误。
- 真实桌面验收（2026-11-19，用户要求提交前执行）：隔离 HOME/TMPDIR + 临时包标识启动当前分支副本，安装版与真实 Cursor 全程未动（启动前后 config.yaml、Cursor settings.json、state.vscdb 哈希一致）。通过：四页真实路由 × 1440/1100/980 无页面溢出；设置页点击 9 种外观组合即时生效；保存重启保持、未保存重启回退；日志保留天数写盘并重启生效；页面控制台 0 错误。未覆盖：屏幕录像/辅助功能未授权 → 无桌面截图、原生窗口底色与白边；后端端口被安装版占用 → 带后端控制台、服务启停；真实订阅授权、OS 外观、Windows 按钮按安全边界不执行。另首轮启动的 `osascript` 曾触发一次 System Events 自动化授权询问（未作答，之后以空 PATH 启动阻断），如屏幕出现提示可拒绝。
- 新增回归修复：真实桌面英文环境下「亮色/暗色」等 128 条新增文案回落中文；已补 en-US/ja-JP/ru-RU 各 128 条译文（键不变），主控复跑 `npm run build`（含扫描）后三文件逐字节不变，五条前端门禁与 Go 三包测试全绿。
- 缺口：原生像素级视觉与后端联动（env / permission-secret）、真实订阅授权（product-decision）、模型启用/排序与模型→接入跳转（data）、Windows 按钮；模型页按来源直达接入页链接、接入 rail 面板内改动即时刷新。
- 证据：`docs/features/ui-redesign/evidence/p0-baseline.md` … `p8.md`、`p8-desktop.md`；阶段复核结论见 `execution.md` §3–§5。未 commit/push。

### Fork 导入缺失 Blob 的本机闭环（2026-11-20；verified-partial）

- 授权与范围：用户先批准临时 full 取证，再选择「手动刷新父会话」恢复存量，最后明确开始实现并授权重新构建安装、跑真实 fork 验收。设计合同见系统设计 §19.3m；未接线 GetBlob、未推断父 ID、未修改真实历史、未提交或发布。
- 根因证据：真实 fork 样本未携带 `transcript_parent_conversation_id`，预取 Blob 为 0；父会话本机投影 10 个 Blob 均不在内容库。原检查点发送不落本机内容库，原导入又只读请求预取，故缺少 turn Blob 时首条消息导入失败。该事实否证「仅按父 ID 本机补齐」前提，不改变其他历史兼容专项结论。
- 改动：`checkpoint_blobs.go` 在待发送 Blob 交给客户端前尝试 Put，失败仅记安全诊断并继续投递；`imported_blobs.go` 增加预取优先、本机回退的 resolver，`token_usage.go` 与 `projector.go` 透传；缺失错误改为 `missing imported …`。不改变 ACK 门禁或历史格式。
- RED→GREEN：新增 `TestCheckpointPublishPersistsProjectionBlobsLocally`、`TestCheckpointPublishSurvivesLocalBlobPersistFailure`、`TestImportedConversationStateResolvesBlobsFromLocalContentStore`，以及 `TestImportedConversationStateResolvesLocalBlobsThroughBidiAppend`。后者从真实 BidiAppend HTTP 测试入口验证无预取时 provider 请求包含 imported user/assistant；属于近真实测试链，不是桌面 Cursor 验收。
- 本轮验证：`go test ./internal/backend/forwarder -count=1` 通过（69.7s）；`go vet ./internal/backend/forwarder`、六个修改 Go 文件的 `gofmt -l` 无输出；`go build ./...` 成功（既有 macOS 链接目标警告）。临时 full 取证已恢复 basic，已清理本次新增敏感抓包与临时 probe；证据仅保留上述无正文结论，不重抓真实内容。
- 链路状态：写侧与读侧均已接入。2026-11-20 已安装本机新构建并通过真实 Cursor 新父 fork、旧父刷新后 fork 两条主路径；缺图显式失败尚未真机验证。缺口为 test gap（上述失败路径）与 data gap（全部存量压缩/旧引用图不保证恢复）。
- 真机验收（2026-11-20，用户在本机 Cursor 3.29.15 手动执行）：构建 `task build` 产物 `bin/macos-arm64.dmg` 版本 1.95.0；替换 `/Applications/cursor-byok.app` 后运行 PID 78488，`18080`/`18090` 监听正常，`observability.mode=basic`，应用日志记录 `应用版本：v1.95.0`。旧 1.93.0 应用备份于 `/tmp/cursor-byok-1.93.0.app`，未提交或发布。
- 父会话证据：`d8eef94b-4bce-4cbd-a158-a4dd6b8e17b1` 于 09:54:25Z 创建并完成 1 轮；trace 记录 5 次 `checkpoint_blob_dispatch`（09:54:25.499/501、09:54:31.061/065/069），`.blobs/sha256` 同时新增 5 个文件（本地 01:54:25 两个、01:54:31 三个），数量与时间一一对应，证明本次检查点 Blob 在投递前已落本机内容库。全部 ACK 成功，无 `checkpoint_blob_local_persist` 失败事件。
- 子会话证据：`ff8c2364-a054-4316-8923-6b42088d8c7b` 于 09:54:48Z 创建，`imported_turn_ids` 为 1，导入 7 条 `model_message`；父会话的 assistant 文本哈希与其中一条逐字节一致，父 user 文本作为子串存在于导入消息，证明导入的是父历史原文而非空图或占位。请求 `d4bca1ca-9525-4d92-8c8c-4edabcdcc09a` 完成（input=400、output=269、cache_read=13632，prompt 合计 14032，高于父请求 `ddd7ce55` 的 13376+302），随后用户以 owner abort 取消；同会话第二条请求 `3c501959-154d-4a4f-9805-5ab0d862d5fd` 完成（334/82/13696），轮次 2 落盘 assistant 文本，`current_loop_status=completed`。全量应用日志未出现 `missing imported`。
- 旧父刷新后 fork（2026-11-20，同一安装实例）：存量父会话 `1a6539a9-a561-457a-82d6-b83a6168258d`（4 轮、无压缩）发第 5 轮 `34b6acbd-a98b-4524-80df-ea40493c8aea`，09:59:29Z 完成；该会话 trace 中 21 次 `checkpoint_blob_dispatch` 全部发送成功，内容库 337 → 360。随后两次 fork：`9eb97b64-064c-4742-b405-12188f81a03c` 导入 4 个 turn、28 条模型消息，请求 `c5ef2dfd-de98-459d-89a3-d4ebd4ae9e7b` 完成（input=4、output=69、cache_read=15168，高于父请求 `34b6acbd` 的 14720）；`8c199c17-387f-4132-88f0-84aacbb51d37` 导入 5 个 turn、35 条模型消息，请求 `36a24acd-9161-4d50-8e5c-7ece137931a5` 完成（350/89/15168）。后者中父会话 5 条 user 与 5 条 assistant 文本全部逐字出现在导入历史，前者 4 条 user 全部出现；两个子会话各记录 5 次 `checkpoint_blob_dispatch`。全量应用日志仍无 `missing imported`，内容库最终 368 个 Blob。
- 证据边界：两轮真机验收均未开启 full 抓包，未直接记录 fork 请求的 `pre_fetched_blobs` 数量；「本机回退实际生效」由同客户端此前 fork 样本预取为 0、仅更换网关后导入成功、父内容仅在本地留存三组事实推断，不冒充直接观测。未验证缺图显式失败、跨机器恢复与压缩父会话；压缩父会话的 fork 行为仍属 data gap。
- 下一步验收：对无法补齐的旧引用图构造 fork，确认明确报错且不以空历史请求模型。回退仅还原代码，保留内容库，不修改真实历史。

### v1.96.0 发布（2026-11-20）

- 版本来源：`build/config.yml` 的 `info.version` 由 1.95.0 升至 1.96.0；`wails3 update build-assets` 同步 `build/darwin/Info.plist`、`Info.dev.plist`、`build/windows/info.json`、`wails_tools.nsh`、`wails.exe.manifest`、`build/linux/nfpm/nfpm.yaml`，回读版本均为 1.96.0，`build/` 下无残留 1.95.0。
- 随本次提交的内容：Fork 导入缺失 Blob 的本机闭环（写侧 `checkpoint_blobs.go` 发布前留存、读侧 `imported_blobs.go` 预取优先本机回退、`projector.go` 与 `token_usage.go` 透传 resolver，含四项新增回归）；系统设计 §19.3m 设计合同；`release-notes.md` 按 1.96.0 内容重写。
- 验证：`go test ./internal/backend/forwarder -count=1` 通过（69.7s）；`go build ./...` 通过（仅剩既有 macOS 链接目标警告）；`node frontend/scripts/test-config-projection.mjs` 通过；`gofmt -l`、`git diff --check` 无输出。
- 本次未编译：未传 `--build`，未重新构建本机 DMG；macOS、Windows、Linux 安装包由 tag 触发的远端 CI 构建。
- 已知缺口不因发布改变：缺图显式失败路径仍为 test gap，压缩父会话与跨机器恢复仍为 data gap，详见上文「Fork 导入缺失 Blob 的本机闭环」。

### v1.95.0 发布（2026-11-19；已发布）

- 版本来源：`build/config.yml` 的 `info.version` 由 1.94.0 升至 1.95.0；`wails3 update build-assets` 同步 `build/darwin/Info.plist`、`Info.dev.plist`、`build/windows/info.json`、`wails_tools.nsh`、`wails.exe.manifest`、`build/linux/nfpm/nfpm.yaml`，回读版本均为 1.95.0。
- 随本次提交的内容：压缩摘要输出触顶识别修复（`compaction.go` 与 `compaction_append_only_test.go`）；`release-notes.md` 按 1.95.0 内容重写，覆盖已提交的 UI 交互改造四批、请求模型显示名称、广告内容服务停用旧远端与本次压缩修复。
- 验证：`go test ./internal/backend/forwarder -count=1` 通过（68.4s，含新增 `TestCompactionSummaryResponsesIncompleteLengthRetries`）；`go build ./...` 通过（仅剩既有 macOS 链接目标警告）；`node frontend/scripts/test-config-projection.mjs` 通过；`gofmt -l`、`git diff --check` 无输出。
- 本次未编译：未传 `--build`，未重新构建本机 DMG；macOS、Windows、Linux 安装包由 tag 触发的远端 CI 构建。
- 已知缺口不因发布改变：桌面四项功能、请求列表界面与 24 小时范围现象、请求模型显示名称的真实写入仍为 test/env gap，详见上文各任务小节。

### v1.94.0 发布（2026-11-17；已发布）

- 版本来源：`build/config.yml` 的 `info.version` 由 1.93.0 升至 1.94.0；`wails3 task common:update:build-assets` 生成 `build/darwin/Info.plist`、`Info.dev.plist`、`build/windows/info.json`、`wails_tools.nsh`、`wails.exe.manifest`、`build/linux/nfpm/nfpm.yaml`，回读版本均为 1.94.0。
- 发布结果：提交与 tag `v1.94.0` 已推送，远端 CI 成功，Release 已发布（三平台 tar.gz / dmg / zip / installer.exe / deb / rpm 与 `update.json`）。
- `release-notes.md` 当时重写为 1.94.0 内容：使用分析请求列表、桌面壳四项设置、provider 配额错误分类、basic 模式运行时错误文本，并列出明确的验收缺口。
- 当时未编译：未传 `--build`，未重新构建本机 DMG；三平台安装包由 tag 触发的 CI 构建。
- 已知缺口不因发布改变：桌面四项功能与请求列表仍为真机/浏览器未验收，配额分类缺少真实 quota 样本，详见上文各任务小节。
- 该小节保留为历史记录；当前已发布版本仍为 v2.3.0，仓库版本已升至 v2.4.0 但尚未打 tag、未发布。

### 使用分析请求列表（2026-11-17；wired-not-verified）

- 需求与范围（用户确认）：在总览页「使用分析」增加请求列表，作为「趋势 / 活跃度」之外的第三个视图；只新增输入/输出/缓存 token 读取。明确不做：费用、Agent 身份识别、用途筛选、搜索、导出 CSV、自动刷新、时区切换。时间范围保留：今天 / 24 小时 / 7 天 / 30 天；索引保留 30 天。
- 放置判断：放总览页而非设置页。理由是该列表与首页「LLM 调用 / Token / 缓存命中率」是同一份数据的逐次下钻；设置页「会话与日志」管的是采集开关、目录与清理，属于运维视角。
- 数据源决策（已核实）：`logs/traces/<session>/events.jsonl` 按会话轮转并会被配额回收（本机样本出现 `dropped_events=1383`），单独作为列表数据源会出现请求随时间消失。因此另建只追加索引 `history/requests/requests-YYYYMMDD.jsonl`，与 `usage.json` 同根目录，每天一个分片，写入前删除超出保留期的分片。
- 写入点：`recordTurnUsageSnapshot`（`token_usage.go`）是主对话、压缩、溢出恢复、流续传的统一收口，覆盖 `completed` / `provider_error` / `partial`。新增 `ProviderRequest.Purpose`（`chat`/`summary`）与 `ActiveStream.CurrentProviderPurpose` 区分用途，摘要调用不进入索引。索引写入失败只记日志，不返回错误，不影响会话与 usage 落盘。
- 字段口径：`InputTokens` 为非缓存输入（OpenAI 适配器已减 `cachedTokens`；Anthropic 原生语义即排除缓存读取），缓存命中率沿用首页默认口径 `缓存读取 /（缓存读取 + 非缓存输入）`；耗时取 provider 观测边界（`StreamDuration` 优先）；首字耗时取首个 provider 事件相对 provider 起点；HTTP 状态解析失败记 0。
- 验证证据：
  - `go test ./internal/requestlog/ -count=1 -race`：11 项通过（字段落盘、空 `model_call_id` 忽略、跨分片倒序、四种范围窗口、本地 0 点边界、供应商/模型/失败筛选、分页切片与汇总覆盖全量、坏行跳过、过期分片清理、8×20 并发追加无丢失）。
  - `go test ./internal/backend/forwarder/ -count=1`：72.6s 全包通过；新增 4 项（主调用落行、`provider_error` 带 429 与 `rate_limit`、摘要调用跳过、索引目录被占用时主链路仍返回 nil）。
  - `go test ./internal/bridge/ -count=1`：4 项新增通过（分页与汇总、失败筛选、无索引空结果、筛选项来自当前窗口）。
  - `go build ./...`、`go vet ./internal/backend/... ./internal/requestlog/` 通过，仅剩既有 macOS 链接版本警告（19 条 `ld: warning`，与本次改动无关）。
  - `wails3 generate bindings` 重新生成 `frontend/bindings`（新增 `ListRequests`、`ListRequestFilterOptions`）；`npm run build` 通过。
  - 独立小程序（模块内临时目录）验证真实读写链路：分页 `[m0 m1]`/`[m2 m3]`、`failed` 只命中 429 行、`Distinct` 返回 `[openai]` 与 `[deepseek-flash group/smartdk]`、单分片写入。
- 过程中修正的问题：① 窗口结束边界最初用 `now+1h` 规避排除，改为结束含入的明确语义；② 测试夹具漏设 `CurrentProviderPurpose`，与生产 pass 起点不一致，按 `service.go` 的初始化补齐而非放宽生产判定；③ 耗时断言原写 5000ms，实际按 provider 观测边界为 4500ms，已把口径写进测试注释。
- 性能保障（用户要求「查询不能拖慢主线路的服务，不能卡住界面」）：
  - 写路径：`Append` 原先每次持锁做 `os.ReadDir` 清理扫描（实测约 0.122ms/次，且随分片数量变化）。改为 `maybePruneLocked`：每个本地日期至多调度一次，且把真正删除放进后台 goroutine（`pruneBusy`/`pruneDone` 去重与等待），主链路收口只做一次日期比较。`WaitPrune()` 仅供应用关闭与测试等待清理落地。
  - 查询路径：`List`/`Distinct` 改用 `shardsSince(start)` 只读窗口起点之后的分片（「今天」不再扫 30 天历史）；`readShard` 改为回调式 `scanShard` 单遍扫描，并受 `maxScanRecords=200_000` 上限约束，倒序读分片保证截断发生在最旧行、首页仍是最新记录。查询全程不持写锁，与 `Append` 无锁竞争。
  - 界面侧：`syncRequestList` 加入请求序号，快速切换筛选时丢弃过期响应，不会让旧结果覆盖新结果或提前结束 loading；`Home.vue` 不再在 `onMounted` 无条件拉取筛选项，改为切到「请求」视图时加载。修正分页按钮事件链（`RequestListPanel` 发 `previous-page`/`next-page`，经 `HomeAnalyticsPanel` 透传为 `request-previous-page`/`request-next-page`，删除无人处理的 `page-change`/`request-page-change` 空转链路）。
  - 新增测试：`contention_test.go` 3 项（并发 List 不阻塞 Append、2000 行历史下 100 次追加 <2s、同一天清理至多一次）；`store_test.go` 补 2 项（窗口外旧分片不被读取且不进入汇总、单次扫描行数被 `maxScanRecords` 截断且首页保留最新行）。
  - 回归：`go test ./internal/requestlog/ -count=1 -race` 通过（16 项）；`go test ./internal/requestlog/ ./internal/bridge/ ./internal/backend/forwarder/ -count=1` 三包通过；`go vet` 上述三包通过；`cd frontend && npm run build` 通过。竞态与事件链属前端状态修复，未做浏览器级验证（test gap）。
- 缺口（test/env gap）：未在真实应用界面验收。本机运行实例为 1.93.0，替换应用会中断用户正在进行的 Cursor 会话，需维护窗口授权。本机 `history/requests` 尚无数据（需功能首次运行后产生）。
- 未做：commit、push、构建安装包、替换或重启应用。

### basic 模式运行时错误文本修复（2026-11-17；accepted）

- 范围：按 `~/getspec-audit/byok-error-logging-spec.md` 修复错误诊断丢失，不修 resume 500，不改日志模式默认值及会话导入逻辑。
- 根因与改动：`LogRuntime` 已传递 `error`，但 `debugRecorder.recordCapture` 白名单未包含该键，basic/full 都会丢弃。现补入 `error`，保留 `error_category` / `error_summary` 原名与语义；在 `appendJSONL` 公共边界对顶层 `error` / `err` / `cause` 文本先脱敏，再按 2000 个 Unicode 字符截断，追加 `... (truncated, total N bytes)`（N 为脱敏后、截断前字节数），使 debug 文件与 trace 使用同一有界文本。basic/full 的 payload 省略规则保持不变，无新增开关。
- 调用点检查：`service.go` 的 dispatch 及其他运行时错误共用上述入口；当前运行时错误调用使用 `error`，未发现需要额外接线的 `err` / `cause` 调用。`checkpoint_blobs.go:recordCheckpointSkip` 已传 `error_summary`，该键原已在 basic 白名单，无需改名或改导入逻辑。
- 回归：新增 `debug_recorder_error_test.go` 覆盖 basic/full 保留错误、长中文错误截断及凭据脱敏、短文本不变；更新既有 attempt policy 测试的 `error` 预期，prompt/task_args/result/transcript 继续不得进入事件字段。`go test ./internal/backend/forwarder/ -count=1` 通过（71.8s）；`go build ./...`、`go vet ./internal/backend/forwarder/` 通过，相关文件 `gofmt -l` 无输出。
- 真实入口证据：配置已恢复 `observability.mode=basic`。原指定 resume 请求本次返回 `OK`，未复现历史 500；改用包含无效 SHA-256 prefetched blob 的受控 `run_request` 触发真实 BidiAppend→dispatch 错误路径（不需要模型调用）。trace 会话 `20261117T102212.223097000Z-14106054e4b9` 的 `events.jsonl` 中出现 1 条 `dispatch_error`，`status=error`、`error_category=runtime_error`、`semantic_outcome=failed`，`fields.error` 非空，内容为 prefetched blob SHA-256 校验失败，`fields.kind=run`。
- 当前状态：本次“basic 可见错误文本”修复验收通过；原 resume 500 的原因与修复不在本次范围，且当前未复现。四项桌面功能的交互验收仍单独待办。未 git commit / push，保持工作区修改态。
- 安装实例复验（2026-11-17T10:56Z）：对 `/Applications/cursor-byok.app`（1.93.0，PID 53924，`observability.mode=basic`）重新发送无效 SHA-256 prefetched blob 的 `run_request`，BidiAppend 返回 `internal: prefetched blob 0000…0000 failed SHA-256 validation`；trace 会话 `20261117T105317.827770000Z-5df7924ef53c` 的 `events.jsonl` 记录一条 `dispatch_error`（`status=error`、`error_category=runtime_error`、`semantic_outcome=failed`），`fields.error` 为该错误文本、`fields.kind=run`。安装包二进制同时含有截断标记字符串，确认运行版本已包含本次改动。截断与脱敏仍由单元测试覆盖，未在真机构造超长错误。

### 桌面壳切片 4：清空全部日志（2026-11-16；wired-not-verified）

- 已确认决策：清空范围**包含当前活跃会话**；清空后按当前采集设置立即重建会话，页面显示新会话。
- 勘察结论（保留为背景）：现有“清理日志”只删已关闭内容，保护活跃分片与未关闭会话，不能复用；`closeRecorderBounded` 超时返回 nil 不代表 writer 已停止，不能作为删除依据。
- 实现：`internal/observability/clear.go` 新增 `ClearStoredLogs`（删除受管内容）与 `Controller.ClearAllLogs`（编排写入者停止→删除→重建）。顺序为：置空 `recorder`/`appLog` 指针阻断新写入 → 同步关闭旧 recorder（排空队列、写 closed manifest）与应用日志 writer → 预算锁下删除已知 manifest 的 trace 会话目录（**含活跃会话**）、受管 app 分片与 diagnostics 分片 → 重建会话与 app 日志 writer。旧 writer 在 10s 内未确认停止则中止删除并恢复采集；未知格式会话、非受管文件、符号链接和 `project.key` 一律保留；部分删除失败计入 `FailedItems` 并继续；采集重建失败以 `LastError=collector_restart_failed` 报告。清空期间业务代理不停。
- 接线：`internal/client/service.go:ClearAllLogs`（有采集控制器时走控制器，否则退化为纯磁盘清理）、`internal/bridge/proxy.go:ClearAllLogs`、`clientApi.clearAllLogs`、`appState.clearAllManagedLogs`；设置页占位移除 `is-planned inert`，增加二次确认与结果提示（部分失败、采集未恢复分别提示）。新增文案已补 en-US/ja-JP/ru-RU。
- 验证：`internal/observability/clear_test.go` 3 条（受管内容删除与未知内容保留、活跃会话清空后重建并继续写入、off 模式不重建会话）先编译失败后转绿；`internal/observability` 全包、`internal/client`、`internal/bridge` 测试通过；`go build ./...`、bindings 生成、`build:frontend` 通过；`gofmt`/`go vet` 无输出。另将 `CleanupAllClosedSessions` 的目录校验提取为 `validateLogDirs` 复用，结构重构前后相关测试保持绿色。
- 切片 4 缺口（env gap）：**真机未验收**——运行实例仍为 1.92.0 且不能停止，未验证真实日志目录上的清空、清空期间/之后的 Cursor 请求是否持续、页面新会话展示、超时中止与部分失败路径。当前状态 `wired-not-verified`。
- 未提交、未构建 DMG、未替换运行实例。

### 桌面壳 v1.93.0 构建（2026-11-16；已产出 DMG，未安装）

- 版本：`build/config.yml` 1.92.0 → 1.93.0；`wails3 task common:update:build-assets` 更新 `build/darwin`、`build/windows`、`build/linux` 资产，`Info.plist` 的 `CFBundleShortVersionString`/`CFBundleVersion` 回读为 1.93.0；`release-notes.md` 改写为本版本内容。
- 构建：`task build` 成功，产出 `bin/macos-arm64.dmg`（25 MB，SHA-256 `08acbd55de568466c830d0c022eeb0a47b10ee718da74d52997f68212fd68fcc`）。
- 产物校验（只读挂载）：DMG 内 `cursor-byok.app` 的 `Info.plist` 版本 1.93.0、`LSUIElement=1`、`Signature=adhoc`、`Identifier=com.cursor.wuxianxubei`；二进制内嵌 `1.93.0` 字符串；校验后已 detach。
- 运行实例未受影响：PID 70313（`/Applications/cursor-byok.app`，1.92.0）持续运行，`127.0.0.1:18080`/`18090` 仍由其监听；未安装新包、未停止或替换实例。

### 桌面壳切片 3：登录启动与启动隐藏（2026-11-16；wired-not-verified）

- 方向调整：取消“登录启动默认隐藏窗口”前提，新增独立配置 `desktop.hideWindowOnStartup`（默认 false），启动窗口 `Hidden` 按此设置；登录启动不依赖识别启动来源。
- 登录项：新增 `internal/loginitem` 包，Darwin 用 SMAppService `mainAppService` 查询状态、注册、注销；非 macOS 返回 `unsupported`。`SetEnabled` 对已处于目标状态的操作幂等。**系统状态是唯一真值**，不写入应用配置，避免“配置 true 但系统未注册”的双真值。
- 桥接：`WindowService.GetLoginItemStatus()` 与 `SetLoginItemEnabled(enabled) (string, error)`；前端设置页仅 macOS 渲染，即时调用并刷新为系统返回状态；`requires_approval` 时开关显示为已开启并提示到系统设置批准；`unsupported` 时禁用并提示需要 macOS 13+。
- 配置：`DesktopConfig` 新增 `HideWindowOnStartup`，归一化与系统设置保存均覆盖；前端加载/缓存/脏检查/负载接入。
- 验证：`internal/loginitem/loginitem_test.go` 2 条先失败后转绿；`desktop_test.go` 扩展默认值/归一化/持久化；`go build ./...`、bindings 生成、前端构建、`loginitem/config/app/bridge` 测试通过；新增文案已补 en-US/ja-JP/ru-RU。
- 缺口（env gap）：**真实注销/登录启动未验收**；系统设置关闭登录项后的应用内状态同步、`/Applications` 安装路径、DMG 直接运行、macOS 13 以下不支持提示、`hideWindowOnStartup` 真机行为均未验证。当前状态 `wired-not-verified`。
- 未提交、未构建 DMG、未替换运行实例。

### 桌面壳切片 2：macOS Dock 图标（2026-11-16；wired-not-verified）

- 配置：`DesktopConfig` 新增 `showDockIcon`（默认 `false`）；`normalizeConfig` 保留，`SaveSystemSettings` 随 Desktop 段整体保存。
- 壳层：`internal/app/dock_icon.go` 提供 `startupActivationPolicy`、`applyDockIcon`、`handleDockReopen`；`dock_icon_darwin.go` 持有 `dock.New()`，非 darwin 返回 nil，避免非 macOS 构建引入 dock 依赖。启动时按配置选择 `Regular/Accessory`；运行时经 `user-config:changed` 切换；`ApplicationShouldHandleReopen` 显式 `Show().Focus()`（探针已证明框架内置恢复未生效）。
- 平台可见性：`WindowService.GetPlatform()` 返回 `runtime.GOOS`，前端存入 `appState.platform`，Dock 开关仅 `darwin` 渲染。
- 验证：配置测试扩展默认值/归一化/持久化；`internal/app/dock_icon_test.go` 3 条先失败后转绿；`go build ./...`、bindings 生成、前端构建与 `app/config/bridge` 测试通过。新增文案已补 en-US/ja-JP/ru-RU。
- 缺口：**真机未验收**（env gap）——未验证启动即显示 Dock（探针只验证运行时切换）、运行时切换、点击 Dock 恢复隐藏窗口、Cmd+Tab 与菜单栏表现；未在运行实例中目视确认平台条件渲染。当前状态 `wired-not-verified`。
- 未提交、未构建 DMG、未替换运行实例。

### 桌面壳切片 1：关闭窗口后继续运行（2026-11-16；wired-not-verified）

- 配置：新增 `desktop.exitOnWindowClose`（`internal/backend/server/config/types.go`），默认 `false` 表示关闭窗口后隐藏并继续运行；`normalizeConfig` 保留该字段，`SaveSystemSettings` 合并该段。选择反向语义是为了让零值等于原有行为，旧配置无需迁移；前端开关显示为"关闭窗口后继续运行"（`!exitOnWindowClose`）。
- 壳层：`internal/app/window_close.go` 提供 `handleWindowClose` 与 `runQuitFrom`；`runner.go` 的 `WindowClosing` 钩子按配置隐藏窗口或调用完整退出，托盘"退出"与关闭窗口共用 `quitInProgress` 幂等入口，避免退出过程中再次触发关闭钩子。新增 `ShutdownInitiatorWindowClose = "window_close"`。
- 前端：`appState.exitOnWindowClose` 接入配置加载、缓存、脏检查、负载构造与设置页 `Switch`；原"最小化到系统托盘"占位改名为"关闭窗口后继续运行"。
- 验证：`internal/backend/server/config/desktop_test.go` 3 条（默认值、归一化、系统设置持久化）先编译失败后转绿；`internal/app/window_close_test.go` 2 条先失败后转绿；`go build ./...` 成功；`task common:generate:bindings` 与 `task common:build:frontend` 成功。`gofmt` 对本次新增文件无差异；`types.go` 仍有既有常量对齐偏差，未在本次处理。
- 缺口：**真机未验收**（env gap）——运行实例仍是 1.92.0 且按约束不能停止，未验证关闭按钮在两种配置下的实际行为、代理请求是否继续、退出收尾是否执行；前端开关未在运行实例中目视确认。源码与单测不能替代该验收，当前切片状态为 `wired-not-verified`。
- 未提交、未构建 DMG、未替换运行实例。

### 桌面壳功能可逆探针（2026-11-16；Dock 切换与 SMAppService 注册事实闭合）

- 目的：在实施前闭合系统架构 §19.10 的两个阻塞事实——`LSUIElement=true` 的 adhoc 应用能否运行时显示 Dock 图标；当前打包方式能否注册 macOS 登录项。
- 方法：临时 Wails 探针 app（`build/probes/dockprobe`，用完即删），手写 Info.plist 与项目一致（`LSUIElement=true`、adhoc 签名、`LSMinimumSystemVersion=10.15`），独立 bundleID `com.cursorbyok.dockprobe`；不启动 proxy、不监听业务端口、不触碰运行中实例。探针按 `Accessory → ShowAppIcon → Hide → reopen → HideAppIcon` 时序执行，外部脚本分阶段 `screencapture` 并用 `lsappinfo` 采样。
- **Dock 切换结果（verified，限本机 macOS 14.6.1 / adhoc / `/tmp` bundle）**：`[NSApp activationPolicy]` 由 `1`（Accessory）变为 `0`（Regular），`HideAppIcon` 后回到 `1`；`lsappinfo` 的 type 同步由 `UIElement` 变为 `Foreground`。运行日志：`started policy=1` / `regular policy=0` / `accessory policy=1`。
- **Dock 点击恢复（探针发现，改变原假设）**：第一次探针未自行处理 reopen 时，框架内置 `ApplicationShouldHandleReopen` 处理器收到事件但窗口仍为 `visible=false`；第二次在自定义监听器中显式 `window.Show(); window.Focus()` 后 500ms 为 `visible=true`。因此正式实现**不能依赖框架内置恢复**，必须自行处理该事件。
- **SMAppService 注册（verified，限本机 macOS 14.6.1 / adhoc / `/tmp` bundle）**：`[SMAppService mainAppService] registerAndReturnError:` 返回成功、`status=SMAppServiceStatusEnabled(1)`，随即 `unregisterAndReturnError:` 返回成功；探针日志 `register=1 status=1 err= unregister=1 err=`，`~/Library/LaunchAgents` 无残留文件。
- 限制：**未验证真实注销/登录启动**，不能凭注册成功宣称“登录启动可用”；未验证 `/Applications` 安装路径与从 DMG 直接运行（App Translocation）场景；SMAppService 需 macOS 13+，低版本策略未定；窗口 `Hide()/Show()` 为异步（`Hide()` 后立即 `IsVisible()` 仍为 true），正式实现不能依赖同步返回值判断。
- 截图未捕捉到 Dock 图标（Dock 配置为右侧、未出现在全屏截图中，原因未查明），故截图不作为视觉证据；本节证据为 activationPolicy 与 `lsappinfo` type 的变化。
- 清理：探针 app、源码目录与临时截图已删除；SMAppService 已注销。未修改正式代码、未提交、未构建或替换运行实例。

### macOS 配额提示版本本地构建（2026-11-16；1.92.0 arm64）

- `PATH="$HOME/go/bin:$PATH" task build` 成功；构建注入版本与包内 CFBundleShortVersionString 均为 1.92.0。产物 `bin/macos-arm64.dmg`，26,055,952 bytes。
- `hdiutil verify` 为 VALID；只读挂载确认 Mach-O arm64，`codesign --verify --deep --strict` 通过、Signature=adhoc。核验后卸载本次挂载卷，未启动包内应用。
- SHA-256：`950d9734178809c79c4fcaa1fda61655d02134898ceb17d63f13c6c310d045d1`。
- 本地打包核验通过；未安装、未替换运行实例、未提交或发布，未做 Developer ID/notarization。配额分类与文案仍缺真实 Cursor 验收，不能以构建成功替代功能验收；前述“本次未重建 DMG”是实现检查点状态，由本记录更新。
- 注：`bin/macos-arm64.dmg` 此后已被 1.93.0 构建覆盖（见「桌面壳 v1.93.0 构建」）。

### provider 配额错误分类与可行动文案（2026-11-16；verified-partial）

- 触发：Cursor 报 `server_5xx status=503`，用户怀疑余额耗尽。本地日志核实为上游 429 → 503，两次尝试均无候选渠道可切；8 分钟后同 key 正常返回，故本次不是额度耗尽，但"额度耗尽无法正确提示"仍是真实实现缺口。
- 根因：分类只看 HTTP 状态码；上游 `error.code` 已解析但只用于溢出判定；网关 title/detail 固定，`provider_error` 终态硬编码不可重试。
- 改动：新增 `quota_exhausted` 分类，白名单识别 code/type（429/402/403 才用正文短语兜底，5xx 不判）；同 key 不重试但允许换渠道；终态使用固定可行动文案且不透传上游正文；terminal 事件新增 `provider_error_code`。
- 验证：model 侧 6 条与 forwarder 侧 4 条测试覆盖 code/type/正文命中、普通 429 不误判、5xx 不猜额度、摘要不泄漏、分类到终态文案的串联；全部测试先经历编译失败（RED）后转绿。`go test ./internal/backend/...` 通过，`go build ./...` 成功，`git diff --check` 通过。
- 缺口：test/data gap——没有真实 quota 响应样本，分类命中率未经运行验证；非终态 429 的 code 仍不落盘，重试后变 503 时首因会丢失（未改重试主链）。env gap——本次未重新构建 DMG，安装版仍是旧逻辑。
- 合同见系统架构 §19.9；代码未提交。

### macOS 本地构建（2026-11-15；1.91.0 arm64）

- 用户要求记录降采样替代路线并暂缓，随后构建 macOS；分析保存于系统架构 §19.8，未授权实施降采样。更正此前分析：513 KiB/s 来自未经独立验证的服务器处理时间假设，不是实测速率；新增缩放依赖是否必要也未核实，不作为既定事实。
- `PATH="$HOME/go/bin:$PATH" task build` 成功，产物 `bin/macos-arm64.dmg`（26,051,953 bytes），包含当前工作区的图片预算与上传失败诊断改动。
- `hdiutil verify`：VALID；只读挂载核验 CFBundleShortVersionString=1.91.0、Mach-O arm64、`codesign --verify --deep --strict` 通过、Signature=adhoc；核验后已卸载本次挂载卷，未运行包内程序。
- SHA-256：`c9c8fc26d50c95ef475be0a543d37004239a7b422b5418cd753415c6bb778650`。
- 本地打包验收通过；未安装或替换运行实例、未提交、未发布；未做 Developer ID/notarization、Intel 构建及本次真实 Cursor 复现，功能状态仍为 verified-partial。

### 用户附图纳入 provider 请求字节预算（2026-11-15；verified-partial）

- 根因：原图片预算仅裁剪 `role=tool`，历史用户附图虽计入请求估算但不会被裁剪，仍可能导致大请求上传超时。
- 已确认规则：先占位旧工具图，再逐张占位历史轮用户图；当前轮及轮次未知的用户图不裁剪、不去重。保留用户文本，其余图片不连带删除；用户图占位提示需要时请用户重新附图，不承诺可 Read 重读。预算为软限制，仍超出时继续发送并记录 `over_budget` / `over_budget_bytes` / `user_omitted`，不增加新的拒绝策略。
- 接线：历史 projector 从 HistoryEntry.TurnSeq 注入仅内存 `Message.SourceTurnSeq`（`json:"-"`）；driveProvider 传递当前 turnSeq；预算在请求副本上执行，不改 canonical history。RetainedBytes 现在包含用户图。
- 验证：先前新增测试因缺少 UserOmitted/OverBudgetBytes 编译失败（RED）；实现后定向策略测试及 `TestSelectedUserImagesReplayThroughServiceBudget` 通过。后者覆盖真实 selectedImages protobuf → history projector → service 预算、尾部 user 提醒及原输入不变；不是 driveProvider → HTTP 全链测试。
- 最终检查：`go test ./internal/backend/...` 全部通过；`go build ./...` 成功（链接器提示部分对象 macOS 14.0 高于目标 11.0，不声称已验收 macOS 11）；`git diff --check` 通过。
- 缺口：test/data gap——没有本次用户附图的真实 Cursor 重放及 driveProvider 到 HTTP 的完整预算接线测试；env gap——未重建/安装本次 DMG，运行实例未替换。当前大图仍超预算时可能超时，这是保护当前意图的明确取舍。其他待办（WroteRequest 错误、预算校准、Chat 实测）不在本次修改范围。代码未提交。

### provider 上传失败诊断补点（2026-11-15；verified-partial）

- 问题：`httptrace.WroteRequestInfo` 的 `Err` 被丢弃，`connect timeout` 无法区分"上传失败"与"上传完成但等首包超时"；失败时刻若被当成完成时刻，还会污染 `wrote_request_ms` 与后续预算校准。
- 改动：`RecordWroteRequest(at, err)` 仅在成功时记录完成时间，失败只保存稳定分类（`broken_pipe` / `reset` / `deadline` / `canceled` / `timeout` / `unknown`），原始错误文本不落盘。分类经 `applyProviderStreamDiagnostics` → `providerTerminalFields` 输出 `wrote_request_err`，并加入 `streamDiagnosticFieldKeys` 白名单。
- 验证：model 侧三条测试先因缺字段与常量编译失败（RED），实现后通过；forwarder 侧两条字段测试为实现后补写、首次即通过，不构成 RED-GREEN。`go test ./internal/backend/...` 全通过，`go build ./...` 成功，`git diff --check` 通过。
- 缺口：test/data gap——尚无真实上传失败样本，分类命中率未经运行验证；该字段只出现在 provider terminal 事件，未在 `llm_summary` 工件重复。范围外发现：`internal/backend/server/config/types.go` 存在既有 gofmt 偏差，未处理。
- 未提交、未重建 DMG；要采集这条数据必须先构建并安装新版本。

### 控制面 404 最小修复（2026-11-15；本地验证通过，verified-partial）

**决策与链路**：用户批准系统架构 §19.6：未登录独立控制面账号时，GetEffectiveUserPlugins/GetKnownServers 返回 200 空集合；已登录仍转发官方；写操作不放开。Analytics Batch 本地接收后丢弃并返回空 BatchResponse，不转发、不新增事件正文日志。主链为 Cursor 查询 → Host 路由 → 未登录空结果/登录官方响应；遥测是旁路，不宣称插件安装或官方服务可用。

**根因与改动**：早期插件 mock 被后注册控制面路由覆盖，未登录 fallback 为 404；MCP 查询同样如此，Batch 未注册。`host.go` 为两项查询接入 EmptyProtoAction fallback、移除被覆盖的插件注册，Batch 在 Local/Upstream 两种执行目标均接本地空响应；`upstream/action.go` 复用既有 protobuf/Connect 响应编码，不新增协议类型或依赖。

**验证证据**（均 `GOPROXY=off`，Go 工具 PATH 包含 `/Users/yaogj/go/bin`）：
- RED：新增测试最初因 EmptyProtoAction 未实现编译失败；补齐响应处理后，Host 测试实际复现 GetEffectiveUserPlugins 未登录 HTTP 404。接线后 GREEN。
- `go test ./internal/backend ./internal/backend/server/upstream -count=1`：通过（16.848s / 0.481s）。新增 `control_plane_fallback_test.go` 覆盖 nil/未登录账号、三条实际 Host 路由、proto/Connect 空响应字节及 Content-Type；InstallUserPlugin/AddMarketplace 保留 404。已登录控制面 action 使用离线 HTTPClient，验证官方目标/测试凭据及 403 原样透传；这是转发分支测试，不是已登录完整 Host 到真实官方验收。
- 已登录 Batch 经真实 Host mux、两种入站身份及离线上游陷阱验证返回空响应，陷阱未命中。未使用真实账号或外部服务。
- `go build ./...`：成功；仍有 macOS 14.0 对象链接目标 11.0 的 linker warning，未扩项修改构建配置。
- `go vet ./internal/backend ./internal/backend/server/upstream`、gofmt、`git diff --check`：通过。

**状态与缺口**：delivery_status=verified-partial；本地路由能力与相关契约已验证，真实 Cursor 页面/新日志及已登录真实官方响应未验收（test/env gap）。无本切片未决产品策略；GetScmConnectionStatus 等剩余接口的空响应语义已另行按系统架构 §19.7 实现（见下节），TLS unknown certificate 不在本次范围。未替换/重启应用，未操作真实账号，未 commit/push。下一步若获应用构建/替换授权，由 Cursor 发起上述查询及 Batch，再核对响应和新 trace，确认对应 404 是否消失；不以本地测试替代该证据。

### 剩余未实现接口空响应合并切片（2026-11-15；本地验证通过，verified-partial）

**决策与范围**：用户批准系统架构 §19.7，并确认排除 `NameTab`、`GetScmConnectionStatus` 不区分身份。范围仅三条接口：SCM 连接状态任意身份返回 `connected=false`；`UpdateConversationMetadata` 在本地中继/无身份时空确认、官方身份维持转发；`ReportCommitAiAnalytics` 本地空响应。`NameTab` 因 `NameTabResponse.name` 空值会把标签页名称置空而排除，保持 404，并由回归测试锁定。

**根因与改动**：三条路径原先分别由 Dashboard wildcard 404、AgentService passthrough 的 `http.NotFoundHandler()`、AiService wildcard 本地 404 产生，均属本地未实现，不涉及上游。`host.go` 新增两条精确 POST 路由并复用 `EmptyProtoAction`；`UpdateConversationMetadata` 改用专用 `AgentRouteAction`，其 local 为新增的 `upstream.EmptyProtoHTTPHandler`（与 `EmptyProtoAction` 共用编码），`agent_action.go` 的官方身份判定与转发实现未改。无新协议类型、无持久化、无配置开关、无对外请求。

**验证证据**（`GOPROXY=off`，Go 工具 PATH 含 `/Users/yaogj/go/bin`）：
- RED：新增 `control_plane_remaining_404_test.go` 后三条接口实际返回 404（SCM、ReportCommitAiAnalytics、本地身份元数据更新），`NameTab` 已为 404。
- GREEN：`go test ./internal/backend ./internal/backend/server/upstream -count=1` 通过（16.913s / 0.471s）。新测试覆盖 SCM 三种身份 × proto 入站的零值解码与离线上游陷阱零命中、遥测空响应、元数据本地两种身份空确认且陷阱零命中、官方身份转发一次且 403 原样透传、`NameTab` 保持 404。
- 既有 `TestHostAgentModelSwitchNudgeForwardsOfficial` 中"本地身份元数据更新期望 404"是旧行为断言，已按 §19.7 更新为 200 空确认；官方 204 与未知过程 404 断言不变，官方命中次数仍为 1。
- `go build ./...` 成功（仅既有 macOS linker warning）；`go vet`、改动文件 gofmt、`git diff --check` 通过。仓库既有 `internal/backend/server/config/types.go` 的 gofmt 差异与本切片无关，未处理。

**状态与缺口**：delivery_status=verified-partial；本地契约与构建已验证，真实 Cursor 中的 SCM 状态展示、标题同步、告警是否消失（test/env gap），以及客户端是否依赖元数据 200 回显标题（unknown）均未验证。回退：删除两条精确路由并恢复 `UpdateConversationMetadata` 原 passthrough 即回到 404，无数据迁移。未替换/重启应用，未访问真实账号，未 commit/push。

### 协议提取器新描述符适配（2026-11-13；本地同步链通过，verified-partial）

**授权与范围**：用户确认按推荐方案实施；只读本机 Cursor 3.29.15 默认 `cursor-always-local/dist/main.js`，支持紧凑 message/enum 描述符，保留既有 service，并同批生成 Go/Connect 代码。不修改 Cursor.app，不替换或重启运行中的应用，不访问真实账号，不提交或推送。

**实现**：`proto/ext_tool/extractor.go` 支持 `static $()` 描述符、继承/常量包名、枚举工厂、依赖索引、嵌套、optional/repeated/map/oneof；严格模式对非法引用、未知标量与缺失包名失败。同步脚本先把既有 proto 复制到隔离临时目录，提取器按 package 保留旧 service，移除引用已删除本地类型的 RPC 并输出诊断。原未在默认 bundle 中重新生成的 package 保留原快照，不声称已更新。

**上游删除类型的兼容处理**：独立 `proto/agent_v1_compat.proto` 保留历史会话/摘要类型，`proto/aiserver_v1_compat.proto` 保留现有仓库控制面处理使用的旧类型；字段从原快照保持不变，`build/Taskfile.yml` 将两文件纳入生成，自动提取文件不混入手工类型。prompt 继续使用生成类型解析，未保留重复手写解析器。`RequestedModel` 删除字段 8 后，由 `protocol.IsLegacyVariantStringRepresentation` 读取 protobuf unknown fields，接入选模、推理强度、子模型和调试摘要，防止旧客户端回归。

**有效证据**：
- `PATH="/Users/yaogj/go/bin:$PATH" task -t build/Taskfile.yml sync:proto`：成功；6200 messages、676 enums（含旧格式）、21630/21630 字段、skipped=0、unresolved=0、placeholders=0；531 个空消息有明确诊断，不等于解析失败。最终产物 agent/aiserver 各含 1/21 个 service：bundle 可识别 10 个 service，其余按旧快照保留；`NetworkService`/`IsConnectedRequest` 改由 compat 手工维护。日志 `/tmp/cursor-proto-sync-final.log`（临时证据，非持久依赖）。
- `task -t build/Taskfile.yml check:proto`：根协议与提取快照一致；现有脚本只核对两个自动生成文件，无需修改 compat 排除逻辑。
- `go build ./...`：成功；出现 macOS 14.0 对象链接目标 11.0 的 linker warning，未修改平台构建配置。
- `go test ./proto/ext_tool ./internal/backend/agent/protocol ./internal/backend/agent/prompt ./internal/backend/forwarder ./internal/backend/server/upstream -count=1`：全部通过。恢复 prompt 原生成类型解析后再次执行提取器/protocol/prompt 测试通过。
- `go vet ./proto/ext_tool ./internal/backend/agent/protocol ./internal/backend/agent/prompt ./internal/backend/forwarder ./internal/backend/server/upstream`：通过；最终诊断计数补丁后再次对 extractor/protocol/forwarder 执行 vet 通过。
- 永久语义测试 `TestCompactExtractionPreservesServicesAndGeneratesFields` 覆盖 bundle→提取入口→输出字段/保留 streaming RPC/移除悬空 RPC；既有新旧格式解析测试通过。旧 variant 模型 ID 测试先 RED（错误返回带 `:high` 的原串），兼容读取后 GREEN；子模型参数快照回归通过。修改 Go 文件已 gofmt。

**状态与缺口**：能力链已打通至本地生成、编译和相关测试，delivery_status=verified-partial；未安装/实机验证生成协议后的应用，未验证其他新格式分片、旧版实机或跨平台（test/env gap）。service 采用「bundle 同名优先、旧快照缺失保留、compat 承载手工服务」，旧快照中被 bundle 丢弃的方法判断为上游删除但未用真实服务端验证（data gap）；compat 类型只用于现有历史/控制面行为，不证明上游仍支持该接口。诊断中的 `fields N/N` 仅统计紧凑描述符字段，旧格式字段沿用既有口径不计数。第二阶段的原生布局表示合同和控制面 404 产品策略尚未批准，保持原阻塞/待决状态，不包含在本次交付。

**review 复核与修复（2026-11-13）**：

- **字段解析**：独立只读脚本按 webpack 模块重建「描述符 → 字段表」，与生成文件逐项比对编号、名称、optional/repeated、oneof（按编号排序，忽略书写顺序）。agent 600 个、aiserver 5101 个同名消息 **0 差异**；覆盖生成文件中能从描述符匹配的全部消息。真实 bundle 的字段条目形态为 3 或 4 个 token（21630 条中 20030/1600），无修饰符与 oneof 同现，无 `=jsonName` 形式，map 100 个全部识别。
- **类型引用**：同模块依赖引用 agent 725 个 **0 mismatch**；aiserver 4420 个中 70 个为跨包类型复制到当前包后使用短名（既有 `copiedTypes` 机制，旧产物同样如此），其余一致。复核脚本未解析的 120/103 项系其自身 class body 扫描限制，抽样确认生成类型正确（`SmartModeApproval`、`OutputLocation` 等）。
- **缺失类型分类**：agent 100 个缺失中 97 个不在新 bundle（上游删除），3 个为上游嵌套改顶层或换包（`ConversationSummary` 在 aiserver、`ImageProto`/`ImageProto.Dimension` 在 aiserver，均已生成到对应包）；aiserver 366 个缺失中 360 个不在 bundle，6 个为父类型删除后子类型提升为顶层（`File`、`FileDiff`、`PullRequestReference`、`IRange` 等已生成）。没有「能从新格式描述符解析却漏生成」的类型。
- **枚举**：同名枚举值差异全部为上游新增/删除值（如 `SubscriptionSource` 新增 LINEAR/ORIGIN/FACTORY、`AgentMode` 移除 PROJECT 并新增 CUSTOM）；值名前缀规则与 `QT` flag 一致。compat 类型字段与旧快照逐项一致，含 `RepositoryStatusResponse` oneof 编号与 `ConversationTurnStructure` oneof。
- **修复 1（手工服务丢失）**：sync 会以 `from_extensions` 覆盖根 proto；HEAD 根 `proto/aiserver_v1.proto` 中手工补充的 `IsConnectedRequest`、`IsConnectedResponse` 与 `NetworkService` 因此丢失（HEAD 根 proto 与 `from_extensions` 本已不同步）。已在 `proto/aiserver_v1_compat.proto` 补 `IsConnectedRequest` 与 `NetworkService`，生成后 `gen/aiserverv1/aiserverv1connect` 重新含 `NetworkServiceClient/Handler`；控制面 mock 路由不受影响。
- **修复 2（旧模型 ID 语义）**：`readRequestedModelID` 初次改用 `SplitN` 改变了旧实现的最后一个冒号语义（多冒号与冒号开头边界）；恢复 `LastIndex` 并新增边界回归（`model:high`→`model`、`a:b:c`→`a:b`、`:high`→`:high`），保持与旧客户端兼容行为一致。
- **service 合并策略**：bundle 中存在的同名 service 优先，旧快照块仅在 bundle 缺失时保留；旧快照中 bundle 未包含的方法（`DashboardService` Crew 系列 14 个、`BackgroundComposerService` 2 个）不再保留。依据是 bundle 的对应 service 定义存在且包含大量更新方法，判断为上游删除；未用真实服务端验证（data gap），已记录。
- **复核后有效证据**：重跑 `sync:proto`（诊断同上）、`check:proto`、`go build ./...`、受影响包 test 与 vet、`gofmt -l`、`git diff --check` 均通过；新增 service 生成与旧模型 ID 边界测试通过。

#### 生成后应用真机验证（v1.91.0；日志时间 2026-11-16 UTC）

- **授权与操作**：用户批准前后端全量工作区构建，并要求构建后等待确认；随后用户自行更新替换 `/Applications/cursor-byok.app`，完成交互测试后要求读取日志。本轮仅只读分析已有日志，没有追加真实模型请求、重启应用或 commit/push。运行版本已核实为 1.91.0。
- **证据范围**：本机 trace `20261116T004427.215073000Z-0e8667065699`，读取快照 1280 条，截止 `2026-11-16T00:49:42.675155Z`；会话仍开放，不把快照计数当成后续累计值。以下 sequence 均为该 trace 内编号；不记录提示词、工具正文或凭据。
- **真实主链路通过**：3 次 `run`，对应 terminal #511/#874/#1178 均 `status=completed`、`semantic_outcome=succeeded`；5 次 `model_call_final`（#507/#789/#870/#1079/#1174）全部 succeeded。模型为 OpenAI 兼容 Responses 通道的 `glm-5.3`，不是 Codex 缓存 A/B 证据。5 个 provider 流均 HTTP 200、收到 `response.completed`、`downstream_published=true`，无 partial tool、无 stream recovery。
- **工具往返**：第二轮 1 次、第三轮 2 次工具派发并完成；共收到 `exec_result=3`、`exec_control=3`，随后各有下一次 provider pass 的文本输出及成功 terminal。另有 `kv_result=43`、`metadata=5`。证据证明工具结果回传后模型续答链路可用，不证明工具实际业务结果或文件内容逐项正确。
- **没有发生模型重试/回退**：5 条 `retry_decision` 全为 attempt=1、success；5 条 `provider_fallback_attempt` 全为 channel_attempt=1、chain_attempts_used=1、recovery_action=success、等待为 0。不能仅凭事件名将其判成故障。
- **控制面警告（不在本次修改范围）**：`backend_forward_finished` 中 404 共 67 条：GetEffectiveUserPlugins 28、UpdateConversationMetadata 21、GetKnownServers 7、AnalyticsService/Batch 5、GetScmConnectionStatus 3、GetNewChatNudgeParameterizedModelPicker / ReportCommitAiAnalytics / NameTab 各 1。部分 request_finished 也记录同一请求，不能相加当成独立失败。插件/MCP 属既有待决策略；其余路径仅登记观察，尚未逐一核实返回来源、产品影响或是否与本次更新有关，不一概归因为未登录。后续沿用控制面分析任务，不擅自 mock 200。
- **2026-11-15 只读根因复核（未修改代码或应用；快照取自现存 trace 会话）**：四类 404 根因已分开核实，均非上游返回，也均未与本次二进制修复建立因果。
  - `AnalyticsService/Batch`：v1.91.0 无精确路由，chi 对未注册路径直接返回默认 404（`server/route.go:39-53` 没有全局 NotFound；`fallbackUpstream` 只在已注册路由且 `ctx.Mode==ModeUpstream` 时生效，`route_precedence_test.go` 的兜底用例也只覆盖已注册 `/fallback`）。因此该请求不经过 Observe 中间件、不转发官方；日志一致：该路径只有 mitm 层记录，无 backend/upstream 层。快照：会话 `20261116T004427` 19 条、会话 `20261112T113226` 11 条，均为 404。
  - `DashboardService/GetScmConnectionStatus`（快照 51 条全 404）、`AiService/ReportCommitAiAnalytics`（2 条）、`AiService/NameTab`（1 条）：命中已注册 wildcard（`/aiserver.v1.DashboardService/*`、`/aiserver.v1.AiService/*`）内的本地 404，Host 层 `request_finished` 显示 `execution_target=local_runtime`、`error_category=client_error`。属于"接口未实现"，与账号是否登录无关。
  - `AgentService/UpdateConversationMetadata`（现存快照 2 条；上表 21 条来自已轮转快照）：有精确路由，但 `routeOfficialAgentControl` 仅在请求带官方 Bearer 身份时转发，本地模式下落到 `agentServicePassthrough` 的 `http.NotFoundHandler()`（`host.go:708`），Host 层记录同样为 `local_runtime` 404。
  - `GetEffectiveUserPlugins`/`GetKnownServers`：控制面路由未登录 fallback 的 `http.NotFound`，已按系统架构 §19.6 修复为本地空集合。
  - 协议侧：`GetScmConnectionStatusResponse`（connected/provider_disabled/health 等）与 `UpdateConversationMetadataResponse`（空消息）字段已核实；两者均可本地返回零值语义，但**属于新产品语义，尚未获批准**，不在已完成切片的回退范围内。用户可见影响（SCM 状态展示、会话标题是否依赖服务端 200）仍需真机证据，当前为 unknown。

- **TLS 警告**：10 条 `tls_handshake_failed` 事件，涉及 api2.cursor.sh/api3.cursor.sh，原因为 `remote error: tls: unknown certificate`；部分带 repeated_count，10 条不是实际握手失败总次数。日志表明客户端拒绝了部分 MITM 证书，但未定位具体客户端进程/信任链差异；已完成对话不能证明所有连接正常（env gap）。
- **覆盖边界与结论**：补齐「重新生成协议后的应用 → 真实 Cursor → 模型流 → 工具结果回传 → 续答结束」样本证据；本 trace 未记录 payload_source，不能从该 trace 单独证明 binary/hex 分支。未覆盖旧客户端、其他分片、跨平台、全部 RPC 或历史兼容类型内容级回放（test/env/data gap）。第二阶段第一项的本地链与上述真机样本通过，可进入第二项的合同分析；整体 delivery_status 仍为 verified-partial。原“未安装/实机验证”的缺口由本节更新，其余覆盖限制及 service 服务端验证缺口保持不变。

#### 实施前只读探针（历史记录）

负责人：主会话。输入为本机 Cursor 3.29.15（`/Applications/Cursor.app`）扩展 bundle，只读；未修改仓库产物、未运行全量 `sync:proto`、未改生成器代码。目的是判断第二阶段第一项的可行性与设计约束，不代表已适配。

**格式规格（已核实）**：新格式为紧凑描述符，每个类型形如 `class X extends Base{static $(){return["TypeName|1 field TYPE[mod]|...", ...deps]}}`，包名由 `static $p(){return"<pkg>."}` 经继承链提供；枚举由 `(0,<ns>.QT)(proto3, pkg, "Name", [[no,"NAME"],...], flag)` 创建，`flag=1` 时注册值名带枚举名前缀，省略时按值名去前缀。字段条目语法（以 `|` 分隔，空格分词）：`序号 名称 类型[?|*] [oneof名|=jsonName]`；类型为标量码（protobuf `TYPE_*`，已观察到 1/2/3/4/5/8/9/12/13/17）、`#N`（引用 deps 第 N 项，函数为 message、否则 enum）、`#N?`/`#N*`（optional/repeated）或 `K,V`（map，如 `9,#0`）。嵌套类型用 `Parent.Child`；oneof 组名出现在第四段（样本中 `result/params/message/...`）。

**覆盖率（`extensions/cursor-always-local/dist/main.js`，sync 脚本默认输入）**：紧凑描述符 6200 个、枚举 638 个、字段 21630 个、类型引用 6066 个；按模块内符号索引后，本地引用 5932、跨模块符号引用 134、**未解析 0**。全部类型码落在 protobuf 标量范围内，map 键仅 string/int32/int64。探针脚本为 `/tmp/probe-newdesc.py`（一次性只读，不入库）。

**现状差距（已核实）**：现有提取器只识别 `this.typeName` + `newFieldList` 和 transpiled 赋值两种旧格式；对 `cursor-always-local/dist/254.js` 运行 `go run ./proto/ext_tool` 输出 `诊断汇总: fields 0/0` 并 `Validation failed: no generated proto files found`，即对新格式文件**零产出**。3.29.15 中 9 个新格式文件共 18934 个类型；同文件旧格式仅剩 379 个类型，说明已基本全面迁移。

**服务定义缺口（已核实）**：新格式 bundle 中不存在 `serviceName` 赋值，服务信息不再随 bundle 提供；而现有同步产物 `proto/agent_v1.proto`（1 个 service）与 `proto/aiserver_v1.proto`（21 个 service）包含服务定义。全量重新生成会丢失服务段，必须明确保留策略。

**设计约束**：可复用现有 `Message`/`Enum`/`Field` 结构与生成器（已支持 optional/repeated/map/嵌套/oneof）；需新增紧凑描述符解析与新式符号索引（class 变量名、`QT` 枚举变量、连续声明），并把 `#N` 映射为现有 resolver 可解析的符号表达式。严格模式应对未解析 `#N`、越界下标、未知标量码、缺失包名直接失败，不静默跳过。

**结论**：适配可行且本地符号可完全解析；主要待决项是服务定义保留方式、输出范围（仅默认输入文件）与 `gen/` 代码是否同批重新生成。未获确认前不进入生成器实现。

### managed-codex-cache-verification 覆盖矩阵与实施（2026-11-13；V1+V2 完成，verified-partial）

负责人：主会话。2026-11-13 用户确认排期：本项为第一阶段，V3 最初暂缓，随后获授权使用已导入账号并完成，结果见下；Anthropic 订阅集成因官方条款禁止第三方应用提供 Claude.ai 登录、收集/存储/中转 Claude.ai 凭据而暂缓。本项不改路由、轮换语义与 profile 默认值；评审修复未追加真实账号请求。

**实施前覆盖矩阵（分母为待办列出的 7 项要求；下方实施与实验记录给出补齐结果）**：

| 要求 | 现有证据 | 结论 | 本轮动作 |
|---|---|---|---|
| fake upstream | `TestCLICatalogIDsApplyRuntimeCredentialsToSyntheticManagedProviders`（catalog→router→adapter→httptest）、`TestOpenAIManagedCodexResponsesHeadersAndWhitelist`（adapter→httptest）、`subscriptionauth/protocol_test.go`（fixture + `http.Response`） | 已覆盖 | 无 |
| adapter HTTP retry | `retry_test.go`（401 不重试、5xx 重试、预算）、`openai_stream_test.go`（pre-event EOF 重试、半帧不拼接） | 已覆盖传输层 | 补与 affinity 组合的断言 |
| 401 同账号刷新 | `TestRouterManagedCodexRetriesUnauthorizedOnce`（router→HTTP、仅刷新一次、token 切换）、`TestResolveAfterUnauthorizedForcesCodexRefresh`、`TestCodexRefreshSingleFlightAndWriteback` | 部分覆盖 | 缺 HTTP 层 affinity 稳定性断言 |
| quota 账号轮换 | `TestRouterManagedCodexRotatesOnQuotaError`、`TestRouterManagedGrokRotatesOnQuotaError`、`TestCodexMultiAccountMigrationManagementAndQuotaRotation` | 部分覆盖 | 缺 HTTP 层 affinity 分区变化断言 |
| override/custom header 契约 | `TestManagedCodexReservedHeadersOverrideCustomValues`、`TestOpenAIManagedCodexResponsesHeadersAndWhitelist`、`TestFilterCodexResponsesBodyWhitelist` | 已覆盖单次请求 | 补轮换后组合 |
| 脱敏缓存观测 | `cache_read_tokens` 已进入 debug 摘要白名单（`debug_recorder.go`）、usage_store、historymetrics；无 profile/注入标记 | 部分覆盖 | 增加 profile 与注入存在性（不含派生值） |
| control/prompt_key/full A/B 门禁 | 无 | 缺口 | V3，待真实账号 |

**范围调整**：原待办中的"脱敏缓存观测"经核对并非缺 `cache_read_tokens` 字段，而是缺"本次请求用了哪一档 profile、是否实际注入"的可归因标记；A/B 在无 profile 标记时只能按运行时间段区分，混跑无法归因。本轮按此调整实现范围，不重复记录已有缓存 token 字段。

**实施（2026-11-13）**：

- V1 契约层：新增 `internal/backend/agent/model/codex_affinity_http_test.go`，从 `router.Stream` 经真实 `OpenAIAdapter` HTTP 请求到 httptest 上游，覆盖两类组合：① 401 后同账号刷新，第二次请求的 `prompt_cache_key`/`session-id`/`thread-id`/`x-client-request-id` 保持稳定且 Authorization 换成新 token；② quota 换号后 affinity 分区改变、`ChatGPT-Account-Id` 切换，且 custom header 不能覆盖保留 header。测试辅助 `stubCredentialResolver` 增加 `affinityKey` 与 `CodexAffinityKey()`，默认 profile 为 control，不影响既有测试。
- V2 观测层：`StreamRequest` 新增 `CodexAffinityProfile`（仅枚举，不含派生值）；`attachCodexAffinity` 记录归一化档位，非 codex 来源清空；`buildLLMSummaryPayload` 增加 `codex_affinity_profile`/`codex_affinity_injected`；`debug_recorder.summarizeDebugArtifactPayload` 白名单同步。新增 `codex_affinity_observability_test.go` 与 forwarder 摘要测试，断言派生值不进入观测、body 仍被省略。
- 变异验证：临时将 profile 恒定为 control，两条新 HTTP 测试均 RED（`.go:105`/`.go:158`）；恢复后 PASS，`git diff --stat internal/backend/agent/model/codex_affinity.go` 无输出，确认测试能捕获回归且实现无残留改动。

**验证证据**：`go test ./internal/backend/agent/model ./internal/subscriptionauth -count=1` 通过（6.022s / 0.552s）；`go test ./internal/backend/forwarder -count=1` 通过（73.627s）；`go test -race ./internal/backend/agent/model -run 'CodexAffinity|ManagedCodex' -count=1` 通过（1.621s）；`go vet ./internal/backend/agent/model ./internal/backend/forwarder` 与 `gofmt -l` 无输出。

**缺口**：本轮未改路由/轮换语义与 profile 默认值，跨平台未验收；V3 真实 A/B 结果见下。

**V3 真实上游 A/B（2026-11-13，用户授权使用本机已导入的 Codex 账号）**：

- 探针：`internal/backend/agent/model/cache_ab_manual_test.go`，`//go:build manualcacheab`，默认不编译；运行命令 `CACHE_AB_CONFIRM=1 go test -tags manualcacheab ./internal/backend/agent/model -run TestManualCodexCacheAB -v -count=1`。只读使用 `SubscriptionAuthRootPath` 的账号，串行、间隔 3–15 秒、不打印 token 或请求正文。
- 设计：三档 profile（control / prompt_key / full）各 2 次同前缀请求，观察第二次的 `cache_read_tokens`；共三轮，第二轮使用约 2800–3500 input tokens 的长前缀并把间隔延长到 15 秒，第三轮使用不同前缀并反转档位顺序，以排除前缀内容与顺序效应。
- 数据（`cache_read`，单位 token）：

| 轮次 | control | prompt_key | full |
|---|---|---|---|
| 第一轮（prefix≈1214） | 0 / 0 | 0 / 0 | 0 / 0 |
| 第二轮（prefix≈2800–3500，顺序 control→full） | 0 / **2688** | 0 / 0 | 0 / 0 |
| 第三轮（不同前缀，顺序 full→control） | 0 / 0 | 0 / 0 | 0 / 0 |

- 结论：18 次真实请求中，`prompt_key`/`full` 共 12 次全部 `cache_read=0`；control 档仅第二轮第二次出现一次自动前缀缓存命中，第三轮顺序反转后不可复现。**不能宣称 `prompt_cache_key` 或保留 header 带来了缓存收益**；默认 profile 继续保持 control，字段接线与脱敏观测保留用于后续判断。该负结果与待办原意一致——字段接线不等于性能收益。
- 限制：单一账号（ChatGPT Plus）、单一模型（`gpt-6-sol`）、单一时段、每档 2 次样本；无法排除上游缓存策略的时段性或按账号变化。若要继续，需要更多样本与不同账号/模型，但每轮会消耗订阅额度，暂不扩大。
- 账号副作用：18 次请求使 remaining 55%→41%、used 45%→59%；`last_refresh` 在测试后显示为零值。核查写回路径（`refreshCodex` 与 `RefreshAccountUsage` 均保留 `LastRefresh`）未定位成因，不归因于测试或运行实例写回；`needsRefresh` 对零值返回 false，当时 `auth_required=false`，但这不能证明未来刷新行为不受影响。仅记录为观察项，未改代码。
- 状态：V1+V2+V3 均完成，整体 `verified-partial`（跨平台与更多样本未验收）。

**第一阶段评审与修复（2026-11-13）**：

- 发现并修复观测接线缺口：`cache_read_tokens=0` 原本无法区分“上游明确返回零”与“未提供缓存字段”。向 OpenAI 两种 endpoint 与 Anthropic 的流式成功/失败摘要透传 `cache_read_present`，同步 debug 摘要白名单；尚未进入流解析的错误路径不提供该字段。新增 router→adapter→HTTP fixture→summary 语义测试验证零值/缺失两条路径，forwarder 白名单测试先 RED（字段为 nil）后 GREEN。
- 手动 A/B 探针请求失败原先只 Log 后继续，可能全部失败仍 PASS，且原始错误可能带正文；改为 `t.Errorf` 标记失败并用结构化脱敏错误摘要。不重跑真实账号实验；已编译探针并确认未设置确认变量时 SKIP。
- 修正过期 V3 授权状态及 `last_refresh` 的未经证实归因；该观察仍为未知原因，不作为无风险结论。log-analyzer 的 `allowedFields`/`summaryFields` 只处理顶层字段、不展开 `payload_summary`，因此没有错误地向其中添加嵌套摘要键。
- 修复后验证：`go test ./internal/backend/agent/model ./internal/subscriptionauth -count=1` PASS（6.205s / 1.471s）；`go test ./internal/backend/forwarder -count=1` PASS（72.465s）；定向 `go test -race ./internal/backend/agent/model -run 'CodexAffinity|ManagedCodex' -count=1` PASS（1.695s）；`go vet ./internal/backend/agent/model ./internal/backend/forwarder` PASS；`go test -tags manualcacheab ./internal/backend/agent/model -run '^TestManualCodexCacheAB$' -count=1 -v` 编译成功、SKIP（未授权触发新请求）。
- 当前能力：契约和脱敏观测具备本机测试证据，真实上游实验得到有限样本负结果；未证实缓存收益，默认 control 不变。保留 test gap（跨平台、更多账号/模型/时段样本）与 data gap（`last_refresh` 零值成因），整体仍为 `verified-partial`。

### Cursor 3.29.15 BidiAppend 二进制载荷修复与 404 分析（2026-11-12）

负责人：主会话。基线 `2849e49`；用户授权创建并使用 `fix/bidi-append-binary-encoding-3.29.15`，随后明确授权本机应用维护窗口。未 commit/push、未修改发布版本、未发布安装包。

**根因与最小修复**：客户端 3.29.15 默认通过 BidiAppendRequest 的 field 4 `data_binary` 发送 AgentClientMessage，旧 forwarder 仅读 field 1 `data` hex，因此把合法请求当作空消息并返回 400 `unsupported client message kind`。现通过 `ReadAppendPayload` 统一非空 binary 优先、否则 hex 的规则，并让路由分流、forwarder、调试器消费同一字节解码入口。未改 protobuf 字段、选模、工具执行或会话格式；诊断增加 `payload_source`/长度，不增加未知二进制原始抓包。

**测试证据**（本会话此前执行，非收口时重跑）：

- `go test ./internal/backend/forwarder -run TestBidiAppendAcceptsBinaryPayload -count=1`：原实现明确 RED，报 `invalid_argument: unsupported client message kind:`；修复后通过（0.526s），模拟 provider 收到正确模型请求。
- `go test ./internal/backend/agent/protocol ./internal/backend/server/upstream -count=1`：通过（0.329s/0.452s），覆盖 binary 优先、旧 hex、空值、非法 hex 和二进制路由。
- `go test ./internal/backend -run TestGatewayDuoHostGzipUnaryWire -count=1 -v`：四个子场景 plainLocalBYOK/gzipLocalBYOK/binaryPayloadLocalBYOK/gzipOfficialAndAuto 全通过（16.173s）。其中模拟客户端未 ACK 检查点，出现预期的 blob writes timed out 日志；此测试不证明真实检查点持久化完整性。
- `go test ./cursor-proxy-debugger -count=1`：通过（0.417s）。中途 build 曾因重构后遗留未使用 import 失败，已删除该 import；后续候选构建并成功运行，不将中途失败写为通过。2026-11-12 补充 `TestDecodeBidiAppendHexPayload`，与二进制用例并列断言 `agent_client_kind`/`request_id`，再次通过（0.574s），锁定调试器对旧 hex 与 3.29.15 binary 两种载荷的一致性。

**兼容性结论（含证据层级）**：

- 旧 hex 路径：修改前 `DecodeAgentClientMessage` 与现 `ReadAppendPayload` 的 hex 分支逐字同义（去空白、空值返回空消息、非法 hex 错误文本、protobuf 解码后标签一致）。`Host` 合约的 `plainLocalBYOK`/`gzipLocalBYOK` 即 hex 载荷且通过，协议包 `TestReadAppendPayloadHex` 通过。因此 3.29.15 之前版本与 3.29.15 在 `bidi_append_binary_encoding_disabled` 打开时的上行编码都兼容。
- 3.29.15 默认 binary：`TestBidiAppendAcceptsBinaryPayload`、`TestParseBidiAppendRoutingFromBinaryPayload`、`binaryPayloadLocalBYOK` 及真实维护窗口会话通过。
- 两者同时出现时新规则以 `data_binary` 为准（修改前路由层临时 fallback 以 hex 为准）；3.29.15 客户端按开关二选一发送，不双发，当前无实际输入触发该差异，规则已写入系统架构 §D2.2。
- 未验证：更早版本实机、后续版本改字段或信封结构。旧版本实机回归未执行（本机已升级），属 test/env gap，不由合成兼容性外推。

**维护与真实入口证据**：`/tmp/cursor-byok-maintenance/` 保留旧应用 `cursor-byok.app.backup/`、旧二进制 `cursor-byok-1.80.0.bin` 及候选 `cursor-byok-candidate`。候选以临时 HOME/28080/28090 独立 CLI 启动时立即退出，未成为有效预验收；随后在已授权维护窗口内备份、替换、重新签名并启动本机应用。签名会改变二进制哈希，不把重签后的哈希差异误当载荷变更。用户确认 Cursor 3.29.15 两次普通回答正常，并主动执行“文件变动检查”。运行证据位于 `~/.cursor-local-assistant-v2/logs/traces/20261112T113226.998548000Z-ff1cf2b79b30/events.jsonl`：13:02:00Z 附近工具消息及控制消息被接受，`inbound_intent_dispatched` 包含 `exec_result`/`exec_control`；provider 完成记录与后续模型输出证明工具回传后继续生成。用户界面反馈与日志联合支持已观察路径恢复，不外推所有 Agent 能力。

**三个 404 的根因（只读分析，未修复）**：

- `DashboardService/GetEffectiveUserPlugins`：`host.go:1034` 的早期空响应 mock 后，又在 `host.go:1118` 注册相同 POST 控制面路由；后注册覆盖前者。控制面未登录时调用默认 `http.NotFound`（`host.go:1273–1284,1304–1323`）。当前运行 trace 中该 route 的 28 个 request_finished 全为 `execution_target=local_runtime,status_code=404`，不是官网返回 404。
- `MCPRegistryService/GetKnownServers`：仅有控制面注册（`host.go:1131`），相同未登录兜底。当前 trace 中 8 个后端完成事件全部为 local_runtime/404。这里的未登录是 cursor-byok 控制面账号状态，不等于 Cursor 客户端自身未登录。
- `AnalyticsService/Batch`：Analytics 只注册 BootstrapStatsig/GetFirstWindowStatsigDecision/SubmitLogs/TrackEvents（`host.go:826–856`），没有 Batch；因此后端路由层返回 404，没有对应已命名 handler 的完成事件。
- MITM 的 `host/target_host=api2.cursor.sh` 代表原始请求目的地，`action=backend_forward` 仅证明送到了本地后端，不能证明后端继续请求官网。插件/MCP 的 backend local_runtime 事件才是区分来源的证据。旧 Cursor 3.15.19 的 2026-11-10 日志已有三类同型 404（插件9、注册表8、Batch16），故不是 3.29.15 新引入，也不是本次 binary 修复造成。

**建议与边界**：插件/MCP 属控制面能力，不与 Bidi 消息修复混做；未登录时返回空列表还是显式不可用须按产品语义确认，不能以任意 mock 200 假装真实插件/注册表功能可用。Batch 为遥测，不建议为消红字将其自动转发官网；若确认本地丢弃策略，应先核实响应契约再做最小无操作响应。协议提取器对新 `static $(){return["TypeName|..."]}` 格式尚不可用，直接运行现有 sync:proto 会覆盖产物，未执行全量覆盖生成。未来提取器适配和版本基线记录需单独确认范围。

**四类运行时操作验收（2026-11-12，13:25:42–13:26:24Z）**：用户完成取消、恢复、子任务及其他消息类型操作后，主控只读核对。**证据源说明**：13:26 发生日志轮转，trace `events.jsonl` 仅剩 sequence 4864 起的分片，13:02–13:26 的事件与旧 app 分片已被配额回收删除（当前 app 仅存 000012，manifest 记录 dropped_events=166）。因此改用会话级 `history/<conversation>/debug/{bidi,runtime,provider,runsse}` 记录；这些文件保留了同一窗口的判据。该现象是日志回收的实测样本，后续实机验收应在操作后立即快照或直接读会话级记录。

- **取消（2 次）**：父会话 `a731bce7` 的 `5c77a76e` 于 13:25:45、`e2ba40b0` 于 13:26:02 各收到 `cancel_action`；对应 `provider_stream_finished=canceled`、`model_call_final=canceled`（close_cause=context_canceled，downstream_published=false，chunk_count=0）。取消被正确识别且未向客户端发布残留输出。
- **恢复（2 次）**：同 conversation 内先后新增 run_request `e2ba40b0`（13:25:49）与 `0418f830`（13:26:08），分别于 13:25:55（4 chunks、1 个完成工具）和 13:26:24（10 chunks）成功；工具结果经 `exec_client_message` 回到同一 request。证明取消后同会话可继续模型回合，工具结果可进入下一回合。
- **子任务（1 次）**：13:25:54.907 `subagent_dispatched`，tool=Task、exec_kind=subagent、parent_conversation=a731bce7、parent_model_call=2fc2ef9c、parent_tool_call=tc_92611、subagent_run=f8c76686；子会话 `847ce190` 于 13:25:55 起跑，3 次 model_call（0/33/411 chunks，前两次各完成 1 个工具），上行 25 条全部 accepted。边界：日志没有把 `847ce190` 与 `f8c76686` 显式绑定的字段，父子关联依据时间线、模型差异与执行特征；父侧 Task 结果与 tool_call_id 的逐字段绑定未核对。
- **其他消息类型**：`run_request`、`conversation_action`（cancel）、`client_heartbeat`、`exec_client_message`、`exec_client_control_message`、`kv_client_message` 均 accepted；父会话 65 条、子会话 25 条 `payload_source=binary`，无 `decode_error`/`intent_error`。未观察到 `prewarm_request`、`interaction_response`、`resume_action`；本次“恢复”由新 run_request 实现。

结论：四类操作在 3.29.15 binary 路径下均可识别并走通，`delivery_status=verified-partial`；prewarm/interaction_response 未在样本出现，父子显式绑定与上下文内容级无损未逐项核对。

当前能力：本机普通回答、工具回传及续答、取消、同会话恢复与子任务派发已接通；覆盖：上述真实样本及相关合成合约；验收：`delivery_status=verified-partial`。剩余 feature gap=新格式提取器；test/env gap=prewarm/interaction_response、跨平台及后续版本未实机验收；product-decision gap=控制面 404 的修复策略未批准。无需为继续分析重启当前服务。

### 三项正确性修复（2026-10-27；本地验证收口，verified-partial）

整合负责人：主会话。基线 `main@b3f8ec7`；用户批准的最小合同已保留于系统架构 §20 `DESIGN-CORRECTNESS-REPAIR-20261026`（锚点保持稳定，实施记录日期采用用户指定的 2026-10-27）。本轮不提交、推送、部署、安装或操作真实 Cursor 会话；updater 安装机制仍单独待设计。

**根因与修复链路**

- 导入历史所有条目可共用 TurnSeq=0，候选构造仅保留第一条 user，导致后续用户约束在进入摘要模型前已丢失。现在按遍历位置将后续非空用户片段写入既有 Steps，保留重复实例及前置 assistant/已有摘要顺序；不改历史编号、持久格式、片段截断和预算。导入→HTTP 溢出恢复→摘要请求/本地 fallback→正式追加提交→第二次 run 续接的测试覆盖短历史；不承诺任意长历史无损压缩。
- MCP 公共解析器和 direct MCP 重写分别吞掉 JSON/类型错误。公共解析明确返回字段类别错误；direct MCP 解析失败走既有预派发失败收口，保留原 invocation。两入口均无 MCP 执行消息、无新增 pending、一次工具结果/完成事件，纠正为合法参数后可正常派发。错误文本不含输入标记；既有历史中的 arguments 字段没有借此删除。空值、对象、字符串对象和 args 优先级合同保持不变（direct 不额外支持字符串对象）。
- Gateway 实例增加独立 request context；正常 drain 后释放，超时 cancel+Close。监听切换一旦旧实例 Shutdown 超时，旧/候选 listener 均关闭并呈现停止态，可显式重启；成功/重复停止清旧错，client 在返回错误前发布最终状态。随机回环 HTTP 的正常/超时/切换/重启及 client 错误事件验证已通过，主控核对最终日志及补充测试后整合。

**已获得的本地证据**

统一工具链：`go version go1.26.1 darwin/arm64`。Context7 工具当前不可用，本轮未查询，也未新增第三方 API 用法。统一环境：临时 HOME，`GOCACHE=/Users/yaogj/Library/Caches/go-build GOPATH=/Users/yaogj/go GOPROXY=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly`；仅 httptest/随机回环端口和既有缓存，不调用真实模型/MCP。主控执行：

- `go test ./internal/backend/agent/core ./internal/backend/agent/bridge/exec ./internal/backend/forwarder -count=1`：退出 0，三个包通过（forwarder 69.852s）。
- `go test -race ./internal/backend/agent/core ./internal/backend/agent/bridge/exec ./internal/backend/forwarder -run 'TestDecodeMCP|TestOpenMCP|TestMCPInvalid|TestImportedHistoryCompaction|TestPrepareCompactionSummaryFrozenPrefixFallsBackWithoutTrim|TestApplyCompactionPlanRejectsOverBudgetWithoutPersisting' -count=1`：退出 0，含新增 MCP 纠正后正常执行和导入摘要 HTTP 链。
- `go test ./internal/backend/forwarder -run '^TestDirectMCPPreservesEmptyAndObjectArguments$' -count=1`：退出 0，direct 零长度/null/空对象/正常对象透传通过。
- `go vet ./internal/backend/agent/core ./internal/backend/agent/bridge/exec ./internal/backend/forwarder ./internal/gateway ./internal/client`：未输出诊断；同一 shell 后续 diff 检查首次发现设计文档末尾空行，已移除并单独重跑 `git diff --check` 退出 0。
- 摘要 HTTP 集成的旧产品 overlay RED：`go test -overlay=/tmp/cbyok-correctness-20261026/summary-red-overlay/overlay.json ./internal/backend/forwarder -run '^TestImportedHistoryCompactionThroughHTTP$' -count=1 -v` 退出 1，三个场景均确认历史标记丢失/乱序；工作区产品代码未回退。修复后新增集成、既有预算/取消/同回合 HTTP 四场景定向回归退出 0（45.050s），相关 race 退出 0（4.974s），证据 `summary-http-red.log`、`summary-regression.log`、`summary-race.log`。
- RED 记录：摘要遗漏及 core 非法参数原先被接受均已复现；MCP 入口测试首次因夹具未设置 execBridge panic（非有效语义 RED），补齐真实桥后 direct 五种非法输入均出现执行消息；修复后通过。首次错误泄漏断言误把历史 arguments 与错误文本合并检查，已改为仅检查 result_text，未通过删除历史掩盖问题。
- 临时日志索引：`/tmp/cbyok-correctness-20261026/{summary-red,mcp-red,mcp-entry-red,affected-test,targeted-race}.log`；路径沿用早期名称，不表示当前日期，也不作为持久证据唯一载体。

**Gateway 验证证据（已整合）**：子任务日志目录 `/tmp/gateway-c-evidence.OgUvTn`；所有日志记录命令、环境及退出码。主控核对最终 race 日志、旧 Serve 身份隔离及 client Stop 超时测试源码。后续测试 PATH 前置该目录 `bin`，`scutil` 仅输出空 dictionary，不读取系统设置。

- 七项语义 RED→GREEN：Stop 超时未取消（Chat/Responses）、热换超时假运行、成功 Stop 残留错误、异常 Serve 未取消、nil Gateway Stop 残留错误、bind 失败未发布事件、缺 token 的错误状态未记录，分别有对应 `red-*` / `green-*` 日志。编译时共享编辑的 fmt unused、client 超时夹具缺 tooltipData 均是测试/编译失败，不算产品 RED。
- gateway 定向正常/超时/绑定/重启/并发及 Chat/Responses 协议测试退出 0（`gateway-regression.log`）；client 启停/配置监听/失败状态/快照定向测试退出 0（`client-regression.log`）。补充真实五秒 `TestStopGatewayTimeoutEmitsFinalStateAndRepeatedStopClearsError` 与 `TestGatewayDelayedOldServeExitDoesNotClearReplacement` 各退出 0。
- 最终 `go test -race ./internal/gateway ./internal/client -run '^Test(Gateway(GracefulDrainCompletesRequests|BindFailureKeepsOldListenerAvailable|ReplaceTimeoutStopsBothListeners|UnexpectedServeExitCancelsOwnRequests|DelayedOldServeExitDoesNotClearReplacement|SuccessfulAndRepeatedStopClearError|ConcurrentStartStop|StopTimeoutCancelsRequest|StartMissingTokenRecordsError|StartRestartClosesPreviousListener|CancelStopsStream|ChatNonStreamAndStream|ResponsesStreamsTextToolsUsageAndCompleted|ConfigListenerFailurePublishesStateAndRecovers)|StartAndStopGatewayWithoutCursorRuntime|StartGatewayRequiresEnabledConfig|StartGatewayBindFailureEmitsFinalState|ReconcileGatewayStartFailureDoesNotSetCursorError|StopGatewayBestEffortClearsErrorWithoutCursorRollback|StopGatewayBestEffortWithNilGateway|StopGatewayTimeoutEmitsFinalStateAndRepeatedStopClearsError|GetStateSnapshotsGatewayWithoutDataRace)$' -count=1 -timeout=90s` 退出 0：gateway 6.625s、client 6.852s，无 race。macOS linker 有对象 14.0/target 11.0 警告，非测试失败。
- `go vet ./internal/gateway ./internal/client` 及四文件 gofmt、范围内 `git diff --check` 均退出 0。未启动真实 CLI 或固定 18080/18090/18091 服务，也未跑无关全仓测试。

**独立复核发现及处置（已完成）**：只读复核发现 direct MCP 拒绝分支位于 ToolInvocationCount 增加之前，actor 在 finishReason=stop 时可能直接结束而不自动续接。主控核对 actor 的 hadToolInvocation 判定确认，新增正式 provider done→fake provider 下一请求→纠正派发回归得到语义 RED（status=completed calls=1），先把每次 invocation 计数前移且只一次。第二次请求的强断言又发现失败结果未回放：direct 工具名不被 started 构造识别，孤立结果被 projector 省略。现在仅在已匹配 direct MCP 的解析失败分支构造 MCP 调用历史/展示身份，复用现有 completePreDispatchToolError；不改通用 projector，不改原 invocation/CallID/原始参数，不生成 Exec 或 pending。修复后正式自动续接测试通过，下一请求实际收到失败结果，纠正调用恰好派发一次。新增约十余行得到独立只读复核，无新增阻断。Gateway 的旧 Serve 异常迟到与 client Stop 超时失败事件也已补证。

最终补丁后验证：隔离 HOME，PATH 前置 `/tmp/mcp-resume-review.r4aCsq/bin` 的空 scutil 替身；`go test ./internal/backend/forwarder -run '^TestDirectMCPInvalidArgumentsAutomaticallyResumeProvider$' -count=1 -timeout=45s` 退出 0。随后 `go test -race ./internal/backend/forwarder -run 'TestDirectMCP|TestMCPInvalid|TestUnknownToolInvocationRecordsFailedResultWithoutPendingOrFailedStream|TestImportedHistoryCompaction' -count=1 -timeout=90s` 首次失败于夹具过早读取事件（pending 已建立但派发事件尚未发布），未发现 race；改为等待可观察派发事件再断言，原错误/次数断言未放宽。最终同命令退出 0（5.646s，`mcp-final-race-retry.log`）；首次失败保留 `mcp-final-race.log`。最终产品补丁后 `go vet ./internal/backend/forwarder` 退出 0；gofmt 与全工作区 `git diff --check` 退出 0。早期三个后端包全量证据不冒充最终补丁后的全量重跑，最终只按新风险做上述定向复验。

**隔离偏差与剩余边界**：子任务发现前几次 client 状态测试隐式经 netproxy 执行 `scutil --proxy`；主控检查 `summary-http-red.log` 也确认摘要 HTTP 测试出现 system proxy 描述，因此该偏差涵盖早期 forwarder/client 测试，不仅 client。只读系统代理描述，未修改系统设置；测试目标为回环服务，未进行真实供应商调用。后续使用临时 PATH 替身隔离，不能声称前几次完全没有读取系统设置。独立复核、三项实现、相关本地验证及文档收口已完成；真实 Cursor/Wails、外部模型/MCP与跨平台实机未授权验收（env / permission-secret gap）。能力已接入本地正式内部链路；覆盖范围为上述合成数据、模拟上游与随机回环场景，非所有真实会话或生产覆盖；最终 `delivery_status=verified-partial`，不将本地源码/测试通过说成已部署。未提交、推送、部署或安装。更新安装机制未设计完成，也未改动；真实验收和该独立设计不随本轮自动获准。

### 1.90.0 → 1.90.1 提交、三平台构建与 Release 发布（2026-11-12 至 2026-11-13；以 1.90.1 发布）

整合负责人：主会话。用户指令 `/ship --push --release` 后确认“升级到 1.90.0，打 tag，发布”。工作区在 `/ship` 开始时无未提交改动，`main` 领先 `origin/main` 3 个提交（`373f069` Bidi 二进制载荷修复、`166da8a` 记录、`e299e68` 合并提交）；由于 `build/config.yml` 仍为 1.80.0 且 `v1.80.0` 本地与远端均已存在，无法对当前 `HEAD` 直接发布，改为新增版本提交后发布。

版本事实源与同步：`build/config.yml` 的 `info.version` 由 1.80.0 升至 1.90.0，执行 `wails3 task common:update:build-assets` 同步 `build/darwin/Info.plist`、`build/darwin/Info.dev.plist`、`build/linux/nfpm/nfpm.yaml`、`build/windows/info.json`、`build/windows/nsis/wails_tools.nsh`、`build/windows/wails.exe.manifest`，共 7 个文件、10 行变更，`build/` 内无 1.80.0 残留。`release-notes.md` 按 v1.90.0 重写，内容来自 `373f069` 的提交说明与本文档同名修复记录，未新增未验证结论。

验证边界：本轮改动仅版本元数据与发布说明，未传 `--build`，因此未执行本机编译、打包或会隐式触发编译的检查（不冒充 `task build` 成功）；依赖静态核对与 `git diff --check`。Windows/Linux/macOS 安装包由 tag 触发的远端 CI 构建。

首次发布结果：提交 `7e2d5df` 推送 main 后打注释 tag `v1.90.0` 并推送。tag 触发的 run `43341353279` 中 macOS job 在启动前即被取消，check-run 注释为 `The configuration 'macos-14-arm64-us-default' is not supported`；GitHub 当前托管的 macOS 标准标签为 `macos-15`/`macos-26`/`macos-latest` 等，`macos-14` 已不在支持列表。`release` job 依赖 macOS job，因此 `v1.90.0` 未生成 Release，`gh release view v1.90.0` 返回 not found。同一提交的 main push run `43341341674` 出现相同 macOS 取消。

处置（用户确认）：`.github/workflows/build.yml` 的 macOS job 由 `runs-on: macos-14` 改为 `macos-15`（同为 arm64 标准镜像，amd64 产物仍由同一 runner 交叉构建）；版本升至 1.90.1 并同步七处平台元数据，`release-notes.md` 标题改为 v1.90.1 并说明重发原因。`v1.90.0` 标签保持不可变、不删除也不移动，仅无对应 Release。

最终结果：提交 `33c76c3` 推送 main 后打注释 tag `v1.90.1` 并推送。tag 触发的 run `43341636613` 四个 job（macOS/Windows/Linux 安装包与发布 GitHub Release）全部成功，macOS job 在 `macos-15` 上正常完成（01:01:10Z 启动、约 20 分钟）。Release `v1.90.1` 正式发布（非草稿、非预发布，2026-11-13T01:21:14Z），共 10 个资产：macOS arm64/amd64 的 DMG 与 tar.gz、Windows zip 与 `-installer.exe`、Linux tar.gz/deb/rpm 及 `update.json`（`version=1.90.1`，发布说明取自仓库 `release-notes.md`）。本机仍未安装该版本包，实机安装验收未执行。

### 1.79.0 提交、三平台构建与 Release 发布（2026-10-26；已发布）

整合负责人：主会话。用户指令 `/ship minor --build --push --release`：同一回合重复自动压缩加固按 minor 规则从 1.78.0 升至 1.79.0（`build/config.yml`），同步七处平台元数据（`wails3 task common:update:build-assets`）与 `release-notes.md`。macOS 宿主平台 `task build` 成功（`bin/macos-arm64.dmg` 注入 1.79.0），`release:notes` 生成与 `git diff --check` 通过；Windows/Linux 未本机编译，由远端 CI 构建。提交 `cfecad4`（25 文件，+2905/-71）推送 main 后打注释 tag `v1.79.0` 并推送。

tag 触发的 run `40255418051` 首次 macOS job 在 amd64 DMG 生成时 `hdiutil: create failed - Resource busy`（arm64 DMG 数秒前刚成功，属 GitHub macOS runner 瞬态磁盘映像竞争，非代码问题；Windows/Linux 首次即过）。`gh run rerun --failed` 重跑该 job 后四个 job（macOS/Windows/Linux 安装包、发布 GitHub Release）全部成功，Release `v1.79.0` 正式发布（非草稿，2026-10-26T02:01:42Z），含 10 个资产：macOS arm64/amd64 DMG 与 tar.gz、Windows zip 与 installer.exe、Linux tar.gz/deb/rpm 及 update.json。main push 的 run `40255376105` 同步完成三平台构建。实机候选安装验收仍待另行授权（`same-turn-installed-acceptance`）。

### 同一用户回合重复自动压缩（2026-10-24；默认路径本地验证完成；原生固定输入域 2026-11-15 解阻）

整合负责人：主会话。源码基线 `7f4ae85`，当前为未提交工作树。本轮仅修改本地源码、测试和记录；不安装、打包、重启、提交或推送，不修改真实配置、原始日志和会话。计划为用户批准的 `同回合重复压缩修复_78487422.plan.md`；活动状态以 `task/todo.md` 为准。

**根因与实现**

- 当前回合输入曾同时充当连续执行尾的起点，首次摘要后同回合新增工具记录无法再次进入冻结前缀；扩大窗口或新发“继续”只能延迟/绕开，不是根治。输入预算公式保持不变：270000窗口对应243000输入预算，未将最大输出留空认定为根因。
- 新增可选版本化布局，分别记录冻结覆盖区间、尾段起点、来源身份摘要和独立保留输入引用。用户消息、请求上下文及持久提示上下文按真实条目身份原样保留；近期工具批次及同批文本/推理载体保持完整，当前回合未完成或身份不完整的工具不能被跨越。旧摘要缺省新字段仍按旧规则读取，不迁移；新版损坏、缺字段/null、未知版本及引用失配明确拒绝，不猜测降级。
- 压缩仅追加摘要，原始工具/用户历史不改写。保存及替换历史的重新编号使用逐项对应映射，保全引用和来源校验。提交前走与真实发送相同的保护后编译口径，校验预算及正常自动压缩缩减；手动摘要仍可在预算内生成比短历史更长的摘要。落盘锁内重新检查冻结来源，取消及迟到结果不提交/复活请求，上游一次溢出恢复上限不变。
- 基础采集增加 `compaction_planned`、`compaction_applied`、`compaction_blocked`，区分摘要生成和实际提交；包含压缩序号、冻结范围、预算及估算值、输入/尾段占用和固定原因枚举。生产采集及独立分析器保留安全 token 计数，不输出输入、摘要、工具正文或凭据。

**评审发现、修复及明确限制**

- 独立评审曾发现 no-shrink 使用未经过工具保护的估算而误拒既有本地回退、旧回合工具缺身份/未完成锁住未来边界、短历史手动摘要被自动 no-shrink 误拒；均补永久回归并修正。模型调用文本/推理与工具的整体边界也有回归。
- 最终独立评审又确认 `prompt_context` 在归档后丢失且因原始历史去重不再派生，现纳入独立保留输入。永久回归覆盖4轮压缩、保存重读及每条命令/提醒恰好一次。
- **原生独立检查点写出部分停止实施，整体计划未全部完成。** 早期原生活动视图回读通过，不能证明归档历史展开无损：同一固定输入既进入摘要归档又进入 ROOT（活动根消息），外部展开会重复。现有原生格式仅有有序归档消息及尾部计数，不能表达任意位置输入的“已归档但仍活动”身份；过滤输入会丢顺序，改计数或移除活动输入都不满足合同。
- 按批准计划阶段3的停止条件，新版布局含非空固定引用时，两个原生入口均返回 `native checkpoint: compaction pinned inputs not supported`，在生成投影前拒绝并保全会话。不删输入、不伪造计数、不静默回退；默认检查点不经过该门禁且仍可恢复输入。旧格式与固定引用为空的新版原生写出继续支持；大工具结果原文及保存重读的正向回归保留。默认 writer 从未全局切换为原生写出。
- 最后独立窄复核确认提示上下文修复、原生门禁覆盖和默认路径隔离有效；没有把暂时拒绝这一新域写成“原生无损支持已完成”。后续需重新完成该数据域的表示设计及批准，再恢复原生写出；真实 Cursor 验收仍单独待授权。

**隔离验证与证据**

证据目录 `/tmp/cbyok-same-turn.H2wUSX`，指针 `/tmp/cbyok-same-turn-current`。测试使用隔离 HOME、保留原 GOPATH/GOCACHE、`GOPROXY=off`，仅连接本地模拟上游；无前端改动，未重复前端构建。

- `red.log`：永久 `TestSameTurnCompactionRepeatedBudget` 在原实现下失败，50000窗口估算44857/预算40000，270000窗口估算250732/预算243000；均为首次摘要之后同回合再次压缩无计划。当前同回合四轮、270000配置及小窗口回归通过；三次是测试下限，不是运行上限。
- `final-current-targeted.log`：最后一轮评审前定向回归通过（42.344s），含正式 HTTP 单请求4次压缩及第二/第三次摘要故障分支。HTTP 测试走正式 `handleRunIntent`、默认编译器、真实 Responses HTTP 适配器、本地模拟上游和正常工具结果入口；不换请求、不新发用户消息、不伪造 usage、不手改摘要后状态，断言工具仅执行一次、输入完整且唯一、覆盖持续推进及旧结果不回流。该早期日志不替代下述最后补丁后的全量结果。
- `final-review-red.log` 是新增测试先误用了方法名造成的构建失败，不算语义复现；修正夹具后 `final-review-semantic-red.log` 明确复现提示上下文遗漏与原生重复未阻止两个语义失败。修复后 `final-review-green.log` 布局、4轮持久化、默认检查点、原生拒绝和空固定引用原生未裁剪结果等用例全部通过（0.763s）。
- 最后产品/测试源码修改后的 `go test ./... -count=1 -timeout=300s`：`final-root-after-review.log` 显示36个测试包全部通过，其中 forwarder 70.205s；保留既有macOS目标版本链接warning，不代表旧系统实测。此前 `forwarder-full.log` 及中间持久化调试失败保留，不改写为通过。
- `go vet ./internal/backend/forwarder ./internal/backend/agent/model ./internal/backend ./internal/observability` 及独立分析器 `go vet ./internal/sanitize` 通过；`final-vet.log`、`final-analyzer-vet.log` 无错误输出，随后主会话同步复验得到 `FINAL_VET_VERIFIED`。
- 独立 `tools/log-analyzer` 的 `go test ./... -count=1 -timeout=120s`：`final-analyzer.log` 显示11个测试包全部通过，含基础字段导出及脱敏回归。
- 重复 race 首次 `go test -race ./internal/backend/forwarder ./internal/backend/agent/model -run 'Test.*(Compaction|SameTurn|Overflow)' -count=2 -timeout=240s` 在正式HTTP第4分支执行中达到整包上限，`final-race.log` 为超时失败，未报告数据竞争；不得当作通过。日志显示前三个分支持续推进至18次主调用，按实际夹具耗时原样延长 `-timeout=900s` 重跑，两包通过（forwarder 640.428s、model 1.356s），无数据竞争报告；`final-race-extended.exit` 为0，主会话成功等待并回收 `FINAL_RACE_EXIT=0`。未改测试语义或产品代码掩盖超时。
- 最后文档收口前 `gofmt -l`、`git diff --check` 及根模块/分析器通过包数核对成功，`FORMAT_DIFF_ROOT_ANALYZER_VERIFIED`；`final-source-sha256.txt` 对本轮Go源码/测试留存校验值，后续仅改任务及过程记录，源码再次比对一致。交付复核同时检查并发测试退出码、两包通过记录及任务中的原生设计阻塞，避免把默认路径验证写成整体完成。

**2026-10-25 完成情况复核与补修**

本次复核结论仍为“默认路径本地验证完成”，而不是“除实机外全部完成”。原生固定输入域的无损表示仍按阶段3停止在设计评审；默认检查点未切换。当前15个Go源码/测试改动均未提交，另有任务及过程记录修改；旧证据的源码哈希不覆盖以下新补丁。

- 新永久回归先复现输入保留策略校验缺口：自动摘要同时将 `preserve_current_turn_inputs` 关闭并清空引用，可静默遗漏当前输入。现新版布局校验保留策略；只有手动摘要、无独立引用时才允许不保留当前输入，自动摘要及缺少触发语义的损坏记录明确拒绝。
- 最后追加回归又复现外层版本标记显式为0或null、同时缺少布局时静默退回旧规则。现读取原始JSON对象判断键是否存在，只有两个新版键都缺省才按旧记录读取；显式损坏标记不视为旧格式。18种损坏变体覆盖模型重放、默认检查点、原生检查点拒绝，且失败不改写历史。
- 诊断原先把仍在连续尾段中的当前输入计入独立保留输入；现 `pinned_input_tokens` 仅统计布局实际引用且位于尾段之前的条目，`current_input_tokens` 单独统计全部当前输入，`tail_tokens` 维持连续尾口径。没有冻结布局时不伪报固定引用；超大当前输入原因同步使用 `current_input_exceeds_budget`。分析器白名单和脱敏测试同步更新。
- 独立只读复核覆盖最后的版本键校验、保留策略、投影/保存消费链和诊断分类，未发现新的阻断或旧记录/手动摘要回归；另独立运行损坏变体、旧新混用、并行批次、手动摘要及诊断定向测试通过。其结论不包含真实客户端验收，也不关闭原生设计阻塞。

本轮证据为 `/tmp/cbyok-completion-review.bCJ302`（指针 `/tmp/cbyok-completion-review-current`），继续使用隔离HOME、实际GOPATH/GOCACHE、`GOPROXY=off`，最终补验增加 `GOFLAGS=-mod=readonly`：

- `review-red.log` 保存保留策略和诊断两组语义失败；`version-marker-red.log` 保存版本0/null的语义失败。修复后的 `review-green.log` 及最终补验通过，不将RED改记为通过。
- 最后一轮源码修改后的 `root-final.log`、`analyzer-final.log`、`vet-final.log`、`race-final.log` 及各自 `.exit` 已逐项核验：退出码均0，根模块36个测试包、独立分析器11个测试包通过，受影响race通过（forwarder 48.755s）。根模块及分析器保留既有macOS链接目标版本warning，不代表旧系统兼容实测。所有本轮Go文件最后修改时间早于这四批最终日志；本次未默认重复全量测试。
- 主会话另在锁定当前源码后运行 `go test ./internal/backend/forwarder -run 'TestSameTurnLayout|TestCompactionDiagnostics|TestRecordCompactionDecision|TestSameTurnCompactionManualKeepsExistingBudgetContract|TestSameTurnCompactionDecisionProductionApply' -count=1 -timeout=120s`（0.699s）及分析器 `go test ./internal/sanitize -count=1 -timeout=120s`（0.332s），均通过，日志 `closeout-targeted.log`、`closeout-sanitize.log`。
- 当前源码再运行forwarder/model/backend/observability四包vet及分析器sanitize vet，均退出0；损坏布局、压缩诊断、记录脱敏和手动摘要的定向race通过（1.900s）。日志 `closeout-vet.log`、`closeout-analyzer-vet.log`、`closeout-race.log`；终态为 `CLOSEOUT_VET_RACE_PASS`。
- `completion-source-sha256.json` 锁定当前15个Go文件的SHA-256；记录收口后已再次比较哈希、核查gofmt与 `git diff --check`，全部通过，终态 `COMPLETION_REVIEW_CLOSEOUT_PASS` 保存在 `closeout-final.log`。前轮全链路重复race记录保留为此前覆盖，本轮仅对受影响校验及诊断补验，不冒称全链路重复race再次运行。

**2026-11-15 原生固定输入表示复核与解阻**

用户要求继续第二阶段第二项；按“恢复该域须重新完成表示合同评审”先只读复核，再经用户批准后实现。

- **复核事实（Cursor 3.29.15 本机只读）**：工作台仍定义并解析 `agent.v1.ConversationSummaryArchive`（`summarized_messages`/`summary`/`window_tail`/`summary_message`）；转录导出按 `summary_archives` 次序拼接 `summarized_messages`，再追加 ROOT 中非 system、非 isSummary 消息，不去重且不读 `window_tail`；扩展侧不再解析归档内部。新 `aiserver.v1.ConversationSummary` 气泡 ID 字段客户端只定义不消费，本地条目无气泡 ID。据此确认原“归档与 ROOT 重复”成立，但“过滤输入必丢顺序”过严：归档子序列内部顺序与工具配对不受影响，丢的只是输入在前缀中的原始位置，而 ROOT 本就按摘要→固定输入→尾段重放。
- **合同**：用户批准系统设计 §19.3l——本地历史、布局与 `native_archive_source` 不变；原生归档 `summarized_messages` 仅排除布局 `PinnedInputs` 指向的条目，其他普通 CoreMessage 有序保留；活动输入只由 ROOT 承载；`window_tail=0`，来源计数按完整前缀核验。
- **实现**：移除 `validateAllLocalCompactionSources` 的固定输入拒绝门禁；`nativeCoreMessagesFromCanonicalPrefix` 增加排除集合并按完整前缀返回 CoreMessage 实例计数（排除项每条各计一条）；`localCompactionArchiveFromEntry`/`addLocalCompactionArchive` 改为按下标取摘要并携带布局固定引用；两个原生入口（`nativeCheckpointMessages`、`projectNativeCheckpointProjection`）共用同一校验与输出。默认 `ProjectCheckpointProjection` 未改。
- **证据**：新增回归 `TestSameTurnLayoutNativeCarriesPinnedInputsOnlyInRoot` 及四轮循环内校验，先 RED（`native checkpoint: compaction pinned inputs not supported`），实现后 GREEN；回归按工作台语义展开归档+ROOT，断言用户输入与 request_context 各恰一次、归档顺序保持、固定输入位于连续尾段之前、默认检查点与历史不变。`go test ./internal/backend/forwarder -count=1` 通过（73.4s）；`go test ./... -count=1` 全部通过；定向 race 通过（10.6s）；`go build ./...` 成功（保留既有 macOS 链接目标 warning）；受影响包 vet、gofmt、`git diff --check` 通过。
- **状态与缺口**：本切片 delivery_status=verified-partial；官方服务端展开语义未验证（data gap），默认 writer 仍未切换、未发布、未提交。已写记录字段合法，旧代码可读，但输入在前缀中的原始位置不能重建。

**交付与回滚**

默认运行路径及安全拒绝边界的本地验证已完成，交付为未提交源码与隔离证据；整体计划仍因原生固定输入表示设计而未全部完成，真实候选验收也未授权执行。源码回退应只撤销本轮差异，保留既有未提交工作；未对真实数据产生迁移或回滚操作。候选安装前须另行授权并备份，新版记录不能假定旧二进制可安全读取；回滚使用兼容版本或备份，不直接降级猜测读取，不通过扩大窗口掩盖错误。

### 1.78.0 提交、三平台构建与 Release 发布（2026-10-24；已发布）

整合负责人：主会话。用户要求 push 后同时发布；`/ship` 命令本身禁止创建 tag/Release，workflow 的发布 job 又只在 `v*` tag 上运行，因此 push `main` 仅产出编译产物。已在确认两点后补建 tag 发布。

- 提交 `e137d7f`（38 文件，+2183/−219）推送 `main`：run 40069807072 的 macOS/Windows/Linux 三个 job success，发布 job skipped。本地 `task build` 产出 `bin/macos-arm64.dmg`。
- 注释 tag `v1.78.0` 指向 `e137d7f`，推送后 run 40077097865 的四个 job（含“发布 GitHub Release”）全部 success。
- Release v1.78.0 已发布且非草稿/非预发布，共 10 个资产：macOS arm64/amd64 的 DMG 与 tar.gz、Windows zip 与 `-installer.exe`、Linux tar.gz/deb/rpm，以及 `update.json`（版本 1.78.0）。发布说明取自仓库 `release-notes.md`。
- 未验证范围：未安装已发布安装包，真实 Cursor 长会话的摘要后续接与满额清理实机验收仍待授权；本记录不把 CI 全绿提升为现场验收。

### 日志配额恢复与上下文压缩续接复核（2026-10-23；源码与本地链路已验证）

整合负责人：主会话。前轮起始工作树干净，本轮二次评审沿用前轮未提交改动；修改尚未提交或发布。用户导出只读，未操作真实服务和会话。最终桌面/实机验收仍待授权候选安装。以下前轮记录保留，当前补充修复与证据见本节末尾“二次评审”。

**现场证据与结论**

- `/Users/yaogj/Downloads/logs 3` 约 229 MiB，其中 diagnostics 162 MiB、traces 42 MiB、app 25 MiB。导出不是截图中完整的 2 GiB 现场，不能把导出大小当现场配额用量。
- app 中 63,096 条普通「链路事件」合计 25,542,991 字节，表明结构化事件又被投影成可读日志，重复占用同一预算。diagnostics 中 `tls_handshake_failed/client_unknown_ca` 104,102 条，为明确的重复网络噪声。基础 traces 还包含大量 `llm_response_chunk`、`send_message` 和双向帧。
- 原清理只处理 closed traces；当前 open 会话及应用/诊断历史占额时，删除 0 session / 0KB 可以反复出现。新实现保留当前写入路径、清理可回收历史，且在同一预算锁下与轮转同步；未知 schema、坏 manifest、链接目录/文件保守跳过或报错。
- 主 trace 同一会话在 UTC 03:06:00、03:14:08、03:14:34 三次模型调用出现 HTTP 400 并结束。本轮没有重新访问真实上游，导出仍缺具体400错误体；本文件历史调查已记录 sol 拒绝 `reasoning.effort=none` 的最小真实对照。当前代码已有摘要最低合法等级 `low` 修复，本轮通过真实适配器+模拟HTTP上游重新验证，不将历史实验冒充本轮真实回放。

**实施与安全边界**

- 基础模式省略逐块/逐帧/心跳记录；普通链路 info 不再写两份。核心请求结束、模型摘要/终态和告警错误仍保留。仅无会话/模型/工具关联的同类证书未知CA噪声按目标聚合；每30秒输出重复计数，正常关闭补写尾批，最多128个聚合键；完整模式不聚合。突发退出前尚未刷出的计数仍可能缺失，不能视为持久审计计数。
- events 超10 MiB轮转；预算内优先回收可清理历史，核心错误在普通分区不足时可封存当前分片后继续写，诊断分区仍独立。app只有单分片时也可在持锁关闭后回收自己的封存文件，避免「保留最新」使它永久停写。未知数据或物理磁盘耗尽仍可能阻止写入，状态不得伪报正常。
- 手动清理覆盖 closed traces、历史 app/diagnostics、已知 open traces 的封存片段；当前 events/manifest及会话业务数据保留。旧版本遗留 open 会话的未轮转 events 不自动强删；需要明确安全生命周期证据才可扩展。清理即使没有 traces 目录也能处理 app 历史。分析器补齐轮转分片读取，按既有时间/序号排序，拒绝 `events-index.jsonl` 等辅助名。
- 压缩新增独立 `compaction_summary_started/completed/failed/canceled` 记录，保留阶段、关联、耗时和HTTP状态，不记录输入、摘要或上游错误正文。新增同会话失败后继续的永久回归，验证新回合不继承失败/恢复一次性状态、摘要一次发布、工具不重复、摘要low后主回合恢复high；未通过吞掉400或无限重试规避问题。
- 清理提示与结果文本同步四语种，小于1KiB按字节显示，避免实际释放字节被四舍五入成0KB。

**本轮验证与适用条件**

- 已实际观察红→绿：分析器轮转历史缺失（只读到1/3条）、普通链路info重复写app、摘要生命周期记录缺失、无traces清理失效、链接目录误删、TLS噪声100条未聚合、目录和分片双重扣减配额、仅一个app分片永久配额阻塞。上述均为临时目录/模拟接口，未改原始材料。
- `go test ./... -count=1 -timeout=300s` 最终退出0，输出 `/tmp/cursor-byok-log-recovery-final-tests.log`。首次全量曾失败：关联测试在basic中要求持久化双向原始帧，与新的采集合同冲突；将该原始帧关联测试改用full，既有basic上下文关联测试保留，随后全量通过。旧失败记录为 `/tmp/cursor-byok-log-recovery-tests.log`，不抹去失败证据。
- 最后app/配额修改后 `go test -race ./internal/observability ./internal/logsink ./internal/logger -count=1 -timeout=120s` 通过；压缩/host未变实现的 `go test -race ./internal/backend/forwarder ./internal/backend -run 'TestCompaction|TestLogObservabilityEvent' -count=1 -timeout=180s` 通过。
- `go vet ./internal/observability ./internal/logsink ./internal/backend/forwarder ./internal/backend` 退出0；独立 `tools/log-analyzer` 模块 `go test ./... -count=1 -timeout=120s` 全部通过；`npm run build` 和 `npm run test:config-projection` 通过；`git diff --check` 通过。macOS链接目标版本、前端包尺寸和Node localstorage警告保留，不等于相应旧系统已实测。
- 初轮独立评审指出分片读取、未知格式保护、活跃文件保护与状态恢复缺口，已修正并补测；续接评审工具返回503，没有成功返回最终复审结论，不把其状态记为通过。主会话补查并修复配额双计数和单app分片阻塞，承担整合责任。

**二次评审：压缩中、压缩后及下一回合的恢复（2026-10-23）**

- 已确认前轮“400后继续”测试用 `Prewarm` 后手工设置运行状态，不能证明正常新回合入口。已删除该简化分支，保留 sol 参数兼容专项；用 `TestCompactionRecoveryThroughRunIntentHTTP` 经正式 `handleRunIntent`、默认编译器、真实 OpenAI HTTP 适配器和模拟上游完成六种双回合验证：摘要专用参数400、摘要流截断、摘要401、摘要未知400、摘要成功后主请求400、溢出恢复后再次溢出。每种都验证下一回合恢复、当前“继续”输入进入主请求、摘要只提交一次及已完成工具不丢失/不重复。客户端 hook/存储确认仍为测试替身，不能称真实 Cursor 验收。
- 修复冻结摘要输入超预算就直接终止的问题：改用已有本地摘要生成器，冻结前缀和归档边界不变，提交前仍重编译检查预算。不能通过裁掉未完成工具、当前输入或伪造摘要成功绕过。补 `TestCompactionLocalBudgetFallbackResumes`，明确断言不发超预算摘要请求、原回合续接成功。
- 摘要专用参数400（错误码及 reasoning/输出额度参数均命中白名单）、5xx及可恢复流截断允许使用本地历史生成替代摘要，不发布截断内容；增加 `compaction_summary_fallback` 降级记录，仅有原因枚举及关联元数据。真实适配器测试还发现错误体会先被整理成 message，原 `param` 丢失，已在 `HTTPStatusError` 保留白名单参数名而不保留任意原文。401/403、429、安全拒绝、未知400、本地错误及取消继续失败收口；普通主请求的副作用/重试保护不变。
- 修复所有语言都按四字符一个 token 的严重低估：ASCII不变，非ASCII按UTF-8字节作更保守估算。该值仍非模型精确分词，会使部分中文大输入提前压缩或拒绝；无法缩减的当前输入超窗口仍保留原历史并明确失败，不宣称任意长度都能恢复。压缩前用量不能直接当压缩后真实用量，一次溢出恢复上限不解除。
- 摘要开始前和结束后检查取消、终态及当前调用身份；新增 `TestCompactionInFlightCancelRejectsLateFallback`，在摘要执行中取消后返回503，验证迟到错误不能提交摘要、复活会话或发起主请求。降级诊断、错误分类边界及预算都有永久回归。
- 独立复核已成功返回，未发现候选新增的确定性阻断缺陷；指出的旧测试覆盖误导已替换，并补取消/重复溢出链路。关于无code/无param及422兼容错误，继续保守失败，未把缺少可信分类的错误扩大成允许回退；真实提供商差异仍待现场验收。关于basic过滤，已核查 `TestRecorderBasicSkipsHighFrequencyInfoKeepsCore` 保留生命周期，`TestAppLogQuotaReclaimsItsOnlySealedShard` 覆盖单分片恢复；这两项并非未覆盖的缺陷。独立复核未证明所有导入/客户端requestID行为，相关推测不作为已确认根因。

本轮执行证据（仅隔离本地/模拟HTTP）：

- `/tmp/cursor-byok-compaction-review-red.log`：新增参数400、503、流截断回退、非ASCII估算、冻结前缀预算回归先失败；修复后定向通过。`/tmp/cursor-byok-compaction-entry.log` 还捕获真实适配器丢失param导致回退未触发，修复元数据后通过。
- `go test ./... -count=1 -timeout=300s` 退出0：`/tmp/cursor-byok-review-final-all.log`。随后只缩小一个超预算测试夹具并新增“继续”输入断言，未再修改产品源码；受影响用例按下述重复race重新验证。
- `go test -race ./internal/backend/forwarder ./internal/backend/agent/model -run 'TestCompaction|TestPrepareCompaction|TestApplyCompaction|TestOverflow|TestBuildHTTPStatusError' -count=1 -timeout=180s` 退出0：`/tmp/cursor-byok-review-race-final.log`。首次race在超大hook夹具上超过测试助手5秒等待，未报告数据竞争；把夹具从50,000组缩至仍超预算的4,000组后通过，失败记录保留为 `/tmp/cursor-byok-review-race.log`。
- 最终入口、取消、本地预算回退和降级诊断四项再以 `go test -race ./internal/backend/forwarder -run 'TestCompactionRecoveryThroughRunIntentHTTP|TestCompactionLocalBudgetFallbackResumes|TestCompactionInFlightCancelRejectsLateFallback|TestCompactionSummaryFallbackRecordsSafeWarning' -count=2 -timeout=120s` 退出0：`/tmp/cursor-byok-review-final-entry-race.log`。
- 日志三包 `go test -race ./internal/observability ./internal/logsink ./internal/logger -count=1 -timeout=120s` 退出0：`/tmp/cursor-byok-review-log-race.log`；独立 `tools/log-analyzer` 目录 `go test ./... -count=1 -timeout=120s` 退出0：`/tmp/cursor-byok-review-analyzer.log`。
- `go vet ./internal/backend/forwarder ./internal/backend/agent/model ./internal/observability ./internal/logsink ./internal/backend`、`gofmt`与差异检查通过。前端本轮未变更，沿用前轮证据，不声称重跑构建。

下一步：获准后构建/安装本次候选，在用户真实 Cursor 长会话验证摘要后继续和满额清理；本轮没有部署、重启或发布，不能称现场已彻底验收。

### 解除上游关联、分支重构与版本重编号（2026-10-20；local-only，未推送）

**已完成本地分支重构、全仓版本重编号与上游署名清理；远程尚未同步。** 负责人：主会话。用户确认的边界：先在本地完成并验证，推送前再确认；删除原上游与中转镜像两个远程；版本按 `0.0.50` 之后统一改为 `1.x`（旧 tag 保留，另建 `v1.77.0`）；`cli` 保持 `0.0.49.6` 不参与新序列；删除作者入口与外部帮助链接；`LICENSE` 署名改为 `yaogjim`。

- **分支**：删除原上游镜像 `main`（原 `31e9f5c`），将 `noad`（原 `954b7ac`）改名为 `main`，再合并 `gateway@96a6d6a`。合并仅 `README.md` 一处内容冲突（下载入口文案），取 `gateway` 版本；`internal/backend/forwarder/subagent_store.go` 自动合并，已核对 `b61a4de` 的 Windows 目录 fsync 修复仍在。合并提交 `6f8e9c2`。
- **版本重编号**：`0.0.N.M`（N≥50）→ `1.N.M`，如 `0.0.51.0`→`1.51.0`、`0.0.77.0`→`1.77.0`；`0.0.49.x` 及更早保持不变。覆盖 `build/config.yml`、`build/darwin/Info.plist`、`build/darwin/Info.dev.plist`、`build/linux/nfpm/nfpm.yaml`、`build/windows/info.json`、`build/windows/nsis/wails_tools.nsh`、`build/windows/wails.exe.manifest`、`README.md`、`release-notes.md`、`releaselog/`（26 个文件改名）、`docs/**`、`task/todo.md`、`internal/updater/semver_test.go` 中的版本 fixture。`go run ./scripts/release version -config ./build/config.yml` 输出 `1.77.0`。
- **署名清理**：删除 `internal/bridge/window_author.go`（`GetFooterAuthorInfo`/`OpenFooterAuthorHome`），移除 `MainLayout.vue` 的作者入口、“使用教程”按钮及对应 handler/常量，清理 `clientApi.js` 的绑定导出，`LICENSE` 版权行改为 `Copyright (c) 2026 yaogjim`，updater 负向 fixture 改用中性外部仓库地址。`tab.leokun.cn`、`ads.leokun.cn` 属运行时中继/广告端点配置，不是仓库署名，未改动。
- **远程**：已删除原上游与中转镜像两个 remote，仅保留 `origin`（`https://github.com/yaogjim/cursor-byok`）。`main` 解除了对 `origin/noad` 的旧上游跟踪；因尚未推送，`origin/main`、`origin/noad`、`origin/HEAD` 仍是旧状态。
- **文档**：`README.md` 分支说明改为 `main`（主线）/`gateway`（开发）/`cli`，并注明不再跟踪上游；`docs/cursor_byok_upstream_merge_requirements.md` 标记为已停用，原上游地址替换为“已解除关联”；`prd_cursor_byok_工作决策基线.md`、`prd_cursor_byok_当前功能与上游差异.md`、`main_gateway_价值功能分析与迁移方案_20260907.md`、`task/todo.md` 中的上游仓库链接与作者标识一并移除。
- **历史记录口径**：本次按用户要求对文档中的 `0.0.50+` 版本号做了全局重编号，因此下方与历史发布记录中出现的 `v1.x` tag、`1.x` 版本号在重编号之前实际为 `v0.0.x`。涉及“已推送/已发布”的旧记录描述的是重编号前的真实操作，当前仓库尚未以新版本号推送或发布。
- **验证**：`go build ./...` 退出0；`go test ./... -count=1 -timeout=300s` 全部通过（36 个包 ok，0 FAIL，保留 macOS 目标版本链接 warning）；`go test ./internal/updater ./internal/bridge ./internal/backend` 通过；`gofmt` 无输出。前端未执行 `yarn build`（本轮改动仅删除 UI 入口，且未安装依赖）。**平台构建、GitHub 发布与远程同步均未执行，不得记为已发布。**
- **待办**：按用户确认后在推送窗口执行：删除 `origin/main`、推送新 `main`、删除 `origin/noad`、把 `origin/HEAD` 指向 `main`、同步 `gateway`/`cli`、推送 `v1.77.0` tag；并重新构建 `1.77.0` 安装包与 release 资产。

### 应用改名 cursor-byok 与 GitHub Actions 三平台构建（2026-10-22；local-only，未推送）

**应用名、构建产物名与文档已统一改为 `cursor-byok`，安装包改由 GitHub Actions 三平台自动构建；工作流尚未在 GitHub 上真实运行，远程未推送。** 负责人：主会话。用户要求：把 `Gateway-byok` 改为 `cursor-byok`（含构建应用名与各文档），push 后由 GitHub 自动构建 macOS/Windows/Linux 安装包，并一并修复在 GitHub 上构建可能失败的问题。

- **改名范围**：37 个文件中的 `Gateway-byok` 替换为 `cursor-byok`，包括 `build/config.yml`（companyName/productName/description/copyright/comments）、`build/darwin/Info.plist`、`build/darwin/Info.dev.plist`、`build/windows/info.json`、`build/windows/nsis/wails_tools.nsh`、`build/linux/nfpm/nfpm.yaml`、`Taskfile.yml` 的 `APP_NAME`、`internal/app/runner.go` 的 `appName`、`README.md`、`release-notes.md`、`releaselog/*.md`；`build/linux/desktop` 随 `git mv` 改名为 `build/linux/nfpm/cursor-byok.desktop`。改完执行 `wails3 task common:update:build-assets`，`git diff` 未产生额外差异，说明手工改名与 wails 生成结果一致。
- **历史记录口径**：`docs/process.md`、`task/todo.md`、`releaselog/1.57.0.md` 中记录旧版本真实文件系统路径（`/Applications/Gateway-byok.app`）与旧运行实例名的语句保持原样，不改写当时的验证证据；正文其余品牌表述按用户要求改名。
- **CI 工作流**：新增 `.github/workflows/build.yml`。push `main` / `gateway` / `v*` tag、PR 到 `main`、手工触发都会跑三平台：macOS（`macos-14`，arm64 与 amd64 的 DMG 与 updater tar.gz）、Windows（`windows-latest`，ZIP 与 NSIS 安装包）、Linux（`ubuntu-24.04`，updater tar.gz 与 deb/rpm）。tag 触发的第四个 job 汇总三平台产物、校验 tag 与 `build/config.yml` 版本一致、生成 `update.json` 后发布 Release；分支 push 只上传 Actions Artifacts。
- **CI 失败点修复**：`gen/` 与 `frontend/bindings` 未入库，干净检出必须先执行 `wails3 task common:generate:proto`，工作流已显式加入该步骤；`generate:bindings` 与三平台 `build:native` 不再依赖 `go:mod:tidy`（原先与 proto 生成并行执行，干净检出时 `gen/` 缺失会直接失败）；`generate:proto` 的 `-I /opt/homebrew/include` 改为按操作系统选择（Linux 用 `/usr/include`，Windows 不追加）；Linux job 安装 `libgtk-3-dev`、`libwebkit2gtk-4.1-dev`、`protobuf-compiler`、`nfpm`，并在构建前用 `common:update:build-assets` + `git diff --exit-code` 校验生成资产与 `build/config.yml` 一致；Windows job 安装 `nsis`、`zip`、`protoc`，`create:nsis:installer` 的 webview2 bootstrapper 改为文件已存在时跳过下载。
- **打包缺陷修复**：`build/linux/nfpm/nfpm.yaml` 原先引用不存在的 `build/linux/Gateway-byok.desktop` 与 `scripts/postinstall.sh`，版本与维护者硬编码（CI 无 `GIT_COMMITTER_NAME`）；现改为仓库根目录相对路径、`VERSION`/`ARCH` 由调用方注入、维护者固定、512×512 应用图标，并新增 `postinstall.sh` / `postremove.sh`。新增 `linux:package:installers`（一次编译产出 deb 与 rpm）、根任务 `release:build:linux:installers`、`release:build:macos:installers`、`release:build:windows:installer`、`release:verify:installers`，并把安装包纳入 `release:prepare:macos` / `:darwin` / `:linux`。
- **本地验证**：`go build ./...` 退出 0；`go test ./internal/updater ./internal/bridge ./internal/app` 通过；`wails3 task release:prepare:macos` 成功，产出 `cursor-byok-1.77.0-macos-arm64.dmg`（24,343,468 字节）、`cursor-byok-1.77.0-macos-amd64.dmg`（25,665,638 字节）与两个同名 tar.gz（21,309,616 / 22,363,677 字节），两个 DMG 均通过 `hdiutil verify`；arm64 包内二进制为 `Mach-O 64-bit executable arm64`，`Info.plist` 的 `CFBundleName`、`CFBundleExecutable` 与 `CFBundleShortVersionString` 分别为 `cursor-byok`、`cursor-byok`、`1.77.0`；`release:build:windows:amd64` 在 macOS 上交叉编译成功并产出 `cursor-byok-1.77.0-windows-amd64.zip`；`nfpm` 用桩二进制产出 deb/rpm，解包核对 deb 的 `Package`、`Version`、`Depends`、维护者与安装路径均正确。
- **未验证/受阻**：GitHub Actions 尚未真实运行（需要推送后观察）；Windows NSIS 安装包、Linux 真实二进制与 deb/rpm 的安装运行行为未在对应实机验证；本机无 Docker daemon，未执行 `release:build:linux:amd64`。
- **提交与分支状态**：`main` 的改名为 `6a0e370`，CI 触发条件收敛为 `739dc6d`；`gateway` 以合并提交 `398d50e` 同步同一批改动（并补齐其余上游署名清理），两条分支当前内容完全一致。`v1.77.0` 指向 `main@739dc6d`，尚未推送。
- **待办**：推送后在 Actions 页面确认首次三平台运行结果；按用户确认的顺序同步远程分支与 `v1.77.0` tag。远程同步已执行完毕，真实运行结果与后续修复见下一节。

### CI 三平台构建 Windows/Linux 失败分析与修复（2026-10-21 至 2026-10-22；已全绿并发布 v1.77.0）

**`main`、`gateway` 与 `v1.77.0` 的 GitHub Actions 运行已全部成功，`v1.77.0` Release 已发布 9 个安装包资产与 `update.json`。** 负责人：主会话。

- **第一次运行（run 39557893089，`main@5ec8065` 与 `v1.77.0` 同一 commit；`gateway@79dc686` 为 run 39557889110）**：macOS job（119082219572）成功；Linux job（119082219212）`nfpm package -p deb` 报 `matching "./build/linux/cursor-byok.desktop": file does not exist`；Windows job（119082219652）`windows:create:zip` 的 `zip -qry` 报 `zip error: Invalid command arguments (short option 'y' not supported)`，`release:build:windows:amd64` exit 16。
- **第二次运行（run 39560016345，`main@6e852ff`）**：macOS job（119088737003）成功；Linux job（119088737026）在“校验构建资产与 build/config.yml 一致”步骤失败；Windows job（119088737044）`release:build:windows:installer` 报 `"makensis": executable file not found in $PATH`，exit 127。
- **关键事实（wails v3.0.0-alpha.74 行为）**：`build/linux/nfpm/nfpm.yaml` 属于 `wails3 update build-assets` 的可更新资产，每次执行都会被模板重写（`arch: ${GOARCH}`、`version` 取自 `build/config.yml`、`maintainer` 用 `${GIT_COMMITTER_*}`、contents 引用 `./build/linux/<binary>.desktop`），而同一命令实际生成的桌面文件名是 `build/linux/desktop`，模板与实际文件名不匹配。直接修改 `nfpm.yaml` 会被 CI 的一致性校验判为不一致，第二次运行的 Linux 失败即此原因。
- **修复 1（Linux 打包）**：`build/linux/nfpm/nfpm.yaml` 恢复为生成态；新增自维护配置 `build/linux/nfpm/cursor-byok.nfpm.yaml`（`version`/`arch` 由任务注入的 `${VERSION}`/`${ARCH}` 提供，维护者与 homepage 固定，图标 1024×1024 并加 pixmaps，启用 `postinstall`/`postremove`），`linux:package:installers` 改为显式引用该文件，不受 build-assets 重写影响。`postinstall.sh`、`postremove.sh` 因 `.gitignore` 的 `build/` 规则从未入库，已 `git add -f` 纳入版本控制。
- **修复 2（Windows 打包）**：`scripts/release` 新增 `zip` 子命令（`archive/zip` 实现），`windows:create:zip` 改为 `go run ./scripts/release zip -src <暂存目录> -out <zip>`，不再依赖平台 `zip` 工具，`choco install` 去掉 `zip`。NSIS 方面，choco 安装的 NSIS 不在默认 PATH：工作流在安装步骤内搜索 `C:\Program Files (x86)\NSIS`（兼容 `C:\Program Files\NSIS`），写入 `GITHUB_PATH` 并用 `makensis -VERSION` 自检，找不到直接报错退出。
- **修复 3（发布资产）**：发布 job 的 `files` 增加 `bin/release/*/*installer.exe`，此前 Windows NSIS 安装包不会进入 Release。
- **修复 4（发布 job 依赖）**：发布 job 需要在 `ubuntu-24.04` 上编译 `wails3` CLI，而该 CLI 通过 cgo 链接 GTK/WebKit；补充 `pkg-config`、`gcc`、`libgtk-3-dev`、`libwebkit2gtk-4.1-dev`、`libglib2.0-dev` 后 `go install` 通过。
- **本地验证**：`go build ./...` 退出 0；`go test ./scripts/release ./internal/updater ./internal/bridge ./internal/app` 全部 ok，新增 `TestWriteZipDirArchivesDirectoryContents`；`wails3 task release:build:windows:amd64` 在 macOS 上完整跑通（含 `go run ... zip`），`unzip -l` 归档根为 `cursor-byok-windows-amd64.exe`，解包后 `file` 判定 `PE32+ executable (GUI) x86-64`；`nfpm` 用桩二进制按新配置重打 deb 与 rpm，deb `control` 的 `Version=1.77.0-1`、`Architecture=amd64`、维护者与 homepage 正确，`control.tar.gz` 含 `postinst`/`postrm`，`data.tar.gz` 含 desktop、`hicolor/1024x1024` 与 `pixmaps` 图标；执行 `wails3 task common:update:build-assets` 后 `git diff` 不再包含 `build/` 变更；工作流与各 Taskfile/nfpm 配置均通过 YAML 解析。
- **第三次运行（run 39561163065，`main@94215cc`；`gateway` 为 run 39561166881）**：三平台 job 全部 `success`，`发布 GitHub Release` 因非 tag 触发而 `skipped`。macOS 上传 `macos-assets`（90,618,209 字节）、Windows 上传 `windows-assets`（46,189,797 字节）、Linux 上传 `linux-assets`（66,161,119 字节）。日志佐证：Windows 的 `go run ./scripts/release zip` 生成 zip，`makensis` 输出 `bin/cursor-byok-amd64-installer.exe` 并重命名为 `cursor-byok-1.77.0-windows-amd64-installer.exe`；Linux 的 `nfpm` 依次生成 `cursor-byok-1.77.0-linux-amd64.deb` 与 `.rpm`。
- **第四次运行（run 39562864852，`v1.77.0@99b5269`）**：三平台 job 成功，`发布 GitHub Release` 失败。原因：发布 job 在 `ubuntu-24.04` 上执行 `go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0-alpha.74`，缺少 `libgtk-3-dev` / `libwebkit2gtk-4.1-dev`，cgo 链接报 `cannot find -lwebkit2gtk-4.1` 等错误。修复：发布 job 增加与 Linux 构建 job 一致的系统依赖安装步骤（`pkg-config`、`gcc`、`libgtk-3-dev`、`libwebkit2gtk-4.1-dev`、`libglib2.0-dev`）。
- **第五次运行（run 39563567703，`v1.77.0@7716a33`）**：四个 job 全部 `success`；GitHub Release `v1.77.0` 已发布，资产为 macOS arm64/amd64 的 DMG 与 tar.gz、Windows amd64 的 zip 与 `-installer.exe`、Linux amd64 的 tar.gz/deb/rpm，共 9 个安装包加 `update.json`（22–26 MB 量级）。`v1.77.0` tag 已重指至 `7716a33`。
- **未验证/受阻**：Windows NSIS 安装包已由 CI 真实编译成功，但未在 Windows 实机安装运行；Linux deb/rpm 未在 Linux 实机安装运行（本机无 `makensis`，brew 安装失败）。

### 1.77 主对话摘要失败与同聊天切换官网模型（2026-10-21）

**主对话摘要参数缺陷已修复并通过源码回归；两条缺失控制接口已补齐；同聊天BYOK→官网模型要求新建聊天的现场症状仍未关闭。** 主会话持续负责整合；基线 `ca4d6ed`，修改未提交。当前保留工作区原有协作规范修改；未替换运行实例、构建发布、部署/重启、修改Cursor安装/真实会话/配置或commit/push。

#### 摘要失败：最小真实请求对照与永久续接回归

- 用户材料为 `/Users/yaogj/Downloads/logs 3`；主trace为 `20261021T030127.693286000Z-38902ba83896`。摘要请求连续400后结束，导出缺少具体错误体。使用已配置渠道、合成短文本及4096输出预算作最小请求：`gpt-6.1-sol` / `reasoning.effort=none` 返回400，明确 `unsupported_value`；仅改为 `low` 后200、收到 `response.completed`。没有发送真实会话正文；没有输出凭据。参数缺陷已直接复现，错误体大小与现场记录一致仅为辅助证据，不当作原请求完整重放。
- 根因为摘要流程关闭思考，适配器按gpt-6前缀误推支持none。`openai.go` 只对精确 `gpt-6.1-sol` 和 `gpt-6.1-sol-*` 将disabled映射low，同时覆盖Responses与Chat形状；普通gpt-6、其它模型及显式high保持既有语义。没有扩大重试、吞错、修改摘要预算或持久化格式。
- 新增 `TestCompactionSolSummaryResumesMainTurn`：真实请求构建→模拟上游拒绝none→摘要应用→actor续接主回合。修复前永久回归退出1（状态failed，等待恢复超时）；修复后退出0（1.212s）。断言主回合完成、工具调用/结果各保留一条、摘要只发布一次、摘要low后续接恢复high、摘要额度仍4096且不带工具。模拟上游不是实机Cursor验收；适配器单测另覆盖两个端点及显式high不变。

#### 模型切换：独立404修复与客户端限制取证

- nudge接口在主trace第124–125行、`03:01:50Z`即404，早于相关对话失败；元数据更新也多次404。只给 `GetNewChatNudgeParameterizedModelPicker`、`UpdateConversationMetadata` 增加显式Host路由及官方身份转发；沿用现有官方透传，本地relay仍走本地404，不放宽未知AgentService方法。Host测试覆盖原凭据/请求体/响应保留、内部路由头不外泄、local-relay不送官网、目录不被吞、未知接口仍404；既有模型身份分流/配置重建回归保留。
- 继续读取本机Cursor 3.15.19工作台产物，SHA-256=`18f9a52779fa03f58989bf45f4abbcf18f3efec8dbf205e6aa71429297fd2ef9`。动态提取实际 `shouldDisableModelSwitchingForConversation` 及其首消息判断、首次提交方法，使用合成服务替身执行9项断言通过（`CLIENT_SWITCH_PROBE_PASS`）。实际选模受限条件为已有历史且 `applyAgentBackendTypeRestrictions===true`，编辑唯一首条消息时例外；受限点击对应“Switching models can degrade quality…Start New Chat?”。构建环境首次提交方法直接返回cursor-agent且不设限制，不能凭发现该分支就认定现场会话被锁。
- 实际nudge调用失败分支只上报 `model_nudge.rpc_failed`，没有设置上述限制字段；因此不能用修补404解释或承诺消除新建聊天提示。客户端还存在缺失Blob时的“This conversation's data is missing and can't be restored. Start a new chat to continue.”独立错误。当前用户导出未记录这两类提示正文/会话限制状态；目标会话已有确定的本地sol流失败，但未建立一次真实官网切换成功或失败的完整证据链。源码函数级断言不替代现场复现，也不把历史混用专项的缺口当成该次现场的已证实根因。

#### 验证、证据适用性与下一步

证据统一归档 `/tmp/cursor-byok-077-closeout.o0DDAt`：`provider-none.log` / `provider-low.log` 为合成真实上游对照；`summary-red.log` / `summary-green.log` 为永久回归先失败后通过；`regression.log` / `race.log` 为最终Go代码后的回归；`client-switch-probe.log` 为本次客户端函数断言；`vet.log`为空且命令实际退出0。

- `go test -count=1 -timeout=300s ./...`：根Go模块全部通过；model 8.275s、forwarder 23.736s、upstream 2.238s、backend 12.516s。有macOS对象14.0/链接目标11.0的warning，不等于低版本实测；独立子模块/前端构建未执行。
- `go test -race -count=1 -timeout=180s ./internal/backend/forwarder ./internal/backend/agent/model ./internal/backend/server/upstream ./internal/backend -run 'TestCompactionSol|TestCompactionSummaryOutputLimit|TestCompactionSummaryRealAdapter|TestOpenAIThinkingDisableKind|TestApplyOpenAIThinkingDisable|TestHostAgentModelSwitch|TestAgentRouteModelSwitch|TestGatewayDuoHostAgentRouteIdentity|TestGatewayDuoRunSSESurvivesConfigRebuild'`：四包通过（5.381s/2.845s/1.953s/3.347s）。全量和race结果本次已复核日志及成功退出状态，无需重复未变化源码的全量测试。
- 本次续办另以隔离HOME、固定宿主Go缓存和 `GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off` 执行 `go vet ./internal/backend/agent/model ./internal/backend/forwarder ./internal/backend/server/upstream ./internal/backend`，退出0。源码修改范围为openai适配器及其测试、主回合压缩测试、Host和Agent路由及两个契约测试，共7个Go文件；没有启用原生writer或扩展历史同步。

- 文档首次落盘后的定向复测：沿用上述隔离环境及race相同包/筛选式（去掉 `-race`，`-timeout=90s`），四包再次通过，forwarder 2.492s、model 0.906s、upstream 0.578s、backend 1.728s；实际输出为同目录 `closeout-tests.log`。该记录只补充源码与隔离接口证据，桌面验收状态不变。

源码/模拟接口交付为 `verified-partial`。下一步须在获准候选窗口验收主对话摘要后续接，并取得同聊天切换的准确提示截图或同次客户端日志/请求ID，先区分客户端限制与历史Blob缺失，再针对已证实分支修复。缺少现场证据时保留会话和内容，不改安装JS、真实数据库或会话限制字段绕过门禁，不把两个症状合并称为已解决；原官方/BYOK混用专项仍维持自身状态。

#### 原 0.0.77.0 同版本发布（2026-10-21；重编号后记为 1.77.0）

用户授权按当时的原版本号 `0.0.77.0`（重编号后写作 1.77.0）发布本轮修复。**提交、推送、macOS 构建与 GitHub release 资产更新均已完成并经线上校验；真实桌面验收仍待执行。** 本节记录的是重编号之前、以 `v0.0.77.0` 为 tag 的真实操作；新的 `v1.77.0` tag 与改名后的 `main` 尚未推送。

- **提交与推送**：完成情况汇总为提交说明，`96a6d6a`（11 文件 +450/-8）含修复源码/测试、release-notes、task/process 与协作规范修改；`release-notes.md` 追加“主对话摘要思考等级修复”“AgentService 控制接口补齐”两章节，验证小节补充四包定向与竞态回归，版本小节注明同版本更新。`gateway` 分支推送 `ca4d6ed..96a6d6a`；当时的 `v0.0.77.0` tag 强制移动至 `96a6d6a` 并推送（旧指向 `5240bed`，非上版源码提交 `f9503e9`）。
- **macOS 构建**：`wails3` 位于 `~/go/bin`（alpha.74）。`task release:prepare:macos` 完整执行：清理发布目录、更新构建资产、生成绑定与发布说明、arm64/amd64 归档打包（21310618/22364484 字节，ad-hoc 签名），分析器/CLI池隔离校验“2 archive(s)”通过。
- **清单与资产**：`SHA256SUMS` 与 `update.json` 按 `release:github` 同款字段结构本地生成（仅 macOS 两平台，与上版线上 update.json 一致；Windows/Linux 本次不编译故不进入清单）。manifest 脚本会因缺失全平台资产失败，且 `release:github` 资产校验要求四平台，因此发布采用与上版相同的手动 PATCH+资产替换流程。
- **GitHub release 更新**：PATCH release 419038484 更新说明正文（线上确认含 4 处“本次更新”标记）与 target_commitish。首次资产上传误用 `api.github.com` 主机 404（arm64 旧资产已删、未上传成功）；改用 release `upload_url` 后 4 资产（arm64/amd64 tar.gz、SHA256SUMS、update.json）全部完成旧删新传。线上校验：各资产 digest 与本地构建摘要一致（arm64 `sha256:840b4d25…`、amd64 `sha256:d8058a83…`），tag 远端指向 `96a6d6a`。README 同步任务为 internal 且直接调用时无变更输出，未产生额外提交。
- **副产物**：发布后 `git status` 干净；本段归档为未提交的工作区修改，随下次提交入库。

### 官方/BYOK 混用兼容：分段设计与实施（整体 delivery_status=planned）

#### 执行 `da959273`：本地压缩归档 §19.3k 已通过隔离验收（2026-10-13）

本轮按用户指定的实施计划先推进 C2B 保存；系统 Design §19.3k 已批准，不再把本地压缩归档记为“只读取证、未授权编码”。原生归档实现已有生产plan的同源前缀冻结、深拷贝、显式计数、预算停止、正确Archive图及本地/导入来源组合，本轮收口最新失败并独立复核。**§19.3k 独立保存切片通过源码和隔离协议验收；默认 writer 仍未接线，C2B 未通过，整个专项仍 planned。**

- **整数/null修复**：[本地归档实现](77f825d6-8d69-4938-8788-241e23e458d9)先复跑 `TestParseNativeArchiveSourceRejectsNullAndNonIntegerFields`，确认 `prefix_start:null` 被接受；原因是字段仅检查存在性，Go `encoding/json` 将null解入整数不报错、保留0。补强五字段×null/字符串/小数/布尔/数组/对象及缺字段、完整0值的永久断言，再在 `parseNativeArchiveSource` 对每个raw token检查严格整数后解码，未知字段/类型越界仍明确失败。顶层缺省或null对象保留旧本地兼容，不凭此推算原生归档来源。原始与补强RED均退出1，GREEN及复验退出0；证据 `/tmp/cbyok-19.3k-p1-3-20261013194937/{p1-3-red.log,p1-3-red-strengthened.log,p1-3-green.log,p1-3-green-reverify.log}`。
- **独立复核发现并修复正文裁剪**：[归档合同独立复核](aa2d988d-648f-4a40-8b3f-e9be4e0070e6)发现native域校验/root编码复用 `compactedPromptProjectionEntries`，该函数按原模型政策将保留工具结果裁到16KiB，违背§19.3k未裁剪活动尾。主控亲读确认后退回实现，新增 `TestNativeCheckpointLocalCompactionRootKeepsUnclippedPreservedToolResult` 经生产build plan/apply与真实root Blob读取，RED为 `len=16384 want 18432`，不是夹具/编码错误。`projectCompactedPromptEntries` 复用同一连续尾及批次算法，模型入口仍改写保留结果，`compactedNativeCheckpointEntries` 只取原文；native域校验及root编码均改接后者。测试同时断言canonical和投影输入不变、默认模型视图仍裁剪、磁盘重读后正文完整。RED→GREEN及复验日志在 `/tmp/cbyok-19.3k-p1-4-20261013202106`；原复核上下文再次只读复审确认阻塞关闭、未见新具体缺陷。复审不运行测试，测试验收由主控另行完成。
- **主控最后修改后的验收**：新隔离 HOME=`/tmp/mixed-save-19k-primary.lqX3M1/home`，`GOPATH=/Users/yaogj/go GOMODCACHE=/Users/yaogj/go/pkg/mod GOCACHE=/Users/yaogj/Library/Caches/go-build GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOGC=20 GOMAXPROCS=2`。五个定向永久测试通过（0.526s），含五字段/零值、未裁剪活动尾、正确本地归档以及真实 Connect HTTP 最后archive子节点ACK门禁；`go test -p=1 ./internal/backend/forwarder ./internal/backend/agent/prompt -count=1 -timeout=180s` 两包通过（18.127s/0.265s）；`go test -race -p=1 ./internal/backend/forwarder -run 'TestWaitPosted|TestParseNativeArchiveSource|TestNativeArchiveSource|TestCompaction|TestApply.*Compaction|TestReasoningPrefix|TestApplyRejectsForked|TestNativeCheckpoint|TestNativeRawGroups|TestNativeToolGroups|TestImported|TestCheckpoint|TestCancellationDiscardsUnpublishedCheckpoint' -count=1 -timeout=180s` 通过（9.000s）。两包 `go vet -p=1`、四个本轮Go文件gofmt及 `git diff --check` 通过；`exit-codes.txt` 六项均0，`result.txt` 为 `MIXED_SAVE_19K_PRIMARY_VALIDATION_PASS`。完整命令与日志在该目录 `*.command`/`*.log`，早期批次仅保留为历史证据。
- **范围及下一检查点**：本轮新增业务/永久回归仅 `compaction.go`、`compaction_append_only_test.go`、`projector.go`、`projector_fork_test.go`；主控同步已有task/process及本次指定计划，保留其它用户原有改动与AGENTS/CLAUDE/project删除。default service仍调用 `ProjectCheckpointProjection`；剩余推理/签名/provider元数据、图片/文件、未完成工具、数值/结果类型及外部State内容仍有独立native拒绝门禁/未闭合合同。下一步必须闭合对应无损映射、同对象回读、兼容/失败保全及默认启用合同，再接入口级回归；直接换默认调用会让已有域外会话投影失败，本轮不作这一未批准变更。缺失读取、增量/旧会话恢复、父子链及整体验收依赖/设计门槛保持，不把本地归档GREEN提升为整链交付。

- **文档收口验证**：任务、过程和指定计划已核对相同验收目录、通过终态及阶段状态；`document-closeout.log` 记录 `MIXED_SAVE_19K_DOCUMENT_STATUS_PASS`。文档写入后再次执行 `git diff --check`，并以 `git diff --exit-code HEAD -- internal/backend/forwarder/service.go go.mod go.sum` 确认默认入口与依赖未修改；这一收口检查只验证记录与范围，不替代前述源码测试。

未运行无关全仓/前端测试，未新增仓库文件/依赖/数据库/配置，不读取或修改真实会话/凭据/安装，不调用真实模型/官方服务，不构建发布、部署、重启、提交或推送。发布后回滚仍须保留可选正文/来源及完整引用图读能力，全部历史和不可变内容保留。

#### 连续实施：回合引用图与官方摘要归档来源保全已验收（2026-10-13）

完成系统 Design §19.3i/j 的已预取保存切片：复用 ContentBlobStore 保全回合及具名子节点原字节，官方 summary/summary_archive/summary_archives 来源绑定现有 runtime_state 可选字段；独立原生投影按原引用重新校验并输出完整图。回合/归档顺序和重复实例保留；来源按最后一条有来源的 entry 整组覆盖，后续无来源状态更新不擦除。旧非32字节父节点按正确类型校验再内容寻址；不把普通32字节业务正文猜成引用。缺节点、哈希失配、未知字段、域外引用或内容保存失败均停止，保全原会话；已写但未被引用的不可变内容允许留存。永久回归覆盖磁盘重读、服务重建、旧内联、重复/空槽、来源更新、失败保全和真实 Connect HTTP 确认：保留归档/回合一个子节点至最后 ACK，此前不得发布，最后确认后只发布一次，迟到重复确认不重复终态。

主控确认前次回合图两包测试/race/vet通过（`/tmp/mixed-turn-main.N4T0vj`）。摘要归档初次主控race在清理失败导入请求时暴露 `provider loop interrupted`（`/tmp/mixed-save-graphs-final.TCUYkd/race.log`，该批次未通过）。实际根因为 actor 已发送命令结果后退出，wait 的 select 可能选择 done 而丢掉已返回结果。`actor.go::waitPostedStreamCommand` 现优先取已返回结果，无结果仍明确中断；测试清理跳过已终态流，取消中断后仍等待 actor 结束，不放宽模型未启动/原会话未改写断言。稳定双通道就绪回归先RED再GREEN；独立修复与只读复核无剩余阻塞，目标重复20次通过，证据 `/tmp/imported-turn-graph-cleanup.rvIuIi`。

最后源码修改后主控在 `/tmp/mixed-save-graphs-reviewed.RZ7pVI/home` 隔离HOME，固定Go缓存、禁依赖下载、`GOMAXPROCS=2 GOGC=20`：`go test -p=1 ./internal/backend/forwarder ./internal/backend/agent/prompt -count=1 -timeout=180s`通过（18.659s/0.346s）；`go test -race -p=1 ./internal/backend/forwarder -run 'TestWaitPosted|TestImportedTurnGraph|TestNativeCheckpoint|TestNativeToolGroups|TestNativeRawGroups|TestImportedNative|TestImportedConversationState|TestImportedStructured|TestCompaction' -count=1 -timeout=180s`通过（8.332s）；两包vet、修改Go文件gofmt及`git diff --check`通过，`exit-code=0`。读侧/隔离协议为verified-partial，写侧仍implemented-not-wired，专项planned。默认入口未切换；保存还缺本地压缩原生归档、其它内容域及默认接线，后四阶段未开始。本地压缩实际输入与连续归档前缀不等价，现有载荷不能可靠重建window_tail，后续仅按§19.3k关闭该局部取舍，不把尾段长度或默认0冒充实际计数。无真实会话、配置、凭据、迁移、部署、重启、提交或推送。

#### 连续实施：原生正文与摘要保全已验收（2026-10-13）

承接用户允许在现有历史记录增加可选原生正文/归档来源信息的确认，完成系统 Design §19.3h 的已预取 root 正文及摘要切片。`types.go` 增加可选 `native_message`/`native_message_parts`，`token_usage.go` 在整段配对校验成功后按原文绑定连续消息组；`imported_blobs.go` 严格接受原生摘要标记并只包装模型视图；独立 `projectNativeCheckpointProjection` 复核全部原文、视图和工具配对，一组只写一次原文。重复/空实例、多工具结果分组保留；旧载荷缺省仍走旧路径。读侧已接真实 HTTP BidiAppend→持久化→编译→模拟模型，摘要不重复包装、原生保全字段不进入模型请求；写侧仍为独立路径，默认入口未切换。

主控复核发现并修复三类缺陷，永久测试均先在业务断言处 RED：① 外层 JSON 落盘会改变原文缩进/HTML转义，而参数和非字符串结果在 Message 中保存成字符串，重解码后失配；单条解析先按保存规则规范化 JSON，不经浮点数，不改字符串内空白。② 原文已明确是字符串的工具结果被按本地重编码猜成 JSON 值，误触数值/结果类型门禁；原生组现直接校验原文的安全数值域，工具配对单独校验，本地生成编码规则保持不变。③ 负数parts被当默认1，以及有parts无原文的标记未按原生分组合同停止；现只对0使用默认1，非法值及孤立标记明确失败。失败输入不被改写。第一次新落盘测试误向保存接口传nil entries，得到空root；已纠正测试准备，真实RED为 `native message view mismatch`，不把空root当生产缺陷。

最后行为修改后在 `/tmp/mixed-native-save.gZeS67/home` 隔离HOME，固定宿主Go缓存、`GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off`：`go test -p=1 ./internal/backend/forwarder ./internal/backend/agent/prompt -count=1` 通过（20.538s/0.351s）；`GOMAXPROCS=2 go test -race -p=1 ./internal/backend/forwarder -run 'TestNativeCheckpoint|TestNativeToolGroups|TestNativeRawGroups|TestImportedNative|TestImportedConversationStateNative|TestCompaction' -count=1` 通过（7.527s）；两包vet、gofmt及diff检查通过，整批退出0，`NATIVE_ROOT_PRESERVATION_PRIMARY_VALIDATION_PASS`。证据同目录 `tool-roundtrip-red.log`、`raw-result-type-red.log`、`native-parts-red.log`、`packages.log`、`race.log`、`vet.log`。本轮续办由主控亲自复核/修复，不将自审称为独立评审。

**状态与下一步**：正文/摘要读侧及隔离协议为verified-partial，独立写侧仍implemented-not-wired，整个专项planned。保存阶段仍缺原生归档来源/完整引用图、本地压缩归档及其它消息域和默认接线；`ConversationSummaryArchive.window_tail` 的真实语义是待摘要与实际摘要消息条数之差，不能用连续活动尾段长度替代，更不能把投影归档集合当模型实际摘要输入。下一步先闭合对应保存合同再编码，不重复询问已批准的格式方向；后续读取、增量、子任务及整链仍pending。无迁移、新数据库或依赖，不读写真实会话/凭据/配置，不部署、重启、提交或推送。复用教训：嵌入RawMessage的语义保全不等于字节哈希保全；原文有明确类型时不再从规范化字符串猜类型；简单文本落盘回归不能证明嵌套工具数据落盘正确。

#### 连续实施：活动历史改为固定连续尾段（2026-10-12）

用户授权按保存→缺失读取→新增历史同步→子任务→整体验收连续推进并减少非必要文档。本轮先落实系统 Design §19.3g 的活动尾段切片，未切默认原生 writer。业务仅修改既有 `projector.go` 和 `compaction_append_only_test.go`：摘要前缀冻结保留边界，摘要后新增工具不再使旧工具退出；从最早保留项取完整连续尾段，同一真实 ModelCallID 的工具批次跨非 prompt 元数据仍完整；旧摘要排除、重复实例保留、原裁剪仅作用原保留集合。既有取消/fork以及 `applyCompactionPlan` 编译后、持久化前预算检查保持原样，无新格式/阈值/依赖。独立复核指出压缩候选耦合、兄弟工具起点与裁剪作用域，主控闭合合同；实现的同批元数据缺陷由主控复核指出并补永久RED修复。另一“不同ModelCallID”对照最初制造悬空结果，主控拒收并改成前批完整结束后的合法样本，不将测试准备错误当业务支持。

永久稀疏/冻结/连续两次/兄弟工具/裁剪5项旧代码RED及工具跨元数据RED在 `/tmp/cbyok-19.3g/{red-targeted.log,red-metadata-batch.log}`，GREEN在 `green-metadata-batch-fix.log` 等。最后源码修改后主控隔离 HOME、固定宿主 Go缓存并设 `GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOGC=20 GOMAXPROCS=2`，运行 `go test -p=1 ./internal/backend/forwarder ./internal/backend/agent/prompt -count=1 -timeout=3m`（20.294s/0.500s）、`go test -p=1 -race ./internal/backend/forwarder -run 'Compacted|Compaction|^TestNativeCheckpoint|^TestCheckpoint|^TestCancellationDiscardsUnpublishedCheckpoint|^TestImportedConversationState|^TestImportedStructured' -count=1 -timeout=120s`（9.189s）、两包 `go vet -p=1`、修改Go文件gofmt及 `git diff --check`，整批退出0，`SAVE_CONTINUOUS_TAIL_PRIMARY_VALIDATION_PASS`。证据 `/tmp/mixed-save-progress.FCSGXt/{packages.log,race.log,vet.log}`。该切片源码/隔离路径为 verified-partial，不证明原生压缩输出或现场恢复已通过。

继续检查原生保存时，两个仅在/tmp的Go overlay用原生摘要标记、工具调用后文本块重现导入表示缺口，分别失败于 `invalid or unsupported native root message` 和 `unsupported native text after tool call`（`native-preservation-gap.log`，Go预期退出1）。当前 `modelMessageEntryPayload` 仅含转换后 Message，压缩记录没有原生归档来源；要保全这些复杂原文并再次输出，提出在既有历史载荷增加可选原生正文/归档来源信息，属于计划要求单独确认的新增持久化合同，不擅自实现。推荐保持新旧读取、无批量迁移/覆盖旧记录；发布后只能回滚到具备对应读取能力的版本，真实发布仍独立授权。待用户聚焦确认后闭合精确字段/生命周期合同并继续保存，随后顺序推进其余功能。默认入口与原生archive尚未完成，整体保持 planned；未操作真实配置/会话、模型、安装、部署、重启、提交或推送。本轮记录仅增加必要设计合同和本段/task续办摘要，未修改批准计划或新增仓库文件。

#### 完成情况复审：已修两项语义缺陷并补齐结构化 HTTP 失败证据

本轮按用户“review 完成情况，如果有问题，请修复”的授权，主会话复审已批准的 C0-W1 原生文本/完整工具写出和 C0-W2 计划/待办引用双读。**这两个独立切片的边界修复已通过源码与隔离协议验收；默认原生写出仍未接线，整体混用和用户现场错误仍未验收关闭。** 未把尚未批准的压缩、异步读取或默认切换作为本轮修复实施。

- **待办语义空值缺陷**：新引用的 protobuf 正文即使非空，也可通过显式默认字段解码为全零 TodoItem。原判据仅看正文长度，导致接受空对象。永久测试 `TestImportedConversationStateRejectsDefaultEncodedTodoReferences` 三项语义 RED 在 `empty-wire-red.log`，旧非32字节内联对照通过；`imported_blobs.go` 在未知字段校验后以 `proto.Size(item)==0` 拒绝引用式全零对象，沿用 `decode imported todo blob: empty todo`。新引用停止并保全，旧内联兼容不变；定向 GREEN 在 `empty-wire-green.log`。
- **分组工具调用缺陷**：pending 按 ID 指向整条 assistant 消息，而结果 override 原先作用于整条消息，可能把某工具名称/参数覆盖同批次其他调用，也会用失配结果重命名调用。`TestNativeCheckpointMessagesPreservesGroupedToolIdentities` 固化两项 RED（`grouped-tools-red.log`）；`projector.go` 现逐项匹配调用 ID，只对匹配项恢复参数，并在改写前拒绝非空名称失配。调用顺序、身份、其他项参数和原会话保持不变；定向 GREEN 包含完整工具结果和原身份回归（`grouped-tools-green.log`）。
- **完成声明的证据缺口**：旧 `TestImportedConversationStateStructuredFailuresPreserveConversation` 主要在导入函数层验证，不能证明真实 HTTP 失败入口不启动模型/不写会话。已更正上述 W2 协议归档，并新增 `TestImportedStructuredFailuresStopRequestWithoutWrites`，通过真实 Connect HTTP BidiAppend 覆盖缺失 plan/todo、歧义旧32字节 plan、显式默认字段全零 todo。四分支均断言具体错误类别、无模型请求、已存会话完整相等；`structured-http-green.log` 全部通过（含既有工具失败对照，0.669s）。这是隔离 HTTP 协议入口和模拟 provider，不是 Cursor/官方实机验证。
- **最后源码修改后的完整相关验收**：隔离 HOME=`/tmp/mixed-w1-main.yakIpl/home`，固定 `GOCACHE=/Users/yaogj/Library/Caches/go-build`、`GOPATH=/Users/yaogj/go`，`GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOGC=20 GOMAXPROCS=2`。执行 `go test -p=1 ./internal/backend/forwarder ./internal/backend/agent/prompt -count=1 -timeout=3m` 两包通过（18.377s/0.369s）；`go test -p=1 -race ./internal/backend/forwarder -run '^TestNativeCheckpoint|^TestProjectCheckpointProjection|^TestCheckpoint|^TestCancellationDiscardsUnpublishedCheckpoint|^TestImportedConversationState|^TestImportedStructured' -count=1 -timeout=120s` 通过（6.209s）；`go vet -p=1 ./internal/backend/forwarder ./internal/backend/agent/prompt`、改动源码/测试 gofmt 检查及 `git diff --check` 通过。整批成功终态 `COMPLETED_SLICES_REVIEW_PRIMARY_VALIDATION_PASS`，证据目录 `/tmp/mixed-completion-review.VIrJFy`，完整日志 `packages.log`、`race.log`、`vet.log`。未运行无关前端/独立 module/整仓构建，不用局部验收代替全仓通过。
- **范围、回滚与后续**：本轮新增修复仅在既有 projector/imported_blobs 和两个永久测试文件，状态同步至已有 task/process/Design，保留执行前全部改动。默认 service、compaction/state_tools、持久化 schema、依赖、配置和两份批准计划保持原样；无需迁移或删除记录。W2 已发布新引用时必须保留同对象双读，裸 `07aa83f` 不能兜底。feature gap=默认原生 writer 适用域/接线、缺失 Blob 异步恢复、历史增量及完整父子参数/结果链；design gap=“摘要＋连续尾段”的预算/固定边界/失败恢复合同；test/env gap=真实客户端/官方往返与实际产物。下一步仍先闭合压缩合同及适用域，不从本轮通过推导默认切换批准。整体 planned，生产预取读取及隔离协议为 verified-partial，独立写侧为 implemented-not-wired。

**复用教训**：protobuf 编码非空不代表对象语义非空；调用 ID 指向分组消息时，修改范围必须进一步限定到该调用；函数级失败保全不能直接升级为 HTTP 入口证据。本轮无新增委派，不把主控自审表述为独立复审。未读取/改写真实会话、凭据或配置，未打包、部署、重启、提交或推送。文档落盘后四项定向收口测试通过（0.640s，`closeout.log`），覆盖两项新边界、结构化 HTTP 失败及结构化全 ACK 发布；默认入口/压缩/schema/依赖/计划无差异。首次文档断言脚本因要求与实际同义文本不一致而退出1，未视为验收通过，也不属于业务测试失败；修正该临时断言后复核文档、日志与差异，不重复已通过且源码未变化的包测试。

#### W2 收尾：计划/待办引用写出与完整预取双读（默认未切换）

C0-W2 已按系统 Design §19.3e 完成代码和隔离协议验收，本次续办补齐过程归档并重新运行结构化入口回归。**原生写侧仅接独立测试路径，生产读侧已接完整预取双读；整体混用仍未交付，用户现场缺失内容与子任务错误尚未关闭。**

- **实际改动**：`projector.go` 的独立 `projectNativeCheckpointProjection` 将计划/待办的 protobuf 正文纳入完整 Blob 图，State.Plan/Todos 使用 raw32 SHA-256 引用，Plans map 仍内联；`token_usage.go` 与 `imported_blobs.go` 的真实导入读侧复用已校验预取仓库。长度恰32字节且正文缺失时停止，不按 protobuf 解析成功回退；其他长度保留旧内联兼容。新引用正文的未知字段/损坏/空待办明确拒绝，旧内联不新增未知字段限制。Todo 时间戳保留完整 int64，顺序和 A/B/A 重复实例保持不变。
- **纠偏与永久失败证据**：读/写 RED 在 `/tmp/mixed-structured-probe.2dpCD5/{read-red.log,write-red.log}`；独立复审发现全零 TodoItem 的空正文无法进入 Blob 图，会丢实例，主控拒收并固化两项 RED（`empty-todo-red.log`），亲修为 writer 返回 `native checkpoint: empty todo`、引用读侧拒绝空正文。另修测试自身非法 JSON 快照，使断言在业务行为处失败，不将测试准备错误冒充生产 RED。`structured-green.log` 的早期批次退出1，不能凭文件名当作通过；后续新鲜完整验收取代该失败批次。
- **协议证据**：`TestImportedStructuredStateReachesProviderThroughBidiAppend` 走真实 HTTP/Connect 导入、保存、提示编译及 provider gateway，模拟模型实际收到计划/待办提示。缺失/歧义此前只有导入函数级失败保全证据，原“入口回归验证不启动模型、不改已存会话”的表述过宽；本次完成情况复审新增 `TestImportedStructuredFailuresStopRequestWithoutWrites`，补足对应 HTTP 失败证据，详见本节开头的复审归档。`TestNativeCheckpointStructuredAcknowledgementsThroughBidiAppend` 将独立投影送入既有 SetBlob 队列，计划和 A/B/A 待办原生回读正确，保留一项待办正文到最后 HTTP ACK，确认前不发布、确认后唯一终态。证据层级是隔离协议链，不是默认模型入口写出或真实 Cursor/官方恢复。
- **主控完整验收归档**：隔离 HOME 使用 W1 证据目录的 `home`，`GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off`，固定 `GOCACHE=/Users/yaogj/Library/Caches/go-build`、`GOPATH=/Users/yaogj/go`；资源受限使用 `GOGC=20 GOMAXPROCS=2` 与 `-p=1`。forwarder 全包测试（`w2-package.log`，18.203s）、导入/原生/检查点定向 race（`w2-race.log`，6.458s）、forwarder vet（`w2-vet.log`）及结构化 ACK 单独测试（`structured-protocol.log`，0.476s）已通过；日志均在上述结构化目录。本次续办再次执行 `go test -p=1 ./internal/backend/forwarder -run '^(TestImportedStructuredStateReachesProviderThroughBidiAppend|TestImportedConversationStateReadsPrefetchedStructuredReferences|TestImportedConversationStateStructuredFailuresPreserveConversation|TestNativeCheckpointProjectionStructuredReferences|TestNativeCheckpointStructuredAcknowledgementsThroughBidiAppend)$' -count=1 -v -timeout=90s` 和 `go vet -p=1 ./internal/backend/forwarder`，整批退出0，测试0.637s，输出 `W2_CLOSEOUT_TEST_VET_PASS`，日志 `w2-closeout-test.log`、`w2-closeout-vet.log`。本次没有修改 Go 源码，不重复无关全仓/前端验证。
- **兼容与回滚**：用户已批准没有正文的32字节旧内联停止并保全。当前未发布新格式；未来一旦发布，最低回滚版本必须包含 W2 双读并核验实际产物，裸 `07aa83f` 不满足这一对象的读取合同。全部 Blob、已发布引用与切换后新增历史必须保留，不恢复旧快照或删除会话。
- **范围与下一步**：本次收尾只修改已有 task/process/Design；保留此前全部代码与用户文档修改。默认 `service.go`、`state_tools.go`、proto/schema、provider replay、依赖与配置保持原样。W2 独立切片完成，读侧/模拟协议为 `verified-partial`，写侧为 `implemented-not-wired`；C2B 仍 pending。下一步只读核验压缩的活动摘要标记、连续归档与尾部顺序/排他映射，合同闭合前不实施压缩 writer，也不切换默认入口。

未操作真实会话、配置或凭据，未打包、部署、重启、提交或推送。

#### 压缩续查：集合可重建仍不足以保证原生历史顺序

W2 收尾后推进 `mixed-checkpoint-compaction-contract` 的有限只读取证，未实施压缩代码。主控委派[压缩映射核对](e70b8b9a-08a6-42fe-bc8c-ba61d17c9df5)仅核对现有 Go 保留算法；首次报告把取消过滤后的全量 checkpoint 条目称作“归档集”，主控退回纠正，不将它当原生 archive writer，也不接受“移除集合可重建”直接推出有序归档。复核确认完整 Entries 的 helper 会受摘要后同轮工具影响；客户端消费与合成运行由主控亲验。

- **主控探针**：在既有 `/tmp/mixed-structured-probe.2dpCD5` 创建临时 Go overlay，追加合成测试到现有 `compaction_append_only_test.go` 的只读副本，直接调用 `compactedPromptProjectionEntries`；相同隔离环境执行 `go test -p=1 -overlay="$P/compaction-overlay.json" ./internal/backend/forwarder -run '^TestCompactionSparseTailEvidence$' -count=1 -v -timeout=90s`（`P` 为上述证据目录，另设 `PROBE_DIR="$P"`）。第一次仅因临时测试缺少 `encoding/json` import 编译失败，不作为业务 RED；补 import 后退出0，`compaction-mapping.log` 显示 `SPARSE_TAIL_FIRST=[8 3 6 7] SECOND=[12 9 10 11]`，并确认同轮摘要后新增工具会使保留集合从 `[8,3,6,7]` 变为 `[8,3,9,10]`（`POST_SUMMARY_TOOL_CHANGES_PRIOR_KEEP_SET`）。最终 Go 探针0.575s。没有修改仓库测试、压缩代码或真实历史。
- **实际消费者反例**：核验与 Design 基线相同的 exec/workbench 完整 SHA-256，动态提取实际 `DIu/IIu`，仅以合成替身替代 Blob 存储、protobuf serde、水合及观测。`PROBE_DIR="$P" node "$P/compaction-order-probe.mjs"` 退出0；单次候选归档+活动消息恢复为 `[1,2,4,5,3,6,7]`，连续两次为 `[1,2,4,5,3,6,7,9,10,11]`，均与原序不同，数量、成员和唯一实例却完全相同。日志 `compaction-native-order.log` 输出两条 `NATIVE_ORDER_COUNTEREXAMPLE_CONFIRMED` 与 `COMPACTION_NATIVE_ORDER_PROBE_PASS`。退出0证明反例断言成立，不证明压缩功能已修；存储/serde被替代，不宣称完整 Cursor 恢复。函数与摘要标记片段在 `compaction-native-fragments.log`，样本在 `compaction-mapping.json`。
- **已核实及候选边界**：现有稀疏活动序列无法直接按“新增移除集归档”满足原生 archive→root 的顺序合同。连续前缀归档/连续后缀活动的合同样本经同一 DIu 保序，但尚未实现，也未证明预算/取消/fork/回读闭合。实际摘要标记是 user 消息的 `providerOptions.cursor.isSummary=true`；当前原生读侧未接受此元数据。将 helper 截在摘要前缀可定义稳定压缩时点，但会改变现有活动政策，仍为候选。
- **决策与状态**：事实归档至系统 Design §19.3f，Design Readiness=not-ready。用户随后明确选择 `continuous_tail_design`，允许按“摘要+连续尾段”完善压缩设计、继续核验预算与失败保全；方向决策关闭，压缩合同设计继续。该方向可能增加当前轮模型输入；主控读取 `validateCompactionCandidateBudget`/`compactionBudgetTokens`，确认已有上下文窗口减预留量与超限错误可作现实基线，但不能证明连续尾段总能容纳。具体边界、取消/fork与读取/回滚合同未闭合前不编码，未授权新阈值/持久字段、默认启用或真实会话操作。整体 planned、默认入口不变；完整原始 Entries 始终保留，不因此增加迁移。
- **范围验收**：真实源码、临时 Go overlay 与 Node 探针均由主控核对；`git diff --exit-code HEAD --` 确认 service/compaction/state_tools/types、provider replay、proto、依赖和批准计划未改；`git diff --check` 通过，输出 `COMPACTION_PRIMARY_COUNTEREXAMPLE_AND_SCOPE_PASS`。用户方向确认落盘后，三份文档中的 `continuous_tail_design`、只读设计状态和证据日志再次核对通过，输出 `CONTINUOUS_TAIL_USER_DECISION_RECORDED_PASS`、`FINAL_USER_DECISION_DOC_AND_SCOPE_PASS`；该验证只证明决策记录和改动范围，不提升压缩功能状态。此次业务代码零新增修改，仓库仅收尾已有 task/process/Design，未执行真实会话、模型、部署、重启、提交或推送。

#### 续办：结构化判别与压缩来源取证（功能未启用；历史过程）

本轮继续第一步 C2B 的其余数据域，不重复已验收 W1，不越过历史读取预算、结构化兼容或压缩映射的未决门槛。主控同步 `task/todo.md` 中 W1 独立切片的完成边界；本轮新增工作仅为两项只读委派、主控合成探针和既有文档收口，没有新增业务实现。

- **委派与验收纠偏**：[结构化引用核对](a8d94b19-99bd-44c7-be03-2f9dffd99767)仅核查 plan/todos schema、生产/读取路径和最小双读草案；[压缩归档来源核对](b8fb1d79-4bbb-44e0-a6f4-c53d5026f005)仅核查 append-only 历史、活动投影与原生归档。串行委派，禁止改仓库/真实数据/配置，主控独占文档写入。首项提出“Blob 未命中后 protobuf 解析成功即旧内联”，主控拒收并运行反例；另指出 JSON 判据不可套作 protobuf 判据、W1 的回滚能力不可覆盖 plan/todos。第二项以缺少显式 Seq 区间断言必须新增持久字段，主控亲读 `compactedPromptProjectionEntries`/`autoCompactionPreservedEntryIndexes` 后退回纠正；实际投影移除集合可重建，不据弱结论扩展 schema。
- **结构化主控探针**：在 `/tmp/mixed-structured-probe.2dpCD5/main.go` 用当前生成类型及真实 protobuf/SHA-256，隔离 HOME 运行 `go run -p=1`；退出0，输出 `LEGACY_PROTO_32_CONFIRMED plan=32 todo=32`、`REAL_SHA256_ACCEPTED_AS_PLAN attempt=167 plan_empty=true unknown_bytes=32`、同样的 TODO 结果与 `STRUCTURED_PROTO_AMBIGUITY_PROBE_PASS`。完整日志 `result.log`。证明合法旧内联和内容引用长度可能重叠，而且真实引用能被当成空 protobuf；不能靠解析成功隐藏缺内容。该探针没有读真实会话或调用模型，不是结构化双读已修复的证据。
- **压缩主控复核**：读取当前 `types.go` 摘要 payload、`compaction.go::applyCompactionToConversation/newCompactionSummaryEntry`、`projector.go::compactedPromptProjectionEntries`。公开客户端 bundle 的实际 SHA-256 与 Design 基线匹配；按真实生产代码核实 windowTail 为待摘要消息数减实际摘要消息数的非负条数，`DIu` 顺序拼接 archive/root，不去重。exec 实际生产位置约2848394/2848559，DIu为19538609，纠正报告近似偏移及省略参数后的伪字面匹配。首次按报告简写精确搜索失败退出1，未作为通过；随后实际源码上下文检查退出0，`COMPACTION_PUBLIC_SOURCE_RECHECK_PASS`，完整 `compaction-source.log`。未执行整个 Cursor/官方恢复，未证明全部路径都不消费 windowTail。
- **已消除与仍未消除的缺口**：原始正文仍在 Entries，实际投影移除集合可由既有算法重建；因此不自动增加压缩持久字段。模型实际摘要输入（含候选与预算裁剪）不等于投影移除集合，原生 archive 与活动 root 的排他映射、摘要标记及连续压缩/取消/fork/回读仍待合同和合成样本闭合。结构化域需要用户确认32字节歧义时的停止边界：候选为已校验 Blob 优先、非32字节保留旧内联、未命中且恰32字节明确失败并保全；此候选会阻止该类旧内联状态继续，尚未获准。新结构化引用若发布，最低回滚目标也须含对应双读，不能借 `07aa83f` 的 W1 root 能力兜底。
- **任务与文档范围**：事实/候选写入系统 Design §19.3d，状态 `not-ready`；`mixed-checkpoint-domain-probe` 只读取证完成，`mixed-checkpoint-structured` 为兼容决策阻塞。C2B 仍待完成，默认 `service.go` 未接 native writer；C2A/C3/C4/真实旧会话恢复未实施。本轮保持原7文件工作树改动，仅进一步编辑已有 task/process/Design，未改 Go 源码/测试、计划、依赖、配置或持久格式；不重跑此前已通过且代码未变的全包/race/vet，只做落盘后的范围、证据和差异核对。

**续办结果**：两项有限取证已由主控纠偏验收，不视为功能交付；结构化兼容取舍需单独确认，压缩继续保持 fact/design gap。既有 W1 为独立源码 `implemented-not-wired`、模拟路径 `verified-partial`，整体仍 planned，用户现场错误未修复验收。未部署、重启、提交、推送或读取/写回真实会话。

#### 本轮实施与主控验收：W1 独立原生编码及确认协议

本轮按用户授权的 `.cursor/plans/官方_byok_混用改进_7be7660b.plan.md` 主控推进，保留开工时四份文档的既有修改。先完成已闭合 C0-W1 的永久失败回归、独立原生编码与定向确认，不自动把有限数据域替换成全部请求的默认 writer。**独立编码和模拟确认已验证，默认入口仍未接线，整体混用仍未交付；用户真实会话的 missing blobs 和三个子任务错误未验收关闭。**

- **分工与范围控制**：[根引用与语义测试](d8776f9a-329f-465b-8818-5f1014687e0d)只写 `projector_fork_test.go`；[有界原生编码](386b77cc-be09-4407-98ce-07be52af116a)只追加 `projector.go` 编码 helper；[确认协议测试](6722365e-870b-4fa4-aa86-bd4a7dd32045)只写 `checkpoint_blobs_test.go`；[独立复审](5465eb26-46a4-45a7-8659-b6e36e985083)只读审查启用边界与实现。生产代码按文件串行，主控是唯一文档写入者，并亲自实现原始条目投影、补强测试、验证原始输出和最终验收。各任务交代输入域、准确函数、固定失败判据、隔离环境、不可改文件和停止条件，未委派整个专项。
- **首次交付纠偏**：根引用任务漏了两条样本，主控退回补齐，不把 19 条与重复实例替代两条验收。完整工具结果复审发现主控早期接缝取自旧回放视图，编辑结果经面向模型的裁剪丢失 `path`；该交付拒收，补永久 RED 后由主控接管改为 `nativeCheckpointMessages` 从有效原始条目取保存正文。块级 `isError` 的测试原先误查结果内部键，已改为块级字段与未知字段检查。主控另复现并修复工具 ID 空白归一化误配和 user 的额外工具身份被静默丢弃。复审确认两个阻塞项关闭；不会照单接受 PASS 自报。
- **永久 RED 证据**：旧默认方法生成的两条、19 条及重复实例在仓库查找处失败，root 为60/45字节内联 JSON，前缀 `7b22636f6e74`，Go退出1，原始 `/tmp/native-root-red-8QP8Tl/red.log`。完整 Write 历史沿独立方法成功投影后，断言失败 `tool result lost path: {"success":{"after_full_file_content":"完整正文"}}`，退出1，证据 `/tmp/native-write-SAWRYh/test.log`。身份/额外字段两项 RED 同样退出1，主控核验具体原因后外层输出 `EXPECTED_IDENTITY_RED_CONFIRMED`，证据 `/tmp/mixed-w1-main.yakIpl/identity-red.log`。根回归随后转向独立原生方法验证；这是旧方法 RED→独立新方法 GREEN，不是默认入口已经转绿。
- **实现内容**：`projector.go` 的独立 `projectNativeCheckpointProjection`/`nativeCheckpointMessages`/`encodeNativeCheckpointRoot` 输出原生单条 `{role,content}` 正文与 raw32 SHA-256 引用；复用回合/user/step 内容图，重复消息实例保留而 Blob 去重，原始参数/完整结果不经 float64 重编码或模型结果裁剪。身份精确配对、结果倒序和重复完整批次保留；reasoning/图片/未知字段/不完整工具/压缩/plan/todos/未解析导入引用等域外输入固定错误，投影及输入完整保全。JavaScript 安全整数、JSON 字符串结果类型与5,000,000/5,000,001字节边界有回归。未改 provider 回放、读入口、持久化 schema、依赖、配置或默认发布入口。
- **读取与回滚基线**：`TestNativeCheckpointProjectionReadCompatibility` 用完整预取的新格式和旧内联格式读取相同文本/工具语义，重复实例不丢；相关旧内联、fork、resume、取消、导入完整性测试继续通过。HEAD=`07aa83f`，主控差异断言确认 `imported_blobs.go`、`token_usage.go`、`prompt/replay.go` 和既有规范化逻辑未改变，匹配最低回滚读取基线的源码能力；没有重建/核验旧安装包，不承诺无预取或其它数据域回滚。
- **实际协议参与与边界**：`TestNativeCheckpointProjectionAcknowledgementsThroughBidiAppend` 将独立投影进入既有队列，捕获真实 SetBlob 消息，在模拟客户端仓库校验哈希；ACK 经真实 Connect HTTP BidiAppend→解码→串行 actor→写确认。最后 ACK 前无 checkpoint/终态，之后严格 checkpoint→TurnEnded→End且仅一次；原生 root 与 turn/user/step 子引用均可解析，迟到重复 ACK 不重复发布，actor 收尾。该 HTTP 仅验证确认上行；未从默认模型运行入口产生原生投影，未调用真实模型、Cursor 或官方服务，不能据此标完整 C2B 通过。
- **主控最终验证**：隔离 HOME=`/tmp/mixed-w1-main.yakIpl/home`，`GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off`，固定 `GOCACHE=/Users/yaogj/Library/Caches/go-build`、`GOPATH=/Users/yaogj/go`。最后代码/测试修改后执行 `go test ./internal/backend/forwarder ./internal/backend/agent/prompt -count=1 -timeout=3m`，两包退出0（17.755s/0.939s）；`GOGC=20 GOMAXPROCS=2 go test -p=1 -race ./internal/backend/forwarder -run '^TestNativeCheckpoint|^TestProjectCheckpointProjection|^TestCheckpoint|^TestCancellationDiscardsUnpublishedCheckpoint|^TestImportedConversationState' -count=1 -timeout=120s`退出0（测试6.493s）；同环境 `go vet -p=1` 两包退出0。原始证据 `packages-test.log`、`race-bounded.log`、`vet.log` 均在该临时目录。初次 race 在大型生成代码编译阶段缓慢，主控仅终止本轮所属编译/测试进程，未记为通过；降低编译资源重试一次后通过，未继续重复验证或跑无关前端/全仓套件。
- **范围与状态核对**：验证批次 `git diff --exit-code HEAD -- ...` 确認默认 `service.go`、actor、`checkpoint_blobs.go`、读取器与 `go.mod/go.sum` 无修改；输出 `W1_BASELINE_READ_AND_DEFAULT_ENTRY_UNCHANGED_PASS`、`W1_PRIMARY_VALIDATION_PASS`，`git diff --check`通过。业务代码仅修改已有 `projector.go`，测试仅修改已有两文件。文档收口后另做一致性/范围/gofmt/差异检查，不重复源码测试。
- **后续有限取证**：[历史读取限制核对](d3503d78-6565-4a3d-b3ff-f1300e9912d2)只读报告现有预算落点。主控亲自核对 `ContentBlobStore.Get/Put` 与预取仓库，确认没有可直接继承的读取数量/总字节/等待期限；报告引用的 provider/gateway 限制不套用到 Bidi GetBlob，读写共用编号/分开等待已是计划规则，不接受报告把它重新列为用户决策。该取证不等于 C2A 设计获批，未实现 GetBlob。

**验收与暂停边界**：`mixed-red-regressions` 的原生根回归与 `mixed-checkpoint-w1-codec` 独立切片已验收归档；W1 源码为 `implemented-not-wired`（默认未接），模拟投影/读取/确认路径为 `verified-partial`。完整 C2B 仍 pending：默认入口同时覆盖推理/压缩/计划待办/进行中工具等域，直接替换成有限 W1 会把这些已有会话变为投影失败，不能从局部 PASS 自动批准这一用户可见变化。下一步是闭合这些数据域及默认切换合同，而不是宣称只剩实机验证；C2A 的预算/取消、C3 的稳定对齐/部分提交、旧会话受控恢复和 C4 的完整父子参数仍分别 pending。没有新增文件/依赖/配置/迁移，没有读取或改写真实会话、打包、安装、重启、commit/push。

#### 独立检查点写出与回滚合同（2026-10-11；mixed-design-contract）

本次只完成用户指定的 `mixed-design-contract` 设计任务，不实施后续 writer，也不修改 `.cursor/plans/官方_byok_混用改进_0ab94bd0.plan.md`。开工已有任务与过程记录修改（真实日志/截图续证），本轮保留这些内容，仅增补现有 Design/PRD/任务/过程记录，未新建仓库文件。

- **交付对象**：系统 Design §19.3c C0-W1 v1 闭合文本/可无损完整工具批次的原生消息编码、raw32 内容引用、完整可达 Blob 图、确认发布顺序、5秒写降级、错误/取消/重复/并发与回滚合同。W1 的 Design Readiness=approved、delivery_status=contract-ready；整体仍 planned，完整 C0/C2B 未通过。作者完成正向/失败/回滚模拟，未做独立评审，不将自审冒充外部复核。
- **新核实的兼容事实**：实际 Cursor 3.15.19 exec serde/构造器把 plan/todos/summary/archive 作为引用读取；当前后端 plan/todo 读写仍是内联 protobuf，archive 投影还误用 summary schema。原生 JavaScript 会舍入超安全整数，工具结果字符串正文是合法 JSON 时 `pi/hi` 会改变其类型；工作台单条 root 超过5,000,000字节会被省略。这些限制记为具体数据域门禁，不凭 Go 内部回放成功承诺完整客户端无损。
- **局部阻塞**：W-STRUCTURED、W-COMPACTION、W-CONTENT、W-NUMERIC、W-RESULT-TYPE、W-IMPORTED 与 W-ID-AMBIGUITY 只约束各自载荷；异步 GetBlob/历史增量/子模型承载未知不成为 W1 的整体前置。没有缩减完整产品目标，没有授权静默删块、数值转字符串、全局 writer 切换或新配置门禁。后续 `mixed-checkpoint-codec` 可先按此锚点拆永久回归及有界实现，完整链路仍按原依赖推进。
- **回滚闭合**：回滚目标按读能力限定为经相同样本验证的 `07aa83f`（1.75.0）源码基线或等价版本；W1 恢复仍要求必需 Blob 完整预取，不能保证无预取/复杂状态/更早版本。SetBlob 已写而状态未发布只会留下不可变孤立内容；状态发布后客户端引用不可因代码回退撤回。保留 context/state、全部 Blob 与切换后新增历史，不恢复旧磁盘快照、不删除会话；内容或读能力不足时保留停止。真实产物/部署窗口需另行授权，本轮无此操作。
- **本轮合成客户端证据**：运行 `node --input-type=module`，按源码摘要和函数界限动态提取实际 exec `pi/hi` 及工作台 `YMs`，隐私值容器、内容仓库和 JSON serde 的外部依赖用合成替身。5条消息（含重复用户消息、完整工具调用/结果）保存为4个不同 Blob，引用加载恢复5条、旧内联加载0条；实际转换断言角色/文本/ID/名称/参数/结果相等，并断言数字/JSON字符串结果限制。退出0，输出 `NATIVE_CHECKPOINT_CONTRACT_PROBE_PASS messages=5 distinct_blobs=4 inline_restored=0`、`NATIVE_JSON_COMPAT_LIMIT_CONFIRMED unsafe_integer_and_json_string_result`、`STRUCTURED_REFERENCES_CONFIRMED plan_todos_summary_archives limit_bytes=5000000`。此为函数级合成合同取证，不是完整 Cursor/官方运行验收。
- **文档修改后的源码基线验证**：隔离临时 HOME、固定已安装 GOPATH/GOMODCACHE/GOCACHE、`GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off` 下执行 `go test ./internal/backend/forwarder -run '^(TestCheckpoint|TestCancellationDiscardsUnpublishedCheckpoint|TestProjectCheckpointProjection|TestContentBlobStore|TestImportedConversationState)' -count=1 -timeout=90s`，退出0，包耗时1.033s。只验证现有确认/取消/旧timer、投影、内容存储及已预取读取基线，不证明新 writer 已实现；没有改业务代码，未重跑无关全仓/前端/race/vet。
- **设计缺陷仍为预期 RED**：复用现有临时 Go overlay，执行 `go test -overlay=/tmp/byok-screenshot-probe.gckLUP/overlay.json ./internal/backend/forwarder -run '^(TestScreenshotNativeRootReferencesResolve|TestProjectCheckpointProjectionBuildsResolvableForkState)$' -count=1 -v -timeout=90s`。Go测试预期退出1、0.467s：既有本地回放对照通过，原生断言仍为 `native root content lookup: missing blobs=2, want 0`（root 95/49字节内联 JSON）。外层明确核验指定失败原因，未把 RED 写成修复通过。两份本轮输出在 `/tmp/mixed-checkpoint-contract.nGTHG5/{baseline.log,native-red.log}`。
- **记录一致性验证**：首次范围断言因 Git 默认转义中文路径使检查脚本退出1，测试结果未受影响；改用 `git diff --name-only -z` 后复验退出0。检查 §19.3c 唯一、局部阻塞/不可撤回/回滚基线均已写入，业务/协议/计划无差异；计划 SHA-256 始终为 `bf9c84f678a291eebf20a4981966ff1b612e889b3aa8a41ac4dbb7f813484519`，`git diff --check` 通过，输出 `DESIGN_SCOPE_AND_PLAN_UNCHANGED_PASS`、`CHECKPOINT_CONTRACT_BASELINE_PASS; NATIVE_WRITER_EXPECTED_RED_CONFIRMED`。记录落盘后已另行完成同范围与状态一致性核验，输出 `MIXED_DESIGN_CONTRACT_FINAL_VERIFY_PASS`；计划、业务代码及既有诊断保持不变，改动仅限四份既有文档。

**收口**：本设计任务完成并从活动认领项移入完成索引；后续功能仍有 feature gap（原生 writer/复杂状态/缺失读取/增量/完整子参数）及 test/env gap（真实官方兼容），不能宣称用户现有 `missing blobs` 已被修复。未部署、重启、改真实凭据/配置/业务数据、commit 或 push。

#### 1.75.0 真实日志与设计差距核对（日志窗口：2026-10-12 UTC）

用户提供 `/Users/yaogj/Downloads/logs`，反馈最新版本的实际效果与专项计划相差甚远。本轮仅分析日志和当前源码，记录已核实事实与缺口，不实现未闭合设计，不修改运行配置、证书、业务历史或原日志，不部署/重启/commit/push。

- **材料与去重**：manifest 为 `app_version=1.75.0`、`mode=basic`，会话 `20261012T003841.157486000Z-a69604a34ce5`。events 共2324条，sequence 1–2324连续；diagnostics 171条逐条等于 events 对应 sequence 的副本，不能累加成独立故障。当前仓库 HEAD 为 `07aa83f`，构建版本同为1.75.0；manifest 无构建 commit，不能仅凭版本号证明运行二进制与 HEAD 完全相同。
- **现场主链事实**：本地主请求 `aa9dc247…` 自00:38:56运行，5次模型调用均收到 provider HTTP 200；前4次 `model_call_final=succeeded`，结束原因为工具调用，第5次被取消。00:39:38.389–38.599派发3个不同 subagent_run_id；随后3个 RunSSE 请求及两次后续 RunSSE 请求存在 `execution_target=official_upstream` 的HTTP完成事件，状态200。外层后端 RunSSE的 `local_runtime` 标签不能否定内层官方透传；HTTP成功不能证明官方业务成功，也不能仅按时间推断全部请求与子任务的一一关系。
- **结果与取消边界**：00:39:46.580、47.773主请求收到两条 `exec_client_message`，47.969之后再次调用模型；basic模式不包含工具结果正文，不能认定两个结果均成功或第三个结果丢失。00:39:50.690收到 `conversation_action`，50.730派发 `kind=cancel`，随后流取消、terminal_error及退订；不能反推取消由用户主动点击，或用最后的取消解释此前异常。
- **检查点与独立噪声**：39次checkpoint Blob派发对应39次ACK，未出现timeout/reject/unmatched；这证明内容确认链有进展，不证明官方能解码完整检查点。TLS握手拒绝87次（api3 55、metrics 27、api2 5）；默认模型接口2次本地502，另有插件/MCP等404。尚无证据把这些独立事件认定为混用异常的唯一根因。
- **实现差距已核实**：`runtime_summary.go:51–57`仍仅在本地Entries为空时导入客户端状态；`projector.go:616–622`仍把本地replay编码直接放入root字段，未切原生内容引用写出；`exec/bridge.go:803–833`选取并发送ModelId，未承载完整参数/独立Max Mode；缺失Blob异步读取尚未接线。任务真值与`releaselog/1.75.0.md`同样明确整链未交付。差距首先属于feature gap，不能以“缺实机验收”概括，更不能把参数快照/预取文本工具读取的隔离PASS当作混用完成。
- **验证与停止条件**：本轮已运行Python日志解析、事件关联、sequence/副本一致性核对及源码/版本只读定位；未重放官方响应或运行修复测试。basic日志缺失入出站正文、子模型参数及业务终态，尚不能建立捕获现场具体业务失败的可重放RED→GREEN回路，因此不猜测具体子任务失败原因并修改代码。下一步先用合成协议链补“父Task→客户端子请求→模拟官方终态→父结果唯一追加”的可观察断言；需要现场对应时仅补最小脱敏错误/终态证据，不要求整份真实prompt或凭据。既定实现顺序仍优先缺失内容异步恢复，再原生写出与增量同步，各切片遵守对应设计门禁。

- **记录落盘验证**：本轮已在文档修改后运行日志事实断言与 `git diff --check`，均通过；只修改 `docs/process.md` 与 `task/todo.md`。本轮未运行 Go 测试，不将日志诊断记为代码修复验收。

**复用教训**：版本号最新不等于专项目标已交付；feature gap与env/test gap分开；官方透传的HTTP200、Blob ACK、内部参数保留分别只能证明各自层级，不能证明跨渠道整链正确。本轮仅完成差距诊断，整体仍为planned，已交付切片保持verified-partial。

#### 界面截图续证：根消息内联 JSON 被当成 Blob 引用

- **界面已确认的失败**：用户补充截图中，三个 Explorer 子任务均为 `Stopped with error`；当前选模显示官方渠道，继续操作时界面提示 `Conversation data missing`、`19 missing blobs`。截图没有时间戳与完整切换过程，不能由当前选模反推最初父/子任务模型。顶部Git命令另报 `not a git repository ... /Volumes`，证明该次命令没有识别到Git仓库；具体工作目录及是否为子任务失败原因未明，不能擅自改工作目录或认为所有错误同源。
- **标识特征**：界面可见的缺失标识前缀反复为 `7b22636f6e74`，十六进制解码是 `{"cont`，与本地消息JSON的content键开头一致。它不是“真实内容已经删除”的证据，而是根消息正文被当成内容引用的强证据。`projector.go:616–622`调用`EncodeReplayMessages`直接赋root；`prompt/replay.go:228–232,265`构造role/content映射后JSON编码。原生消费者按系统Design §19.2取每项作为32字节内容引用，不能直接消费该内联格式。
- **最小失败复现**：仅在`/tmp/byok-screenshot-probe.gckLUP`创建Go overlay和合成两条消息，不改仓库测试或业务代码。真实`NewHistoryProjector().ProjectCheckpointProjection`输出root为95/49字节，两条前缀均为`7b22636f6e74`、`inline_json=true`；按原生内容引用契约从输出Blob集合读取，均`found_in_projection_blobs=false`。测试失败`native root content lookup: missing blobs=2, want 0`；这是同机制的合成复现，不是恢复现场19条真实正文，也不是实际运行整个Cursor客户端。
- **测试证据与盲点**：隔离HOME、固定Go缓存、`GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off`执行`go test -overlay=/tmp/byok-screenshot-probe.gckLUP/overlay.json ./internal/backend/forwarder -run '^(TestScreenshotNativeRootReferencesResolve|TestProjectCheckpointProjectionBuildsResolvableForkState)$' -count=1 -v -timeout=90s`，Go测试预期退出1（包耗时1.312s），外层核验脚本确认失败原因及对照后退出0。既有`TestProjectCheckpointProjectionBuildsResolvableForkState`通过，新原生引用测试失败：本地编解码自洽不等于原生恢复兼容。输出在临时目录`result.log`，未将预期RED表述为修复通过。
- **日志关联边界**：截图请求ID `06e58ca8-249f-471b-8ef9-cf93500f2a34`及界面错误正文不在现有events中。截图补上业务失败事实，但不能逐帧对应已导出官方HTTP200或确认三个子任务均同一根因；此前“结果状态未知”现在对截图中的三个子任务可更正为界面明确错误停止，具体错误原因仍待详情。现有两条exec_result可能承载错误，不能因父模型继续而视为成功。
- **结论与修复验收落点**：已定位并合成复现与现场标识一致的检查点写出格式缺陷（阶段2B）；它不是仅仅缺实机验收，更不是靠重试、改证书或新建聊天完成修复。后续须输出原生CoreMessage内容及其真实引用，保持写确认与旧历史兼容，并把上述原生读取断言固化为永久回归；19条现场缺失与三个子任务的完整因果仍需最小额外证据。当前仅诊断，不启用尚未闭合的写出设计，不改存量会话、不部署/重启/commit/push。

- **截图记录落盘核验**：文档修改后已核对隔离测试原始输出、缺失引用数量与十六进制前缀、截图请求覆盖范围，并通过 `git diff --check`；仓库改动仅为任务与过程记录，业务代码及永久测试均未修改。

**续证教训**：截图业务错误必须与HTTP/ACK分层核对；反复出现JSON十六进制前缀应首先核对引用/正文边界，不能直接归因内容删除；恢复验收必须检查客户端消费合同，不能只用生产者自己的旧解码器验证输出。

#### 完成情况复核（2026-09-30）

- 主会话复核已交付的参数快照、原生文本/工具读取及工具批次规范化，未确认新的业务代码缺陷。本轮改动限于既有 `imported_history_test.go` 和必要任务记录：补强失败原因/阶段断言，将失败保全验证接到真实 Connect HTTP BidiAppend；未新增业务行为、依赖或文件。
- 永久回归覆盖未知消息/内容字段、错误角色/载荷、工具缺失/失配/重复、根引用部分缺失/混合、SHA-256 校验及后段 plan/todo 解码错误；断言具体错误且完整原会话不变。HTTP 失败路径断言返回内部错误、未调用模拟模型、持久会话不变，防止任意提前错误掩盖待测行为。
- 测试修改后使用隔离 HOME、固定 Go 缓存、`GOPROXY=off GOSUMDB=off`：`go test ./internal/backend/agent/core ./internal/backend/agent/bridge/exec ./internal/backend/agent/prompt ./internal/backend/forwarder -count=1 -timeout=3m`、`go test -race ./internal/backend/forwarder -run '^TestImportedConversationState|^TestImportedTurnIDs|^TestRewindImportedTurnPrefix|^TestNormalizeReplayToolBatches|^TestTrimReplayDangling|^TestSubagentModelParam' -count=1 -timeout=90s`、上述四包 `go vet`、改动 Go 文件 gofmt 检查及 `git diff --check` 全批通过，输出 `MIXED_COMPLETION_FINAL_REVIEW_PASS`；编辑器诊断未报错。文档同步后再运行导入/参数/工具批次定向收口及差异检查，不重复无关全仓或前端套件。
- 完成边界保持：参数保留仅到服务端快照/执行桥；历史输入仅支持内容已预取齐全的文本和完整工具批次。缺失 Blob 异步读取、原生检查点写出、同会话增量同步、客户端完整参数/独立 Max Mode 与四种父子组合仍未完成；无法表达的内容仍明确失败。整体保持 planned，已实施路径为 verified-partial。纠正任务摘要中“原生数组转换仍未实现”的旧表述，明确文本/工具数组已交付，其余类型待办。未做真实 Cursor/官方验收，未部署、重启、提交或推送；下一项仍是缺失内容恢复，不把设计缺口当作整个已交付切片失败。

#### 最新交付：已预取文本块与完整工具历史读取

- 实现 `imported_blobs.go` 的 text/tool-call/tool-result 转换与工具批次校验；参数/结构结果保留原始 JSON 和大整数，字符串结果保留原文本。未知/不可表达内容明确失败，不裁块继续。永久失败回归先复现工具失配和额外内容被静默接受，再修复转绿。
- HTTP BidiAppend→导入/保存→真实 PromptCompiler/provider gateway→模拟模型请求验证完整工具历史、结果倒序和参数精度；另验证失败请求不调用模型且原持久会话逐字段不变。测试范围是隔离协议链，不是实际 Cursor/官方或真实 provider。
- [原生历史独立复审](8da7b35d-42b5-479e-9eeb-06c73942d78c)发现分组 ID 触发结果重排；主会话补永久入口回归 RED，并进一步复现重复工具批次持久化3条而非4条。`projector.go` 改为完整单批次不重排结果、已有结果后仅凭实际非空模型调用身份合并交错片段；两项转绿，复审确认关闭。新增同/不同/缺失调用身份对照，保留同一调用的既有合并行为。
- 最终隔离 HOME、固定 Go 缓存并禁下载：`go test ./internal/backend/forwarder ./internal/backend/agent/prompt -count=1 -timeout=3m`、`go test -race ./internal/backend/forwarder -run '^TestImportedConversationState|^TestImportedTurnIDs|^TestRewindImportedTurnPrefix|^TestNormalizeReplayToolBatches' -count=1 -timeout=90s`、两包 `go vet`、`git diff --check` 全批退出0，输出 `NATIVE_TOOLS_REVIEWED_VALIDATION_PASS`；独立复审另跑上述新增顺序/重复/调用身份及既有穿插文本回归，含 race，通过。
- 该输入切片为 `verified-partial`；仍未支持 reasoning/image/file、错误标记、多模态工具结果和调用后的文本。缺失 Blob 异步读取、原生检查点、同会话增量和完整子模型参数链仍待实施；不新增依赖/持久字段，不部署、重启或提交。下一项优先补无预取内容的异步恢复，验收目标为模型输入完整且取消/超时/错误保持旧记录。

#### 前轮交付：原生文本历史读取已完成隔离验收

按系统 Design §19.3a C0-H1 推进阶段2A的输入恢复前置，保留此前参数修复。当前确认并修复：root 内容已经预取齐全时仍被跳过或误当内联 JSON；导入后段失败前就提前改动 token/回合引用/下一回合编号。本轮业务变更为既有 `forwarder/imported_blobs.go`、`token_usage.go`，永久测试在 `imported_history_test.go`；没有新文件、依赖、协议字段或持久化格式。

**修复范围**：解析已校验 SHA-256 的 root 引用，接通原生 user/assistant 字符串消息，保持顺序和重复实例；完整 root 优先于 turns，不再次拼接。旧系统提示不进入本轮模型输入。保留旧内联读取和全部 root 缺失时的既有 turns 回退；部分缺失、混合格式、损坏或尚不支持的数组内容明确失败。全部解码和 entry 编码成功后才更新会话元数据，失败返回 nil entries 并保全调用者会话。本轮不是完整原生 codec，也没有启用 GetBlob。

**RED→GREEN**：`TestImportedConversationStateReadsPrefetchedNativeRootWithoutTurns` 在旧实现退出1（0.662s），失败为已齐全 root 仍被直接 JSON 解码，`invalid character '÷' looking for beginning of value`；修复后同一测试退出0（0.567s）。补齐 root 优先、完整会话失败保全六分支、未知/损坏/数组内容拒绝七分支及恰32字节内联 JSON 的永久测试。调整旧 turns 回退夹具：原夹具错误地把可用 protobuf turn Blob 当作 CoreMessage root Blob，现在改为真正缺失的原生 root 引用；保留原来的回退断言。

**真实入口接线**：`TestImportedConversationStateNativeRootReachesProviderThroughBidiAppend` 通过本机随机端口 Connect HTTP、protobuf/hex 上行、真实 `BidiAppend`/串行处理/导入与文件保存/默认 prompt compiler/provider gateway，到模拟模型适配器捕获 `StreamRequest`。断言三条历史按 user→assistant→user 到达（相同问题出现两次仍保留），当前 user_query 一次、旧系统提示未传入、三条 model_message 已保存；取消并等待模拟 provider 及消息处理器结束。没有访问真实模型、官方服务或用户配置。测试早期曾因33字节夹具、错误动作类型、将 current_user_request 提醒中的相同文字计成重复用户历史而失败，已核实真实 schema/既有提醒规则后只修正测试，不改范围外业务语义。

**验收证据**：临时隔离 HOME，固定 `GOPATH=/Users/yaogj/go`、`GOMODCACHE=/Users/yaogj/go/pkg/mod`、`GOCACHE=/Users/yaogj/Library/Caches/go-build`，`GOPROXY=off GOSUMDB=off`。最终批次执行 `go test ./internal/backend/forwarder ./internal/backend/agent/prompt -count=1 -timeout=3m`、`go test -race ./internal/backend/forwarder -run '^TestImportedConversationState' -count=1 -timeout=90s`、`go vet ./internal/backend/forwarder ./internal/backend/agent/prompt`、`git diff --check`，批次退出0，输出 `NATIVE_ROOT_READ_VALIDATION_PASS`。主会话复审业务 diff 和测试清理逻辑；编辑器诊断无报错。未新增独立评审，不将自审记成外部验收；未跑无关前端或整仓套件。

**状态与下一步**：C0-H1 的源码/模拟入口链为 `verified-partial`；整体混用功能仍为 planned，完整 C2A/C2B/C3/C4 未完成。下一步补齐原生内容数组转换并接缺失 Blob 异步读取，目标为没有 preFetchedBlobs 时也能完整恢复模型输入，且取消/超时/错误不启动模型；随后推进原生检查点写出与增量同步。此步骤只证明已预取文本历史可读，不能宣称真实官方切换或工具/推理/图片/文件已恢复。所有修改保留在工作区，未部署、重启、提交或推送。最后文档落盘后另做定向回归及状态/差异复验。

#### 前轮参数保留：已从设计进入永久回归与修复

用户要求基于当前代码和文档跨过设计门禁、向前推进。本轮落实计划“未闭合项只阻塞相关工作包”：闭合系统 Design §19.4b C0-P1，仅实施已经明确的“参数键值保留及深拷贝”，不擅自通过整个 C0，不启用新的父子关联或官方正文改写。开工工作区已有四份 docs/task 文档修改；本轮业务变更限于 `internal/backend/agent/core/types.go`、`internal/backend/forwarder/service.go`，测试落在既有 `lifecycle_test.go`，没有新文件/依赖，也没有修改真实数据、配置、客户端或运行实例。

**RED→GREEN 证据**：先新增 `TestSubagentModelParametersRemainDistinctAfterInboundDecode`，沿真实 `decodeInboundIntent(run_request)` 比较同模型 low/high 选择；旧源码退出1，失败为“子模型 low/high 参数经真实入口解析后成为相同状态，参数键值已丢失”（0.597s）。保留完整参数序列并深拷贝后，同一命令退出0（0.683s）。补齐5个测试，覆盖参数顺序/重复/空字符串/nil/未知 protobuf 字段，客户端源对象、克隆、lookup 返回值的独立所有权，inherit/disabled/无效覆盖的原有选择规则及日志摘要不泄露参数值。

**接线证据**：`TestSubagentModelParametersReachTaskBridgeAsIsolatedSnapshot` 沿请求解析→`handleRunIntent` 初始化→stream 参数保存→真实 `handleToolInvocation(Task)`→真实执行桥（外包捕获器）核对 high/Max Mode 与子模型 ID，并修改桥接副本证明父 stream 不受污染。启动使用 prewarm 开关抑制 provider；这不是完整 HTTP、真实 Cursor 子请求或官方运行证据。解析、保存、派发和查找都复用同一 `Clone`，派发读取在 stream 锁内完成；`SubagentArgs` 仍只有模型 ID，不能声称客户端最终参数已补齐。

**本轮验收**：隔离临时 HOME、保留本机 Go 缓存、设置 `GOPROXY=off GOSUMDB=off`。`go test ./internal/backend/agent/core ./internal/backend/agent/bridge/exec ./internal/backend/forwarder -count=1 -timeout=3m`、`go test -race ./internal/backend/forwarder -run '^TestSubagentModelParameter' -count=1 -timeout=90s`、`go vet ./internal/backend/agent/core ./internal/backend/agent/bridge/exec ./internal/backend/forwarder` 和差异格式检查的整批命令完成、退出0。源码/测试修改后运行过验证。最终收口核验使用 `go test ./internal/backend/forwarder -run '^TestSubagentModelParameter' -count=1 -v -timeout=90s`、`git diff --check` 和 `git status --short`，必须在最后一次文档写入后执行；核验范围仅为参数保留切片及工作区差异，不能证明整个混用功能完成。没有运行无关前端、独立 module 或整仓构建。

**状态与下一步**：参数保留切片的内部合同已验收；阶段1开始，四项回归只完成参数丢失这一项。混用完整功能仍为 planned，父子参数链至多 verified-partial；历史读取、检查点格式、增量对齐和子请求参数承载仍未修复。下一步直接闭合原生根消息编解码的输入/输出、旧格式读取和错误合同，然后落对应永久回归，继而接 GetBlob 异步读取；不继续把它们阻塞于四组合参数调查。新历史写出、对齐/崩溃恢复及官方正文改写仍按对应 C0 审核。未部署、重启、提交或推送。本轮未新增委派评审，复杂历史和承载设计仍保留独立审查要求。

#### 前轮取证记录（历史过程，不是本轮修复验收）

用户授权主会话主持分阶段执行并验收委派结果，保持最小改动与范围约束。开工 `git status --short` 无输出；本次仅更新既有 PRD §17、系统 Design §19、`task/todo.md`、本文及计划，不改功能、schema、依赖、真实配置或 Cursor 安装，不部署/重启/commit/push。`docs/lessons.md` 不存在，未为此新增文档；本专项更正直接记入对应设计和执行记录。

**委派及验收**：并行安排 [原生消息核查](d5dbe311-191c-4905-900b-cd24e23ad9a5) 和 [子模型参数核查](4057c515-d08a-4b9b-a023-5f02eeb16f78)，均限定只读客户端发布代码/指定后端文件、合成临时探针、禁止真实数据和功能修改。主会话逐段核对真实代码，未直接接受其结论：要求参数任务将手工等价实现/打印输出改为动态提取原方法及断言，纠正非 fork Max Mode 的全局配置来源和空参数的偏好优先；另亲自发现 reasoning 经 `unknown` 包装保留，纠正仅因 `hi` 缺少同名 case 就认定其不支持的推断。

**本次实际验证**：主会话运行 `node /tmp/mixed_model_probe/probe_assert.mjs`，输出 `SUMMARY pass=11 fail=0`。探针动态提取当前客户端的模型配置及变体选择方法，合成目录断言 low/high 变体串不还原、普通模型显式参数可区分、空参数先取全局偏好、无偏好才取目录默认；仅替换反应式环境，不运行完整 UI。早期手工探针不作为最终消费链证据。

主会话另执行 `node --input-type=module` 合成探针，按源码锚点提取 exec 包 `class oi` 至 `function fi(e,t)` 之间的内容类型和 `pi/hi`、`LH/OH`，以及工作台 `YMs`：输出 `PRIMARY_NATIVE_PARTS_PASS`、`PRIMARY_NATIVE_REFERENCES_PASS`，整条命令退出 0。断言 reasoning/redacted-reasoning 经内部 unknown 往返、toolCallId/toolName/args/result 保留、image/file 的 Uint8Array 往返；以同两条 CoreMessage 构造 SHA-256 内容仓库，raw32 引用恢复2条，旧内联 JSON 恢复0条。隐私值容器、内容仓库及外围依赖为合成替身，验证消息结构和引用合同，不证明隐私策略、完整客户端或真实官方服务。脚本是临时取证，C1 仍需建立不依赖本机 Cursor 安装的永久回归。

**用户决策与续查**：用户选择保留完整参数目标，继续只读设计和验证替代方案，不以拒绝子任务替代修复；已同步 PRD、Design、任务和计划。续查发现工作台 `ODg` 可输出父请求/工具调用 header，但 `_deriveLineageFromParent` 取 generationUUID，不能直接当作网关传输 request_id。主会话拒收“现有内存已完整保存参数”（解析已丢键值）与“官方不改正文也能补参数”（现有路径只是透明转发）的过宽结论，接管后续关联核查。候选与剩余证据缺口见 Design §19.4a，不授权新增关联或正文改写。

主会话进一步沿实际 `_runSubagent` 读到提交前重建逻辑，纠正“创建阶段等于最终提交”的遗漏：最终 Max Mode 来自已加载父会话，resume 可按条件保留旧子模型或使用新模型。动态提取该原始代码片段及 `_deriveLineageFromParent`，配合前述真实配置方法和合成父/子对象，执行 `node --input-type=module`，输出 `PRIMARY_SUBAGENT_SUBMIT_PASS`、`PRIMARY_LINEAGE_SOURCE_PASS`，退出0。此项补核保持“变体串不会还原参数”的结论，但不将创建阶段局部证据冒充完整提交路径。

**结果与边界**：原生 root 引用和内容块合同已核实；原计划“目录变体字符串即可承载本地子模型参数”的前提被否证，已在计划与 Design 更正。存储复核发现现有锁内保存无读取基线复查，context/state 为顺序单文件替换，不可宣称已有同步原子事务。C0 仍未通过：历史预算/对齐/压缩/回退/恢复和回滚合同待闭合；子模型完整参数目标已确认，具体替代承载仍待设计与证据；真实官方端到端仍属 test/env gap。没有运行 Go/前端/全仓套件，因为没有功能变更，不将历史临时 PASS 当作修复验收。文档检查曾发现两处新增末尾空行，修正后 `git diff --check` 和五份文档状态/范围检查通过。下一步按 Design §19.3/§19.4a 补齐历史合同及可靠父子关联证据，相关设计批准后才进入永久失败回归与功能编码。

**续查结论（仍是阶段 0，未进入编码）**：两项限定只读调查分别回报历史同步与父子参数链，主会话复核 `proto/agent_v1.proto`、`imported_blobs.go`、`token_usage.go`、`projector.go`、`file_store.go`、`rewind.go`、`service.go`、`agent_action.go`、`agent_route.go`、`client.go` 和客户端工作台的原始片段。核实本地导入仍只在 Entries 为空时发生；内联 turn 没有可持久的引用身份；summary 有消息时不单独建 summary entry；回退按 turn 数截断导入 ID 并覆盖 entries；context/state 顺序写入并非跨文件事务。否决调查建议的“用 SHA-256 引用集合直接当跨渠道消息身份”：相同内容消息可重复、本地编码可改变摘要。参数链核实父 generation 与 attempt 的 ID 不必相同，网关只按每个子请求的自身模型和身份选出口，纯官方父无本地 Task run 记录；否决“BYOK 父必使官方子被本地路由”的无条件推断。仍须调查父子头在实际传输中的连通、纯官方父参数快照、官方正文局部重写、跨文件崩溃恢复及稳定对齐。以上仅源码取证和更正文档，没有永久回归或功能修复；C0 的 `Design Readiness=not-ready`，用户目前不能依赖混用修复。下一步先收敛历史合同和子模型承载的最小方案并申请批准，再按 C1–C5 顺序实施。未碰真实数据/配置，不部署、重启、提交或推送。

**用户补充选择**：允许把严格校验父子关联/参数来源后，仅对官方子请求 `RequestedModel` 的参数与 Max Mode 做局部改写纳入 C0 设计讨论，不授权立即编码；其余请求及字段维持原样透传。还需证明纯官方父参数来源、重试/并发/恢复关联、帧压缩与未知字段保留和出错后的安全状态，之后提交完整设计确认。该选择不改变保留完整参数目标。

**收口范围说明**：本轮交付对象仅为阶段 0 的部分取证与文档记录；C0 和后续功能阶段均未完成。文档写入后须另行执行差异格式、修改范围和状态一致性复验，不能以写入前的检查替代。

### 模型启停与共享入口默认公开（2026-09-24；verified-partial）

用户确认停用影响 Cursor 等全部入口，默认公开原模型名，重名仅冲突项加稳定后缀，已写入工作决策基线 §10.10 和系统 Design §14.11.3a。实现旧模型缺省启用、模型列表/编辑启停、Cursor/CLI 目录与旧 ID 拒用、fallback 跳过停用渠道，以及 Gateway 动态默认公开、保留旧自定义公开名和显式取消公开。仍复用现有配置分区保存与 Gateway token，不新增依赖、迁移脚本，不触碰真实用户配置。

主会话核查并修复两个反例：前端冲突后缀可能占用另一个模型本应保留的默认名；Go 将超过 128 字节的自定义公开名静默截断。两者均先新增失败回归再修复。隔离 HOME、复用本机 Go 缓存且禁止依赖下载时，修正回归后六个相关包最终测试及六包 vet 均通过。前端配置投影测试、production build、`git diff --check` 通过（构建仅有 localstorage 与 bundle 体积告警）。浏览器以合成内存数据检查 3 模型仅列 2 启用项、同名区分后缀、取消公开偏好与模型列表开关草稿；没有调用 Wails 保存桥接或真实上游；预览进程已停止。原定委派接口曾返回 503，未将其不确定状态作为验收证据。

状态为 `verified-partial`：代码/隔离模拟路径已验证，真实 Wails 保存/重载、Cursor 和外部 Gateway 客户端的最终调用仍属 test/env gap；未部署、重启或 commit/push。后续需另行安排真实配置副本与客户端验收，不以本轮测试代替实机结果；活动记录见 `task/todo.md` 同名节。

### 本机日志异常分诊与检查点过早超时修复（2026-09-21；verified-partial）

**授权与执行边界**：用户要求主控安排独立调查及当前明确风险的最小处理。三个调查分别覆盖检查点、模型/控制面/TLS、日志配额；主控复核原始日志并统一决策，只有已得到失败回归的本地 timer 标识重用缺陷进入修复。没有新增依赖、抽象、兼容层或迁移脚本；没有修改真实配置、证书、账号或日志，没有部署/重启、版本升级或 commit/push。

**取证口径及更正**：真实目录 `~/.cursor-local-assistant-v2/logs` 有 12 个 diagnostics 分片、24 个 trace 会话，先前“11/26”不准确。重点固定在主会话 `20260911T101629.967688000Z-94cff1bba964` 最新分片 `diagnostics-20260921T174246.704727000Z-000010.jsonl`，UTC `2026-09-21T17:42:46.704664Z` 至 `2026-09-22T03:58:54.477331Z`，sequence ≤ 9452300：9470 条、294 error/9176 warning。按 session+sequence 核对无重复，按 model_call/http_request 区分同链多层记录；异常分片不含普通成功事件，不能计算完整失败率。排查期间新增日志不并入统计。

- **P1 检查点**：230 次 `checkpoint_blob_timeout`、230 次 `checkpoint_blob_sync_skipped`、602 次 `checkpoint_blob_result=unmatched`。这是等待客户端 `SetBlobResult` 确认，不是已证实本地磁盘写入缓慢。诊断分片过滤掉 info 级 dispatch/成功 ACK，所以不能断言全部写入失败。旧完整 trace 第 41937–42028 行，同请求新 blob 发出后约 270ms，下一次甚至不足 1ms 就 timeout，而正常等待值是 5 秒；迟到 ACK 被记 unmatched。此异常足以建立针对过早超时的最小隔离复现，不证明全部 230 次同源或真实数据已丢失。
- **P1 模型最终失败**：8 条 summary、8 条 terminal、8 条 fallback 是 8 个 model_call 的多层记录，不能算 24 次故障。8 个 fallback 事件均 `fail_fast`（4 context_done、3 output_observed、1 chain_exhausted），无实际切渠道成功证据。明确 `model_call_final` 为 2 failed/1 partial：`c2e51372…` 两次 HTTP 502 耗尽，摘要 `Upstream service temporarily unavailable`；`88ac46a5…` HTTP 200 后 provider_terminal/failed，摘要缺失；`9a938108…` 为 partial，不能当完整成功。另有 4 个 context_canceled，不等同已证实用户主动取消；1 个 max_output_tokens 缺最终记录，另两个只有 retrying 的调用终态未知。真实渠道排查与修改重试/fallback 不在本轮修复范围。
- **P1 观测不足**：主 events 停在 `2026-09-11T12:34:54.877038Z`、sequence 1539957，app 同时停写；diagnostics 持续增长。只读日志额度为 2048MiB/30 天，异常预留 256MiB，普通额度 1792MiB；实测普通用量约 1791MiB 加 1MiB 元数据预留，符合既有额度降级合同。进程仍持有主日志句柄，长期 open 不是进程停止或内存泄漏证据；其余 23 个历史 open 也受现有保护规则限制。`dropped_events=276372` 是队列入队失败的累计快照，不是本窗口增量，更不是 quota 拒写总数，不对逐行值求和。恢复普通日志取证需要另行确认受控操作，不删除日志、不擅自扩大额度或改变回收策略。
- **P2 Dashboard**：9 个 GetManagedSkills、1 个 GetEffectiveUserPlugins 独立请求是 upstream status_code=0→backend/mitm 本地 502。样本行 1155–1157、3461–3463；没有收到上游 HTTP 状态，不可认定官方返回 502，也不可归因未登录的旧编码问题。已登录 `ForwardToUpstream` 事件缺明确失败阶段/摘要，需进一步受控取证，不擅自失败回空数据。
- **P2 TLS**：7134 次入站 `client_unknown_ca`，有目标域名而无对端进程身份，不能认定是非 Cursor 进程或不影响业务。先明确客户端来源，再决定信任配置；本轮未改 CA。遥测/埋点 404 仅报告，不扩大为兼容接口开发。

**失败复现与最小修复**：新增 `TestCheckpointBlobStaleTimerAfterPublishDoesNotSkipNextPending`，通过真实 queue A→ACK/publishReadyCheckpoint→queue B→handleTimerEvent(A 旧事件)，旧源码稳定失败 `stale timer skipped B pending=false writes=0`（退出 1）。根因为 clear/delete 后，下次按 key 递增重新从 1 开始，尚未消失的旧 timer 可匹配新 pending。修复仅在 `ActiveStream` 增加 `NextTimerToken`，`scheduleStreamTimer` 在既有锁内递增后赋值到 `TimerTokens[key]`；clear 仍删除键，不积累已清理的键，也不因 map 重建重用计数。生产差异仅 `actor.go` +3/−2、`types.go` +1；既有测试文件 +149。回归同时断言 B ACK 正常发布、C 当前有效 timer 仍使未确认 checkpoint 超时而不发布。保留 5 秒期限、ACK 齐全才发布与真正超时的降级语义。

**实际验证**：隔离临时 HOME，保留本机 GOPATH/GOMODCACHE/GOCACHE，设置 `GOPROXY=off GOSUMDB=off`，不访问真实业务目录。目标新回归先 RED（0.608s），修复后 GREEN（0.720s）；主控运行 `go test ./internal/backend/forwarder -count=1 -timeout=3m` 通过（18.032s），以及 `go test -race ./internal/backend/forwarder -count=1 -timeout=3m -run 'TestCheckpointBlobStaleTimerAfterPublishDoesNotSkipNextPending|TestCheckpointBlobTimeout|TestCheckpointBlobSync|TestCancellationDiscardsUnpublishedCheckpoint'` 通过（1.740s）。完整验证进程退出 0、输出 `CHECKPOINT_VALIDATION_PASS`；`git diff --check` 通过。没有跑无关模块、前端构建或全仓测试。早期调查一次缓存未导出导致离线依赖查找失败，改为显式保留缓存后相关测试正常；该次失败不作为通过证据。

**检查点专项续办（本轮，最多两个并行任务）**：用户将范围收敛为“检查点过早超时”一项。主控核实既有修复仍在工作区，安排一项独立源码复审和一项隔离验证，均实际返回成功结果。独立复审未发现阻塞问题，覆盖同 stream 的标识生命周期、map 重建、锁、共享 provider/shell/orphan timer 兼容和回归测试判别力；上一轮三次 503 导致的独立复审缺口已解除。没有继续修改运行逻辑，仅给 `NextTimerToken` 增加“同一流内递增；清理或重建 TimerTokens 时不得重置”的行内说明。

**本轮验证证据**：隔离 HOME、复用现有 Go 缓存并禁用依赖下载，以 `/tmp/ckpt-overlay.tw2xLv/overlay.json` 临时映射旧 `actor.go` 逻辑，不回退或覆盖工作区。`go test -overlay=/tmp/ckpt-overlay.tw2xLv/overlay.json ./internal/backend/forwarder -run '^TestCheckpointBlobStaleTimerAfterPublishDoesNotSkipNextPending$' -count=1 -v -timeout=2m` 预期退出 1（0.991s），失败为 `stale timer skipped B pending=false writes=0`；去掉 overlay 的同一命令退出 0（0.447s）。`go test -race ./internal/backend/forwarder -count=1 -timeout=3m -v -run 'TestCheckpointBlobStaleTimerAfterPublishDoesNotSkipNextPending|TestCheckpointBlobTimeout|TestCheckpointBlobSync|TestCancellationDiscardsUnpublishedCheckpoint'` 的 9 个用例通过（1.715s）。主控读取并核实三份实际输出 `/tmp/ckpt-overlay.tw2xLv/{red,green,race}.stdout.txt`。本轮没有重复全仓或无关模块验证。

**最终落盘验收命令**：文档及注释落盘后，在隔离 HOME、复用现有 Go 缓存且禁止依赖下载的环境中执行 `go test ./internal/backend/forwarder -run '^TestCheckpointBlobStaleTimerAfterPublishDoesNotSkipNextPending$' -count=1 -timeout=2m`，并执行 `git diff --check`；这些检查不构成真实运行实例验收。

**未完成缺口与状态**：检查点专项的源码修复、独立复审及隔离验证已完成；未打包/替换/重启运行实例，真实 Cursor checkpoint 链路仍属于 test/env gap，整体保持 `verified-partial`，不能表述为现场所有过早超时均已消失。下一步仅需另行确认部署验收窗口与必要的日志取证方式。模型失败具体远端原因、Dashboard 失败阶段、TLS 进程身份及日志配额处理均不属于本轮，不追加调查或修改。

**复用教训**：日志级别不是业务结果；字段值出现次数不是独立故障数；fallback 事件不证明切换成功；502 必须区分上游响应与本地映射；WARN/ERROR 分片缺少成功事件不能据此推断零成功；`open` 与累计 dropped 字段必须结合运行进程及生产端口径解释。

### 1.72.2 模型切换 imported replay Blob 兼容修复（2026-09-11；verified-partial）

**触发与日志证据**：用户提供 `/Users/yaogj/Downloads/logs 2`，现象为同一 Agent 会话先使用模型 A 完成讨论和任务，再切换高级模型分析时出现 `[internal] decode imported replay messages: invalid character '>'/'h' looking for beginning of value`。导出中找到请求 `d97857ea-9374-4ad2-8f81-74c2133ac34e`：`run_request` 的原始 Bidi 数据长 7,773,530 字节，解码成功后约 0.5ms 即进入 `dispatch_error(kind=run)` 并返回 500，随后 heartbeat 仍为 200；该请求没有进入 provider 调用。用户列出的另外三个请求 ID 不在本次导出中，payload 因配额降级未保留正文，所以无法从日志直接恢复报错字节。

**根因**：Cursor 当前本机 Agent runtime 的 `fromConversationStateStructure` 对 `rootPromptMessagesJson` 中每个元素调用 `getBlob`，再把 Blob 内容反序列化为 `coreMessage`，说明该字段在当前客户端中承载的是内容寻址 Blob ID。网关 `importedConversationStateModelMessagesWithBlobs` 原先无条件把这些元素交给 `DecodeReplayMessages` 做 JSON 解码，导致 32 字节 SHA-256 ID 的随机首字节被报告为 `>`、`h` 或其他非法 JSON 字符。模型切换/会话 fork 首次导入 `conversation_state` 时触发该路径。日志中的独立 `server_5xx status=502` 是 provider/上游错误，不是本地 replay 解码失败的原因。

**最小修复**：`internal/backend/forwarder/token_usage.go` 仅在 `root_prompt_messages_json` 的全部非空元素均为 32 字节 Blob 引用且 `turns` 非空时，跳过旧 JSON replay 分支并落入现有 Blob-aware turns 导入路径。普通非 JSON、JSON/Blob 混合内容，以及没有 turns 可回退的 Blob 引用仍保持错误，不静默丢失历史；未新增依赖、配置、协议抽象或迁移逻辑。

**回归与验证**：新增 `TestImportedConversationStateFallsBackFromBlobRootPromptsToTurns`，修复前稳定失败并复现同型错误：`decode imported replay messages: invalid character '\u008b' looking for beginning of value`；修复后恢复父会话 user/assistant 两条消息。另增加普通非法 replay 和无 turns Blob 引用继续拒绝的边界用例。最终 `go test ./internal/backend/forwarder -count=1` 通过（18.388s），`go vet ./internal/backend/forwarder` 与 `git diff --check` 退出 0。

**边界与交付状态**：交付状态 `verified-partial`。本轮未安装、部署或重启 Gateway/Cursor，未执行真实桌面“模型 A→高级模型”切换验收，未修改用户日志/配置；代码与文档已提交并推送（版本 1.72.2）。范围外的 provider 502 只记录，不处理。版本元数据（config.yml、darwin Info.plist、Windows/Linux 构建资产）对齐 `1.72.2`，发布说明见 `releaselog/1.72.2.md`。

### 1.72.1 OpenAI Responses 流式 [DONE] 兜底收口修复（2026-09-10；verified-partial）

**触发与结论**：修复 Responses 流仅收到 `[DONE]`（缺 `response.completed`）时的两条缺陷路径：普通成功收尾不补发 `TurnFinished` 导致客户端等待终态直到超时；`completeTool` 因参数非法 JSON 静默跳过后，`[DONE]` 兜底路径不再复查工具累加器，截断的 `function_call` 参数流被误判为普通成功收尾。

**修复内容**：`internal/backend/agent/model/openai.go`/`streamResponses`：`completeTool` 参数不完整时返回 `newStreamTruncatedError("openai", nil)` fail-closed，不再静默跳过；`[DONE]` 兜底路径先复查全部 `tools` 累加器，任一参数未收口即按流截断 fail；全部收口且尚未发 `TurnFinished` 时兜底补发（无工具普通成功默认 `stop`，已发工具完成保留空值交由 `effectiveFinishReason` 归一为 `tool_calls`）。正常 `response.completed` 终态路径与 Chat 路径行为不变。

**回归测试**：`TestOpenAIResponsesDoneWithoutCompletedEmitsTurnFinished`（仅 `output_text.delta` + `[DONE]` 仍发出 1 次 `TurnFinished` 且 finish reason 为 `stop`）、`TestOpenAIResponsesDoneWithIncompleteFunctionCallTruncates`（`function_call` 参数半截后 `[DONE]` 判定流截断 `missing completion marker`，不发 `ToolLikeCompleted`/`TurnFinished`）。

**验证证据**：`go test ./internal/backend/agent/model/ -run 'TestOpenAIResponses' -count=1` 通过。证据边界：Host 本地模拟上游证明两条兜底路径行为；真实上游截断/正常混合实机验收待后续窗口。

**边界与交付状态**：交付状态 `verified-partial`。未改变 Chat 路径、Anthropic 适配器、重试/fallback、证书与账号业务逻辑。版本元数据（config.yml、darwin Info.plist、Windows/Linux 构建资产）对齐 `1.72.1`，发布说明见 `releaselog/1.72.1.md`。

### 1.71.2 日志增强复核与范围内部署缺陷修复（2026-09-10；verified-partial）

**复核触发与结论**：用户要求复核完成情况并修复问题。本次对已实施的日志增强做独立只读复核，确认“已全部完成”的表述证据不足：先前收口只跑了定向测试与构建，未覆盖配额拒绝、持续轮转、异常队列预留和逐条追踪到真实入口的边界。复核确认并修复以下范围内缺陷。

- 普通写入准入与回收：manifest 原先忽略准入返回值，在普通分区被保护文件占满时仍会写盘；现改为真正拒绝超额写入，失败时保留上一份完好 manifest，临时文件在写入/权限/重命名任一失败时清理，任一写入失败都使缓存用量失效并在下次准入重新扫描；关闭时 manifest 落盘失败不再被静默吞掉，而由 `Status` 和关闭返回值上报。app 与事件写入保留普通分区内既有的 1 MiB 事件预留，仅供元数据与原子替换使用，总额度不变。
- 异常分区轮转：此前预留检查在追加之前执行，目录一旦接近 D 就再也不会触发轮转，形成永久冻结；现改为先回收最旧封存分片，必要时封存当前写入器自己的分片后重试准入，仍超出才丢弃并报告。超大单条记录不再先删除历史分片。其他写入器的活跃分片通过预算内的活跃路径登记得到保护，日志轮转不再删除同目录其他写入器正在使用的文件，且不再跟随或删除 symlink。
- 未知 manifest 保护：回收只接受受支持的 schema 版本（v1/v2）和已知 mode（full/basic）且身份与目录一致的已结束会话；未知 schema、未知 mode、身份不符或开始时间为零的会话一律保留。
- 队列异常预留：原先普通事件可以占满整个队列，导致 WARN/ERROR 在队列饱和时被丢弃。现保留单个 FIFO 与原有 `QueueSize`，普通入队不得占用 `max(1, QueueSize/8)` 的异常预留；队列丢弃总数维持原口径，异常队列丢弃另计入 `DiagnosticDropped` 并在排空或关闭后保持可见；`off` 模式不启用预留。
- 消费端完整性：跨全部输入路径统一排序，确保 trace 事件先于异常副本装载，full trace 的 `payload_ref` 不再因输入顺序丢失；冲突识别改用净化前事件的规范化摘要，只忽略 `payload_ref`，仍保留指向敏感差异的冲突报告但不保存原始数值；仅有异常分片（含缺身份记录）时通过既有 warning、报告与 GUI 总览提示材料不完整，不输出原始会话标识。
- checkpoint 拒绝 ACK：此前把 blob key 的十六进制和客户端任意错误正文写入 `error_summary`，会进入事件、异常副本和应用日志白名单；现只记录固定类别 `client rejected checkpoint blob`，待确认 checkpoint 丢弃与业务终态行为不变。

**验证证据**：隔离 HOME 下运行根模块定向测试、共享状态 race 与 vet，最终收口输出 `FINAL_ROOT_REVIEW_PASS`：`go test -count=1 -timeout=3m ./internal/observability ./internal/logsink ./internal/logger ./internal/backend/forwarder ./internal/client` 五包 `ok`；`go test -race -count=1 -timeout=3m ./internal/observability ./internal/logsink` 两包 `ok`；`go vet ./internal/observability ./internal/logsink ./internal/backend/forwarder` 退出 0。分析器侧运行 `go test -count=1 -timeout=3m ./internal/load ./internal/report ./internal/gui ./internal/analyze ./internal/project`、`go vet ./internal/load ./internal/report ./internal/gui ./internal/analyze` 与 GUI 前端 `npm run build`，均通过。新增回归包括：`TestReservedHeadroomKeepsTerminalManifestWritable`、`TestManifestRewriteRemovesTempAfterFailedRename`、`TestManifestRewriteCountsLeftoverTempAtNextAdmission`、`TestClosedWriterRewriteDoesNotReclaimOwnSession`、`TestReclaimableManifestAcceptsKnownSchemaVersions`、`TestNormalReclaimRemovesKnownV1Session`、`TestDiagnosticsReclaimsSealedShardsInsteadOfFreezing`、`TestDiagnosticsOverlappingWriterActiveShardSurvives`、`TestDiagnosticsSealOwnActiveShard`、`TestNormalReclaimProtectsUnknownManifests`、`TestRotatingFileCleanupKeepsProtectedShards`、`TestRotatingFileCleanupSkipsSymlinkedShards`、`TestRecorderQueueReservesDiagnosticSlots`、`TestRecorderQueueReserveClampsWithTinyQueue`、`TestRecorderQueueReserveDisabledInOffMode`，以及分析器的跨输入顺序、原始字段冲突和材料不完整用例。修复 ACK 泄露时先以 `TestCheckpointBlobEventsDistinguishRejectAndUnmatchedAck` 复现失败（断言拒绝 ACK 只能记录固定类别），再改为固定类别使该用例通过。

**边界与交付状态**：交付状态保持 `verified-partial`。本轮未重新打包，现有 `bin/release/1.71.2/cursor-byok-1.71.2-macos-arm64.dmg`（`79ce4e99…`）早于本次修复，不能作为本次修复的验收产物。未安装或替换运行实例、未重启、未读取或修改真实日志与配置、未 commit/push。真实 checkpoint ACK/超时、客户端 CA 信任来源、上游中断断点以及桌面/浏览器交互仍未验证。范围外问题仅在复核中记录，未做修改。

### 1.71.2 日志增强实施收口与本机构建（2026-09-10；verified-partial）

**实施结果**：已按工作决策基线 §5.5 / LOG-ENH-1–4 和系统架构 §14.4 / DESIGN-LOG-ENHANCEMENT-20260910 完成计划内日志增强。异常诊断副本纳入现有总额度 B 并预留 `floor(B/8)`；app、trace/payload、diagnostics 共用预算协调和降级状态链。WARN/ERROR 副本写入受管 diagnostics 分片；普通分区按过期受管日志、closed/full trace、closed/basic trace、旧 app 分片回收，保护活跃分片、未知或损坏 manifest、归属不明文件和 symlink。分析器按 `(app_session_id, sequence)` 稳定合并副本，优先保留 full trace 的 `payload_ref`，真实内容冲突仍报错；checkpoint 使用专用安全字段 `checkpoint_result`，生产端 human sink 与分析器端均执行白名单和脱敏。GLM、checkpoint 恢复业务逻辑、证书信任及上游请求、重试、fallback 行为未改变。

**验证结果**：隔离 HOME 下完成根模块相关定向测试、observability/logger 与 logsink race、受影响包 vet；`go test -count=1 -timeout=3m ./internal/observability ./internal/logger ./internal/logsink`、`go test -race -count=1 -timeout=5m ./internal/observability ./internal/logsink`、`go test -count=1 -timeout=3m ./internal/backend/forwarder ./internal/backend/server/upstream`、`go vet ./internal/observability ./internal/logger ./internal/logsink ./internal/backend/forwarder ./internal/backend/server/upstream ./internal/client`、`cd tools/log-analyzer && go test -count=1 -timeout=5m ./internal/...`、`cd tools/log-analyzer && go vet ./internal/...`、`node frontend/scripts/test-config-projection.mjs`、`gofmt -l` 和 `git diff --check` 均退出 0。forwarder 全包测试曾发现通用 `result` 字段过宽，改为 `checkpoint_result` 后重跑通过；未用不同请求后续成功冒充原请求恢复。

**只读复核与修复**：收口前对本轮 diff 做独立只读复核，发现三处范围内部署缺陷并已修复：普通分区回收原先按 closed/full、closed/basic、旧 app 分片三个独立层级删除，与批准的“closed/basic 与旧 app 分片合并为按时间排序的单一层级”不符，已改为 `fullCandidates` + `mergedCandidates` 两级并补双向时间顺序用例；诊断预留 D 原先只由各 `RotatingFile` 自身限额约束，配置重载期间新旧 sink 并存时 `logs/diagnostics` 可接近 2D，已改为在共享预算锁内按磁盘实际用量准入并在达到 D 时丢弃、以 `diagnostic_reserve_exceeded` 进入既有降级状态链，同时删除死代码 `diagnosticUsageBytes`；manifest 原先直接写盘但字节被计入普通分区用量，现已与事件、payload 同样经过 `admitNormalLocked` 准入与计量（保留临时文件加 rename 与 `0o600`）。复核同时确认锁序恒为 sink → budget → RotatingFile、无反转，活跃 app 分片与未结束 trace 受保护，配置重载失败恢复旧预算，`checkpoint_result` 在生产端、human sink、host 白名单和分析器白名单四处一致且通用 `result` 已不在任何白名单。修复后上述全部验证命令重跑通过。

**构建结果**：使用 Go `1.26.1`、Task `3.53.1`、Wails `v3.0.0-alpha.74`，并在隔离临时 `HOME`、既有 Go 缓存、`GOPROXY=off GOSUMDB=off GOGC=20` 环境中执行 `task build`，成功生成本机 Apple Silicon DMG，并归档为 `bin/release/1.71.2/cursor-byok-1.71.2-macos-arm64.dmg`。修复后重新构建，产物大小 `24292111` bytes，SHA-256 `79ce4e99204567ad63b969e428b8ff87a765ed36f330e603536bfdf1a4256367`；`hdiutil verify`、`codesign --verify --deep --strict` 通过，bundle short/build version 均为 `1.71.2`，Mach-O 为 arm64，签名为 adhoc。较早一次构建的产物 `988e92b9c51a0f06a767f666b829c8b34d261b138dde66c1b0246d8f41b375ee` 早于上述修复，已由本次重建取代，不再作为交付产物。构建没有改动 `go.mod`、`go.sum` 或 `build/` 受管文件；产物位于被忽略的 `bin/` 下。

**剩余边界**：交付状态保持 `verified-partial`。尚未安装或替换运行实例，未重启、未读取或修改真实日志/配置，未执行 Developer ID 签名、notarization、Intel/Windows/Linux 构建或 GitHub 发布，也未 commit/push。增强版本部署后的真实 checkpoint ACK/timeout、客户端 CA 信任来源和上游中断断点仍待后续运行证据。

### 1.71.2 日志增强授权同步与配额现实校准（2026-09-10；planned）

> **已被取代**：本文件上方的《1.71.2 日志增强实施收口与本机构建》取代本节：比例 `floor(B/8)`、淘汰顺序和消费端行为均已确认并实施。以下内容仅作历史记录。

**授权与范围**：用户已选异常独立保留本轮实现（implement），并明确纳入现有总额度（inside）；本次“继续”推进设计闭合，不重复询问这两个已确认决定。PRD §5.5 已同步为日志增强实施范围；GLM 及恢复点/证书/上游行为修复仍排除。开场“已确认优先保留分配方案”措辞过宽，随后已明确纠正为仅确认独立保留和总预算约束，比例/淘汰尚未批准。

**只读结果**：config 默认采集预算 1024 MiB/7 天，app 另设 100 MiB/14 天；storage 对根目录计量但不能协调 app 写入，额度回收只额外针对 closed/full。trace append 失败设置 fatal 并跳过 human sink，因此不能只在其后加异常文件。loader 只识别原事件/manifest/app 文件名；查询与报告分别消费安全字段投影，需要全链兼容。可核实符号和方案差异已写系统架构 §14.4 / DESIGN-LOG-ENHANCEMENT-20260910；默认值不代表读取了用户真实配置。

**设计结果与阻塞**：建议总额 B 内给异常预留 B/8（备选 B/4），继承现有 retentionDays，容量/期限先到先轮转；普通空间不挤占异常预留，淘汰对象/顺序、保护 open/未知文件、额度耗尽后停止超额写入并报告状态均列为待确认合同。此前额外 64 MiB/14 天不视作获批。后续还需闭合字段、状态、共享配额协调与消费者详情/案例/导出合同，`Design Readiness=not-ready`，不开始源码实施，也不声称增强日志已验证。

**验证与边界**：本次只读源码及现有文档，没有重新扫描运行日志或更改日志文件；只修改 PRD、系统架构、活动任务和本过程记录。文档范围/决策状态 Python 断言退出 0（`DOC_SCOPE_AND_DECISIONS_OK`），`git diff --check` 退出 0；无源码改动，不重复运行旧功能测试冒充新功能验收。下一步请用户确认预留与淘汰取舍，之后形成可执行计划。复用教训：inside 只确定预算来源，不自动批准比例和删除范围；保留能力须沿队列、写入顺序、配额协调和消费展示逐段核实。

### 1.71.2 本机日志复核与日志改造讨论（2026-09-10；分析完成，设计未批准）

> **已被取代**：本文件上方的《1.71.2 日志增强实施收口与本机构建》取代本节：比例 `floor(B/8)`、淘汰顺序和消费端行为均已确认并实施。以下内容仅作历史记录。

**已确认范围**：用户明确暂缓 GLM thinking 兼容性；恢复点写入超时、客户端证书信任保留为待排查方向；上游稳定性与“日志改造”不能缩减为“日志减量”，须同时评估诊断增强、异常分级与普通日志区分。范围已登记工作决策基线 §5.5，未批准运行行为修改。

**既有日志证据**：本机 `~/.cursor-local-assistant-v2/logs/traces/20260909T093558.146710000Z-f2d4c7ca7972/events.jsonl`，版本 1.71.2，固定窗口至 `2026-09-10T09:48:28.489566Z`。此前逐行复核为 1532 个唯一 model_call_id：1522 succeeded、3 failed、4 partial、3 canceled；164 次 checkpoint blob 写入超时涉及 20 个不同请求；10076 个不同连接 client_unknown_ca。不同层日志不重复累加，取消不计为已证实故障，后续其他请求成功不证明原请求已恢复。本次复读关键行 8293、111725、405296、1189968、1190028–1190030、1323849，未刷新或混入后续运行窗口。

**本轮核实的现状与缺口**：

- 已有 INFO/WARN/ERROR 与结构化 trace，不需要从零新建日志框架。`internal/backend/host.go/logObservabilityEvent` 的 app 投影仅保留少量公共字段及 `http_status`，未投影 trace 已有的错误摘要、重试决策、失败阶段、连接方向、checkpoint 跳过原因；普通官方上游的 `status_code` 也未在此分支投影。
- `tools/log-analyzer/internal/sanitize/sanitize.go/AllowlistedFields` 会进一步丢弃 `error_summary/provider_error_summary/skip_reason/missing_blob_key_count/attempt/max_attempts/retry_decision/retryable/failure_category/failure_cause/failure_phase/recovery_action` 等字段。增强产出必须同步读取、净化、查询与受限导出，不能未经脱敏直接扩大自由文本白名单。
- 真实第 405296 行同时为 `provider_response/status=retrying/semantic_outcome=degraded/error_category=server_5xx/severity=error`，`attempt=1/max_attempts=2/retry_decision=retry`。`observability/semantics.go/projectSeverity` 先检查错误类别，覆盖后续 retrying→warning 分支；因此不能声称所有重试已按 WARN 区分。现有测试明确要求 server_5xx 不被显式 info 覆盖。调整尝试级与调用终态级的分级是待确认语义，不是直接替换一个条件。
- 分析器 `analyze.go/addEvent` 为带真实错误类别的每条事件产生 request_error；事件条数/诊断条目数不是唯一失败请求数。`provider_response` 与 `retry_decision` 描述不同事实，不能为了降计数直接删除一类或按 model_call_id 粗暴去重。若增加独立异常投影，需要稳定事件身份与输入来源规则，保留因果事件、仅合并同一事件的副本，按 model_call_final 单独统计业务结果。
- `server/upstream/client.go/recordUpstreamFinished` 接受 err 但仅记录粗类别和状态码；`FetchUpstream` 未调用该观测路径。第 1190028 行官方上游状态码为 0，随后两层为本地 502，不能归因为官方返回 502。需按构造/连接/响应头/读取/解包/投影等可实际观测阶段增强，而不是从耗时猜原因。
- `forwarder/actor.go/applyProviderTerminalErrorStats` 目前从 HTTPStatusError 抽取 provider 摘要；协议终态错误缺少同等的受限摘要投影。第 111725 行只有 provider_terminal 和 HTTP 200，provider_error_summary_type 为 not_recorded，不能确定源端的具体失败原因。
- 上游已有同渠道有界重试、抖动、Retry-After、共享 fallback 预算和输出/工具进度门禁。第 1189968 行为两次 HTTP attempt 后失败，终态 `retryable=true` 表达错误类别可重试，不能代替“本次还会重试”。应同时呈现实际恢复动作、剩余预算/耗尽或抑制原因；不新增外层整轮重放，不默认关闭 HTTP/2、gzip 或证书校验。
- checkpoint 超时已有 error_summary、skip_reason 和 missing_blob_key_count；超时后丢弃待发布 checkpoint，保持原成功或失败终态，不是超时自动导致整轮失败。优先补投递→客户端确认→超时/取消/迟到确认的关联和阶段状态，核实恢复影响后再决定是否改行为。TLS 已有 direction/host/connection_id/tls_role/source，仍缺具体客户端信任来源证据；不得把大量拒绝都当无害遥测，也不因日志分级改变证书策略。

**推荐方向（proposal，非实施合同）**：保持现有 app 运行摘要和 trace 因果链；增加内容充分、受限净化的异常摘要。独立 WARN/ERROR 诊断投影比仅靠筛选多解决“普通日志轮转覆盖异常证据”的问题，建议纳入设计，同时保留从异常回到关联上下文与恢复成功的能力。WARN 与 ERROR 先同一诊断流，以级别筛选，不急于拆为两套文件；保留总配额、独立额度和兼容读取规则待确认。高频重复告警采用首条详情、累计计数、时间范围和恢复记录；关键终态不采样、不隐藏原始错误事实。业务成功、恢复点保存结果、事件级别是不同维度。日志自身的写盘失败、队列丢弃和配额降级也应可见，避免用同一失败 sink 递归报警。

**本轮验证记录**：使用临时 HOME、既有 Go 缓存及 `GOPROXY=off GOSUMDB=off` 运行 `go test -count=1 -timeout=60s ./internal/observability -run '^TestNormalizeEventSemanticsProjectsSeverity$'` 和在 `tools/log-analyzer` 运行 `go test -count=1 -timeout=60s ./internal/sanitize`，均通过。首次文档核验因 Git 对中文路径加引号而失败，改用 `git diff --name-only -z` 后通过；此为核验脚本问题，不是产品故障。文档/报告范围断言及 `git diff --check` 通过，变更仅为三份现有项目文档及仓库外辅助报告；测试没有验证新的日志功能，也没有执行实机恢复或证书修改。

**证据与边界**：本轮只读源码/原始 trace；更新 PRD 范围、活动任务、过程记录与既有辅助报告。未修改业务源码/配置/原始日志，未发真实上游请求、部署、重启或 commit/push。收尾核验限定为现有 severity 与分析器字段过滤测试、文档一致性及 `git diff --check`，不替代真实 CA、客户端恢复或上游稳定性验收。当前是分析结论，`Design Readiness=not-ready`：异常投影和保留合同未确认，运行故障原因仍有事实缺口。复用教训：日志改造必须同时考虑内容、分类、关联、保留与消费端；分级不能替代终态，增强字段不能在下游白名单中再次丢失。

### 1.71.1 下载日志异常诊断与 GetManagedSkills 修复（2026-09-09；verified-partial）

用户要求分析 `/Users/yaogj/Downloads/logs`、根因和最小方案，由主控安排执行、review、验证与必要修复。开工 `gateway@5926cc4` 工作区干净。三个有界工作流分别负责日志取证、模型故障链、控制接口/TLS；主控独立复核原始数据、源码 diff 和验证。以下 UTC 时间均指日志事件日期，不混用本机时区。

**覆盖及计数口径**：六份 app 日志；旧会话 `20260909T035825.861070000Z-4041ee8bee13` 为 1.71.0，当前 848 事件（03:58:26–06:33:37Z）；新会话 `20260909T064243.292774000Z-09262a3c9dde` 为 1.71.1，183889 事件（06:42:43–08:34:09Z）。两份 JSONL 均完整解析且序号连续；新 manifest 仍 open、basic，无失败正文重放材料，结论限定于这个导出快照。旧版 56 次 BidiAppend 502 是历史问题；新版为 9495 个 200 完成事件、1 个 502，唯一失败已走到官方上游且传输失败，不是已修的入站 gzip/JSON 分流故障。请求 ID 会被多次 BidiAppend/RunSSE 复用，不跨层加总为独立故障次数。

**已核实模型事实**：新版 183 个不同 `model_call_id` 的最终事件为 171 succeeded、8 failed、3 partial、1 canceled；`gpt-6-astra` 82/82 成功，`grok-4.6` 89 成功/3 partial，`gpt-6-astra-211` 7 failed/1 canceled，`gpt-6-astra-local` 1 transport EOF。取消不计为已证实服务故障。这是调用终态统计，不等于用户任务或子任务成功率；8 个 subagent_run_id 无 attempt ID，不能据此还原五次续跑或副作用完整性。

- `gpt-6-astra-211`：5 次最终 HTTP 500（新 events 行 4690、55622、107584、129656、178552），脱敏 `provider_error_summary` 均为请求 ChatGPT Codex 端点的 `utls: TLS handshake: EOF`；1 次 503（行 56396）为 `auth_unavailable: no auth available`，附 `198.18.0.49:443` 连接超时。六次均实际执行了两次 HTTP attempt，随后 exhausted / chain_exhausted；无证据表明漏重试或漏切可用候选。第 7 次失败是收到 HTTP 200 后的 provider_terminal（行 181191），有 82350 raw bytes，但没有具体终态错误摘要；取消在行 108820。
- 推断及方案：优先检查该上游转发服务的 Codex 出站 TLS、DNS/代理路由和账号可用性。198.18 地址支持排查代理 fake-IP 路径的假设，不能单凭它确认是哪台机器/哪层代理，更不能认定本机 7890 是根因；auth_unavailable 也不等于已证实账号过期。短期可由用户选择本样本表现正常且能力适用的渠道，或配置兼容备用渠道，不自动换模型/改账号。增加网关重试无法修复持续上游出站失败。
- Grok：三条 HTTP/2 + gzip 流在 `08:01:33.501544/501545/501587Z` 结束（最终事件行 107331/107334/107337），分别已收 87456/79053/85267 raw bytes，已解析 SSE delta，关闭原因为 unexpected_eof。支持共享服务/代理/连接中断假设；没有 connection ID，不能确认同一物理连接或断点。成功对照也使用 gzip，因此不是旧版入站解析同型问题，但仍不能排除响应尾部 gzip 截断。保持已收数据后不重放；先查同时间上游/代理日志，必要时使用已有 provider-only 单变量传输诊断，不默认禁用 HTTP/2 或 gzip，不新建续跑状态机。

**控制接口及证书**：

- GetDefaultModel 48 次 backend 502（代表行 506、180345），来自本地 `handleOfficialDefaultModel` 的统一失败响应。`FetchUpstream` 不走常规 upstream 事件记录，源码将网络错误、非 2xx、空 payload、解包/投影错误合并为同一异常（`catalog.go`）；因此不能认定“官方返回了 48 次 502”，也不能从约 250ms 耗时或 AvailableModels 200 推断上游成功（目录允许本地降级）。最小下一步为既有 fetch 路径补脱敏阶段、HTTP 状态、媒体类型/编码和长度，拿到证据再修；不将官方默认静默替换成本地默认。
- GetEffectiveUserPlugins 191 次 404、GetKnownServers 66 次 404，均无官方转发，控制面账号管理器未登录时当前 helper 明确返回本地 NotFound；插件路径还存在前面 EmptyMock 被后注册控制面路由覆盖。它使用的登录判断与入站官方身份判断不同。需按真实需求确认哪些只读接口无账号时应该合法空响应、哪些应保留官方数据后再修；不把所有 404 改成假 200，也不扩大真实身份透传。
- AnalyticsService/Batch 1139 次 MITM 转本地后 404，Host 没有该精确路由；属于遥测接口缺口，不是 1139 次模型失败。是否提供最小兼容响应需核实该 RPC 协议及既有遥测策略，本轮未新增接口。
- TLS `client_unknown_ca` 1403 次：api3 987、metrics 352、api2 64。方向为 Cursor→MITM，说明部分客户端拒绝代理证书；api3/metrics 本样本全部停在握手，而 api2 存在大量成功 HTTP。握手没有请求 path，不能说都只是遥测，也不能把这些错误与 provider TLS EOF 合并为一个根因。最小处理为确认具体进程的 CA 信任/加载和代理域名范围，必要时在用户允许的窗口重启相关客户端；保留证书校验，不自动重装 CA 或绕过验证。

**确定缺陷与修复闭环**：新会话 GetManagedSkills 有 7 次 502。`host.go` 已为未登录定义成功空 skills fallback，但 `client.go/newProtoMessage` 未注册已存在的 `aiserverv1.GetManagedSkillsResponse`，编码错误由中间件变为 `bad gateway\n`。在既有 `cursor_contract_test.go` 增加真实 Host mux 回归，隔离账号及 HOME；proto/JSON Content-Type 两例在原源码都 502，补 2 行类型分支后都 200、protobuf 可解码且 skills 为空。JSON 仅作为入站类型对照，响应仍为既有 protobuf 行为；没有改变协议协商、已登录转发、其他 404、CA、重试或默认模型语义。

独立 review 未发现具体 bug、回归或本次改动的阻塞测试缺口；主控修正了初步分析中的过强归因。最终 `retryable=true` 与 exhausted 的观测字段差异暂记为诊断语义待核实，不证明实际再发 HTTP/重启 Cursor 任务，也没有为改统计而改运行行为。GetManagedSkills 只是局部控制面修复，不能解释或解决模型渠道失败。

**运行验证证据**（全部使用临时 HOME、原缓存路径和 `GOPROXY=off GOSUMDB=off`）：

- 回归 RED→GREEN：`go test ./internal/backend/ -count=1 -timeout 60s -run TestHostGetManagedSkillsUnsignedFallbackEmptySkills -v`，前者退出 1（两例 502），后者退出 0；日志 `/tmp/gateway-control-review-20260909/test-logs/managed-skills-{RED,GREEN}.log`。
- 主控最终验证：`go test -count=1 -timeout=90s ./internal/backend ./internal/backend/server/upstream -run 'HostGetManagedSkills|CursorBackendContract|ControlPlane|MockProto|OfficialDefaultModel' -v`，两个包通过（0.448s/0.666s）；`go vet ./internal/backend ./internal/backend/server/upstream` 退出 0。日志 `/tmp/gateway-log-final-tests.log`、`/tmp/gateway-log-final-vet.log`；主控原始日志独立聚合 `/tmp/gateway-log-final-census.json` 与取证结果一致。
- 模型方向隔离表征：model/forwarder 定向覆盖 503 exhausted、零字节 EOF 恢复、已收字节不重试、Responses EOF/完成终态、gzip 元数据及脱敏错误摘要，两个包通过（0.741s/0.543s）。初次因隔离 HOME 后未完整保留模块缓存而 setup failed，修正环境后通过；不是产品失败或执行服务中断。控制面另跑默认模型成功/失败不降级、TLS 分类及 chi 重复路由隔离测试通过；测试不替代真实上游与 CA 现场证据。
- `git diff --check` 与当前编辑器诊断通过。未运行无关前端、独立 module、整仓/race/build 或真实网络模型故障注入。

**交付边界与下一步**：分析/复核/定向验证完成，最小修复在工作区；整体 `verified-partial`。上游根因精确断点、默认模型实际失败阶段和证书进程信任为 data/env gap，404 空响应/官方回源为待确认语义。没有部署/重启实例、修改用户日志和配置、调用真实模型、commit/push。执行与 review 无服务中断，未触发 20/40/80/160/320 秒恢复策略；该策略仅用于本轮协作任务，不引入产品自动重调度功能。教训：分开统计请求完成、模型终态、TLS 握手和任务结果；统一 502 不能代替上游错误证据；已有字节不代表完整压缩流成功，微秒级同时断流不代表已确认物理连接复用。

### 1.71.0 连接回归修复收口（源码与隔离验证完成；实机待验收）

用户批准计划并要求主控协调执行、独立 review、验证及修复。按系统架构 §18 D2.1 完成最小改动：`agent_action.go` 将 HTTP Content-Encoding 传入 BidiAppend/RunSSE 解析；`agent_route.go` 依次处理 HTTP 压缩、Connect 帧和 protobuf/JSON。只读取解码结果用于路由，原始 body、媒体类型、编码与身份仍用于后续转发；选模、会话归属、超时、账号和证书逻辑不变。下两节保留首次取证与临时实验的历史状态，以本节为最新执行结果。

- 回归先红后绿：既有 `agent_route_test.go` 固化四种身份/选模×三种编码共 12 组合，以及真实 Connect 解码、流先到、原始请求保留、损坏/不支持编码和帧压缩；原源码 gzip/JSON 失败，未压缩对照通过。`cursor_contract_test.go` 新增 `TestGatewayDuoHostGzipUnaryWire`，原源码普通 BYOK 可收到模拟模型回复、gzip 返回 502。RED 日志为 `/tmp/gateway-wire-route-red.log` 与 `/tmp/gateway-wire-host-red.log`，实现后转绿。
- 独立 review：行为复审 `82d08664-e6b5-45fe-869d-cb63d2fc74cc` 未报告生产缺陷；测试复审 `ae54043f-d363-4cc4-b9e6-9fa706c5f0c7` 指出接收协程超时收尾不可靠。主控移除多余协程/通道，改为同步 `stream.Receive`、延迟关闭流并检查 `stream.Err`；沿原复审任务确认问题关闭，无剩余已证实生产缺陷。
- 中断恢复：Host 测试任务两次 provider_terminal/status=not_recorded，未返回可恢复 ID；实际等待 20、40 秒后基于保留的工作区改动继续同一任务，第 2 次重试成功。有 ID 的任务沿原 ID 继续；未触及后续三次退避或持续失败停止条件。

文档收口核验：计划索引与 `task/todo.md` 均将 `verify-and-record` 标为 completed、`runtime-acceptance` 保持 pending；最终内容断言已通过。此检查仅证明记录一致，不替代实机验收。

最后测试清理修改后的验证均退出 0：

- `go test -count=1 -timeout=120s ./internal/backend/server/upstream ./internal/backend`：两个包通过（0.439s / 11.031s）。
- `go test -race -count=1 -timeout=120s ./internal/backend/server/upstream ./internal/backend -run 'AgentRoute|GatewayDuo'`：定向竞态检测通过（1.522s / 12.485s）。
- `go vet ./internal/backend/server/upstream ./internal/backend`、`git diff --check` 通过。
- 环境使用 `mktemp -d /tmp/gateway-wire-closeout.XXXXXX` 创建的隔离 HOME，复用 `GOCACHE=/Users/yaogj/Library/Caches/go-build`、`GOPATH=/Users/yaogj/go`、`GOMODCACHE=/Users/yaogj/go/pkg/mod`，设置 `GOPROXY=off GOSUMDB=off`。日志为 `/tmp/gateway-wire-closeout-test.log`、`/tmp/gateway-wire-closeout-race.log`、`/tmp/gateway-wire-closeout-vet.log`。

证据边界：Host 本地链可证明实际后端入口→模拟 provider→流中指定文本；官方/Auto 的 Host 替身只证明路由和原始请求保留，不是官方服务真实解码/回复。checkpoint blob 测试中仍有约 5 秒等待后跳过，不代表完整 checkpoint 验收。gzip 是现场首要触发判断，basic 日志缺失败首包，不能对全部 502 逐条归因。源码修复、review 与计划内隔离验证完成，整体保持 `verified-partial`；官方、Auto、官方身份下 BYOK 的实机首段回复、后续工具/取消仍待另行确认窗口。

本轮没有打包、安装、替换或重启当前 1.61.1，没有改真实配置/账号，也未 commit/push。未增加重试、等待状态机、安全门禁或无关前端/独立模块验证。复用教训：前置分流必须覆盖原 Connect 入口接受的真实编码，模型成功须断言实际回复，测试异步收尾能同步实现时优先保持简单。

### 1.71.0 对话连接回归：日志取证（2026-09-08；当时未修复）

用户报告官方账号模型、Auto、本地 BYOK 均持续连接，已自行回退 1.61.1。本轮仅检查既有日志与版本代码差异，并记录结论；未切换运行实例、修改真实配置/身份/证书或调用模型。

- 下载证据：`/Users/yaogj/Downloads/logs/traces/20260909T035825.861070000Z-4041ee8bee13/{manifest.json,events.jsonl}`，版本 1.71.0、basic、darwin-arm64，共 841 条事件。按 `layer=backend / event=request_finished / route=bidi_append` 聚合，56 次均为 502、handler_error；7 次已结束 RunSSE 均在 60000～60002 ms 后 canceled。没有 upstream 或 provider 调用事件。应用日志显示本地后端健康检查和代理启动成功，首次 BidiAppend 11:58:37 +08:00 失败，随后重复请求。
- 本机交叉证据：`~/.cursor-local-assistant-v2/logs/traces/20260909T035041.036672000Z-8ecec8326698`（1.71.0）8 次 BidiAppend 502、两次 RunSSE 60001 ms 后 canceled；`20260909T040419.301580000Z-2e2c6bad54f0`（1.61.1）读取快照已有 226 次 BidiAppend 200，前一次读取有 6 次 provider request/response、521 条 llm_response_chunk。旧版会话仍在增长，数量是读取时快照，不是固定最终总量。Cursor 3.15.19 同期日志另有 stream_stall、等待流活动超过 30 秒的记录。
- 定位边界：`git log` 确认两版相邻提交为 `4e4f2f1` 与 `818e293`。新增 `AgentRouteAction` 在 BidiAppend 分流前解析请求；解析或未知渠道错误直接返回，`writeServerError` 默认统一编码为 12 字节的 `bad gateway\n`；RunSSE 则等待同 request_id 的渠道决策。这与现场现象一致，但不是具体异常的证明。basic 记录只保留 handler_error，无原始异常/请求体，尚未建立可重放失败回归。
- 证书问题单独处理：下载样本有 24 次 client_unknown_ca，本机新版与已产生模型输出的旧版也均有该告警，不能把它直接认定为本轮共同主因。下载与本机日志来自不同用户路径，按 UTC 时间核对，不混用本地时区。
- 本轮命令证据：使用 Python 标准库逐行解析 JSONL，以 event/route/status_code 聚合并关联 RunSSE；读取应用与 Cursor 结构化日志；`git diff --stat 4e4f2f1 HEAD` 和分流/错误编码源码检查。未运行 Go 测试或真实请求重放，没有修复完成声明。
- 记录核验：诊断结论已写入本节与 `task/todo.md`，文件内容断言及 `git diff --check` 已通过；该结果仅证明文档记录，不证明连接故障已修复。

结论：1.71.0 实机对话已有阻塞回归证据，双渠道交付仍为 verified-partial，真实对话验收失败。下一步需要脱敏失败请求样本或受控诊断获取底层错误，先建立能复现 502 与等待现象的入口测试，再修复并覆盖官方、Auto、BYOK；继续保留用户当前回退状态。复用教训：模拟封装的路由测试通过不能替代真实 Cursor 请求编码与首包时序验证；通用错误类别不足以定位解析失败，不把猜测登记为现场根因。

### 1.71.0 编码回归：隔离复现与修复建议（续查；生产源码未修改）

以下证据更新前节首次取证时的“未复现”状态。用户要求继续分析并给出方案；实验只在 `/tmp/gateway-wire-probe.d2P9ex` 创建诊断测试、候选源码和 Go overlay，未替换仓库 Go 文件或真实代理实例。

- 已证实代码缺陷：`agent_route.go` 的 BidiAppend/RunSSE 解析调用 `extractCatalogProtoPayload(contentType, "", body)`，未传 HTTP Content-Encoding；并固定 `proto.Unmarshal`，不区分 application/json。旧入口所用 `connect.NewUnaryHandler` 能正确读取这些合法 unary 编码，而新增分流在它之前失败。路由尚未 Remember，先到的 RunSSE 因而继续 Wait。这是隔离测试已复现的 502 与等待因果链，不是根据错误名称推测。
- 本机运行关联：`Cursor/logs/20260908T205102/window1/exthost/anysphere.cursor-always-local/Cursor Structured Logs.log` 第 35、70、123 行均记录 HTTP/1.1 transport 的 `compression.sendCompression=gzip`。安装包传输构造另设置 useBinaryFormat=true 和 gzip；因此 gzip 兼容性是现场首要原因。没有失败首包，不能宣称下载日志每条请求都已证明用了 gzip；JSON 是同次发现的兼容性缺陷，不声称现场使用 JSON。
- 复现矩阵：纯本地身份选 BYOK、官方身份选 BYOK、官方身份选官方模型、官方身份选 Auto，分别使用未压缩 Protobuf、HTTP gzip Protobuf、JSON，共 12 例。相同 payload 先由 Connect unary 解码器验证合法，再经实际 AgentRouteAction + ErrorEncoder，RunSSE 先到。原源码未压缩四例成功，gzip/JSON 八例全部 502，错误为 `proto: cannot parse invalid wire-format data`，等待流未被唤醒；30ms 是隔离测试的观察窗口，不是产品超时。
- 单变量实验：先只传入 HTTP Content-Encoding，gzip 恢复、JSON 仍失败；再增加按 Content-Type 的 JSON 解码，全部恢复。最终候选断言 BidiAppend 200、等待流成功转发且状态 200、原始 body 和 Content-Encoding 不被修改。官方/provider 均为本机替身，不触发真实模型消费。
- 最新验证：原源码 `final-red.log`：12 例中 8 FAIL / 4 PASS，退出 1 是预期缺陷信号。临时候选 `final-green-contract.log`：12/12 PASS，既有 TestAgentRoute、TestParseBidiAppendRouting、TestParseRunSSE 和四项 TestGatewayDuo Host 测试通过，两个包退出 0。只证明隔离入口兼容性与所选契约，没有执行整仓、race、构建或真实 Cursor 对话。
- 可复跑命令：环境为 `HOME=/tmp/gateway-wire-probe.d2P9ex/home GOCACHE=/Users/yaogj/Library/Caches/go-build GOPATH=/Users/yaogj/go GOMODCACHE=/Users/yaogj/go/pkg/mod GOPROXY=off GOSUMDB=off`；原源码运行 `go test -overlay /tmp/gateway-wire-probe.d2P9ex/overlay.json -count=1 -timeout=45s ./internal/backend/server/upstream -run '^TestDiagnosticAgentWireCompatibility$' -v`；候选运行 `go test -overlay /tmp/gateway-wire-probe.d2P9ex/candidate-overlay.json -count=1 -timeout=90s ./internal/backend/server/upstream ./internal/backend -run '^(TestDiagnosticAgentWireCompatibility|TestAgentRoute|TestParseBidiAppendRouting|TestParseRunSSE|TestGatewayDuo)' -v`。临时文件保留便于转正式回归，不当作已交付源码。

建议正式修复范围（待实施，不将建议当作新批准 Design）：

1. 在 `agent_action.go` 向两个解析入口传递真实 Content-Encoding；`agent_route.go` 在只读副本上先处理 HTTP 压缩、再处理已有 Connect 帧、最后按实际媒体类型解码。复用既有 gzip 有界解压；JSON 用 protobuf JSON codec。保留既有 Connect 帧压缩与 HTTP 整体压缩的区分，unsupported/损坏数据明确报错，不猜渠道。
2. 保留原始请求体、Content-Type/Content-Encoding 和身份用于后续转发；不改本地 ID 优先、官方/Auto 选择、已决策会话归属或官方失败不跨渠道规则。无需禁用 Cursor 压缩、调整系统代理/CA，也不以增加重试/延长等待掩盖解析错误。
3. 将诊断测试固化为真实 Host 入口的回归，覆盖登录身份下 BYOK、gzip/JSON、stream-first、后续消息及取消。既有 Host 本地分支只检查未请求官方，不严格断言本地 200/模型输出，正式回归应补上这些成功条件，避免假上游接受任意请求而掩盖格式错误。
4. 正式落库并定向测试后，在获准实机窗口测试官方、Auto、BYOK 的首段回复和后续工具/取消；确认 502 消失后才将产品标为已修复。安全诊断可记录媒体类型、编码、长度、阶段和脱敏错误类别，不记录身份令牌/完整对话；当前不引入新的等待状态机、超时策略或日志框架。

当前结论：兼容性缺陷已定位、最小修正方向已获隔离验证；实际产品未修复、未打包部署。关联需求/设计仍为工作决策基线 §10.17 / 系统架构 §18 D1–D2；方案保持这些既有路由契约。复用教训：路由前置解析必须覆盖旧 Connect 入口真实接受的压缩与编码；构造 application/connect+proto 的合成首包不能替代 unary application/proto + Content-Encoding:gzip 验证。

### gateway-duo 双渠道移植（2026-09-08 发起，09-09 收口；verified-partial）

已在 `gateway@4e4f2f1` 工作区移植 `gateway-duo@18ef0e2` 相对 `334f538` 的双渠道功能，保留目标分支现有订阅、模型解析/变体/备用渠道、CLI 占位、API 与代理能力。没有整体覆盖旧文件，没有修改版本、前端管理页面或配置格式，没有提交、发布、替换正在运行的代理。契约真源为工作决策基线 §10.17、系统架构 §18「gateway-duo 合并」D1–D4；活动执行见 `task/todo.md`。

已接线与隔离验证的链路：身份 DB 保留已有非空官方身份 → 桌面/CLI 协议目录合并并显示 `[官方]`/`[BYOK]` → Host 按本地渠道 ID 优先、其余按官方身份分流 → 本地现有 provider 或模拟官方上游 → 同 request_id 的流与后续消息保持渠道。纯本地身份保留原有解析和默认行为；官方目录失败可展示本地可选项，但不推荐本地默认；官方默认或对话失败不自动切成本地。CLI 本地条目保留无秘密凭据 `cursor-byok-local`。

review 与修复：

1. Spec review 未报告已证实契约违规；质量 review 发现 P2：配置重建创建新 `AgentSessionStore`，重建前到达的 RunSSE 无法收到新 mux 上的 BidiAppend 路由。回归先失败，随后将存储提升到 Host 生命周期，在既有 `runMu` 保护下只初始化一次，两处理器共用；回归和复审通过。
2. 主控补 `TestGatewayDuoHostOAuthBothModes` 复现另一接线缺陷：`Routing.Mode=upstream` 绕过只挂在 Local 上的 OAuth 分流器，把本地占位 refresh 发给官方。为 `/oauth/token` 的 Upstream 分支挂相同 `MockOAuthAction`；local/upstream 两个子测试均通过，断言本地零官方命中、真实刷新保留请求体/身份且返回官方响应。最新独立只读复审 `2d96e06f-54ab-4bc8-9ca4-4c2d7f9fce5e` 确认关闭，未报告其他已证实缺陷。
3. 目录构造编译问题、旧测试无来源后缀的断言在集成阶段修正；纯本地目录也统一 `[BYOK]`，没有为迎合断言改变模型 ID 或去掉 CLI 占位。

最终源码验证（OAuth 修复之后，命令均退出 0）：

- `go test -count=1 -timeout=90s ./internal/backend -run TestGatewayDuoHostOAuthBothModes -v`：两个模式通过。
- `go test -count=1 -timeout=5m ./internal/...`：internal 全量包通过；不是根模块 `./...` 或独立 module 全量验收。
- `go test -race -count=1 -timeout=5m ./internal/backend ./internal/cursor ./internal/mitm ./internal/backend/server/upstream ./internal/backend/agent/protocol`：五包通过。
- `go vet ./internal/backend/... ./internal/cursor ./internal/mitm` 与 `git diff --check` 通过。
- 最终完整日志：`/tmp/gateway-duo-close-test.log`、`/tmp/gateway-duo-close-race.log`、`/tmp/gateway-duo-close-vet.log`。先取得 `GOCACHE/GOPATH/GOMODCACHE`，再使用临时 `HOME=/tmp/gateway-duo-close.yebSJ5` 执行；不通过真实身份或真实官方服务验证。

协作恢复：目录执行任务曾遇到 `stream_idle_timeout`，等待 20 秒并定位已有上下文后恢复成功；没有重新创建替代任务掩盖中断，没有触及最多五次恢复的停止条件。并发执行不超过两个；最终复审正常完成。

测试隔离事件：早期直接运行后端契约测试时，既有 Host 初始化清理触碰真实用户目录，日志报告删除 8 个过期 debug 文件。已向用户说明；没有原始内容不能凭空恢复。已为 `newHostConfigTestManager` 等辅助入口补临时 HOME，之后 Go 测试/race/vet 均在临时 HOME 下执行。复用教训：任何可能构造 Host 的测试，第一次运行前就隔离应用数据目录；会话相关路由存储不能随配置重建丢失；模式分流必须从真实 Host mux 入口分别验证，孤立处理器测试不等于接线完成。本项目没有既有 lessons.md，教训记录在本节，不另建文件。

当前交付为 `verified-partial`：代码移植、接线、隔离契约验证、review 和文档收口完成；test/env gap 是真实 Cursor 登录保留、桌面与 CLI 来源字段消费、官方/本地/Auto 对话及真实官方 OAuth 刷新。后续在获准实机窗口按 D1–D4 逐项验收，不能将模拟官方 HTTP 响应升级为真实端到端证据。本次没有执行打包安装、前端构建或独立模块测试；无相关代码变更。未恢复以前被覆盖的真实令牌，未解锁其他历史 blocked 工作包。

### 重开确认、订阅状态及模型代理回归（2026-09-08 发起，09-09 收口；verified-partial）

用户要求修复三项缺陷并由主控安排独立执行、review、验证。代码仍处于工作区，未打包/安装/提交。用户经选项确认：退出 BYOK 保留 Cursor 接入配置，接受暂停期间本地代理不可用；需要断开须在本实例成功接管设置后显式停止。该决定已同步工作决策基线 §10.14 和系统架构 §6.0。

根因与修复边界：

1. 重开重复确认：`doShutdownForQuit` 原先清除 settings.json，下一次 `Plan.NeedsChange` 因键缺失而要求 Cursor 重启。移除退出清理，保留显式 `StopProxy` 所有权清理、真正变更的确认及失败补偿。隔离生命周期先复现、修复；主控强化新实例 backend host、backend/proxy 运行、新 owner 接管、接管后停止清理与 CA 清理替身不得调用的断言。强化阶段发生测试字段名拼错及配置写在 host 快照创建后造成的失败，已修正测试并重新通过，未为迎合测试改变生产配置逻辑。
2. 订阅状态：原 UI 仅在 active 且 ready 时显示当前使用，并用禁用动作承载状态；auth_required 时刷新被禁用，刷新失败后列表也可能滞后。面板独立显示当前激活及账号健康状态/名称，失败后加载最新列表且保留错误、解除 busy 允许重试，成功激活后同步徽标和页脚。`subscriptionAccounts` helper 接入真实 Vue 模板；补 provider 切换响应代数保护。PascalCase 仅兼容测试，正式 AccountStatus JSON 使用 camelCase，不能将大小写猜测记作现场根因。
3. 代理：`FetchModelAdapterModels` 在 Resolve 前未挂 `OutboundProxy`，导致订阅 token 刷新使用默认代理；补 `WithRequestConfig`。这只证明模型发现链路缺陷。`TestModelAdapter` 原有刷新与推理已挂代理；新增成功链路使用真实入口、过期合成 JWT、本地 HTTP CONNECT 代理和 TLS 假上游，断言刷新后的 token 被推理使用、`success`、两个目标 host 与 env 零命中。**用户真实 7890 测速失败仍未复现，根因未知**，等待不含凭据的原始错误和受控实机取证，不能宣称第三项完整修复。
4. 构建 review 附带修复：静态翻译扫描将新增测试中的 `one@example.test` 文案打入 catalog。主控用临时目录通过 `syncCatalogFiles` 建立失败回归，再在扫描/transform 共用排除条件中排除 `.test`/`.spec` 文件。重新生成 catalog/locales 并构建，断言无测试 ref/该示例账号。没有把 fixture 注入产品运行时。

独立复审：Spec 与 Standards 两路均未报告新增阻塞生产缺陷；Spec 指出的生命周期/网络证据边界保留，并补新 owner/运行断言。两路初次启动均 503、浏览器初次启动 stream_decode 失败，均未返回 ID；执行 `sleep 20` 后各第 1 次重试成功，后续按已返回 ID 恢复结果收集，未使用其余四次重试。浏览器在独立临时 Vite、合成账号及 stub API 中验证三账号当前异常标记、refresh 两次（先失败后成功）、busy 禁用/恢复、切换激活及页脚；consoleErrors/forbiddenCalls 均为空。三次截图工具成功但无可用磁盘路径，不虚构截图链接；没有独立 Network 抓包或真实 API 证据。临时 tab/Vite 与 fixture 已清理（执行方验证端口 43187 无监听）。

主控最终验证（最后源码/测试修正后）：

收口核验范围：文档更新后另行执行差异格式、任务阻塞状态和已生成发布资源的只读检查；这些检查不替代真实 7890 或桌面实机验收。

- `go test -count=1 -timeout=120s ./internal/client ./internal/cursor ./internal/subscriptionauth ./internal/backend/agent/model ./internal/netproxy`：五包均 `ok`，分别 12.936s/1.908s/0.671s/6.558s/1.797s。
- 同五包 `go vet` 通过；`go test -count=1 -timeout=60s ./internal/app -run 'Tray|AutoStart'` 通过（0.449s）。
- 在 frontend：`node --test plugins/static-i18n-plugin.test.js src/components/SubscriptionAuthPanel.test.js src/state/subscriptionAccounts.test.js`：10/10；`node scripts/test-config-projection.mjs` 与 `node scripts/test-client-api-logging.mjs`（54 call sites）通过。
- `npm run build`：136 modules，3.00s；构建后的 catalog 无 test/spec ref 及测试账号文本断言通过。保留 >500kB chunk、Node localstorage-file 与测试 renderer Vue feature flags 告警；Go 保留 macOS 14.0 object/11.0 link target 告警，不作为兼容性实测。
- 原先的代理回 502、仅验证命中测试只证明路由，不作模型成功证据；完整成功证据限定于本地 CONNECT/TLS fixture（注入测试 RootCAs），不能外推真实服务。

测试隔离事件与教训：执行方报告首次 RED 曾调用真实 `launchctl unsetenv NODE_EXTRA_CA_CERTS` 成功；主控随后只读检查当前确为 unset，但没有调用前的值证据，不自动猜测恢复。已为 fixture 加系统 CA 环境清理替身，退出保留测试断言不调用该替身。今后 lifecycle 回归必须在第一次运行前隔离设置、账号、钥匙串和 launchctl；测试命中网络不等于业务成功；提取 helper 必须实际接入组件并有真实渲染交互验证；生产资源扫描不能收录测试文案。本项目无既有 lessons.md，本次记录复用教训于此，不新建文档。

剩余缺口：env/test gap 为真实 Wails、Cursor 正常重启/钥匙串授权与用户 7890 模型失败；无整仓/race/桌面打包验收。没有停止生产 Gateway/Cursor，因此无需恢复服务；已恢复本轮因连接失败中断的 review/浏览器工作。历史只读重调度缺可稳定关联的 Cursor typed failure 证据，ACP 缺真实客户端，继续 blocked，不把本轮授权当作前置条件已满足。

### 模型导入、全部测试与分层代理（2026-09-08，verified-partial）

用户确认访谈及计划后授权 Build。需求和设计已同步至工作决策基线 §10.14、系统架构 §14.19；本次只实现模型专用导入、全部测试和分层出站代理，没有启用全局超时、跳过 SSL、Task 恢复或 PAC 引擎。

完成的代码链路：

- 模型导入不再因服务运行被静默禁用，新增 `ReadModelAdaptersForImport`，只读取现有 YAML 的 `modelAdapters`，合并到模型草稿，显式保存后才写模型分区。先按渠道身份、再按唯一同名更新，保留未命中项和位置，新增项追加；取消/失败不污染草稿，保留完整配置导入后端和原导出语义。
- “清除全部”替换为“全部测试”，忽略搜索/提供商筛选，沿用并发 10、现有单模型接口、结果与超时；单项失败继续，停止只停止后续派发并等待在途结束。空列表/全逻辑 alias 有明确提示。
- 根配置及模型 `outboundProxy` 默认关闭，关闭保留地址。优先级为模型自定义 > BYOK 全局自定义 > 环境/OS > 直连；自定义代理失败不降级默认代理，回环/内部通信保持直连。接通配置规范化/分区保存、UI、热更新、普通推理、候选渠道切换、测试、模型发现及共用 netproxy 出站客户端；不修改系统代理或其他进程。

整合验证中修复的具体缺陷：

1. fallback 候选共用 liveness context，HTTP retry 再替换 context，会丢掉请求级代理。定向假上游测试先返回错误路线的 502；在两个 context 边界保留代理后，候选各用自己的代理且测试通过。
2. 模型 `ID` 标为 `yaml:"-"`，真实导出不写 ID。原模型专用读取返回空 ID，前端不能映射候选引用；新增导出→导入回归先报 `ID = ""`，再复用身份规范化恢复 ID。`NormalizeModelAdapterDrafts` 只恢复单项规范化和排序，跨集合 fallback/capacity 检查保留在合并/保存之后，允许导入引用当前模型的部分 alias。前端对导入 ID→当前草稿 ID 重写引用，覆盖同名但端点/Key 改变、新增候选和未命中旧引用。
3. 已保存全局代理快照原先只在 settings capture 更新，保留未保存设置草稿或 models-only 重载时可能陈旧。改为应用持久配置时先更新响应式快照；前端哈希与继承说明使用已保存值而非未保存草稿。
4. 导入 busy 从原先文件选择后提前到入口，重复点击不再开启多个导入；取消恢复可点。本次模型草稿合并不额外增加确认门禁。

运行证据：

- 主控 `go test -count=1 -timeout=180s ./internal/netproxy ./internal/backend/server/config ./internal/runtime ./internal/backend/agent/model ./internal/client ./internal/backend/agent/bridge/interaction ./internal/backend ./internal/app ./internal/bridge` 退出 0，九包均通过。覆盖本地 HTTP/SOCKS5 代理、优先级、失败不降级、并发隔离、热更新/在途请求、推理/候选/测试/发现和网页抓取原有 DNS/私网规则。
- 最后导入 ID 修正后 config/client/bridge 再次完整测试，三包均 `ok`；补充的实际 YAML 导出读回及部分 alias 用例通过。定向 `go vet ./internal/backend/server/config ./internal/client` 通过。
- 最后前端修改后，`node frontend/scripts/test-config-projection.mjs` 输出 `config projection tests passed`；`node frontend/scripts/test-client-api-logging.mjs` 输出 `clientApi logging contract tests passed (54 call sites)`。
- `npm run build --prefix frontend` 退出 0，134 modules、`built in 3.24s`。构建按既有流程刷新翻译目录及 catalog，未回退原有 catalog 改动。保留 chunk >500 kB 与 Node localstorage-file warning，Go 保留 macOS 14.0 对象/11.0 链接目标 warning；不以构建通过证明低版本实机兼容。
- `git diff --check` 通过。既有版本号、发布资产、release-notes/releaselog 修改保留，没有 commit/push。

浏览器证据（隔离 Vite `127.0.0.1:5179`，合成内存状态，无桌面后端）：网络页代理默认关闭，切换后出现待保存状态；输入 `ftp://proxy.example:8080` 保存显示“全局自定义代理 URL 仅支持 http、https 或 socks5”，没有未捕获 JS 异常。模型页模拟 service/backend/proxyRunning 均为 true 时，导入按钮 `disabled=false`；两条无 Key 假模型仅搜索显示一条，点击全部测试后 `filtered=1,total=2,completed=2`，两条均有可见校验错误且模型数仍为 2。模型编辑代理默认继承，勾选后显示模型自定义，输入 SOCKS5 地址再关闭仍保留地址并恢复继承文案。浏览器测试状态已清除，测试预览停止，不触碰真实模型凭据或已运行服务。

证据边界：真实 Wails 原生文件选择/保存 RPC、外部代理实机及真实模型请求未验证；本地假代理/假上游与浏览器内存 fixture 不能替代这些证据。本次不打包/安装/重启应用，不执行无关完整仓库测试/race。交付为 `verified-partial`：代码及相关验证完成，桌面实机验收待后续受控执行。

### main → gateway 价值迁移追加完成情况复审（completed，verified-partial）

用户要求再次 review 完成情况并修复问题；本轮审查 `git diff 2fc04e7` 和未跟踪源码/测试，保留前次最终验证豁免。Spec 复审 `719d398e-ecab-441f-9479-1fbd52cdeee2` 未报告 REC/CMP、CLI/MODEL、WebFetch 的新增具体缺陷；Standards 复审 `b5a71c5c-b64b-45d2-ad49-6bd11a9a4b86` 未报告 TOOL/RESULT 缺陷，提出的 Cursor 候选问题由主控核对、复现并修复。

本轮确认并修复三类问题：

1. **设置并发写入/回滚（P1）**：`Restore` 原先不核对当前 owner，另一个实例写入后会被旧快照覆盖；原 owner 未变化但值已更新也会被覆盖。新增失败测试证实问题。现在回滚核对 owner 及待恢复键的旧值/本次目标值，冲突时保留现状并返回错误；`ApplyPlanned` 在同一所有权锁内验证计划中的 owner 与全部注入键旧值再写入，防止 Plan→Apply 间隙覆盖新状态。StartProxy 传同一快照至实际应用路径，CA 操作后不重新 Plan；owner 读取错误和内层回滚失败不再吞掉。新测试覆盖外部 owner、原 owner 更新值、写 owner 失败后的补偿、无关键保留和重复补偿，以及 StartProxy 失败时不得回滚另一实例的设置。
2. **部分成功错误事件丢失（P2）**：Cursor 启动失败时 RPC 已报 `cursor_launch_partial`，但 `emitState` 因代理仍运行清空 LastError，前端收到事件后可能隐藏错误。强化实际 StartProxy fixture 的事件接收端断言先失败；移除清空后通过，并断言显式 ClearLastError 仍能清错。未启动真实 Wails 应用。
3. **预检查排队（P2）**：`InspectCursorProxyStart` 仍使用阻塞 Lock，可在另一次 30 秒退出等待后才返回。新增隔离并发测试先失败，再改为 TryLock 返回统一 busy 错误，与 StartProxy 防重复规则一致。

主控未采纳两条建议：基线 `2fc04e7` 已明确 `Apply` 转移设置清理所有权，本轮不将原行为改成“同 URL 永不接管”；Windows/Linux 未实现可靠检测/正常退出是已有平台限制，不能通过未知状态直接写设置掩盖。该平台设置不匹配时仅退出 Cursor 再重试仍不能完成自动切换，明确保留 feature-gap，不声称全平台实现。复审原任务复查上述三个修复，未发现新的具体缺陷。

修改后主控验证（均退出 0）：

- `go test -count=1 -timeout=60s ./internal/cursor -run 'TestRestore|TestPlan'` 修复后通过。上述新缺陷的 RED 复现测试曾按预期失败，不能计为通过；对应 GREEN 结果及受影响包回归才是修复证据。
- 文档收口证据：更新 `task/todo.md` 与本节后已执行 `git diff --check`，退出 0；该检查仅证明差异格式正常，不替代源码测试或真实应用验收。
- `go test -count=1 -timeout=90s ./internal/cursor ./internal/client -run 'TestRestore|TestPlan|TestApplyPlanned|StartProxy|InspectCursor'`。
- 最后产品/测试修改后：`go test -count=1 -timeout=120s ./internal/cursor ./internal/client`（两个受影响包完整测试）、`go test -count=1 -timeout=90s ./internal/app -run 'Tray|AutoStart'`、`node frontend/scripts/test-config-projection.mjs`、`git diff --check`。
- macOS 链接器仍报告部分 object 的 14.0 与目标 11.0 版本 warning；未因此修改产品逻辑，也不把测试通过当作低版本实机兼容证据。

证据边界：本轮不执行最终全仓 test/race/build、打包/lint、真实 CLI/网络/Cursor 验收；生命周期 fixture 仍替换 CA/钥匙串、账号注入、应用控制和状态事件接收端，store 的 ApplyPlanned 有独立语义测试，但不等于真实系统设置链已验收。没有修改真实凭据/设置、停止当前 Gateway/Cursor 或部署/提交/推送。方案文档和原有改动保留，历史 blocked 工作不启动。可复用教训：设置快照不是跨实例事务，补偿必须核对所有权与当前值；RPC 错误可见不代表异步状态事件保留错误；启动锁防重需要覆盖预检查入口。交付继续为 `verified-partial`。

### 前次：main → gateway 价值迁移实施收口（completed，verified-partial）

用户在 review 后授权继续，明确“最后的验证可以不做”。本轮完成剩余实施与代码层修复，保留必要定向回归；最终全量、race、根构建/打包和真实 CLI/Cursor 验收按授权省略，不宣称 accepted 或已部署。行为合同仍为 `main_gateway_价值功能分析与迁移方案_20260907.md` §3～§4、§9～§13，任务真值为 `task/todo.md`。

- REC/CMP：修复恢复入口对 compiler/storage/usage 错误的错误归类，只有明确溢出保留非 retryable overflow terminal；此前一次恢复、摘要完整预算/完整轮次、fallback/usage/历史保留继续通过定向回归。
- FETCH：修复非公网 IPv6 放行和 6to4/NAT64 改写实际拨号目标的问题，附加嵌入 IPv4 风险判断与真实目标规范化分离；新增 TLS SNI、Host、解析结果/拨号一致性 fixture。
- CLI/MODEL：四路径与凭据隔离实现保留；补 Codex/Grok 目录 ID→凭据 resolver→fake provider 的实际 HTTP 合成链、thinking/capability/fallback/旧 ID 契约测试；现有 manager/modelchannel 已是事实源，没有为无重复规则新增生产服务或凭据缓存。
- TOOL/RESULT：贯通 Shell/shell/Bash/bash 的权限前规范化、bridge、占位、证据、历史与预算；目录只发布 Shell、磁盘旧历史不改。共享预算包 `agent/toolresult` 收敛 UTF-8 截断、bytes/items 提示和额度，保留客户端展示与模型回放差异；exec/interaction/projector 的真正重复计算移除，冻结样本和重复应用测试通过。
- CURSOR：`StartProxy`/Wails/UI 实际接入一次确认、正常退出等待、被改键快照、旧设置恢复、已有共享服务保护及部分成功展示；确认后的顺序为 Quit→Inject→Settings→Launch。退出/轮询辅助命令受 context 总时限约束，仅取消 helper；启动等待 `open` 退出结果且只尝试一次。Windows/Linux 未实现检测/正常退出时提示手动处理，不虚报未运行。自动启动遇到需确认时保留原状态、写可见 LastError，不普遍弹窗；托盘显式启动唤起主窗口同一确认流程。
- 代码层终审：Standards `37ce3f91-fc43-41bb-b3be-4b50e1931b7c`、Spec `050ba47b-b48e-40a2-92ef-18b451385821` 两轴只读评审；主控及评审发现的 helper 超时、启动误报、未知平台、重复 start 排队、回滚失败不可见、托盘确认接线和账号注入时序问题均修复，两轴复审报告无剩余具体 P0/P1。未采纳“未确认就静默启动服务”的建议，以保持已批准的拒绝/未确认状态合同。

本轮主控在对应修改后运行的关键定向命令均退出 0：

- `go test -count=1 -timeout=90s ./internal/backend/forwarder -run 'Overflow|Compaction|HandleProviderDone'`；`go test -count=1 -timeout=60s ./internal/backend/agent/bridge/interaction -run 'WebFetch'`。
- `go test -count=1 -timeout=120s ./internal/backend/agent/core ./internal/backend/agent/bridge/exec ./internal/backend/forwarder -run 'Canonical|Alias|Shell|Overflow|Compaction'`。
- `go test -count=1 -timeout=120s ./internal/backend/agent/toolresult ./internal/backend/agent/bridge/exec ./internal/backend/agent/bridge/interaction`；`go test -count=1 -timeout=90s ./internal/backend/forwarder -run 'FreezeReplay|ShellAlias|LegacyShellAlias|TrimReplay|Projected.*Replay'`。
- `go test -count=1 -timeout=120s ./internal/backend ./internal/backend/agent/model ./internal/backend/server/upstream ./internal/backend/server/config -run 'CLICatalog|CatalogCLI|SelectChannelForModelResolvesCatalog|NormalizeModelAdapterConfigsPinsManaged'`。此前一次宽名称过滤在 config 显示 `[no tests to run]`，不计该包场景通过；此命令已匹配实际 config 契约测试并通过。
- `go test -count=1 -timeout=90s ./internal/cursor ./internal/client -run 'StartProxy|InspectCursor|QuitGracefully|Launch|IdentifyDarwin|UnsupportedPlatform|Helper|Plan|Restore'`。
- 最后托盘/注入修复之后：`go test -count=1 -timeout=90s ./internal/client -run 'StartProxy|InspectCursor'`；`go test -count=1 -timeout=90s ./internal/app -run 'Tray|AutoStart'`；`node frontend/scripts/test-config-projection.mjs`；`git diff --check`，均通过。链接器有 macOS 14.0 对象与 11.0 目标的版本 warning，不作为低版本实机兼容证据。

剩余证据边界：真实 CLI 默认/指定模型请求、真实 Cursor UI/退出/重启、SOCKS-only/真实直连、最终全量/race/build/打包/lint 均未最终验收；开发中曾有局部包构建、vet 和前端生产 build，不等于最后整仓验证。未读取或改变真实凭据，未退出/重启当前 Gateway/Cursor，未部署/commit/push，也未解阻历史缺少外部条件的工作包；本轮受管测试均结束，无需恢复原应用。代码实施与文档工作完成，交付保持 `verified-partial`。

### 历史：main → gateway 价值迁移续跑（取消后暂停时记录）

行为合同为 `main_gateway_价值功能分析与迁移方案_20260907.md` §3～§4、§9～§13；活动状态以 `task/todo.md` 的 `main-gateway-value-migration-20260907` 为准。保留 `2fc04e7` 上全部未提交代码及方案文档，不 reset/stash/commit/push。

- 恢复接管初次和等待 20 秒后的重试均 503，等待 40 秒后的第 2 次重试成功。续接 ID `e12d6146-991b-40e9-892e-6174d9570cc3`。已修复前序工具标记误抑制恢复、当前空白文本/thinking、synthetic thinking 和已发布工具参数输出门禁；补合成 provider 经实际 `Service.RunSSE` 订阅入口的恢复、再次溢出唯一非 retryable terminal、延迟 Blob ACK、取消/旧事件、独立 usage 和历史保留测试。这不是真实 Cursor 或 BidiAppend 起始全链证据。
- WebFetch 复核续接 ID `d93d407e-7fdf-47e0-a57c-5463bbdb2fe4`。修复尾随点主机、IPv6 zone、6to4/NAT64 内嵌私网 IPv4 及 `3fff::/20` 检查。子任务报告当前显式 HTTP 代理抓取 `https://example.com/` 成功（207 bytes，0.29s）；不宣称真实直连、SOCKS-only 或代理最终解析地址受控。
- 主控在代码修改后独立执行 `go test -count=1 -timeout=300s ./internal/backend/agent/model ./internal/backend/forwarder ./internal/backend/agent/bridge/interaction ./internal/netproxy`、同四包 `go vet` 及 `git diff --check`，串联命令退出 0。恢复子任务另报告 model/forwarder `go test -race -count=1 -timeout=600s` 通过，主控本轮未另跑 race；根全量 test/build、打包和最终双轴 review 尚未运行。
- 后续 CLI 复核启动返回 `transport status=not_recorded`，没有 ID；等待 20 秒后的第 1 次重试返回 `Subagent was aborted by the user`。尊重用户取消而暂停后续调度，不能记录成五次 503 耗尽，也不自动绕过取消重建任务。
- 剩余 feature/test gap：Stage 1 的 `actor.go` 对 `tryAcceptOverflowRecovery` 所有错误统一使用 overflow terminal，与 REC-3 其他故障保留语义存在静态风险，需先补规划/存储失败反例再修复；真实 CLI 隔离请求链、WebFetch 最终安全/SNI 复核、Shell 别名、共享预算/模型规则、Cursor 生命周期、全量门禁和最终 review 均未收口。
- 暂停前运行检查：Gateway PID 53552 仍监听 18080/18090 且 `/healthz=ok`；Cursor 主进程 PID 32928 存在，18091/9245 未监听。本轮主控等待/测试进程均已结束，没有停止或重启既有 Gateway/Cursor，也没有部署工作区源码或启动历史 blocked 工作包。用户恢复后先续接恢复任务处理错误语义，再完成 CLI 复核和后续依赖阶段。

### 价值迁移完成情况 review（未实施修复）

本次按用户要求由主控审查当前 `2fc04e7` 上的全部改动范围并聚焦行为与验收缺口，不替代最终独立双轴评审。没有修改产品或永久测试文件，没有启动应用/实施任务；仅更新任务与过程记录。

- 现有测试：`go test -count=1 -timeout=300s ./internal/backend/agent/model ./internal/backend/forwarder ./internal/backend/agent/bridge/interaction ./internal/netproxy ./internal/backend/server/upstream ./internal/backend/server/config ./internal/backend`，随后同七包 `go vet`，串联退出 0；`git diff --check` 通过。本次未重跑全量/race/build 或真实 CLI/Cursor。
- 三个临时 overlay 合同反例均复现失败（`go test -overlay=<临时映射> -count=1 -timeout=60s -run '^TestReviewProbe' -v ./internal/backend/agent/bridge/interaction ./internal/backend/forwarder`，退出 1）：非公网 IPv6 `fec0::1`、`::2`、`4000::1` 被放行；6to4 `2002:0808:0808::1234` 的拨号候选被改为 `8.8.8.8`；注入 compiler failure 后终态错误标为 `context_overflow_after_compaction`。临时文件随命令结束清理，没有实际连接内网。
- 修复建议已登记 `task/todo.md` 的 `review-r1`～`review-r4`：补完整特殊用途 IP 判定；拆开地址等价规范化与内嵌地址安全检查，保持原拨号目标；按 typed error 保留终态类别；补目录→managed resolver→合成 provider 及目标真实 CLI 的隔离链证据。均是待实施建议，非已修复结论。
- 完成结论：Stage 0 完成；Stage 1/2/4 已有实现及部分通过证据，但上述缺陷/CLI 运行链阻止验收；Stage 3/5/6 尚未实施，最终全量验证、构建和发布仍待完成。当前 `blocked, verified-partial` 合理，不可标 accepted。

### 0.0a BYOK 预算化恢复（本轮实施）

2026-09-03 冻结并实施预算化恢复合同，覆盖旧的“HTTP 500 禁止 fallback 切换”。Cursor 只见一个逻辑模型 / 一个 RunSSE；网关内部吸收 500/503，耗尽后至多一次 terminal 且 `IsRetryable=false`。默认全链 5 attempts、每渠道 2、累计退避 8s、建连 30s、首事件 600s、流空闲 240s、整呼 7200s。`maxWaitSeconds` 只累计实际退避 sleep，退避期间暂停整呼时钟。500/502/503/504/524、可恢复 transport、TLS handshake EOF、建连/首事件超时：同渠道 2 次后可安全切换。429 遵守可容纳的 Retry-After，否则跳过等待并切换。403/其他 4xx/529/父取消/证书校验/永久 DNS/请求构建/协议解析/provider terminal 快速失败。任意 raw byte / 模型事件 / 副作用关闭窗口。删除全局 `providerStreamIdleTimeout`。单渠道计划仍注入 RecoverySettings。不实施熔断、供应商网络分流、partial-output continuation 或 OpenAI/Anthropic 混排。回滚关闭该模型 `providerFallback.enabled` 或恢复安装前 `.app`。

2026-09-03/04 已完成目标仓库产物安装与在线正常流量冒烟。`workspace-gateway-native-fix/bin/macos-arm64.dmg` 通过 `hdiutil verify`；DMG 内应用与 `/Applications/Gateway-byok.app` 均为 `1.56.0`、Mach-O arm64，主二进制 SHA-256 同为 `001bc8db1b85fdeec7db82a7d5f92faf739f0690d093b4532f35eed94c87baf3`，应用签名校验通过。安装实例监听 `127.0.0.1:18080` 与 `127.0.0.1:18090`，`GET /healthz` 返回 `200 ok`；最新启动日志显示 backend、MITM 和 Cursor 代理设置均成功，无配置归一化、panic 或 fatal 错误。真实 Cursor 正常请求只观察到一次 RunSSE 入站/转发，内部 model call 均成功且无 terminal provider error。

2026-09-04 已完成直接经过本机 Gateway 的五类受控故障验收。HTTP 500 与 503 均在主渠道恰好失败 2 次后切备用成功；TLS 握手阶段 accept-then-close 在客户端表现为 transport reset，主渠道 2 次后切备用成功；partial-output 只请求主渠道 1 次，发布 `PARTIAL-CANARY` 后以 `output_observed` 关闭安全门，未重放到备用；预算耗尽按主渠道 500×2、备用 503×2 消费 4 个全链 attempts，已建立 HTTP 200 SSE 后仅在流体内输出 1 个 `provider_error` terminal。关联 trace 分别为 `65dee066553eddeb1b85bfe5470aadcf`、`4a4cd69e021a2eeef8ea9ae9b2a45ed6`、`ae2bdb7a6ff108b59d54935240e213e5`、`a5da9e5289d962eebbc41e1459d67f95`、`db10b4e26be085ed9a34d10130fda209`；failure/action、逻辑模型、渠道/provider、链级与渠道级 attempt、累计等待/退避、fallback 原因、安全门和最终动作字段均存在。临时 key、Authorization/请求响应正文类字段及 canary/成功正文扫描命中均为 0。

临时在线配置已完整恢复：`config.yaml` 与原始备份 SHA-256 均为 `a324d89d9b6eaf30b387e85a51924a03f6c13bcef1e2df1cef194d3a022e9d37`，模型数回到 32，临时模型为 0，`18091` 与 `18180–18183` 均关闭；正常应用继续监听 `18080/18090`，`GET /healthz` 返回 200。当前仍为 `verified-partial`：这些是本机 Gateway 端到端请求，不是 Cursor UI/RunSSE 受控故障注入；真实 Cursor 单 Run/Agent 生命周期、输出后不重放和耗尽后至多一次 terminal 仍需产品级最终验收。

### 0.0 Cursor Subagent 只读重调度基础设施

2026-08-30 已完成默认关闭的基础切片，当前状态为 `blocked, foundation-partial`。仓库新增未来兼容的 `subagentReschedule.enabled` 配置（旧配置缺失或 UI 保存均为 false）、禁用的 Settings 占位、`attempts.json` 版本化 ledger/CAS API、仅接受 typed `stream_decode` / `stream_idle_timeout` 的 readonly/3-attempt fail-closed policy，以及 attempt 级 observability 和日志分析器投影。上述 attempt ledger、policy 和 fencing API尚未接入生产 Task 生命周期，不改变现有 subagent 派发和 durable handoff。

真实 Cursor 证据核查未找到能把 child provider typed terminal 稳定关联到 parent `subagent_run_id + attempt_id + exec_id` 的 producer/consumer 合同；现有错误结果仍主要压平为自由文本。根据已批准安全门，本轮没有按错误文本或时间窗口猜测，没有启用在线 relaunch，也没有在 backend 重启后自动重派。解阻仍需 Cursor fixture/API 在同一权威链路回显 physical attempt correlation 与 typed failure；在此之前不得宣称自动恢复已解决。定向 Go、race、20 次并发重复、vet、前端配置投影/build、日志分析器 test/race/vet 和补丁格式检查已通过；完整 backend 回归仅一次命中既有 observability 时序测试抖动，目标测试单独重复 3 次通过。

### 0.1 198 远程 CLI 使用本机 18090（方案 A）

已完成（2026-08-24）。用户确认远端 `cursor-cli` 容器用 Docker `--network host` 消费本机 `127.0.0.1:18090`。本机用公钥登录 `jandar@172.16.23.198`，LaunchAgent `com.yaogj.cursor198-18090-tunnel` 维持 `ssh -N -R 127.0.0.1:18090:127.0.0.1:18090`；未开本机远程登录，未改绑 18080/18090。验证：远端与容器内 `/healthz` 均为 `ok`；`agent models` 与本机 `CURSOR_API_ENDPOINT=http://127.0.0.1:18090` 的 21 个模型 ID 完全一致；本机 `127.0.0.1:18080`/`18090` 仍由原 Cursor 进程监听。未转发 18080。Mac 休眠后隧道会断，唤醒后 LaunchAgent KeepAlive 会重连。逐步操作、非官方 `auth.json` 会话复用、安装与代理细节见 [`docs/ops_198_cursor_cli_session_reuse.md`](ops_198_cursor_cli_session_reuse.md)。

### 0.2 198 浏览器终端（WeTTY + 宿主机 nginx HTTPS/Basic）

已完成（2026-08-24）。ttyd 交互差，已换成 [WeTTY](https://github.com/butlerx/wetty)（xterm.js）。构建上下文在仓库 `cursor-cli-docker/`，运行镜像 `cursor-cli-runtime:wetty`。容器 `--network host`，WeTTY 以 root 听 `127.0.0.1:7681`，PTY 经 `cursor-cli-shell` 降权为 `bun` 的 `/bin/sh`。宿主机 nginx 443：自签 TLS + HTTP Basic，反代 loopback 7681；隐藏 WeTTY 误发的 `ws://` CSP 并允许 `wss:`（否则 WebSocket 被拦，终端约 10 秒断开）；`X-Frame-Options` 为 `SAMEORIGIN` 且 CSP 带 `frame-ancestors 'self'`（`DENY` 会拦 WeTTY 同源 iframe `/assets/xterm_config/index.html`，刷新后抛 `SecurityError`）。验证：无凭据/错凭据 401，正确凭据 200；配置 iframe 200 且头为 `SAMEORIGIN`；经 nginx 的 socket.io 可维持 ≥20s 且出现 `$ ` 提示；`:80` 仍 200；本机 18080/18090 未改。口令与 `auth.json` 正文不入库。操作细节见同一 ops 手册 §13。

### 0.3 三层模型路由与 CLI 模型池（实现完成，证据部分闭合）

2026-08-24 已完成三层实现、自动化门禁和两路独立终审，当前 `delivery_status=verified-partial`，未提交、未推送、未发布。第一层真实 IDE metadata-only probe 证明新建 Explore/generalPurpose child 可使用不同于父会话的模型，并且 child `requested_model.model_id` 与 runtime ModelID 一致；这只证明新 spawn 的模型传播，不证明运行中 child 热切换。

第二层 Provider fallback 已支持全链 `maxHttpAttempts` 默认 5/可配 2–9、`maxWaitSeconds` 默认 8/可配 1–30，单渠道固定最多 3。共享预算覆盖 `3+2`、`1+3+1`、wait=0、超预算 `Retry-After`、HTTP 500 只同渠道重试、取消、raw bytes/model event 后零切换和兼容性跳过。配置保存改为用后端派生 ID 的完整 adapter 集合先校验、再剥 ID 序列化；逻辑 adapter 不得嵌套成为另一条 fallback 链的物理成员。UI 增加预算、逻辑路由、费用/隐私/模型语义/工具兼容提示，逻辑 alias 不再直接发送 endpoint 测试请求。

第三层新增独立 `tools/cursor-cli-model-pool` Go module，按有序物理模型各启动一次。它用 `agent models` 与 BYOK 配置精确交叉核验并拒绝 fallback-enabled alias；prompt 只走 stdin；未知错误 fail closed；任意 thinking/assistant/tool/未知事件或 Cursor worktree mutation 后禁止跨模型重放。write 模式不执行 `git worktree add`，只监视 Cursor 的真实 `~/.cursor/worktrees/<repo>/<name>` 路径；fsnotify 事件与前后 snapshot 共同形成 sticky mutation 门禁。metadata-only journal 权限为 `0600`，不保存 prompt、NDJSON 正文、工具参数或凭据。使用说明见 `tools/cursor-cli-model-pool/README.md`，198 可选部署边界见运维手册 §14。

验证已通过：根 module `go test ./...`、全量 race、vet；Provider 定向 test/race/vet；前端配置投影与生产构建；CLI module test/race/vet/build；日志分析器 test/race/vet；临时 HOME 的 CLI `validate`/`dry-run`；发布隔离、禁止路径与 `git diff --check`。独立终审首轮发现并修复三类承重问题：前端重复实现渠道 SHA-256；CLI 监视错误 worktree 路径；终审阶段逻辑 alias 可嵌套入 Provider 链、短暂 worktree mutation 可漏检以及成功 HTTP 200 被错误分类。返工后两路复审均无剩余 P0/P1。

2026-08-25 用户本机真实观测（未提交、未改 18080/18090 PID）：逻辑路由 `grok-HA`/`543fe17c50d81660` 启用 fallback，primary 为故障物理渠道 `Grokeeror`/`d5ab6805830e5baa`（`127.0.0.1`，`modelID=dd`），candidates 为 `grok-hongai`/`3d2b0ff4a6be3e42` 与 `grok`/`378723ba5535e672`，全链 5 attempts / 8s。`provider_fallback_attempt` 共 54 条、28 个 `model_call_id`：13 次 Grokeeror `transport` 后 hongai 成功（used 4/5）；13 次 hongai 随后 `server_5xx` 且 `attempt_budget_exhausted`（used 5 remain 0），第三候选未启动，符合 primary 吃满 3 后只剩 3+2。预算字段 used+remaining 恒等于 5，wait 未耗尽。CLI 池在临时 HOME（复制 `config.yaml`，Library 软链以通过 `agent login`）对用户指定的 `3d2b0ff4a6be3e42`/`45719971585b2646`/`506d30d8e14b7b5e` `validate`/`dry-run` 通过；引用 `grok-HA` 返回「禁止引用 providerFallback.enabled=true 的逻辑适配器」。仓库 cwd 的 Ask `run` 首模型成功（`system/init → user → thinking* → assistant → result/success`），因此未切到第二/第三物理模型；从 `/tmp` 启动时 Cursor Workspace Trust 产生非结构化错误，控制器记 `unknown` 并 fail-closed、不换模型。journal `0600`、无 prompt/凭据。副作用：运行中 18090 把 `lastAgentModelHash` 从 `grok-HA` 写成 `grok-hongai`；23 个 adapter 与 fallback 链字段未变，未创建真实 `cli-model-pool.yaml`。

证据缺口：本机没有 `wails3`，独立 Vite 页面因 `/wails/runtime` 404 无法挂载，因此浏览器视觉验收未通过；真实 CLI 两模型 pre-output 故障切换仍未发生（首物理模型已成功）。故本工作包标 `verified-partial`，不得宣传为 CLI 故障切换和 Wails 浏览器验收均完成。

### 0.4 配置写竞态与物理上游容量（能力验收完成，在线未启用）

已完成（2026-08-25；随本次汇总提交交付，未推送、未发布）。普通 UI 保存现在会在 Store 锁内读取最新 YAML，以 UI payload 更新用户字段并保留最新 `lastAgentModelHash`；运行时 hash 更新只 patch 该字段，相同值不写盘、不通知 listener、不触发 Host rebuild；完整导入继续通过显式 replace 全量替换并允许替换 hash。Manager 写事务锁串行提交磁盘、current 和 snapshot，写盘失败不推进内存。确定性交错、并发 race、失败回滚、hash no-op 和 import replace 均有自动化覆盖。

物理 adapter 新增可选 `maxConcurrentRequests`：缺失/0 保持无限并发，非零允许 1–16；逻辑 fallback alias 必须为 0，同 provider、规范化 Base URL 和 API Key 的物理渠道必须配置一致。resolver 将限制和只在内存存在的 SHA-256 上游组身份投影到真实请求；进程级 limiter 固定最多等待 2 秒，槽覆盖完整 Stream 及同渠道 retry。容量超时为 typed `capacity_unavailable`，不消耗 HTTP attempt 或 fallback retry/backoff wait，只在零 HTTP、零原始字节、零 model event、零副作用窗口切到不同上游组；同组候选跳过，父 context 取消不 fallback，release 不泄漏。API Key、Base URL 和组 hash 不进入日志、事件或错误。

主控集成复查发现并修复了一个跨切片 P1：resolver 虽已产生容量值，`applyChannelToRequest` 原先没有用 `ResolvedChannel` 覆盖 `StreamRequest`，导致真实配置无法生效而仅测试手工请求字段有效。修复后补了请求投影、真实 HTTP 峰值、Manager legacy snapshot 和上游组规范化回归；独立复审确认无剩余 P0/P1。

验证通过：容量与配置定向 test；根 module `go test ./... -count=1`、`go test -race ./... -count=1`、`go vet ./...`；前端投影测试和生产 build；CLI 独立 module test/race/vet/build；日志分析器 test/race/vet；`git diff --check` 与 proto/MITM/certs 保护路径检查。Apple Silicon / macOS 14.6.1 使用隔离临时工具链运行 `task build`，生成版本 `0.0.49.5`、约 23 MiB 的 `bin/macos-arm64.dmg`（SHA-256 `8ad056b49386841ba2cd1a8a3cff7ae3489948f38e9be47373da693090d93841`）；`hdiutil verify`、只读挂载、Info.plist/buildinfo 版本、Mach-O arm64 与 adhoc codesign 校验通过。DMG 受 `bin/` ignore 规则保护，不纳入 Git，且未做 Developer ID 签名或 notarization。详细合同见工作决策基线 §10.9、系统 Design §14.10，详细任务证据见 `task/todo.md` 的 `config-race-upstream-capacity-20260825`。

用户明确选择不修改当前真实 `grok-HA` 配置，本次也未读取后改写该文件、未占用或重启 18080/18090。因此可声明“容量能力已实现并经非零 fixture 验证”，当前在线 `grok-HA` 仍为无限并发，不能声明在线容量风险已启用关闭。

### 0.5 `v0.0.49.6` 发布

本次发布版本使用 `0.0.49.6`。版本事实源 `build/config.yml`、Wails macOS/Windows/Linux 构建元数据、`release-notes.md` 与归档 `releaselog/0.0.49.6.md` 已按该版本对齐；发布说明包含 Provider fallback 覆盖优先预算分配、五物理渠道配置与测试交互修正，以及此前已验证的多层模型路由、配置写事务和可选物理上游容量能力。2026-08-25 用户最新要求已取代此前“仅生成本地资产”的安排：`cli` 变更合入 `noad` 后，README 的“当前稳定发布”更新到 `v0.0.49.6`，发布资产上传到 `yaogjim/cursor-byok` GitHub Release，标签必须指向 `noad` 的发布提交。

### 0.6 Fallback 配置交互修正（自动化验收完成，视觉待补）

2026-08-25 已完成本轮配置交互调整，并纳入本次提交及 `0.0.49.6` 本地发布候选。“测试全部”继续只调度物理 adapter，但现在静默跳过逻辑 alias，不再弹出“已保存/需实际运行验证”的误导提示；单独点击逻辑 alias 测试仍保留运行验证提示。通用 Select 的视口可用高度现在施加到真实 `ul` 滚动容器，并保留键盘聚焦时的就近滚动，修复长列表只能用方向键看到后续 adapter 的问题。

Fallback 链上限从 1 primary + 2 candidates 扩展为 1 primary + 4 candidates，总共最多 5 个物理渠道。前端候选槽改为数据驱动的连续 4 槽，后一槽只在前一槽已选时显示，清空中间槽会截断后续槽；每个下拉继续排除 primary、逻辑 alias 和其他槽已选渠道。前后端共享上限校验，第 5 candidate 被拒绝；resolver 保持原循环并经测试证明五通道顺序完整投影。全链预算合同未改变：默认 5 attempts / 8 seconds，范围 2–9 / 1–30，单渠道最多 3，渠道增多不保证链尾一定获得 HTTP attempt。

验证通过：`node frontend/scripts/test-config-projection.mjs`；后端 config/client/model 定向测试；`go test ./internal/... -count=1`；`npm run build --prefix frontend`；受改文件 lint、gofmt 与 `git diff --check`。测试/build 只有既有 macOS deployment target、`--localstorage-file` 和 chunk-size warning。构建生成的 i18n 文件已恢复，不纳入变更。本机仍缺少 `wails3` 和 `task`，没有可用开发 UI 端口；为避免扰动运行中 Cursor 的 18080/18090，未做真实窗口视觉点击，因此当前状态为 `verified-partial`，缺口仅为 UI 视觉交互证据。

### 0.7 Multi-Client Chat Gateway 阶段 0/1（实现完成，证据部分闭合）

2026-08-25/26 已按已批准计划交付最小纵向切片，`delivery_status=verified-partial`，未提交、未推送。合同见工作决策基线 §10.10、系统 Design §14.11 和 `task/todo.md` 的 `multi-client-chat-gateway-phase0-1-20260825`。独立 `internal/gateway` 监听默认 `127.0.0.1:18091`，默认关闭、loopback + Bearer；复用现有 Provider Gateway/Router；token 不进普通投影/导出/localStorage/日志；默认导出剥离 token 后再导入会 overlay 现有 token。自动门禁（定向五包、`internal/...`、相关 race、`go vet ./internal/...`、前端投影/build、`git diff --check`）通过；`proto/`、MITM、certs 无 diff。真实 Cherry/OpenAI SDK、Wails 视觉验收和 Cursor 全量回归仍是证据缺口，不得标 accepted。本包不扰动运行中 18080/18090。

- **阶段 1 补充验证（2026-08-26）**：修复 OpenAI Chat 纯文本 `content` 数组兼容性，补充流式首块 `assistant` 角色，并严格拒绝非 `null` 的空 `tools` 数组。新增真实 TCP listener smoke 在隔离 `127.0.0.1:18091` 上依次验证 `/v1/models`、非流式 Chat 和流式 Chat；Provider 使用内存 fixture，未连接真实上游。`18080`、`18090` 未被启动、停止或替换。

### 0.8 双集成导航与数据概览（实现已落地，Wails 视觉未做）

2026-08-26 已按已批准计划 `.cursor/plans/双集成导航与数据概览改造计划_2622a26e.plan.md` 把主窗口改成五页同层导航，`delivery_status=verified-partial`。合同见工作决策基线 §7.4/§10.13、系统 Design §4.1/§10.1/§14.15，任务证据见 `task/todo.md` 的 `dual-nav-overview-20260826`。

- 页面：数据概览 `/`、Cursor 集成 `/cursor`、网关集成 `/gateway`、上游模型 `/models`、系统设置 `/settings`。侧栏短名为「概览 / Cursor / 网关 / 模型 / 设置」。Cursor 与 Gateway 同层，不是父子模块。旧 `/config`、`/model-config` 分别重定向到设置和模型页。主窗口默认 `1100×720`，最小 `980×640`。
- 保存：`SaveGatewayConfig` 只合并启用状态、监听地址和公开模型映射，磁盘 token 保留；Cursor / 模型 / 系统设置各有独立 section 入口。启停只使用已保存配置；Gateway dirty 时提示先保存本页。
- 运行隔离：Gateway 仍只操作 `127.0.0.1:18091`，不启动 MITM，不改变 18080/18090。复制 token 区分尚未生成、WebView 拒绝和成功。
- 数据概览：`GetHomeMetricsReport` 从 `usage.json` 的 `daily[]` 按 `7d` / `30d` / `all` 过滤并聚合 KPI；时区固定 UTC。首期没有近 1 小时、今日、自定义范围，也没有小时热力图；不用 `recent_events` 冒充完整日历。
- 本轮文档收口只修改决策基线、系统 Design、`task/todo.md` 和本文，未重跑 Go/前端命令，未做 Wails 窗口视觉点击。不得声称视觉验收已完成，不得标 accepted。

### 0.9 v5 四页控制面（自动化验证通过，视觉与真实授权部分待补）

2026-08-26 已按已批准 v5 计划完成四页控制面实现，当前 `delivery_status=verified-partial`。合同见工作决策基线 §7.5/§10.14、系统 Design §4.2/§10.2/§14.16，详细任务与命令证据见 `task/todo.md` 的 `ui-v5-shell-20260826`。

- IA：总览 `/`、接入 `/access?client=gateway|cursor|codex|claude`、模型 `/models`、设置 `/settings`。旧 `/cursor`、`/gateway` 重定向到对应 client；接入页按 master-detail 展示真实 Cursor/Gateway，Codex/Claude 为生产 unsupported 空态。
- 保存：继续 per-scope；接入标签脏点是 Cursor/Gateway 脏状态并集；路由切换、顶层离开和兼容路径均按 scope 检查未保存修改。模型页和设置页保留独立保存、导入导出与错误状态。
- 主题：枚举为 `light` / `dark` / `system`，默认缺失或未知值回退 `light`；`system` 持久化并在运行时跟随操作系统主题变化。
- 统计：`24h` 消费 `usage.json` 持久小时桶，`30d/all` 消费日桶；报告返回真实空态，不从 `recent_events` 或 fixture 补造活动。小时 schema、迁移、保留、并发写入和报告测试已覆盖。
- 运行控制：Cursor 启动调用真实 `LaunchCursor`，应用未发现或启动失败会返回明确错误；未批准有界 `RestartProxy`，页面不使用 stop/start 模拟重启。
- 模型与设置：模型页已完成真实计数、筛选、搜索、列表/栅格、排序、编辑/测试/复制/删除、批量取消和完整配置导入导出；设置页已完成基本设置、会话与日志、网络与请求、数据与恢复四段面板，计划中控件保持禁用且无副作用。

自动化验证已通过：`node frontend/scripts/test-config-projection.mjs`、前端 Node 路由/指标测试、`npm run build --prefix frontend`（121 modules）、`go test ./... -count=1`、`go vet ./...`、`ReadLints` 和 `git diff --check`。构建仍只有既有 Node `--localstorage-file` 与 chunk-size warning，Go 测试仍只有既有 macOS deployment target linker warning。

证据缺口：本机没有可用 Wails runtime/`wails3`，因此四页真实窗口点击、980×640 窄窗口、系统主题 OS 变化和拖拽区视觉验收未执行；Codex/Claude 真实授权、续期、配置同步和 ACP 端到端验收分别等待独立后端/真实客户端 Design Gate。故当前状态保持 `verified-partial`，不得标为 accepted。

### 0.11 中断恢复与错误传播治理（实现完成，真实故障注入部分待补）

2026-08-28 已完成中断恢复工作包实现，`delivery_status=verified-partial`。HTTP 524 仅在零输出、零工具进度窗口进入精确 retry/fallback；RunSSE terminal 保留脱敏 HTTP 状态、错误分类、Request ID 和真实 retry decision。安全 automatic-continuation 已接入 RunSSE/Bidi actor，默认关闭、每 turn 最多一次，只允许已有文本/思考且无工具、副作用、checkpoint 或取消的场景，并创建新的 `model_call_id`、独立 usage/trace、重叠剥离和无进展熔断。

流诊断补齐 header/首末字节/body 结束、close cause、partial boundary 和 transport outcome；observability rotation 只由存储设置触发，退出先 drain、超时再取消并记录原因和结果；SCM/FSSync/checkpoint/client TLS 预期噪声降级，真实 provider/5xx/timeout/upstream TLS 失败保持 ERROR；fallback `_fbN` 不再污染业务 `model_call_id`，成功解码 Bidi 不再误标 `decode_error`。相关 package 定向 test/vet、日志分析器测试、`git diff --check` 与根模块构建通过。真实 Cursor 多段 continuation 和真实 TCP RST/TLS 故障注入未执行，故不得标 accepted。

### 0.12 Provider 流截断根治（第一阶段完成，Transport A/B 与真实注入待补）

2026-08-30 已完成共享 Provider 流读取路径的第一阶段治理，`delivery_status=verified-partial`，未提交、未推送、未发布。故障证据表明 OpenAI/Anthropic 都可能在 HTTP 200 和正常输出后以 `unexpected_eof` 结束，优先共同故障面是 Gateway→Provider 的共享 HTTP Transport 与公共流读取路径，而不是 Cursor 客户端解码器或上下文硬上限。

- 观测：最终 HTTP attempt 记录协议版本、Content-Encoding/Go 自动解压、Content-Length、连接复用/idle、原始字节数、首末字节、底层 typed error、最后 SSE 事件类型、response ID 短哈希、sequence/status 和累计零字节恢复次数；这些字段投影到 provider/turn terminal，不记录正文、工具参数或 Authorization。
- 协议：OpenAI Responses 支持 CRLF、空行事件边界、多行 `data:` 与最后事件后直接 EOF；`[DONE]`/`response.completed`、Anthropic `message_stop` 为成功终态，failed/cancelled/incomplete/显式 error 为独立 Provider 协议终态；未见合法终态的 EOF 保持 truncated，未知类终态事件不会被猜成成功。
- 恢复：只有零 provider 字节、零 `ModelEvent` 且属于 typed EOF/unexpected EOF/TCP reset/HTTP/2 reset/GOAWAY 白名单时，才在同渠道最多新增一次请求并受现有 attempt/wait 预算约束。读到任意字节或事件后禁止原请求重放；4xx、认证/配额、语法错误、取消、deadline 和明确协议终态不重试。
- continuation：既有 checkpoint continuation 的开关、单次预算、工具/副作用/checkpoint/pending interaction/subagent/Gateway 路径门禁不变；新增非瞬时截断错误抑制，避免显式 Provider 终态进入纯文本续写。本阶段没有扩大部分输出自动恢复。
- Transport A/B：OpenAI/Anthropic Provider 客户端新增环境变量 `CURSOR_BYOK_PROVIDER_TRANSPORT_PROFILE`，允许互斥的 `auto`（默认）、`http1`、`no_compression`、`fresh_connection`、`direct`。未知值或组合值 fail-closed 回到 `auto`；`direct` 只绕过显式 HTTP/SOCKS proxy，不能绕过操作系统 TUN。HTTP/1.1 的真实 TLS 协商已有自动测试，但没有真实截断率数据。
- 验证：无缓存 netproxy/model/forwarder 定向回归、`go test -count=1 ./internal/netproxy ./internal/backend/...`、`go vet ./internal/...` 与 `git diff --check` 通过。确定性 fixture 覆盖 completed-at-EOF、failed/cancelled/incomplete、CRLF/多行 data、缺失终态、plain/unexpected EOF、TCP reset、HTTP/2 reset/GOAWAY、一次上限、raw bytes/model event/取消/4xx 抑制、最终 attempt diagnostics 重置/投影及 HTTP/1 实际协商。额外完整 `go test -count=1 ./internal/...` 的受影响包均通过，但命令最终被两个外部 CLI smoke 阻断：Codex 临时插件 clone 目录清理竞态，以及本机 OpenCode 数据库缺少 `name` 列；没有为通过测试而修改产品逻辑。

仍待完成：按 `auto`、`no_compression`、`fresh_connection`、`http1`、`direct` 顺序做真实单变量网络采样；Cursor→Gateway 断连与 Provider 截断边界注入；full/provider 日志采样后降回 basic。当前不得宣称真实网络截断率已下降或默认 Transport 策略已经确定。

### 0.10 模型页保存身份变更（自动化复现与修复通过，视觉未点）

2026-08-28 修复模型管理页编辑后保存失败。用户截图两类症状：`模型适配器 providerFallback.primaryChannelID 引用了不存在的渠道 "dce4005402c60e65"`，以及切换 OpenAI/Anthropic 后 `模型 1 的模型标识不能为空`。任务证据见 `task/todo.md` 的 `model-save-identity-remap-20260828`。

- 根因 1：渠道 ID 由身份字段派生；前端原先剥 ID 后再保存，后端重算 ID，fallback 仍引用旧 ID。`SaveModelAdapters` / `SaveUserConfig` 现在使用请求携带的旧 ID 与磁盘 adapter 精确 remap；新 adapter 的 ID 为空，等数量删除加新增不会被误配为身份变更。
- 根因 2：HEAD 类型切换把 `draft.modelID` 置空。现在保留当前标识，只补缺省 endpoint / thinking effort。
- 真悬空渠道引用、空模型标识仍拒绝。未改 proto、MITM、证书、18080/18090。
- 本轮未做 Wails 窗口点击，不得标 accepted。

### 0.12 Codex/Claude 接入详情与模型管理 UI（自动化通过，Wails 视觉未点）

2026-08-28 已按用户确认的三张截图区域应用到真实前端，`delivery_status=verified-partial`。范围仅限 Codex 接入详情、Claude Code 接入详情和模型管理主体；未改主导航、总览、Gateway、Cursor、设置。Codex 使用 OpenAI 品牌图标，Claude Code 使用 Anthropic 品牌图标与品牌橙色。因无真实订阅授权 API，接入详情展示 0 账号空态「暂无授权账号」，授权/同步/测试/保存按钮全部 disabled 且无 click handler，不写入截图演示账号。模型页保留真实模型数据，并应用提供商筛选、彩色 chip、无图标的导入/导出、清除全部确认和精简操作菜单。浅色仍为新配置默认主题。

验证：`npm run build --prefix frontend`；`npm run test:config-projection --prefix frontend`；`node --test frontend/src/router/access.test.js`；相关文件 `git diff --check`。配置投影测试已对齐禁用「添加授权」空态和完整提供商 Tab。本机没有可用 Wails runtime，未做真实窗口视觉点击，故不得标 accepted。

### 0.13 本地编译 macOS v1.50.3

2026-08-28 按用户要求将版本号升到 `1.50.3` 并编译本机 macOS 包。`build/config.yml`、darwin Info.plist、Windows/Linux 构建元数据、`release-notes.md` 与 `releaselog/1.50.3.md` 已对齐。未发布 GitHub Release，未改 README 当前稳定发布（仍为已发布的 v1.50.1）。

验证：`PATH=/Users/yaogj/go/bin:$PATH task build` 生成 `bin/macos-arm64.dmg`（约 22 MiB）。挂载后 Info.plist 版本为 `1.50.3`，可执行文件为 Mach-O arm64 且包含注入版本 `1.50.3`，adhoc codesign，`hdiutil verify` VALID，SHA-256 `ecf330bd61fbcac3133028dfb518df56722d57f6d075c573f22608889ba89ef9`。未做 Developer ID 签名或 notarization，未构建 Intel 包。

### 0.14 Cursor 设置清理所有权隔离

2026-08-28 已修复 `internal/client` 生命周期测试误删真实 Cursor 代理设置并诱发 `ERROR_NOT_LOGGED_IN` 的问题。`ProxyService` 现在只有在成功执行 `ApplyCursorSettings` 后才获得清理资格；设置写入会用实例 owner 标记和跨进程文件锁转移所有权，旧实例或未 Apply 的测试实例不能删除新实例设置，macOS `NODE_EXTRA_CA_CERTS` 清理也在同一所有权校验内执行。生命周期 fixture 已改用临时 Cursor 配置路径，并覆盖未 Apply 退出保留设置、旧 owner 不清理新 owner 和所有权存储行为。

验证通过：`go test ./internal/cursor -count=1`；`GOMAXPROCS=2 go test ./internal/client -count=1 -timeout 180s`。完整 client 测试前后真实 `~/Library/Application Support/Cursor/User/settings.json` 的 SHA-256 一致；未启动、停止或替换运行中的 18080/18090。

### 0.15 本地编译 macOS v1.52.0

2026-08-29 按用户要求将版本号升到 `1.52.0` 并编译 Apple Silicon macOS 包。`build/config.yml`、darwin Info.plist、Windows/Linux 构建元数据、`release-notes.md` 与 `releaselog/1.52.0.md` 已对齐；构建资产生成后恢复并保留工作树原有的 macOS 最低版本、Linux GTK/WebKit 和 Windows 安装范围改动。未发布 GitHub Release，未更新 README 当前稳定发布。

首次使用 Go 1.26.3 构建时，大型生成文件 `aiserver_v1.connect.go` 的编译进程被系统终止；切换项目现有 Go 1.25.0 后定位到剩余磁盘空间不足。清理失败构建临时目录和 Go build cache 后，以 `GOMAXPROCS=2 GOFLAGS=-p=1 task build` 成功生成 `bin/macos-arm64.dmg`（24,000,981 bytes）。挂载验证 Info.plist 与二进制注入版本均为 `1.52.0`，可执行文件为 Mach-O arm64，adhoc codesign 有效；`hdiutil verify` VALID；SHA-256 `0adcb0b3a32c5d581169642c1b530b819380f200f027d15017db4d8f8bfcf365`。未做 Developer ID 签名或 notarization，未构建 Intel 包。

### 0.16 Codex/Grok 授权接入页拆分

2026-08-29 根据用户启动 `1.52.0` 后的截图反馈，移除接入中心底部混合展示的全局“上游订阅认证”区域。Codex 的 `auth.json` 导入、设备码授权、状态、用量和清除副本全部进入 Codex 接入详情；Grok 的设备码授权、账号列表、激活、删除和用量进入独立 Grok 接入详情。左侧顺序固定为共享入口、Cursor、Codex、Grok、Anthropic；Anthropic 保留计划中占位，旧 `client=claude` 查询兼容归一化到 `anthropic`。

本轮只调整前端信息架构、提示、品牌样式、语言目录和路由门禁，不修改认证协议、凭据存储或模型请求链路。验证通过：`npm run build --prefix frontend`、`node frontend/scripts/test-config-projection.mjs`、`node --test frontend/src/router/access.test.js`（5/5）。构建只有既有 chunk-size warning；未重新打包 macOS DMG，未做真实 Wails 窗口点击，因此状态为 `verified-partial`。

### 0.17 Codex 多账户管理与安全轮换

2026-08-29 按用户确认策略实现 Codex 多账户池，同时保持模型配置只选择 `credentialSource=codex`、不绑定具体账户。`codex-auth.json` 从旧单账户结构兼容迁移为版本化 `accounts[]`；第一个账户自动激活，后续新增账户作为备用，重复导入同一账户更新凭据但保留激活、套餐和用量状态。Codex 接入页改为真实账户列表，支持激活、逐账户刷新双窗口用量、删除和清除全部副本。

运行时 401 定向刷新原请求账户；刷新确认失效后只将该账户标记为需要重新授权，再选择备用账户。明确 quota 错误只在零模型输出、非模型测试且共享 retry budget 可用时幂等标记失败账户、切换下一可用账户并重试一次；同一旧账户的并发重复信号不会把 active 从 B 继续推进到 C。已知额度重置时间到达后账户恢复候选资格。固定 Codex 上游、`ChatGPT-Account-Id`、请求体白名单和 token 不写配置的边界保持不变。

验证通过：`go test ./internal/subscriptionauth -count=1`、`go test ./internal/backend/agent/model -count=1`、`go test ./internal/backend/server/config -count=1`、`node frontend/scripts/test-config-projection.mjs` 和 `npm run build --prefix frontend`。已重新生成并核验包含本功能的 Apple Silicon macOS `1.52.2` DMG：应用版本 `1.52.2`、Mach-O arm64、最低 macOS `10.15.0`、codesign 有效、`hdiutil verify` VALID；产物 23,070,403 bytes，SHA-256 `467bb52b1a04ef421f7df6ae1cf09e2e15cf5cf8346e594a6f38336c956d7f7d`。未使用真实订阅 token 请求外部 Codex，未做 Wails 窗口视觉点击，因此交付保持 `verified-partial`。
### 0.18 sub2api 账号选择导入与用量刷新桥接

2026-08-29 根据 Codex 接入页运行截图修复逐账户用量刷新绑定缺失，并为 Codex/Grok 接入页增加 sub2api JSON 导入。导入流程先在后端按当前页面 provider 过滤：Codex 接受 `openai/codex + oauth`，Grok 接受 `grok/xai/x.ai + oauth`，同时要求 access token 与 refresh token；随后前端弹出候选账号列表供多选，只导入用户选择且属于当前页面类型的账号。源文件保持只读，凭据只进入应用私有账号池，重复账号更新原记录且后续导入不抢占当前激活账号。

验证通过：订阅认证 Go 测试（包含用户提供 sub2api 文件的只读解析、provider 过滤、选择导入和源文件不变）、Wails bindings 生成、前端配置投影和生产构建。Wails 生成结果确认公开了 `RefreshSubscriptionAccountUsage`、`PreviewSub2APIImport` 与 `ImportSub2APIAccounts`；桥接包完整测试因大型生成文件编译超过两分钟后终止。未使用真实外部订阅请求，未做 Wails 窗口点击，因此状态为 `verified-partial`。

### 0.19 本地编译 macOS v1.52.3

2026-08-29 按用户要求将版本号升到 `1.52.3` 并编译本机 macOS 包。`build/config.yml`、darwin Info.plist/Info.dev.plist、Windows/Linux 构建元数据、`release-notes.md` 与 `releaselog/1.52.3.md` 已对齐。未发布 GitHub Release，未改 README 当前稳定发布。

使用 Go 1.25.0、`GOMAXPROCS=2` 和 `GOFLAGS=-p=1` 完成 `task build`，产物为 `bin/release/1.52.3/cursor-byok-1.52.3-macos-arm64.dmg`（24,019,575 bytes）。挂载后 Info.plist 版本为 `1.52.3`，可执行文件为 Mach-O arm64 且最低 macOS `10.15.0`，codesign 校验有效，`hdiutil verify` VALID，SHA-256 `1b63be249e0bafb6955d2deedf1e29d81d17309123b4597d489ddbcd9c11f635`。本版本包含 Codex 多账户池、sub2api JSON 多选导入和逐账户用量刷新桥接修复。未做 Developer ID 签名或 notarization，未构建 Intel 包。
### 0.20 订阅账号列表滚动与 sub2api 弹窗关闭修复

2026-08-29 根据 `1.52.3` 运行截图修复两个前端问题：Codex/Grok 账号列表在固定高度授权卡片中改为独立纵向滚动区，标题和底部操作栏保持可见；sub2api 确认导入成功后直接重置并关闭选择弹窗，不再调用会被 `busy=true` 拦截的手动关闭函数。验证结果以 `task/todo.md` 的 `subscription-account-list-modal-fix-20260829` 为准；未重新打包 macOS DMG。

### 0.21 Gateway 可用性测试与 managed Codex 请求体边界

2026-08-29 本轮在上一轮 1.52.3 功能基础上补齐两处改动，随 1.52.4 提交。

Gateway 接入卡片新增「测试可用性」：启动 Gateway 后自动对本机入口执行一次真实 HTTP 探测（`GET /v1/models`，带 Bearer token），返回监听地址、公开模型数量与毫秒延迟；卡片状态区实时显示入口可用性与极简使用引导，token 复制/轮换改走 Wails 原生剪贴板 `Clipboard.SetText` 并等待写入结果，失败给出可读错误。桥接层新增 `TestGateway`、`RefreshSubscriptionAccountUsage`、`PreviewSub2APIImport` 与 `ImportSub2APIAccounts` 绑定。

managed Codex ChatGPT Responses 请求体白名单不再透传 `previous_response_id`：该 ID 与签发它的 ChatGPT 账号绑定，托管场景无法验证归属，按 fail-closed 剥离；static OpenAI Responses 保持原请求体不变。回归覆盖 managed 剥离与 static 保留两条路径。订阅模型测试改为可注入的 stream 函数，验证 Codex/Grok 固定上游归一化后凭据元数据正确注入且不写回原 adapter。

验证结果以 `task/todo.md` 的 `macos-build-1.52.4-20260829` 为准。使用 Go 1.25.0、`GOMAXPROCS=2` 和 `GOFLAGS=-p=1` 完成 `task build`，产物归档为 `bin/release/1.52.4/cursor-byok-1.52.4-macos-arm64.dmg`（24,015,566 bytes）；应用短版本与 bundle 版本均为 `1.52.4`，最低 macOS `10.15.0`，Mach-O arm64，codesign 校验有效，`hdiutil verify` VALID，SHA-256 `ba3321f551a74127dd760a9a40703e22492a5c6a93b5887eaf64ac41185c6a62`，`SHA256SUMS` 校验通过。已提交（`9c4db4f`）并 push 到 `gateway` 分支。未做 Developer ID 签名或 notarization，未构建 Intel 包，未发布 GitHub Release。

### 0.22 上游 `v0.1.5` 深度审阅与同步安全中止

2026-08-30 已完成上游正式版 `v0.1.5@b807608`、最新主线 `upstream/main@9120b90` 与当前 `gateway@534ffc0` 的三方能力核对。正式版后的主线只删除废弃 `server_backup/**`。本地 `main@305b108` 与上游已分叉，隔离 worktree 的显式 merge 出现跨架构冲突，已按 Runbook 中止；本地 `main`、`gateway` 和工作树保持不变，无提交、无 push。

移植顺序已经收口：P0 先修复 Rule 文件权限、symlink/路径、原子写和容量上限；P1 独立实现账号隔离的 managed Codex 缓存亲和，同时继续 fail-closed 删除 `previous_response_id`；P1 再设计显式 opt-in 的 Rule 离线 journal/镜像；P1/P2 只增加官方、静态 BYOK、Codex 与 Grok 的展示分组。官方/BYOK 切换、双向子代理、普通 OpenAI/Anthropic cache、Provider 空闲超时、Codex/Grok 主链路、额度与轮换无需重写；Deno 插件框架、Rust provider/router 和完整 conversation runtime 不整体移植。上游性能、内存和缓存命中幅度缺少可复现 benchmark，继续标为未验证。详细证据和最小移植单元见 `docs/prd_cursor_byok_当前功能与上游差异.md` §16。

### 0.23 Provider 历史净化（已完成并验证）

2026-08-31 已完成目标感知来源身份的 Provider 历史净化，`delivery_status=verified`，未提交、未推送。发送前按目标来源身份判断 opaque 兼容性；跨身份剥离 opaque reasoning 与 Responses item 元数据，保留文本和工具链。HTTP 400 脱敏摘要进入诊断；最终 JSON 编码请求体预检 32MiB 上限，`request_build` 不重试、不 fallback。复审发现并修复 provider done origin 清零导致落盘丢失、tool flush 顺序和 safety suppression。验证：`/opt/homebrew/bin/go test -count=1 ./internal/backend/agent/model ./internal/backend/agent/prompt ./internal/backend/forwarder`、同范围 `go vet`、`git diff --check` 通过。任务证据见 `task/todo.md` 的 `provider-history-sanitize-20260831`。


已完成（2026-08-23，未提交、未发布）。治理实现位于隔离分支/worktree `agent-governance-0.0.49.2` / `cursor-byok-governance-0.0.49.2`，基线仍为 `v0.0.49.2` 发布提交 `487856170b29380671477e843d7fec15250323ae`；当前主工作树的无关 WIP 与两个 recorder/exporter 专用 stash 均保持隔离。

本治理包已接通五项能力：按 `model_call_id` 聚合内部 reasoning replay；metadata-only `execution_evidence` 账本；mutation 后 verification stale 判定；证据不足时最多一次提醒续跑的完成门禁；agent/subagent prompt、`turn_completed` 和 debug recorder 的白名单诊断。账本只接受结构化 ToolCall 与终态 result，成功 mutation/verification 使用最终持久 sequence，tool result 与 evidence 同一追加批次写入；重复 result、跨 turn、restart、subagent recovery、unknown MCP、pending/failed/canceled 均按保守规则处理。完成门禁从最新持久 canonical history 重建，不依赖可能滞后的 live 索引；纯问答与 Ask/Plan 不受编辑门禁影响。

三路独立终审均已闭合。replay 方向修复了两个 P1：orphan reasoning 不再跨 `model_call_id` rehome；provider signature 与 exact reasoning content 绑定，不再形成“新正文 + 旧签名”。此前阶段已关闭弱 tuple 丢失、AwaitShell 无 exit、脚本前缀假阳性、编辑+解释绕过、中文建议问句误触发、公共 transcript 合法 tool path 误报和诊断投影 fail-open。最终复核未发现新 P0/P1；账本/门禁和 prompt/诊断/隐私方向无可复现 P0/P1/P2。

最终新增集成回归证明：completion gate 的结构化 prompt reminder、`execution_evidence` 与 `completion_gate` metadata 会保留在 canonical history，但不会进入公共 transcript；用户可见 assistant 文本和合法结构化 `tool_use.path` 仍被保留，reasoning 与内部诊断继续零投影。最终实跑通过公共 transcript 专项、forwarder 全包/race/vet、根模块 `go test -p 1 ./... -count=1 -timeout 900s`、`go vet -p 1 ./...`、gofmt 和 `git diff --check`。Stage 6 已通过的 `internal/...`、根客户端构建、prompt、前端配置投影/生产构建及两个独立 Go module 的 test/race/vet 证据继续有效。

环境记录：初次根全量并发链接曾因磁盘 `ENOSPC` 失败，串行 `-p 1` 后通过；本轮根测试首次因隔离 worktree 缺少真实 `frontend/dist` 在 `go:embed` setup 阶段停止，随后只读复用主工作树 `node_modules`/bindings 生成隔离临时 dist，根测试通过。临时 dist、依赖 symlink、bindings symlink、`gen` symlink 和验证进程均已清理。公开 proto、MITM/证书、发布资产、标签和两个专用 stash 无漂移。

保守兼容边界：裸 `modeladapter.Message` 二次 normalize 缺少 model-call 身份时不做 orphan rehome；旧 history 连续工具批次双方身份都为空时继续保留旧合并行为。这两项只用于避免旧数据破坏，不宣传为新 history 的身份隔离能力。真实 Cursor success/error/background/resume 六场景 fixture 仍待独立补证；本治理包不证明 child 从中断执行点自动续跑。

指定 transcript 最终复盘结论：原会话中因服务中断停止的 Stage 4 已在用户切换 LLM 服务后恢复并闭合；Stage 6 四条 `Superseded by newer request` 只是同一根测试命令被后续请求替代，后续串行全量测试已闭合，并无可直接 resume 的独立遗留任务。原始建议中唯一未逐字覆盖且可在当前合同内补齐的是显式 15K reasoning canary；现已把三工具共享 reasoning 回归升级为 15 KiB start/end canary，并通过专项、forwarder 全包/race/vet 和 diff 检查。更强的“assistant 文件声明逐项对照 Git diff”和“reasoning 超阈值时中途打断”不属于已批准 metadata-only 完成门禁语义，若要实施需另行设计；recorder/exporter stash 与真实 Cursor 六场景仍是独立工作包，未混入本治理包。

阶段状态、命令和缺口以 [`task/todo.md`](../task/todo.md) 的 `agent-governance-completion-20260822` 为准；治理包当前 `DELIVERY_STATUS=accepted`，但尚未 commit、push、tag 或发布，后续发布必须等待单独批准。

### 0.24 本地编译 macOS v1.60.0

2026-09-07 完成 `v1.60.0` Apple Silicon macOS 本地构建。版本号统一为 `1.60.0`（纠正提交 `f6ce0b0` 中 `0.060.0` 的写法，与历史 `0.0.x.y` 四段格式一致），`releaselog/0.060.0.md` 重命名为 `1.60.0.md`。使用 Go 1.26.1、Task 3.53.1、`PATH=~/go/bin:$PATH task build` 生成 `bin/macos-arm64.dmg`（24,225,414 bytes），并归档为 `bin/release/1.60.0/cursor-byok-1.60.0-macos-arm64.dmg`。挂载核验：Info.plist 短版本与 bundle 版本均为 `1.60.0`，二进制注入版本 `1.60.0`，Mach-O 64-bit arm64，adhoc codesign 有效；`hdiutil verify` VALID；SHA-256 `7e0d86254c84e9f8211337e5feb96866e0343a083b751c3e6fa083e8325d641f`，`SHA256SUMS` 复核通过。构建同时再生成 i18n catalog 行号引用（97 处 line 值刷新，无文案变化）。未做 Developer ID 签名、notarization、Intel 构建或 GitHub 发布；版本号修正与构建证据未提交，待用户确认。

### 1. 版本发布与交付

#### `v0.0.49.2` transcript 热修复

已完成（2026-08-22）。修复公开 Agent transcript 泄漏并重复输出 reasoning/thinking 的问题；内部 provider replay/signature 数据保持不变。发布提交为 `487856170b29380671477e843d7fec15250323ae`，三平台 GitHub Release：<https://github.com/yaogjim/cursor-byok/releases/tag/v0.0.49.2>。

`v0.0.49.1` 标签仍固定指向 `716b436ca0d79e34e52ea02a8ecc07f6579b5cfe`，旧标签和归档未覆盖。未完成 exporter 与独立 subagent recorder 已分别隔离在专用 stash，未进入本补丁版。

#### `v0.0.49.1` 发布收尾

已完成（2026-08-22）。最终交付范围为 macOS arm64 与 macOS amd64，不含 Windows/Linux。

### 2. Provider、子代理与 MITM 证据



#### 真实 Cursor 子代理协议补证

本地合同与 synthetic 回归已完成（2026-08-22；**不归档为完成**，synthetic 不等于真实）：

- [x] 系统 Design §14.7.10 已冻结六场景。
- [x] 落地 `source=synthetic`、`closes_stage_2=false` 的 `internal/backend/forwarder/testdata/subagent_contract_scenarios.json` 与 `subagent_fixture_test.go`；独立审查无 P0/P1。
- [x] 主控验证已实际运行并通过（2026-08-22）：`go test ./internal/backend/forwarder ./internal/observability -count=1 -timeout 90s`（forwarder 与 observability ok）；`go test -race ./internal/backend/forwarder ./internal/observability -count=1 -timeout 120s`（两包 ok，无 race）；`go vet ./internal/backend/forwarder ./internal/observability` 通过；`gofmt -d internal/backend/forwarder/subagent_fixture_test.go internal/backend/forwarder/subagent_real_observation_test.go` 无输出；fixture JSON 值级隐私扫描无用户绝对路径、credential-like token 或 raw UUID；`git diff --check` 通过；`internal/mitm`、`internal/certs`、`proto` 保护路径 diff 为空。本轮验证覆盖 synthetic 回归与 partial real observation，**不是** `source=real` 六场景通过。

partial real observation 已完成（2026-08-22；`source=real`、`closes_stage_2=false`，**不能**关闭 Stage 2）：

- [x] `internal/backend/forwarder/testdata/subagent_real_success_observation.json` + `internal/backend/forwarder/subagent_real_observation_test.go`。
- 14 个 run 均 `acknowledged` / handoff acknowledged / terminal succeeded / result file present；identity presence root/parent/tool/parent_request/parent_model_call/agent 为 14，`child_conversation` 为 0；`protocol_envelope_presence_available=false`。
- 采集只读取 `run.json`；`result.json` 只检查存在，不打开/复制正文；不保存 raw IDs。排除 1 个 dispatched run，但该排除数不是 JSON 可复算字段。
- 只能证明匿名成功交接聚合，不能证明 typed message / 五字段 presence、error/cancel/restart/resume/missing-parent。

系统 Design §14.7.11/12 已完成并经独立终审（实现尚未开始）：

- [x] §14.7.11 metadata-only `subagent_protocol_observed` 与 §14.7.12 离线 exporter 已写入系统 Design；终审 P0/P1 无，P2 已闭合。
- 明确只是 Design approved：未添加生产事件，未实现 `cmd/subagent-fixture-exporter`，未启动/停止第二 Backend，未修改 Cursor/MITM/CA/系统代理/proto。

真实证据仍阻塞（Stage 2 保持 `in_progress`；`source=real` 六场景未完成，绝不能标 completed）：

- [ ] 后续须先实现已批准的 metadata 事件与 exporter（必须再次获得明确实施授权），再在隔离环境采集六场景。真实运行只能来自另一 OS 用户、VM、独立机器或未来另批批准 harness；本批 exporter 只读用户提供副本，不承诺本机第二实例/独立 Backend。
- [ ] 采集新的真实 Cursor 子代理协议 fixture，覆盖父子会话、工具调用、RunSSE、取消、重连和终态交接。
- [ ] 用真实 fixture 验证 `terminal_prepared → parent_committed → acknowledged` 的持久交接和关联字段。
- [ ] 补真实 Success/Error envelope、取消消息类型、`parent_committed` 未 ack 后重连、未终态 resume/`run_id`、父会话缺失后 resume。
- [ ] 明确验证边界：当前实现只保证已生成终态的持久、幂等交接；未完成 child 进入 `awaiting_client_resume`，不承诺从中断执行点自动续跑。



#### MITM/TLS 决策证据

已完成（2026-08-22）。基线报告见 [`docs/mitm-tls-baseline-report.md`](mitm-tls-baseline-report.md)。输入为 9 个 closed `v0.0.49.1` session，结论保持当前路由/CA/白名单；证据闭合前仍不修改 MITM 白名单、CONNECT/直通策略、CA/证书、系统代理、透明代理或协议行为。未闭合项摘要见下文已完成归档。

### 3. 独立日志分析器产品能力



#### 调查案例库

- [ ] 实现持久调查案例、状态机、版本关联和修复后复验。
- [ ] 案例默认只保存脱敏证据快照，不复制 full payload、凭据或项目路径。



#### 外部 AI 调查包

- [ ] 实现脱敏证据包导出和结构化分析结果导入。
- [ ] 保持日志内容为不可信输入；分析器第一版不直接调用 AI、不修改仓库、不执行外部命令。



#### 客户端启动器

- [ ] 在客户端日志采集区增加独立分析器检测、启动按钮和未安装引导。
- [ ] 保持客户端只负责采集与受限启动，不在客户端进程内读取历史日志、运行分析或生成报告。



### 4. 分析器发布隔离与性能验收

- [ ] 建立分析器独立发布、客户端归档隔离、跨版本、跨模块和跨平台验证证据。
- [ ] 补充真实大日志目录性能门禁：当前约 `1.7 GB` 数据集在 14 分钟内未完成；已验证可取消，但尚未通过全量性能验收。
- [ ] 明确性能验收指标、测试机环境、完成耗时、峰值内存和取消清理结果，避免只记录“能运行”。



### 5. 后续路线图（尚未进入当前实施包）

- [ ] 建立统一 Capability Registry，用于路由能力分类、工具名单和前端执行目标说明。
- [ ] 补齐 Bidi、RunSSE、工具循环、取消与重连的协议基线测试。
- [ ] 继续治理 actor 状态机、持久化格式版本与迁移、Keychain、日志安全和架构拆分。
- [ ] 在独立设计批准后推进本地检索和高价值 Cursor 能力补齐；不得与已完成的 `v0.0.49.1` 发布收尾混做。



## 二、已经完成的内容



### 1. 按版本号归档



#### `v0.0.49.2` — 2026-08-22（已发布）

- [x] 修复 `assistant_text` 把 `ReasoningContent` 拼入公开文本的问题。
- [x] 修复多个 `tool_call` 各自重复附带同一 reasoning 的问题；工具调用仍以结构化 `tool_use` 输出。
- [x] 导入 `model_message` 时不再向公开 JSONL 投影 reasoning；内部 history/context 与 provider replay 数据未删除。
- [x] reasoning canary、多个工具调用、导入消息、ConversationFileStore 与 agent-transcripts 回归测试通过。
- [x] 根模块、forwarder、race、vet、客户端构建、前端构建及两个独立 Go module 的完整发布前门禁通过。
- [x] macOS arm64、macOS amd64、Windows amd64 归档和三平台 `update.json` 已构建；架构、版本、签名结构、分析器隔离、URL、size 与 SHA-256 已复算验证。
- [x] 发布提交 `487856170b29380671477e843d7fec15250323ae`、标签 `v0.0.49.2` 与 GitHub Release 已完成；远端重新下载资产逐字节等于本地产物，`latest/download/update.json` 指向 `0.0.49.2`。

Release：<https://github.com/yaogjim/cursor-byok/releases/tag/v0.0.49.2>

#### `v0.0.49.1` — 2026-08-19 至 2026-08-22（发布已收尾）

版本代码已经提交并推送；2026-08-22 发布收尾完成。最终交付范围为 macOS arm64 与 macOS amd64（`bin/release/0.0.49.1/` 下对应 tar.gz 与 `update.json`），不含 Windows/Linux。

- [x] Provider 错误与流终态：补齐 typed HTTP error、脱敏错误摘要、attempt/response 审计、截断 EOF 识别和唯一业务终态。
- [x] Provider 安全重试：只在首个 model event、原始流字节和副作用均未发生时有限重试；覆盖 transport、429、500、502、503、504、`Retry-After`、取消和等待预算。
- [x] Provider 与 MITM trace：修复 attempt 事件只进入默认关闭审计链的问题，补齐 request/response/retry/final、CONNECT 决策和 TLS 失败的正式 trace 落盘及关联字段。
- [x] 日志隐私：不记录请求/响应正文、header、token、cookie、API key、child prompt/result 或 Provider 原始敏感响应。
- [x] 子代理关联与终态：贯通 root、parent、tool、subagent、child、agent、model-call 和 attempt；实现 typed terminal、首个持久终态胜出和冲突保护。
- [x] Durable handoff：实现版本化 `SubagentRunStore`、原子 run/result、checksum、损坏隔离、启动恢复扫描和 parent tool-result 幂等提交。
- [x] 缺失父会话保护：父会话不存在或已删除时保留 durable result 并进入 `awaiting_parent_resume`，不创建孤立 conversation。
- [x] Provider fallback：实现默认关闭的显式有序 allowlist；retry/fallback 共享 attempt 与等待预算；任意输出、model event 或副作用后禁止切换。
- [x] Fallback 兼容门禁与前端：覆盖 Provider family、工具、图片、上下文和原始请求体兼容性；完成配置投影、导入导出、候选编辑和多语言入口。
- [x] 集成验证：相关及全仓 Go test、race、vet、前端配置投影与生产构建、故障注入、敏感信息审查和禁止路径反向审查均已通过。
- [x] 发布元数据：将版本更新为 `0.0.49.1`，补齐四段版本比较测试，并把内外发布说明收敛为简版。
- [x] 关键提交：`9e6936f`、`eed4ca6`、`0850958`、`c6a462d`、`716b436`；当前 `noad` 已与 `origin/noad` 对齐。
- [x] 发布收尾：2026-08-22 完成 macOS arm64 与 macOS amd64 资产交付；本地标签 `v0.0.49.1` 已存在。Windows/Linux 不在本轮范围。
- [x] MITM/TLS 基线：2026-08-22 基于 9 个 closed `v0.0.49.1` session 生成 [`docs/mitm-tls-baseline-report.md`](mitm-tls-baseline-report.md)；分析器合计 `events=128456 traces=14338 findings=11468`；`cd tools/log-analyzer && go test ./...` 通过。TLS 失败 906 次全部为 `cursor_to_proxy` + `client_unknown_ca`（api3 592、metrics 282、api2 32）；无 upstream TLS 失败。结论保持当前路由/CA/白名单；未改 `internal/mitm`、证书或 `proto`。open session 未计入。

已知限制：Stage 2 保持 `in_progress`。本地合同与 synthetic 回归已完成；partial real observation 已落盘（`source=real`、`closes_stage_2=false`），只能证明匿名成功交接聚合；系统 Design §14.7.11/12 已终审但实现尚未开始。真实 Cursor 子代理协议六场景 fixture 仍待补证，synthetic 与 partial observation 都不能关闭 Stage 2；不承诺 child 从中断执行点自动续跑。MITM 未闭合证据：api3/metrics 100% `client_unknown_ca` 的机制未知；Dashboard/MCP `client_error` 与 TLS 无 ID 级因果；provider attempt 层 `trace_id`/`http_request_id` 完整率 49.2%；`bidi.raw decode_error=true` 在 basic 模式下的语义未闭合。

#### `v0.0.49` — 2026-08-19 至 2026-08-20

- [x] 将 `upstream/main@564f2bd` 经 `main@305b108` 合入 `noad`，形成 `f969ca0`。
- [x] 保留并整合 `noad` 上已有的 Provider 首包前安全重试与 MITM 只读诊断开发线。
- [x] 清理对外发布说明中的非产品联系信息。
- [x] 上游 `v0.0.49` 标签已存在；本地后续 P0/P1 改进归入 `v0.0.49.1`，不回写为 `v0.0.49` 已发布能力。



#### `v0.0.48` — 2026-08-12 至 2026-08-17

- [x] 完成上游同步、合并、版本记录与 `v0.0.48` 标签。
- [x] 支持会话统计重置和已关闭日志的安全清理，并补齐相关前端、后端、i18n 和测试。
- [x] 对齐上游同步发版流程，并把 `v0.0.47` 编排结果写回任务记录。



#### `v0.0.47` — 2026-07-27 至 2026-08-10

- [x] 完成 `upstream/main → main → noad` 同步、冲突处理、窄范围验收、推送和 `v0.0.47` 标签。
- [x] 发布 macOS arm64、macOS amd64、Windows amd64 三个平台资产，不包含 Linux；GitHub Release 已完成。
- [x] 清理辅助 worktree，同时保留已验证分支、标签和发布资产。
- [x] 接入全局 Agent 规范并确立 `task/todo.md` 为任务唯一真值源。
- [x] 建立分析器临时 SQLite workspace、批量流式导入、有界 reducer 和流式 JSON/HTML/ZIP 报告。
- [x] 完成 SQLite 兼容性、大规模内存、故障注入、race/vet、离线跨平台构建和客户端发布隔离验证。
- [x] 完成日志语义 v2、项目生命周期、组合检索 DSL、保存查询、增强诊断、独立 Wails/Vue GUI 和默认日志目录异步自动加载。
- [x] 独立分析器 GUI 通过 macOS arm64 原生启动/退出 smoke、ad-hoc 签名、DMG/tar.gz 结构与 SHA-256 校验。



### 2. 按时间索引

- **2026-12-09**：真实 DeepSeek 长会话与自动压缩只读观测。用户授权访问本机 Cursor DB 与 BYOK 日志；仅使用元数据，未读取/输出正文。两个真实 `generalPurpose` 子会话（`daca4cc7-...`、`fb7f6d9c-...`，`deepseek-flash-kq`、`/v1/responses`）各发生 2 次自动压缩（`trigger=auto`、`current_turn_compaction`，约 243k–247k/270k 触发）；4 次真实 DeepSeek 摘要调用全部 `completed`（7.1–8.7s，0 error），压缩后 `prompt_tokens_total` 降至约 23–27k 并继续。两会话合计 602 次真实调用、0 error；daca 303/303 工具结果配对，fb 326/325（采样时 1 个在途 Shell）。风险：790 条 `bidi_stage_timing` 全部 >5s（p50 6.2s、p99 12.6s、最大 14.2s）、`session_store_io` 3.67MB/4.3s、06:30 两会话各 1 次 `checkpoint_blob_timeout`。整体仍 `verified-partial`；语义目标保真、真实最终任务、恢复/fork、Bidi/checkpoint 影响与线上 60s/502 未验收。证据：`docs/features/subagent-runtime-stability/evidence/long-session.md` §9。
- **2026-12-09**：界面语言切换启用（`ui-language-switch-20261209`，`accepted`，用户原生确认）。设置页语言选择器启用，四语（zh-CN/en-US/ja-JP/ru-RU）即时切换并本机 localStorage 持久化；修复属性/aria-label 的动态 locale 依赖与对象身份问题后，可见正文、组件属性、aria-label 均随切换即时更新，刷新保持。`test:config-projection`、`test:i18n-reactivity`、`npm run build` 通过；已构建并安装（备份 `/Applications/cursor-byok.app.bak-20261209-212252-lang`，旧 PID 79154 → 新 PID 1365，监听 18080/18090，安装后二进制 SHA256 `dc76d691...`）。用户在运行实例设置页实际切换语言并确认正常，原生交互缺口关闭；自动化原生点击/aria-label/localStorage 证据未补。config/Cursor settings 哈希未变；未读写真实会话、未提交。已知内容缺口（不阻塞开关功能）：en/ja/ru 部分既有条目译文为空回退中文。证据索引：`docs/features/ui-redesign/evidence/language-switch.md`（§7 修复轮、§8 构建安装记录）。

- **2026-12-09**：Subagent 运行稳定性两条工作流完成“诊断→机制复现→定向修复→本地回归”，整体仍 `verified-partial`。问题一确认实际 400 来源为 xhigh 渠道；A3 单候选切 Chat 被 fallback 协议端点一致性校验阻止，配置已备份、尝试、热加载拒绝后立即回滚，运行实例未重启。转 B-lite：仅对 DeepSeek 官方 Responses 目标回放非空明文 `reasoning_text`，空串探针被 400 拒绝、非空合成文本通过；已补适配器与真实 fallback 路由集成测试，已知无法覆盖“历史只有 OpenAI encrypted reasoning”的同类 400。补充：近真实 router harness 已证实 mock 429 → 官方 DeepSeek Responses 的工具历史续轮，证据唯一位置 `evidence/issue1.md` 末节，不证明 Cursor 真实入口 429 链或生产实例。问题二 B1 诊断真实落盘、B2 三条机制复现、B3 取消前移 + ctx 感知等待 + 占位流跳过 + 实例化测试钩子已实现；`go test ./internal/backend/forwarder`、`go test -race ./internal/backend/forwarder`、`go test ./internal/backend/agent/model`、`go test ./internal/mitm`、`go vet` 由执行端与主控分别复跑通过。线上 60s/502 根因仍未闭合，所有证据均为本地 mock/隔离测试，未安装、未重启 BYOK、未读写真实会话、未提交。证据：`docs/features/subagent-runtime-stability/evidence/issue1.md`、`issue2.md`；计划与状态见 `docs/features/subagent-runtime-stability/plan.md`、`task/todo.md`。

- **2026-10-21**：加固自动更新的网络鲁棒性。用户反馈另一台 macOS 点更新偶发 `更新失败 / unexpected EOF`、多点几次才成功；本机 `netproxy` 日志确认走系统代理（`http://127.0.0.1:7890`），该错误只在响应体未读满即被断开时出现，而原实现单次请求、无重试、无续传，任何一次瞬时截断都会整体失败。改为：manifest 最多 3 次指数退避重试（仅网络错误/5xx/429，语义错误不重试）；更新包最多 4 次尝试，传输中断保留残片并用 `Range` 续传、服务器忽略 Range 时回退整包重下，大小或 SHA-256 不一致则从零重下（哈希改为下载后从文件重算）；错误文案改为中文并区分截断/代理/校验/超时；错误事件新增 `phase`，前端错误弹窗按阶段提供「重试下载/重试安装/重新检查」。`go test ./internal/updater` 全部通过（新增 5 个用例），临时 `httptest` 探针真实复现截断并在第二次请求续传成功，`go build ./...` 与 `npm run build` 通过。未在报错实机跑真实更新，留待实机复核。详见 `task/todo.md` 的「自动更新偶发 unexpected EOF 的重试与续传加固」。

- **2026-08-31**：完成 Provider 历史净化。目标感知来源身份，跨身份剥离 opaque reasoning/Responses item 元数据但保留文本和工具链；400 脱敏摘要进入诊断；32MiB 最终编码请求体预检且 `request_build` 不重试/fallback。复审修复 provider done origin 清零落盘丢失、tool flush 顺序和 safety suppression。定向 `go test`/`go vet` 与 `git diff --check` 通过。详见 `task/todo.md` 的 `provider-history-sanitize-20260831`。

- **2026-08-30**：完成 Rule P0 与 managed Codex affinity 基础检查点。Rule 私有权限、symlink/非普通文件拒绝、原子有界持久化、docs index 来源隔离与 reconciliation 已通过定向/race/vet 和 Windows 交叉构建；Windows 实机 ACL 仍待发布门禁。Codex 已接入稳定账号隔离、独立私密密钥、四字段 HMAC 域分离、精确 ChatGPT Responses 注入及 `control | prompt_key | full` profile，继续删除 `previous_response_id`。fake upstream、缓存观测和 A/B 尚未完成，不宣称性能收益；Rule journal 与手动同步尚未开始。

- **2026-08-30**：完成上游 `v0.1.5@b807608` 与最新 `upstream/main@9120b90` 深度审阅。隔离 worktree 合并本地 `main@305b108` 发生真实跨架构冲突后已安全中止；`main`、`gateway` 未变，无提交、无 push。确定优先加固 Rule 持久化，再独立补 managed Codex 缓存亲和；Rule 离线同步必须显式 opt-in；不整体移植 Deno/Rust runtime。详细结论见差异 PRD §16。

- **2026-08-30**：完成 `v1.52.5` Apple Silicon macOS 本地构建。版本元数据与发布说明已对齐，产物归档为 `bin/release/1.52.5/cursor-byok-1.52.5-macos-arm64.dmg`（24,031,370 bytes）。构建首次因误用 Go 1.26.3 且清空编译缓存，在 8GB 内存/swap 压力下大型生成文件 `aiserver_v1.connect.go` 编译停滞；改用项目 Go 1.25.0 并加 `GOGC=20` 控制编译器内存后成功。已核验 `1.52.5` 版本（Info.plist 与二进制注入）、arm64 架构、adhoc 签名、`hdiutil verify` 与 SHA-256 `b131348e7afd154dd05eae6f00968d971401d92f10b26efeb109ba49b2ee3153`。未做 Developer ID 签名、notarization、Intel 构建或 GitHub 发布。

- **2026-08-29**：实现 Codex 多账户管理与安全轮换。模型配置仍只选择 Codex 凭据来源；旧单账户私有文件兼容迁移为账户池，接入页支持激活、逐账户用量和删除。401 定向刷新失败后切换备用账户，明确 quota 仅在零输出安全窗口内幂等轮换并单次重试。自动化验证范围见 `task/todo.md`；未使用真实 token、未做 Wails 视觉点击或发布包重构建。

- **2026-08-29**：完成 `v1.52.2` Apple Silicon macOS 本地构建，产物为 `bin/release/1.52.2/cursor-byok-1.52.2-macos-arm64.dmg`；版本元数据与发布说明已对齐，DMG 校验、版本、架构、签名和 SHA-256 已核验。未做 Developer ID 签名、notarization、Intel 构建或 GitHub 发布。

- **2026-08-29**：修复订阅模型测试沿用用户填写接口地址的问题。Codex 订阅统一使用 ChatGPT Codex Responses 官方上游，Grok 订阅统一使用 xAI 官方上游；前后端保存、重载和测试采用同一归一化规则，订阅模式下接口地址与协议端点只读。后端端点、Codex 请求协议、客户端测试链路、前端投影和生产构建通过；未使用用户真实 token 请求外部上游，未重新打包 macOS 安装包。

- **2026-08-29**：完成 `v1.52.1` Apple Silicon macOS 本地构建。版本元数据与发布说明已对齐，带版本号的产物位于 `bin/release/1.52.1/cursor-byok-1.52.1-macos-arm64.dmg`；已核验 `1.52.1` 版本、arm64 架构、adhoc 签名、DMG 完整性和 SHA-256。未做 Developer ID 签名、notarization、Intel 构建或 GitHub 发布。

- **2026-08-29**：完成 `v1.52.0` Apple Silicon macOS 本地构建。版本元数据与发布说明已对齐，`bin/macos-arm64.dmg` 的版本、arm64 架构、adhoc 签名、DMG 完整性及 SHA-256 已验证；未做 Developer ID 签名、notarization、Intel 构建或 GitHub 发布。

- **2026-08-28**：修复模型页保存时身份字段变化导致 fallback 渠道 ID 悬空，以及切换 OpenAI/Anthropic 清空模型标识。`SaveModelAdapters`/`SaveUserConfig` 使用请求旧 ID 与磁盘 adapter 精确 remap；新 adapter 不携带旧 ID，删除加新增不会误配。类型切换保留当前 `modelID`。定向 Go/前端测试与生产构建通过；未做 Wails 视觉点击。详见 `task/todo.md` 的 `model-save-identity-remap-20260828`。
- **2026-08-26**：冻结 v5 四页控制面阶段 0 合同（`/access?client=...`、per-scope dirty、真实计数、完整配置导入导出文案、`system` 主题、持久小时桶、Cursor 启动/重启安全语义、Codex/Claude 非生产 fixture）。决策基线 §7.5/§10.14、系统 Design §4.2/§10.2/§14.16 与 `task/todo.md` 的 `ui-v5-shell-20260826` 已同步。本轮只改文档，实现未开始，不得标完成。ACP 工作包保持 blocked。
- **2026-08-26**：按已批准双集成导航计划落地五页同层控制面、Gateway section 保存/运行隔离和数据概览 `GetHomeMetricsReport`（`7d`/`30d`/`all`，UTC daily）。决策基线 §7.4/§10.13、系统 Design §4.1/§10.1/§14.15 与 `task/todo.md` 的 `dual-nav-overview-20260826` 已同步。本轮只改文档；Wails 视觉点击未做，交付保持 `verified-partial`。
- **2026-08-24**：198 远程 CLI 方案 A 隧道落地；浏览器终端由 ttyd 换成 WeTTY。随后修复 HTTPS 反代下 WeTTY helmet 只放行 `ws://`、浏览器 `wss://` 被 CSP 拦导致终端约 10 秒断开的问题；再将 `X-Frame-Options` 从 `DENY` 改为 `SAMEORIGIN`（并加 `frame-ancestors 'self'`），避免 WeTTY 同源 xterm 配置 iframe 被拦。`https://172.16.23.198/` 仍为 HTTPS + HTTP Basic，7681 仅 loopback。
- **2026-08-22（`v0.0.49.2`）**：完成 Agent transcript reasoning/thinking 公开投影修复、全套验证、三平台资产构建与 GitHub Release。发布提交和标签均指向 `487856170b29380671477e843d7fec15250323ae`；远端资产与本地 SHA-256 一致；`v0.0.49.1` 保持不可变；未完成 exporter 与 subagent recorder 未纳入补丁版。

- **2026-08-22**：`v0.0.49.1` 发布收尾完成；最终交付范围为 macOS arm64 与 macOS amd64，不含 Windows/Linux。Stage 3 MITM/TLS 基线完成：报告 `docs/mitm-tls-baseline-report.md`，9 个 closed `v0.0.49.1` session，分析器合计 `events=128456 traces=14338 findings=11468`，结论保持当前路由/CA/白名单。Stage 2 仍 `in_progress`：本地合同与 synthetic 回归已完成（`closes_stage_2=false`）；partial real observation 已落盘（14 个 acknowledged/succeeded run，`protocol_envelope_presence_available=false`，`closes_stage_2=false`）；系统 Design §14.7.11/12 已终审但实现尚未开始。本轮主控已实际运行 test/race/vet/gofmt/隐私扫描/`git diff --check`/保护路径检查并通过，**不是** `source=real` 六场景通过。`source=real` 六场景仍阻塞；当前阶段仍为 Stage 2 真实 Cursor 子代理协议补证。
- **2026-08-21**：完成 `task/todo.md` 实施计划与 `docs/process.md` 进展归档的职责拆分和同步合同；完成 `v0.0.49.1` 子代理 durable handoff、Provider fallback、前端配置、集成验证、版本配置和简版发布说明；源码提交并推送。发布构建第一次因磁盘不足失败，清理缓存后开始第二次构建并生成 macOS arm64 资产。
- **2026-08-20**：完成 Provider/MITM 正式 trace 落盘、日志级别与关联字段修复；完成 `v0.0.49` 上游合并和发布说明清理。
- **2026-08-19**：完成 Provider 首包前安全重试、流截断正确性和 MITM metadata-only 诊断；提交 `9e6936f`。
- **2026-08-17**：完成 `v0.0.48` 同步记录、会话统计重置和已关闭日志安全清理。
- **2026-08-10**：完成 `v0.0.47` 三平台发布和 GitHub Release。
- **2026-08-02**：完成日志观测语义、分析项目、查询、诊断和独立 GUI 的主要能力；提交 `17659ec`。
- **2026-07-27**：完成分析器临时 SQLite 工作区与流式管线基础；提交 `a1b1cf2`。

历史完成项只在本文档归档，不再与详细执行步骤混排。实施步骤以 `task/todo.md` 为准，产品决策与设计细节以相应 PRD、系统 Design、`.cursor/plans/` 和 Git 提交为准。