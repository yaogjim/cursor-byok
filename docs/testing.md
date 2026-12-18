# 按改动选择自动化回归测试

本说明用于功能开发、修复和重构后的本地自动化验证。目标是**跑完这次改动需要的验证，而非每次跑完整仓库**。真机、已安装的 Cursor 客户端、真实账号及服务商不在本文范围内。

## 1. 开发者如何使用

1. **看改了什么行为。** 用 `git diff --stat`、`git diff --cached --stat` 和 `git status --short` 看工作区；评审分支时用 `git diff <基线>...HEAD --stat`。把改动写成一句可观察的行为，例如“取消后立即续写，下一次模型请求只带正确的历史”。如果工作区混有别人的修改，先界定本次变更范围。
2. **查表取并集。** 选所有受影响的功能和风险场景。既看改动文件，也看读写同一数据、调用同一接口或依赖同一状态的模块。例如只改 Go 返回的统计字段，仍要检查消费它的前端。只影响文档的改动无需跑行为测试。
3. **先定向，再扩展。** 开发中优先跑单个场景；交付前至少跑所选行为组。触及回调顺序、重试、幂等、持久化或共享契约时，按下表扩大验证，合并并去重相同命令。完整模块级或仓库级检查只在影响面无法界定、共享契约/工具链改变等情况下触发。
4. **记录结果与缺口。** 写下被选中的场景、命令、实际执行的用例、退出结果、耗时和未覆盖原因。`没选中`、`无用例匹配`、`环境受阻` 和 `测试失败` 都不等同于覆盖通过。修复历史缺陷优先把修前现象变成一个可重复断言；只在旧报告里通过过，不算本次通过。

### 环境与命令

- 在仓库根目录运行下表命令。前端依赖按[贡献指南](../CONTRIBUTING.md)用锁文件安装。需要协议生成文件时运行 `wails3 task common:generate:proto`；含 Wails 绑定或根应用嵌入资源的检查按 `build/Taskfile.yml` 的 `generate:bindings` / `build:frontend` 准备，纯 Go 定向检查不必默认生成整个桌面应用。
- 网络用例仅使用合成数据和本地模拟端点。涉及配置、历史、迁移、账户或日志时使用临时用户目录；只用隔离目录中的测试材料。以下写法适用于 macOS/Linux 的 POSIX shell，Windows 应同样设置临时 `USERPROFILE`/`HOME`、保留 Go 缓存并在执行后清理。

```sh
(
  set -eu
  GOPATH=$(go env GOPATH); GOCACHE=$(go env GOCACHE); GOMODCACHE=$(go env GOMODCACHE)
  export GOPATH GOCACHE GOMODCACHE
  test_home=$(mktemp -d)
  trap 'rm -rf -- "$test_home"' EXIT
  export HOME="$test_home" USERPROFILE="$test_home"
  export XDG_CONFIG_HOME="$test_home/config" XDG_DATA_HOME="$test_home/data"
  export GOPROXY=off GOSUMDB=off GOFLAGS=-mod=readonly
  go test -count=1 -timeout=60s ./internal/appdata ./internal/requestlog ./internal/gateway
)
```

`GOPROXY=off` 只阻止 Go 工具下载依赖，不能阻止测试代码联网。首次准备依赖和执行测试应分开；缺缓存时记为环境受阻，不能以真实 API 代替本地模拟。对 Go `-run` 使用明确的测试名，先用 `-list` 确认有匹配，再用 `-v` 确认确实执行并通过、没有仅返回 `[no tests to run]` 或被跳过。`-count=1` 用于取得本次运行证据；日常反复迭代可使用 Go 的缓存。

## 2. 功能、风险和测试入口

下表从 `2026-12-09` 至 `2026-12-16` 的[过程记录](process.md)、[长会话复盘](features/long-session-continuity/retrospective.md)、[已有缺口台账](../task/todo.md)和工作区的 `docs/r17-review-remediation-plan.md` 整理。这里的“已有”指仓库有相应测试，不表示本次已全量复跑。部分 R17 用例仍在工作区，共用前需要随对应修复纳入同一基线。

