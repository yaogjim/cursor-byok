# 界面语言切换启用证据

## 1. 结论与范围

2026-12-09：本工单范围 **PASS**，delivery_status=`accepted`（已构建并安装；用户在运行实例设置页实际切换语言并确认正常，见 §8）。设置页“界面语言”选择器已启用，切换立即生效并持久化；zh-CN / en-US / ja-JP / ru-RU 四种语言在浏览器预览中完成即时切换、菜单选项、`document.lang`、localStorage、`locale:changed` 与刷新保持验证。动态切换的可见正文、组件属性与 `aria-label` 已在设置页四个分区及总览/接入/模型页复测（见 §7）；已知内容缺口为 ja/ru 部分既有翻译缺失回退中文；自动化原生 aria-label/localStorage 证据未补。

代码阶段只改前端：未改 Go、未新增依赖、未 commit/push；后续构建安装见 §8。

## 2. 改动文件与接线

- `frontend/src/components/LocaleSelect.vue`：移除 `disabled` 与“计划中”徽标；`useLocale()` 增加解构 `setLocale`；`Select` 绑定 `@update:model-value="setLocale"`。选择器可展开，四选项点击即切换。
- `frontend/src/views/SettingsView.vue`：设置页“界面语言”说明改为“切换后立即生效，无需重启”。
- `frontend/src/i18n/locales/zh-CN.json`：新源串 ID `f7ff85f50dd126b0` → “切换后立即生效，无需重启”。
- `frontend/src/i18n/locales/en-US.json`：`f7ff85f50dd126b0` → “Takes effect immediately after switching; no restart required”。
- `frontend/src/i18n/locales/ja-JP.json`：`f7ff85f50dd126b0` → “切り替えると即時反映され、再起動は不要です”。
- `frontend/src/i18n/locales/ru-RU.json`：`f7ff85f50dd126b0` → “Изменения применяются сразу после переключения, перезапуск не требуется”。
- `frontend/src/i18n/generated/catalog.json`：构建扫描派生（新增新源串、移除旧源串），未手改译文。
- `frontend/scripts/test-config-projection.mjs`：新增断言：LocaleSelect 未 disabled、无“计划中”、含 `@update:model-value="setLocale"`；SettingsView 含新说明且不含旧说明；必需源串集合加入“切换后立即生效，无需重启”。
- `frontend/src/i18n/runtime.js`：`localized()` 缓存键包含当前语言并在渲染期读取 `currentLocale`；`localizedTemplate()` 同样读取 locale，修复属性/组件 prop 无响应式依赖与 `LocalizedText` 对象身份不变的问题（§7）。
- `frontend/src/components/LocaleSelect.vue`：`aria-label` 渲染期 `String(ariaLabel)`，使选择器自身属性随语言更新。
- `frontend/src/components/ui/Modal.vue`：对话框 `aria-label` 渲染期 `String(title)`。
- `frontend/src/components/ui/InputModal.vue`：输入框 `placeholder` 渲染期 `String(placeholder)`。
- `frontend/scripts/test-i18n-reactivity.mjs`（新增）：Vite SSR 加载真实 runtime，断言 `localized`/`localizedTemplate` 建立 locale 依赖且返回值随语言变化；`package.json` 新增 `test:i18n-reactivity` 脚本。

说明：首次 `npm run build` 扫描将新 ID 在三语 JSON 中写为空字符串；补齐译文后重新构建，dist 包含译文，再次扫描未覆盖已有译文（四文件 grep 复核均非空）。

## 3. 四种语言浏览器证据

预览环境：`npm run preview -- --host 127.0.0.1 --port 4187 --strictPort`（Vite 预览 `dist`，hash 路由 `#/settings`）。原生桌面未验证。

| 语言 | document.lang | localStorage locale / source | 设置页可见文案 | 选择器按钮 |
|---|---|---|---|---|
| zh-CN | zh-CN | zh-CN / manual | 界面语言；切换后立即生效，无需重启 | 简体中文 |
| en-US | en-US | en-US / manual | Interface language; Takes effect immediately after switching; no restart required | English |
| ja-JP | ja-JP | ja-JP / manual | 表示言語；切り替えると即時反映され、再起動は不要です | 日本語 |
| ru-RU | ru-RU | ru-RU / manual | Язык интерфейса; Изменения применяются сразу после переключения, перезапуск не требуется | Русский |

