# P12 · 细节收口（总览活跃度、Tab、三页标题与保存栏）

- 下发：2026-11-23，主控 pane
- 用户确认：示意图 `preview/p12-mock.html`（`preview/p12-mock.png`）；三个待确认点均取推荐方案
- 状态：待实施
- 证据：`evidence/p12.md`；阶段状态回填 `execution.md` §3
- 纪律：不 commit / push；不新增依赖；不动 `build/*` 版本文件、`docs/features/ui-redesign/evidence/p8-desktop.md` 等既有无关改动；不改指标口径、保存语义、请求筛选分页；不操作安装版 `/Applications/cursor-byok.app`、真实 `~/.cursor-local-assistant-v2` 与真实账号凭据

## 0. 用户确认口径

1. 总览只放「近 52 周活跃度」热力图，不加最近请求摘要。
2. 请求页 Tab 选中态用「文字 + 2px 下划线」，与顶部导航一致；不用胶囊。
3. 接入页两段说明**保留**，各自并成一行，文案不改写。

## 1. A · 总览：活跃度入页，删除 Tab

现状：`HomeAnalyticsPanel.vue` 的 `v-else` 分支渲染近 52 周热力图，由 `view === 'activity'` 驱动；`OverviewMetrics.vue` 的 Tab 为四项（总览 / 趋势 / 活跃度 / 请求）；Hero 下方是空白。

要求：

- `HOME_VIEW_TABS` 改为三项：总览 / 趋势 / 请求。默认仍 `overview`。删除「活跃度」项，不保留不可见占位。
- 新增 `frontend/src/components/home/ActivityHeatmap.vue`，把现有热力图标记原样迁入，保持：
  - 标题「近 52 周活跃度」、星期标签、「少 / 多」图例、月份标签；
  - 单元格 `title="${date}: N 次调用"`、`role="img"` 与 `aria-label="近 52 周每日调用次数"`；
  - loading「加载中...」、empty「暂无近 52 周活跃度数据」、error + 重试（`retry` 事件）。
  - 色阶继续用 `state/homeMetrics.js` 的 `activityLevel` / `buildActivityCells` / `isActivityEmpty`，不复制算法，不新增依赖。
- 热力图放在 Overview 分支 Hero 之下，放在面板内容里，不放进 Hero 栅格；外层保留与内容区一致的宽度与 12px 上间距。区块是内容而不是卡片套卡片：可用细分隔或留白，不加大阴影/厚重卡片。
- 数据接线：`Home.vue` 已有 `activityDaily / activityLoading / activityError / loadActivityDaily`，把它们传给 `OverviewMetrics`，再由后者传入 `ActivityHeatmap`；`retry` 事件回到 `loadActivityDaily`。不得新增第二份加载逻辑或 watch。
- `HomeAnalyticsPanel.vue` 删除 activity 分支、`近 52 周活跃度` 的 `panelTitle` 分支以及 activity 相关 props / emit；`v-else` 仅剩趋势。请求分支不动。
- `Home.vue:handleHomeViewChange` 允许值改为三项，移除 `"activity"`；重复点击保护、请求筛选保持逻辑不变。
- 离开并重进 Home 仍默认总览；刷新/重置仍会重载活跃度数据（现有 `handleRefreshMetrics` / `handleResetMetrics` 已含 `loadActivityDaily`，行为保持）。

## 2. B · Tab 行：去胶囊、收紧间距

适用 `OverviewMetrics.vue` 的共同头部与 `global.css` 中的 `.home-view-tabs`。

- 四个（现三个）Tab 为纯文字：去背景、边框、圆角、内边距造成的胶囊外观；未选中用弱化文字色，hover 提亮。
- 选中：墨色 + 600 字重 + 2px 墨绿（`var(--accent)`）下划线；下划线紧贴文字底部。
- 行结构：总览在左，趋势/请求与右侧刷新、重置同排，用 `margin-left:auto` 分组（保留现结构）；整行底部一条 1px 分隔线（建议 `color-mix(in srgb, var(--ink) 22%, transparent)`），下划线在分隔线之上。
- 垂直节奏：Tab 文字到分隔线约 8px；分隔线到内容约 12px。不得再出现 30px 以上的空档，也不得把 总览 挤到下一行。
- 键盘、roving tabindex、`aria-selected`、`aria-controls`、`role=tablist/tabpanel` 全部保持；`aria-label="统计视图"` 保留。

## 3. C · 接入：删标题，两处说明各一行

- `AccessView.vue` 删除 `.page-title-row`（含 `接入中心`）。该行无其他内容，删除后页面从 `.access-split` 开始。
- 左栏分组头：`group.title` + ` · ` + `group.note` 同一行，note 用次要色；文案与标点不改写。窄宽允许换行，不截断。示意稿 `preview/p12-mock.html` 中该行（宽度约 1960 截图像素的一半）为单行；实际 980 宽窗口下若确实放不下，以完整文案换行为准，不缩字号、不截断、不改写文案。
- 右栏段落头：现有 `01 配置` 与 `configSectionCopy` 并成一行（`01　配置 · 共享入口的启用、监听地址与公开模型。`）；Cursor 分支同样处理；序号 01 与全部配置内容保留。
- 结构、rail、卡片、滚动与 02/03 区块不动。

## 4. D · 模型：删标题，保存栏收进列表列

