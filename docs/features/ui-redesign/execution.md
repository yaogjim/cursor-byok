# UI 重设计执行编排

- 状态：执行中（2026-11-19 开工）
- 方案真源：[plan.md](plan.md)（用户已确认）
- 设计真源：[design-analysis.md](design-analysis.md) ｜ 视觉定稿：[finals/](finals/)
- 决策记录：plan §10（D1–D4 与主控裁定）

## 1. 角色与流程

| 角色 | 位置 | 责任 |
|---|---|---|
| 主控 | 主 pane（`w2:p1`） | 拆阶段、下发工单、独立复核、迁移测试审查、文档收口、用户决策升级。**不在主 pane 写代码**：分析、讨论、决策、设计与验收留在主 pane，改代码/补断言/截图取证等执行动作一律下发执行 pane 承接（用户 2026-11-22 明确要求） |
| 执行 | Herdr pane `ui-redesign-executor` | 按工单实施、自测、留证、回报 |

每阶段流程：

1. 主控下发该阶段工单（`work-orders/pN.md`）。
2. 执行完成实现与自测，证据写入 `evidence/pN.md`，并在 pane 内回报 `PASS` / `BLOCKED` + 摘要 + 缺口。
3. 主控独立复核：读 diff、复跑构建/测试、核对截图与令牌。
4. 主控确认后才下发下一阶段；发现范围、语义或用户决策问题立即停手升级。

## 2. 共同纪律（每阶段适用）

1. **不 commit / 不 push**，不修改 git 历史；直接改工作区。
2. 只做当前工单；范围外问题只记录上报，不顺手修。
3. 不新增依赖；除 `appearance.palette` 与窗口底色所需改动外不改 Go/后端；不改路由结构、i18n 运行时、`build/config.yml`、发布配置；不改模型编辑器字段与校验逻辑。
4. 不降低既有测试覆盖：行为断言保留；旧标记/密度断言改写为等价或更强，不静默删除；找不到承接时停手上报。
5. 每阶段证据必须包含：改动文件清单、实际命令与原始输出摘要、grep 校验、未覆盖路径/缺口、截图路径。
6. 构建与契约测试统一在 `frontend/` 执行：
   - `npm run build`
   - `node scripts/test-config-projection.mjs`
   - `node scripts/check-contrast.mjs`
   - `node scripts/test-ui-density.mjs`
   - `node scripts/test-ui-feedback.mjs`
   - `node scripts/test-request-list.mjs`
7. 视觉检查使用浏览器预览（仅 UI，后端调用 404 属预期）：
   - 启动：`cd frontend && npm run dev -- --port 5199 --host 127.0.0.1`
   - 本机无头 Chrome CDP：`http://127.0.0.1:9223`，使用 chrome-devtools MCP。
   - 中文界面：`localStorage.setItem("cursor-client:locale:v1","zh-CN")` 与 `localStorage.setItem("cursor-client:locale-source:v1","manual")` 后刷新。
   - 外观：`document.documentElement.dataset.theme = "light" | "dark"`；跟随系统由设置页控件验证。
   - 配色：`document.documentElement.dataset.palette = "xuanshi" | "nuanbai" | "lengbai" | "zhongxing"`（P2 起）。
   - 路由：`#/`（总览）、`#/access`（接入）、`#/models`（模型）、`#/settings`（设置）。
   - 数据：优先复用前一批的合成状态注入；无法注入时记录「无后端空态」，不得声称真实数据。
8. 证据文字记录放 `evidence/pN.md`；截图放 `frontend/.ui-refresh-evidence/ui-redesign-pN/`（临时目录，不入库）。
9. 遇到改变业务语义、数据模型、权限、接口契约、用户可见措辞或需要选型的事项：**停手上报**，不自行决定。
10. 未实际运行的检查不得写「已验证」；只覆盖部分路径时写「已验证部分路径 + 未覆盖清单」。

11. **主控不写代码（用户 2026-11-22 要求）**：主 pane 只做需求分析、讨论、决策、设计验收与文档收口；源码/样式/断言修改、截图与隔离桌面取证等实施动作下发执行 pane。主控复核允许只读命令与复跑门禁；确需主 pane 动手时先说明并取得用户同意。P11 属一次越界（主 pane 直接实施），此后按本条执行。

## 3. 阶段队列

