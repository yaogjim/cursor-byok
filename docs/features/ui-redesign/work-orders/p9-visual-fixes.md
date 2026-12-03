# P9 · 用户真机反馈修订（默认值、总览布局与三处缺陷）

- 背景：用户手动测试新 UI 后提出 5 组问题（2026-11-22）。用户在真实桌面截图确认的缺陷与已确认的设计取舍见 §1。
- 只做本工单范围；不 commit/push；范围外问题记录上报。

## 1. 已确认的决策（用户已选，不得再改方向）

| 项 | 结论 |
|---|---|
| 默认窗口 | **1440×900**（最小窗口保持 980×640） |
| 默认配色 | **暖白·墨绿（nuanbai）**；默认主题仍 light |
| 总览 Hero | **环形图并入主行**：命中率大数字、环形图与公式说明合成左侧一栏，右侧价值估算与 token 明细；KPI 行保留 |
| 服务卡与右栏 | 两张服务卡**紧凑化**、操作行统一；「刷新右栏」**移到「最近请求」标题行**，删除右栏底部按钮 |
| 设置 rail 提示 | **只删左侧 rail 的**「点击即时应用，保存设置后保留」；界面主题/界面配色下方的同句说明保留 |

## 2. 具体缺陷（截图已确认）

1. **导航「设置」右侧竖条**：位于 `.app-tabs` 右缘、约 6px 宽、与 tab 同高。判断为 `.app-tabs { overflow-x: auto }` 使 `overflow-y` 计算为 `auto`，active 下划线 `bottom: -1px` 造成 1px 纵向溢出，WebView overlay 滚动条因此显示。执行前用 DOM 实测确认（`scrollHeight/clientHeight`、`elementFromPoint`），修复后断言无纵向溢出；横向仍保留可滚动能力。
2. **接入页无法滚动浏览**：`#/access` 的订阅来源（codex/grok/anthropic）右栏内容在 02/03 区块处被截断，滚轮无法继续。判断为 `.access-split` 的 grid 隐式行高未约束，`.access-detail` 随内容撑高后被 `page-shell--fill { overflow:hidden }` 裁掉。须在浏览器预览复现 → 修 CSS（如 `grid-template-rows: minmax(0, 1fr)` 及必要的 `min-height: 0`）→ 断言滚动到底后 03 已接入模型完整可见；1440×900 与 980×640 都要验证；gateway/cursor 的配置区保持内部滚动行为不变。
3. **模型页底部保存栏过高**：`.config-action-bar` 当前上下 padding 10px + 30px 按钮，截图视觉高度约 67 逻辑像素。为模型页加紧凑样式（目标视觉高度 ≤ 50 逻辑像素），保留按钮 30px 可点区域与「已保存 / 重新加载 / 保存模型配置」语义；设置页等其他底栏本轮不动。前后记录实测高度。

## 3. 布局修订

### 3.1 总览（`OverviewMetrics.vue` + `global.css`）

- 删除独立的 `.home-rate-control` 行，把「缓存命中率」小标题 + Tooltip（含「计入缓存创建」Switch）、`CacheHitRateChart`、公式说明并入 `.home-hero` 左侧。
- 结构建议：hero 左栏 = 大数字块 + 环形图（150px）+ 说明块（纵向居中，文本左对齐）；右栏 = 价值估算（`text-align:right` 保留）。
- 中间大片空白必须由环形图与说明填充；hero 左右两端仍对齐。
- 980/1100 断点：左栏可换行，环形图不挤压大数字；760 以下按现有单列规则折叠。
- 不得改动任何指标计算、Tooltip 文案、空态（`—` / 暂无数据）、刷新/重置按钮、广告位、analytics slot。
- 保留 `.home-kpis` 四列与既有断点。

### 3.2 服务卡（`Home.vue`）

- 两张卡操作行统一：主操作按钮在左，`配置 →` / `去配置 →` 右对齐到卡片右缘；两卡同高、meta 行对齐。
- 压缩卡片内纵向间距与按钮行高度，但保留全部按钮、禁用态、`disabled-reason`、错误提示与「请先保存 Cursor 配置」提示。
- 不改任何服务状态、地址、启停逻辑。