菜单展开为四个选项：简体中文 / English / 日本語 / Русский。每次选择后无需刷新，设置页文案与选择器按钮即时切换；ru-RU 下左栏导航（Обзор / Подключение / Модель / 设置）等可见正文同步切换。

`locale:changed` 事件（DevTools Network 中 `/wails/runtime` POST 请求体）：

- zh-CN：`{"object":3,"method":0,"args":{"name":"locale:changed","data":"zh-CN"}}`（reqid=50；切换后再次选 zh-CN reqid=120）
- en-US：data `en-US`（reqid=81）
- ja-JP：data `ja-JP`（reqid=111）
- ru-RU：data `ru-RU`（reqid=117）

刷新持久化：四语言分别 reload，`document.lang`、`cursor-client:locale:v1`、界面文案均保持，`cursor-client:locale-source:v1`=manual。

控制台：最后一段共 31 条 error/warn，均为浏览器预览无 Wails 后端的既有环境噪声（`Browser Environment Detected`、`/wails/*` 404、`clientApi ... failed`、`Uncaught (in promise)`）；未出现 locale / setLocale / i18n 相关错误。最后一次从 ru-RU 切回 zh-CN 后未见与语言切换相关的新错误。

## 4. 命令与结果

| 命令 | 结果 | exit |
|---|---|---|
| `npm run test:config-projection` | `config projection tests passed` | 0 |
| `npm run test:i18n-reactivity` | `i18n reactivity tests passed` | 0 |
| `npm run build`（最终，含属性修复） | `✓ built in 3.08s` | 0 |

`npm run build` 带静态扫描；早先一次不含译文的构建作废，以补齐译文后的构建为准。

## 5. 未覆盖项与风险

- feature gap：无（本工单目标：启用切换、即时生效、持久化、四语可用）。
- test gap：属性/`aria-label` 动态更新缺口已在本轮修复并复测（§7）；未覆盖原生桌面与真实保存路径。
- data/translation gap：ja-JP、ru-RU 存在既有空译文回退中文（如“日志维护”“保存设置”“重新加载”“02 启动与窗口”“仅检查版本；下载和安装仍需分别确认”“已保存”及部分导航/开关 aria-label）。en-US 的“非实际账单”（`e14184efb661071f`）等既有条目译文为空，也回退中文。本次只补齐新增源串，未做大规模翻译（工单禁止）。
- env gap：浏览器预览无 Wails 后端，`GetState` / `LoadUserConfig` 等 404 属环境噪声；未验证设置保存写盘（需要真实后端）。安装版原生交互未验证：安装后 `osascript` 检查 `UI elements enabled=false`，未自动化原生点击，需用户手动确认（见 §8）。
- permission-secret gap：无。
- product-decision gap：无。

## 6. 安全边界

未改任何 Go 文件；未新增依赖；未安装/重启 BYOK；未 commit/push；未修改真实会话或运行配置；预览服务为本次临时启动，验证后停止。

## 7. 修复轮：动态属性 / aria-label 即时更新（2026-12-09）

主控复核将“切换后 aria-label/组件属性需刷新才更新”定性为本需求范围内的接线回归，不按既有问题跳过。本轮已修复并在浏览器预览复测。

### 7.1 根因

1. `localized()` 只查询普通 `Map` 缓存，未在渲染期读取 `currentLocale`，属性表达式无法建立 Vue 响应式依赖，切语言后组件不重渲染。
2. 缓存键不含语言，同一 `LocalizedText` 实例跨语言复用，对象身份不变；Vue 对属性 prop 做 `hasChanged` 身份比较时跳过 `setAttribute`。
3. 少数 `<script setup>` 内 `defineProps` 的默认文案（`LocaleSelect.ariaLabel`、`Modal.title`、`InputModal.placeholder`）在组件 setup 时被固化为单语对象，之后即使重新渲染也保持旧身份，需要渲染期转为字符串。

### 7.2 最小可复现测试（RED → GREEN）

新增 `frontend/scripts/test-i18n-reactivity.mjs`（`npm run test:i18n-reactivity`）：用 Vite SSR 加载真实 `src/i18n/runtime.js`（仅 stub `@wailsio/runtime` 的 `Events.Emit`），以 Vue `effect` 验证：