| 阶段 | 主题 | 状态 | 依赖 | 备注 |
|---|---|---|---|---|
| P0 | 冻结基线 | accepted（2026-11-19） | — | 16 张截图 + 六条命令全绿；图表挂载固化与空态已记录 |
| P1 | 令牌与配色地基 | accepted（2026-11-19） | P0 | 8 组合 216 项对比度 PASS、color-mix 清零、图表读令牌；ink-3 按门禁微调 |
| P2 | 外观与配色端到端 | verified-partial（主控代码与预览复核通过） | P1 | 真实 Wails 底色、保存/重启与 OS 外观联动待维护窗口 |
| P3 | 外壳与导航 | verified-partial（主控代码与预览复核通过） | P1 | 三宽度与导航已验证；真实 Wails 外壳、Windows 按钮待维护窗口 |
| P4 | 设置页 | verified-partial（主控代码与预览复核通过） | P2 | 四分区单列文档；真实写盘/系统开关待维护窗口 |
| P5 | 总览页 | verified-partial（主控代码与预览复核通过） | P2、P3 | 真实字段映射；缓存节省金额按取证撤销；真实启停待维护窗口 |
| P6 | 模型页与来源归组 | verified-partial（主控代码与预览复核通过） | P1 | 来源 rail 默认、两轴并存、检查更新禁用；真实订阅数据待维护窗口 |
| P7 | 接入页 | verified-partial（主控代码与预览复核通过） | P1 | 两组 rail、右栏 01/02/03；真实授权与写盘待维护窗口 |
| P8 | 收口（非桌面） | verified-partial | P4–P7 | 全量验证、四页 × 8 组合、最小窗口与控制台分类、文档收口已完成 |
| P8-D | 真实桌面验收（隔离副本） | verified-partial（安全范围通过） | P8 | 四页三宽度、9 组合即时切换、保存/重启保持与未保存回退、写盘；像素级视觉与后端联动受权限/端口限制未覆盖 |
| P9 | 首轮真机反馈修订 | verified-partial | P8-D | 默认暖白、Hero 合并、导航/滚动/底栏修复；主控返工与证据见 evidence/p9.md，默认窗口后由 P10 覆盖 |
| P12 | 细节收口 | verified-partial（展示范围主控复核通过；独立门禁及最终六组浏览器/隔离桌面证据见 evidence/p12.md §8，真实数据/原生截图等缺口保留） | P11 | 工单 work-orders/p12-polish.md；总览活跃度入页、Tab 去胶囊、接入/模型/设置去重复标题、保存栏收进内容列 |
| P10 | 小窗口与四视图切换 | verified-partial（主控复核通过，未提交） | P9 | 工单 work-orders/p10-compact-tabs.md；执行实施 + 主控返工（Tab 重复点击、Hero 节奏摘要）后证据见 evidence/p10.md §9 |

P11：主控按用户追加确认直接实施，范围与证据见 `evidence/p11.md`。删除总览右栏、Hero 三列、三分析 Tab 靠右、模型/设置保存栏统一；浏览器 24 组合及 50 条合成请求内部滚动通过、六条前端门禁通过。`verified-partial`，本轮未重跑 Wails 桌面或真实数据。订阅授权独立卡已确认保留压缩，覆盖下表 P10 的旧待决记录。未提交。

## 4. 证据索引

