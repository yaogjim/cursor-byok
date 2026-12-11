# UI 重设计 · 落地实施计划

状态：`in_progress`（Design 已确认，2026-11-19 开工；主控 pane 管理，执行 pane `ui-redesign-executor` 实施）
设计真源：[design-analysis.md](design-analysis.md) ｜ 视觉定稿：[finals/](finals/) ｜ 索引预览：[preview/index.html](preview/index.html)
适用规范：`docs/agents/project.md` 未接入，本计划按母版通用纪律执行（TDD、接线即交付、不主动提交）。

---

## 1. 目标与边界

### 1.1 目标结果

用户在真实桌面应用里看到与定稿一致的界面，并且能在设置页独立选择**外观**（跟随系统 / 亮色 / 暗色）和**配色**（宣纸·朱砂 / 暖白·墨绿 / 冷白·松针 / 中性·靛蓝），选择持久化、重启保持、原生窗口底色同步。

可观察结果（端到端链路）：

```text
设置页选择配色
  -> appState.appearancePalette
  -> document.documentElement[data-palette]
  -> global.css 令牌生效（四页同步换色，版式不变）
  -> 持久化 appearance.palette
  -> 重启后读取并恢复
  -> 原生窗口底色与纸色一致（无白闪）
```

### 1.2 本次范围

| 范围 | 内容 |
|------|------|
| 令牌体系 | 新语义令牌 + `--color-*` 兼容映射；亮暗 × 四配色共 8 组合 |
| 外观与配色 | `appearance.palette` 配置、归一化、持久化、设置页控件、原生窗口底色 |
| 外壳 | 顶栏、导航、页面边距、字体层级、响应式断点 |
| 四页 | 总览、接入、模型、设置的结构与视觉重排 |
| 模型页来源归组 | 按 `credentialSource`（codex / grok / static）归组与失效态 |
| 图表 | 五条序列改读令牌，亮暗重绘 |
| 测试 | 令牌/投影/对比度/密度测试同步更新，行为断言保留 |

### P9/P10 · 用户真机反馈追加范围（覆盖原限制）

P9 默认暖白·墨绿、导航/接入滚动/模型底栏修复已在工作区验证，完整桌面视觉仍有缺口，证据 `evidence/p9.md`。P10 获批后在此基础上推进：目标为小窗口下看服务、四视图切换和订阅账号区可完整浏览；设计真源为 `design-analysis.md`「P10 · 真机反馈设计修订」，详细执行工单 `work-orders/p10-compact-tabs.md`。

执行顺序：先用回归验证四 Tab/请求状态保持，再实现展示接线与局部紧凑样式，最后三尺寸浏览器及隔离桌面验收。范围不包含请求列表业务或授权改造。验收：只有当前 Tab 内容、筛选分页切回保持、布局无横向溢出、接入能滚到底；测试与截图/实测集中 `evidence/p10.md`。主控同步任务/执行状态，无法安全运行的桌面项明确记录缺口。回退限 P10 局部改动、不回退 P9、不迁移数据。不 commit/push。

本追加范围局部覆盖下列旧“默认值不变”和既有总览分析布局限制：窗口改 980×650（最小不变），默认配色沿 P9；请求列表仅改变容器位置与 Tab 进入时的状态保留，不重构过滤/分页契约。其余不做事项继续生效。

### 1.3 明确不做（本次）

1. **订阅→模型自动同步**（定稿稿里的「自动同步 / 新增 2 / 无下线 / 立即检查更新」）——现有后端没有模型发现能力，见 §7 `SYNC` 独立立项。
2. 「本周用量」对 **Claude** 的展示——`internal/subscriptionauth/usage.go` 只有 codex/grok 解析器，Claude 入口保持「暂不支持」。
3. 多语言新文案的 en/ja/ru 人工翻译——沿用现有机制回退中文，翻译另批。
4. 广告位、请求列表、模型编辑器字段与校验逻辑，一律不动。
5. 任何配置默认值的语义变更（除新增 `appearance.palette`）。

---

## 2. 现状核实（事实锚点）