- `ModelConfig.vue` 删除 `.page-title-row`（含 `模型管理`）。
- 底栏 `.config-action-bar` 从 Card 末尾移入 `.model-main`（列表列）内部、列表滚动区之后，使其：
  - 左缘与列表列左缘对齐（即 rail 右缘 + gap），不再横跨 rail；
  - 底部右侧圆角跟随卡片，左/上保持直角（`border-radius: 0 0 var(--radius-card) 0`）；
  - 背景/边框/内边距沿用 card-foot 令牌；列表滚动时底栏固定可见（`.model-main` 已是 flex column + `min-height:0`，滚动在 `.compact-card-body`）。
  - `layout--single` / 窄宽单列时恢复整行宽与底部双圆角。
- 状态文案、重新加载、保存按钮与禁用条件、点击处理全部不变。
- 980×650、980×640、1440×900 下确认底栏不被裁切、不被列表覆盖、保存后状态可读。

## 5. E · 设置：删基本设置标题，保存栏收进详情列

- `SettingsView.vue` 删除 basic 分区的 `.settings-heading`（`基本设置` + `界面偏好、启动窗口、广告与更新`）。其他三个分区标题按要求保留（本轮不做一致性扩展，作为观察项回报）。
- 删除后不得留下悬空的 `aria-labelledby="settings-basic-title"`：改为指向实际存在的标签，或移除该属性。其他分区引用不动。
- 保存栏移入 `.settings-detail` 列内、滚动区之后：
  - `.settings-detail` 改 flex 列；内容滚动交给内层容器（原 `overflow-y:auto` 移过去），底栏固定在详情列底部可见；
  - 底栏宽度 = 详情列减去左右 `var(--page-pad-x)`，圆角 12px，背景 `var(--color-card-foot)`、上边框 `var(--color-surface-muted)`；内容左右内边距与文档一致；
  - 980×650 下详情列仍有可滚动高度，底栏不遮住最后一项（可滚动到底看到最后一个设置项与底栏不重叠）。
- 保存状态、重新加载、保存按钮与禁用条件不变。

## 6. F · 断言与迁移（不得降低覆盖）

先补/改结构断言并确认 RED，再实施。至少覆盖：

- 三 Tab：`overview/trend/requests`，无 `activity`；不允许四标签断言残留。
- 总览分支含 `ActivityHeatmap`，且热力图在 `view === 'overview'` 分支内；`role="img"`、日期 title、loading/empty/error 保留。
- 分析面板不再渲染活跃度、不再接收 activity props。
- `.home-view-tabs` 无胶囊（无 background/border 的按钮规则）、选中下划线、行分隔线、8/12px 节奏。
- 接入、模型无 `page-title-row` / 对应标题；接入两处说明为单行结构。
- 模型底栏位于 `.model-main` 内；设置底栏位于 `.settings-detail` 内，`overflow` 责任迁移后仍可滚动。
- 旧 P5/P9/P10 断言若因结构变化失效，迁移为等价或更强者；找不到承接时停手上报，不静默删除。

命令（`frontend/`）：

```
node scripts/test-ui-density.mjs
node scripts/test-ui-feedback.mjs
node scripts/test-request-list.mjs
node scripts/test-config-projection.mjs
node scripts/check-contrast.mjs
npm run build
```

仓库根：`go build ./...`、`go test ./internal/appearance/ ./internal/bridge/ ./internal/backend/server/config/`、`git diff --check`。`npm run build` 含 i18n 扫描；若 `catalog.json` / locales 变化，如实记录，不手改译文、不删键，除非扫描本身产生。

## 7. 浏览器验证（必须实际点击）

启动 `cd frontend && npx vite --port 5199 --host 127.0.0.1`，CDP 无头 Chrome；`localStorage` 设 zh-CN 后刷新。

- 980×650、980×640、1440×900 × light/dark 暖白：总览三项 Tab 渲染、点击与键盘（ArrowLeft/Right/Home/End）切换、只有当前面板可见；总览无页面级纵向滚动（`documentElement.scrollHeight === innerHeight`），热力图可见（有数据或明确空态）。
- 请求页：筛选/翻页仍工作；长列表只在内容区滚动（可注入标记为 synthetic 的 50 行，不得冒充真实数据）。
- 接入：两处说明均为「标题 · 说明」同一段落、完整文案不截断；右栏在 980 宽应为单行，左栏若放不下允许自然换行（记录实际行高）；rail 仍可滚动到 02/03。
- 模型：底栏在列表列下且可见；切换来源/搜索后仍可见。
- 设置：四个分区切换，底栏在详情列内；滚动到最后一个设置项，底栏不遮内容。
- 截图放 `frontend/.ui-refresh-evidence/ui-redesign-p12-*.png`（临时，不入库），并在证据中列路径。

## 8. 原生桌面（尽力而为，缺则如实记缺口）

沿用 P8/P9 隔离方法：独立 HOME/TMPDIR、空 PATH、临时 bundle id 构建副本；确认默认 980×650 下总览无外层滚动条、模型/设置底栏归属正确。无权限或不可执行时不得用浏览器结果代替，记为 env 缺口。

## 9. 证据与回报

`evidence/p12.md` 必须包含：改动文件清单、RED→GREEN 的断言对、每条命令原始输出摘要、浏览器读数（尺寸/主题/Tab/scrollHeight/底栏矩形）、截图路径、未覆盖路径与分类缺口（feature / test / data / env / permission-secret / product-decision）、当前 `delivery_status`（有真实缺口则为 `verified-partial`，不得写 accepted）。

回报格式：`PASS` 或 `BLOCKED` + 一句话摘要 + 证据路径 + 缺口清单。范围外问题只记录，不顺手修。