- `localized()` 的返回值随 `setLocale` 解析新语言；
- 渲染期调用 `localized()` 必须建立 locale 依赖（切语言触发 effect 重跑）；
- 同一文案在不同语言下必须返回不同对象（供 Vue 属性 patch 识别变化）；
- `localizedTemplate()` 同样建立 locale 依赖。

修复前 RED（原始断言）：`AssertionError [ERR_ASSERTION]: localized() must track the active locale so attribute/prop bindings re-render on switch`。修复后 GREEN：`i18n reactivity tests passed`，exit 0。

### 7.3 修复内容

- `runtime.js`：`localized()` 缓存键改为 `${currentLocale.value}:${id}:${fallback}`（读取语言即建立依赖，按语言返回不同对象）；`localizedTemplate()` 增加 `void currentLocale.value`。
- `LocaleSelect.vue`：`:aria-label="String(ariaLabel)"`。
- `Modal.vue`：`:aria-label="String(title)"`。
- `InputModal.vue`：`:placeholder="String(placeholder)"`。

未重写 runtime、未扩大接口语义、未新增依赖、未改后端。

### 7.4 复测结果（生产构建，浏览器预览，不刷新即时切换）

| 语言 | `document.lang` / localStorage | 选择器按钮 aria-label | 导航 aria-label | Modal 对话框 aria-label | 首个 Switch aria-label |
|---|---|---|---|---|---|
| en-US | en-US / en-US | Interface Language | Main navigation | Notice | Keep running after closing the window |
| zh-CN | zh-CN / zh-CN | 界面语言 | 主导航 | 提示 | 关闭窗口后继续运行 |
| ja-JP | ja-JP / ja-JP | 表示言語 | メインナビゲーション | お知らせ | ウィンドウを閉じても実行を継続 |
| ru-RU | ru-RU / ru-RU | Язык интерфейса | Основная навигация | Уведомление | Продолжать работу после закрытия окна |

- 以上均为点击语言项后**未刷新**读取；切换前 en 的选择器自身 aria-label 由旧值 “Interface Language” 正确变为 “界面语言”，Modal 对话框由 “Notice” 变为 “提示”，证明属性接线已生效。
- en 下对设置页四个分区（基本设置/会话与日志/网络与请求/数据与恢复）及总览、接入、模型页扫描 `aria-label`/`title`/`placeholder`/`aria-description`：设置四分区、接入、模型均为 0 条中文；总览仅 `<p title="非实际账单">` 1 条，核对 en-US 中 `e14184efb661071f` 译文为空，属既有翻译缺口，非属性未更新。
- ja/ru 下部分 Switch aria-label 回退中文（如“只读 Task 中断后重启新子代理（等待 typed fixture）”“自定义出站代理”），对应译文为空，属既有翻译缺口；与 en 下英文值对比可确认已重新渲染而非停留在旧语言。
- 刷新保持：在 ru-RU 刷新后 `document.lang`、`cursor-client:locale:v1`、`cursor-client:locale-source:v1=manual`、选择器/导航/对话框 aria-label 与页面文案均保持 ru-RU。
- `locale:changed`：刷新后初始事件 `reqid=305` body `{"object":3,"method":0,"args":{"name":"locale:changed","data":"ru-RU"}}`；切回 zh-CN 后 `reqid=326` body data `zh-CN`。
- 控制台（本次复测导航后共 27 条 error/warn）：`Browser Environment Detected`、`/wails/runtime` 404、`[clientApi] ... failed`、`Uncaught (in promise)` 等浏览器预览无 Wails 后端的环境噪声；未出现 locale / setLocale / i18n 相关错误。**不宣称控制台无错误**。

### 7.5 本轮命令

| 命令 | 结果 | exit |
|---|---|---|
| `npm run test:config-projection` | `config projection tests passed` | 0 |
| `npm run test:i18n-reactivity` | `i18n reactivity tests passed`（修复前同一测试断言失败） | 0 |
| `npm run build` | `✓ built in 3.08s` | 0 |

本轮仍未 commit/push、未改 Go、未安装/重启 BYOK；预览服务验证后停止。（安装轮见 §8。）

## 8. 构建、安装与原生验证状态（2026-12-09）

用户已明确授权本次构建/安装/重启（仅此一次，失败回滚）。安装完成；用户在运行实例设置页实际切换语言并确认正常，delivery_status=`accepted`。

### 8.1 前端门禁与产物