| 事实 | 锚点 | 对计划的影响 |
|------|------|------------|
| 现有主题只有 light/dark/system | `internal/appearance/theme.go`；`frontend/src/state/appState.js:1518` | 配色是新增维度，不能复用 theme 字段 |
| 外观已持久化 | `internal/backend/server/config/types.go:121`（`AppearanceConfig`）、`:292`（归一化）；`frontend/src/state/appState.js:1921` | 新增 palette 走同一条链路，改动面小 |
| 原生窗口底色按 theme 二选一 | `internal/bridge/window.go:199` | 必须改签名或新增按配色取值，否则切配色后窗口边缘露白 |
| 窗口 1100×720，最小 980×640 | `internal/app/runner.go:238-241` | 240px rail + 内容在 980 下偏紧，必须有断点 |
| 硬编码颜色集中在两处 | `frontend/src/style/global.css`（67 处 hex）、`charts/HomeTrendChart.vue`（13 处） | 换肤以 global.css 为主战场，其余组件多数已用 token |
| `color-mix` 生产代码只有 1 处 | `global.css:563`；定稿稿另有 4 处 | P1-2 工作量小于定稿稿 |
| Go 服务方法变更需重新生成绑定 | `build/Taskfile.yml:84` `generate:bindings` | P2-2 扩展窗口服务后必须执行，否则前端调用不存在 |
| 图表颜色不读主题 | `HomeTrendChart.vue:64-105` 五条序列写死 | 需要映射到 `--c-*`，否则暗色下刺眼 |
| 组件库已存在 | `components/ui/{Button,Switch,Select,Card,Modal}.vue` | 新控件（分段控件、配色样本）可基于既有 Button 语义实现，不引入依赖 |
| 模型有来源字段 | `config/types.go:88` `credentialSource: static\|codex\|grok` | 「按来源」归组可落地，无需新后端字段 |
| 订阅账号状态与用量可用 | `internal/subscriptionauth/{service,usage}.go` | 「已连接 / 凭据过期 / 本周用量」对 codex、grok 可真实取数 |
| i18n 自动抽取中文 | `frontend/plugins/static-i18n-plugin.js` | 新中文文案自动入 catalog；其他语言回退中文 |
| 现有测试大量依赖旧标记 | `frontend/scripts/test-ui-density.mjs`、`test-ui-feedback.mjs` | 重排会让这些断言变红，必须显式迁移，不得删除掩盖 |
| 对比度脚本只解析两套主题 | `frontend/scripts/check-contrast.mjs` | 需参数化为 8 组合 |

---

## 3. 令牌落地策略（先定，避免返工）

### 3.1 两层令牌

```css
/* 兼容层：旧变量指向新令牌，组件零改动即可换肤 */
:root {
  --paper: #f7f3ea; --paper-raised: #fbf8f1;
  --ink: #1b1610; --ink-2: #4e473c; --ink-3: #8a8272;
  --line: #e0d8c6; --line-soft: #e9e2d2;
  --accent: #9b3c2c; --accent-soft: #f3e4de;
  --warn: #8a5a12; --err: #8e2a1e; --err-text: #8e2a1e; --idle: #bdb49f;

  --color-app-bg: var(--paper);
  --color-surface: var(--paper-raised);
  --color-text: var(--ink);
  /* …其余 --color-* 逐项映射 */
}
```

好处：`P1` 一次提交即可全站换肤，`P4–P7` 再逐页把组件直接改用新令牌；任何一页没排完时，界面仍是完整可用的新皮肤。

### 3.2 选择器顺序

```css
:root, [data-palette="xuanshi"] { /* 亮色默认 */ }
[data-palette="nuanbai"] { … }         /* 同为 0,1,0，靠顺序覆盖 */
[data-theme="dark"] { /* 暗色基础与信号色 */ }
[data-theme="dark"][data-palette="nuanbai"] { … }  /* 0,2,0 最高 */
```

### 3.3 兼容性硬约束

- **禁止 `color-mix()`**：`browserslist` 声明 `Safari >= 13`，`color-mix` 需 Safari 16.2。定稿稿里 4 处 `color-mix`（开关轨道、按钮悬停边框、主按钮悬停、危险按钮边框）在生产里改为**每个配色显式给出** `--track`、`--btn-line-hover`、`--primary-hover`、`--danger-line`。生产代码当前仅 `global.css:563` 一处，P1-2 以清零为目标。
- 暗色 `color-scheme: dark` 保留，影响原生滚动条与表单控件。
- 图表 canvas 读值必须走 `getComputedStyle(document.documentElement).getPropertyValue('--c-*')`，并在 `data-theme`/`data-palette` 变化后重绘。