### 3.3 右栏（`OverviewAside.vue`）

- 「刷新右栏」改为「最近请求」标题行右侧的小图标按钮（`mdi--refresh`，`aria-label="刷新右栏"`，loading 时旋转/禁用），删除 section 底部按钮。
- 订阅用量、最近请求、运行信息三节的内容与空态不变；右栏底部空白随内容自然结束，不再强行撑满。

### 3.4 设置 rail（`SettingsView.vue`）

- 删除 `<p class="settings-hint">点击即时应用，保存设置后保留</p>`；保留两个设置项内的同名说明。若 `.settings-hint` 无其他使用处，一并清理样式。

## 4. 默认值

1. `internal/appearance/palette.go`：`DefaultPalette = PaletteNuanbai`。
2. `frontend/src/state/configProjection.js`：`DEFAULT_APPEARANCE_PALETTE = "nuanbai"`。
3. `frontend/src/components/ui/PalettePicker.vue`：默认 prop 改 `nuanbai`。
4. `frontend/src/style/global.css`：` :root` 与暗色默认块的兜底令牌改为 nuanbai 的值（与 `[data-palette="nuanbai"]` / `[data-theme="dark"][data-palette="nuanbai"]` 完全一致）；`[data-palette="xuanshi"]` 显式块保留原值。确保首帧不会闪宣纸色。
5. `internal/app/runner.go`：默认窗口 1440×900，最小 980×640 不变。
6. 同步测试期望（属默认值行为变化，不是降低覆盖）：
   - `internal/bridge/window_test.go` 中 invalid/empty palette 回落期望改 nuanbai；
   - `frontend/scripts/test-config-projection.mjs` 默认配色与回落断言改暖白；
   - 检查 `check-contrast.mjs` 与 `test-ui-density.mjs` 是否把 `:root` 默认块当 xuanshi，如断言依赖则等价更新。

## 5. 允许文件

- `frontend/src/`（视图、组件、样式、状态）、`frontend/scripts/`（断言与校验）、`internal/appearance/`、`internal/app/runner.go`、`internal/bridge/window.go` 与其测试、`docs/features/ui-redesign/evidence/p9.md`、`frontend/.ui-refresh-evidence/ui-redesign-p9/`。
- 如新增界面文案需补 i18n，按既有机制只改 locale 值；不得改键、zh-CN 源串或插件。
- 不改路由、后端业务逻辑、模型编辑器字段与校验、`build/config.yml`。

## 6. 验证

1. 先补/改断言（RED）：默认配色暖白、导航无纵向溢出、接入右栏可滚到底、模型底栏高度上限、hero 结构含环形图在主行。
2. 实现后在 `frontend/` 跑：`test-config-projection`、`test-ui-density`、`test-ui-feedback`、`test-request-list`、`check-contrast`（216 项）、`npm run build`（含扫描）、`git diff --check`；Go 跑 `go build ./...` 与 `internal/appearance`、`internal/backend/server/config`、`internal/bridge` 三包测试。
3. 浏览器预览 1440×900 与 980×640：
   - 四页无页面级横向溢出；
   - 总览截图（亮/暗各 1 张，暖白配色）确认中间无大片空白、环形图在主行；
   - 接入页 codex 标签滚动到底截图（03 完整可见）；
   - 模型页底栏截图 + 实测高度；
   - 设置页截图确认 rail 提示已删、项内说明保留；
   - 导航 1440 与 980 均无竖条，控制台无新增错误。
4. 真实桌面隔离副本（沿用 `work-orders/p8-desktop.md` 的隔离方法）：启动一次确认默认窗口实际尺寸为 1440×900、默认外观为暖白·墨绿、总览/接入/模型/设置四页与实际窗口无布局破版；接入滚动在真实 WebView 内滚到底。证据写 `evidence/p9.md`，不得用浏览器截图冒充桌面截图。
5. 回报 PASS / BLOCKED，列出改动文件、实测数值、截图路径、缺口。

## 7. 文档

- 仅写 `evidence/p9.md`；plan/execution/todo/process 的收口由主控完成，执行者不自行改计划语义。
