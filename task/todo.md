# 活动任务

> 本文件是项目活动任务的唯一真值源。`.cursor/plans/*.plan.md` 的 frontmatter todo 仅作阶段索引，不代表任务已满足 Definition of Ready。
> 主控与子任务的拆分、分配、续办和验收遵循 [贡献指南：主控与子任务交付协作](../CONTRIBUTING.md#主控与子任务交付协作)：责任连续性为底线，委派、分层验证、执行节奏和交接按场景触发，效率复盘按需开展。委派时显式传递适用要求，不假定子任务自动继承规则；在现有任务和证据记录中维护负责人及当前有效状态，不另建流程系统。

## 当前焦点

### v2.6.0 发布（2026-12-21）

TASK_ID: release-v2.6.0-20261221
STATUS: released-v2.6.0
OWNER: 当前会话主控
DELIVERY_STATUS: published-not-runtime-verified

- 范围：默认开启启动更新检查并支持更新说明 Markdown 渲染；渠道切换与取消按代次隔离并记录实际渠道与回退；历史导入附件引用校验、取消与检查点失败保护；配套结构化诊断事件、测试和方案文档。
- 发布边界（2026-12-21）：`/ship minor --push --release` 将版本由 2.5.0 升至 2.6.0，同步 `build/` 版本资产并重写 `release-notes.md`；发布提交 `8201d51`，推送 `main`、创建并推送注释 tag `v2.6.0`，由远端 CI 构建三平台安装包并发布 GitHub Release。本机未传 `--build`，未编译安装包、未安装。最终提交与远端状态见 [v2.6.0 发布](../docs/process.md#v260-发布2026-12-21)。
- 验证边界：本次发布未复跑测试，不新声称行为验收；各功能验证见对应提交与文档。已安装桌面端与外部模型服务尚未实机验收，继续按 `release-notes.md` 的升级须知与缺口跟踪。
- 远端结果：tag 触发的 CI 运行 [50774513067](https://github.com/yaogjim/cursor-byok/actions/runs/50774513067) 结论 `success`，GitHub Release [v2.6.0](https://github.com/yaogjim/cursor-byok/releases/tag/v2.6.0) 已发布 9 个资产（三平台安装包/归档与 `update.json`）。main 分支的非发布构建随后被手动取消，仅保留发布构建结果。

### v2.5.0 二次审查与改进（R11–R18）

TASK_ID: repo-review-fixes-r11-r18
STATUS: committed-v2.5.0
OWNER: 当前会话主控
DELIVERY_STATUS: verified-partial

- 基线：`f9d3190`；首轮修复提交 `e29bccc`，R17 复审整改与按改动选测文档/测试随 v2.5.0 提交。已验证范围仍为本机，不安装；以下按时间记录中的「未提交/未推送/未发布」均为当时状态，现以本发布边界为准。
- 发布边界（2026-12-17）：`/ship minor --push --release` 将版本由 2.4.0 升至 2.5.0，同步 `build/` 版本资产并重写 `release-notes.md`，提交后推送 `main`、打注释 tag `v2.5.0` 并推送以触发远端 CI 构建三平台安装包与 GitHub Release；本机未传 `--build`，未编译安装包。`GAP-04` 的 `runsse_send_failure_test.go` 与 `cursor-tab-server/main_privacy_test.go` 等原有并行文件随本次一并提交，不改变其原有验收归属；最终提交与远端状态见 [v2.5.0 发布](../docs/process.md#v250-发布2026-12-17)。
- R11–R16 已实现并通过修前失败/修后回归或入口覆盖验证。R17 已在主路径修复基础上完成本轮收口：保留订阅，broker 级单调代号（`ActiveStream.Generation` 删除后不复用，`StreamBroker.nextGeneration` 单调分配），`handleCancelIntent` 改为代次租约并覆盖中断输出、取消条目、pending checkpoint 清理、pending provider completion、provider 终态、`TurnPhaseCanceled` 与 model_call final，被跨代丢弃的 `run` 命令返回 `errStreamCommandSuperseded` 并由 BidiAppend settle 走 `Fail` 回滚（重传仍只执行一次），仅带 `message_id` 的旧 exec 回执不再匹配新代同编号 pending。R17 定向 4 个用例修前退出码 1（`/tmp/r17_red2.log`）、修后 0（`/tmp/r17_green2.log`）；随后全包回归 `TestRegressionConcurrentRunsWithPrecreatedStreamsDoNotKillEachOther` 已定位为测试夹具缺 `generation` 与 `turnSeq=1` 预创建占位流，仅补夹具后 forwarder 全包、定向与 `go vet ./internal/backend/forwarder` 退出 0（`/tmp/cursor-byok-r3-fXLdoC/logs-fix/`），根模块 `go test -count=1 -p 1 ./...` 退出 0（38 包全 ok，`/tmp/cursor-byok-review2.8MKT0g/full-root.log`）、`go vet -p 1 ./...` 退出 0（`full-vet.log` 为空）；R17 竞态复验退出 0，原生二进制已重建并确认注入版本 2.4.0 与链接器 ad-hoc 签名。R18 已离线确认托管工具空流可以跨渠道重发，策略未变。
- R17 竞态复验与原生二进制回填：`GOFLAGS=-mod=readonly go test -race -count=1 -p 1 -timeout=15m ./internal/backend/forwarder ./internal/requestlog` 退出码 0（`ok cursor/internal/backend/forwarder 435.717s`、`ok cursor/internal/requestlog 62.276s`，日志 `/tmp/cursor-byok-review2.8MKT0g/race-final.log`，无 ENOSPC）。构建方式取自 `build/darwin/Taskfile.yml`（版本由 `go run ./scripts/release version -config ./build/config.yml` 输出 2.4.0），实际命令 `GOFLAGS=-mod=readonly go build -tags production -trimpath -buildvcs=false -ldflags="-w -s -X cursor/internal/buildinfo.Version=2.4.0" -o bin/review2-macos-arm64/cursor-byok .`，环境 `CGO_ENABLED=1`、`MACOSX_DEPLOYMENT_TARGET=10.15`、`go version go1.26.1 darwin/arm64`，退出码 0、约 6 秒，日志 `/tmp/cursor-byok-review2.8MKT0g/r17-native-build.log`。新产物为 Mach-O 64-bit arm64，65684370 字节（约 62.6 MiB），SHA-256 `32ef28702f2bbae359566651fd7f698c92311f794c93f91f031578ecabaf8f74`（此前候选为 `c189ad8345f756933c36ee9757878eeb366369afb154f7bccd20246b91d71253`，65651250 字节）。主程序不解析命令行参数、直接启动 GUI，未用 `--version` 启动；版本确认改为检查注入值与二进制内 `strings -a` 可见的 `v2.4.0`。`codesign --verify --strict` 退出码 0 无输出；`codesign -dv` 显示 `Signature=adhoc`、`flags=0x20002(adhoc,linker-signed)`，即链接器 ad-hoc 签名，不是开发者证书签名，也不是未签名。构建前可用 1.6 GiB、构建后 1.4 GiB，全程无 ENOSPC。
- 待跟进（R17 残余风险；首项已由后续 `r17-generation-commit` 处理，见下方“R17 后续范围”）：`handleProviderEvent` 及 exec/metadata 等长 handler 只在入口校验代次，进入后发生换代仍可能写入新代（已修复并有交错测试，历史描述保留）；取消落盘为两次独立 append（中断输出、取消控制条目），换代恰在其间会留下“旧轮已写中断输出、缺取消元数据”，旧条目仍在换代前落盘、不污染新轮顺序；撤销代号仅在同一 `request_id` 内保证不复用，对象内 `Generation++` 数值可能与其他流重合，当前比较均绑定同一流对象，未来跨流按代号关联需修改；仅带 `message_id` 且新轮合法复用同编号的旧回执会被保守忽略；墓碑每条 exec 记录可能占两个 key，128 上限实际保留旧工具数少于 128，超出后最迟到的回执返回 not found 而非静默成功（有界性代价）；`TestR17SupersededRunCommandFailsSequenceAndRetryExecutesOnce` 的 hook 位于 actor 两次校验之后，实际命中 `handleRunIntent` 入口校验分支，actor 出队即丢弃走 `supersededCommandResult` 的分支未直接覆盖（两路径最终同为 Fail）；`TestR17CancelSideEffectsDoNotLeakIntoNewGeneration` 设 `store=nil`，未覆盖真实 `AppendEntries` 持久化分支。
- 带本轮修复的 macOS arm64 生产二进制位于 `bin/review2-macos-arm64/cursor-byok`，架构及本地签名校验通过；未覆盖旧 DMG。根模块全量测试恢复磁盘空间后复跑 38 包通过，`go vet`、三个独立模块、前端生产构建及 17 个测试入口通过。7 个目标包竞态验证通过（请求日志修复测试夹具时区竞态后复跑）；受末次修改影响的普通测试与静态检查已复跑。Windows 完整迁移用例已加并在 macOS 验证，尚未做 Windows 真机验证。
- 交付复核：最终产物 SHA-256 为 `c189ad8345f756933c36ee9757878eeb366369afb154f7bccd20246b91d71253`，与重建日志一致。已检查暂存区和未暂存改动的空白格式；本轮未提交，其他任务已暂存的文件保留原状。（该 SHA 为 R17 第二轮收口前产物；R17 重建后的新产物见上条。）
- R17 后续范围（2026-12-15 登记，计划 `.cursor/plans/cursor-byok_v2.4.0_二次审查与改进计划：r17_剩余问题与跨平台验收_*.plan.md`，基线 HEAD `e29bccc`，开始时工作区干净）：
  - **R17 复审整改执行登记（2026-12-16，wp00 准入）**：设计真源 [r17-review-remediation-design.md](../docs/r17-review-remediation-design.md)，实施方案 [r17-review-remediation-plan.md](../docs/r17-review-remediation-plan.md)；用户确认执行计划并指派 WP-00，按执行计划约定视为批准设计 §11.1 的 D-01/D-05/D-06 三项选择（设计 §11.3 独立实现模拟 5 项阻塞全部 closed，无未关闭阻塞）；证据目录 `/tmp/r17-review-fix.hrz56Z`（基线 HEAD `e29bccc07db5ef98666f11bc387e493cb0434449`、暂存区为空、31 个已跟踪修改 + 17 个未跟踪；`baseline/files/` 逐文件备份 51 个文件 51/51 校验 OK，含未跟踪文件及两份整改文档、原计划与 `docs/lessons.md`/`subagent_recovery.go`；隔离 `env.sh`、`baseline/approval.txt` 齐全）。内部顺序：WP-00 基线准入 → WP-01 FIX-07 测试同步 → WP-02 FIX-01 来源隔离 → WP-03 FIX-02 取消捕获 → WP-04 FIX-03 后台 shell 身份 → WP-05 FIX-04 退役 Task 恢复 → WP-06 FIX-05 SwitchMode → WP-07 FIX-06 压缩失败闭环 → WP-08 回归/独立复核/候选/收口；共享文件默认串行。登记时状态（历史）：`r17-generation-commit`（WP-02/03/06）、`r17-receipt-identity`（WP-04/05）、`r17-followup-local`（WP-01/07/08）均为 in_progress；`r17-followup-repro`、`r17-cancel-batch`、`r17-retired-records` 保持 completed；平台三项保持 pending。**以下既有的 `r17-generation-commit`、`r17-receipt-identity`、`r17-followup-local` 通过/收口记录均为整改前证据**，不代表本轮复审整改完成。DOC-01 误报纠正引用设计 §2：`clearPendingProviderCompletionAtGeneration` 已在同锁 guard 下，旧“排除两份文档”指纹说明与实际清单不符，均在收口阶段修正，历史复盘依据保留。
  - `r17-followup-repro`（已完成；仅表示“可控交错测试已建立”）：新增测试同步点（`interleave_test_hooks.go`，生产恒为 nil）与 `bidi_append_interleave_test.go`。出队拒绝、序号门对照、落盘后恢复、真实存储取消正反例共 8 个用例通过；**4 个“已通过入口检查后换代”用例按预期修前失败**，复现了 provider 事件、exec 回执、metadata、定时器四个窗口。这 4 个用例是下一阶段修复的验收门禁，修复完成前 forwarder 全包会因它们失败，不得当作回归。
  - `r17-generation-commit`（**completed，仅本轮七项整改的本机验收范围**；原已完成代码与本地验证记录为**整改前证据**；WP-02/03/06 整改已通过，见下文最新裁定与 [整改计划](../docs/r17-review-remediation-plan.md)）：新增 `stream_source.go` 固定命令来源代次，provider、exec、metadata、定时器、检查点、压缩落盘及成功/失败终态写入在同一 `stream.mu` 临界区内复核代次；4 个门禁用例由失败转通过；`go test -count=1 -p 1 ./internal/backend/...` 退出 0，`TestR17|TestBidiAppend` `-race -count=5` 退出 0。未覆盖：新增自然收尾竞态用例无修前红灯确认、shell 恢复/隐藏编辑回执/压缩存储分支无专门交错用例；详见 process 同名小节。
  - `r17-cancel-batch`（已完成代码与本地验证，未提交）：取消时中断输出与 `control/canceled` 同一快照合成一个批次，仅一次历史提交；新增 `cancel_batch_test.go` 8 个用例，3 个修前失败（写入 2 次、半写 3 条、真实链路写入 2 次），其余为覆盖补证；同时修复取消路径 `recordCheckpointBlobEvent` 无锁读流标识的数据竞态。forwarder 全包 `-race` 退出 0。未证明跨文件断电原子性，详见 process 同名小节。
  - `r17-receipt-identity`（**completed，仅本轮七项整改的本机验收范围**；原已完成代码与本地验证记录为**整改前证据**；WP-04/05 整改已通过，见下文最新裁定与 [整改计划](../docs/r17-review-remediation-plan.md)）：exec 与交互桥编号改用不回绕的 `runtimecore.MessageIDAllocator`（内部 uint64，输出非零 uint32，耗尽显式失败）；登记前在同一临界区检查 exec_id/编号与现存记录、墓碑、区间摘要、近期完成项的冲突，冲突在任何派发前失败且不覆盖旧记录；exec 结果、控制消息、交互响应统一走 `classifyExecReceipt`/`classifyInteractionReceipt`（当前唯一/已退役/已完成/歧义/冲突/未知）；墓碑改为每个退役工具一条记录（双索引、128 条）并在淘汰后留下 64 条以内的精确区间摘要。未覆盖：跨进程重启后的编号歧义、无协议扩展下无限期识别旧回执；详见 process 同名小节。
  - 本机收口核验（`r17-followup-local` 的整改前记录，2026-12-15；**整改前证据**；该任务现为 **completed，仅本轮七项整改的本机验收范围**，最新裁定见下）：当前 HEAD `e29bccc07db5ef98666f11bc387e493cb0434449` 与 `origin/main` 同值；工作区 44 项变更（31 个已跟踪文件修改 + 13 个新增未跟踪），暂存区为空。`/tmp/r17-current.BoQO7k` 的 1007 个源文件哈希全部 `OK`、源码指纹 `f13b5c26…` 与当前一致、前后 `git status` 一致。在隔离 `HOME`/`USERPROFILE`、保留原 Go 缓存下：`go test -count=1 -p 1 ./...` 退出 0（38 包 ok、0 FAIL、10 包无测试文件，227.00s；有 macOS 11.0/14.0 链接器警告）、`go vet -p 1 ./...` 退出 0（日志为空）；`-race` 包 forwarder/exec/interaction/core 全部退出 0（447.21s/2.37s/2.73s/1.69s，日志无 `DATA RACE`）。候选 `bin/review2-macos-arm64/cursor-byok` 重建退出 0，65750770 字节，SHA-256 `1f782266eb091658a548c50677e7590153d7752dcaf01e0b20a01dd5a825bc40`（复核当前文件同值），Mach-O 64-bit arm64 thin PIE，`codesign --verify --strict` 通过，`Signature=adhoc`、`flags=0x20002(adhoc,linker-signed)`，版本注入 2.4.0；未启动或安装。
  - Windows CI 准备（源码/文档事实）：`.github/workflows/build.yml` 在 Windows 作业生成 proto 后、打包前新增 appdata 迁移定向测试步骤，并要求 `TestEnsureAssistantHomePortableMigration` 与 `TestEnsureAssistantHomePortableCompleteMigration` 两条 `--- PASS` 均命中；本机隔离运行该命令退出 0、两条均命中（`/tmp/r17-windows-prep-appdata.log`），但尚未在 Windows 运行器或远端执行，不替代 Windows 真机。
  - P2 修复与独立复核（2026-12-16）：独立评审最后一处 P2 已由另一执行者修复，仅改 `internal/backend/forwarder/compaction.go` 与新增 `compaction_generation_test.go`；独立复核者复查确认关闭两处无锁读及迟到摘要追加，并核对 precompact `publishCheckpoint` 当前生产调用在 actor 内使用隐式旧代拒绝。修前两测试失败（旧 `beginPendingCompaction` 继续解码新代检查点、旧 summary 返回 nil，修复/复核方报告）。修后已确认：新增两条 `TestR17PreCompactHookSnapshotAndStaleBeginRejected`、`TestR17CompactionSummaryAppendRejectedAfterGenerationSwitch` 的 `-race -count=10` 通过（`/tmp/r17_compaction_new_race10_final.log`，2.249s；`/tmp/r17_compaction_new_race10.log` 两条各 10 次 PASS）、定向 `-race -count=2` 通过（`/tmp/r17_compaction_race_green.log`，12.283s）、定向普通通过（`/tmp/r17_compaction_targeted_skip.log`，8.494s）；forwarder `go vet` 退出 0（交付报告，未找到单独日志）。基线 `/tmp/r17-current.BoQO7k` 保留为压缩修复前历史证据，不代表当前最新结果。
  - 本机收口完成（2026-12-16，`r17-followup-local` 的整改前记录；**整改前证据**；该任务现为 **completed，仅本轮七项整改的本机验收范围**，最新裁定见下）：独立复核发现 3 项 P2（子任务 `CreateRun` 早于最终代次复核/无锁身份字段；shell observer 与缺失回执缺代次校验；解锁读取流身份字段数据竞态）与 4 项 P3（`removePending` 清理缺代次检查、`markExecCompleted` 返回值忽略、`recordTurnFinalizedSnapshot` 无代次校验、隐藏 Write/PatchEdit `OpenExec` 错误原样中断），均已在工作区修复并留回归测试；`review_followup_test.go` 5 个用例修前失败、修后通过（0.914s）。证据目录 `/tmp/r17-review2-final.d0SaZZOm`：隔离 `HOME/USERPROFILE`、原 Go 缓存、HEAD `e29bccc`；源码清单指纹 `48bb6938...`、`source-cmp EXIT=0`（旧说明称“排除两份文档”，复核确认当时清单实际包含 `docs/process.md` 与 `task/todo.md`；测试时 before/after 相同，故 PASS 仍有效；DOC-01 纠正）；`git diff --check`/`--cached --check` 退出 0；`TestR17|TestBidiAppend -race -count=5` 退出 0（83.773s、无 `DATA RACE`）；forwarder 全包 `-race -count=1 -p 1` 退出 0（441.924s、无 `DATA RACE`）；根模块 `go test -count=1 -p 1 ./...` 退出 0（38 包 ok、0 FAIL、10 无测试文件）；`go vet -p 1 ./...` 退出 0；agent 包 `-race` 退出 0（7 个有测试包 ok、`step` 无测试文件）；三独立模块、前端 `npm run build` 与 `yarn test`（17 入口）退出 0。候选 `bin/review2-macos-arm64/cursor-byok` 重建为 65767282 字节、SHA-256 `275023f1b122a48e77ac934b290d33b438eeb91d5b996e2c99f9088c2eb030bc`（替换 `/tmp/r17-close.xQJ6xn` 的 `0962e5ce...`，更早 `1f782266...` 为压缩修复前历史），Mach-O arm64 thin PIE、版本注入 2.4.0、`codesign --verify --strict` 退出 0、ad-hoc linker-signed；未启动/安装/提交/推送。残余风险与未覆盖项见 process 同名小节（含更广锁外读、`failActiveStream` 提前清理 [DOC-01 纠正：`clearPendingProviderCompletionAtGeneration` 已在同锁内校验代次，旧“提前清理污染新轮”属此前分析遗漏，不是本次又修复一次]、`failStream` 忽略非 superseded appendErr、压缩摘要追加失败未回滚、compacted 分支无复核、`handleMetadataIntent` 内存动作与 `handleRunIntent` 落盘窗口等）。
  - 平台验收（仍未验收，单列）：真实 Windows 真机迁移、真实桌面端链路、获授权远端非发布工作流与产物均未验证；macOS 本机单测、竞态、构建不能替代。独立复核发现的 P2/P3 已修复并复核关闭，整体交付核对仍由主控负责，未将平台验收或整体交付标为完成。
  - 待办（未开始，均受环境/授权阻塞）：`r17-windows-validation` 真实 Windows 真机迁移（需求真实 Windows 账户 + 临时 NTFS 目录）；`r17-desktop-validation` 获授权隔离桌面 + 预配置测试客户端 + 本地模型替身；`r17-remote-validation` 远端非发布工作流与产物（需授权且同一候选/提交已在远端；Windows 定向测试步骤已写入工作流）；其余残余风险见 process 同名小节。
  - 旧 provider 自然收尾与 `OpenStream` 换代的数据竞态（`handleProviderDoneEvent`/`flushAssistantText` 无锁读）已改为持锁快照，新增 8 轮并发用例 `-race` 通过。
  - **WP-08 / DOC-01 最新裁定（2026-12-16；主控已验收最终矩阵与候选）**：此前把 `r17-generation-commit`、`r17-receipt-identity`、`r17-followup-local` 记为 completed 过早，随后降为 in_progress 进入本轮七项整改；现按 [整改计划 §11.5](../docs/r17-review-remediation-plan.md) 与 [设计 §2](../docs/r17-review-remediation-design.md)，仅在本轮七项整改的本机验收范围内将三项恢复为 completed。原三项旧 PASS/收口记录全部保留为**整改前证据**，不冒充新方案通过。`r17-followup-repro`、`r17-cancel-batch`、`r17-retired-records` 保持 completed；`r17-windows-validation`、`r17-desktop-validation`、`r17-remote-validation` 保持 pending；整体仍为 `verified-partial`。第 3 项复核裁定不改代码并保持严格身份行为，真实客户端时序仍属桌面验收未知（未验证）；GAP-04 文件 `runsse_send_failure_test.go` 保留原样、不是 R17 成果；`cursor-tab-server/main_privacy_test.go` 为外部并行新增未跟踪测试，保留原样、不被旧子模块测试证据覆盖且不计 R17。DOC-01 纠正：`clearPendingProviderCompletionAtGeneration` 已在 `actor.go` 的 `stream.mu` 内校验代次（此前“提前清理污染新轮”属分析遗漏，不是本次又修复一次）；旧“排除两份文档”指纹说明与实际清单不符（当时清单包含两份文档，before/after 相同，测试 PASS 仍有效）。最终 17+24 门禁、四项独立复核裁定及修正、候选路径/大小/SHA-256/arm64/ad-hoc 未运行等集中证据见 [docs/process.md](../docs/process.md) 的 WP-08 最终本机验收与 DOC-01 记录。
- 详细证据与剩余验收见 [二次审查实施与验证](../docs/process.md#v240-二次审查实施与验证r11r18)。

### 全项目审查缺陷修复（R01–R10）

TASK_ID: repo-review-fixes-r01-r10
STATUS: committed-v2.4.0
OWNER: 当前会话主控
DELIVERY_STATUS: verified-partial

- 基线：`194a446`；macOS arm64、Go 1.26.1、Node 25.6.1、Yarn 1.22.22。修复原先保留在工作区，现随 v2.4.0 提交（`/ship minor --build macos`）；测试使用临时用户目录、本地模拟上游或内存桌面接口。
- R01–R10 已实现。迁移只清理内容核实后的源文件；首包幂等以服务实例内当前代次为限；Responses 截断保留正文与用量；续写限制不再落入历史；保存和趋势竞态、日志尾部扫描、多语言和窗口契约均有回归用例。逐项修前、修后与兼容证据见 [本轮验证记录](../docs/process.md#全项目审查缺陷修复验证r01r10)。
- 验收边界：本地浏览器使用内存接口复核了保存中编辑、快速切换趋势范围与四语切换；未在已安装应用、其他桌面平台或远端构建中运行。尚未做日语和俄语母语复核。最终工作区已按 `-race -p 1` 逐包串行复跑 appdata、bridge、gateway、requestlog、forwarder，全部通过。发布前在目标平台复跑候选链路；下一步由主控继续验收，不将当前本地结果标作可发布。
- 发布边界：`/ship minor --build macos` 已把版本升至 2.4.0 并以提交 `378a3d5` 落库（52 个文件），本机 `task build:darwin:arm64` 产出 `bin/macos-arm64.dmg`（25 MB，回读 2.4.0，`codesign --verify --deep --strict` 通过）；未传 `--push`/`--release`，未推送、未打 tag、未安装。
- 最终验收矩阵（2026-12-14，独立环境复跑）：基线 `194a446` 不变；`go test -count=1 -p 1 ./...` 38 包 `ok`、无 `FAIL`；`go vet ./...` 退出 0；五个目标包 `-race -p 1` 串行复跑全部退出 0（forwarder 438.041s，最慢），`DATA RACE` 与 `errno=28` 均为 0；三个独立模块 `cursor-tab-server`/`tools/cursor-cli-model-pool`/`tools/log-analyzer` 全部退出 0；前端 `yarn test` 与 9 个脚本单独运行全部退出 0，`npm run build` 退出 0；`git diff --check` 无输出，工作区当时仍是 32 改动 + 12 新增未提交（现已随 v2.4.0 提交）。全程未改文件、未提交、未装依赖、未触发远端构建。仍未验收：已安装桌面应用真实链路、Windows/Linux 目标平台、远端发布工作流、日俄母语质量复核。

### Subagent 运行稳定性：DeepSeek fallback 协议 + BidiAppend 阻塞（2026-12-09；已安装运行，真实入口一次成功，部分覆盖）

TASK_ID: subagent-runtime-stability-20261209
STATUS: in_progress
OWNER: 主控 pane Herdr Core `t10`（设计/派工/验收）+ WS-A `t18` / WS-B `t19` 可见执行终端（验证/实现/取证）
DELIVERY_STATUS: verified-partial

- 计划真源：`docs/features/subagent-runtime-stability/plan.md`。完整链路=Cursor 发起 Subagent → BYOK 子会话 → 模型工具循环 → 结果回传父会话 → Cursor 确认。
- 问题一（B-lite 已实现并本地回归）：实际 400 来源为 xhigh `7f0ef29ceb6128b9`；A1/A2 与本地 429→Chat fallback 路由测试通过。主控按 A3 修改运行配置时被 `providerFallback` 协议端点一致性校验拒绝（`config/types.go:749`），已备份、尝试并立即回滚，配置恢复 `/v1/responses` 与旧 ID，BYOK 未重启。B-lite 仅对 `api.deepseek.com` Responses 目标回放非空明文 `reasoning_text`：空串探针 400、非空合成文本 200；已补适配器单测、原文/去重 key 回归及真实 `FallbackAwareRouter → Router → OpenAIAdapter` 集成测试。已知残余：历史只有 OpenAI encrypted reasoning 或无非空明文时仍可能 400。
- 近真实 router 验证（2026-12-09）：mock primary 429 → `providerFallback` → 官方 DeepSeek Responses，turn1 工具调用、turn2 工具历史（reasoning_text + function_call/output）续轮成功；已证实路由/序列化接线。证据唯一位置 `docs/features/subagent-runtime-stability/evidence/issue1.md` 末节。该结果不代表 Cursor 客户端真实 429 链、真实 BYOK 运行实例或生产流量通过。
- 真实 Cursor CLI 429→fallback 补证（2026-12-09，用户授权新增 2 次真实调用；主控独立复核：mock/代理/CLI 结果取自证据记录，运行实例 PID 1365 仍监听 18080/18090、二进制 `dc76d691...` 未变、18190/18200/18201 无监听、worker 26130 已退出、临时 project 目录已删）：真实 HOME `cursor-agent` → 隔离 Host 18190（probe `7f709f71c7258fef`，xhigh Responses）→ mock primary 恰好 2 次 429 → 官方 DeepSeek 2/2 转发 200。第 2 次出口请求 `reasoning_items=1`、`reasoning_text_nonempty=1`、`function_calls=1`、`function_outputs=1`；call1 thinking 188 个增量/793 bytes（仅计数，未记录正文）+ Read 工具，call2 完成最终回答；CLI `subtype=success`、`is_error=false`、4258ms、输出含合成值 `WS-A-REAL-429-OK-5C7E`；错误关键词均为 0，未发生 400；真实调用恰 2 次。该次补齐真实客户端 reasoning_text 回放 + 最终成功（合成 2 调用场景），不代表生产流量/长会话。`~/.cursor/cli-config.json` 被 CLI 自行更新（`03e7eac4...`→`a03d6a56...`），变更路径已记录、`authInfo` 未变、未恢复；chat 目录按要求未删除。证据见 `evidence/issue1.md` 真实 Cursor 章节。
- 长会话运行稳定性（2026-12-09，真实 Cursor CLI + 隔离 Host + 本地 mock 上游，36 轮，零外部模型调用）：真实 HOME `cursor-agent` → 隔离 Host 18190（probe `646b82965bcc02b1`，xhigh Responses）→ 本地 mock 18200；T01 新建会话，T02–T36 全部 `--resume 05ff3d5e-...` 跨进程续接。36/36 轮 `exit=0`/`subtype=success`/`is_error=false`，每轮期望 token 恰 1 次、无重复/缺失；总耗时 63,306 ms，最大 2,655 ms（T24），无 30 s 超时。12 个工具轮 `started`/`completed` 全部配对；T12 `Task`/`generalPurpose` 完成父调用→子代理独立请求→结果回父→父续轮；T24/T36 请求仍携带 T01 token，历史 `input_items` 5→239、请求体 38,874→116,582 bytes，无压缩/摘要请求。mock 49 次请求（上限 100），`provider_response` 49/49 `completed`；模型路径无 4xx/5xx、无 `backend_unavailable`/`timed_out`/`pending exec not found`；12 条 `pending_exec_observation` 均为代码内明确容忍的 `ignored_stale_control`（stream_close 幂等噪声）。副作用：`~/.cursor/cli-config.json` 被 CLI 自行更新（`a03d6a56...`→`d03791da...`，8 个路径，`authInfo` 未变，未恢复）；真实配置/应用/settings/`agent-cli-state`/PID 1365 未变；探针测试文件、Host、mock、worker 与临时 project 目录已清理，chat 目录保留。证据唯一位置：`docs/features/subagent-runtime-stability/evidence/long-session.md`。该证据不代表真实 DeepSeek、生产流量、自动压缩或迟到/重复结果处理已验收。
- 真实 DeepSeek 长会话与自动压缩（2026-12-09，用户授权只读 Cursor DB/BYOK 日志；仅元数据，不读正文）：两个真实 `generalPurpose` 子会话 `daca4cc7-...` / `fb7f6d9c-...`（Cursor `isSubagent=1`，模型 `7f0ef29ceb6128b9`，`deepseek-flash-kq`，`/v1/responses`）。各 2 次自动压缩（`trigger=auto`、`current_turn_compaction`、窗口 270,000、reserve 27,000、触发约 243k–247k）：4 次摘要均由真实 DeepSeek 完成（输入 9,541–14,220 / 输出 1,370–1,818 tokens，7,073–8,730 ms，0 error）；压缩后 `prompt_tokens_total` 降至 23,036/26,546 与 23,581/23,672，随后继续；合计 602 次真实调用、0 error（4 次摘要 completed，598 次 tool_calls），p95 约 12.7/13.1 s，最大 46.2 s（无错误）；daca 303/303 工具结果配对，fb 326/325（采样时 1 个在途 Shell），无重复 ID。降级：截至 07:19Z 采样 790 条 `bidi_stage_timing` 全部 >5 s（p50 6.2 s、p99 12.6 s、最大 14.2 s，>30/60 s 为 0），`actor_command_timing` 最大 10.1 s，`session_store_io` 3.67 MB/4.3 s，06:30 两会话各 1 次 `checkpoint_blob_timeout`（missing 1、ack unmatched）；无 502/60 s、`backend_unavailable`、`timed_out`、`pending exec not found`。仍为 `verified-partial`：压缩后的语义目标保真、真实最终任务、恢复/fork、并发、Bidi 延迟/checkpoint 影响、生产流量与线上 60s/502 根因未验收。证据见 `evidence/long-session.md` §9。
- 问题二（B1/B2 已验收，B3 已实现并本地回归）：B1 诊断字段真实落盘、实际写入字节数、MITM 传输错误分类通过；B2 三条机制证据验收（慢存储持锁、跨 actor 同步取消窗口、取消后仍持 sequence ticket），昨日 60s/502 线上根因未闭合。B3 实现：run 取消前移到派发前、占位/空闲 stream 跳过互取消、BidiAppend actor 等待监听请求 ctx（已入队命令仍 FIFO 执行）、cancel 先入队再按 ctx 有界等待、测试钩子改 Service 实例原子指针；复现转回归并覆盖 -race。已知残余：旧 stream 已有排队 run 但 phase 仍 Idle 时可能跳过取消而并存，需真实流量观测。
- 长会话/结果一致性覆盖审计（2026-12-09，本地压力，未改产品代码）：六维矩阵确认“大量条目/pending exec、重复与迟到混合、长会话诊断”为明确缺口。新增唯一测试 `internal/backend/forwarder/long_session_result_consistency_test.go`：240 条合成历史、200 个在线 run、24 个迟到 run，共 288 次派发（40 在线重复 + 24 迟到重复）。结果 224 个唯一结果各恰好 1 条 `tool_result`，无重复/无静默丢失；所有 run 终态且 `result.json` 存在；`bidi_stage_timing`/`actor_command_timing`/`session_store_io`/`pending_exec_observation` 字段可用且未越白名单。非 `-race` 22.70s（最大 19.12s），`-race` 163.83s（最大 2m25.27s，无 DATA RACE），定向合集 28.553s，`go vet` 通过。只代表本地 file store 压力，不代表真实 Cursor 长会话或生产流量；`transport_error_kind` 属 MITM 跨层未覆盖；结果突发延迟随会话规模增长已记为风险。证据见 `evidence/issue2.md` 新节。
- 当前状态：两工作流均未提交；运行配置仍为回滚后的 `/v1/responses` 与旧 ID；BYOK 于 2026-12-09 20:37 更新并重启（旧 PID 83616 → 新 PID 79154），又于 21:23 因语言切换安装再次重启（PID 79154 → 1365）；该新构建基于当前工作树，包含 B3 与 reasoning 诊断字段；真实会话按用户本轮授权只读元数据，未改正文。整体 `verified-partial`：本地单测/集成/隔离证据通过，修复已安装运行，真实入口一次合成 Subagent 成功；真实 Cursor CLI 的 429→fallback→官方 DeepSeek 已在合成 2 调用场景补齐（reasoning_text 回放 + 最终成功，见上），长会话运行稳定性已用真实 CLI + 本地 mock 验证 36 轮（见上），结果一致性已有本地长会话压力证据（240 条目/200 在线/24 迟到/288 派发，每个结果恰好一次）；真实 DeepSeek 长会话与自动压缩已在运行实例观测（2 子会话/4 次真实摘要/602 次调用/0 模型错误，见上），但语义目标保真、Bidi 延迟/checkpoint timeout 影响、真实流量下的结果一致性、生产流量与线上 60s/502 根因仍未验收。
- 构建与安装（2026-12-09）：先按用户选择生成 `bin/local-build-20261209/cursor-byok`（2.1.0，arm64，65,369,874 bytes，SHA256 `d78c8a9c...`）；随后用户确认“现在更新并重启”。已完整备份现有 `.app` 到 `/Applications/cursor-byok.app.bak-20261209-203714`，停止旧 PID 83616，替换二进制并 ad-hoc 重签（`codesign --verify --deep --strict` 通过），新 PID 79154 监听 18080/18090。签名后二进制 SHA256 `be87fb7b4229048b4c9676a7c74568a17f06cac4cb1723e67e34d7ce3c2d23bc`（与构建产物不同仅因重签改写签名）。配置文件与会话历史未改动；未提交。证据集中记录于 `docs/features/subagent-runtime-stability/plan.md` §7。该 20:37 安装已于 21:23 被语言切换安装替换（见下）。
- 真实入口验证（2026-12-09 20:40）：Cursor Agent CLI → BYOK `127.0.0.1:18090`，模型 `deepseek-flash-kq [BYOK] XHigh`；隔离工作区仅含合成 `answer.txt`，父代理发起 Task/Subagent（`generalPurpose`，model `7f0ef29ceb6128b9`），子代理返回 `SUBAGENT_OK_42`，Task result `success`、`isBackground=false`；整体 result `success`、`is_error=false`，5.288s；输出中 `reasoning_text`、`invalid_request_error`、`400`、`429`、`backend_unavailable`、`timed_out` 计数均为 0。该次证明“DeepSeek Responses + thinking + Task 工具调用后继续生成”真实链路成功一次；未触发 429/fallback，不能证明 B-lite 的 429→官方 DeepSeek 分支；未覆盖长会话、结果重复/丢失与 60s/502。
- 历史 reasoning 长度安全诊断（2026-12-09）：用户选择先补诊断。已在 `provider_fallback_attempt` 事件加入 5 个安全字段（`history_messages`、`history_assistant_messages`、`history_plain_reasoning_messages`、`history_plain_reasoning_bytes`、`history_plain_reasoning_max_bytes`），仅计数/字节长度；定向与全包测试、`go vet` 通过。该诊断只对后续事件生效；19:07 生成的原安装构建不含该字段，2026-12-09 21:23 语言切换安装的构建已包含，可进行真实观测（仍需真实流量）。
- Bidi/checkpoint 定向诊断（本机 2026-12-09；日志 UTC 2026-12-10 06:09–07:30）：WS-A 固定窗口去重得到 715 个慢 append / 1,118 条阶段事件（仅阈值以上样本，非总体分布）；主要可见机制是慢 actor 命令与 append sequence 等待级联，provider_event 内部耗时尚未拆分，不能认定磁盘或压缩为根因。WS-B 发现共 3 次 checkpoint timeout；代码与合成测试证明超时跳过当轮对外快照、不删除测试中已保存的历史/内容 Blob，迟到 ACK unmatched，下一轮可补齐；真实日志仅证实后续重新 dispatch/ACK，未证实客户端快照接收或全量结果无丢失。新增诊断测试与 11 个既有 checkpoint 用例由执行 pane 跑过并通过；主控检查测试断言并要求修正时间差/因果措辞。详细证据唯一位置 `evidence/bidi-latency.md`、`evidence/checkpoint-timeout.md`。未改产品代码、未重启/改配置/新增模型调用；整体仍 verified-partial。
- 实施授权（2026-12-10）：用户授权按设计执行。阶段一结果——WS-A 在仓内未发现正常路径依赖透明补件/元数据重试 transcript，既有5项定向回归 PASS（4.421s）；AC-1 新测试按预期 RED（双写state、孤立历史被覆盖等），不代表已修。安装面旧schema未核查，按用户已确认的D2拒绝并保全，不迁移。主控验证冻结副本两个产品源码哈希与改前原树一致后，已派WS-A进入候选GREEN（限file_store/runtime_summary），WS-B继续隔离HTTP基线/时序夹具；性能smoke不能复现则停止扩展，不人为加sleep凑阈值。证据：`evidence/metadata-write-path.md`、`evidence/bidi-tail-acceptance.md`。仍未重启运行实例、未改配置、未提交。
- 候选验收（2026-12-10）：完整会话元数据快路径已接入 `syncConversationRecord`，仅改 file_store/runtime_summary。AC-1 RED→GREEN；安全错误修正后全组 PASS（0.877s），不输出底层读/解码错误、错ID或文件内容。压缩/缺父恢复/transcript/token定向回归通过；WS-B独立检查D2并在最终候选上跑checkpoint时序7/7 PASS（32.260s）、go vet退出0；主控git diff --check通过。file_store SHA `f90422ec...`、runtime_summary `ff3ff98a...`。AC-2仅旧代码A/A smoke，两档均未观察到目标慢链，未进入正式实验，无性能改善结论。当时AC-3真实Cursor双路径仍缺证据（后续结果见下一条）；RunSSE.Send失败仍未注入，写失败注入仅darwin。未构建/安装生产应用，不升级整体verified-partial。
- 真实恢复验收结果（2026-12-10）：WS-B/t19完成真实CLI + 隔离候选Host/mock双路径。A失败：客户端ACK本轮Blob，但resume无预取正文，干净Host报缺失导入Blob，负对照通过；B通过（ACK延迟故障注入）：实际timeout/skip后下一请求从本地历史恢复，工具副作用/持久结果各1。主控抽核源码hash、请求布尔观测与timeout/skip事件；详细证据唯一位置 `evidence/real-cursor-recovery.md`。mock16次、真实模型0次，真实配置hash不变，临时进程已停止；仅构建隔离Host验收程序，未构建安装生产应用，运行实例未重启。GUI/fork及RunSSE.Send失败注入仍有缺口，整体仍 `verified-partial`。
- 同机 GUI fork 正反对照（2026-12-10）：WS-B在Phase 0阻断，正反对照均未执行。独立GUI虽可启动，但本地mock未收到GUI请求；sandbox-exec未完全阻断外联，实际发生控制面1次及扩展市场4次HTTP 200。发送报Authentication error；不能证明真实模型调用为0。执行安全边界已越界，不继续GUI重试或擅改系统网络设置。临时GUI/mock已停，主控核对9334/18390无监听、现有PID3597/1365仍存活；执行方核对真实配置hash不变。证据 `evidence/same-host-gui-fork.md`；阻断类型env/auth，整体仍 `verified-partial`。
- 隔离阻断根因（2026-12-10）：网络逃逸主因是系统代理127.0.0.1:7890命中`localhost:*`放行，Electron把真实目标交给沙盒外的代理；规则顺序、进程继承、`--no-sandbox`已排除，XPC未证实。`CURSOR_API_ENDPOINT`只作用于agent-host，不作用于工作台；`Authentication error`是端点未改写的下游，合成token已等于`LocalRelayToken`。可行路径为`--test-backend-url http://localhost:PORT`+`disableHttp2`+具体端口fail-closed，但工作台Args传播、RunSSE兼容、fork语义仍未验证；VM/防火墙需用户授权。证据 `evidence/gui-isolation-network-root-cause.md`、`evidence/gui-endpoint-auth-root-cause.md`；未启动GUI，整体仍 `verified-partial`。
- 用户决策（2026-12-10）：同意“完整会话只写 state”的减负语义，但要求补“减负前后发给模型的完整消息列表逐条、逐序一致”的测试；已派 WS-A 只加测试实现（旧路径 oracle vs 新快路径，覆盖工具顺序/重复消息/清空字段，并含反空断言）。GUI fork 验收保留缺口，由用户自行在真实 Cursor 操作并后期反馈。线上 60s/502 暂停主动追查，改为等待复现后按日志处理，不再投入。模型输入等价测试已完成：旧路径oracle（HEAD复刻）与新快路径经真实`Compile`生成9条消息，逐条逐序DeepEqual一致、无字段归一化；B仅写state 1次、context/transcript原字节不变，A确有全量重写（证明oracle走旧行为）；含反空比较器。主控复跑新测试+既有快路径组PASS。测试文件SHA `cdb55a1b…1a3`，产品源码hash未变。证据 `evidence/metadata-write-path.md` §12。边界：合成夹具、仅Edit工具、不覆盖provider序列化；GUI验收缺口由用户自行补充。
- 下一步（2026-12-10 修订）：见 [Bidi 减负设计 D1–D5](../docs/features/subagent-runtime-stability/design.md) 与 AC-1/2/3。首轮候选仅优化完整已有会话的同步元数据写；不改 checkpoint 协议、5 秒 timer 或 sequence。用户已确认D2规则并实施，仓内兼容核查与AC-1已完成；候选已接线、定向验证，切片为 `verified-partial`。设计门禁历史中的真实HTTP基线/客户端恢复取证缺口仍未关闭：下一步应补可解释的慢路径；恢复方面已完成GUI/fork与缺失Blob只读核查（[GUI证据](../docs/features/subagent-runtime-stability/evidence/gui-fork-observation.md)、[读取契约](../docs/features/subagent-runtime-stability/evidence/blob-read-contract.md)）。A未通过，但干净Host自足恢复不属于§19.3m同机合同，不凭CLI失败改协议。同机GUI验收已在隔离闸门阻断：后续必须先具备经验证的外部网络阻断和本地控制面接线，再运行完整本机库/缺引用的正反对照；不得将curl的sandbox验证外推到Electron，不为通过闸门启用真实账号。当前版本GUI fork仍无新运行样本。RunSSE.Send失败注入仍待补。不重复已过的定向测试。压缩语义保真、真实最终任务、真实流量迟到/重复结果与此前线上 60s/502 继续独立跟踪。未获明确授权前不重启、不发布、不提交。

- 错误提示修正与安全重试分析（2026-12-10）：WS-A 已按 RED→GREEN 完成终态文案修正——`stream_decode (HTTP 200; response stream incomplete)`，`closeStreamWithProviderError`/`failStream` 两处取终态统计，5 例文案回归保证 524/401/无响应/有/无状态截断不变且不泄露正文；主控独立复跑定向组 PASS（0.551s），WS-A 报告包级 117.168s PASS。切片状态 `verified-partial`：代码与测试层通过，运行实例仍是旧二进制，生产与 GUI 文案未验证。WS-B 只读分析结论：推荐落点为适配器零事件恢复的一次性新请求，必须新增“无 provider 托管工具”门禁；HTTP 200 后计费不可证；`Design Readiness=not-ready`，需用户决定是否启用（选项 A/B/C）及恢复时限。未实现或启用重试，未构建/安装/发布、未重启、未提交、未调真实模型。证据 `evidence/stream-error-detail-fix.md`、`evidence/safe-stream-retry-analysis.md`。
- 用户选择 A 的实现与加固（2026-12-10）：WS-A 在 `runStreamWithZeroEventRecovery` 实现“有字节 + 零模型事件 + 2xx + 无托管工具 + 预算”的一次性新请求；WS-B 复核发现 F1–F4/O1 绕过面，WS-A 按工单加固：三条适配器链按**最终序列化请求体**判定托管工具、L1 零字节重发同步门禁（`hosted_tool_present`）、响应未知 output item 置 `hosted_item_observed`、pre 字段 first-writer-wins。WS-B 定向复核逐项 fixed；主控复跑 model/forwarder 相关组 PASS（0.449s/16.168s），并自行补测 debug recorder 白名单（`turn_diagnostics.go` 现含 8 个新键，`TestDebugRecorderKeepsRecoveryAndHostedDiagnosticFields` PASS）。可声称仅限：三条适配器链 L1/L2 同渠道重发基于最终请求体与已解析 item 的门禁通过（离线合成，`verified-partial`）；不能声称托管工具绝不会第二次执行、fallback 不切渠道、生产已验证或整链 accepted。残余：零字节 hosted 被 L1 抑制后 fallback 仍可切渠道（既有路径，暴露面可能扩大，范围外不改）；F4 仅覆盖已解析 item；Anthropic `custom` 伪装不阻断；Codex managed 与畸形 `image_generation_call` 无专项测试；首次请求副作用不可撤销。未构建/安装/发布、未重启、未提交、未调真实模型。证据 `evidence/zero-output-recovery-implementation.md`、`*-hardening.md`、`*-review.md`。

### 未完成缺口台账（2026-12-10，待后期处理）

> 构建/安装/发布由用户另行处理；GUI fork 验收由用户自行在真实 Cursor 完成后反馈。以下缺口不阻塞当前代码留在工作区，但在补齐前不得把对应能力写成 accepted。

| ID | 缺口 | 类型 | 影响 | 证据/锚点 | 后续动作与责任 |
|---|---|---|---|---|---|
| GAP-01 | 真实 GUI fork 同机正反对照未执行；隔离闸门阻断（外联未守住、mock 未接线） | env/auth | AC-3 的 GUI 部分未验收 | `evidence/same-host-gui-fork.md`、两份根因文件 | 用户自行真机测试并反馈；如重启自动化，需先授权系统级隔离（VM/pf/独立用户） |
| GAP-02 | 减负候选未构建/安装/发布；运行实例仍是不含该改动的 2.1.0 | delivery | 真实环境尚未承载快路径 | plan §7；file_store `f90422ec…`、runtime_summary `ff3ff98a…` | 用户另行构建/安装/发布；发布说明需写明行为变化（见 GAP-12） |
| GAP-03 | AC-2 尾延迟改善未证明；本机合成基线未复现慢链 | test/env | 不能宣称“卡顿已修” | `evidence/bidi-tail-acceptance.md` | 需真实负载或可复现基线后再做正式 A/B；不人为加 sleep |
| GAP-04 | `RunSSE.Send` 失败分支未注入验证 | test | 发送失败与 broker.Publish 失败未分开证明 | `evidence/real-cursor-recovery.md` §4 | 待补独立故障注入 |
| GAP-05 | 线上 60s/502 根因未闭合 | data/env | 极端卡死仍无解释 | `evidence/bidi-latency.md` | 暂停主动追查；等复现后按时间窗取日志再处理 |
| GAP-06 | 压缩后语义保真、真实最终任务未验收 | data/permission | 长会话压缩后的正确性未知 | `evidence/long-session.md` §9 | 需用户单独授权读取内容；不在本轮范围 |
| GAP-07 | 真实流量迟到/重复结果未验收 | data | 只做过本地压力与采样配对 | `evidence/issue2.md`、plan §6 G3 | 待真实流量样本 |
| GAP-08 | 读取契约 test gaps：本机 Blob 损坏→missing、预取与同 ID 本机内容并存、nil/空预取项 | test | 安全折叠与优先级只有代码锚点 | `evidence/blob-read-contract.md` §7 | 可低成本补组合测试 |
| GAP-09 | 桌面 GUI 缺引用图显式失败未验证 | test/env | 缺图是否明确报错、不启动模型，未在 GUI 证实 | `evidence/blob-read-contract.md` §7 | 可并入用户真机测试清单 |
| GAP-10 | 写失败注入仅 darwin（`chflags uchg`） | test/env | 跨平台写失败路径未覆盖 | `evidence/metadata-write-path.md` §11 | 需其它平台注入手段或声明平台边界 |
| GAP-11 | 版本/入口覆盖有限：GUI 3.29.15、CLI 2026.11.13-eacade1；云 composer 等入口未知 | data | 结论不能外推到其它版本/入口 | `evidence/gui-fork-observation.md` §6 | 后续按版本补样本 |
| GAP-12 | 旧 schema（<v0.3.8）会话在快路径被明确拒绝，不自动迁移 | product-decision | 极旧会话可能在此路径中断 | design D2；用户已接受该取舍 | 发布说明必须注明；不承诺自动修复 |
| GAP-13 | 收尾杂项：`~/.cursor/cli-config.json` 被 CLI 自行改写未恢复；若干合成 chat 目录未删 | permission/housekeeping | 不影响功能，属个人环境清理 | todo 早期记录 | 等用户决定是否恢复/删除 |
| GAP-14 | 候选验收边界：合成夹具、工具仅 Edit、不覆盖 provider 序列化/缓存 | test | 等价结论限消息列表与 state | `evidence/metadata-write-path.md` §12.7 | 后续可扩工具类型与真实样本 |
| GAP-15 | 跨机器/干净 Host 恢复不在产品合同 | 范围说明 | AC-3 路径 A 保持未通过，不算回归 | PRD §19.3m；`evidence/blob-read-contract.md` §6 | 仅在产品范围变更时另行设计 |
| GAP-16 | 客户端断开后仍产生末尾只读工具调用，无配对结果；随后 12 个 checkpoint Blob 未确认，跳过本轮快照 | test/data | 末尾测量未完成取证；已保存历史可在同一会话续办，无需恢复历史文件 | `evidence/interrupted-resume-stream-decode.md` | 按需只补该测量；后续验证短暂重连、不可送达工具派发与迟到结果的边界，避免重派可能已执行的操作 |
| GAP-17 | 续办末次调用 HTTP 200、14 字节后 EOF、无流结束标记；未自动恢复，详情误称无 HTTP 状态 | test/data | 这一轮停在最终答复前；最初断流方未知，不是 GAP-05 的 60s/502。文案误导已在代码层修正（`stream_decode (HTTP 200; response stream incomplete)`），待安装后真实样本确认 | `evidence/interrupted-resume-stream-decode.md`、`evidence/stream-error-detail-fix.md`、`evidence/safe-stream-retry-analysis.md` | 选项 A 已在代码层实现并加固：三条适配器链 L1/L2 同渠道重发按最终请求体与已解析 item 门禁（离线合成 `verified-partial`），预恢复诊断字段与白名单已接线；待安装后真实样本确认文案与 `hosted_*` 字段。残余见 GAP-18/19；不得按字节数/类别放开 raw-byte guard |
| GAP-18 | 零字节 + 托管工具被 L1 抑制后，错误仍以零输出可恢复截断进入 fallback 判定，可能切换渠道并再次发送同一托管工具请求 | test/data | 既有 fallback 路径，本次加固可能扩大暴露面；不阻断 L1/L2 同渠道门禁结论，但阻断“托管工具绝不第二次执行”的宽结论 | `evidence/zero-output-recovery-review.md` §7.6 | 需用户另行授权修改 fallback 判定（把 hosted 事实纳入 `BlocksReplayOrSwitch`）；在授权前保持范围外，不宣称全链安全 |
| GAP-19 | 恢复门禁残余：F4 仅覆盖已解析 output item；Anthropic `custom` 伪装不阻断；Codex managed 与畸形 `image_generation_call` 无专项测试；首次请求副作用不可撤销 | test/product-decision | 不影响常见路径，但真实 provider/GUI 未见样本 | `evidence/zero-output-recovery-review.md` §7.7 | 安装后在真实流量观察 `hosted_*` 字段；按需补 Codex/畸形 item 合成用例 |


### 界面语言切换启用（2026-12-09；accepted，用户原生确认）

TASK_ID: ui-language-switch-20261209
STATUS: completed
OWNER: 主控 pane `t10`（需求/验收）+ WS-B `t19`（前端实施/浏览器验证）
DELIVERY_STATUS: accepted

- 用户需求（2026-12-09）：当前设置页“界面语言”不可用，要求打开切换功能。支持 `zh-CN` / `en-US` / `ja-JP` / `ru-RU` 四种语言；切换后界面即时生效，刷新/重启后保留。
- 现状：`frontend/src/components/LocaleSelect.vue` 硬编码 `disabled` 与“计划中”徽标；`SettingsView.vue` 说明为“多语言界面将在后续版本提供”；`i18n/runtime.js` 已有 `setLocale`、localStorage 持久化、`document.lang` 与 `locale:changed`；`ui/Select.vue` 支持 `update:modelValue`。启用主要是接线与文案，不是重写 i18n。
- 范围：仅前端；不新增依赖、不改 Go/后端语义、不做大规模人工翻译。新文案的 en/ja/ru 译文按现有术语补齐，不能回落中文。本次构建/安装/重启已由用户 2026-12-09 明确授权（仅此一次，失败回滚）。
- 验收：四语言选择器可用；切换即时生效；刷新后保持；`document.lang` 与 `locale:changed` 正确；无 locale 相关控制台错误（浏览器预览存在无 Wails 后端的环境噪声）；`test:config-projection`、`test:i18n-reactivity` 与 `npm run build` 通过；证据写入 `docs/features/ui-redesign/evidence/language-switch.md`。
- 本地验证（2026-12-09）：四语选择器可用；切换后可见正文、组件属性与 aria-label 即时更新；刷新后保持；`document.lang`、localStorage、`locale:changed` 正确；`npm run test:config-projection`、`npm run test:i18n-reactivity`、`npm run build` 通过。证据唯一位置：`docs/features/ui-redesign/evidence/language-switch.md`（§7 为属性/aria-label 修复轮）。
- 构建与安装（2026-12-09 21:22–21:23）：前端门禁通过（`test:config-projection` / `test:i18n-reactivity` / `npm run build`，3.19s，dist 含新文案与 en 译文）。按 plan §7 参数构建 `bin/local-build-20261209-lang/cursor-byok`：arm64 thin，65,369,874 bytes，构建 SHA256 `28a14ccec6ba939c3665c59645c7cf8b0269d46d52372d51eb753754cde601f8`，go1.26.1，`-tags=production`/`-trimpath`，版本 2.1.0。完整备份当前 app 到 `/Applications/cursor-byok.app.bak-20261209-212252-lang`（备份二进制 SHA256 `be87fb7b4229048b4c9676a7c74568a17f06cac4cb1723e67e34d7ce3c2d23bc`）；停止旧 PID 79154，替换并 ad-hoc 重签（`codesign --verify --deep --strict` 通过），新 PID 1365 于 21:23:06 启动，监听 `127.0.0.1:18080`/`18090`；安装后二进制 SHA256 `dc76d691acbac7985535cba29d0ce55249fcd1bba9931650093b6af29c6ae1d4`。
- 用户原生验收（2026-12-09）：用户在运行实例设置页实际切换语言，确认语言切换正常；原生交互缺口关闭。自动化的原生 aria-label/localStorage 点击证据未补，但浏览器四语验证与用户原生确认共同满足本次开关功能验收。
- 当前状态：`accepted`——实现、接线、浏览器四语验证、构建安装、运行实例启动与用户原生确认均完成；`~/.cursor-local-assistant-v2/config.yaml` 与 Cursor `settings.json` 哈希与安装前一致；未读写真实会话；未 commit/push。已知内容缺口（不阻塞开关功能）：en/ja/ru 部分既有条目译文为空回退中文（如 en `非实际账单`），属既有翻译覆盖问题，未做大规模翻译。

### Fork 导入缺失 Blob 的本机闭环（2026-11-20；新父与旧父刷新后 fork 均真机通过）

TASK_ID: fork-local-blob-recovery-20261120
STATUS: in_progress
OWNER: 当前会话
DELIVERY_STATUS: verified-partial

- 用户已批准：先临时 full 取证；存量采用手动刷新父会话；开始实现写侧留存与读侧本机回退；重新构建安装并跑真实 fork 验收。需求锚点=PRD §17 CHECKPOINT/CONFLICT/BOUNDARY，设计与边界=系统设计 §19.3m。
- 交付链路：父检查点发布并本机留存 → fork 无预取导入 → 子首条消息含原历史请求模型。2026-11-20 已构建并安装 1.95.0：① 新父 `d8eef94b` 完成 1 轮后 fork，子 `ff8c2364` 导入 1 个 turn、7 条消息；② 存量未压缩父 `1a6539a9` 第 5 轮刷新后两次 fork，子 `9eb97b64` 导入 4 个 turn、`8c199c17` 导入 5 个 turn，父 5 条 user 与 5 条 assistant 文本全部逐字出现在 `8c199c17` 导入历史。全部请求完成，无 `missing imported`、无落盘失败。
- 内部步骤：取证、RED→GREEN、写侧/读侧接线、相关包回归、构建安装与两条主路径真机验收已完成；详细证据唯一记录于 `docs/process.md`「Fork 导入缺失 Blob 的本机闭环」。
- 剩余验收：对无法补齐的旧引用图构造 fork，确认明确报错且不以空历史请求模型。当前缺口=test gap（失败路径未真机验证），data gap（全部存量旧引用/压缩图不可保证恢复）。
- 范围不含：GetBlob、父 ID 推断、全历史扫描、内容清理、迁移或真实历史改写；回退代码但保留已存内容。未 commit/push。


### UI 重设计落地（B · Paper + 四配色，2026-11-19；in_progress）

TASK_ID: ui-redesign-20261118
STATUS: in_progress
OWNER: 主控 pane（管理/调度/复核）+ 执行 pane `ui-redesign-executor`（实施/自测/留证）
DELIVERY_STATUS: verified-partial

- 设计真源：`docs/features/ui-redesign/design-analysis.md`；视觉定稿 `docs/features/ui-redesign/finals/`（四页亮/暗 + 配色对照）；实施计划 `docs/features/ui-redesign/plan.md`。
- 用户决策（2026-11-18）：界面按定稿执行；设置页需支持外观（跟随系统/亮色/暗色）与配色（宣纸·朱砂/暖白·墨绿/冷白·松针/中性·靛蓝）独立选择；Claude 订阅排第三位且系统暂不支持。
- 计划范围：令牌与兼容映射（P1）→ 配色配置端到端（P2）→ 外壳（P3）→ 设置（P4）→ 总览（P5）→ 模型按来源归组（P6）→ 接入（P7）→ 收口（P8）。约 12–13 人日，按阶段独立可回退。
- 明确不做：订阅→模型自动同步（无后端能力，建议独立立项）、Claude 用量展示、新文案多语言人工翻译、模型编辑器字段逻辑。
- 用户决策（2026-11-19）：D1 模型页「自动同步/检查更新」**保留禁用入口并标「计划中」**（覆盖原建议「不保留」）；D2 最小窗口保持 980 + 断点；D3 模型页不显示 Claude 分组；总览侧栏改用真实数据（订阅本周用量 / 系统代理 / 活跃模型 / 最近请求），去掉启动时长与出站延迟。
- 主控裁定（2026-11-19）：页面边距按 plan P3-2 的 32px/24px；外观与配色点击即时应用、保存写盘；缓存金额以随后 P5 取证修正为准（此前净额裁定撤销）；设置页语言仍禁用、「设置实时生效」改为保存语义；测试断言只迁移不删除。详见 plan §10.1。
- 主控裁定（2026-11-19，P5 数据口径）：源码无逐模型价格字段 → 不显示「缓存节省」金额、不推导净额，只展示缓存读写 token 数，KPI 用现有价值估算；订阅用量取 ready 且优先 active 的账号，显示「provider · 已用 X% · 重置时间」，无可用显示「未连接」。原净额公式撤销，详见 plan P5。
- 当前工作（P12，2026-11-23）：用户确认推荐示意后由执行Pane实施，主控只读复核通过；三Tab、总览热力图、去重复标题、内容列保存栏落地。最终六组浏览器与隔离WKWebView证据、主控独立门禁结果统一见 `docs/features/ui-redesign/evidence/p12.md` §8。默认650完整热力图同屏，最小640允许约8px面板内部滚动；接入左栏完整说明自然换行、字号11px。delivery_status=verified-partial：真实数据/写盘、原生截图/输入、桌面全主题与非空热力图未覆盖。取证剪贴板未恢复已披露。未提交，不自动发布或打包。
- P12总览追加反馈（2026-11-23）：近30天摘要、月份按周列定位、图例对齐网格及服务卡下横线删除已落地；摘要撑高回归已压为11px行内展示。六组最终浏览器复测通过，980×650完整同屏（352/352）、640仅面板内部滚动；详细证据仅见 `docs/features/ui-redesign/evidence/p12.md` §9。仍verified-partial：真实数据、其他语言/跨年边界、最终摘要原生桌面未覆盖；DMG未包含本轮追加改动，未自动重打包或提交。
- 历史工作（P11，2026-11-22）：删除总览右栏、三分析 Tab 靠右、Hero 三列及模型/设置保存栏统一已实施；24 组浏览器尺寸/亮暗/Tab 与 50 条合成请求内部滚动通过，六条前端门禁通过。证据 `docs/features/ui-redesign/evidence/p11.md`。状态 verified-partial：本轮未重跑 Wails 桌面、未覆盖真实后端/订阅数据；订阅独立授权卡已由用户确认保留并压缩，不再待决。未提交。
- 历史工作（P10，2026-11-22）：小窗口 980×650、服务轻分组、总览/趋势/活跃度/请求四 Tab、代理详情移除、订阅账号区紧凑化**已实施并通过主控独立复核**（浏览器 + 真实隔离桌面 + 六条前端门禁 + Go 构建/三包测试全绿；返工 Tab 重复点击与 Hero 节奏摘要）。证据 `evidence/p10.md`，工单 `work-orders/p10-compact-tabs.md`。状态 verified-partial：桌面原生截图、真实订阅/后端数据未覆盖；订阅授权卡是否并入 01 账号区待用户确认。P9/P10 工作区未提交，不主动提交；此前 P0–P8 的一次性提交授权不可沿用。
- 当前进展：P0 基线 accepted；P1 令牌地基 accepted（8 组合 216 项对比度 PASS、`color-mix` 清零、图表读 `--c-*`；`--ink-3` 因 4.5:1 门禁微调，见 `evidence/p1.md`）；P2 主控复核通过、delivery_status=verified-partial（Go build/三包测试、六条前端命令、diff --check 全绿；8 组合预览通过，真实 Wails 保存/重启、原生底色及 OS 联动待 P8，详见 `evidence/p2.md`）；P3 主控代码与预览复核通过、verified-partial（六条前端命令全绿、三宽度导航证据与截图通过；真实 Wails/Windows 缺口见 `evidence/p3.md`）；P4 设置页主控代码与预览复核通过、verified-partial（四分区单列文档、设置项全保留；真实写盘与系统开关待 P8）；P5 总览页主控代码与预览复核通过、verified-partial（字段映射真实、配额时间格式统一；缓存节省金额撤销净额、真实 Wails 待 P8）；P6 模型页来源归组主控代码与预览复核通过、verified-partial（来源 rail 默认、两轴并存、检查更新禁用不发请求；真实订阅数据与写盘待 P8）；P7 接入页主控代码与预览复核通过、verified-partial（两组 rail、右栏 01/02/03、API 密钥只读项；真实授权与写盘待 P8）；P8 非桌面收口主控复核通过：全量命令复跑全绿、32 次组合读数无溢出、孤儿清零；文档状态已修正（design-analysis、plan 追踪矩阵/P8、execution、process）。**真实桌面验收（隔离副本）已完成安全范围**：四页三宽度、9 组合点击切换、保存/重启保持、未保存回退、日志保留天数写盘均通过，真实数据前后哈希一致（`evidence/p8-desktop.md`）；像素级视觉（原生底色/白边/桌面截图）、带后端控制台、真实订阅授权、OS 外观与 Windows 按钮受权限、端口占用与安全边界限制未覆盖。桌面暴露的回归「英文界面 128 条新增文案回落中文」已补齐 en/ja/ru 译文并复跑全绿。，整体保持 verified-partial。整体 UI 尚未验收完成。尚未 commit/push。
- 2026-12-03 已合入 main：合并 feat/ui-redesign（v2.0.0），冲突按版本元数据 2.0.0 + 文档并集解决；go build、Go 受影响包、前端五项与构建、git diff --check 通过；UI 仍 verified-partial；未推送/未打 tag。


### UI 交互改造（四批，2026-11-17；in_progress）

- 负责人：主控 pane（拆批/下发/独立验收）；执行 pane `ui-executor`（实施与自测）。
- 方案真源：`docs/features/ui-interaction-refresh/plan.md`（用户已确认执行）；协作协议与批次状态见同目录 `execution.md`。
- 用户决策：原「应用显示名 Cursor 助手 → Cursor Plus」撤销，本次不做任何改名。
- [completed] `ui-refresh-batch-0`：清理死代码 `ModelAdapterModal.vue`、残留 `views/Config.vue`、`global.css` 主题兼容层下沉到 token 类；零视觉差异。主控独立复核：build 通过、三项 grep 无残留、8 张截图逐字节一致、token 计算样式与原映射同源。证据 `evidence/batch-0.md`。缺口：Modal/Combobox 未在实页打开截图、悬停/聚焦态未截图（test gap）；未 commit/push。
- [completed] `ui-refresh-projection-gate`（用户决策单独修复）：投影测试自 `67c0344` 起 6 条既有失败（「开机自启动」计划项已被真实登录项取代）。断言改为校验「登录时启动」控件，`requiredLocaleSources` 同步替换；`node scripts/test-config-projection.mjs` 全绿。未改界面/产品代码。
- [blocked] `ui-refresh-batch-1`（delivery_status=verified-partial，2026-11-18 复核修正；原记 accepted 口径过宽）：职责重整。总览删除启停按钮、改为「接入页启动」跳转（用户确认保留与「配置 →」双入口）；模型页底部保存按钮按脏态呈现（appState 未改，确认脏点本就归零）；设置页四面板共用底部保存栏、文案统一「保存设置」；语言选择器禁用 + 「计划中」，按用户决策移除页脚选择器、失真提示改为「多语言界面将在后续版本提供」。build 与投影测试全绿，主控复核 diff 与实页截图通过。缺口：真实写盘/启停、模型弹窗与脏态、登录时启动行视觉（test/env gap）。证据 `evidence/batch-1.md`。未 commit/push。
- [blocked] `ui-refresh-batch-2`：执行 pane 已实现颜色 token/36 项对比度脚本、共享弹窗焦点能力、toast 语气与统一错误入口、全局焦点环及 Cursor/Gateway disabledReason；主控复核后已把 `useDialogFocus.js` 4 处 `.at(-1)` 改为下标以兼容 Safari 13 目标，build/投影/提示/对比度与完整键盘回归均复绿。delivery_status=verified-partial；无 Wails 后端，真实保存成功与桌面导入未验收；完整配置导入按钮缺失经主控判定 N/A，不恢复入口；主按钮 `#047857` 经用户确认保留（2026-11-18，无改动）；真实链路（成功保存、桌面导入）由用户手动验收，结果回报前保持 verified-partial。工单 `work-orders/batch-2.md`，详细证据、兼容修复与全部 message tone 分类见 `evidence/batch-2.md`。已交回主控复核，未 commit/push。
- [completed] `ui-refresh-batch-3`：本页五列三态排序、自适应时间、行详情与 Enter/Space 已实现；翻页保持排序并清空展开，四类筛选重置。主控独立复跑 test-request-list / test-config-projection，核对 diff、截图与 Home 调用方（`RequestListPanel` 是 range-change 唯一消费方，筛选 watch 无外圈重复触发），未发现本批实现缺陷。delivery_status=verified-partial。依据与口径：行键盘路径已用真实行 Enter/Space 取证；排序按钮为原生 button，沿用全局 `:focus-visible` 与已测 `aria-sort`，不计缺口（执行 pane 未单独取得该按钮浏览器键盘证据，不冒充）；真实分页依赖 Wails 后端，与本批纯本地排序无交互，按用户暂缓，不计缺口。剩余覆盖边界：SSR 不覆盖事件交互，筛选/翻页证据来自合成状态；错误全文为已接受 data gap；真实桌面链路暂缓。详细证据 `docs/features/ui-interaction-refresh/evidence/batch-3.md`；未 commit/push。2026-11-18 用户真机截图反馈后补充：筛选工具条与摘要排版收紧（控件统一 32px/12px、摘要数字强调、排序说明并入元信息行右侧），先补 test-request-list 结构断言 RED 再实现；request-list、密度、投影、反馈、对比度与 build 通过，1024/760 无溢出，浅/深截图已核对，证据见 batch-3.md 补充节；仅展示层改动，delivery_status=verified-partial；24 小时范围现象仍未定位，未改数据层。2026-11-18 追加「请求模型显示名称」：索引新增可选 `request_model_name`（写入 `stream.ModelName`）、桥接与前端透传，列表名称优先、悬停看编号、详情保留原始编号；旧记录回落编号。Go 单测 / `go build ./...` / request-list、密度、投影、反馈、build 与 diff --check 通过，预览浅深截图已核对；尚需新构建产生真实请求验证写入（env gap），仍 verified-partial。
- [blocked] `ui-refresh-batch-4`（实施与自测 PASS，主控复核后两处小缺陷已修复、待主控验收，delivery_status=verified-partial）：用户确认建议稿并撤销 D2。已恢复总览卡内启停与既有 dirty 门槛，公开模型三列，模型列表行内四操作，卡片 inline 状态，编辑器标题栏开关、字段分组及固定底栏。先补密度断言实际 RED，再实现转绿；build、投影、反馈、请求列表、对比度、密度测试及 diff --check 通过。浅/深主题浏览器截图已查看，覆盖总览运行/未运行、公开模型三态、列表/卡片及编辑器 Tab/Esc/焦点归还；状态来自合成注入，不代表 Wails 真实链路。复核修复：inline 失败态仅在 `rawResponseText` 存在时显示「查看详情」，stale 状态点改用 warning 色（先补断言 RED 后 GREEN）。响应式核对：1024/760 宽度下公开模型三列与四按钮操作区均无横向溢出，名称截断不压没且保留 title，未做响应式改动。实测服务卡约140px、模型行54–55px、卡片171px，近似密度尺寸交主控视觉复核。详细证据唯一记录 `docs/features/ui-interaction-refresh/evidence/batch-4.md`，截图 `frontend/.ui-refresh-evidence/batch4-after/`；无后端/字段/校验/保存作用域变更。真实启停/保存、桌面 WebView 及 inline 失败/stale 渲染仍为 test/env gap；预览进程已停止，未重启用户应用，未 commit/push；未修改 execution.md。
- 批次 4 用户真机反馈补充（2026-11-18，verified-partial）：按确认保留启动深绿/停止红字；编辑弹窗测速压为 30px 单行，摘要与需重测标记并存；Anthropic 禁用、移除计划中与占位说明；修正选择 guard 的 computed `.value` 读取。密度/投影/反馈测试、build 与 diff --check 通过；浅深截图已查看，合成 stale 及原始返回悬停已验证，支持项 Cursor 实际切换成功。详细证据见 `evidence/batch-4.md` §7（截图 batch5 目录）。24h 空而 7d 有数据尚无确认根因，本机索引目录缺失不能解释用户所见，保留 data/env gap，未改后端/真实数据。旧 DMG 不含本次补充，未重打包；待主控与桌面验收，不标 accepted。
- 缺口：已有浏览器预览交互证据；Wails 桌面成功保存/导入及人工视觉确认仍缺，不能用预览探针代替。本批未 commit/push。

### v2.3.0 发布（2026-12-10）

- 版本：`build/config.yml` 的 `info.version` 2.2.0 → 2.3.0；`build/darwin`、`build/windows`、`build/linux` 资产同步为 2.3.0（回读无 2.2.0 残留）；`release-notes.md` 按本版本内容重写。
- 随本次提交的内容：①流截断终态文案修正；②零输出安全重发（同渠道一次新请求，L1/L2 同门禁）；③托管工具按最终序列化请求体判定 + 响应未知 item 标记；④终态流诊断 8 个新键与 pre 字段 first-writer-wins；⑤主窗口默认高度 650 → 700；⑥README/README_EN 重写与 20 张截图刷新、6 篇新证据文档、GAP-16～GAP-19 台账；task/process 记录。
- 验证：本次未传 `--build`，未在本机构建 DMG 或安装包；复跑 `go build ./...`、`go vet` 与 model/forwarder/app 三包测试通过，`git diff --check` 通过。前端本次无改动，未复跑前端门禁。
- 发布：提交与 tag `v2.3.0` 已推送到 `origin/main`，三平台安装包与 Release 由 tag 触发的远端 CI 构建。
- 未做：流截断与零输出恢复仍为 `verified-partial`（运行实例未承载、真实样本未验证）；托管工具经 fallback 二次执行（GAP-18）、未识别 item 覆盖范围（GAP-19）按台账保留，不因发布提升为已验证。

### v2.2.0 发布（2026-12-10）

- 版本：`build/config.yml` 的 `info.version` 2.1.0 → 2.2.0；`build/darwin`、`build/windows`、`build/linux` 资产同步为 2.2.0（回读无 2.1.0 残留）；`release-notes.md` 按本版本内容重写。
- 随本次提交的内容：①会话元数据同步快路径与 transcript 短写检测；②`session_store_io`、`actor_command_timing`、派发阶段计时、fallback 历史 reasoning 长度字段、MITM `transport_error_kind`；③run 前跨 actor 取消、只取消有在途工作的 stream、取消命令先入队再按 ctx 有界等待；④DeepSeek Responses 明文 `reasoning_text` 回放与轮次去重 key；⑤界面语言切换启用与 `test:i18n-reactivity`；⑥长会话接力设计草案（`not-ready`，不授权实施）、子会话稳定性设计与证据、`docs/lessons.md`；task/process 记录。
- 验证：本次未传 `--build`，未编译、未安装、未跑测试；仅 `git diff --check` 与暂存区复核通过。各切片此前门禁结果记录在 process 与证据文件中，本次未复跑。
- 本地未编译：未在本机构建 DMG 或安装包；如后续发布，三平台安装包由 tag 触发的远端 CI 构建。未推送、未打 tag。
- 未做：子会话稳定性仍为 `verified-partial`（真实 GUI fork、尾延迟、线上 60s/502、压缩后语义保真未验收）；旧 schema（`<v0.3.8`）快路径拒绝且不迁移。缺口状态沿用「未完成缺口台账（2026-12-10）」，不因发布提升为已验证。

### v2.1.0 发布（2026-12-03）

- 版本：`build/config.yml` 的 `info.version` 2.0.0 → 2.1.0；`build/darwin`、`build/windows`、`build/linux` 资产同步为 2.1.0（回读无 2.0.0 残留）；`release-notes.md` 标题更新为 v2.1.0。
- 随本次提交的内容：B·Paper UI 重设计（feat/ui-redesign e722d3c 经 b4fd24c 合入 main）的首个发布版本；v2.0.0 未单独打 tag，其内容随本版本一并发布。
- 验证：沿用合并提交 b4fd24c 上的复跑结果——`go build ./...`、Go 受影响包测试（forwarder / appearance / bridge / config / app，隔离 HOME）、前端五项门禁、`npm run build`、`git diff --check` 全部通过；本次仅改版本元数据与文档，未再复跑。
- 本地未编译：未传 `--build`，未在本机构建 DMG 或安装包；三平台安装包由 tag 触发的远端 CI 构建。
- 未做：UI 重设计的原生截图、真实数据写盘与桌面全主题验收仍缺，任务保持 verified-partial。

### v1.96.0 发布（2026-11-20）

- 版本：`build/config.yml` 1.95.0 → 1.96.0；`wails3 update build-assets` 同步 `build/darwin`、`build/windows`、`build/linux` 资产（回读均为 1.96.0，无残留 1.95.0）；`release-notes.md` 按本版本内容重写。
- 随本次提交的内容：Fork 导入缺失 Blob 的本机闭环（`checkpoint_blobs.go` 发布前留存 Blob、`imported_blobs.go` 预取优先本机回退、`projector.go` 与 `token_usage.go` 透传 resolver，新增四项回归）；系统设计 §19.3m 与 task/process 记录。
- 验证：`go test ./internal/backend/forwarder -count=1` 通过（69.7s）、`go build ./...` 通过（仅剩既有 macOS 链接目标警告）、`node frontend/scripts/test-config-projection.mjs` 通过；`gofmt -l` 与 `git diff --check` 无输出。
- 本地未编译：未传 `--build`，未重新构建 DMG；macOS、Windows、Linux 安装包由 tag 触发的远端 CI 构建。
- 未做：缺图显式失败路径的真机验证；压缩父会话与跨机器恢复不在本次范围。缺口状态沿用「Fork 导入缺失 Blob 的本机闭环」任务记录，不因发布提升为已验证。

### v1.95.0 发布（2026-11-19）

- 版本：`build/config.yml` 1.94.0 → 1.95.0；`wails3 update build-assets` 同步 `build/darwin`、`build/windows`、`build/linux` 资产（回读均为 1.95.0）；`release-notes.md` 按本版本内容重写。
- 随本次提交的内容：压缩摘要输出触顶识别修复（`compaction.go` 的 `isCompactionSummaryOutputLimit` 现同时接受 Responses 的 `max_output_tokens` 与聚合网关的 `length`，新增真实 HTTP 适配器回归 `TestCompactionSummaryResponsesIncompleteLengthRetries`）；发布说明与 task/process 记录。
- 验证：`go test ./internal/backend/forwarder -count=1`（68.4s，含新增回归）、`go build ./...`、`node frontend/scripts/test-config-projection.mjs` 通过；`gofmt -l` 与 `git diff --check` 无输出。
- 本地未编译：未传 `--build`，未重新构建 DMG；macOS、Windows、Linux 安装包由 tag 触发的远端 CI 构建。
- 未做：真机验收四项桌面功能、请求列表界面与 24 小时范围现象、请求模型显示名称的真实写入；缺口状态沿用各任务记录。

### v1.94.0 发布（2026-11-17；已发布）

- 版本：`build/config.yml` 1.93.0 → 1.94.0；`wails3 task common:update:build-assets` 同步 `build/darwin`、`build/windows`、`build/linux` 资产（回读均为 1.94.0）；`release-notes.md` 按该版本内容重写。1.93.0 未单独发布，其桌面壳四项功能与 1.94.0 新内容合并进该次发布。
- 结果：提交与 tag `v1.94.0` 已推送，远端 CI 成功，Release 已发布。
- 随本次提交的内容：桌面壳四项设置项（切片 1–4 与配套测试）、使用分析请求列表（`internal/requestlog` 等）、provider 配额错误分类、basic 模式运行时错误文本、`docs/design_log_analyzer_case_library.md` 设计稿及 task/process 记录。
- 本地未编译：本次未传 `--build`，未重新构建 DMG；macOS、Windows、Linux 安装包由 tag 触发的远端 CI 构建。
- 未做：真机验收四项桌面功能与请求列表界面；配额分类真实样本验证。缺口状态沿用各任务记录，不因发布提升为已验证。

### 使用分析请求列表（2026-11-17；wired-not-verified）

- 负责人：主会话。范围经用户确认：只做请求列表与输入/输出/缓存 token；费用、Agent 身份识别、用途筛选、搜索、导出 CSV、自动刷新、时区切换都不做；时间范围保留（今天/24 小时/7 天/30 天）；索引保留 30 天。
- 数据源决策：不复用会被配额回收的 `logs/traces` 分片，另建只追加索引 `history/requests/requests-YYYYMMDD.jsonl`（每天一个分片，写入时清理超过 30 天的分片），避免列表随日志回收而丢失。
- [completed] `request-index-store`（包级）：新增 `internal/requestlog`，提供 `Append`/`List`/`Distinct`；`go test -race` 11 项通过（含并发追加、坏行跳过、分片清理、本地 0 点边界）。
- [completed] `request-index-write`（主链路打点）：`ProviderRequest.Purpose` 区分 chat/summary，`ActiveStream.CurrentProviderPurpose` 在 provider pass 起点复位；`recordTurnUsageSnapshot` 写索引，摘要调用跳过，写入失败只记日志。4 项测试通过；`forwarder` 全包回归通过（72.6s）。
- [completed] `request-list-bridge`：`MetricsService.ListRequests` / `ListRequestFilterOptions`，缓存命中率沿用首页默认口径（`InputTokens` 已是非缓存输入）。4 项测试通过。
- [completed] `request-list-ui`：`RequestListPanel.vue` 作为使用分析第三个视图（趋势/活跃度/请求），含范围、供应商、模型、状态筛选与分页；`npm run build` 通过。
- [completed] `request-list-performance`（用户追加要求：查询不拖慢主链路、不卡界面）：写路径清理降为每天一次异步执行；查询按窗口只读所需分片并受 20 万行扫描上限约束；前端加请求序号防竞态、切到请求视图才拉筛选项，并修正分页事件链。新增 5 项测试，三包回归、`go vet`、`npm run build` 通过（前端竞态/事件链为 test gap，未做浏览器验证）。证据见 `docs/process.md` 同名章节。
- 缺口（test/env gap）：**未在真实应用界面验收**。本机运行实例仍为 1.93.0，替换应用会中断用户正在使用的 Cursor 会话，需用户批准维护窗口后再做浏览器级验证。索引在本机尚无真实数据（功能首次运行后才会生成）。
- 未做：commit、push、构建安装包、替换/重启应用。

### 广告内容服务停用旧远端（2026-11-18；verified-partial）

- 负责人：主会话；用户决策：不移除广告能力与显示位置，后端不再从 `ads.leokun.cn` 拉取，设置页「广告内容」灰化不可点、默认关闭，后续改从自定义服务器拉取。
- [completed] `ads-disable-legacy-remote`：清空 `internal/ads` 硬编码广告位（`Slots` 为空），`/ad` 资源仅服务已配置广告位，旧缓存不再展示；设置页开关保留位置但 `disabled`，说明改为「内容服务暂未接入…」。新增 `service_slots_test.go`（默认无远端位、无位刷新不拉取、未配置位不出资源）与设置页结构断言，均先 RED 后 GREEN；`go test ./internal/ads ./internal/requestlog ./internal/bridge`、`go build ./...`、密度/投影/反馈/请求列表测试与 `npm run build` 通过。预览浅/深截图已核对：开关 `disabled=true`、`aria-checked=false`、opacity 0.55、cursor not-allowed，点击无响应。
- 设计文档：`docs/features/ad-content-service/design.md`（现状链路、zip 契约、自定义服务器 slots 配置、保存覆盖约束、上报隐私、验收与回退）。未实施自定义服务器拉取与配置字段。
- 缺口（test/env gap）：未在真实应用验证「无任何广告请求」；旧缓存文件未删除（仅停止服务与拒绝未配置位）；新构建未打包。未 commit/push。

### Cursor 3.29.15 BidiAppend 二进制载荷修复（2026-11-12；真实主链路 verified-partial）

- 负责人：主会话；基线 `2849e49`，用户授权分支 `fix/bidi-append-binary-encoding-3.29.15` 及本机维护窗口；2026-11-12 经用户 `/ship --push --release` 确认升级到 1.90.0 并发布。
- [completed] `bidi-binary-payload`：统一读取非空 `data_binary` 优先、否则旧 `data` hex；接入分流、forwarder 和调试器，诊断仅增加载荷来源/长度，不增加未知二进制抓包。永久回归先复现 `unsupported client message kind` 再通过；Host 二进制/旧 hex/gzip 合约通过，调试器对 binary 与 hex 两种载荷各有断言。维护窗口内备份并替换本机应用，用户确认两次对话有正常回答；日志确认工具执行结果回传及模型续答。兼容契约写入系统架构 §D2.2；旧版本实机未回归（本机已升级）。详细证据和覆盖边界见 `docs/process.md` 同名记录。
- [completed] `bidi-release-1.90.0`：按用户指定版本把 `build/config.yml` 升至 1.90.0，`wails3 task common:update:build-assets` 同步七处平台元数据，重写 `release-notes.md`；未传 `--build`，未做本机编译，安装包交由 tag 触发的远端 CI 构建。`v1.90.0` 因 GitHub 托管 macOS runner 标签 `macos-14` 停用未产出 Release，经用户确认改用 `macos-15` 并以 1.90.1 重发（`v1.90.0` 标签保留不改）。Release `v1.90.1` 已发布（非草稿，10 个资产，`update.json` 版本 1.90.1）。详见 `docs/process.md` 的 1.90.0 → 1.90.1 发布记录。
- [completed] `cursor-control-plane-404-analysis`（仅分析）：插件/MCP 查询命中本地未登录 404 兜底；插件查询后注册控制面路由覆盖早期 mock。Analytics Batch 未注册。旧 Cursor 3.15.19 已有同型 404，未作为本次二进制修复扩项处理。2026-11-15 只读复核已把其余 404 分四类定根因（Batch=chi 未注册默认 404 且不转发；GetScmConnectionStatus/ReportCommitAiAnalytics/NameTab=wildcard 内本地 404；UpdateConversationMetadata=本地 passthrough 的 NotFoundHandler；插件/MCP=未登录 fallback），均非上游返回。证据见 `docs/process.md` 同名章节。
- [completed] `bidi-runtime-coverage`（2026-11-12 实机样本，verified-partial）：用户完成四项操作后只读核对会话级 debug 记录（trace 分片在 13:26 轮转中被回收）。取消 2 次均产生 provider/model_call canceled（downstream_published=false、chunk_count=0）；恢复 2 次在同会话以新 run_request 成功完成并带回工具结果；子任务 1 次 `subagent_dispatched`（tool=Task、exec_kind=subagent、parent 关联齐全），子会话 3 次模型调用完成；run/cancel/heartbeat/exec_result/exec_control/kv 全部 accepted 且 `payload_source=binary`，无 decode/intent 错误。边界：父子会话无显式绑定字段、父侧 Task 结果与 tool_call_id 未逐字段核对；prewarm/interaction_response/resume_action 未出现。详细证据见 `docs/process.md`。
- [completed] `cursor-control-plane-404-followup`（本地切片收口，verified-partial）：负责人主会话；用户批准的未登录 GetEffectiveUserPlugins/GetKnownServers 200 空集合已接入，已登录认证转发分支保持不变、写操作保留 404；Analytics Batch 本地空响应、不转发。Design=系统架构 §19.6。RED 实际复现查询 404，GREEN 覆盖 nil/未登录、proto/Connect、写操作拒绝、离线登录转发 403 透传及已登录 Batch Host 路由；backend/upstream 测试、build、相关 vet、格式检查通过。详细证据唯一记录于 docs/process.md 同名章节。真实 Cursor 新日志/界面、已登录真实官方验收仍缺（test/env gap）；未替换/重启应用、未访问真实账号、未 commit/push。回退撤销本切片路由与空响应实现，无数据迁移。
- [completed] `control-plane-remaining-404-semantics`（本地切片收口，verified-partial）：负责人主会话；用户确认系统架构 §19.7（排除 NameTab、SCM 不区分身份）。已实现 GetScmConnectionStatus 任意身份 `connected=false`、UpdateConversationMetadata 本地身份空确认且官方身份照常转发、ReportCommitAiAnalytics 本地空响应；NameTab 保持 404 并有回归锁定。RED 实际复现三条 404，GREEN 覆盖三种身份、离线陷阱零外发、官方 403 原样透传；backend/upstream 测试、build、vet、gofmt、diff 检查通过。既有本地身份 404 断言按合同更新为 200。详细证据唯一记录于 docs/process.md 同名章节。真机效果（SCM 展示、标题同步、告警消失）仍缺（test/env gap）；未替换/重启应用、未访问真实账号、未 commit/push。
- 缺口：本机 3.29.15 已覆盖普通回答、工具回传、取消、同会话恢复、子任务及主要消息类型；prewarm/interaction_response 未出现，父子显式绑定与上下文内容级无损未逐项核对；协议提取器已按确认范围支持默认 bundle 紧凑描述符并通过本地同步/编译/相关测试（见下项），重新生成后的 v1.91.0 应用已通过 3 轮真机对话及工具往返样本（见下项），更早版本实机与跨平台未验收（test/env gap）；404 最小修复已按 §19.6 完成本地验证，尚待新应用真机复核（test/env gap），其余 404 语义见上述 pending（product-decision gap）。整体保持 `verified-partial`。

### 协议提取器新描述符适配（2026-11-13；第二阶段第一项）

- [completed] `compact-descriptor-extractor`：负责人主会话；用户批准默认 main.js 输入、新格式 message/enum、旧 service 按类型引用过滤保留、同批生成 gen。完成解析、隔离目录 service 保留、自动快照同步与独立 compat proto 接线；旧模型字段 8 通过 unknown-field 读取保留原语义。验收：完整 `sync:proto` 成功，21630/21630 字段、unresolved/placeholders=0；`go build ./...`、extractor/protocol/prompt/forwarder/upstream 测试与相关 vet 通过，快照检查、gofmt、diff 检查通过。永久入口语义测试覆盖字段输出与 service 保留/悬空 RPC 移除。详细证据及 linker warning 只记录在 `docs/process.md` 同名章节。
- [completed] `compact-descriptor-extractor-review`（2026-11-13）：独立只读脚本全量比对生成字段与 bundle 描述符——agent 600、aiserver 5101 个消息 0 差异；类型引用同模块 0 mismatch；缺失类型分类确认无「可解析却漏生成」，枚举差异均为上游演进。修复 review 发现的两项回归：① sync 覆盖根 proto 导致手工 `IsConnectedRequest`/`NetworkService` 丢失，改由 `aiserver_v1_compat.proto` 承载并验证 connect 生成；② `readRequestedModelID` 恢复旧 `LastIndex` 多冒号/前导冒号语义并加边界回归。复核后重跑 sync/check/build/受影响 test 与 vet 全部通过。详细证据与 service 合并策略缺口见 `docs/process.md`。
- 真机验证补充（v1.91.0；日志时间 2026-11-16 UTC）：用户自行替换应用并完成测试；只读分析 trace 快照确认 3 轮 terminal succeeded、5 次模型调用 succeeded、3 次工具派发/结果回传及续答，均首次模型请求成功，无实际重试/通道回退。详细 sequence、控制面 404 与 TLS unknown certificate 警告及覆盖边界仅记录在 `docs/process.md` 同名章节；后者未被本次成功样本消除，不擅自扩项修复。
- delivery_status=verified-partial：本地生成链和重新生成后应用的真机主链路样本已打通；service 合并策略依赖「bundle 同名优先」的判断未用真实服务端验证（data gap），其他分片/旧版/跨平台/全部 RPC（test/env gap）未验收。本轮未追加真实请求、部署或重启，也未 commit/push。第二项表示合同已另行评审、批准并实现，见下。
- 第二阶段其余两项：`same-turn-native-layout-contract` 已于 2026-11-15 完成表示合同评审并按系统设计 §19.3l 实现（本地 verified-partial，见下）；`cursor-control-plane-404-followup` 已按用户确认的空集合/本地遥测丢弃策略完成本地切片（verified-partial，见上述任务及系统架构 §19.6）。

### 三项正确性修复（2026-10-27；本地验证收口，verified-partial）

- 负责人：主会话；基线 main@b3f8ec7。用户已批准最小修复计划，Design=系统架构 §20 `DESIGN-CORRECTNESS-REPAIR-20261026`，Design Readiness=approved；delivery_status=verified-partial（本地正式内部链路、相关 test/race/vet、独立复核及记录已收口；真实 Cursor/Wails、外部模型/MCP与跨平台实机未验收）。
- 范围：导入历史→摘要→续接保序；MCP 两入口非法参数→失败工具结果且零执行；Gateway 排空/取消→真实停止状态与可重启。保持存储、默认 writer、预算、MCP 合法空值/别名与 Cursor 独立性，不修历史混用其他缺口。updater 独立待设计。
- [completed] `review-summary-user-preservation`：导入→真实内部压缩链→模拟 HTTP 摘要/回退→提交→同/下一回合续接通过，顺序、重复实例、原始历史不变及既有预算/取消/同回合回归通过；不修改历史编号或扩大预算。证据统一见 docs/process.md。
- [completed] `review-mcp-invalid-arguments`：两入口非法参数零执行/零新增 pending、一次失败收口、空值/别名兼容通过。独立复核及正式自动续接回归进一步修复 direct 漏计数和孤立失败结果被省略；provider stop→自动第二请求收到失败结果→纠正调用恰好派发一次通过，最终定向 race/vet 通过；详细 RED、夹具失败与补修证据见 docs/process.md。
- [completed] `review-gateway-lifecycle`：随机回环 HTTP 验证 Chat/Responses 正常排空及超时取消、双 listener 关闭、重启、bind失败保留旧服务、并发与旧 Serve 延迟隔离；client 配置监听失败/恢复及真实五秒 Stop 超时→失败事件→重复 Stop 清错通过。定向 test/race/vet 通过，主控已核对新增夹具和最终日志；真实环境未验收。
- [completed] `review-correctness-closeout`：受影响 test/race/vet、独立有界复核、证据及隔离偏差已归档于 docs/process.md。最终测试增加 scutil 替身，禁止依赖下载；未部署、安装、重启真实服务、访问真实凭据/会话或 commit/push。真实 Cursor/Wails 验收未授权，整体 verified-partial；更新安装机制仍单独待设计。

### 同一用户回合重复自动压缩（默认路径本地验证完成；原生独立写出部分受阻；1.79.0 已发布）

- 整合负责人：主会话；源码基线 `7f4ae85`，2026-10-26 以提交 `cfecad4` 发布为 v1.79.0（详见 `docs/process.md` 的 1.79.0 发布记录）。目标是在同一请求、同一用户回合内至少连续三次压缩并继续，保全当前输入、工具关系和追加式原始历史；三次不是运行次数上限。
- 范围：2026-10-26 前仅本地源码、隔离测试及交付记录；当日经用户 `/ship` 指令提交、推送并发布。真实配置、日志和会话仍未修改。日志诊断相关修改已接入计划/提交/受阻事件及分析器白名单，不等于真实运行验收。
- [completed] `same-turn-red-contract`：永久回归已在原实现下复现二次压缩失败；新版合同为可选版本对象、冻结覆盖范围及输入身份/内容校验，旧记录不迁移。
- [completed] `same-turn-layout`：用户消息、请求上下文与持久提示上下文独立保留，近期完整批次及同批文本/推理载体、未完成调用保护已接入；270000/243000 及50000窗口均通过四轮重复压缩回归，原始历史保持追加式。
- [in_progress] `same-turn-persistence`：四轮保存重读再压缩、新旧摘要混用、默认检查点、重复输入、分叉与回退、损坏引用拒绝已通过；保存/替换重编号使用显式逐项映射。默认检查点既有瞬态工具过滤保持不变。原生固定输入域已按 §19.3l 于 2026-11-15 解阻（见下项），不沿用早期原生活动视图往返成功作为完整无损验收。
- [completed] `same-turn-native-layout-contract`（2026-11-15，本地 verified-partial）：重新完成表示合同评审并经用户批准（系统设计 §19.3l）；移除固定输入拒绝门禁，原生归档 `summarized_messages` 仅排除布局 `PinnedInputs`，活动输入只由 ROOT 承载，`window_tail`/来源计数/默认 writer/本地历史不变。新增工作台展开语义回归先 RED 后 GREEN，断言输入与请求上下文各恰一次、归档顺序保持；forwarder 全包、根模块全量、定向 race、构建、vet、gofmt、diff 检查通过。官方服务端展开语义未验证（data gap），未切换默认 writer、未发布、未提交。详细证据见 `docs/process.md` 的 2026-11-15 小节。
- [completed] `same-turn-runtime`：提交前按真实发送相同的 guard 编译口径校验预算及正常自动压缩缩减，落盘锁内重新校验冻结来源；手动摘要保留预算内可变长合同，上游一次溢出恢复保留原合同。第二/第三次摘要取消及迟到回退、无新增内容、并行/未完成批次回归已通过。
- [completed] `same-turn-diagnostics`：计划/实际提交/受阻诊断已接入，带 token 的数值字段通过基础采集及分析器白名单；实际提交正文泄漏回归已通过。本次完成情况复核修正独立输入/连续尾重复归类，单独记录全部当前输入占用，分析器同步回归通过。
- [completed] `same-turn-verification`：仅默认运行路径及安全拒绝边界的本地验收完成：正式 HTTP 单请求四次压缩、第二/第三次摘要故障回退、根模块全量、受影响包 vet、独立分析器全量及独立窄复核通过。本次最后补丁后的根模块36包、分析器11包、vet及受影响race退出均0，又补验损坏布局、旧新混用、手动摘要、诊断/脱敏及定向race。此前全链路重复race首次240秒超时、延长900秒后两包通过的记录保留，不冒称本次重跑。原生无损写出与真实验收不随此项完成。
- [completed] `same-turn-completion-review`：本次对照批准计划复核完成，修复自动摘要保留策略翻转、显式0/null版本标记静默降级及独立输入诊断误计；均有永久先红后绿回归。最后版本键校验获得独立只读复审，未发现新阻断；当前15个Go文件已锁定SHA-256。本轮证据 `/tmp/cbyok-completion-review.bCJ302`，整体仍有原生设计受阻项，不能称只剩实机。
- [completed] `same-turn-handoff`：本轮补修、当前有效验证、失败记录、原生设计阻塞及回滚边界已归档到 `docs/process.md`；2026-10-26 随 v1.79.0 提交、推送并发布（cfecad4）。
- [pending] `same-turn-installed-acceptance`：真实 Cursor 候选安装、运行及上游调用另行授权；候选验收前备份，不假定旧二进制可安全读取新布局。v1.79.0 Release 资产已就绪。

### 日志膨胀、满额清理与压缩后续接复核（2026-10-23；二次评审及本地修复验证完成，实机待验收）

- 整合负责人：主会话。用户材料 `/Users/yaogj/Downloads/logs 3` 只读；未删除原始日志、修改真实会话、替换应用或部署重启。
- [completed] `log-volume`：基础模式省略逐块输出、双向原始帧和心跳，保留请求生命周期和核心错误；普通链路事件不再重复写 app；无会话关联的 `client_unknown_ca` 按目标聚合，30 秒输出重复计数，正常关闭补写尾批。完整模式仍逐条记录。
- [completed] `quota-cleanup`：事件流按 10 MiB 轮转、配额压力下回收已封存分片；应用单分片满额可封存回收后续写。手动清理覆盖已关闭会话、历史 app/diagnostics 和已知活跃会话的封存分片；保护当前写入路径、未知格式和符号链接，避免目录/片段重复扣减。设置页同步范围文案及小于 1 KiB 的字节显示。
- [completed] `analyzer-compatibility`：独立分析器识别严格命名的轮转分片并保持事件顺序，保留重复计数和摘要阶段字段。
- [completed] `compaction-recovery`：二次评审确认并修复冻结摘要输入超预算直接终止、摘要专用参数400/5xx/截断无本地回退、非ASCII预算严重低估；保留既有 sol 最低合法等级修复。HTTP错误保留白名单参数元数据，回退有脱敏降级诊断；取消、未知400、鉴权、限流、安全拒绝、本地错误和一次溢出恢复上限不放宽。替换前轮手工设置流状态的“继续”测试，正式新回合入口+默认编译器+真实HTTP适配器覆盖六种双回合场景，另补摘要进行中取消及本地超预算回退；当前输入、原始工具记录及追加式历史均受断言保护。
- [completed] `local-verification`：本轮根模块全量、压缩/模型错误定向race、最终入口恢复重复race（count=2）、日志三包race、受影响包vet、独立分析器全量、diff检查通过。前端未新增修改，沿用前轮build/config-projection记录，不宣称本轮重跑。首次新增回归红、HTTP元数据丢失红及测试夹具导致race超时均保留在 `docs/process.md`，最终复验通过。独立复核已成功返回，主会话完成意见处置和整合。
- [completed] `commit-and-release`：已随 `e137d7f` 提交并推送 `main`（38 文件，+2183/−219），按 minor 规则升至 1.78.0，同步七处平台元数据与发布说明。push `main` 只触发三平台编译（run 40069807072 全绿，发布 job 因 `refs/tags/v` 条件 skipped）；随后补建注释 tag `v1.78.0` 并推送，run 40077097865 四 job 全绿，Release v1.78.0 已发布 9 个安装包加 `update.json`，`update.json` 版本为 1.78.0。
- [pending] `installed-candidate-acceptance`：尚未安装已发布的 1.78.0 安装包或在真实 Cursor 目标会话验收。需获准后安装候选，验证配额压力下清理能释放空间且继续写入，并在同聊天触发摘要后继续；受保护的未知文件、旧 open 会话原始文件和物理磁盘耗尽不以强删绕过。

### 自动更新偶发 unexpected EOF 的重试与续传加固（2026-10-21；local-verified）

- 负责人：主会话。目标：定位「本机点更新正常、另一台 macOS 偶尔报 `unexpected EOF`，点多次才能成功」的原因并加固更新链路。
- [completed] `root-cause`：`unexpected EOF` 只在响应体未读满即被对端断开时出现（Go 在 `io.Copy` 时报此错），说明是传输层截断而非校验或权限问题。原实现 `internal/updater/manager.go` 对 manifest 与更新包都只请求一次、无重试、无续传，任何一次瞬时截断都会让整个下载失败，用户只能重新点「下载更新」碰运气。本机 `netproxy` 日志显示代理来源为「系统代理」（`http://127.0.0.1:7890`），经代理的 GitHub 长连接更易被中途重置；另一台机器网络路径/代理不同，因此只在它上面偶发。
- [completed] `retry-manifest`：`fetchUpdateInfo` 拆成「重试循环 + 单次请求」，最多 3 次指数退避（0.7s 起、上限 5s），整段响应体读出后再解析 JSON 以识别截断；仅网络错误、5xx、429 重试，语义错误（无新版本、缺少平台资产、清单字段非法）不重试。
- [completed] `retry-download-resume`：`downloadUpdate` 最多 4 次尝试；传输中断时保留已落盘字节，下次用 `Range: bytes=N-` 续传，服务器忽略 Range（返回 200）时自动回退为从头覆盖；`Content-Range` 的起点与总大小都会校验，不可信则丢弃残片。
- [completed] `verify-and-error-text`：大小或 SHA-256 不一致时判定本地数据不可信，下一次从零重下而不是续传；哈希改为下载完成后从文件重算，避免续传时增量哈希失配。失败信息改为中文并区分「网络被中断 / 代理或 VPN 干扰 / 校验失败 / 超时」，同时保留底层错误。
- [completed] `retry-from-ui`：错误事件新增 `phase`（`check`/`download`/`install`）；后端允许在 `StateError` 且仍持有 `currentInfo` 时重新下载；前端错误弹窗的确认按钮改为按阶段重试（重试下载/重试安装/重新检查），并保留「关闭」。
- [completed] `local-verification`：`go test ./internal/updater -count=1` 全部通过，新增 5 个用例（退避曲线、截断后续传成功、校验失败后从头重下、清单截断重试、重试耗尽的中文错误）；临时探针用 `httptest` 真实服务在响应中途 `Hijack` 断开，复现 `unexpected EOF` 并在第二次请求看到 `Range: bytes=30037-`、最终文件与原文一致（探针跑完已删除）；`go build ./...` 退出 0；`npm run build` 成功，i18n 目录自动补入 3 条新文案。
- [pending] `real-machine-verify`：未在报错的那台 macOS 实机跑一次真实更新；真实 GitHub Release 下载的复现与修复效果仍需实机确认。

### 应用改名 cursor-byok 与 GitHub Actions 三平台构建（2026-10-22；已推送）

- 负责人：主会话。目标：把应用名 `Gateway-byok` 改为 `cursor-byok`（含构建应用名、产物名与各文档），并让 GitHub 在 push 后自动构建 macOS/Windows/Linux 安装包，替代本机编译后手工上传；同时修复在 GitHub 上构建可能失败的问题。
- [completed] `rename-app`：37 个文件完成替换，覆盖 `build/config.yml`、darwin plist、windows info/nsis、nfpm、`Taskfile.yml` 的 `APP_NAME`、`internal/app/runner.go` 的 `appName`、README、release-notes 与 releaselog；`build/linux/desktop` 改名 `build/linux/nfpm/cursor-byok.desktop`。改后执行 `wails3 task common:update:build-assets` 无额外 diff。历史记录中的旧版本路径（`/Applications/Gateway-byok.app`）与旧实例名保持原样。
- [completed] `ci-workflow`：新增 `.github/workflows/build.yml`，三平台 job（`macos-14` / `windows-latest` / `ubuntu-24.04`）构建 DMG+tar.gz、ZIP+NSIS、tar.gz+deb+rpm；tag 触发的发布 job 校验 tag 与 `build/config.yml` 版本一致、生成 `update.json` 并发布 Release；分支 push 仅上传 Artifacts。
- [completed] `ci-failure-fixes`：干净检出先执行 `common:generate:proto`；`generate:bindings` 与各平台 `build:native` 移除 `go:mod:tidy` 依赖（原先与 proto 生成并行，`gen/` 缺失会失败）；`generate:proto` 的 include 路径按 OS 选择；Linux 补 webkit/gtk 依赖与 `nfpm`、并校验生成资产与 `build/config.yml` 一致；Windows 补 `nsis`/`zip`/`protoc`，webview2 bootstrapper 已存在时跳过下载。
- [completed] `packaging-fixes`：修正 nfpm 引用了不存在的 desktop 文件与安装脚本、硬编码版本/维护者、图标尺寸；新增 `postinstall.sh`/`postremove.sh`、`linux:package:installers`、`release:build:macos:installers`、`release:build:windows:installer`、`release:build:linux:installers`、`release:verify:installers`。
- [completed] `local-verification`：`go build ./...` 退出 0；`go test ./internal/updater ./internal/bridge ./internal/app` 通过；`release:prepare:macos` 产出两个 DMG 与两个 tar.gz，DMG 均通过 `hdiutil verify`，arm64 二进制为 Mach-O arm64，`CFBundleName`/`CFBundleExecutable`/版本为 `cursor-byok`/`cursor-byok`/`1.77.0`；`release:build:windows:amd64` 交叉编译出 zip；nfpm 桩二进制产出 deb/rpm 且 deb 字段与路径解包核对正确。
- [completed] `ci-real-run`：工作流已在 GitHub 真实运行。`v1.77.0@5ec8065` 的 run 39557893089 中 macOS job 成功并上传 artifact；Linux job 因 nfpm 引用不存在的 desktop 文件失败，Windows job 因 `zip -qry` 不支持 `-y` 失败。详见下一节。
- [completed] `commits`：`main` 改名为 `6a0e370`，CI 触发条件收敛为 `739dc6d`；`gateway` 用合并提交 `398d50e` 同步且内容与 `main` 一致；`v1.77.0` 指向 `main@739dc6d`。
- [completed] `remote-sync`：已按确认顺序完成：删除 `origin/main`、推送新 `main`、删除 `origin/noad`、`origin/HEAD` 指向 `main`、同步 `gateway`/`cli`、推送 `v1.77.0`。修复前 `origin/main` 为 `5ec8065`，`origin/gateway` 为 `79dc686`。

### CI 构建 Windows/Linux 失败修复（2026-10-21；已全绿并发布 v1.77.0）

- 负责人：主会话。目标：修复 GitHub Actions 上 Windows 与 Linux 安装包 job 的失败，使三平台安装包与 tag 触发的一致。
- [completed] `linux-nfpm-paths`：发现 `build/linux/nfpm/nfpm.yaml` 属于 `wails3 update build-assets` 的可更新资产、会被模板重写，且模板引用的 `build/linux/<binary>.desktop` 与生成的实际文件名 `build/linux/desktop` 不一致。处理方式：`nfpm.yaml` 保持生成态，新增自维护配置 `build/linux/nfpm/cursor-byok.nfpm.yaml`（`${VERSION}`/`${ARCH}` 由任务注入、维护者与 homepage 固定、图标 1024×1024 加 pixmaps、启用 `postinstall`/`postremove`），`linux:package:installers` 改为引用该文件。
- [completed] `linux-nfpm-scripts-tracked`：`postinstall.sh`、`postremove.sh` 因 `.gitignore` 的 `build/` 规则从未入库，已 `git add -f` 纳入版本控制；否则 nfpm 在修好 desktop 后仍会因脚本缺失失败。
- [completed] `windows-zip-cross-platform`：`scripts/release` 新增 `zip` 子命令（`archive/zip`），`windows:create:zip` 改用 `go run ./scripts/release zip -src ... -out ...`，去掉对平台 `zip` 命令 `-y` 选项的依赖；Windows job 的 `choco install` 移除 `zip`。
- [completed] `windows-nsis-path`：Windows job 报 `makensis: executable file not found in $PATH`；工作流改为在安装步骤内搜索 `C:\Program Files (x86)\NSIS`（兼容 `C:\Program Files\NSIS`），加入 `GITHUB_PATH` 并 `makensis -VERSION` 自检。
- [completed] `release-assets-glob`：发布 job 的 `files` 增加 `bin/release/*/*installer.exe`，Windows NSIS 安装包此前不会上传到 Release。
- [completed] `local-verification`：`go build ./...` 退出 0；`go test ./scripts/release ./internal/updater ./internal/bridge ./internal/app` 全部 ok（新增 zip 回归测试）；`release:build:windows:amd64` 完整跑通，zip 根目录为 `cursor-byok-windows-amd64.exe`，解包为 `PE32+ executable (GUI) x86-64`；nfpm 桩二进制按新配置重打 deb/rpm，deb 的 control、postinst/postrm、desktop 与图标路径均核对正确；`common:update:build-assets` 后 `build/` 无 diff；相关 YAML 全部通过解析。
- [completed] `ci-recheck`：run 39561163065（`main@94215cc`）与 run 39561166881（`gateway`）三平台 job 全部 success；Windows 由 `go run ./scripts/release zip` 产出 zip、`makensis` 产出 `cursor-byok-1.77.0-windows-amd64-installer.exe`；Linux 的 `nfpm` 产出 `.deb` 与 `.rpm`；三份 artifact 分别 90,618,209 / 46,189,797 / 66,161,119 字节。
- [completed] `release-job-deps`：tag 运行中 `发布 GitHub Release` 失败，`go install wails3` 在 `ubuntu-24.04` 缺 GTK/WebKit 开发包（cgo 链接报 `cannot find -lwebkit2gtk-4.1`）；发布 job 补齐 `pkg-config`、`gcc`、`libgtk-3-dev`、`libwebkit2gtk-4.1-dev`、`libglib2.0-dev`。
- [completed] `tag-release`：`v1.77.0` 重指到 `7716a33` 并强制推送，run 39563567703 四个 job 全部 success；Release `v1.77.0` 已发布 macOS arm64/amd64 的 DMG 与 tar.gz、Windows 的 zip 与 `-installer.exe`、Linux 的 tar.gz/deb/rpm 共 9 个安装包加 `update.json`。
- [pending] `installer-smoke`：Windows NSIS 安装包与 Linux deb/rpm 已由 CI 产出，但未在对应实机上安装运行验证。

### 解除上游关联、分支重构与版本重编号（2026-10-20；local-only）

- 负责人：主会话。目标：不再关联原上游代码库；删除原 `main`、`noad` 改名为 `main`、合并 `gateway`；清除所有分支中的上游作者信息与帮助链接；`0.0.50` 之后的版本统一改为 `1.x`；同步文档。用户已确认：先在本地完成并验证再确认推送、删除原上游与中转镜像两个远程、旧 tag 保留并另建 `v1.77.0`、`cli` 保持 `0.0.49.6`、删除作者入口与帮助链接、`LICENSE` 署名改 `yaogjim`。
- [completed] `restructure-branches`：删除原上游镜像 `main`（`31e9f5c`），`noad@954b7ac` 改名为 `main`，合并 `gateway@96a6d6a`（合并提交 `6f8e9c2`）。仅 `README.md` 下载入口文案冲突，取 gateway 版本；已核对 `b61a4de` 的 Windows 目录 fsync 修复仍在合并结果中。三个 pre-restructure 备份分支保留在本地。
- [completed] `renumber-versions`：`0.0.N.M`（N≥50）→ `1.N.M`；覆盖 `build/config.yml`、darwin plist、nfpm、windows info/nsis/manifest、README、release-notes、`releaselog/`（26 个改名）、`docs/**`、`task/todo.md` 与 semver 测试 fixture。`go run ./scripts/release version` 输出 `1.77.0`。`0.0.49.x` 保持不变，`cli` 按确认保留 `0.0.49.6`。
- [completed] `remove-upstream-attribution`：删除 `internal/bridge/window_author.go`，移除 `MainLayout.vue` 作者入口与“使用教程”按钮、`clientApi.js` 对应绑定，`LICENSE` 改为 `Copyright (c) 2026 yaogjim`，updater 负向 fixture 改为中性地址；`main`、`gateway`、`cli` 三分支均无上游作者名残留（`tab.\*`/`ads.\*` 运行时端点配置除外，非署名，未改）。
- [completed] `update-docs`：`README.md` 分支说明改为 `main`/`gateway`/`cli`；`docs/cursor_byok_upstream_merge_requirements.md` 标记停用；三份 PRD/方案文档的上游仓库链接与作者标识移除；`release-notes.md` 版本小节改写为版本方案变更说明。
- [completed] `local-verification`：`go build ./...` 退出0；`go test ./... -count=1 -timeout=300s` 36 个包全部通过、0 FAIL（保留 macOS 目标版本链接 warning）；`gofmt` 无输出。前端未跑 `yarn build`，平台构建、release 与推送均未执行。
- [pending] `remote-sync-and-release`：待用户确认推送窗口后执行：删除 `origin/main`、推送新 `main`、删除 `origin/noad`、`origin/HEAD` 指向 `main`、同步 `gateway`/`cli`、推送 `v1.77.0` tag，并重建 `1.77.0` 安装包与 release 资产。**当前远程仍是旧状态，不得记为已完成。**

### 1.77 主对话摘要失败与同聊天切换官网模型（2026-10-21；verified-partial）

- 负责人：主会话；目标为修复主对话出现 `chat context summarized` 后失败，并查明同一聊天 BYOK→官网模型被要求新建聊天的原因。源码基线 `ca4d6ed`；本轮保留既有协作规范修改，不部署、重启、修改 Cursor 安装/真实会话或配置，不 commit/push。
- [completed] `077-summary-parameter-fix`：真实上游最小对照确认 `gpt-6.1-sol` 拒绝 `reasoning.effort=none`（400）；相同输入和4096输出预算仅改 `low` 后200且完成。摘要关闭思考的适配只对精确 `gpt-6.1-sol` / `gpt-6.1-sol-*` 映射最低合法 `low`，普通gpt-6与显式high保持原行为。现场未保留错误正文，因此对照证明参数缺陷及其摘要失败链，不冒充原请求完整重放。
- [completed] `077-summary-resume-regression`：`TestCompactionSolSummaryResumesMainTurn` 经真实适配器及actor主回合续接，修复前failed/无法恢复，修复后完成；工具调用/结果保留、摘要仅发布一次、摘要low→主回合high及既有有界输出/截断恢复回归通过。
- [completed] `077-agent-control-routes`：仅补 `GetNewChatNudgeParameterizedModelPicker`、`UpdateConversationMetadata` 两条已观察404的AgentService接口；官网身份保留凭据原样转发，本地relay不送官网，目录与未知接口边界不放宽。Host入口、分流和竞态回归通过；这项只关闭接口缺失，不等于切换症状已修复。
- [completed] `077-switch-client-probe`（只读取证）：Cursor 3.15.19实际工作台函数9项合成断言通过。选模禁用由已有历史和会话字段 `applyAgentBackendTypeRestrictions=true` 共同决定（编辑唯一首条消息除外）；nudge失败只记录事件，不设置该字段。构建客户端首次提交分支返回不设限；另存在缺失历史Blob时要求新建聊天的独立错误。当前导出无提示正文/对应客户端状态，不能判定用户命中了哪条分支，也不能归因于nudge 404。
- [completed] `077-source-validation`：最终7个Go改动后的 `go test -count=1 -timeout=300s ./...` 全部通过；摘要/适配器/分流/配置重建定向race四包通过；本次隔离HOME的四包vet、gofmt及diff检查通过。完整证据归档 `/tmp/cursor-byok-077-closeout.o0DDAt`，详见 `docs/process.md` 同名节。文档首次落盘后四包定向复测再次通过（`closeout-tests.log`），桌面验收仍pending。全仓测试保留macOS目标版本链接warning；未构建新安装包。
- [pending] `077-real-cursor-acceptance`：摘要修复已随原 0.0.77.0（重编号后为 1.77.0）同版本资产重新发布，但真实桌面验收仍未执行：主对话摘要后续接需实机确认；同聊天切换根因尚未闭合，须用准确提示截图/同次客户端日志及请求ID区分“选模受限”与“历史内容缺失”，随后只修已证实分支。源码/模拟接口与资产发布不提升为真实BYOK→官网往返通过，不修改安装脚本或真实会话字段绕过限制；原混用兼容专项不随本切片完成。

### 原 0.0.77.0 同版本发布记录（2026-10-21；重编号后记为 1.77.0）

- 提交与推送：完成情况汇总为 `96a6d6a`（11 文件 +450/-8），`release-notes.md` 追加“主对话摘要思考等级修复”“AgentService 控制接口补齐”两章节并注明同版本更新；推送 `gateway` 分支（`ca4d6ed..96a6d6a`），当时的 `v0.0.77.0` tag 强制移动至新提交并推送；新的 `v1.77.0` tag 尚未推送。
- macOS 构建：`task release:prepare:macos` 成功，arm64/amd64 归档生成（21310618/22364484 字节），分析器隔离校验“2 archive(s)”通过；SHA256SUMS 与 update.json（仅 macOS 两平台，字段结构与上版一致，release_date 2026-10-21T04:27:39Z）本地生成。
- GitHub release 更新：PATCH release 419038484 说明与 target；首次上传误用 `api.github.com` 404 后改用 release `upload_url` 重新执行，4 资产（arm64/amd64 tar.gz、SHA256SUMS、update.json）全部删除旧版并上传新版；线上校验：资产摘要与本地构建一致（arm64 `840b4d25…`、amd64 `d8058a83…`），说明正文含“本次更新”章节，当时 tag 指向 `96a6d6a`。
- 副产物检查：`git status` 干净，构建未产生需提交的副产物。
- [completed] `077-same-version-release`（2026-10-21）：完成情况汇总为提交说明（`96a6d6a`，11 文件 +450/-8，版本保持当时的 0.0.77.0），推送 `gateway` 分支并强制移动当时的 `v0.0.77.0` tag 至新提交；`task release:prepare:macos` 构建 arm64/amd64 归档成功（分析器隔离校验 2 归档通过），生成 SHA256SUMS 与 update.json（仅 macOS 两平台，与上版一致），PATCH release 说明（含“本次更新”章节）并替换全部 4 个资产；线上校验资产摘要与本地一致。构建与发布无未提交副产物。

### 官方/BYOK 混用兼容（分段设计与实施；整体 delivery_status=planned）

- 授权：本轮执行 `.cursor/plans/官方与_byok_混用兼容改进实施计划_da959273.plan.md`（承接 `7be7660b` 与原 `0ab94bd0` 计划）；主会话为唯一负责人和文档写入者，按当前委派授权安排有界实现与独立复核，委派结果由主会话独立验收。按已确认顺序先收口 C2B 保存，再推进缺失内容读取、增量同步、旧会话恢复条件及父子链。C0-P1 参数保留及 C0-H1 已预取文本历史读取已完成；复杂异步读取、历史同步和新参数承载仍须对应合同闭合，不把路线授权当作未决设计获批。
- 已确认需求：官方首次切 BYOK 恢复历史、同会话往返保留新增历史、原生可读检查点、主子模型独立选择及唯一结果回流。冲突采用 preserve-and-stop：保留原记录并停止本次请求；正常历史自动同步，不自动分支或静默删减。
- 约束：最小直接可回退；不新增依赖/通用抽象/范围外兼容或迁移，不改 Cursor 安装、真实配置、凭据和业务数据，不部署/重启/commit/push；未知业务取舍先确认。旧活动任务保留。
- 最新执行验收（2026-10-13，`da959273`，§19.3k）：本地压缩原生归档与同源摘要独立切片已完成本轮源码复核和隔离验收（读侧/模拟协议 verified-partial，写侧 implemented-not-wired）。先复现并修复五个归档来源整数必填字段接受 `null` 的缺陷；永久回归覆盖逐字段 null/非整数/缺失及完整0值，RED→GREEN。独立复核另发现活动尾段复用模型投影而将18,432字节工具结果裁到16,384字节；新增生产 plan/apply→原生root→落盘重读回归先RED，随后复用同一连续尾算法分离模型结果改写与原生完整正文，两处native入口均修正，默认模型裁剪语义不变；独立复审确认阻塞关闭。主控最后源码修改后两包test（18.127s/0.265s）、保存/压缩/导入/确认及actor等待定向race（9.000s）、两包vet、gofmt和diff检查全部退出0，`MIXED_SAVE_19K_PRIMARY_VALIDATION_PASS`，证据 `/tmp/mixed-save-19k-primary.lqX3M1`。整数/裁剪两组RED分别在 `/tmp/cbyok-19.3k-p1-3-20261013194937`、`/tmp/cbyok-19.3k-p1-4-20261013202106`。此前§19.3k只有源码/早期日志而摘要落后的差异已校正，不再将本地压缩当前状态记为只读取证或最新null仍RED。C2B仍in_progress：下一检查点是闭合推理/签名/provider元数据、图片/文件、未完成工具、数值/结果类型及外部State内容的无损/回读/失败边界，再做默认接线和入口级验收；当前编码器仍有相应拒绝门禁，不能直接全局替换而让现有会话保存失败。保存→缺失读取→增量/旧会话→子任务→整体验收顺序不变，后续设计未被本轮批准，专项planned。业务新增修改仅已有compaction.go/projector.go及对应两测试；无真实会话、配置、凭据、部署、重启、提交或推送，保留用户原有全部改动及AGENTS等删除。
- 最新续办（2026-10-13）：继续按“保存→取回缺失内容→同步新增历史→子任务→整体验收”实施。§19.3g 连续尾段已验收；用户已批准现有历史载荷增加可选原生正文/归档来源信息，格式方向不再待确认。§19.3h 已预取原生 root 正文及摘要保全已完成源码和隔离验收（verified-partial）：首条 raw+parts 绑定完整视图，保留重复/空实例及多结果分组，摘要原文不包装、模型视图只包装一次；旧格式兼容。主控复核新增永久 RED 并修复落盘缩进/HTML转义导致参数及对象结果失配、字符串结果被误套本地重编码规则、负数parts及缺原文标记未按分组错误停止三类问题。最后行为修改后两包 test、原生/导入/压缩定向race、两包vet、gofmt及diff检查通过，证据 `/tmp/mixed-native-save.gZeS67`，终态 `NATIVE_ROOT_PRESERVATION_PRIMARY_VALIDATION_PASS`。C2B保存阶段仍in_progress：下一步闭合并实现原生归档来源/引用图保全及本地压缩归档、其它内容域，再接默认writer；当前默认入口未切换。缺失读取/增量同步/子任务/整体验收仍pending，未跳过保存，也未操作真实数据/配置、部署、重启、提交或推送。
- 本轮续办验收（2026-10-13）：§19.3i 回合引用图及 §19.3j 官方摘要/归档来源保全已完成主控源码复核和隔离验收（verified-partial）；预取完整图校验→原字节内容库保存→会话落盘/重建→独立原生写出→HTTP 全 ACK 后唯一发布均有永久回归。先前回合图验收日志已确认通过；摘要归档初次 race 暴露 actor 退出与已返回命令结果竞争，已按永久 RED 修复，独立复核无阻塞，目标重复20次通过。最终两包 test、保存/导入/压缩及退出等待定向race、两包vet、gofmt、diff检查全批退出0，证据 `/tmp/mixed-save-graphs-reviewed.RZ7pVI`；失败导入仍不调用模型、不改原会话。默认 writer 未切换，保存阶段仍in_progress，后四阶段仍pending。本地压缩调查确认现有摘要请求是合成片段，预算裁剪不回写实际消息计数，不能从 MessagesToCompact 或尾段数推出原生 window_tail；下一步按 §19.3k 聚焦闭合归档前缀与实际摘要输入的关系，不凭空填0、不迁移旧历史。未操作真实数据/配置、部署、重启、commit/push。
- 专项其余设计：owner=主会话，P0，规模按下列 S/M 切片，只读取证与设计，整体 Design Readiness=not-ready。依赖=已批准路线；需求=PRD §17；设计锚点=系统 Design §19 `DESIGN-MIXED-CHANNEL-COMPAT-001`。本次 `mixed-design-contract` 的独立检查点合同已收口至 §19.3c C0-W1，完成证据归档 `docs/process.md`；其余设计任务不随之完成，功能链状态仍为 planned。
  - `mixed-codec-probe`：todo.status=done（取证切片，不代表功能完成）。主会话复核 root 原始32字节引用、单条 CoreMessage JSON、summary/archive schema；纠正独立报告对 reasoning 的误判，亲自动态提取 pi/hi 等真实客户端转换并通过合成消息断言。结构化状态全量映射、压缩/回退仍归下项，不以局部通过代替 C0。
  - `mixed-model-probe`：todo.status=done（取证切片）。原变体字符串承载假设被否证；主会话要求将手写打印探针改为真实方法提取+assert，并复跑11项通过。继续亲自核查 `_runSubagent`：创建阶段与提交阶段不同，提交前 Max Mode 实际取父会话，resume 有条件保留/改模；追加合成断言通过。不能仅凭创建分支推断最终行为。
  - `mixed-parent-selection-probe`：todo.status=in_progress，owner=主会话，规模=S，只读取证；用户已选择保留完整参数目标，不以拒绝子任务替代修复。候选为现有父请求/工具调用 header 关联；退出标准为 generation/attempt/传输 request_id 对应、BidiAppend/RunSSE 字段传递、四种父子组合、并发与恢复均有源码或合成证据。已否定“内存已完整存参数”“官方不改正文就能补参数”“header直接等于父stream ID”三项推断；尚未授权实现新关联机制或正文改写。
  - `mixed-history-design`：todo.status=pending，owner=主会话，规模=M，只读设计；复用消息循环、内容存储、检查点确认和会话锁。退出标准为读取预算/完整性/取消、稳定消息映射、末回合/压缩/回退、基线复查、context/state部分提交及回滚合同闭合，并完成独立实现模拟后提交确认。当前已确认存储锁不等于基线复查，两文件写入不等于原子事务。
  - 续查补充（只读，C0 仍未通过）：父子 header 包括父 generation ID 和 Task tool-call ID，网关路由依赖子 attempt 的消息体 request_id；官方父没有本地派发记录，子出口按子请求身份和模型独立判断。不能将父渠道推断为子渠道；客户端到网关实际头传递/重试关联/纯官方父选择捕获仍待验证。历史方面，内联 turn 无持久前缀引用，两个相同消息可共享哈希，本地重编码又会改变哈希；内容哈希集合和客户端 turn 数均不能单独证明对齐。现有两文件顺序写入和回退覆盖须有恢复/保全合同，不得依现状进入同步实现。
  - 用户本轮同意把严格校验父子关联后，对官方子请求 `RequestedModel` 参数/Max Mode 的局部改写纳入 C0 候选设计；并非批准代码变更或无限制改写官方请求。尚需模拟协议证据和完整设计再确认；原始参数不可得时不以拒绝全部子任务代替修复，也不静默丢明确参数。官方正文原样透传的局部例外只适用于最终证实安全的子请求，未证实则该工作包继续受阻。
  - 验收：原生格式、同步规则、参数承载、失败/取消/幂等、回滚边界均可核实；未知项按影响阻塞相关工作包，不宣称可直接实施。验证仅源码核查和必要合成协议探针，不运行真实模型或无关套件。
  - 阻塞分类：fact/design gap=异步读取预算/取消、历史对齐/持久恢复及子模型替代承载；product-decision gap=具体替代承载设计尚未批准（完整参数目标已确认）；test/env gap=真实官方端到端。检查点写出改按 §19.3c 数据域分别治理：C0-W1 文本/可无损完整工具批次的输出与回滚合同已闭合，structured/压缩/其他内容/数值与结果类型/导入引用图/32字节歧义只阻塞对应切片。本轮没有启用异步读取、新写出或子请求改写；C0-P1 仅修复内存参数快照，已完成读取切片回退无需迁移。
  - 早期取证证据：参数 `SUMMARY pass=11 fail=0`；主会话 `PRIMARY_NATIVE_PARTS_PASS`、`PRIMARY_NATIVE_REFERENCES_PASS`，原始引用恢复2条、旧内联恢复0条，工具关联/推理/图片文件字节通过。仅合成契约探针，不是修复验收；本轮参数永久回归和代码证据见 `docs/process.md` 本专项续办条目。
- 真实日志差距核对（1.75.0，日志窗口2026-10-12 UTC；本轮只读诊断完成）：`/Users/yaogj/Downloads/logs`为basic模式，2324条连续events，171条diagnostics均为副本。BYOK主请求前4次模型调用成功，第5次在明确收到客户端cancel后取消；派发3个子任务，随后请求存在官方HTTP200，但缺正文/业务终态，不能据此认定子任务成功或结果唯一回流。39次检查点Blob均ACK，无超时证据；87次TLS拒绝及控制面404/502独立保留，未确证为混用根因。当前源码及1.75.0发布说明再次确认：缺失Blob异步读取、原生检查点写出、非空本地历史增量同步及完整子模型参数链是尚未交付的feature gap，而非仅缺实机验收。下一步先建立合成父Task→客户端子请求→模拟官方业务终态→父结果唯一追加的失败判据；basic材料不足以重放具体现场失败，不据猜测改运行配置或功能代码。既定缺失内容恢复优先级及设计门禁不变；完整证据与复用教训见`docs/process.md`同名节，整链状态不提升。
- 界面截图续证（诊断完成，未修复）：用户截图明确三个子任务均`Stopped with error`，继续时官方选模界面出现`Conversation data missing / 19 missing blobs`；缺失标识前缀`7b22636f6e74`解码为`{"cont`。真实检查点投影的隔离Go overlay复现两条root为内联JSON（95/49字节、同前缀），按原生内容引用查找均缺失；既有本地回放对照通过、原生引用断言预期RED，证据`/tmp/byok-screenshot-probe.gckLUP/result.log`。因此阶段2B原生写出是已复现且与现场特征一致的用户可见阻塞，不仅是test/env gap。截图请求ID不在导出中，三个子任务具体错误、Git仓库识别失败与会话恢复错误是否同源仍待核实；不据此修改工作目录/证书或删除历史。应以原生消费者可解析全部root为写出修复验收标准，遵守对应设计门禁；不提升整体状态。详细更正与复用教训见`docs/process.md`截图续证节。
- 已完成前置切片 `mixed-parameter-snapshot`：Design Readiness=approved（仅系统 Design §19.4b C0-P1）；真实解析入口 low/high 的永久回归先退出1，再修复转绿。参数序列与 protobuf 未知字段保留，源/克隆/lookup/Task桥隔离、既有选择规则和日志摘要均有测试；相关三包测试/vet、定向 race 验收批次退出0。详细完成记录已转 `docs/process.md`；不代表完整 C1/C4 或客户端最终参数传通。
- 已完成前置切片 `mixed-native-read-fix`：系统 Design §19.3a C0-H1；已预取原生文本 root 的永久回归 RED→GREEN，HTTP BidiAppend→实际保存/编译/provider gateway→模拟模型输入接线通过。顺序/重复实例、root 优先、32字节内联兼容、部分缺失与解码失败完整会话保全均有回归；forwarder/prompt 两包测试、历史定向 race、vet 验收批次退出0。证据转 `docs/process.md` 最新续办条目，切片 delivery_status=verified-partial；后续文本/工具数组读取已完成，其余内容类型、异步 GetBlob、新检查点及增量同步仍未实现，不能标记完整 C2A 已完成。
- `mixed-native-codec-read`：owner=主会话，P0，规模=M；文本/工具输入切片已完成源码与隔离入口验收（系统 Design §19.3b，delivery_status=verified-partial），其余内容保持 pending。永久回归证明 text/tool-call/tool-result 进入 BidiAppend→真实编译器→模拟模型请求，大整数参数/结果、乱序结果及重复工具批次保留；不完整或无法表示的内容明确失败，入口不调用模型、不改原会话。独立复审发现并修复分组 ID 导致结果重排和重复批次合并，两项均 RED→GREEN、复审关闭；相关包 test、历史/批次 race、vet 全批退出0（`NATIVE_TOOLS_REVIEWED_VALIDATION_PASS`）。未支持 reasoning/image/file、isError=true、多模态工具结果或调用后的文本；不新增模型 schema、协议或持久化字段。下一实施项为 `mixed-history-hydration`：缺失 Blob 异步恢复到模型输入，取消/超时/失配保全；具体预算/状态合同尚待闭合，不能借本切片宣称已恢复无预取的官方历史。
- 本轮完成情况复核（2026-09-30，`mixed-completion-review`）：回读参数、原生导入、投影和入口测试，未确认新的业务代码缺陷；本轮仅补强永久测试，不新增业务实现。失败回归明确断言工具关联/未知字段/载荷失配、根引用/哈希/后段 plan/todo 的具体错误阶段；失败请求走真实 Connect HTTP BidiAppend，验证明确错误、不启动模型、原持久会话不变。修改后四个相关包完整 test、历史/投影/参数定向 race、四包 vet、gofmt、差异检查均通过（`MIXED_COMPLETION_FINAL_REVIEW_PASS`）；任务和过程记录最小同步后再做定向收口。已预取文本/工具输入与参数快照仍为已验证切片，整体保持 planned；缺失 Blob 读取、原生写出、增量及完整四组合参数链均未完成，不以本轮复核替代其实现或真实客户端验收。
- 独立检查点合同承接（`mixed-design-contract` 完成归档，不是 writer 完成）：owner=主会话，P0，规模=M，需求=PRD §17 CHECKPOINT/CONFLICT/BOUNDARY；Design=系统 §19.3c C0-W1 v1，Design Readiness=approved 仅限 W1，delivery_status=contract-ready。范围为文本/可无损完整工具批次→原生 CoreMessage/raw32/完整 Blob 图→既有 ACK 发布，冻结失败/并发/5秒写降级和读能力限定回滚；不改本地 replay/schema、凭据、部署或计划文件。已核实 plan/todo 引用、archive schema、客户端数字/结果类型限制和已发布状态不可撤回，不用这些未知整体阻塞 W1。验证与本轮证据见 `docs/process.md`“独立检查点写出与回滚合同”节。
- `mixed-red-regressions`：owner=主会话，P0，todo.status=done（仅原生根引用永久回归），两条/19条/重复实例的旧默认 writer 语义 RED 已固化，W1 独立路径 GREEN；详细证据归档 `docs/process.md`。参数和已预取读取回归保留；缺失 Blob 主动读取、增量及完整父子链各自仍 pending，不随此索引完成。
- 本轮 W1 切片 `mixed-checkpoint-w1-codec`：owner=主会话，P0，规模=M，todo.status=done（独立切片），Design Readiness=approved（仅系统 §19.3c），源码 delivery_status=implemented-not-wired、模拟投影/双读/HTTP ACK 路径 delivery_status=verified-partial。原生正文/raw32、2/19条与重复实例、完整工具关联和未裁剪结果、域外失败保全及全 ACK 才发布均由主控验收；初次交付漏样本、工具结果裁剪、错误标记测试层级和身份归一化问题已拒收并纠正。隔离 HOME 下两包 test、资源受限定向 race、两包 vet 退出0；原始证据 `/tmp/mixed-w1-main.yakIpl/{packages-test.log,race-bounded.log,vet.log}`。默认 `service.go` 仍调用 `ProjectCheckpointProjection`，未全局切换/发布，完整 C2B 保持 pending；具体命令及证据边界已归档 `docs/process.md`。
- `mixed-checkpoint-domain-probe`：owner=主会话，P0，规模=S，todo.status=done（只读取证），需求=PRD §17 CHECKPOINT/CONFLICT/BOUNDARY，设计=系统 §19.3d（Design Readiness=not-ready）。范围仅 plan/todos 双读判别与压缩归档来源；委派只读、主控复核，无功能改动。主控合成探针确认合法旧 plan/todo 内联可恰为32字节，也找到真实 SHA-256 被 protobuf 接受为空对象；不能采用“解析成功即旧内联”。压缩实际投影移除集合可以由 Entries/既有保留算法重建，已退回“必须扩展持久字段”的无证据结论；实际模型摘要候选与移除集合并不等同。证据 `/tmp/mixed-structured-probe.2dpCD5/result.log`，完整归档见 `docs/process.md`。
- 已完成 `mixed-checkpoint-structured`：owner=主会话，P0，规模=M，todo.status=done（独立 C0-W2 切片），Design Readiness=approved（系统 §19.3e），读取接线及模拟协议 delivery_status=verified-partial，原生写侧仍 implemented-not-wired（默认入口未接）。用户明确批准的32字节歧义停止/新回滚读取边界已落实；真实 `importConversationState` 支持已校验 plan/todos 引用、旧非32内联及逐字段混合，新引用未知/损坏/缺失与空todo正文明确失败并保全。独立原生写侧将结构化 protobuf 正文加入完整 Blob 图，保留todos全部字段/int64/顺序/重复，Plans仍内联；默认 service/state_tools/schema/provider replay不改。测试任务固化读/写 RED；主控实现，独立复审发现全零Todo空引用丢实例后拒收，补永久 RED 并亲修，复审确认关闭；另纠正测试自身非法JSON快照及补混合编码覆盖。真实 HTTP 导入→持久化/编译→模拟模型的计划/待办提示、独立投影→SetBlob→保留一个todo正文到末次HTTP ACK→唯一终态均通过。主控最终 forwarder 全包 test、导入/原生/检查点定向 race、forwarder vet 退出0，`W2_PRIMARY_VALIDATION_PASS`；证据 `/tmp/mixed-structured-probe.2dpCD5/{read-red.log,write-red.log,empty-todo-red.log,w2-package.log,w2-race.log,w2-vet.log,structured-protocol.log}`，完整归档见 `docs/process.md`。未发布新格式、未验收真实产物或真实会话，不把 C0-W2 完成提升为 C2B 已完成。
- 已承接的 `mixed-checkpoint-compaction-contract` 历史取证阶段：owner=主会话，P0，规模=S/M；该阶段当时仅授权只读取证与连续尾段设计、Design Readiness=not-ready，以下范围/验收保留为历史记录。后续 §19.3g/h/i/j/k 已分别批准并实施，§19.3k 本轮验收见顶部；不再将以下旧调查范围作为当前未授权编码的摘要。依赖=已完成 W1/W2 与 §19.3d 压缩来源事实，需求=PRD §17 CHECKPOINT/CONFLICT/BOUNDARY。目标为闭合压缩会话的原生写出前置，不提升 C2B 状态；主控独占文档写入，独立只读核对 Go 压缩集合，主控核对客户端摘要标记及实际归档展开。范围为既有 projector/compaction/types/schema、公开客户端 bundle 和临时合成样本；不改功能代码/持久格式/默认入口，不读真实会话。验收须由现有算法验证单次/连续两次压缩的活动集合与新增移除集合，并由原生消费者断言顺序、重复实例和尾部排他性；取消/fork/预算裁剪分别核对，模型摘要输入不冒充投影移除集合。优先用现有 Entries/保留算法，不凭缺少显式区间新增持久字段。退出标准为可复核字段映射、有限合成证据与稳定 Design 锚点；承重反例成立则只登记 fact/design gap，需新业务语义时提交聚焦决策。预计仅改已有 task/process/Design，临时探针不进入仓库；只读取证无运行回滚，未批准合同前仍不实施压缩 writer。
- W2 本次收尾复验：上述五个结构化读/写/失败/HTTP ACK 测试重新通过（0.637s），forwarder vet 退出0，`W2_CLOSEOUT_TEST_VET_PASS`；任务/过程/Design 已同步当前读取事实和回滚边界。本次未改 Go 源码，不重复无关套件；证据 `/tmp/mixed-structured-probe.2dpCD5/{w2-closeout-test.log,w2-closeout-vet.log}`。
- 压缩取证结果（系统 Design §19.3f，非实现）：主控实际 Go overlay 得到稀疏活动序列 `[8,3,6,7]`，同轮摘要后工具追加又使其变为 `[8,3,9,10]`；实际客户端 DIu 对“移除集合归档”候选恢复为 `[1,2,4,5,3,6,7]`，连续两次同样乱序，数量/成员完整不能代替保序。纠正只读报告把 checkpoint 全量条目当原生归档的说法，拒收直接按集合实现；正文/存储/serde替身边界见过程记录。连续前缀/后缀候选样本可保序，但会改变模型输入保留政策且预算/取消/fork/回读仍待设计；用户已选择 `continuous_tail_design`，允许按“摘要+连续尾段”继续设计、核验预算与失败保全，方向决策关闭，具体合同未闭合前仍不编码/默认启用。证据 `/tmp/mixed-structured-probe.2dpCD5/{compaction-mapping.log,compaction-native-order.log,compaction-native-fragments.log}`；真实函数/探针整批退出0，`COMPACTION_PRIMARY_COUNTEREXAMPLE_AND_SCOPE_PASS`。现有 Entries 无需因本反例自动新增字段，默认入口/压缩代码未改，整体状态不提升。
- 后续依赖：按新计划 `mixed-checkpoint-codec` → `mixed-history-hydration` → `mixed-history-reconciliation` → `mixed-subagent-contract` → `mixed-integration-delivery`；旧会话恢复条件随历史链验证。W1/W2 独立编码与定向确认已验收，压缩、其它内容与全局启用仍由对应数据域合同和读取/回滚回归约束。尚未满足设计门禁的实现保持 pending，新增持久化/真实会话操作/官方正文改写另行确认。
- 本轮 `mixed-completed-slices-review`：owner=主会话，P0，规模=S/M，todo.status=done（仅已批准 C0-W1/W2 的完成情况复审）；系统 Design §19.3c/e、PRD §17 CHECKPOINT/CONFLICT/BOUNDARY，默认写侧仍 implemented-not-wired，生产预取读取/隔离协议仍 verified-partial。主控确认两项代码缺陷并先永久语义 RED 后修复：引用 Todo 非空 wire 可解为全零对象，现解码后检查语义空值且保留旧非32内联兼容；分组 assistant 的结果 override 会误改其他工具名称/参数，现只恢复匹配 ID 的调用参数，失配名称明确失败。另纠正原结构化失败 HTTP 证据声明过宽，新增真实 Connect HTTP BidiAppend 的缺失 plan/todo、歧义旧32字节 plan、默认字段全零 todo 四分支，均验证具体错误、不启动模型、不改已存会话。范围实际为 projector.go、imported_blobs.go、既有两测试及 task/process/Design；无新格式/依赖/配置，不扩展压缩或默认切换。最后源码修改后两包完整 test（18.377s/0.369s）、原生/检查点/导入/结构化定向 race（6.209s）、两包 vet、gofmt 和 diff 检查整批退出0，`COMPLETED_SLICES_REVIEW_PRIMARY_VALIDATION_PASS`；证据 `/tmp/mixed-completion-review.VIrJFy/{empty-wire-red.log,empty-wire-green.log,grouped-tools-red.log,grouped-tools-green.log,structured-http-green.log,packages.log,race.log,vet.log}`。具体命令及剩余 feature/design/test/env gap 归档 `docs/process.md` 本轮复审节；未操作真实会话、部署、重启、提交或推送，整体仍 planned。

### 模型启停与共享入口默认公开（2026-09-24；verified-partial）

- 已确认：模型停用影响 Cursor 等全部既有调用入口；模型默认启用。所有启用模型在共享入口默认按模型列表名称公开，允许单独改公开名或取消公开；冲突名称仅冲突项自动加稳定后缀。产品条款已同步工作决策基线 §10.10；设计锚点为系统 Design §14.11.3a，用户已确认最小方案。
- 初始现实校准：旧模型无启用状态，Gateway 仅显式映射，公开 ID 禁空白且最多 32 条；Cursor 目录、选模、fallback 与 Gateway 均需接线。没有读取真实用户配置。
- [completed] `design-approval`：用户确认全入口停用、重名后缀和最小实施方案；设计合同记录旧映射保留、默认公开与 opt-out、含空白与超过 32、fallback 忽略禁用成员以及回退边界。
- [completed] `implementation-and-isolated-verification`：实现旧配置缺省启用、模型列表/编辑启停、Cursor/CLI 目录和旧 ID 运行时禁用、fallback 跳过停用渠道、Gateway 默认公开和显式不公开/改名。主会话复核并修复前端重名后缀抢占其他默认名、Go 超长自定义公开名静默截断两项问题（均先有失败回归，再修复）。隔离 HOME 和固定 Go 缓存下，修正回归后六个相关包最终测试全部通过；六包 vet、前端投影测试、production build、`git diff --check` 通过。合成内存数据浏览器检查了 3 模型时只列 2 个启用模型、同名加后缀、取消公开保留偏好和模型列表启停草稿；未调用保存桥接或真实上游。前端预览服务已停止，不改真实配置/服务、不 commit/push。
- [pending] `runtime-acceptance`（test/env gap）：在后续独立窗口使用真实 Wails 配置保存/重载和 Cursor/OpenAI 客户端验证公开名称、停用旧 ID 及实际调用；本轮不部署/重启，不能把合成内存页面或包级测试当作真实客户端验收。当前整体 `verified-partial`。

### 本机日志异常分诊与检查点过早超时修复（2026-09-21；verified-partial）

- 授权与边界：用户要求主控主持并安排独立调查，仅处理当前已证实异常的最小可回退修复。不开新功能，不新增依赖/抽象/兼容层，不改真实配置、账号、证书、日志数据，不部署/重启，不 commit/push；保留策略、额度、上游恢复行为变更须另行确认。
- 固定取证窗口：主会话 `20260911T101629.967688000Z-94cff1bba964`，最新诊断分片从 `2026-09-21T17:42:46.704664Z` 至 `2026-09-22T03:58:54.477331Z`（UTC），sequence ≤ 9452300；9470 条记录，294 error、9176 warning，不据异常分片计算全量失败率。
- [completed] `log-triage-20260921`（主控汇总，三个独立调查）：检查点 230 timeout/230 skip/602 unmatched；模型明确 final 为 2 failed/1 partial，另有取消和终态缺失，不重复累加各层事件；普通日志配额已满，diagnostics 仍写入；Dashboard 本地 502 与 provider HTTP 502 分开归因。
- [completed] `checkpoint-red-20260921`：历史完整 trace 第 41937–42028 行显示新写入约 270ms/不足 1ms 即 timeout。通过真实 queue A→ACK 发布→queue B→投递 A 旧 timer 的隔离回归，稳定失败 `stale timer skipped B pending=false writes=0`。已确认令牌在 clear/delete 后被重用，不能据此认定所有现场 timeout 同源。
- [completed] `checkpoint-fix-20260921`（P1，S，依赖上述 RED）：`ActiveStream.NextTimerToken` 在既有锁内递增，`TimerTokens[key]` 使用该标识；clear 继续删除键，不留永久记录，也不改变 5 秒超时和 ACK/降级语义。新增回归证明旧事件不清新检查点、ACK 可发布、当前有效超时仍生效。隔离 HOME、禁下载依赖下，forwarder 包测试通过（18.032s），检查点定向 race 通过（1.740s），`git diff --check` 通过。代码回退仅撤销本轮 diff。
- [completed] `log-closeout-20260921`：证据、统计更正及风险登记于 `docs/process.md` 同名节。模型最终失败与日志观测不足仍值得处理；TLS 对端进程、Dashboard 失败阶段和配额操作仅报告，无擅自配置/策略变更。
- [completed] `checkpoint-independent-review-20260921`：用户再次授权仅处理检查点过早超时、最多两个并行任务。本轮独立源码复审已实际完成且无阻塞发现，覆盖 stream 生命周期、map 重建、锁与共享 provider/shell/orphan timer 兼容；取代上一轮三次 503 导致的复审缺口。主控补充 `NextTimerToken` 不得随 map 重建而重置的行内注释，未改变运行逻辑。
- [completed] `checkpoint-reverify-20260921`：独立验证以临时 Go overlay 还原旧逻辑、保持工作区不变，目标回归预期失败 `stale timer skipped B pending=false writes=0`（退出 1，0.991s）；当前实现同一测试通过（0.447s），9 个检查点相关 race 用例通过（1.715s）。隔离 HOME、复用缓存、禁止下载依赖；主控已读取实际输出，未重跑无关全量检查。临时证据 `/tmp/ckpt-overlay.tw2xLv/{red,green,race}.stdout.txt`。
- [pending] `checkpoint-runtime-acceptance-20260921`（test/env gap）：尚未构建、替换或重启真实 Gateway；需另行确认部署窗口，观察同一请求中 dispatch→ACK/timeout，并确认无过早超时且正常超时仍降级。当前仅源码与隔离回归验证完成，整体 `verified-partial`。

### 1.72.2 模型切换 imported replay Blob 兼容修复（2026-09-11；verified-partial）

- 范围：用户提供 `/Users/yaogj/Downloads/logs 2`，要求定位同一 Agent 会话从模型 A 切换到高级模型后出现 `decode imported replay messages: invalid character ...` 的问题；只修复 replay 导入格式误判，不处理独立 provider 502，不部署、不重启、不 commit/push。
- [completed] `log-and-code-triage`：请求 `d97857ea-9374-4ad2-8f81-74c2133ac34e` 在约 7.77 MiB `run_request` 解码后 0.5ms 内进入 `dispatch_error` 并返回 500，未到 provider 调用；另外三个用户列出的请求 ID 不在本次导出中。Cursor 本机运行时代码确认 `rootPromptMessagesJson` 元素会作为 Blob ID 调用 `getBlob`，再反序列化为 `coreMessage`；网关原实现却直接交给 JSON 解码，因此随机 SHA-256 首字节被报告为 `>`、`h` 或其他非法字符。
- [completed] `minimal-fix`：仅当全部非空 `root_prompt_messages_json` 元素均为 32 字节 Blob 引用且存在 `turns` 回退数据时，跳过 JSON replay 分支并复用既有 Blob-aware turns 导入；混合/普通非 JSON 数据及缺少 turns 的 Blob 引用继续报错，避免静默丢失历史。
- [completed] `regression-and-verification`：新增 Blob root prompts→turns 回退、普通非法 replay 拒绝、无 turns 的 Blob replay 拒绝用例。目标回归在修复前稳定失败：`invalid character '\u008b' looking for beginning of value`；修复后目标四例通过，`go test ./internal/backend/forwarder -count=1` 与 `go vet ./internal/backend/forwarder` 通过，`git diff --check` 通过。
- [completed] `version-bump`：构建元数据（build/config.yml、darwin Info.plist/Info.dev.plist、windows info.json/wails_tools.nsh/wails.exe.manifest、linux nfpm.yaml）与 release-notes/releaselog 对齐 `1.72.2`；代码修复与版本元数据已提交并推送。
- [pending] `runtime-acceptance`：未安装或替换当前 Gateway，未在真实 Cursor 会话执行“模型 A 完成任务→切换高级模型分析”的桌面实机验收；交付状态为 `verified-partial`。独立的 `server_5xx status=502` 属于 provider/上游问题，本轮只报告、不修改。

### 1.72.1 OpenAI Responses 流式 [DONE] 兜底收口修复（2026-09-10；verified-partial）

- [completed] `responses-done-fallback`：`streamResponses` 的 `[DONE]` 兜底路径仿照 Chat 路径补发 `TurnFinished`（无工具普通成功默认 `stop`，已发工具完成保留空值交由 `effectiveFinishReason` 归一为 `tool_calls`）；`completeTool` 参数不完整改为返回 `StreamTruncatedError` fail-closed，不再静默跳过；`[DONE]` 兜底先复查全部 `tools` 累加器，任一参数未收口即按流截断 fail。正常 `response.completed` 终态路径与 Chat 路径行为不变。
- [completed] `regression-tests`：新增 `TestOpenAIResponsesDoneWithoutCompletedEmitsTurnFinished` 与 `TestOpenAIResponsesDoneWithIncompleteFunctionCallTruncates`；`go test ./internal/backend/agent/model/ -run 'TestOpenAIResponses' -count=1` 通过。
- [completed] `version-bump`：构建元数据（build/config.yml、darwin Info.plist/Info.dev.plist、windows info.json/wails_tools.nsh/wails.exe.manifest、linux nfpm.yaml）与 release-notes/releaselog 对齐 `1.72.1`。
- [pending] `runtime-evidence`：真实上游 Responses 截断/正常混合流实机验收待后续窗口。

### 1.71.2 日志增强与异常保留（2026-09-10；verified-partial）

- **本次复核更正**：此前“全部完成”证据不足；旧复核中的 manifest 准入返回值被忽略、异常预检查阻断轮转、队列无异常预留等问题已由本次回归复现并修复。以下历史构建记录不代表当前源码已重新打包；现有 `79ce4e99…` DMG **不包含本次复核修复**。
- [completed] `review-repair-storage`：manifest 真正拒绝超额写入，临时文件失败清理与计量失效重扫、关闭失败可查询且返回错误；app/event/payload 保留普通分区内既有 1 MiB 供元数据及原子替换使用。异常写满先回收封存分片、必要时封存自己的分片后再准入，保护其他写入器的活跃分片；超大单条不先删除历史。未知 schema/mode/身份 manifest 保留，已知 v1/v2 正常回收。
- [completed] `review-repair-queue`：保留单个 FIFO 和原 QueueSize，普通入队不得占用 `max(1, QueueSize/8)` 异常预留；队列丢弃总数保持原口径，异常队列丢弃另计入 DiagnosticDropped，排空/关闭后不丢计数；off 不启用预留。
- [completed] `review-repair-consumption`：跨全部输入路径统一排序使 trace 优先；按净化前事件的规范化摘要识别冲突，仅排除 `payload_ref`，不保存敏感原文。仅有异常分片（含身份缺失）通过现有 warning、报告和 GUI 总览提示材料不完整，不输出原始会话标识。
- [completed] `review-repair-checkpoint`：拒绝 ACK 只记录固定 `client rejected checkpoint blob` 类别，移除 blob key 与任意客户端错误正文；待确认 checkpoint 丢弃及业务终态行为不变。
- [completed] `review-verify`：隔离 HOME 下根模块 observability/logsink/logger/forwarder/client 定向测试、observability/logsink race、受影响包 vet；分析器 load/report/gui/analyze/project 定向测试与 vet、分析器 GUI 前端 production build 均通过。最终根模块再验证收口消息为 `FINAL_ROOT_REVIEW_PASS`。具体命令及限制见 `docs/process.md` 本次复核节。
- [pending] `review-runtime-and-artifact`：桌面桥接/浏览器交互与真实运行尚未验证；本次不重新打包、不部署、不重启。旧 DMG 不用作本次修复的验收证据；重新构建须另行安排。

- 已确认并实施：工作决策基线 §5.5 / LOG-ENH-1–4，设计锚点系统架构 §14.4 / DESIGN-LOG-ENHANCEMENT-20260910。异常纳入现有总额度 B，预留 `floor(B/8)`，不增加预算；GLM、checkpoint 恢复业务逻辑、证书信任、上游请求/重试/fallback 行为未改变。
- [completed] `logging-reality-check` / `quota-reality` / `logging-scope-sync`：完成生产、保留、消费和状态链现实校准，并同步 implement/inside/1/8 及淘汰边界。
- [completed] `log-consumption`：loader 识别 diagnostics 目录和直接文件；同一 dataset 仅以 `(app_session_id, sequence)` 合并副本，优先保留 full trace 的 `payload_ref`，真实冲突报错，旧身份缺失不猜测。安全字段贯通详情、查询和受限导出，v1/v2 缺失保持 unknown/not_recorded。
- [completed] `diagnostic-retention`：WARN/ERROR 副本写入 `logs/diagnostics/diagnostics-*.jsonl`；异常预留 D 与普通 B-D 共享协调。普通分区按过期受管日志→closed/full→（closed/basic 与旧 app 分片合并为一个按时间、同时间按路径排序的层级）回收，保护活跃 trace/app、未知/损坏 manifest、未知文件和 symlink；无法腾出空间时停止超额日志写入并报告，业务继续。
- [completed] `log-producers`：retrying 且明确继续恢复的 attempt 为 WARN，最终失败仍为 ERROR；checkpoint 增加 dispatch/ACK/timeout/cancel/unmatched 安全元数据，不记录 blob key 数组；`FetchUpstream` 增加实际失败阶段记录。human sink 和分析器双重白名单/脱敏，摘要上限 512 runes。
- [completed] `status-and-lifecycle`：应用日志读取配置后才落盘并进入普通预算；trace/payload、diagnostics、app 降级状态可查询并在两个设置入口显示。配置重载失败恢复旧预算；日志轮转按容量或期限触发，关闭与并发写入通过定向 race 验证。
- [completed] `verify-log-scope`：隔离 HOME 下根模块相关测试、observability/logger race、受影响包 vet；分析器 `./internal/...` test/vet；主前端配置投影和 production build、分析器 GUI build、`git diff --check` 均通过。一次 forwarder 全包测试暴露通用 `result` 白名单泄露，已改为专用 `checkpoint_result` 并重跑全包通过。
- [completed] `review-final-diff` / `fix-integration`：独立只读复核在批准范围内发现三处缺陷并已修复——普通分区回收把 closed/basic trace 与旧 app 分片合并为按时间（同时间按路径）排序的单一层级；诊断分区改为在共享预算锁内按磁盘实际用量准入，达到 D 时丢弃并报告 `diagnostic_reserve_exceeded`；manifest 写入纳入普通分区准入与计量。删除死代码 `diagnosticUsageBytes`，补齐对应回归测试；锁序保持 sink → budget → RotatingFile，无反转。
- [completed] `validate`：修复后于隔离 HOME 重跑 gofmt、`internal/observability|logger|logsink` 测试、observability/logsink race、forwarder 与 upstream 测试、受影响包 vet、分析器 `./internal/...` test/vet、前端配置投影和 `git diff --check`，全部退出 0。
- [completed] `build-macos-arm64`：修复后在隔离 HOME 下重跑 `task build`，重新归档 `bin/release/1.71.2/cursor-byok-1.71.2-macos-arm64.dmg`（24292111 bytes，SHA-256 `79ce4e99204567ad63b969e428b8ff87a765ed36f330e603536bfdf1a4256367`）；版本 `1.71.2`、arm64、adhoc 签名、DMG 与深度签名校验通过。此前 `988e92b9…` 的产物早于上述修复，已被本次重建取代。未安装/重启、未做 notarization 或其他平台构建，未 commit/push。
- [pending] `runtime-failure-evidence`：部署后的真实 checkpoint ACK/timeout、客户端 CA 具体信任来源、上游中断精确断点仍待新日志；不同请求后续成功不作为原失败恢复。当前未部署、未重启、未改真实日志/配置，未 commit/push。

### 1.71.1 下载日志异常诊断与最小修复（2026-09-09）

- 范围：用户要求主控安排取证、根因分析、review、验证及必要修复；读取 `/Users/yaogj/Downloads/logs` 六份 app 日志和两个 trace 会话，对照 `5926cc4`。不改真实模型/账号/CA/代理配置，不重启或部署，不 commit/push；未启动产品级自动恢复能力。
- [completed] `log-triage`：旧版 1.71.0 当前样本 848 事件，新版 1.71.1 为 183889 事件；序号连续，JSON 解析无错误。新版 183 个唯一模型终态为 171 succeeded、8 failed、3 partial、1 canceled；`gpt-6-astra-211` 是 7 失败加 1 取消，不能表述成 8 次故障。
- [completed] `root-cause`：5 次 500 的上游摘要为 Codex TLS handshake EOF；1 次 503 为 auth_unavailable 并附 198.18.0.49 连接超时。六次均已有两次 HTTP attempt，候选耗尽；三条 Grok 流同时 unexpected_eof 支持共享链路中断，但具体网络节点未知。另有 1403 次客户端 CA 握手拒绝、默认模型 48 次本地 502、插件/MCP 本地 404、遥测 Batch 缺路由。
- [completed] `managed-skills-fix`：Host 实际入口先复现未登录 GetManagedSkills fallback 在 proto/JSON Content-Type 下都返回 502；只补 `newProtoMessage` 的现有 `GetManagedSkillsResponse` 类型注册，两例转为 200、protobuf 可解码且 skills 为空。生产改动 2 行、既有测试增加 40 行；JSON 入站使用合法 `{}` 正文，保留其他控制面与身份语义。
- [completed] `review-verify`：独立只读 review 未发现具体缺陷；主控复核 diff、原始日志统计、RED/GREEN，并运行相关两个包的定向契约测试与 vet，均通过。修正“gzip 已完全排除”“确定共用物理连接”“默认接口耗时证明上游成功”等过强诊断，详见 `docs/process.md` 最新节。
- [completed] `closeout`：分析与源码最小修复完成；交付状态 `verified-partial`，真实现场、上游服务和证书尚未验收。下一步为失败渠道出站/DNS/账号取证、Grok 同时断流关联及默认接口脱敏错误阶段取证；404 的回源/空响应策略属于待确认建议，不擅自实施。
- 恢复规则：本轮执行及 review 未发生服务中断，无需退避重试；若发生则在原 ID 按 20/40/80/160/320 秒最多五次恢复，持续失败暂停。测试环境的首次依赖缓存路径缺失已修正，不属于执行服务中断。

### 1.71.0 对话连接回归取证（2026-09-08；日志 UTC 日期 09-09）

- 范围：分析用户提供的 `/Users/yaogj/Downloads/logs`、本机应用和 Cursor 日志，对照 `4e4f2f1`（1.61.1）与 `818e293`（1.71.0）；保留用户已回退的实例，不改账号、证书、配置或服务。
- [completed] `connection-log-triage`：下载样本 841 条事件，56 次后端 `bidi_append` 完成全部为 502；7 次已结束 `run_sse` 均约 60 秒后 canceled。本机 1.71.0 会话有同型 8 次 502，未见模型调用事件；回退 1.61.1 的读取快照已有 226 次 BidiAppend 200，较早快照有 6 次 provider request/response 和 521 条回复 chunk。
- [completed] `connection-wire-probe`：继续分析时使用 `/tmp/gateway-wire-probe.d2P9ex` 的 Go overlay 与隔离 HOME，在原始 AgentRouteAction 上复现 gzip Protobuf / JSON 解码失败、502 与 RunSSE 等待；四种身份/选模×三种编码共 12 例，原源码 8 失败、4 通过。临时修正传入 Content-Encoding 并区分 JSON/Protobuf 后 12 例通过，转发 body/encoding 保持不变，相关分流与 Host 定向契约测试通过。不是实际官方/模型端到端验证。
- [completed] `connection-root-cause-and-fix`（源码与隔离验证）：按批准计划修复 agent_action.go/agent_route.go 的 Content-Encoding 接线和 protobuf/JSON 解码；原始请求与分流规则不变。既有测试固化 12 组合、Connect 真解码、损坏/不支持编码及 Host gzip→模拟 provider 回复。最终两个包测试、定向 race、vet 通过；真实 Cursor 实机未执行，整体仍为 verified-partial。
- 执行结果：`wire-regression` completed（分流 gzip/JSON RED；Host 普通请求成功、gzip 502）；`fix-wire-decoding` completed；`verify-and-record` completed；`runtime-acceptance` pending（需另行确认窗口）。独立 Spec 复审未发现生产缺陷；Standards 复审发现 Host 测试超时后接收协程收尾不可靠，主控移除不必要协程并检查 stream.Err，复审确认关闭，随后重跑全部计划内验证通过。
- 中断恢复：Host 测试任务两次 provider_terminal/status=not_recorded，均未返回可恢复 ID，但已写入测试；实际等待 20 秒、40 秒后基于同一工作区保留改动继续剩余任务，第 2 次重试成功，未用到 80/160/320 秒。有 ID 的实现与复审沿原 ID 继续；没有持续失败或暗中跳过恢复。未改真实运行实例、未打包/安装、未 commit/push。
- 最终收口证据：测试接收逻辑清理后，两个相关包完整测试、`AgentRoute|GatewayDuo` 定向 race、vet 再次退出 0；日志为 `/tmp/gateway-wire-closeout-{test,race,vet}.log`，命令及证据边界见 `docs/process.md` 最新修复收口节。
- 真实验收状态：双渠道对话仍属阻塞回归，继续保留用户已回退实例。上线前需确认官方、Auto、官方身份下 BYOK 以及后续工具/取消均正常，真实 502 消失且有首段回复；证书告警独立排查。详细实验命令、证据与建议见 `docs/process.md`。

### gateway-duo 合并（2026-09-08）

- 工作包：`gateway-duo-merge-20260908`；`DESIGN_READINESS=approved`，`DELIVERY_STATUS=verified-partial`。用户已批准实施并要求主控安排最多两个并发执行任务、独立 review、验证与修复；源码移植、接线和隔离验证已收口，真实 Cursor 验收待完成。
- 基线：目标 `4e4f2f176efee5b1f094b3b9ccd6f07182480375`，来源 `18ef0e219d7875fa2012d23b9774562ea8d7960c`，共同祖先 `334f538bedab3a27ce82e4c7ef772e2553c40be2`。仅功能移植，版本文件不变，不 commit/push，不替换真实代理实例。
- 需求：工作决策基线 §10.17；设计：系统架构 §18「gateway-duo 合并」D1–D4。完整链路：保留/注入身份 → 标注来源的目录 → 按模型与身份分流 → 本地现有 provider 管线或官方透传 → 同 request_id 流与后续消息返回。
- [completed] `record-dual-contract`：固化选模、身份、默认与 `[官方]`/`[BYOK]` 显示契约；不增加配置/UI/账号系统。
- [completed] `merge-dual-routing`：D1/D2/D4；协议选模/运行消息识别、请求级记忆、auth DB、MITM、官方转发、OAuth 分流及 Host 接线；身份×模型×消息、先流后上行与取消由隔离测试覆盖。复审修复路由存储跨配置重建分裂，Host 生命周期共用存储；OAuth local/upstream 两模式都接入同一身份分流处理器。
- [completed] `merge-labeled-catalog`：D3；目录合并与同 ID 本地优先、身份默认、失败不推荐本地默认、来源名称及 CLI 占位。纯本地目录同样标 `[BYOK]`，保留模型 ID 和 `cursor-byok-local`；目录及 Host 契约测试通过。
- [completed] `verify-close-merge`（代码与隔离验证）：完成 Spec/质量只读 review、缺陷修复与复审。OAuth 最终接线后 `go test -count=1 -timeout=5m ./internal/...`、backend/cursor/mitm/upstream/protocol 五包 race、`go vet ./internal/backend/... ./internal/cursor ./internal/mitm` 及 `git diff --check` 均退出 0。测试统一隔离 HOME，完整命令和日志见 `docs/process.md`。
- [pending] `real-cursor-acceptance`（test/env gap）：工作决策基线 §10.17 / 设计 D1–D4；在后续获准的实机窗口验证保留真实登录、桌面/CLI 来源显示、显式本地/官方及 Auto 对话、真实 OAuth 刷新、失败不跨渠道。当前无发布/替换实例授权，模拟官方服务不替代真实验收。
- 执行恢复：每个中断任务在原 ID 上按 20/40/80/160/320 秒最多恢复五次；持续失败停止等待用户调整。本轮目录任务中断后等待 20 秒，从已有上下文恢复成功，未发生持续无法恢复；收尾复审未中断。
- 测试隔离事件：早期后端测试构造 Host 触发真实用户目录过期 debug 清理，日志报告删除 8 个文件；已告知用户，没有原始内容不能恢复。测试 helper 已加临时 HOME，后续所有 Go 验证均隔离。复用教训记录于 `docs/process.md`。
- 回退：仅撤销本次 diff，不整树 reset，不覆盖用户后续修改或新登录身份；旧版本会重新注入本地身份的风险保留。阶段结果与命令证据收口到 `docs/process.md`。

### 重开确认、订阅状态与模型代理回归修复（2026-09-08）

- 授权：用户要求修复三项缺陷，后明确主控安排独立执行、review 和验证；服务中断按 20/40/80/160/320 秒在原上下文最多重试五次，持续失败暂停。两项复审启动 503、浏览器启动连接中断均无 ID；等待 20 秒后各首次重试成功，后续沿同一 ID 收集结果，未用到后四次重试。
- 已确认退出语义：退出暂停服务且保留 Cursor 接入配置；用户接受暂停期间代理不可用，显式停止清理仍保留 owner 边界。需求锚点为工作决策基线 §10.14，设计为系统架构 §6.0、§5.1、§14.19。
- [completed] `restart`（隔离验证）：退出不再清设置和 CA 环境；新实例构造真实隔离 backend host，断言免确认、backend/proxy 运行、新 owner 接管及接管后显式停止能清配置；首次/真变更确认和所有权保护仍通过。CA/账号注入/真实 Cursor 用替身，不当作桌面实机证据。
- [completed] `accounts`（组件及隔离浏览器验证）：active 与 ready/auth_required/quota 状态独立；刷新失败可再点击，错误保留后成功清除；激活后列表/页脚一致，旧 provider 响应不覆盖新列表。camelCase 为正式 DTO，PascalCase 仅兼容性覆盖，不当作已证实根因。
- [blocked] `proxy`（原场景未复现）：模型列表刷新凭据漏传代理已修复；真实 TestModelAdapter 入口通过假 CONNECT/TLS 完成刷新→推理→success，模型代理两个目标 host 命中且 env 代理零命中。用户真实 7890 测速失败仍待原始错误/受控实机诊断，不能用模型列表修复替代该验收。
- [completed] `verify`：独立 Spec/Standards review，无新增阻塞生产缺陷；主控补足新 owner/服务运行/不清 CA 的断言，并修复构建扫描将测试示例账号收进翻译资源的问题（RED/GREEN）。最终五个相关 Go 包完整测试及 vet、app Tray/AutoStart、十项前端测试、配置投影、54 调用点日志契约、production build 与发布 catalog 测试数据排除断言通过。命令/告警详见 `docs/process.md`。
- 状态：`verified-partial`。未打包安装、未验证真实 Wails/系统 CA/真实 7890，未停止或重启真实服务，未 commit/push。历史自动重调度仍缺 typed Cursor 证据，ACP 仍缺真实客户端，不擅自解锁。
- 测试隔离事件：早期复现曾调用真实 launchctl unsetenv NODE_EXTRA_CA_CERTS（执行方报告）；已补替身。主控只读确认当前 unset，清除前值无证据，不自动恢复。临时浏览器/Vite 已清理；复用教训与事件边界详见过程记录。

### 模型导入、全部测试与分层代理（2026-09-08）

- 授权：用户确认访谈结果及计划后选择 Build；实现与本轮定向验证已收口，交付 `verified-partial`（真实 Wails 文件对话框及外部代理实机验收未完成）。
- 需求锚点：工作决策基线 §10.14「模型导入导出与全部测试」「分层出站代理」；设计锚点：系统架构 §14.19 `DESIGN-MODEL-IMPORT-PROXY-001`。
- 范围：运行中可用的模型专用 YAML 导入→合并草稿→模型分区保存；全量物理模型测试；默认关闭的全局/模型自定义代理→真实出站请求。沿用现有保存、测试和网络层。
- [completed] `record-contracts`：同步用户已确认需求和设计；保留历史任务及工作区既有版本/发布/翻译变更。
- [completed] `fix-model-import`：只读 YAML 提取后复用 `NormalizeModelAdapterDrafts` 恢复 yaml 不序列化的派生 ID，跨模型引用校验延至合并后；同身份/唯一同名更新并映射导入 fallback 引用，保留当前未命中模型及引用。失败/取消不改草稿，导入对话框阶段即防重复，保存仍走模型分区。真实导出→读回 ID、部分 alias、前端合并/保存投影回归通过。
- [completed] `wire-test-all`：按钮接全部草稿快照，沿用并发 10、逐项结果与超时；停止后续调度、等待在途结束，逻辑 alias/空列表明确提示。浏览器仅显示 1 个搜索结果时实际批次仍处理 2 个模拟模型，两个本地校验错误分别展示，模型数保持 2。
- [completed] `wire-layered-proxy`：`outboundProxy` 配置、设置/编辑 UI、分区保存、请求级覆盖、全局热更新、推理/测试/发现/fallback 与共用网络层接线；修复候选请求在 liveness/retry 替换 context 时丢失模型代理。已保存全局使用响应式独立快照，保留设置草稿/仅模型重载时也更新真实已保存代理，旧测试结果正确标记需重测。
- [completed] `verify-and-document`：九个相关 Go 包完整测试通过；最终导入修正后 config/client/bridge 再验证通过。`node frontend/scripts/test-config-projection.mjs`、`node frontend/scripts/test-client-api-logging.mjs`（54 call sites）、`npm run build --prefix frontend`、`git diff --check` 通过。浏览器验证开关、草稿、非法代理提示、全量调度及关闭保留地址；使用合成内存数据，无桌面桥接或配置写入。详情与告警见 `docs/process.md`。
- 保留缺口：真实 Wails 文件选择器/保存桥接和外部 HTTP/HTTPS/SOCKS 实机未验证；本地 HTTP/SOCKS 代理与假上游已覆盖，不当作外部实机证据。未做完整仓库测试/race、打包部署或 macOS 低版本实测。
- 非目标：超时、SSL、Task 恢复、PAC 引擎、修改 OS/其他进程代理、打包部署、commit/push。既有服务/真实配置未改变；隔离浏览器预览已清理。
- 回退：未保存导入可重新加载；关闭模型/全局自定义代理恢复继承。代码仅回退本任务改动，保留既有工作及用户配置。

### 🎯 Active Work Package

**main-gateway-value-migration-20260907** (completed, verified-partial)
- 最新追加复审授权：用户要求“review 完成情况，如果发现问题请修复”。重新审查 `2fc04e7` 全部 diff 和未跟踪文件，确认并修复三类 Cursor 缺陷；前次最终全量/真实应用验证豁免保持，不部署、不重启、不提交。
- [completed] `review-followup-audit`：Spec `719d398e-ecab-441f-9479-1fbd52cdeee2` 与 Standards `b5a71c5c-b64b-45d2-ad49-6bd11a9a4b86` 只读复审；恢复/压缩、CLI、WebFetch、Shell/共享预算未报告新增具体缺陷。对两条建议核对基线后未采纳：不改变原有 Apply 的所有权转移语义，不在未知平台绕过退出保护直接写设置。
- [completed] `review-followup-fixes`（CURSOR-1）：隔离测试先复现跨实例/同原 owner 新值被旧快照回滚、过期计划覆盖、运行中 LastError 被事件清空、Inspect 排队。Restore 增加 owner 与旧值/目标值核对；ApplyPlanned 在同一锁内核对计划并写入，StartProxy 传递同一快照，CA 后不另建计划；读取 owner 错误和内层回滚错误对外可见。状态事件保留失败信息，Inspect 使用 TryLock。补 owner 写失败/二次回滚、外部设置与无关键保留、启动入口所有权冲突、部分成功事件与显式清错测试；修复复审未发现新具体缺陷。
- [completed] `review-followup-closeout`：修改后 `go test -count=1 -timeout=120s ./internal/cursor ./internal/client`、`go test -count=1 -timeout=90s ./internal/app -run 'Tray|AutoStart'`、`node frontend/scripts/test-config-projection.mjs`、`git diff --check` 均退出 0；macOS 版本链接 warning 保留。实际系统 CA/钥匙串、真实 Wails 事件投递、真实应用重启及最终整仓门禁未执行；隔离生命周期测试仍用设置/应用替身，不能据此称完整真实链验收。Windows/Linux 自动检测和设置切换仍未支持，不能将“手动退出后重试”提示当成该平台链路已实现。
- 前次实施授权与结果：用户在完成情况 review 后要求继续，允许省略最后验证。前次先修复 `review-r1`～`review-r4`，再推进原计划剩余功能；保留每切片必要定向回归，省略最后重复全量/race/build、打包及真实应用验收，未验证范围明确记录为 test-gap。当前源码不自动部署，既有进程不重启。
- Owner：orchestrator；Priority：P0/P1；Risk：high；Design Readiness：approved（行为合同与验收锚点：`docs/main_gateway_价值功能分析与迁移方案_20260907.md` §3～§4、§9～§13；执行编排：已批准 Cursor plan `价值功能迁移执行`）。
- 目标链路：provider overflow 有界恢复、CLI 本地模型目录与凭据隔离、Shell/Bash 全链兼容、WebFetch 直连 DNS 固定/代理兼容，以及 P1 共享规则和 Cursor 正常重启；交付状态从 `planned` 推进到证据支持的 `verified-partial` 或 `accepted`。
- 基线：`gateway@2fc04e7`；开工时仅迁移方案文档未跟踪，生产代码无既有修改。已安装 Gateway-byok 监听 `127.0.0.1:18080/18090` 且 `/healthz=ok`，Cursor 正在运行；`18091/9245` 未监听。测试使用合成凭据、临时目录和隔离端口，不替换现有进程。
- 非目标：Rust/Tauri 整树、P2 Antigravity/OAuth callback、全局 transport/安全框架、配置开关矩阵、强制终止 Cursor、提交或推送。既有 blocked 的 subagent runtime wiring 与 ACP 工作包不解阻。
- Subagent 中断规则：在原任务上按 20/40/80/160/320 秒最多恢复 5 次；仍失败则保存工作区和证据，停止后续修改等待人工调整。
- [completed] `stage-0-baseline`（S）：工作包和安全基线已登记。工具链为 Go 1.26.1、Node 25.6.1、npm 11.9.0、Task 3.53.1、Cursor Agent 2026.08.11；本机无 `wails3`。Gateway-byok PID 53552 继续监听 18080/18090 且 healthz=ok，18091/9245 未监听；未停止或替换既有进程。
- [completed] `stage-1a-overflow-classifier`（S）：可信 provider overflow 分类已接入 adapter；保持 HTTP/fallback 重试语义，排除普通错误/取消。
- [completed] `stage-1b-compaction-budget`（M）：比例 reserve、完整摘要请求预算、完整轮次裁剪及一次本地 fallback 已接线；本轮 Compaction 定向回归通过。
- [completed] `stage-1c-run-recovery`（M，verified-partial）：每 Run 一次恢复、当前调用输出门禁、旧事件隔离与 RunSSE 合成链已有实现；本轮修复普通 compiler/storage 错误被标成 overflow，使用 typed terminal code 并保留 usage_persistence_error；定向 overflow/compaction/handler 回归通过。真实 Cursor/BidiAppend 起始全链及最终 race 按最新授权省略。
- [completed] `stage-2-cli-routing`（M，verified-partial）：四路径共用 builder/policy；目录固定哨兵、optional baseUrl 未设置；新增 Codex/Grok 从目录 ID 到运行时凭据 resolver/合成 provider 的测试，保留官方端点与请求时解析。真实 CLI 最终验收省略，不再把合成链缺口与此前取消混为一谈。
- [completed] `stage-3-shell-alias`（M）：`CanonicalToolName` 在 known-tool/权限之前及 started/bridge/evidence/replay/truncation 边界统一四名称；工具目录仍仅 Shell，存量磁盘历史不重写；四名称与旧历史不重派发定向测试通过。
- [completed] `stage-4-webfetch-security`（M，verified-partial）：直连固定已验证 DNS 地址、redirect 逐跳代理选择；修复非公网 IPv6 漏检和 6to4/NAT64 错误改写拨号目标，补 HTTPS Host/SNI fixture。真实直连/SOCKS-only及最终重新代理探测省略。
- [completed] `p0-verification`（范围已调整）：主控完成 P0 diff 复核和逐切片定向回归，发现的三个反例均修复。最终全量/race/build 门禁按用户授权省略；不是完整 P0 发布验收。
- [completed] `stage-5-shared-rules`（M，verified-partial）：CLI 目录/运行已共享 manager/channel ID 事实源，没有为不存在的重复新增服务；新增静态/订阅/fallback/thinking/capability/旧 ID 一致性测试。工具预算提取到 `agent/toolresult`，迁移展示及历史回放薄调用层，保留 Shell 分字段、图片回放省略、资源结构与 edit 错误差异；冻结样本和 UTF-8/幂等定向测试通过。
- [completed] `stage-6-cursor-restart`（M，verified-partial）：macOS 已识别 bundle 的一次确认、正常退出总时限、被改键快照与失败回退接入真实 StartProxy/Wails/UI；只取消辅助命令，不强杀 Cursor；启动等待实际命令结果、只发一次；并发 start 返回 busy。托盘显式启动进入主窗口同一确认流程；自动启动需确认时显示 LastError、保持原状态且不自动弹窗。重启路径账号注入在正常退出之后；回滚/重启失败可见，已有共享 backend/MITM 不停止。Windows/Linux 不虚报未运行，需改设置时提示手动处理。真实窗口/退出/启动验收省略。
- [completed] `final-review-fixes`（代码层）：Standards `37ce3f91-fc43-41bb-b3be-4b50e1931b7c` 与 Spec `050ba47b-b48e-40a2-92ef-18b451385821` 只读双轴复核；修复退出 helper 未受 context 约束、启动只 Start 误报成功、未知平台、重复启动排队、回滚失败不可见，以及托盘确认未接线和注入顺序；两轴复审报告无剩余具体 P0/P1。未将静态复审升级为真实运行验收。
- [completed] `runtime-doc-closeout`（S）：最后 client/app 托盘与启动顺序定向回归、前端配置投影及 diff 检查均通过，证据已归档 `docs/process.md`；所有本轮受管测试已结束。没有停止既有 Gateway/Cursor，因此未执行恢复/重启；未部署/commit/push，历史外部条件 blocked 工作包保持原样。
- [skipped-by-user] `final-validation`：最后根全量 test/race/build、打包、lint 及真实 CLI/Cursor/代理验收省略；代码实施完成不等于上线验收，交付状态为 `verified-partial`。
- [completed] `review-completion-current`：完成情况 review 及修复已执行；三个临时反例转为永久回归，历史失败证据保留在 `docs/process.md`。
  - [completed] `review-r1-ipv6-public`（P1；FETCH-1）：`fec0::1`、`::2`、`4000::1` 现被拒绝，固定公网/特殊用途判断用于所有目标边界。
  - [completed] `review-r2-ip-identity`（P1；FETCH-1）：仅 IPv4-mapped 等价 unmap；内嵌 IPv4 用于附加风险检查，6to4/NAT64 允许目标保持原 IPv6；拨号/Host/SNI 回归通过。
  - [completed] `review-r3-error-category`（P1；REC-3）：compiler/storage/usage 失败保留类别，真正 overflow 维持唯一非 retryable terminal；失败注入回归通过。
  - [completed] `review-r4-cli-evidence`（CLI-1，合成部分）：补实际 Codex/Grok resolver 和 fake HTTP 请求，目录不刷新凭据；真实 CLI 部分转入授权省略的 test-gap。
- 验收与回退：逐切片 RED→GREEN→REFACTOR；命令与场景按方案 §11，回退按 §10.3；fixture 不替代真实 CLI/Cursor/代理证据，任何数据完整性、真实凭据或共享服务所有权反例立即暂停相应工作包。

**upstream-review-99d527d-20260906** (in_progress, verified-partial)
- 同步边界已冻结：本地 `main` 在隔离 worktree 中快进到 `原上游 main@99d527d`，比较范围为 `543f618..99d527d`；不合并或改写 `gateway`，不 push。
- 迁移纪律：P0 只移植行为规格、失败用例和状态不变量；只有新增 Go P0 测试失败后，才允许实施对应的最小局部 P1。禁止复制、重写或 cherry-pick Rust 业务实现。
- 32 个非 merge 提交已按完整 diff 初分：
  - P0 行为测试候选：`b6fc732`/`aa47152`（OpenAI terminal/tool-call 一致性与 content filter 安全拒绝）、`24c41d0`/`0f564c0`/`c3951a4`（Grep/MCP 截断预算、终止性、准确提示）、`ab4d3ad`（稀疏 usage 字段累加不擦除）、`a42f84c`（跨模型调用复用 tool-call ID 不挂起或串联）、`fdae9c4`（context overflow→压缩→重试、摘要输入边界及恢复不变量）。
  - Gateway 已有等价能力，仅做精确验证：`e87abac`（Rule 与 Blob/checkpoint 生命周期）、`924b5e5`（Cursor 配置/模型目录/本地路由）、`1734216`（请求覆盖、兼容路由、Commit Message）；静态存在不作为行为兼容证据。
  - Rust/Cursor/desktop/plugin/CI 专属，不移植：`86c3899`、`d7578bc`、`e4b5e13`、`e0f9bd6`、`49a38ca`、`8942287`、`3aae326`、`2428614`、`edcdd77`、`2f3bffd`、`0a8934b`、`4700d3a`、`8fbbcd5`、`2cb15b5`、`c379c31`、`20fdea8`、`7484bb9`、`03b25be`、`f1ab8c7`、`d8190fc`、`9637efd`；其中配置读取失败按架构差异记录，不误判为 Gateway 功能缺失。
- 与既有 `upstream-p0-p1-safe-port-20260830` 去重：已通过的 token anchor、终态竞态和 ReadImage 投影不重复实现；本轮优先补 OpenAI terminal 矩阵、跨模型调用 ID、稀疏 usage、截断结构与 over-limit 恢复链。
- 明确排除：Rust run engine、整套 Compaction、Task/subagent runtime、desktop、插件 UI 和 Cursor 专属 wire；Gateway 已有等价能力且 P0 回归通过时不改实现。
- [completed] `p0-openai-terminal`：新增 stop+tools、content_filter+tools、length+tools、tool_calls、空白/缺失 finish reason 的结束语义和事件序列；初始测试确认终态标签、过滤拒绝和 `[DONE]` fallback 缺口。
- [completed] `p0-tool-usage-gates`：新增跨模型调用复用 tool-call ID、稀疏 usage、空 tool arguments、UTF-8 截断、MCP 图片 MIME/base64/结构和 ListMcpResources 单位测试；ID 与 MCP 结构既有行为通过，稀疏 usage、空参数和资源提示初始失败。
- [pending] `p0-compaction-recovery`：既有 token anchor、append-only、fallback summary 与预算终止测试保持通过；provider context-overflow→压缩→重试的完整链仍与 `byok-recovery-hardening-20260903` 恢复合同交叉，本轮不以单个字符串解析测试冒充端到端兼容，也不先行改恢复主链。
- [completed] `p1-failed-only`：仅修复新 P0 证明的 OpenAI Chat terminal 收口、presence-aware usage、空参数 `{}` 规范化，以及 ListMcpResources 资源计数提示；未改 Rust/run engine/Compaction/Task/desktop。
- [completed] `verification-report`：`go test -count=1 ./internal/backend/agent/model ./internal/backend/agent/bridge/exec ./internal/backend/forwarder`、同范围 `go test -race -count=1`、`go vet` 与 `git diff --check` 均通过；中文报告明确区分 P0/P1 和 provider-overflow 全链缺口。

**byok-recovery-hardening-20260903** (in_progress)
- 冻结预算化恢复合同：Cursor 只见一个逻辑模型 / 一个 RunSSE；网关吸收上游 500/503；耗尽后至多一次 terminal，`IsRetryable=false`。
- 默认预算：全链 5 HTTP attempts、每渠道 2、累计退避 8s、建连 30s、首事件 600s、流空闲 240s、整呼 7200s；最多 1 primary + 4 candidates。`maxWaitSeconds` 只累计实际退避 sleep。
- HTTP 500/502/503/504/524、可恢复 transport、TLS handshake EOF、建连/首事件超时：同渠道最多 2 次，安全窗口内再切候选。429 遵守可容纳的 Retry-After，否则跳过等待并切换。401 只走凭据刷新/账号轮换。403/其他 4xx/529/父取消/证书校验/永久 DNS/请求构建/协议解析/provider terminal：快速失败。
- 安全门：任意 raw byte / 模型事件 / 副作用后禁止重试和切换。删除全局 `providerStreamIdleTimeout`，只保留模型级活性。单渠道计划仍注入 RecoverySettings + liveness。
- 排除：熔断、按供应商拆网络、partial-output continuation、OpenAI/Anthropic 跨协议混排。
- 保留未提交的原生图片生成改动，不 stash/reset。
- 2026-09-03/04 构建安装门禁已闭合：目标仓库 `workspace-gateway-native-fix` 的 `bin/macos-arm64.dmg` 校验有效；DMG 与 `/Applications/Gateway-byok.app` 均为 `1.56.0`、arm64，主二进制 SHA-256 同为 `001bc8db1b85fdeec7db82a7d5f92faf739f0690d093b4532f35eed94c87baf3`，应用签名校验通过。运行进程监听 `127.0.0.1:18080` / `127.0.0.1:18090`，`/healthz` 返回 `200 ok`；启动日志无配置归一化、panic 或 fatal 错误。
- 真实 Cursor 正常流量冒烟已闭合：同一 Cursor request 只观察到 1 次 RunSSE 入站/转发，内部多个 model call 均成功，未产生 terminal provider error。结构化事件已包含 failure/action、链级及渠道级 attempt/wait、安全门和最终动作字段；对最新 trace 的敏感 key 与常见 Bearer/API key 值模式扫描均为 0。
- 已安装应用的本机 Gateway 受控故障验收已闭合：HTTP 500 与 503 场景均在主渠道恰好失败 2 次后切备用并成功；TLS 握手阶段 accept-then-close 场景在客户端表现为 transport reset，主渠道 2 次后切备用并成功；partial-output 场景只命中主渠道 1 次，发布 `PARTIAL-CANARY` 后以 `output_observed` 关闭安全门，未请求备用；预算耗尽场景按主渠道 500×2、备用 503×2 消费全链 4 attempts，SSE 流体只有 1 个 `provider_error` terminal。五条 trace 的恢复字段完整，临时 key、Authorization/正文类字段和 canary/成功正文命中均为 0。
- 临时在线配置已完整回滚：`config.yaml` SHA-256 与原始备份同为 `a324d89d9b6eaf30b387e85a51924a03f6c13bcef1e2df1cef194d3a022e9d37`，模型数回到 32，临时模型为 0，`18091` 与 `18180–18183` 均已释放；正常应用继续监听 `18080/18090`，`/healthz` 返回 200。
- 当前交付仍为 `verified-partial`：上述受控请求直接经过本机 Gateway，不等同于 Cursor UI/RunSSE 故障注入。仍待用真实 Cursor 单 Run/Agent 验证内部恢复不创建新生命周期、任意输出后不重放，以及预算耗尽时 Cursor 最多收到一次 terminal provider error。

**gateway-provider-stream-truncation-20260830** (in_progress, verified-partial)
- 已完成共享 Provider HTTP 流观测第一阶段：`provider_stream_finished` 可投影最终 HTTP attempt 的协议、编码/自动解压、连接复用、原始字节数、最后 SSE 事件元数据、typed close cause 和累计零字节恢复次数；response ID 仅保存短哈希，不落完整正文或凭据。
- 已完成 OpenAI Responses 与 Anthropic 终态收口：支持 Responses CRLF、多行 `data:`、最后事件后立即 EOF；`[DONE]`、`response.completed`、`message_stop` 成功，failed/cancelled/incomplete/显式 error 为协议终态，无合法 marker 的 EOF 保持 `StreamTruncatedError`。
- 已修复实测事故中 `response.completed` 后继续等待连接关闭的问题：Responses 在完成最终内容和工具投影后立即进入统一收尾，不再被终态后的 `unexpected_eof` 覆盖为 `stream_decode`；回归覆盖连接不关闭、终态后异常 EOF、工具与 turn 完成事件仅发布一次。独立的连续 HTTP 502 保持既有三次 attempt 边界，本轮不扩大重试，也不执行 Transport A/B。
- 已完成零 provider 字节且零 `ModelEvent` 的同渠道单次恢复；typed EOF、unexpected EOF、TCP reset、HTTP/2 stream reset/GOAWAY 在预算内最多新增一次请求。任意原始字节、模型事件、4xx、认证/配额、JSON 语法错误、取消、deadline 或明确协议终态均不重放。
- 既有纯文本 checkpoint continuation 保持默认关闭、每 turn 一次及工具/checkpoint/pending interaction/subagent/Gateway 路径禁用；本轮只增加“非瞬时截断错误禁止续写”，未扩大部分输出恢复范围。
- 已增加默认关闭的 Provider-only Transport 单变量实验：环境变量 `CURSOR_BYOK_PROVIDER_TRANSPORT_PROFILE` 支持 `auto`（默认）、`http1`、`no_compression`、`fresh_connection`、`direct`；未知或组合值回退 `auto`。`direct` 只绕过显式 HTTP/SOCKS 代理，不能绕过操作系统 TUN。
- 验证：`go test -count=1 ./internal/netproxy ./internal/backend/...`、`go vet ./internal/...` 与 `git diff --check` 通过。额外的 `go test -count=1 ./internal/...` 中，受影响包均通过，但完整命令被两个外部 CLI smoke 阻断：Codex 临时插件目录清理竞态，以及本机 OpenCode 数据库缺少 `name` 列；未修改产品代码绕过环境问题。
- 待完成：按单变量实际运行并比较缺失终态率、零字节 reset 率与延迟；Cursor→Gateway 边界故障注入；确认无重复工具副作用后再评估是否扩大纯文本 continuation。HTTP/1.1 不作为默认修复，full/provider 日志采样后必须降级。

**subagent-readonly-reschedule-20260830** (blocked, foundation-partial)
- 真实 Cursor fixture 核查结论：当前生产链没有可稳定关联 parent/run/child/attempt/terminal 的 typed failure producer，也没有消费完整证据并驱动 relaunch 的 consumer；禁止按时间窗口或错误文本推断，runtime relaunch 必须保持 blocked。
- 已冻结未来兼容边界：顶层 `subagentReschedule.enabled` 默认关闭，旧配置缺失关闭；首版仅 readonly Task，总计最多 3 attempts。Settings 固定禁用，前端保存强制 `false`，当前配置不触发自动重调度。
- [completed] `config-contract`：正式配置类型、默认关闭和旧配置兼容；显式 true 仅保留未来合同，不代表当前运行时消费。
- [completed] `attempt-ledger-foundation`：`attempts.json` 版本化 ledger、原子写入/读取及 attempt 身份基础已落地；不等于存在可靠触发证据或在线 relaunch。
- [completed] `policy-foundation`：readonly-only、最多 3 attempts、typed evidence fail-closed 的策略基础与回归已落地；无稳定 typed 关联时结论只能是 suppressed/blocked。
- [completed] `settings-design`：Settings 禁用占位、默认 false 投影及四状态机、重启、回滚和费用边界文档。
- [blocked] `runtime-wiring`：生产 settings source 与在线 relaunch 不接线；等待稳定 typed producer/consumer 合同成立后另行实施。
- [blocked] `typed-fixture`：等待真实 Cursor 提供可稳定关联的 typed failure fixture，覆盖错误、取消、断连、重启与 `resume_agent_id`。
- [pending] `online-relaunch`：只有 typed fixture 解阻并证明 parent 单次结果、attempt 独立 usage/费用后才能进入；当前不得声称解决。

**upstream-p0-p1-safe-port-20260830** (completed, verified)
- 范围保持隔离：仅在现有 Go/Wails 架构内移植行为规格与回归测试，未引入 Rust/Tauri、SQLite、会话架构迁移、WebFetch 全文缓存或观测批处理。
- [completed] `token-anchor`：自动压缩锚点改为最近一次成功 Provider 调用的 `InputTokens + CacheReadTokens + CacheWriteTokens`，不含输出 token、不跨调用累计；覆盖大输出、缓存读写、后续调用覆盖和 partial usage 场景。
- [completed] `ttfr`：保留网络首字节、首模型事件和最后有效内容的既有语义，独立记录首个有效文本、思考或结构有效工具事件时间，并投影 `first_effective_content_at` / `ttfr_ms` 到脱敏观测链路。
- [completed] `tool-sse-regression`：未知/已移除工具回归覆盖 started、失败结果、completed 和 checkpoint 闭环；终态竞态测试发现并修复 `Cancel` / `Fail` 可覆盖既有终态及重复发布 End 的缺陷，late cancel 在写入 metadata/stats 前短路。未为未知工具引入空 `ToolCall` 持久化。
- [completed] `verification`：独立审查后修复上述终态缺陷；`go test -count=1 ./internal/backend/agent/model ./internal/backend/forwarder`、`go test -race -count=1 ./internal/backend/forwarder`、`go vet ./internal/backend/agent/model ./internal/backend/forwarder`、日志分析器 sanitize 测试和 `git diff --check` 通过；未 commit、未 push。

### ⏸️ 暂停工作包

**multi-client-acp-phase5-20260826** (blocked)
- 状态：等待真实 ACP Client/编辑器到位
- 风险：high
- 条件：提供能连接本地 stdio bridge 的真实 ACP Client/编辑器，或明确授权并提供其版本、启动方式和临时 HOME/workspace 验收边界

### ✅ 最近完成

**provider-history-sanitize-20260831** (completed, verified)
- 发送边界按目标来源身份判断 opaque 兼容性；跨身份剥离 opaque reasoning / Responses item 元数据，保留文本与工具链。
- HTTP 400 脱敏摘要进入诊断；最终编码请求体预检 32MiB，`request_build` 不重试、不 fallback。
- 复审修复 provider done origin 清零导致落盘丢失、tool flush 顺序和 safety suppression。
- 验证：`/opt/homebrew/bin/go test -count=1 ./internal/backend/agent/model ./internal/backend/agent/prompt ./internal/backend/forwarder`、同范围 `go vet`、`git diff --check` 通过；未 commit、未 push。

**upstream-v0.1.5-review-20260830** (completed, verified)
- 已核对正式版 `v0.1.5@b807608`、最新 `upstream/main@9120b90` 与此前基线 `76003a9`；正式版后的主线只删除 `server_backup/**`，没有新增核心运行时能力。
- 本地 `main@305b108` 与上游已分叉；隔离 worktree 的显式 merge 出现内容、修改/删除和目录迁移冲突，已按 Runbook `git merge --abort`。`main`、`gateway@534ffc0` 与工作树均未改变，无提交、无 push。
- 结论：P0 先加固现有 Rule 文件持久化；P1 独立补 managed Codex 缓存亲和；P1 在显式 opt-in 与隐私合同下设计 Rule 离线日志/镜像；P1/P2 仅增加官方/BYOK 展示分组。
- 已确认无需重复移植官方/BYOK 切换、双向子代理、普通 OpenAI/Anthropic cache、Provider 空闲超时、Codex/Grok 主链路、额度与账号轮换；拒绝整体移植 Deno 插件、Rust provider/router 和 conversation runtime。
- 上游性能、内存和缓存命中宣传缺少可复现 benchmark；完整审阅、最小移植单元和验证口径已写入 `docs/prd_cursor_byok_当前功能与上游差异.md` §16。

**macos-build-1.52.5-20260830** (completed, verified)
- 用户要求编译 Apple Silicon macOS 版本，版本号 `1.52.5`。
- 已将 `build/config.yml`、darwin Info.plist/Info.dev.plist、Windows/Linux 构建元数据、`release-notes.md` 与 `releaselog/1.52.5.md` 对齐到 `1.52.5`；保留构建前已有的工作树改动。
- 本版本包含共享 Provider 流截断第一阶段治理：OpenAI/Anthropic 终态收口、零输出安全恢复、最终 attempt 观测字段、`CURSOR_BYOK_PROVIDER_TRANSPORT_PROFILE` Transport 单变量实验。
- 首次尝试误用 Go 1.26.3 且缓存被清空，在 8GB 内存/swap 压力下大文件编译停滞；改用 Go 1.25.0 并加 `GOGC=20` 控制编译器内存后完成 `task build`，产物 `bin/release/1.52.5/cursor-byok-1.52.5-macos-arm64.dmg`（24,031,370 bytes）。
- 校验：应用短版本与 bundle 版本均为 `1.52.5`；二进制注入版本 `1.52.5`；最低 macOS `10.15.0`；Mach-O arm64；codesign 有效；`hdiutil verify` VALID；SHA-256 `b131348e7afd154dd05eae6f00968d971401d92f10b26efeb109ba49b2ee3153`；`SHA256SUMS` 校验通过。
- 未做 Developer ID 签名或 notarization；未构建 Intel 包，未发布 GitHub Release，未创建提交。

**access-ui-screenshot-feedback-20260830** (completed, verified-partial)
- 按截图精简 Codex/Grok 接入页：删除标题下的冗余说明，把“订阅授权”、账号数和操作说明合并到同一标题行，移除账号卡片底部重复的导入与设备码授权按钮，保留顶部入口和“清除全部”。
- Gateway“启动 Gateway”按钮仅在可点击时使用与保存按钮一致的主色高亮；禁用时保持默认弱化样式。
- 修复独立 Vite 预览空白页：平台检测缺少 Wails 后端时回退为非 Windows，避免顶层导入失败阻断 Vue 挂载；桌面后端能力在独立预览中仍不可用。
- 验证：前端配置投影门禁和生产构建通过；Playwright 在 `http://127.0.0.1:4173/#/access?client=codex` 确认页面可挂载并显示调整后的授权布局。独立 Vite 预览仍会因没有 Wails 后端产生 `/wails/runtime` 404 和业务调用错误，未做真实 Wails 桌面窗口点击。

**macos-build-1.52.4-20260829** (completed, verified)
- 用户要求汇总更新情况作为 git 提交说明（版本号 `1.52.4`）、提交并 push，然后编译 Apple Silicon macOS 版本。
- 已将 `build/config.yml`、darwin Info.plist/Info.dev.plist、Windows/Linux 构建元数据、`release-notes.md` 与 `releaselog/1.52.4.md` 对齐到 `1.52.4`；保留构建前已有的工作树改动。
- 本版本新增 Gateway 可用性测试（启动后自动本机 HTTP 探测 `/v1/models`，卡片展示入口状态、模型数量与延迟）、token 复制/轮换改用 Wails 原生剪贴板、极简使用引导；managed Codex 请求体白名单 fail-closed 剥离 `previous_response_id`，static OpenAI 保留原请求体。
- 使用 Go 1.25.0、`GOMAXPROCS=2` 和 `GOFLAGS=-p=1` 完成 `task build`，产物归档为 `bin/release/1.52.4/cursor-byok-1.52.4-macos-arm64.dmg`（24,015,566 bytes）。
- 校验：应用短版本与 bundle 版本均为 `1.52.4`；最低 macOS `10.15.0`；Mach-O arm64；codesign 有效（`codesign --verify --deep --strict` OK）；`hdiutil verify` VALID；SHA-256 `ba3321f551a74127dd760a9a40703e22492a5c6a93b5887eaf64ac41185c6a62`；`SHA256SUMS` 校验通过。
- 已提交并 push（提交 `9c4db4f`）；未做 Developer ID 签名或 notarization；未构建 Intel 包，未发布 GitHub Release。

**subscription-account-list-modal-fix-20260829** (completed, verified-partial)
- 修复 Codex/Grok 多账号列表在固定高度卡片中被裁切的问题：账号列表成为独立纵向滚动区，卡片标题和底部操作栏保持可见。
- 修复 sub2api 确认导入后选择弹窗未关闭的问题：成功路径不再调用受 `busy` 状态保护的手动关闭函数，而是直接重置并关闭弹窗状态。
- 验证：前端配置投影门禁覆盖滚动容器和成功关闭路径，生产构建与 `git diff --check` 通过；未做真实 Wails 窗口点击，未重新打包 DMG。

**macos-build-1.52.3-20260829** (completed, verified)
- 用户要求编译 Apple Silicon macOS 版本，版本号 `1.52.3`。
- 已将 `build/config.yml`、darwin Info.plist/Info.dev.plist、Windows/Linux 构建元数据、`release-notes.md` 与 `releaselog/1.52.3.md` 对齐到 `1.52.3`；保留构建前已有的工作树改动。
- 使用 Go 1.25.0、`GOMAXPROCS=2` 和 `GOFLAGS=-p=1` 完成 `task build`，产物归档为 `bin/release/1.52.3/cursor-byok-1.52.3-macos-arm64.dmg`（24,019,575 bytes）。
- 校验：应用短版本与 bundle 版本均为 `1.52.3`；最低 macOS `10.15.0`；Mach-O arm64；codesign 有效；`hdiutil verify` VALID；SHA-256 `1b63be249e0bafb6955d2deedf1e29d81d17309123b4597d489ddbcd9c11f635`；`SHA256SUMS` 校验通过。
- 本版本包含 Codex 多账户池、sub2api JSON 多选导入和逐账户用量刷新桥接修复。
- 未做 Developer ID 签名或 notarization；未构建 Intel 包，未发布 GitHub Release，未创建提交。

**codex-previous-response-stateless-boundary-20260829** (completed, verified)
- Managed Codex ChatGPT Responses 在请求体白名单边界一律剥离 `previous_response_id`，无法验证引用所属账号时 fail-closed；static OpenAI Responses 保持原请求体不变。
- 当前正常 Codex 请求发送完整 `input`，生产路径目前不生成 `RequestBodyOverride` / `previous_response_id`；回归覆盖 managed Codex 删除与 static Responses 保留，未创建提交。

**subscription-sub2api-import-20260829** (completed, verified-partial)
- 修复 Codex 单账户“刷新用量”调用了未绑定 Wails 方法的问题：桥接层补齐 `RefreshSubscriptionAccountUsage` 转发。
- Codex 与 Grok 接入页增加 sub2api JSON 导入入口；后端先按当前页面类型过滤 OAuth 账号，前端弹窗展示候选账号并允许多选后导入。Codex 仅接受 `openai/codex + oauth`，Grok 仅接受 `grok/xai/x.ai + oauth`，其他平台、认证类型或缺少 access/refresh token 的项目跳过。
- 导入只读取源文件并写入本应用私有凭据池；重复账号更新原账号，Codex/Grok 都不因后续导入抢占当前激活账号。
- 验证：订阅认证 Go 测试（包含用户提供 sub2api 文件的只读解析、provider 过滤、选择导入和源文件不变）、Wails bindings 生成、前端配置投影和生产构建通过；桥接包完整测试因大型生成文件编译超过两分钟后终止，未使用真实外部订阅请求，未做 Wails 窗口点击。

**codex-multi-account-rotation-20260829** (completed, verified-partial)
- Codex 已升级为兼容旧单账户文件的多账户池；模型配置仍只保存 `credentialSource=codex`，第一个账户自动激活，后续账户作为备用，重复导入更新原账户。
- 已实现逐账户激活、删除、双窗口用量、401 定向刷新和零输出明确配额错误下的幂等轮换；并发重复失败不会连续跳过备用账户。
- 验证通过：`go test ./internal/subscriptionauth -count=1`、`go test ./internal/backend/agent/model -count=1`、`go test ./internal/backend/server/config -count=1`、前端配置投影测试和生产构建。
- 已重新生成并核验包含本功能的 Apple Silicon macOS `1.52.2` DMG：23,070,403 bytes，SHA-256 `467bb52b1a04ef421f7df6ae1cf09e2e15cf5cf8346e594a6f38336c956d7f7d`；未使用真实 Codex token，未做 Wails 窗口点击，未创建提交。

**macos-build-1.52.2-20260829** (completed, superseded)
- 用户要求编译 Apple Silicon macOS `1.52.2`。
- 已将 `build/config.yml`、darwin Info.plist、Windows/Linux 构建元数据、`release-notes.md` 与 `releaselog/1.52.2.md` 对齐到 `1.52.2`，发布说明补充订阅模型测试端点修复；保留构建前已有的工作树改动。
- 已重新生成包含当前 Codex 多账户功能的安装包，旧产物校验已被新产物取代：`bin/release/1.52.2/cursor-byok-1.52.2-macos-arm64.dmg`（23,070,403 bytes），SHA-256 `467bb52b1a04ef421f7df6ae1cf09e2e15cf5cf8346e594a6f38336c956d7f7d`。
- 校验：应用短版本与 bundle 版本均为 `1.52.2`；最低 macOS `10.15.0`；Mach-O arm64；codesign 校验有效；`hdiutil verify` VALID；`SHA256SUMS` 校验通过。
- 未做 Developer ID 签名或 notarization；未构建 Intel 包，未发布 GitHub Release，未创建提交。

**subscription-model-endpoint-normalization-20260829** (completed, verified-partial)
- 根因：模型测试只把订阅 token 注入请求，却继续使用模型配置中的接口地址；当 Codex 配置填写本应用 Gateway 入站地址 `127.0.0.1:18091/v1` 时，请求带 ChatGPT token 回到本地 Gateway，而不是发往 Codex Responses 上游。
- 修复：OpenAI 类型的 Codex 订阅固定归一化为 `https://chatgpt.com/backend-api/codex/responses` + `/v1/responses`；Grok 订阅固定归一化为 `https://api.x.ai/v1` + `/v1/chat/completions`。前后端保存、重载和测试使用同一规则，订阅模式下接口地址和端点不再允许编辑；静态 API key 配置保持自定义地址行为。
- 验证：后端 Codex/Grok 端点归一化测试、Codex Responses 请求头/请求体测试、客户端订阅模型测试链路、前端配置投影和生产构建通过；未使用用户真实 token 请求外部上游，未重新打包 macOS 安装包。

**macos-build-1.52.1-20260829** (completed, verified)
- 用户要求编译 Apple Silicon macOS `1.52.1`，并直接在 `bin/release` 下创建版本目录和带版本号的产物。
- 已将 `build/config.yml`、darwin Info.plist、Windows/Linux 构建元数据、`release-notes.md` 与 `releaselog/1.52.1.md` 对齐到 `1.52.1`；保留构建前已有的工作树改动。
- 使用 Go 1.25.0、`GOMAXPROCS=2` 和 `GOFLAGS=-p=1` 完成构建，产物为 `bin/release/1.52.1/cursor-byok-1.52.1-macos-arm64.dmg`（24,001,624 bytes）。
- 校验：应用短版本与 bundle 版本均为 `1.52.1`；最低 macOS `10.15.0`；Mach-O arm64；adhoc codesign；`hdiutil verify` VALID；SHA-256 `6de50cd36b295e7a31d6c58af4d7bfd93dfd3d18e80981874d286aae7ccb8271`。
- 未做 Developer ID 签名或 notarization；未构建 Intel 包，未发布 GitHub Release，未创建提交。

**subscription-auth-access-layout-20260829** (completed, verified-partial)
- 按用户确认截图移除接入页底部混合的 Codex/Grok 全局授权区，把 Codex `auth.json` 导入、设备码授权、用量与清除操作全部放入 Codex 接入详情，把 Grok 设备码、账号切换、删除与用量全部放入 Grok 接入详情。
- 接入中心顺序调整为共享入口、Cursor、Codex、Grok、Anthropic；Anthropic 保留计划中占位，旧 `client=claude` 查询兼容映射到 Anthropic。
- 更新模型页提示、Grok/Anthropic 品牌样式、四套语言目录和前端结构门禁；未修改认证协议、凭据存储或请求链路。
- 验证：前端生产构建、配置投影测试、接入路由测试 5/5 和全局补丁格式检查通过；已重新打包并核验包含本次布局修复的 macOS DMG，未做真实 Wails 窗口点击。

**macos-build-1.52.0-20260829** (completed, verified)
- 用户要求编译 Apple Silicon macOS 版本，版本号 `1.52.0`。
- 已将 `build/config.yml`、darwin Info.plist、Windows/Linux 构建元数据、`release-notes.md` 与 `releaselog/1.52.0.md` 对齐到 `1.52.0`，并保留构建前已有的跨平台元数据改动。
- 本机使用项目现有 Go 1.25.0 工具链和低并发参数完成 `task build`；布局修复后重新打包的 `bin/macos-arm64.dmg` 为 24,002,569 bytes。
- 校验：Info.plist 版本为 `1.52.0`；最低 macOS `12.0.0`；Mach-O arm64；adhoc codesign；`hdiutil verify` VALID；SHA-256 `8cfa4d7c6797d8bae83603e24012b24513288d23c536d016388e493b0981511a`。
- 未做 Developer ID 签名或 notarization；未构建 Intel 包，未发布 GitHub Release，未更新 README 当前稳定发布。

**gateway-subscription-auth-20260828** (completed, verified-partial)
- 完成 Codex 设备码与 `auth.json` 双入口、Grok 设备码与账号管理、私有凭据存储、managed credential 请求链路、usage/模型发现/轮换、Wails/Vue 独立订阅区和 token 脱敏。
- 修复 Codex usage 与会话窗口未持久化、Grok 耗尽账号仍可解析、设备授权终态清理、轮询失败等待态和 `pollToken` 脱敏缺口。
- Go 定向回归、除 OpenCode 外的完整 internal 回归、vet、前端构建/配置投影/路由测试及 `git diff --check` 通过；race 已通过 `subscriptionauth` 和 `model`，`forwarder` 因 Go 1.26.3 对大型生成文件持续编译超过 12 分钟而终止，未得到结果。
- 完整 internal 回归唯一失败是本机 OpenCode CLI 数据库缺少 `name` 列，属于外部安装环境问题；未修改产品代码绕过。
- 已确认 `/Applications/Gateway-byok.app` 正在运行并监听 `127.0.0.1:18080`、`127.0.0.1:18090`，因此未重复启动 `task dev` 或替换现有实例。

**macos-build-1.50.3-20260828** (completed, verified-partial)
- 用户要求编译 macOS 版本，版本号 `1.50.3`
- 已将 `build/config.yml`、darwin Info.plist、Windows/Linux 构建元数据、`release-notes.md` 与 `releaselog/1.50.3.md` 对齐到 `1.50.3`
- 本机 Apple Silicon 执行 `PATH=/Users/yaogj/go/bin:$PATH task build`，产出 `bin/macos-arm64.dmg`（约 22 MiB）
- 校验：Info.plist `CFBundleShortVersionString`/`CFBundleVersion` = `1.50.3`；二进制注入版本 `1.50.3`；Mach-O arm64；adhoc codesign；`hdiutil verify` VALID；SHA-256 `ecf330bd61fbcac3133028dfb518df56722d57f6d075c573f22608889ba89ef9`
- 未做 Developer ID 签名或 notarization；未发布 GitHub Release；未更新 README 当前稳定发布（仍为已发布的 v1.50.1）

**ui-brand-icons-light-default-20260828** (completed, verified-partial)
- 用户确认三张附件区域的 UI 设计，并批准应用到真实系统；范围仅限 Codex 接入详情、Claude Code 接入详情和模型管理主体
- Codex 与 Claude Code 接入详情已应用授权管理布局；因真实授权 API 尚未接通，使用 0 账号空状态并禁用授权、同步、测试与保存操作，不写入演示账号
- 模型管理已应用提供商筛选、彩色提供商标识、清除全部确认和精简操作菜单；沿用真实模型数据与既有导入、导出、测试、编辑、保存能力
- 接入中心的 Codex 与 Claude Code 使用对应公司品牌图标；模型配置导入、导出按钮不显示图标
- 浅色保持为新配置默认主题，深色与跟随系统仍可选；未修改主导航、总览、Gateway、Cursor、设置及其他区域
- 2026-08-28 续验证：`npm run build --prefix frontend` 通过；`npm run test:config-projection --prefix frontend` 通过；`node --test frontend/src/router/access.test.js` 通过；相关文件 `git diff --check` 通过；`frontend/src` 无截图演示邮箱。配置投影测试已改为允许禁用的「添加授权」空态，并覆盖完整提供商 Tab。本机无 Wails 窗口视觉点击。

**model-save-identity-remap-20260828** (completed, verified-partial)
- 修复模型页保存身份变更与类型切换问题
- 渠道 ID 精确 remap、删除/新增不自动配对、类型切换保留 modelID
- 定向测试通过；未做 Wails 窗口点击

**interrupt-recovery-error-propagation-20260827** (completed, verified-partial)
- HTTP 524 零输出 allowlist、automatic-continuation、typed error propagation、stream diagnostics
- 实现与定向验证完成；真实 Cursor 多段 continuation/TCP-TLS 故障注入仍是证据缺口
- Design Gate: DESIGN-INTERRUPT-RECOVERY-001 approved

### 📋 Pending Work (当前执行队列)

> **2026-11-13 用户确认排期**：第一阶段 `managed-codex-cache-verification`（V1 契约层 + V2 脱敏观测 + V3 真实 A/B；V3 已获授权并完成，未证实缓存收益）；第二阶段：协议提取器新描述符适配、`same-turn-native-layout-contract` 解阻、控制面 404 策略；第三阶段：其余项。
>
> **Anthropic 订阅深度集成（暂缓）**：官方 Claude Code 法律与合规页面明文禁止第三方应用提供 Claude.ai 登录，或收集、存储、中转 Claude.ai 凭据与会话 token，并保留不经通知的执法权。原「订阅账号池」形态不合规，不实现伪装官方客户端的 UA/header；后续只考虑 Anthropic API Key/兼容 API 路径或官方开放的第三方授权。

- [completed] `rule-storage-hardening`：Rule 目录/文件私有权限、symlink 与路径逃逸拒绝、唯一临时文件原子替换、容量上限以及 Rule/docs index reconciliation 已实现并通过定向、race、vet 与 Windows 交叉构建验证；Windows 实机 ACL 行为仍归最终发布门禁。
- [completed] `managed-codex-cache-affinity`：在继续剥离 `previous_response_id` 的前提下，已实现稳定账号隔离的 HMAC 域分离、私密安装密钥、`prompt_cache_key` 与三个保留 header 注入，以及 control/prompt_key/full profile；fake upstream、脱敏缓存观测和收益 A/B 作为独立后续工作，不把字段接线宣称为性能收益。
- [completed] `managed-codex-cache-verification`：2026-11-13 完成 V1 契约层与 V2 脱敏观测。覆盖矩阵见 `docs/process.md`；新增 HTTP 层端到端断言（401 同账号刷新保持 affinity、quota 换号改变 affinity、轮换后 custom header 不覆盖保留 header），新增 `codex_affinity_profile`/`codex_affinity_injected` 脱敏观测并接入 debug 摘要白名单；临时变异验证确认新测试能捕获回归（变异后 RED，恢复后 PASS，实现文件无残留 diff）。验证：`go test ./internal/backend/agent/model ./internal/subscriptionauth -count=1`、`go test ./internal/backend/forwarder -count=1`、定向 `-race`、`go vet`、`gofmt -l` 均通过。评审修复：补齐 `cache_read_present` 从流式解析到摘要白名单的透传及零值/缺失调用链测试；手动探针失败改为测试失败并脱敏错误，未追加真实请求；修复后相关测试、race、vet 通过，探针编译且默认 SKIP，详细证据见 `docs/process.md`。delivery_status=verified-partial（真实 A/B 已完成见下项；跨平台未验收）。
- [completed] `managed-codex-cache-ab`（2026-11-13 真实账号实测，负结果）：18 次真实 Codex 请求（`gpt-6-sol` / ChatGPT Plus，串行、限速），control 档仅在第二轮出现一次自动前缀缓存命中（`cache_read=2688`），顺序反转后不可复现；`prompt_key`/`full` 共 12 次全部 `cache_read=0`。结论：不宣称亲和字段带来缓存收益；默认 profile 保持 control，字段接线与脱敏观测保留用于后续判断。账号额度 remaining 55%→41%。实验设计与数据见 `docs/process.md`；复现探针为 `internal/backend/agent/model/cache_ab_manual_test.go`（`manualcacheab` build tag，默认不编译）。
- [pending] `rule-offline-journal-design`：P0 完成后设计显式 opt-in 的 Rule 离线 journal、本地镜像、回放幂等、冲突恢复和跨来源内容去重；默认不得上传 Rule 正文。
- [pending] `model-display-grouping`：仅增强官方模型、静态 BYOK、Codex 与 Grok 的模型列表展示分组，不改现有路由、凭据和子代理主链路。
- [in_progress] `investigation-case-library`（设计已出，Design Readiness=review-required）：持久调查案例库、脱敏证据快照、状态机、版本关联和修复后复验。设计见 `docs/design_log_analyzer_case_library.md`；四项待确认（状态集、证据粒度、复验判定、是否含 GUI）。仅限 `tools/log-analyzer`，不改主应用与 Cursor 客户端；与主应用当前未提交改动无交集。
- [pending] `ai-evidence-bundle`：外部 AI 调查包导出、结构化分析结果导入和不可信日志数据边界
- [pending] `client-analyzer-launcher`：客户端日志采集区接入跨平台分析器检测、启动按钮和未安装引导
- [pending] `distribution-verification`：分析器独立发布、客户端归档隔离及跨版本/跨模块/跨平台验证证据

---

## Active Work Package

WORK_PACKAGE_ID: gateway-subscription-auth-20260828
STATUS: completed
RISK_LEVEL: high
OWNER: orchestrator
DESIGN_READINESS: approved（以 `.cursor/plans/gateway_subscription_auth_6eff22f5.plan.md` 为实施锚点；参考协议以 `/Users/yaogj/Downloads/works/gitprojects/cursor-byok` 的只读核对结果为准）
DELIVERY_STATUS: verified-partial

### CONTEXT

- 本地 `gateway` 已快进到 `89524e3`，包含 subscriptionauth 领域、managed credential 基础接线和订阅授权 UI 的 WIP。
- 已核实参考项目没有 refresh-token 刷新实现或独立 OAuth fixture；Codex refresh、401 单次安全重试必须先由 fake HTTP fixture 固定协议，再进入运行时。
- 当前工作树原有的跨平台构建元数据改动与本工作包无关，继续保留且不修改。
- 已运行的 `/Applications/Gateway-byok.app` 监听 `18080/18090`；实施和测试期间不替换、不重启，最终通过后再启动仓库 `task dev`。

### ACTIVE SLICES

- [completed] `auth-baseline`：冻结 Codex/Grok 协议 fixture、核对 WIP 行为和错误分类。
- [completed] `auth-domain`：补齐私有存储、刷新、账号状态和 resolver 合同。
- [completed] `credential-integration`：完成 ChatGPT headers/body、401 安全刷新、Grok quota 轮换和 fake upstream 测试。
- [completed] `subscription-auth-ui`：完成独立订阅区、多语言、Wails 脱敏和配置投影测试。
- [completed] `usage-routing-verification`：完成 usage、模型发现和同 provider 轮换验证。
- [completed] `auth-security-release`：完成 token 清洗、Go/前端/vet 回归、review 修复和运行状态确认；race 的 `forwarder` 包保留环境性验证缺口。

### DEFINITION OF DONE

- Codex 设备码与 `auth.json` 导入/恢复、Grok 设备码与账号管理闭环可用；源凭据文件不被修改。
- Cursor backend 与独立 Gateway 共用 resolver；static/OpenAI/Anthropic 现有路径无回归。
- 401 最多刷新重试一次；quota 仅在零输出窗口内同 provider 轮换；两者共享既有 attempt budget。
- token/JWT/auth.json 原文不进入配置、日志、观测、artifact 或 Wails/Vue 状态。
- 计划要求的 Go、race、vet、前端构建、配置投影和必要桌面验证均有本次运行证据。

## Paused Work Package

WORK_PACKAGE_ID: multi-client-acp-phase5-20260826
STATUS: blocked
RISK_LEVEL: high
OWNER: orchestrator
DESIGN_READINESS: blocked（本机仅发现 ACP Agent 服务端，缺少可端到端验收的 ACP Client/编辑器）
DELIVERY_STATUS: blocked

### CONTEXT

- 阶段 2 Chat tools 已通过 OpenCode 1.2.25 隔离真实工具循环；阶段 3 `/v1/responses` 已通过 Codex 0.144.4 隔离真实 `exec_command` 工具循环；阶段 4 独立生命周期与 metadata-only 入站观测已实现并自动验证。
- 本机可用的 `agent acp`/`opencode acp` 是 ACP Agent 服务端，不能冒充 ACP Client；未读取用户凭据或 prompt，也没有可验证 initialize/session/prompt/cancel/update 的真实编辑器。
- 在真实 ACP Client 到位前，禁止声称 ACP v1 完成，禁止把服务端自测当成端到端验收，且不提前抽取共享 Agent Core。

### ACTIVE SLICES

- [blocked] `gateway-acp-v1`：等待一个真实 ACP Client/编辑器及其允许的隔离验收环境。

### UNBLOCK CONDITION

- 提供能连接本地 stdio bridge 的真实 ACP Client/编辑器，或明确授权并提供其版本、启动方式和临时 HOME/workspace 验收边界。届时先作 metadata-only 探针，再冻结协议与权限合同。

## 用户附图请求预算补齐（2026-11-15）

TASK_ID: provider-user-image-budget-20261115
STATUS: in_progress
OWNER: 当前会话
DELIVERY_STATUS: verified-partial

- 已确认范围/验收：旧工具图优先裁剪，其次历史轮用户图；当前轮及来源未知用户图保护；逐张占位且保留文本；剩余超预算继续发送并暴露摘要数字。仅改请求副本，不改历史、不做降采样、不新增拒绝策略。
- 已实现：SourceTurnSeq 历史投影与当前 turnSeq 透传、用户图裁剪、user_omitted / over_budget / over_budget_bytes 摘要；策略测试及 selectedImages → projector → service 集成测试通过。
- 详细验证及限制唯一记录：[process 用户附图预算](../docs/process.md#用户附图纳入-provider-请求字节预算2026-11-15verified-partial)。backend 回归与 Go 构建通过；没有提交或替换运行实例。
- 下一步：以包含历史轮和当前轮附图的真实 Cursor 请求验收，确认 provider 收到当前图且历史图占位、摘要与请求组成一致；尚缺 driveProvider → HTTP 全链预算接线测试。本次 DMG 未重建，不能把源码验证当成安装版验收。

## provider 上传失败诊断补点（2026-11-15）

TASK_ID: provider-wrote-request-diagnostics-20261115
STATUS: in_progress
OWNER: 当前会话
DELIVERY_STATUS: verified-partial

- 目标：让 `connect timeout` 能区分"请求体上传失败"和"上传完成但等首包超时"，同时不污染 `wrote_request_ms`。
- 已实现：`RecordWroteRequest(at, err)` 成功才记录完成时间；失败只存稳定分类，原始错误文本不落盘。分类经 stream diagnostics → stats → provider terminal 事件字段 `wrote_request_err`，并加入观测白名单。
- 验证：model 侧三条测试经历编译失败（RED）后转绿；forwarder 侧两条字段测试为实现后补写、首次即通过（不构成 RED-GREEN）。backend 全量回归与 `go build ./...` 通过；详见 process 同名小节。
- 下一步：构建并安装新版本后，用一次会超时的真实大请求确认 `wrote_request_err` 与 `wrote_request_at` 的互斥关系和分类命中；据此校准 `providerRequestUploadBytesPerSecond`。尚无真实失败样本，分类覆盖未经运行验证。

## provider 配额错误分类与可行动文案（2026-11-16）

TASK_ID: provider-quota-error-classification
STATUS: in_progress
OWNER: 当前会话
DELIVERY_STATUS: verified-partial

- 目标：额度耗尽不再显示成 `server_5xx`，而是独立分类并给出用户可执行的提示；普通限流与 5xx 语义不变。
- 已实现：白名单识别上游 code/type（429/402/403 才用正文短语兜底，5xx 不判）；同 key 不重试但允许换渠道；终态固定文案不透传上游正文；terminal 事件新增 `provider_error_code`。
- 合同见系统架构 §19.9，执行证据见 process 同名小节。
- 下一步：用真实 quota 响应或余额耗尽的渠道验证分类命中与 Cursor 文案。可选后续：配额 429 跳过同渠道重试（需改重试主链）、非终态 429 记录 code（需预读响应体）。本次未重新构建 DMG。

## 桌面壳设置项：登录启动、关闭后继续运行、Dock 图标、清空全部日志（2026-11-16）

TASK_ID: desktop-shell-settings-20261116
STATUS: in_progress
OWNER: 当前会话
DELIVERY_STATUS: wired-not-verified（切片 1–4）

- 范围：设置页四处禁用占位真实化——①登录时启动；②关闭窗口后继续在后台运行（原"最小化到系统托盘"）；③macOS Dock 图标显示；④立即清空全部日志。四项可独立实施，不新增依赖、不建通用框架。
- 已确认：Dock 默认关闭且仅 macOS 显示；继续运行默认开启；登录启动默认关闭且默认隐藏窗口；清空范围仅限本应用管理的日志，需二次确认；托盘与 Dock 允许同时开启。
- 已确认（2026-11-16）：清空全部日志范围**包含当前活跃会话**，清空后按当前采集设置立即重建会话。
- 合同与事实锚点见系统架构 §19.10（Design Readiness=approved）。
- 探针已完成（2026-11-16，证据见 process「桌面壳功能可逆探针」）：`LSUIElement=true` + adhoc 下 `activationPolicy` 1→0→1、`lsappinfo` type `UIElement`→`Foreground`；SMAppService `register=1 status=Enabled`、`unregister=1` 且无残留。
- 探针修正一个原假设：框架内置 `ApplicationShouldHandleReopen` 在探针中未恢复隐藏窗口，正式实现必须自行 `Show().Focus()`；`Hide()/Show()` 异步，不能依赖同步返回值。
- 剩余事实缺口：真实注销/登录启动、`/Applications` 安装路径与 DMG 直接运行（App Translocation）未验证；登录启动与手动启动如何区分以决定是否隐藏窗口未验证。
- 已确认：登录启动仅在 macOS 13+ 提供，低于 13 隐藏并说明版本要求，不回退 LaunchAgent。
- 已确认（2026-11-16 调整）：启动时是否隐藏窗口改为独立开关 `hideWindowOnStartup`（默认关闭），不区分登录启动与手动启动，取消原“登录启动默认隐藏窗口”前提。
- 切片 1（关闭窗口后继续运行，2026-11-16）：配置新增 `desktop.exitOnWindowClose`（默认 false = 继续运行，零值兼容旧配置）；`WindowClosing` 按配置隐藏窗口或走完整退出；托盘退出与新增的 `window_close` initiator 共用幂等退出入口；设置页开关已启用。配置 3 条与壳层 2 条测试均先 RED 后转绿，`go build ./...`、bindings 生成与 `build:frontend` 通过；详见 process「桌面壳切片 1」。
- 切片 1 缺口：真机未验收——运行实例仍为 1.92.0 且不能停止，需安装新构建后验证"开：关闭隐藏且代理继续；关：关闭退出且代理收尾"；前端开关的实际渲染未在运行实例中查看。
- 切片 2（macOS Dock 图标，2026-11-16）：配置新增 `desktop.showDockIcon`（默认 false，仅 macOS 生效）；启动策略按配置选择 `Regular/Accessory`；运行时经 `user-config:changed` 调用 dock service；自行处理 `ApplicationShouldHandleReopen` 并 `Show().Focus()`；新增 `WindowService.GetPlatform()` 供前端仅 macOS 渲染开关。配置与壳层测试先 RED 后转绿，bindings、前端构建与相关包测试通过；详见 process「桌面壳切片 2」。
- 切片 2 缺口：真机未验收——未在运行实例中验证启动即显示 Dock、运行时切换、点击 Dock 恢复隐藏窗口、Cmd+Tab/菜单栏表现；`LSUIElement` 启动策略由 Wails 设置，探针只验证了运行时切换。
- 切片 3（登录启动与启动隐藏，2026-11-16）：新增 `internal/loginitem` 包封装 SMAppService（状态/注册/注销，非 macOS 返回 unsupported）；`WindowService.GetLoginItemStatus/SetLoginItemEnabled` 以系统状态为真值，不写入配置；设置页登录启动开关仅 macOS 显示、即时生效并显示 `requires_approval` 提示；新增配置 `desktop.hideWindowOnStartup`（默认 false），启动窗口 `Hidden` 按此设置。配置与 loginitem 测试先 RED 后转绿，bindings、前端构建、`go build ./...` 与相关包测试通过；详见 process「桌面壳切片 3」。
- 切片 3 缺口：真实注销/登录启动、系统设置关闭后的状态同步、`/Applications` 与 DMG 路径、macOS 13 以下不支持提示、`hideWindowOnStartup` 均为真机未验收。
- 切片 4（立即清空全部日志，2026-11-16）：`internal/observability/clear.go` 新增 `ClearStoredLogs` 与 `Controller.ClearAllLogs`——置空写入者指针 → 同步关闭旧 recorder 与 app 日志 writer → 删除全部受管内容（含活跃 trace 会话、app/诊断分片）→ 按当前设置重建会话；旧 writer 10s 内未停止则中止删除并恢复采集；未知格式、非受管文件、符号链接保留；部分失败与采集重建失败分别以 `FailedItems`、`LastError=collector_restart_failed` 报告。接线 client/bridge/前端，设置页移除占位并加入二次确认与结果提示。3 条新增测试先 RED 后转绿，observability/client/bridge 测试、`go build ./...`、bindings、前端构建通过；详见 process「桌面壳切片 4」。
- 切片 4 缺口：**真机未验收**（env gap）——未验证真实日志目录清空、清空后 Cursor 请求继续、页面新会话展示、超时中止与部分失败路径。
- 版本与构建（2026-11-16）：`build/config.yml` 升至 1.93.0 并更新构建资产，`task build` 产出 `bin/macos-arm64.dmg`（校验：Info.plist 与二进制均为 1.93.0、adhoc 签名、`LSUIElement=1`）；运行实例 1.92.0 未停止、未替换，`18080`/`18090` 持续监听。
- 下一步：安装 `bin/macos-arm64.dmg`（需用户明确授权，会替换当前运行实例）后统一执行切片 1–4 真机验收（关闭行为、Dock、登录启动、清空日志）；验收证据写入 process，通过后将 DELIVERY_STATUS 提升为 `verified-partial` 或 `accepted`。当前全部改动未提交。

## basic 模式运行时错误文本（2026-11-17）

TASK_ID: basic-runtime-error-text-20261117
STATUS: completed
OWNER: 当前会话
DELIVERY_STATUS: accepted

- 按用户指定 spec 补 `debugRecorder` 白名单的 `error`；公共写入边界统一脱敏并限制为 2000 字符加截断标记，不改既有 error_category/error_summary、payload 省略规则、日志默认模式或导入逻辑。
- basic/full 错误字段、长文本截断与脱敏、短文本保持的回归及 forwarder 全包测试通过，build/vet/格式检查通过；配置已恢复 basic，并从真实 BidiAppend 受控失败请求的落盘 `dispatch_error` 验证 `fields.error` 非空。详细命令、trace 会话与覆盖边界唯一记录于 process「basic 模式运行时错误文本修复」。
- 指定 resume 本次返回 OK，未复现原 500；不据此声称修复 resume。未 commit/push。
- 安装实例复验（2026-11-17T10:56Z，basic 模式）：`/Applications` 1.93.0 实例对受控 run_request 落盘 `dispatch_error` 且 `fields.error` 为真实错误文本；证据见 process 同名小节末尾。

## 暂缓事项（不计入活动任务）

- [deferred] `provider-image-downsample-deferred`（S 级分析已完成，未批准实施）：以请求副本内降采样替代占位裁剪。分析与重启条件见系统架构 §19.8。暂缓理由：收益依赖未测得的真实图片分布，缩放实现及依赖复用待核实，并需对"当前轮附图是否可变糊"做产品决策。重启条件：模型反复重读被占位图片、校准后仍频繁 `over_budget`、或用户要求模型必须看到全部图片。第一步是只读编码探针，不是改代码。

## Completed Work Packages (Historical)