---

## 4. 阶段计划

每个阶段都按「目标 / 范围 / 验收 / 测试 / 文档 / 回退」六要素执行；阶段之间串行，阶段内任务可并行（仅限互不触碰同一文件的任务）。

### P0 · 冻结基线（0.5 人日）

- **目标**：拿到可对比的"改前"证据，避免"看起来没变"的争议。
- **范围**：四页 × 2 主题截图（1440×900、980×720），保存到 `docs/features/ui-redesign/evidence/before/`；记录当前测试基线结果。
- **验收**：截图齐全且能按页面对上；`npm run build`、`node scripts/test-config-projection.mjs`、`check-contrast.mjs`、`test-ui-density.mjs`、`test-ui-feedback.mjs`、`test-request-list.mjs` 全绿基线记录在案。
- **回退**：无代码改动。
- **产出**：`evidence/p0-baseline.md`（命令与结果原文，不复制到其他地方）。

### P1 · 令牌与配色地基（2 人日）

| ID | 任务 | 文件 | 验收 |
|----|------|------|------|
| P1-1 | 新增语义令牌与兼容映射；暗色与四套配色的 8 组合令牌 | `frontend/src/style/global.css` | 只改 CSS，不改模板；组件渲染与改前一致（除色值） |
| P1-2 | 删除 `color-mix` 依赖，改为每配色显式变量 | 同上 | `grep color-mix frontend/src` 为 0 |
| P1-3 | 图表五序列改读 `--c-*`，主题/配色变化后重绘 | `components/charts/HomeTrendChart.vue`、`CacheHitRateChart.vue` | 切换外观与配色后无需刷新即重绘，暗色可读；P1 先响应 `data-theme`，`data-palette` 由 P2 接入同一触发入口 |
| P1-4 | 对比度脚本参数化为 8 组合，阈值 4.5:1（正文）；大字号 3:1 | `frontend/scripts/check-contrast.mjs` | 8 组合全部 PASS，失败时打印组合名与 token |
| P1-5 | 增加令牌存在性断言（防止某配色漏定义 `--line` 之类） | `check-contrast.mjs` 内或新脚本 | 缺 token 时报错并指出组合 |

- **测试**：`node scripts/check-contrast.mjs`；`npm run build`。
- **文档**：令牌表补进 `design-analysis.md` §5bis（已存在，补 `--track` 等新变量）。
- **回退**：单提交可整体 revert；兼容映射保证任意时点界面可用。

### P2 · 外观与配色设置端到端（1.5 人日）

| ID | 任务 | 文件 | 验收 |
|----|------|------|------|
| P2-1 | Go 配置新增 `appearance.palette`，白名单归一化，缺省 `xuanshi` | `internal/backend/server/config/types.go`（`AppearanceConfig`、`NormalizeConfig`）、`internal/appearance/palette.go`（新） | 旧配置无该键 → `xuanshi`；非法值 → 默认，不报错 |
| P2-2 | 原生窗口底色按配色取纸色 | `internal/bridge/window.go`、`internal/app/runner.go` | 亮暗 × 四配色下窗口底色与 `--paper` 一致 |
| P2-3 | 前端归一化与生效：`normalizePalette`、`resolveEffectivePalette`、`applyAppearancePalette` | `state/configProjection.js`、`state/appState.js` | `documentElement.dataset.palette` 与实际选择一致 |
| P2-4 | 持久化与读取贯通 | `state/appState.js`（`persistUserConfig`、配置载入路径） | 重启后保持；切页不丢失 |
| P2-5 | 设置页控件：外观分段 + 配色样本 | `views/SettingsView.vue`、`components/ui/SegmentedControl.vue`（新，无依赖） | 键盘可达、`aria-pressed` 正确、即时生效 |
| P2-6 | 测试 | `internal/backend/server/config/*_test.go`、`internal/appearance/*_test.go`、`scripts/test-config-projection.mjs` | 先 RED 后 GREEN；覆盖缺省、非法、往返持久化 |

