# P0 · 冻结基线证据

- 日期：2026-11-19
- 阶段：P0（只读取证，未改任何生产代码）
- 工单：[work-orders/p0.md](../work-orders/p0.md)
- 截图目录：`frontend/.ui-refresh-evidence/ui-redesign-p0/`（已被 `.gitignore:44` 忽略，不入库）

## 1. 环境与 HEAD

| 项 | 值 |
|----|----|
| HEAD | `6fa008e` |
| 分支 | `feat/ui-redesign` |
| Node | `v25.6.1` |
| Go | `go version go1.26.1 darwin/arm64` |
| 预览方式 | vite dev `http://127.0.0.1:5199`，无 Wails 后端 |
| 浏览器 | 无头 Chrome 157（CDP `127.0.0.1:9223`），chrome-devtools MCP |

进入阶段时 `git status --short`：

```text
 M .gitignore
 M docs/features/ui-redesign/design-analysis.md
 M docs/features/ui-redesign/plan.md
 M task/todo.md
?? docs/features/ui-redesign/execution.md
?? docs/features/ui-redesign/work-orders/
```

以上均为进入 P0 前的既有状态；`.gitignore` 的文件尾换行改动未触碰。本阶段唯一新增文件为本证据文件，截图位于被忽略目录。

## 2. 基线命令与结果

全部在 `frontend/` 执行，六条命令退出码均为 `0`。

| 命令 | 退出码 | 输出摘要 |
|------|--------|----------|
| `npm run build` | 0 | `✓ 140 modules transformed`；`dist/assets/index-DtUtq0mD.css 98.61 kB`；`dist/assets/index-Cd_4azAl.js 1,345.64 kB │ gzip: 344.72 kB`；`✓ built in 3.17s`；有既存 chunk >500 kB 告警与 Browserslist 数据陈旧提示 |
| `node scripts/test-config-projection.mjs` | 0 | `config projection tests passed` |
| `node scripts/check-contrast.mjs` | 0 | 36 条 `PASS`，末行 `对比度检查：PASS`（覆盖旧 light/dark 两套令牌，尚未参数化） |
| `node scripts/test-ui-density.mjs` | 0 | `ui density structure tests passed`；`ads settings structure tests passed` |
| `node scripts/test-ui-feedback.mjs` | 0 | `UI feedback tests passed` |
| `node scripts/test-request-list.mjs` | 0 | `request list logic tests passed`；`request list render tests passed` |

原样片段：

```text
> frontend@0.0.0 build
> node ./scripts/run-vite-build.mjs --scan --mode production

vite v7.3.1 building client environment for production...
✓ 140 modules transformed.
dist/assets/index-DtUtq0mD.css                98.61 kB │ gzip:  22.57 kB
dist/assets/index-Cd_4azAl.js              1,345.64 kB │ gzip: 344.72 kB
(!) Some chunks are larger than 500 kB after minification.
✓ built in 3.17s
```

```text
PASS light white / primary-strong: 5.484:1 (#ffffff / #047857)
PASS dark text / card-foot: 14.671:1 (#f7f7f7 / #232323)
对比度检查：PASS
```

无失败命令。

## 3. 截图清单（16 张）

数据状态统一为**浏览器预览 + 合成状态注入**：复用前一批 `isolated-context-1` 的 localStorage `cursor-client:runtime-state:v2`，含 3 个 `credentialSource="static"` 模型（`smartdk`、`gpt-6.2-sol-211`、`gpt-6-astra-211`，均启用），Gateway 配置启用、公开模型 2 个，服务均未运行。无 Wails 后端，因此后端调用全部 404：首页指标为空、趋势图显示「服务错误」、模型测试状态「未测试」、订阅登录状态不可得。界面语言 `zh-CN`。

