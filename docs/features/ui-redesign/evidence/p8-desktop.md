# P8-D · 真实桌面验收证据（隔离副本）

## 结论与边界

- 工单：`../work-orders/p8-desktop.md`；日期 2026-11-19。本文件取代此前的启动前 BLOCKED 预检记录，保留并更新其权限结论。
- 结果：**PASS（安全可执行的桌面范围）**，整体仍为 **`verified-partial`**。真实 Wails 副本、隔离 HOME/TMPDIR、原生窗口尺寸、四页真实路由、8 组合外观、保存/重启保持、未保存回退、另一项设置写盘与重启生效均已实际执行。
- 未覆盖：原生窗口底色像素与白边、mac 交通灯视觉避让、OS 外观切换、真实订阅授权、模型启用/排序、带后端控制台、原生鼠标点击与桌面截图（原因见 §2、§9）。
- 未 commit/push；未改生产源码、测试期望或其他文档；未操作安装版、真实应用数据、Cursor 数据、账号、系统外观、登录项或系统代理。

## 1. 与用户前提不一致的事实（以实测为准）

用户指示「屏幕截图与 Send Events 不需要辅助功能/屏幕录制授权」。实测不成立：

| 探测 | 命令 | 结果 |
|---|---|---|
| 外部进程截他人窗口 | `screencapture -x -l 1432 /tmp/probe.png`（Finder 窗口） | `could not create image from window`，无文件 |
| 同进程自建窗口截图 | Swift `CGWindowListCreateImage` 截本进程 300×228 窗口 | 成功，文件 300×228，证明 API 与图像写入链路正常 |
| 外部进程截他人窗口（Swift） | 对 Finder 与测试窗口各调用一次 `CGWindowListCreateImage` | 均返回 `nil` |
| 辅助功能只读 | `AXUIElementCopyAttributeValue` 读 Finder 窗口 | `-25211`（kAXErrorAPIDisabled） |
| 权限预检 | `AXIsProcessTrusted()` / `CGPreflightScreenCaptureAccess()` | `false` / `false` |

结论：本机当前驱动进程没有屏幕录制与辅助功能授权，因而**无法取得任何窗口像素**，也无法通过 AX/System Events 点击或截图确认选中态。按指示没有请求或变更系统权限，未改用其他已授权应用代做。因此本轮**没有桌面截图**，也没有原生鼠标点击；交互改为在被隔离副本的真实 WKWebView 内调用原生 DOM `click()`（真实 Vue 处理器 → 真实 Go 绑定），窗口尺寸经 Wails 运行时 `Window.SetSize` 调整真实原生窗口，见 §3。

## 2. 实际运行方式与环境

构建（仓库根，构建产物注入仅测试用的驱动脚本，不改源码）：

```sh
cd frontend && npx vite build --mode production        # dist 产物；未触发 i18n 扫描改写（受跟踪文件 mtime 未变）
# 注入：dist/index.html 增加早期 console 拦截内联脚本 + 末尾 <script type="module" src="/__p8d_driver.js">
go build -o "$TESTROOT/P8DTest.app/Contents/MacOS/cursor-byok" .   # 仅既有 linker warning
codesign --force -s - --identifier com.cursor.p8d-test "$TESTROOT/P8DTest.app"
```

运行（直接执行包内二进制，不用 `open`，保证环境变量生效）：

```sh
env -i HOME="$TESTROOT/home" TMPDIR="$TESTROOT/tmp" PATH="$TESTROOT/bin" \
  LANG=zh_CN.UTF-8 USER=yaogj LOGNAME=yaogj SHELL=/bin/zsh \
  "$TESTROOT/P8DTest.app/Contents/MacOS/cursor-byok"
```

- `$TESTROOT`：`/tmp/p8d.zQExfl`（结束后删除）。`PATH` 指向空目录，是刻意的隔离：阻断应用启动链调用 `osascript`/`open` 等外部助手，避免对 System Events 发起自动化授权请求，也避免触碰真实 Cursor。
- 四次启动：1 首次（空 `config.yaml`）→ 2 重启验证保持并做未保存修改 → 3 重启验证回退并写入保留天数 → 4 重启验证两项写盘持久化。驱动通过 WebView `localStorage` 的启动计数区分阶段，结果经 Wails Clipboard 运行时输出（`P8D:<n>:DONE`），结束前已恢复用户剪贴板原内容（原为空）。