- **验收证据**：真实运行实例中切换 8 组合各一次并截图；重启一次验证保持；导出配置检查 `appearance.palette`。
- **回退**：`palette` 是新增可选字段，移除读取逻辑即回到 light/dark 行为。

### P3 · 外壳与导航（1 人日）

| ID | 任务 | 文件 |
|----|------|------|
| P3-1 | 顶栏结构：品牌、主导航、右侧状态；导航下划线选中态 | `layouts/MainLayout.vue`、`style/global.css` |
| P3-2 | 页面边距与栅格：桌面 32px、窄窗 24px；内容最大宽 1040px 左对齐 | `style/global.css` |
| P3-3 | 响应式断点：≤1080px 收起徽标数字、rail 收窄；980px 不横向溢出 | 同上 |
| P3-4 | 排版层级：kicker / h1 / h2 / 数字字体 | 同上 |

- **验收**：1440、1100、980 三个宽度无横向滚动；导航键盘可达；徽标与脏标记不丢。
- **测试**：`test-ui-density.mjs` 中与导航/边距相关的断言迁移（保留行为断言，改标记断言）。
- **回退**：MainLayout 单独提交，可单独 revert。

### P4 · 设置页（1 人日）

- **范围**：200px 分区导航 + 单列文档 + 编号分组 + 全宽分隔线；外观/配色行接入 P2；其余行保持既有控件与文案语义。外观选项统一为「跟随系统／亮色／暗色」三值 SegmentedControl；复用旧常量 `THEME_OPTIONS` 的「浅色／深色」标签不在本轮重排中回退（2026-11-19 主控裁定）。
- **验收**：四个分区可切换；每行「标签 / 说明 / 控件」对齐；禁用项（广告）保持禁用并给出原因；保存栏保留既有脏态行为。
- **测试**：沿用 `test-ui-feedback.mjs`；新增结构断言（编号分组、行对齐类名）；真实运行截图。
- **回退**：`SettingsView.vue` 单文件回退，不影响 P1/P2。

### P5 · 总览页（2 人日）

- **范围**：服务状态一行 + Hero 命中率 + 四列 KPI + 五线趋势图 + 250px 右栏（订阅本周用量 / 最近请求 / 运行信息）。
- **右栏数据口径（2026-11-19 确认）**：配额块用订阅账号本周用量（`usedPercent` + 重置时间），仅在已连接时显示；运行信息只保留系统代理状态、活跃模型数、监听地址/版本等已有事实，不显示启动时长与出站延迟；最近请求取请求列表最近 4 条。无订阅时配额块隐藏或显示「未连接」，不得出现示例数字。
- **价值口径（主控裁定，2026-11-19 P5 复核修正）**：Hero「本次会话价值」沿用现有价值估算合计（既有固定价常量 +「估算」说明）。工作区没有逐模型价格字段，**不显示「缓存节省」金额、不推导净额**；缓存只展示现有缓存读写 token 数，KPI 第 4 列用价值估算。原「净额公式」因无数据源撤销，不新增价格字段。
- **订阅用量口径（主控裁定）**：取 `state === "ready"` 且存在 `usedPercent` 的订阅账号，优先 active；显示「provider · 已用 X% · 重置时间」，多个可用账号各一行；无可用账号显示「未连接」，不出现示例数字、不跨 provider 估算 token 额度。
- **必须保留的行为**（逐条验收）：卡内启动/停止、`disabledReason` 文案、脏态门槛、打开 Cursor、配置入口、重置统计、请求范围切换。
- **验收**：运行态/停止态各截图；数据为空时 KPI 显示一致（不出现 `NaN`）；图表在暗色下可读；右栏在 980 宽下折叠到内容下方；配额块在无订阅时按上述口径降级。
- **测试**：`test-ui-density.mjs`（Home 段）与 `test-ui-feedback.mjs` 迁移；图表颜色断言改为读 token。
- **回退**：`Home.vue` + `HomeMetricsCard.vue` + `HomeAnalyticsPanel.vue` 三者同批提交。

### P6 · 模型页与来源归组（2 人日）