| # | 文件（相对 `frontend/.ui-refresh-evidence/ui-redesign-p0/`） | 页面/路由 | 外观 | 尺寸 | 数据状态 |
|---|------|------|------|------|------|
| 1 | `overview-light-1440x900.png` | 总览 `#/` | light | 1440×900 | 合成注入；指标 0，趋势「服务错误」 |
| 2 | `overview-dark-1440x900.png` | 总览 `#/` | dark | 1440×900 | 同上 |
| 3 | `access-light-1440x900.png` | 接入 `#/access?client=gateway` | light | 1440×900 | 合成注入；共享入口配置启用、未运行 |
| 4 | `access-dark-1440x900.png` | 接入 `#/access?client=gateway` | dark | 1440×900 | 同上 |
| 5 | `models-light-1440x900.png` | 模型 `#/models` | light | 1440×900 | 合成注入；3 个模型，测试状态「未测试」 |
| 6 | `models-dark-1440x900.png` | 模型 `#/models` | dark | 1440×900 | 同上 |
| 7 | `settings-light-1440x900.png` | 设置 `#/settings` | light | 1440×900 | 合成注入；基本设置库存状态 |
| 8 | `settings-dark-1440x900.png` | 设置 `#/settings` | dark | 1440×900 | 同上 |
| 9 | `overview-light-980x720.png` | 总览 `#/` | light | 980×720 | 同 #1；图表画布颜色为挂载时旧色（见 §4.3） |
| 10 | `overview-dark-980x720.png` | 总览 `#/` | dark | 980×720 | 同上 |
| 11 | `access-light-980x720.png` | 接入 `#/access?client=gateway` | light | 980×720 | 同 #3 |
| 12 | `access-dark-980x720.png` | 接入 `#/access?client=gateway` | dark | 980×720 | 同 #3 |
| 13 | `models-light-980x720.png` | 模型 `#/models` | light | 980×720 | 同 #5 |
| 14 | `models-dark-980x720.png` | 模型 `#/models` | dark | 980×720 | 同 #5 |
| 15 | `settings-light-980x720.png` | 设置 `#/settings` | light | 980×720 | 同 #7 |
| 16 | `settings-dark-980x720.png` | 设置 `#/settings` | dark | 980×720 | 同 #7 |

每张截图前均记录 `document.documentElement.scrollWidth`，四页在 1440 与 980 下均等于视口宽度（1440/980），**未发现横向溢出**。

## 4. 已知现象（只记录，不修）

### 4.1 无后端 404（环境性，预期）

- 控制台错误集中在 `GetState` / `LoadUserConfig` / `GetHomeMetricsReport` / `GetModelAdapterTestResults` / `GetAppVersion` / `GetPlatform` / `GetLoginItemStatus` / `GetLogCaptureStatus` 及对应 404。
- `[clientApi] SetAppearanceTheme failed`：强制 `data-theme` 时同步原生窗口底色失败，属浏览器预览无后端。
- 首页趋势图显示「服务错误」+「重试」；KPI 全为 0。

### 4.2 指标为空

- 缓存命中率 `0.00%`（有效 0 / 异常 0），对话轮次/LLM 调用/Token 消耗/价值估算均为 0。截图不代表真实运行数据。

### 4.3 图表画布颜色在主题切换后不重绘

- `overview-light-980x720.png` 的命中率圆环轨道仍为深色（暗色时绘制），置于亮色背景上；暗色截图中的圆环则沿用亮色绘制值。
- 原因是图表颜色在组件挂载时一次性写入 canvas，仅改 `data-theme` 不会触发重绘。对应 plan §2「图表颜色不读主题」与 §9「图表不重绘」风险，P1-3 处理，本阶段不修。

### 4.4 外部强制暗色时应用状态未同步

- 暗色截图通过 `document.documentElement.dataset.theme = "dark"` 生成，设置页「界面主题」下拉仍显示「浅色」（`appState.appearanceTheme` 未变）。截图只证明暗色令牌渲染，不证明应用内主题切换链路。

### 4.5 窄窗徽标变化

- 980 宽时顶栏「模型」后的数量徽标（`3`）不显示，1440 宽时显示；无布局溢出。

### 4.6 路由重定向

- 直接访问 `#/access` 会落到 `#/access?client=gateway`（默认选「共享入口」）。

## 5. 缺口分类

| 类别 | 内容 |
|------|------|
| test | 无失败。现有对比度脚本仅覆盖旧 light/dark 两套令牌、未含配色维度（P1-4/P1-5 范围）。 |
| data | 无真实运行数据：首页指标为空、趋势图错误、订阅登录/用量状态不可得；截图基于合成模型注入，仅覆盖模型/接入的配置展示。 |
| env | 未验证 Wails 桌面壳（原生窗口底色、最小窗口真实约束、系统外观跟随）；未验证真实后端与真实请求数据。计划在 P8 用真实运行实例验收。 |

无 permission-secret、product-decision 类缺口。

## 6. 收尾状态

- 开发服务器已停止，5199 未占用。
- 未 commit / 未 push；未改生产代码。