| 本次改动 | 要验证的行为 | 先跑什么 | 何时加跑 |
| --- | --- | --- | --- |
| 设置保存、模型卡编辑或单卡删除（R05、R11、R12） | 保存旧快照不会覆盖后续编辑；保存 A 不丢 B；旧连通性结果不会覆盖当前测试 | `node frontend/scripts/test-config-save-race.mjs`、`test-config-projection.mjs`、`test-model-single-save.mjs`、`test-model-editor-component.mjs`；只选相关脚本，或运行 `npm --prefix frontend test` | 改持久化字段、模型 ID、默认模型时加 `go test ./internal/client ./internal/backend/server/config ./internal/backend/server/upstream`；改模型选路再加网关与适配器 |
| 日志查询、首页统计、过滤（R06、R07、R09、R15） | 尾部追加不漏；跨日和时区边界一致；慢旧响应不覆盖新结果 | `go test ./internal/requestlog ./internal/bridge`；`node frontend/scripts/test-home-metrics-race.mjs`、`test-request-list.mjs`，涉及时间区间和图表时加 `node --test frontend/src/state/homeMetrics.test.js` | 改公共索引、分页或汇总字段时前后端一起跑；并发读写改动加 `go test -race ./internal/requestlog` |
| 文案、语言、页面布局和路由（R08、R10、R16） | 四语键和占位符一致；切换即时可见；窄窗口结构与默认尺寸；路由兼容和失败提示 | `npm --prefix frontend test`，覆盖目录、响应式、布局、反馈与 Node 原生测试 | 改文案扫描、绑定、依赖或构建配置时，加 `npm --prefix frontend run build`；只改色值不跑无关 Go 竞态 |
| 配置迁移、导入导出、账户 | 迁移保留未知文件、拒绝不安全覆盖；原配置可恢复；前端不暴露凭据 | `go test ./internal/appdata ./internal/client`；改账户时加 `go test ./internal/subscriptionauth` 和 `npm --prefix frontend test` | 改平台专属的保留、替换行为时，在对应平台执行同一自动化合同测试；不把本机结果当跨平台结果 |
| 模型渠道、供应商协议、网关流（R03、R13、R18） | 正常结束、截断、半截工具、图片、用量；区分零有效输出与已有输出后的恢复 | `go test ./internal/gateway ./internal/backend/agent/model`，调试 OpenAI Responses 终态可以先用 `-run '^TestGatewayResponsesRealOpenAIAdapter' -v` 仅跑 `./internal/gateway` | 改重发、fallback、终态或流输出时加 forwarder 相关续写/诊断用例；R18 仅观察到既有行为的测试不能证明问题已修 |
| 续写、历史回放、压缩、前缀缓存稳定性（R04、R14、R17） | 下一次模型请求保持历史条目顺序；正常取消与续写不混淆；持久化失败有明确终态 | 查看 `./internal/backend/forwarder` 中 `Continuation`、`PromptReplay`、`Compaction` 对应用例；选定明确测试名再跑；改模型请求投影同时选 `./internal/backend/agent/prompt` 和 `./internal/backend/agent/model` | 改历史落盘、切换会话或压缩并发时，加会话隔离和恢复组；改写有效前缀时检查下一轮真实编译得到的模型输入，不只测内部状态 |
| 会话流、工具回执、取消、子任务恢复与模式切换（R02、R17） | 同一首包幂等、新一轮隔离、晚到回执不串任务、合法旧结果可恢复、失败可重试 | `go test -v ./internal/backend/forwarder -run '^TestR17InterleaveProviderEventAfterTokenCheckDoesNotPublishIntoNewGeneration$'` 是已验证的起点；按改动选 `BidiAppend`、`R17Review`、`R17Recovery`、`ExecResult` 或 `InteractionResponse` 对应真实用例 | 改并发绑定或持久化时，对相关用例定向 `-race` 和多次运行；改公共 actor 或协议消息身份时，加 `go test ./internal/backend/agent/bridge/... ./internal/backend/agent/core` 和整个 forwarder 包 |
| Tab 中继、网络路由、隐私审计 | 保留正确路由和合法授权，不传内部头；日志不记录正文或凭据 | `go test ./internal/backend/server/upstream ./internal/mitm ./internal/audit`；`(cd cursor-tab-server && go test ./...)` | 改发送或审计边界时应断言允许和禁止两侧。路由单测与历史观察不能证明完整外发策略，见下节 |
| 独立 CLI 模型池或日志分析器 | 各模块自身的输入输出契约 | `(cd tools/cursor-cli-model-pool && go test ./...)`；`(cd tools/log-analyzer && go test ./...)`，两组按改动选择 | 共用日志格式、可执行协议或配置格式变动时，加对应产生方和消费方；单跑根 `go test ./...` 不会进入独立模块 |
| 跨模块公共协议、模块依赖或无法界定影响的重构 | 编译和行为不遗漏未识别的消费者 | `go test ./...`、`go vet ./...`，再按受影响边界加前端、独立模块和竞态检查 | 先准备生成文件；仅受影响的重检查进入日常流程。打包和真机不属于本指南 |