- **范围**：左侧来源 rail + 右侧按来源分组清单 + 「按来源 / 按厂商」切换 + 行内测试状态与开关；「自动同步 / 检查更新」入口保留但禁用并标「计划中」（2026-11-19 决策 D1），点击不产生请求。
- **来源映射（唯一真源）**：

| rail 项 | 判定 |
|--------|------|
| ChatGPT 订阅 | `credentialSource === "codex"` |
| xAI 订阅 | `credentialSource === "grok"` |
| API 密钥 | `credentialSource === "static"` |
| Claude 订阅 | 本次**不出现**（无来源）；接入页保留「暂不支持」占位 |

- **失效态**：来源账号全部失效 → 分组标题标「凭据已过期 · 去接入页重新登录」，行内标「不可用」，开关禁用但配置不删除（`Switch` 用 disabled，不写配置）。
- **验收**：数量一致（rail 计数 = 分组行数之和 = 模型总数）；无来源模型落入「API 密钥」；切换按厂商后分组正确；编辑器打开/保存行为不变；「自动同步 / 检查更新」入口为禁用态并标「计划中」，`aria-disabled` 正确、点击不发起请求。
- **测试**：`test-config-projection.mjs` 增加 `groupModelsBySource` 纯函数用例（先 RED）。
- **回退**：新增纯函数与视图层改动，可单独 revert；不改模型数据结构。

### P7 · 接入页（1.5 人日）

- **范围**：左 rail 两组（对外提供服务：共享入口、Cursor 接入；接入模型来源：ChatGPT 订阅、xAI 订阅、Claude 订阅〔暂不支持〕、API 密钥）；右栏按 01 账号 / 02 模型关联 / 03 已接入模型 分段。
- **行为保留**：Gateway 启停与公开模型编辑、Cursor 配置写入与运行状态、订阅登录/退出/导入、脏态提示与离开保护（`router/access.js` 不动）。
- **不做**：右栏「同步到模型页」开关与「新增/下线」计数——替换为「模型关联」只读说明 + 「到模型页查看」，避免承诺未实现能力。
- **验收**：六个 rail 项都可选中并切换右栏；订阅过期态与未支持态视觉可分；从模型页「去接入页」跳转落在正确项。
- **测试**：`test-ui-feedback.mjs` 相关断言迁移；真实运行截图（codex 已连接 / 过期两种）。
- **回退**：`AccessView.vue` + 右栏子组件同批提交。

### P8 · 收口（1 人日）

- 全量验证：`go build ./...`、相关包 `go test`、`npm run build`、五个脚本全绿。
- 非桌面收口已完成（`evidence/p8.md`）：全量命令、四页 × 8 组合、最小窗口与控制台分类。真实运行验收（8 组合应用内切换、重启保持、原生底色/写盘/订阅授权、OS 外观联动）需用户批准维护窗口后单独执行，未执行前不得标记 `accepted`。
- 文档：`design-analysis.md` 状态、`task/todo.md` 状态、`docs/process.md` 证据索引。
- 证据等级：没有真实运行证据的部分保持 `verified-partial`，不写 `accepted`。

---

## 5. 任务与依赖

```text
P0 ─┬─> P1 ─┬─> P2 ─┬─> P4
    │       │       ├─> P6（依赖来源映射）
    │       │       └─> P7
    └───────┴─> P3 ──┴─> P5
```

- P1 是硬前置：没有令牌，后续每页都要返工。
- P2 与 P3 可并行（文件不重叠）。
- P5、P6、P7 彼此独立，可分三批交付；每批完成后即可用、可回退。
- `P6` 的来源映射纯函数先写测试再接 UI。

---

## 6. 追踪矩阵

