# 同机 GUI fork 正反对照验收（Phase 0 可行性闸门）

- 日期：2026-12-10
- 工单：`/tmp/ws-b-same-host-gui-fork-20261210.md`
- 结论：**Phase 0 = BLOCKED；Phase 1/2 未执行，不能给出正向/反向 PASS/FAIL。**
- 阻断原因：隔离 GUI 的 Electron/Chromium 网络路径在 `sandbox-exec` 网络拒绝下仍访问了真实 `api2.cursor.sh` 与 `marketplace.cursorapi.com`；`CURSOR_API_ENDPOINT` 未把工作台请求导向本地 mock。按工单“无法证明流量只到隔离 Host/mock 即停止”和安全边界，立即停止，不进入 fork 验收。
- 本轮未修改产品代码、plan/todo/process/design，未 commit/push。

## 1. 基线与实例隔离

| 项 | 记录 |
|---|---|
| 现有 Cursor | PID 3597，`/Applications/Cursor.app/Contents/MacOS/Cursor`，版本 3.29.15；未停止、未重启、未发送 AppleScript/键盘/鼠标事件。 |
| 现有 BYOK | PID 1365，`/Applications/cursor-byok.app/Contents/MacOS/cursor-byok` 2.1.0，监听 127.0.0.1:18080/18090；未停止、未重启。 |
| 新 GUI 实例 | 主进程 PID 38181；独立 `--user-data-dir=/tmp/wsb-gui-fork-20261210/user-data2`、`--extensions-dir=/tmp/wsb-gui-fork-20261210/extensions`、独立 `HOME`/`TMPDIR`/`XDG_*`。 |
| 调试入口 | `--remote-debugging-port=9334`，仅监听 127.0.0.1；通过该端口读取页面为 `Cursor Agents`，未连接现有 Cursor 的调试端口。 |
| 启动隔离 | `sandbox-exec -f /tmp/wsb-gui-fork-20261210/profile.sb`：拒绝读写真实 `~/Library/Application Support/Cursor`、`~/.cursor`、`~/.cursor-local-assistant-v2`，拒绝写 `/Applications`；`(deny network-outbound)` 后仅放行 `localhost` 与 mDNSResponder。 |
| GUI 启动参数 | 另含 `--no-sandbox --disable-gpu --ignore-certificate-errors --use-mock-keychain --no-first-run --disable-updates --disable-telemetry`。`--no-sandbox` 是 Electron 自身 sandbox 与 `sandbox-exec` 冲突后的兼容项；外层 `sandbox-exec` 仍启用。 |
| 合成登录态 | 在隔离 `user-data2/User/globalStorage/state.vscdb` 写入产品本地模式的合成 `cursorAuth/*` 值（固定假 token，不记录值；未使用、未复制真实账号/认证材料）。 |
| Cursor 产物 | `Cursor` 主二进制 SHA-256：`b6ea307fca2b7179c6180ce5e72db7ae120595e579672f6d12545bf75ee28821`；GUI 版本 3.29.15。 |
| 隔离脚本 | `profile.sb` SHA-256：`1235310e8f13d9347c3121fee28c3fc7e4c93057f4c6d1f32e56d578528af365`；观测 mock `cp_mock.py` SHA-256：`917899cda86fcf2d69675e457a3fb15fa3915ff13eaceecbc6c22cc07783157c`。 |
| 本地观测端点 | `CURSOR_API_ENDPOINT=http://127.0.0.1:18390`（`cp_mock.py`，仅记录 method/path/长度，返回固定 200 JSON）。未启动候选 Host/MITM。 |

真实配置基线（验收前 → 收尾后一致）：

| 文件 | SHA-256 |
|---|---|
| `~/.cursor/cli-config.json` | `d03791daa6c5f33848f13fff40dae5bccd7ac73a2af4b14a4158b52252d0630c` |
| `~/.cursor-local-assistant-v2/config.yaml` | `b11f8d84479e9f13bcbe9ed6a57efa117e82dee3c5307da39775451dffcfd6f2` |
| `~/Library/Application Support/Cursor/User/settings.json` | `cd3aefca714440b6be9386745cef0563f5df0453835e71cd565c95350d4ea29a` |
| `~/.cursor/agent-cli-state.json` | `e6f84a13f992d462e005b01aa3b8d7bc676397fb634462f8eae8947e75d6f6d5` |