例如：只改语言目录，跑前端套件和涉及目录生成时的前端构建；修复报表跨日漏数，跑请求日志与桥接，再跑相关前端报表测试；修复后台 Shell 回执串会话，跑定向回执、旧流隔离和定向竞态，不跑无关界面、迁移和工具模块。

## 3. 需要重新核对或补上的覆盖

逐项核对结果（R01–R18、GAP 台账、隐私合同的覆盖状态、扩测条件和本轮实测耗时）见 [自动化覆盖清单](testing-coverage-ledger.md)；下表中的高/中优先项已在其中记录补测情况。

下面是优先级排序后的候选。历史缺口可能已被后续用例覆盖；先定位断言并运行，再决定是否补写，避免重复测试。

| 优先级 | 候选缺口与证据 | 补齐后的验收标准 |
| --- | --- | --- |
| 高 | `task/todo.md` GAP-04：流发送失败与发布失败以前没有独立注入验证 | 从本地流接口模拟发送端失败，断言同轮收口、其他会话不受影响；发布端失败独立控制，避免把两个错误分支混为一个 |
| 高 | GAP-08：本地 Blob 损坏、预取优先级、空预取；GAP-09 中可离线验证的模型启动边界 | 经读取或 Agent 请求入口，断言损坏安全归类为缺失、同 ID 数据来源优先级正确、空预取不吞掉合法本地数据；缺失的必需引用失败且不调用模型。UI 真机表现另案处理 |
| 高 | Tab/隐私路线图有人工观察和局部路由断言，但本次尚未找到覆盖发送方和接收方的完整自动化证据 | 用两个本地模拟接收端断言明确允许的合成数据只去选定目的地，禁止的数据不出现在外发或审计；先按已批准策略测试，不把尚未决定的路由行为写成预期 |
| 中 | GAP-10：已有元数据写入失败测试，历史记录的注入方式依赖 macOS；其它平台的等价证据要核对 | 从持久化请求入口用可移植失败注入；失败后旧状态可读且合法重试能提交，先确认现有 R17 写失败测试是否已覆盖相同接口 |
| 中 | GAP-14：旧新路径等价证据主要覆盖消息列表与状态，真实服务商缓存命中不能在本次证明 | 在本地模拟服务接收端比较稳定请求前缀、顺序和必要工具输入，检查动态提示是否局限于最新请求；不拿真实缓存命中率当离线断言 |
| 中 | 按改动选测目前靠表和现有命令，没有自动校验路由表、测试命中和漏选 | 后续统一入口应显示选中原因、可打印命令、拒绝无命中、按能力合并重复目标、遇到未知路径要求显式选择或扩大范围；先以手动流程验证规则，不以目录过滤代替风险分析 |

补测优先通过已存在的公开接口观察结果：本地 HTTP/协议响应、下游模拟服务收到的数据，或使用正式读取入口获得的持久化结果。真机阻断、真实服务商表现和项目尚未作出决定的策略，不标成自动化失败或已覆盖。

## 4. 本轮实跑校准

以下是 2026-12-16 在依赖和缓存已准备的 macOS arm64 工作区的单次墙钟时间，不是所有机器或冷缓存耗时保证。运行前端测试时出现 Vue 编译标志提醒，测试仍通过。

| 本轮实跑 | 当前结果 | 耗时 |
| --- | --- | --- |
| `npm --prefix frontend test` | 11 个脚本和 6 个 Node 测试文件全部通过 | 约 6.5 秒 |
| 隔离目录中运行 `go test -count=1 -timeout=60s ./internal/appdata ./internal/requestlog ./internal/gateway` | 三包通过 | 约 10.8 秒 |
| 隔离目录中运行 `go test -count=1 -timeout=45s ./internal/backend/forwarder -run '^TestR17InterleaveProviderEventAfterTokenCheckDoesNotPublishIntoNewGeneration$' -v` | 实际执行一个定向场景并通过 | 约 2.1 秒 |

其余矩阵、竞态、构建和独立模块不是本轮运行结果。新的合并请求可按如下格式留下可复查记录：

```text
改动行为：
关联场景与选测理由：
验证基线与环境：
实际命令、执行结果与耗时：
未运行或未覆盖的场景及理由：
```