| 链路环节 | 需求锚点 | 设计锚点 | 任务 | 验收证据 | 状态 |
|---------|---------|---------|------|---------|------|
| 全站换肤 | 定稿令牌 | design-analysis §5/§5bis | P1-1…P1-3 | 8 组合截图 + 对比度脚本（216 项） | verified-partial |
| 配色可选可持久 | 用户 2026-11-18 追加 | §5bis 决策节 | P2-1…P2-6 | 8 组合预览 + 写盘测试；重启保持实拍待桌面验收 | verified-partial |
| 外壳一致 | §7 决策表 | 定稿四页 | P3-1…P3-4 | 三宽度截图 + 原生拖动/交通灯待桌面验收 | verified-partial |
| 设置页可读 | 同上 | `finals/settings.html` | P4 | 四分区截图；真实写盘待桌面验收 | verified-partial |
| 总览可决策 | 同上 | `finals/overview.html` | P5 | 布局/交互截图 + 合成指标；真实指标与启停待桌面验收 | verified-partial |
| 模型按来源定位 | 订阅与模型联动 | §7、六条规则 1/4/5 | P6 | rail 计数一致性 + 合成过期态截图；真实订阅数据待桌面验收 | verified-partial |
| 接入分清方向 | 接入两组决策 | §7 接入行 | P7 | 六项切换截图；真实授权待桌面验收 | verified-partial |
| 订阅自动同步 | 六条规则 1/2 | — | **未排期** | — | out-of-scope |

---

## 7. 独立事项：订阅→模型自动同步（建议单独立项）

定稿稿里出现的「自动同步 / 本次发现新增 2 / 无下线 / 立即检查更新」在现有代码中**没有任何后端支撑**：`subscriptionauth` 只保存账号与用量，不提供"该账号可用的模型清单"接口。要落地需要：

1. 为 codex / grok 各定义一个"可用模型清单"读取路径（协议探针，只读）；
2. 定义差异合并规则（新增默认停用、下线保留、用户设置优先、来源失效不删除）；
3. 定义写入模型适配器的边界（是否自动建 adapter、凭据如何引用）。

这属于新能力，建议作为 `docs/features/subscription-model-sync/` 独立立项，先出只读探针结果再定实现。本次 UI 只呈现"已接入的模型"，不承诺自动同步。

---

## 8. 验证与门禁

| 层 | 命令/方式 | 通过标准 |
|----|----------|---------|
| Go | `go build ./...`；`go test ./internal/appearance/... ./internal/backend/server/config/... ./internal/bridge/...` | 全绿 |
| 前端构建 | `npm run build` | 成功，无新增告警 |
| 投影/纯函数 | `node scripts/test-config-projection.mjs` | 全绿（含 palette 用例） |
| 对比度 | `node scripts/check-contrast.mjs` | 8 组合全 PASS |
| 密度/反馈/请求列表 | `test-ui-density.mjs`、`test-ui-feedback.mjs`、`test-request-list.mjs` | 迁移后全绿，且**无断言被删除**（只允许改写为等价或更强断言） |
| 浏览器 | chrome-devtools：1440×900 与 980×720；亮暗 × 四配色 | 无横向滚动、无控制台报错、关键交互可达 |
| 真实运行 | 构建并安装后用真实应用巡检 | 重启保持、窗口底色一致、图表重绘 |

**证据纪律**：每阶段只在 `docs/process.md` 留一处证据；`task/todo.md` 记状态与缺口；跨对象不借证据（浏览器截图不能证明配置已持久化）。

---

## 9. 风险与回退

| 风险 | 触发信号 | 处理 |
|------|---------|------|
| 980px 下双栏拥挤 | 出现横向滚动或文字换行破版 | P3-3 断点收窄 rail；必要时把 MinWidth 提到 1040（需用户决定） |
| 旧测试断言大面积变红 | 迁移批次出现 >20 条失败 | 按"行为断言保留、标记断言改写"逐条处理，禁止批量删除 |
| 硬编码颜色漏改 | 暗色下出现浅色块 | P1 后用 `grep -E '#[0-9a-f]{6}'` 巡检；剩余项逐个替换 |
| 图表不重绘 | 切换后仍是旧色 | 在 `applyAppearanceTheme/Palette` 里触发 chart `update()`；加断言 |
| 原生窗口白闪 | 切配色或缩放窗口露白边 | P2-2 与前端纸色取同一组值 |
| Safari 13 兼容 | `color-mix`、`:has` 等新语法 | P1-2 清零；新增 CSS 只使用已验证语法 |
| 配色对比度不足 | 脚本 FAIL | 调 `--ink-3` / `--accent`，不改阈值 |

**整体回退**：按阶段提交，任意阶段可独立 revert；P1 的兼容映射保证回退到 P0 前状态时组件无需同步回退。