## 2. Phase 0 逐门判定

| 门 | 判定 | 证据 |
|---|---|---|
| 1. 独立第二 GUI 实例、独立 user-data/HOME、不抢占现有实例、不改真实 user-data | **PASS** | 新实例 PID 38181 独立运行；现有 PID 3597/1365 始终存活；隔离进程未打开真实 Cursor/BYOK 路径；真实 Cursor 目录 mtime 保持 `2026-12-09T22:11:03Z`；四个真实配置哈希前后一致。 |
| 2. 模型流量可证明导向隔离 Host/mock | **FAIL（BLOCKED）** | 本地 mock 的 GUI 来源请求数 = **0**（`cp_mock.log` 仅 1 条，来自本轮自己的 `/healthz` 探针）。同时 GUI 网络日志记录到真实 **`https://api2.cursor.sh/extensions-control` 1 次 GET，HTTP 200**，以及 **`marketplace.cursorapi.com` 4 次 GET（2 manifest + 2 vsix），均 HTTP 200**。`CURSOR_API_ENDPOINT` 已设为本地 18390，但请求未到达本地。按工单此门不能通过。 |
| 3. 无需真实登录完成一次本地合成 run/fork | **BLOCKED** | 合成登录态使 GUI 直接进入 `Cursor Agents` 页面，未出现真实登录/账号/订阅流程；但在 Prompt 输入合成标记并点击 `Send message` 后，UI 显示固定文案 **`Authentication error`** 并附带 Request ID（按边界未记录/未输出其值），本地 mock 请求仍为 0，未完成 run；fork 未触发。 |
| 4. fork 入口可安全触发 | **BLOCKED / 未执行** | Phase 0 门 2 已失败，未进入 fork 入口验证。已确认仅本轮实例的 `127.0.0.1:9334` 调试端口可读页面，但未验证 GUI fork 菜单/命令面板。 |
| 5. 合成会话“打开/发送”最小闭环，mock ≤ 4 次 | **FAIL / BLOCKED** | 打开 `Cursor Agents` 成功；发送 1 次，本地 mock 计数未增加，UI 报 `Authentication error`；未形成闭环。本轮 mock 总请求 1 次（探针），未超过 4/20 上限，但这不是“闭环成功”的证据。 |

## 3. 关键时间线（UTC）

| 时间 | 事件 |
|---|---|
| 11:22:29 | 记录基线：PID 3597/1365、四个真实配置哈希、端口 9333 空闲。 |
| 11:23:00 | 第一次隔离启动（未加 `--no-sandbox`）：Chromium 自身 sandbox 初始化失败，渲染进程 abort（code 6），主进程退出。 |
| 11:23:14 | 第二次启动（`--no-sandbox --disable-gpu`）：主进程存活但停在原生 `NSAlert runModal`，未产生渲染进程；排查后停止。 |
| 11:25:47 | 第三次启动：复用旧 user-data，仍停在原生 alert；停止。 |
| 11:28:04 | 用全新 `user-data2` + 合成登录态启动；渲染进程出现，CDP 页面 `Cursor Agents`。 |
| 11:28:06 | GUI 发起真实 `api2.cursor.sh/extensions-control` GET，HTTP 200（网络日志记录）。 |
| 11:28:10–11:28:13 | GUI 发起 4 次 `marketplace.cursorapi.com` GET（manifest/vsix），均 HTTP 200。 |
| 11:29 前后 | 通过 CDP 在 Prompt 写入合成标记并点击 `Send message`；UI 显示 `Authentication error`；`cp_mock.log` 无新增。 |
| 11:29–11:30 | 停止本轮 GUI/mock，释放 9334/18390；核对 PID 1365/3597 与真实配置哈希。 |

## 4. 安全边界与副作用记录

