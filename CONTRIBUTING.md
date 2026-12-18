# 贡献指南

> English version: [CONTRIBUTING_EN.md](./CONTRIBUTING_EN.md)

感谢你考虑为 cursor-byok 做出贡献！

## 开发环境

| 依赖 | 版本要求 |
|------|---------|
| Go | >= 1.25 |
| Node.js | >= 20 |
| Yarn | 1.x (classic) |
| [Task](https://taskfile.dev) | >= 3 |
| [Wails v3 CLI](https://v3alpha.wails.dev) | alpha.74+ |

Linux 额外依赖：`libgtk-3-dev`、`libwebkit2gtk-4.1-dev`（Wails 运行时需要）。

## 快速开始

```bash
# 安装前端依赖
cd frontend && yarn install --frozen-lockfile && cd ..

# 启动开发模式（热重载）
task dev

# 构建当前平台分发包
task build
```

## 自动化回归验证

按本次改动的功能和风险选择测试，参见[按改动选择自动化回归测试](docs/testing.md)。指南包含已有测试、扩测条件、待补覆盖和验证记录模板。

## 项目结构

```
├── main.go                 # 入口
├── internal/               # Go 后端（代理、转发、客户端管理等）
├── frontend/               # Vue 3 + Vite + Tailwind 前端
│   ├── src/
│   │   ├── views/          # 页面
│   │   ├── components/     # 组件
│   │   ├── i18n/           # 国际化（zh-CN / en-US / ja-JP / ru-RU）
│   │   └── state/          # 全局状态
│   └── plugins/            # Vite 插件（i18n 静态扫描等）
├── prompt/                 # 内置 Agent prompt 模板
├── proto/                  # Protobuf 定义
├── build/                  # 构建配置与平台 Taskfile
├── scripts/                # 辅助脚本（release、metrics）
└── Taskfile.yml            # 顶层任务编排
```

## 开发规范

### 提交信息

采用 [Conventional Commits](https://www.conventionalcommits.org/zh-hans/) 风格：

```
feat(proxy): 支持自定义 upstream 超时
fix(i18n): 补全日语翻译缺失 key
release: 0.0.42
```

### 代码风格

- Go：遵循 `gofmt` / `go vet`，不引入额外 linter 配置。
- 前端：Vue SFC + Composition API，Tailwind 工具类优先。
- 新增 UI 文案必须同步更新所有 locale 文件（`frontend/src/i18n/locales/`）。

### 分支与 PR

1. 从 `main` 创建功能分支：`feat/xxx`、`fix/xxx`。
2. 保持 PR 小而聚焦，一个 PR 解决一个问题。
3. PR 描述中说明动机和测试方式。

## 主控与子任务交付协作

本节适用于本项目主控（主 agent）与子任务执行者（subagent）的拆分、分配、续办和验收。约束强度分为：责任底线、按场景触发、按需复盘。主控须依据依赖、风险和成本独立判断，不为形式上的并行或流程完整增加任务；本节不扩大用户授权，也不替代更高优先级指令和当前任务的明确限制。

### 责任底线：完整结果与责任连续性

- 每个可验收功能必须有一名持续的整合负责人，默认由主控承担，负责完整目标、接口整合、有效状态、证据覆盖、剩余风险和最终交付。委派实现、调查、验证或评审不会转移或消除这项责任。
- 同一功能后续修复、补证和验证，优先续接已有任务与有效上下文；换人、换会话或压缩上下文时，先保存并交接当前有效状态及责任归属，避免责任空档。上下文失效或续接成本过高时可以更换执行者，无需维持无限长会话或由一人包办。

### 按场景触发：拆分、验证、节奏与交接

**委派判断**：仅在边界明确、工作量足够、输入及接口相对稳定、可独立推进且结果可直接消费时考虑委派；预期收益应超过协调、交接和重复调查成本。主控保留必要核验，但子任务返回不应迫使主控重做整项调查。

- 按依赖与共享状态划分工作，不按前端、后端或模块数量自动拆分。契约明确且规模足够的跨层工作可以并行；共享同一案件、浏览器状态或运行环境且前后紧密依赖的步骤，优先连续执行。
- 委派时明确整合负责人、完整目标与子任务范围、输入/关键契约、可修改路径及共享资源边界、所需验证与返回证据、停止条件。主控显式传递本节适用要求和必要上下文，不假定子任务自动继承父会话或项目规则。
- 子任务只承诺其负责范围，返回可直接使用的结论、产物和证据；新发现超出授权、契约冲突、共享状态竞争或必要输入缺失时停止受影响操作并报告，不擅自扩展任务。相同共享状态或重叠写入须串行或先明确所有权。

**验证责任与触发条件**：按工作范围明确验证负责人，复用有效证据，避免要求每个人覆盖所有层。具体分工如下：

- 开发中的定向测试：实现者负责，相关实现或测试变化时触发，证明本次行为与已知回归；修改后运行受影响验证，不能沿用修改前证据宣称当前行为通过。
- 最小链路集成：由整合负责人组织并指定执行者，首次接线、接口或关键配置变化时触发，证明模块通过真实接口接通；可在隔离环境使用明确标注的替身，但证据只适用于实际覆盖的链路。
- 候选环境验收：由整合负责人指定验收执行者，候选形成或受影响条件变化时触发，证明指定源码/产物在目标环境满足业务要求；缺少环境或授权时记录阻塞和未验收范围，不以本地测试替代部署验收。
- 独立评审：关键设计、重要变更或未解决风险触发，由未承担对应实现或设计的评审者执行，重点查找缺陷、回归、行为风险和测试遗漏；实现者自审不能称为独立评审，评审也不能替代运行验证。
- 完成交付核对：每次准备声明交付完成时，由整合负责人核对全部承诺、证据覆盖及适用性、未验证项和剩余风险；核对不是默认重跑所有测试，子任务完成也不等于完整功能交付。

证据复用必须核对源码、产物、配置、依赖、身份、数据与环境的适用条件。条件变化时补做受影响验证；不相关变化无需使全部证据失效。失败、待完成、结果未知或只有执行者自报的验证均不得写成通过；需要时直接做低成本定向复测，避免为省几秒测试增加多轮协调。

**执行节奏**：开发阶段持续获取低成本、有效的反馈，并尽早验证身份、接口、网络、持久化和浏览器接线等承重假设；相关改动及必要评审相对稳定后，再集中构建候选、部署并按影响范围执行昂贵验收。既不等最后才发现跨层问题，也不为每个小修改重复完整远端验收。真实链路验证仍须遵守隔离和授权边界，不擅自访问真实凭据、改写业务数据或部署/重启。

**上下文与证据交接**：在委派返回、换人、会话切换或阶段收尾时，按实际范围提供以下有效状态；不适用项简要注明即可：

- 完整目标、整合负责人及本次负责部分；
- 当前源码基线与未提交改动、产物标识和环境状态；
- 已确认的关键契约、依赖和共享资源边界；
- 已验证内容、实际命令/结果或证据位置及适用条件；
- 尚未验证、失败或受阻的部分及剩余风险；
- 下一步、续接方式，以及必须停止或升级确认的条件。

优先复用 `task/todo.md` 的现有任务和 `docs/process.md` 的进展/证据记录；短任务使用现有任务说明和返回信息即可，不为每次委派重复建档、不另建流程系统。当前状态与历史记录区分，避免将历史通过结论直接当作当前候选验收。

### 按需复盘：完整交付效率

在用户要求复盘、跨项目比较或出现明显交接/验收浪费时，按需检查从开始到验收的交接次数、实际并行收益、因真实变化重做与仅重复确认的构建/部署/测试、集成后才暴露的问题，以及完整交付周期和遗漏缺陷变化。

任务数、测试数和工具调用数只作辅助指标，不设固定统计或每任务复盘要求；以完整交付效率和质量判断改进，不以减少必要验证为目标。跨项目使用时仅总结本项目可复核经验，不自行修改其他项目或全局规则。

## 构建与发布

安装包由 GitHub Actions 在托管的 macOS / Windows / Linux 机器上自动构建，不需要在本机编译后再手工上传。

```bash
# 手动触发一次三平台构建（也可以在 GitHub 页面点 "Run workflow"）
gh workflow run build.yml

# 发布新版本：先改 build/config.yml 的 info.version 与 release-notes.md，再打 tag 推送
git tag v1.78.0
git push origin v1.78.0
```

- push 到 `main` / `gateway`：自动构建 macOS（arm64 的 DMG 与 updater tar.gz、amd64 的 updater tar.gz，两个架构并行运行）、Windows（ZIP 与 NSIS 安装包）、Linux（updater tar.gz 与 deb、rpm），产物保留在 Actions 的 Artifacts 中。发布流程不再生成 macOS amd64 的 DMG：amd64 在 Apple Silicon 运行器上只能交叉编译，单独一份就要约 13 分钟，而 Intel 用户仍可通过 tar.gz 自动更新。需要 amd64 DMG 时在本机执行 `task release:build:macos:installers:all`。
- push `v*` tag：三平台构建通过后自动生成 `update.json` 并发布到 GitHub Releases；tag 必须与 `build/config.yml` 的版本一致（`v` + `info.version`），否则流水线直接失败。
- 本地复现单个平台的产物：`task release:prepare:macos`（arm64 与 amd64 的 DMG + tar.gz）、`task release:prepare:macos:arm64` 与 `task release:prepare:macos:amd64`（分别对应 CI 的两个并行 job）、`task release:build:windows:amd64` 与 `task release:build:windows:installer`、`task release:build:linux:amd64` 与 `task release:build:linux:installers`（deb/rpm 需要本机安装 `nfpm`）。
- 流水线用到的工具版本（wails3、Node、yarn、nfpm、protoc 插件）集中写在 `.github/workflows/build.yml` 顶部；Linux 任务会用 `wails3 task common:update:build-assets` 校验 `build/` 下的生成资产与 `build/config.yml` 是否一致。

## 许可证

提交代码即表示你同意以 [MIT License](./LICENSE) 授权你的贡献。