## 3. 隔离证明

| 项目 | 实际值 | 判断 |
|---|---|---|
| HOME | `/tmp/p8d.zQExfl/home` | 应用全部数据写入 `<home>/.cursor-local-assistant-v2/`（config.yaml、logs、data/ca.*）；真实 `~/.cursor-local-assistant-v2` 前后哈希一致 |
| TMPDIR | `/tmp/p8d.zQExfl/tmp` | 单实例锁落在测试 TMPDIR；未向安装版发送第二实例通知，安装版日志未见「检测到实例请求」 |
| 应用标识 | 临时包 `com.cursor.p8d-test` | 与安装版 `com.cursor.wuxianxubei` 不同 |
| WebKit 数据 | 真实 `~/Library/WebKit/com.cursor.p8d-test`（WebKit 不跟随 HOME） | 与安装版目录不重合；测试后已删除该目录。本地存储确实写入 `p8d.launch=1`、`p8d.result.1`，证明落盘而非仅内存 |
| 钥匙串 | `security find-certificate -a -c "Cursor BYOK Local CA"` 仅 2 张，notBefore 分别为 2026-08-19/08-28 | 均非本次生成；隔离副本 CA（sha256 `1E:DA:…`，`data/ca.crt`）**未**进入钥匙串 |
| 端口 | 安装版 84972 始终监听 127.0.0.1:18090/18080 | 测试副本未绑定端口：自动起服在 `inspect_cursor_settings` 即失败 |
| 启动副作用 | 日志：`start service failed step=inspect_cursor_settings err=…"osascript": executable file not found in $PATH` | 未进入 Cursor 状态判断、未写 Cursor settings、未退出/重启 Cursor、未启动 backend/proxy |

**需主控知悉的启动副作用**：第一次启动（16:23，PATH 未收紧）应用在 `decideCursorStart` 中确实执行了
`osascript -e 'tell application "System Events" to return (count of (every process whose bundle identifier is "com.todesktop.230313mzl4w4u92")) as integer'`，
该子进程阻塞数秒（符合等待 Automation 授权对话框的表现），随后被我们终止；应用自身日志无其它动作。此后所有启动改为空 PATH，`osascript` 立即失败，未再触发任何 Apple Event。本次未对任何授权对话框作出允许操作；若用户屏幕上曾出现“cursor-byok-p8d-test 想要控制 System Events”的提示，可拒绝或忽略。

## 4. 四页与三档窗口宽度（真实原生窗口）

`Window.SetSize`（Wails 运行时对象 6/方法 33）调整原生窗口后，`Window.Size` 与 `CGWindowListCopyWindowInfo` 核对：

| 请求 | `Window.Size()`（内容） | CGWindow 窗口（含边框） | 四页路由点击结果 |
|---|---|---|---|
| 1440×900 | 1440×900 | 1440×900 | `#/`、`#/access?client=gateway`、`#/models`、`#/settings` |
| 1100×720 | 1100×720 | 1100×720 | 同上 |
| 980×640 | 980×640 | — | 同上 |
| 默认启动 | 1099×719 | — | — |

四页 × 三档共 12 次巡检，`documentElement.scrollWidth = innerWidth`（1441/1101/981，含 1px 边框差）、`body.scrollWidth` 相同，**无页面级横向溢出**；标题元素随路由切换（Overview→Access→Model→Settings），`aria-current` 落在对应导航项。窗口缩放只使用运行时原生接口，未使用 CSS 伪造。

## 5. 设置页真实点击：8 组合 + 跟随系统

在设置页点击 `SegmentedControl` 与 `PalettePicker` 的真实按钮（`aria-pressed` 同步变化）：

| 组合 | dataset.theme | dataset.palette | 计算 `--paper` | 横向溢出 |
|---|---|---|---|---|
| 跟随系统 | light | xuanshi | #f7f3ea | 否 |
| 亮色 + 宣纸 · 朱砂 | light | xuanshi | #f7f3ea | 否 |
| 暗色 + 宣纸 · 朱砂 | dark | xuanshi | #15120e | 否 |
| 亮色 + 暖白 · 墨绿 | light | nuanbai | #f6f5f1 | 否 |
| 暗色 + 暖白 · 墨绿 | dark | nuanbai | #131511 | 否 |
| 亮色 + 冷白 · 松针 | light | lengbai | #f5f6f3 | 否 |
| 暗色 + 冷白 · 松针 | dark | lengbai | #0f1413 | 否 |
| 亮色 + 中性 · 靛蓝 | light | zhongxing | #f4f4f1 | 否 |
| 暗色 + 中性 · 靛蓝 | dark | zhongxing | #101315 | 否 |