| 命令 | 结果 | exit |
|---|---|---|
| `npm run test:config-projection` | `config projection tests passed` | 0 |
| `npm run test:i18n-reactivity` | `i18n reactivity tests passed` | 0 |
| `npm run build` | `✓ built in 3.19s` | 0 |

dist 核对：`dist/assets/index-DB7fHjHI.js` SHA256 `dd8f951aa660cba80a062e89a40660fa5b12b6a35c7cb50e7277bbf8c42cc876`；含编译后的 `$ls("f7ff85f50dd126b0", "…切换后立即生效，无需重启")`、en 译文 “Takes effect immediately after switching; no restart required” 与 `locale:changed` 标记（中文在 bundle 中以 `\u` 转义存储）。

### 8.2 Go 构建

按 subagent plan §7 既有底层参数构建：

```text
env GOOS=darwin CGO_ENABLED=1 GOARCH=arm64 \
  CGO_CFLAGS="-mmacosx-version-min=10.15" CGO_LDFLAGS="-mmacosx-version-min=10.15" \
  MACOSX_DEPLOYMENT_TARGET=10.15 GOFLAGS=-mod=readonly GOPROXY=off \
  go build -tags production -trimpath -buildvcs=false \
  -ldflags="-w -s -X cursor/internal/buildinfo.Version=2.1.0" \
  -o bin/local-build-20261209-lang/cursor-byok .
```

- 产物：`bin/local-build-20261209-lang/cursor-byok`，Mach-O 64-bit executable arm64（thin），65,369,874 bytes。
- 构建 SHA256：`28a14ccec6ba939c3665c59645c7cf8b0269d46d52372d51eb753754cde601f8`。
- `go version -m`：go1.26.1，`-tags=production`、`-trimpath=true`、`CGO_ENABLED=1`、`GOARCH=arm64`、`GOOS=darwin`；版本注入 2.1.0。
- 嵌入核对：二进制含 en 文案、转义后的中文新文案与 `locale:changed` 标记。
- 说明：构建基于当前共享工作树，包含除 i18n 外的未提交 Go 改动（B3 forwarder 修复、fallback reasoning 诊断等）；安装后的运行实例因此也包含这些改动。

### 8.3 安装与启动

- 备份：`ditto /Applications/cursor-byok.app /Applications/cursor-byok.app.bak-20261209-212252-lang`（63M）；备份二进制 SHA256 `be87fb7b4229048b4c9676a7c74568a17f06cac4cb1723e67e34d7ce3c2d23bc`，与安装前一致。
- 旧进程：确认 PID 79154、路径 `/Applications/cursor-byok.app/Contents/MacOS/cursor-byok`，`kill 79154` 后确认退出、端口释放。
- 替换与签名：覆盖 `Contents/MacOS/cursor-byok`，`codesign --force --deep --sign -` 后 `codesign --verify --deep --strict` exit 0（`Signature=adhoc`，`Identifier=com.cursor.wuxianxubei`）。
- 安装二进制 SHA256：替换后/签名前 `28a14cce…`；签名后 `dc76d691acbac7985535cba29d0ce55249fcd1bba9931650093b6af29c6ae1d4`。
- 启动：`open -a /Applications/cursor-byok.app`；新 PID 1365 于 21:23:06 启动，路径正确，仅单实例；旧 PID 79154 已消失；监听 `127.0.0.1:18080` 与 `18090`；`CFBundleShortVersionString=2.1.0`。

### 8.4 安全核对、原生缺口与状态

- `~/.cursor-local-assistant-v2/config.yaml` SHA256 `5db5d1643d2531626a7595aef5e92a0a800c6739e5c146846c138da78c8d2d85`，Cursor `settings.json` SHA256 `cd3aefca714440b6be9386745cef0563f5df0453835e71cd565c95350d4ea29a`，安装前后一致；未读写真实会话；未 commit/push；未重跑 429 探针；除本次 BYOK 外未重启其他服务。
- `osascript -e 'tell application "System Events" to get UI elements enabled'` 返回 `false`：自动化原生点击未执行；自动化原生 aria-label/localStorage 证据未补。用户已在运行实例设置页实际切换语言并确认正常，原生交互缺口关闭。
- 结论：安装成功、二进制含新前端，且用户原生确认语言切换正常；状态 `accepted`。已知内容缺口（不阻塞开关功能）：en/ja/ru 部分既有条目译文为空回退中文，属既有翻译覆盖问题，未做大规模翻译。
