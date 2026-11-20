# P8-D · 真实桌面验收（隔离副本，用户已要求提交前执行）

- 目标：用当前工作区构建的 Wails macOS 副本，在隔离数据根下真实启动窗口并交互，验证 `execution.md` §5 中安全可执行的部分；不可安全执行项如实登记缺口，不以浏览器预览代替。
- 不 commit/push；不改生产代码、测试期望或其他文档，仅写 `evidence/p8-desktop.md` 与 gitignored 截图。

## 1. 硬边界（已验证依据，不得放宽）

1. 已运行安装版 `/Applications/cursor-byok.app`（PID 84972）监听 127.0.0.1:18090/18080：**不退出、不替换、不操作**。
2. 真实 `~/.cursor-local-assistant-v2`、`~/Library/Application Support/Cursor`、真实账号凭据：只读检查允许，**不得写入、导入或触发授权**。
3. 单实例锁位于 `os.TempDir()`（`wails/v3/pkg/application/single_instance_darwin.go`），启动副本必须使用独立 `TMPDIR`，否则会向安装版发退出通知；这是硬性前置，未做到即停手。
4. OS 外观、登录项、系统代理、Dock/系统级设置：不修改。

## 2. 隔离方案（已由主控源码核实，执行者须逐项复核并记录实际值）

- 副本应用标识：`go run` 二进制的 `os.Executable()` 位于 Go 构建缓存，bundle id 与安装版不同（安装版 `com.cursor.wuxianxubei`），WKWebView 数据目录随之分离；仍须在启动后核对 `~/Library/WebKit` 下是否有新建目录与安装版目录不重合。
- `HOME=<临时根>/home`，`TMPDIR=<临时根>/tmp`，`CGO_*`/环境其余不变；构建与运行建议由 zsh 的 `task dev` 链路或显式 `wails3 build DEV=true` + `task run` 完成，记录实际命令。
- 首次启动**不提供** `config.yaml`。`cursor_start.go:150–156` 已核实：起服时先 `Plan` 得出 `snapshot` 再 `NeedsChange()`，因此桌面启动的自动起服走 `applyCursorSettings(decision.snapshot)` 而非继续调用 `Plan`；首次分支对该快照的写入边界以 `CursorSettingsStore` 的 `Plan`/`Apply` 实现为准，执行前必须读清并记录。另：本机 Cursor（PID 84662）在运行且新 HOME 下无旧身份，`NeedsRestart` 只在静态核对为 `false` 时才允许继续；本地 `settings.json` 若被触碰，以 `HOME` 隔离路径证明不落在真实目录。
- 端口风险：源码默认 `127.0.0.1:18090`/`18080` 与安装版冲突，而预置配置在隔离测试中恰需验证「设置真实保存 → 写盘 → 重启保持」。若启动后存在连接安装版后端的风险（如窗口订阅后端接口），停手上报，不换端口、不重启安装版。

## 3. 执行步骤

1. 启动前快照：`ls ~/Library/WebKit`、`pgrep` 安装版、`shasum config.yaml`（只读）。
2. 首次启动 → 真实点击切换四页（总览/接入/模型/设置），窗口缩放至 1440/1100/980 三档巡检截图与读数（宽度可用 Wails 原生窗口尺寸或脚本设置，注明方式）。
3. 设置页：逐一点击 4 配色 × 亮/暗（含「跟随系统」不放回）；观察即时应答、原生窗口底色，记录 8 组合；切换后缩放看白边。
4. 保存：真实点击保存 → 比对隔离 `config.yaml` 的 `appearance.theme/palette` 与操作一致；退出副本 → 重启 → 确认保持；再次改为另一组合**不保存**直接退出重启 → 确认回退到已保存值。
5. 写盘：在隔离副本内改动一项可见设置并保存，确认写盘与重启后生效；模型页启用/排序如可安全执行则验证，不可则登记。
6. 控制台：带后端读取四页 error/warn 并分类。
7. 收尾：退出副本、终止所有验收进程（含 proxy/backend 子进程），删除临时根（如需保留日志则移到 gitignored 证据目录前先脱敏），前后快照比对证明真实数据未变。

## 4. 回报

`evidence/p8-desktop.md`：实际命令与环境、隔离证明（HOME/TMPDIR/WebKit/端口）、逐项结果与截图、console 分类、缺口分类（env / permission-secret / data / test / feature）、进程清理与真实数据未变的前后对照。PASS / BLOCKED / 部分通过均须按实际写，不得把未执行写成通过。