与 `evidence/p1.md` §2 的令牌表逐项一致。每次切换都触发了应用自身的 `SetAppearanceTheme` 绑定（真实 Go 服务调用）；**原生窗口底色与缩放白边无法观测**（§2），登记为缺口，不声称验证。

## 6. 保存、重启保持、未保存回退

| 阶段 | 操作 | 观测 |
|---|---|---|
| 1 | 选 暗色 + 暖白 · 墨绿，保存按钮由可用变灰，提示「Settings on this page saved」（英文界面） | 隔离 `config.yaml` 写入 `appearance.theme: dark`、`appearance.palette: nuanbai` |
| 2 | 重启 | 页面恢复 dark/nuanbai，`--paper #131511`，两个控件 `aria-pressed` 正确，保存按钮为灰（无脏标记） |
| 2 | 改为 亮色 + 冷白 · 松针，**不保存** | 界面即时 light/lengbai、`--paper #f5f6f3`，保存按钮可用、导航出现未保存点 |
| — | 直接退出 | `config.yaml` 仍未变（mtime 16:25:02，内容 dark/nuanbai），说明未保存修改未落盘 |
| 3 | 重启 | 界面回到 dark/nuanbai，保存按钮灰；缓存键被回读配置覆盖，未滞留未保存外观 |
| 3 | 会话与日志：保留天数 7→30，保存 | `config.yaml` 写入 `observability.retentionDays: 30`，保存按钮回落为灰，提示「Settings on this page saved」 |
| 4 | 重启 | 外观仍 dark/nuanbai；保留天数输入框初值即 30、无脏标记，保存按钮灰 |

即：**保存 → 重启保持**、**未保存 → 重启回退**、**另一项可见设置写盘并重启生效**三条链路均在真实桌面副本完成。

## 7. 控制台

在页面头部安装早期拦截（`console.error/warn`、`window.onerror`、`unhandledrejection`），四次启动结束时读取：

| 启动 | errors | warns | unhandled |
|---|---|---|---|
| 1（四页/8 组合/保存） | 0 | 0 | 0 |
| 2（保持 + 未保存修改） | 0 | 0 | 0 |
| 3（回退 + 保留天数保存） | 0 | 0 | 0 |
| 4（持久化复核） | 0 | 0 | 0 |

注意：这是页面控制台，不是 Go 日志；Go 日志中预期出现一条 `start service failed step=inspect_cursor_settings`（§3 的隔离结果），不属于页面错误。**带后端环境的控制台未覆盖**（本次后端未启动）。

## 8. 文件与截图

证据目录（gitignored，`git check-ignore` 确认）：`frontend/.ui-refresh-evidence/ui-redesign-desktop/`

| 文件 | 内容 |
|---|---|
| `phase1.txt`～`phase4.txt` | 四次启动的完整驱动结果（原始 `P8D:<n>:DONE` JSON） |
| `app.log`、`app2.log`～`app4.log` | 四次启动的 Go 日志（已扫描，无 token/secret/apiKey 命中） |
| `before.txt`、`after.txt` | 启动前/后的进程、端口、WebKit 目录、真实文件哈希、钥匙串计数快照 |
| `isolated-config.yaml` | 隔离副本最终配置（外观 dark/nuanbai、保留天数 30） |
| `injected-driver.js`、`injected-index.html` | 仅测试副本使用的注入物，供复核 |
| `webkit-localstorage-p8d.txt` | 隔离 WebView 本地存储中的 `p8d.*` 键（阶段计数与结果） |

**截图：无**。两次对测试窗口的尝试均被系统阻断（§1），未用浏览器截图替代。

## 9. 缺口与分类