---

## 10. 决策记录与开工结论（2026-11-19 已确认）

| 编号 | 决策 | 结论 | 影响 |
|------|------|------|------|
| D1 | 模型页「自动同步 / 立即检查更新」入口 | **保留但禁用，标「计划中」**（用户 2026-11-19 决策，覆盖本文件原建议「不保留」） | 入口可见、不可操作、不发请求；不承诺后端能力 |
| D2 | 最小窗口宽度 | **保持 980×640**，靠断点适配 | 980 下不得横向溢出；若实测仍拥挤，再升级用户决策 |
| D3 | 模型页「Claude 订阅」分组 | **不显示** | 模型页只有 ChatGPT / xAI / API 密钥三组；Claude 仅在接入页保留「暂不支持」占位 |
| D4 | 总览侧栏数据 | **改用真实数据** | 配额块改为订阅账号本周用量；运行信息去掉启动时长/出站延迟；最近请求走请求列表 |

### 10.1 主控裁定（2026-11-19，用户未反对即生效）

1. 页面边距以本计划 P3-2 为准：桌面 32px、窄窗 24px；总览/接入/设置定稿中的 40px 不采用。
2. 外观与配色持久化沿用现有主题语义：点击即时应用，点「保存设置」写盘；重启保持以保存为前提。
3. P1-3 先响应 `data-theme`，`data-palette` 在 P2 接入同一重绘入口。
4. 设置页语言选择器继续禁用并标「计划中」；定稿「设置实时生效」改为保存语义；广告项保持禁用。（2026-12-09 语言部分已被 §10.2 覆盖）
5. 缓存节省金额不显示、不推导净额；仅显示缓存读写 token 与既有固定单价价值估算（标明估算、非实际账单）。P5 取证确认无逐模型价格字段，撤销此前净额裁定：此前分析未核实承重数据源，属于分析错误，非已有功能。见 P5 修正口径。
6. P0 基线用 vite 预览 + 合成状态截图；真实 Wails 应用验收放 P8，需要维护窗口时升级用户。
7. 测试迁移只允许把标记断言改写为等价或更强断言，不得静默删除；主控逐条复核。
8. 上一轮「主按钮深绿 `#047857`」被新配色体系取代，主操作色改为各配色的 accent；其余旧决策（语言禁用、广告禁用、总览卡内启停、请求列表不动）继续有效。
9. `--ink-3` 按 P1 对比度门禁微调（亮色加深、暗色提亮），具体值见 `evidence/p1.md` §2.1；这是落地对定稿令牌的唯一色值偏离，其余令牌保持 `paper.css` 原值。

### 10.2 覆盖决策（2026-12-09）：设置页界面语言启用

- 用户当前要求启用设置页「界面语言」，覆盖 §10.1-4 中“语言选择器继续禁用”的决策；其余保存语义与广告禁用不变。
- 沿用现有四种语言（zh-CN/en-US/ja-JP/ru-RU）与既有 i18n runtime：切换即时应用、本机 localStorage 持久化（`manual`），不新增语言、不增加后端配置持久化或其他功能。
- 仅启用既有选择器并更新设置页说明；新增源串按现有术语补齐 en/ja/ru 译文，未做大规模人工翻译，§1.3-3 继续有效。
- 修复动态 locale 依赖与 `LocalizedText` 对象身份问题，使可见正文、组件属性与 aria-label 随切换即时更新；四语切换、刷新保持与 `locale:changed` 已在浏览器预览验证。
- 状态 `accepted`：本地实现、浏览器四语验证、构建安装（新 PID 1365，监听 18080/18090；备份 `/Applications/cursor-byok.app.bak-20261209-212252-lang`）与用户原生确认均完成；用户在运行实例设置页实际切换语言并确认正常。自动化原生点击/aria-label/localStorage 证据未补；en/ja/ru 部分既有条目译文为空回退中文，属既有翻译覆盖问题，不阻塞开关功能。证据：`evidence/language-switch.md`（§7 为属性/aria-label 修复轮，§8 为构建安装记录）。

开工结论：P0 启动；执行 pane `ui-redesign-executor`，按 `work-orders/p0.md` 起逐阶段下发。