- **真实 API 访问**：本轮隔离 GUI 实际访问了真实 Cursor 控制面与 marketplace（见 §2 门 2、§3）。没有观测到 `AgentService/RunSSE`、`Bidi*`、`ChatService/StreamChat` 等模型路径；记录的 GUI 网络日志中这些关键字计数为 0。由于未做 full packet capture，不能把“未观测到模型路径”表述为“已证明真实模型 0 次”；保守结论是 **模型链路未完成验证，且控制面已越界**。
- **真实登录/认证材料**：未登录真实账号，未复制真实 cookie/token；仅使用产品本地模式的合成常量写入隔离 state DB。真实 `~/.cursor` 与真实 user-data 未被隔离进程打开（`lsof` 未见真实路径）。
- **真实文件**：四个真实配置哈希前后一致；真实 Cursor 目录 mtime 未变；现有 PID 3597/1365 未停止/重启。
- **系统级副作用**：前两次失败启动（11:23:00/11:23:14）由 macOS 在 `~/Library/Logs/DiagnosticReports` 生成 Cursor Helper/Renderer 崩溃报告（SIGABRT，code 6）；第三次（11:25:47）未观测到新增崩溃报告。这是系统诊断产物，不含会话正文；未删除。
- **隔离内产物**：marketplace 扩展下载写入隔离 `extensions/`，未写入 `/Applications`。
- **网页截图**：为确认原生 alert 曾截取一次全屏并裁剪；截图可能包含桌面内容，已在读取后立即删除，未写入证据、未输出。

## 5. 根因与判定说明

- `CURSOR_API_ENDPOINT` 在官方 Cursor 3.29.15 中至少被 agent-host/daemon 读取，但工作台自身的 `extensions-control` 请求仍走真实 `api2.cursor.sh`；本轮没有证据表明该环境变量能把工作台 Agent/Composer 请求整体改向本地 Host。
- `sandbox-exec` 的 `(deny network-outbound)` 对同一 profile 下的 `curl` 有效（外部连接失败），但对 Electron/Chromium 网络服务未形成完整阻断；具体是系统网络服务/XPC 代理还是其它路径，本轮未下钻。
- 因此不能把“GUI 已打开”“页面可读”当成接线成功；也不能在未证明流量隔离的情况下继续 Phase 1/2。按工单要求在此停止。

## 6. 清理与保留

- 本轮自启的 GUI 主进程/helper、`cp_mock.py` 已全部停止；`9334`、`18390` 已释放；隔离根下无残留进程。
- PID 1365 仍在 18080/18090；PID 3597 仍在运行；四个真实配置哈希见 §1。
- 保留隔离目录：`/tmp/wsb-gui-fork-20261210/`（约 24 MB），含 `profile.sb`、`cp_mock.py`、`logs/cp-mock.log`、`logs/gui2.out`、隔离 `user-data2/logs/.../main.log`、`logs/network-summary.log`、`logs/sample*.txt`。
- 原始 `network-shared.log` 含真实 API 响应头/cookie，已在提取 URL/方法/状态后删除；保留的 `network-summary.log` 只含 URL、method、status。

## 7. 交付判定与剩余缺口

| 路径 | 判定 | 说明 |
|---|---|---|
| Phase 0 可行性闸门 | **BLOCKED** | 门 2 失败：真实 API 已访问，本地 mock 未收到 GUI 请求。 |
| Phase 1 正向（完整内容库 fork） | **BLOCKED** | 未执行；不能用 Phase 0 的打开/发送尝试代替。 |
| Phase 2 反向（缺被引用 Blob） | **BLOCKED** | 未执行；未构造第二个 fixture，未移除 Blob，未验证 `missing imported …`。 |

剩余缺口（含本轮新增）：

- **GUI 版本/入口覆盖**：仅验证了 Cursor 3.29.15 的 `Cursor Agents` 页面能打开；fork 菜单/命令面板/Agents Window 的 fork 入口未验证。
- **压缩父会话**：未覆盖。
- **跨机器**：未覆盖。
- **隔离能力缺口（本轮新增，阻断后续）**：macOS 14.6.1 上 `sandbox-exec` 网络拒绝不能阻止该 GUI 的全部外联；需要 VM、独立网络命名空间/防火墙、或可控 MITM + 全量请求拦截等更强隔离，且需先证明真实 API 0 次。
- **合成登录态与 run 的边界**：合成 state DB 可以绕过登录界面，但 `Send message` 仍报 `Authentication error`；工作台是否还需要本地控制面/mitm 才能完成一次本地合成 run，尚未验证。