- **permission-secret gap（承重）**：无屏幕录制/辅助功能授权 → 无桌面截图、无原生鼠标键盘事件、无法读取原生窗口底色与白边；mac 交通灯视觉避让只由 P3 的结构与预览证据支撑，本轮未验证。
- **env gap**：后端与代理未启动（安装版占用 18090/18080；按指示不得换端口、不得重启安装版），因此「带后端控制台」「服务启停」「Gateway」未验证；Windows 窗口按钮不适用本机。
- **data gap**：隔离配置为默认值 + 测试改动，无真实模型、订阅账号、请求或指标；模型页启用/排序、模型→接入跳转未执行。
- **product-decision gap**：OS 外观切换、真实账号授权、auth.json/sub2api 导入按限制未执行。
- **test gap**：桌面交互由注入脚本在真实 WebView 内驱动，非原生鼠标；阶段计数依赖 WebView localStorage；该驱动未纳入持久化测试体系。
- **i18n 观察（建议主控判定是否登记为 P0–P7 回归）**：英文界面下导航正常（Overview/Access/Model/Settings），但「亮色」「暗色」显示中文。原因是本次工作区对 `en-US.json` 新增的 69 个键值为空串（ja-JP/ru-RU 亦有新增空值；三语累计空值 128/414/414），运行时回退到中文源串。该现象由本轮真实桌面（英文系统语言）首次暴露，未修改任何语言文件。

## 10. 进程清理与真实数据前后对照

- 测试进程：四次启动均以 SIGTERM 结束，`pgrep -fl 'P8DTest|p8d-test'` 无残留；自动起服未产生 backend/proxy 子进程；第一次启动遗留的 `osascript` 子进程已单独终止。
- 临时根 `/tmp/p8d.zQExfl` 已删除；真实 `~/Library/WebKit/com.cursor.p8d-test` 已删除；剪贴板已恢复原内容（0 字节）。
- 安装版 PID 84972 与 Cursor PID 84662 全程存活；18090/18080 仍由安装版监听。
- 真实数据哈希（启动前 = 结束后）：
  - `~/.cursor-local-assistant-v2/config.yaml` `3739756…b90321`
  - `~/Library/Application Support/Cursor/User/settings.json` `cd3aefc…4ea29a`
  - `~/Library/Application Support/Cursor/User/globalStorage/state.vscdb` `a190649…8f03e4`
- 钥匙串证书数量与生成时间未变（§3）。

## 11. 状态

- 安全可执行的桌面验收项：**通过**。
- 整体交付：仍为 **`verified-partial`**；剩余缺口集中在像素级视觉、后端联动、真实账号与模型操作。这些缺口不能由本记录推出通过，也不影响提交前已取得的核心链路证据。

## 12. P8-D2 · 多语言回归最小修复（2026-11-19）

### 改动与根因

- 工单：`../work-orders/p8-d2-i18n.md`。根因是非源语言对应键为空，运行时回落到中文；本轮仅修改 `en-US.json`、`ja-JP.json`、`ru-RU.json` 中工单列出的 128 个值，各 128 条、合计 384 条，不改键、zh-CN、源码、插件或测试断言。
- 按源串 SHA-256 前 16 位定位，逐条断言 zh-CN 源串一致；写盘回读确认键集合完全不变、128 条均非空、占位符序列（含顺序和重复次数）与源串一致；片段仍为可拼接片段。
- 本轮实际修改前空值数：en-US=128、ja-JP=414、ru-RU=414；修改后为 0/286/286。后两语剩余空值不在工单清单内，未处理。本段为实测计数，不沿用工单背景中「en-US 另有 60 条」的描述。

### 验证命令与结果

在 `frontend/` 执行，以下全部通过：

```sh
python3 .ui-refresh-evidence/ui-redesign-p8d2/translate.py
node scripts/test-config-projection.mjs
node scripts/test-ui-density.mjs
node scripts/test-ui-feedback.mjs
node scripts/test-request-list.mjs
node scripts/check-contrast.mjs
npx vite build --mode production
git diff --check
```

- 构建后将三文件完整 JSON 与构建前快照逐一比较，全部键值相同；但该证据**只证明无扫描构建保留译文，不证明扫描插件保留译文**。
- **工单冲突 / test gap**：工单 §1 明确禁止 `--scan`，§2 却要求 `npm run build`；实际 `package.json:9` 为 `node ./scripts/run-vite-build.mjs --scan --mode production`。因此遵守禁止扫描边界，以 `npx vite build --mode production` 替代，没有执行 `npm run build` 或扫描。扫描插件保留译文这项验收仍待主控消解冲突并授权，不能宣称通过。
- 构建仅有 localstorage-file、Browserslist 数据老旧和 chunk 大小警告，未修复范围外内容。