| 阶段 | 证据记录 | 主控复核结论 |
|---|---|---|
| P0 | `evidence/p0-baseline.md` | accepted：主控复跑六条命令全绿；16 张截图逐张抽查；无生产代码改动。既有现象：图表画布挂载固化（P1-3 处理）、无后端空态。 |
| P1 | `evidence/p1.md` | accepted：主控复跑六条命令全绿；216 项对比度 PASS；`color-mix` 0；五条图表序列读令牌。偏离：`--ink-3` 因 4.5:1 门禁微调（亮色加深、暗色提亮），见证据 §2.1；i18n 生成文件随构建更新。 |
| P2 | `evidence/p2.md` | verified-partial：主控审阅 Go/前端 diff、bindings 双参数签名与控件；独立复跑 Go build、三包测试、六条前端命令及 diff --check 均 exit 0；抽查亮/暗截图。真实 Wails 保存/重启、原生底色与 OS 联动待维护窗口，不以预览替代。 |
| P3 | `evidence/p3.md` | verified-partial：主控审阅 MainLayout/CSS/断言 diff，独立复跑六条前端命令与 diff --check 全绿，抽查首页 1440 与设置 980 暗色焦点截图。认可 1040 不裁双栏壳、导航去图标、保留未消费 tabbar-bg；真实 Wails 与 Windows 缺口见证据 §10。 |
| P4 | `evidence/p4.md` | verified-partial：主控审阅 SettingsView/样式/断言 diff 与旧→新映射，独立复跑六条前端命令及 diff --check 全绿，抽查 basic 1440 与 network 980 截图。认可设置项全保留、危险操作仍留原分区；主题标签统一为 跟随系统/亮色/暗色（plan P4 已记）。 |
| P5 | `evidence/p5.md` | verified-partial：主控复核字段映射（无逐模型价格，撤销缓存节省净额）、独立复跑六条命令；退回统一配额重置时间为 MM-DD HH:mm 并复查截图；真实 Wails 与真实业务数据待维护窗口。 |
| P6 | `evidence/p6.md` | verified-partial：主控审阅纯函数、ModelConfig diff 与两支截图，独立复跑六条前端命令及 diff --check 全绿；认可失效态仅分组提示、拖拽限全局视图、检查更新不发请求；真实桌面/订阅数据待维护窗口。 |
| P7 | `evidence/p7.md` | verified-partial：主控审阅 AccessView diff、独立复跑六条前端命令与 diff --check 全绿，抽查 codex 1440 与 gateway 980 截图；认可 API 密钥只读项（撤回 accessSourceFocus 方案）、rail 订阅状态不臆造；模型页按来源直达链接与面板内账号变更即时刷新登记为缺口。 |
| P10 | `evidence/p10.md` | verified-partial：主控独立复跑六条前端门禁、go build/三包测试与 diff --check 全绿；浏览器实测四 Tab 点击/键盘、页码与筛选保持、接入滚到底；隔离桌面默认 980×650/总览/重入总览。返工两处已修并补断言。缺口：桌面原生截图、真实订阅/后端数据、订阅授权卡合并待用户确认。未提交。 |
| P8-D | `evidence/p8-desktop.md` | verified-partial（安全范围通过）：主控复核隔离方案（独立 HOME/TMPDIR、临时包标识、空 PATH 阻断 osascript）、真实数据前后哈希一致；补英/日/俄 128 条译文后主控独跑扫描构建与五条门禁全绿。缺口：原生截图/底色、带后端控制台、真实授权、OS 外观。 |
| P8 | `evidence/p8.md` | verified-partial（非桌面）：主控独立复跑 go build、三包 go test、六条前端命令与 diff --check 全绿；孤儿扫描 HomeMetricsCard/color-mix 为 0；32 次组合读数与两宽度无页面溢出、控制台仅已知无后端错误。真实桌面验收未执行。 |

## 5. 真实桌面验收（2026-11-19 用户要求提交前执行）

P0–P7 与 P8 非桌面部分已在隔离预览复核。以下需在真实 Wails 应用中执行；未全部覆盖前整体保持 `verified-partial`：

1. 8 组合应用内切换（设置页真实点击）并重启保持；未保存重启回退。
2. 原生窗口底色 8 组合；切配色/缩放无白边。
3. 三宽度（1440/1100/980）四页巡检、最小窗口与原生滚动。
4. 原生写盘：设置保存、模型启用/排序、从模型页到接入页的业务跳转。
5. 订阅授权：真实账号连接、过期态、导入 auth.json/sub2api。
6. OS 外观切换联动、mac 交通灯避让、Windows 最小化/关闭按钮。
7. 带后端环境下的控制台复核。

执行结果（2026-11-19）：见 `evidence/p8-desktop.md`。第 1、4 项通过（写盘为外观保存与日志保留天数；模型启用/排序未执行）；第 3 项通过（由隔离副本验证）；第 2、5、6、7 项未覆盖（权限、端口、安全边界）。

启动方式与截图要求沿用各阶段工单；证据写入 `evidence/p8-desktop.md`。

本轮由执行 pane 实施、主控复核：使用当前分支构建与隔离 HOME，不退出或替换已运行的安装版，不修改真实应用数据、Cursor 数据、账号授权、OS 外观、登录项或系统代理。先核实隔离与启动副作用；安全可执行项目实际交互，其余明确登记缺口。用户的「commit 前先跑一遍真实桌面验收」不作为绕过安全边界或验收失败仍提交的授权。