### 英文真实前端预览

- `npm run dev -- --host 127.0.0.1 --port 5199 --strictPort`，独立浏览器 context `p8d2`，1440×1000；调用现有 `setLocale('en-US')` 切换语言并等待 Vue 更新，不解禁语言选择器、不改源码。
- 设置页严格断言主题按钮依序为 `Follow system / Light / Dark`；四配色为 `Rice paper · Cinnabar / Warm white · Ink green / Cool white · Pine / Neutral · Indigo`。
- 接入页核对 `Serve external clients / Connect model sources / ChatGPT subscription / xAI subscription / API key`；分组标题受 CSS uppercase 影响显示大写，按大小写无关核对。
- 模型页核对 `By source / By vendor / Source` 及三来源；更新按钮 `title="Check for Updates · Planned"`，可见按钮和独立徽标分别为 `Check for Updates` 与 `Planned`。没有将它误判为同一段可见文字。
- 三张截图均已 Read 目视检查。设置页配色自然换行；接入页 API key 标签因既有行布局挤压显示省略号（DOM 全文存在），登记为范围外布局问题，未改布局；接入/模型页无页面级横向溢出。
- 控制台存在 Wails 浏览器模式提示和绑定调用 404（GetState、LoadUserConfig、SetAppearanceTheme 等）及关联 Promise 错误；本次是无 Go 后端的前端预览，不声称控制台零错误，也不据此宣称桌面或后端链路通过。未连接或操作安装版后端、账号和真实配置。
- 截图与脚本/快照（gitignored）：`frontend/.ui-refresh-evidence/ui-redesign-p8d2/` 下 `settings-en.png`、`access-en.png`、`models-en.png`、`translate.py`、`baseline.json`。

### 本工单状态

- 译文补齐、静态契约、相关回归与英文前端抽查：**PASS**。
- 本节写作时，扫描构建因工单 §1 禁止条款未执行，故当时记为 BLOCKED；该阻断已由用户授权后的 §13 复验解除，以 §13 为准。
- 未 commit/push；本轮受跟踪文件改动仅三语值及本节追加，未修改其他任务或过程文档。

## 13. P8-D2 · 扫描构建复验（用户授权 `npm run build`）

- 授权：用户明确「允许跑 npm run build 验证扫描」，解除 §12 记录的工单 §1/§2 冲突。
- 起点：HEAD `444535b`，工作区 `git status --porcelain --untracked-files=all` 为空。提交由主控侧完成，本执行窗未 commit/push。
- 实际执行 `npm run build` → `run-vite-build.mjs --scan --mode production`：147 modules，`✓ built`，仅 localstorage-file、Browserslist 数据老旧、chunk 1.42 MB 三类警告。
- 构建后 `git status --porcelain --untracked-files=all` 仍为空：无残留或新增文件。
- 四份 locale 与 `generated/catalog.json` 的 mtime 均刷新（证明扫描确实写入），但内容与构建前快照及 HEAD 全等：`git diff -- src/i18n/` 为空。

| 核对项 | 结果 |
|---|---|
| en-US / ja-JP / ru-RU 键数 | 817 / 817 / 817，与 zh-CN 键集合完全相同 |
| 128 条本轮译文 | 全部保留、值未变、占位符序列一致 |
| 空值数 | en-US 0；ja-JP、ru-RU 各 286（均为工单范围外旧键） |
| zh-CN 的 128 个 id | 全部存在且源串一致 |
| `node scripts/test-config-projection.mjs` | 通过 |

- 附注：外部提交 `678a239` 曾将 zh-CN 由 756 键重建为 817 键（新增 69、移除 8 条陈旧键）；移除项与本工单 128 条无交集，id 映射不受影响。
- 结论：**扫描插件保留已有译文，PASS**；P8-D2 工单全部验收项满足。整体交付仍为 `verified-partial`（桌面像素级视觉、后端联动、真实账号等原有缺口不变）。
- 证据文件：`frontend/.ui-refresh-evidence/ui-redesign-p8d2/scan-build.txt`。
