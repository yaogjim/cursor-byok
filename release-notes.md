# cursor-byok v2.3.0

本版本聚焦流截断的两件事：把“HTTP 已经 200、但流在完成标记前结束”的终态文案改成不误导的说法，并为“一条模型事件都没有、但确实收到过原始字节”的截断补一次同渠道重发，用托管工具门禁挡住可能被重复执行的操作。另同步刷新 README 与界面截图。不改变配置语义、授权、服务启停与既有模型字段。

## 流截断与恢复

- 终态文案修正：以前 `HTTP 200 + 少量字节 + EOF` 会显示 `stream_decode (no HTTP status)`，与附加信息里的 `http_status=200` 矛盾。现在只在“错误自身没有 HTTP 状态、终态统计是数字状态、分类是 `stream_decode`”时补全为 `stream_decode (HTTP 200; response stream incomplete)`；`closeStreamWithProviderError` 与 `failStream` 两处都取终态统计，其余分类（524、401、无响应、有/无状态的其它截断）文案与原有行为不变，也不输出响应正文。
- 零输出安全重发：`runStreamWithZeroEventRecovery` 现在允许“零模型事件 + 可恢复截断 + 最后一次 HTTP 为 2xx + 未恢复过 + HTTP 预算未耗尽 + 无 provider 托管工具/未知 output item”时，用同一 `StreamRequest` 再发一次全新请求（新 scanner、同一输入快照、最多一次、不切渠道、不启用 continuation）。没有诊断快照、无法证明字节来自 2xx 响应时保守放弃恢复，不会凭字节数或错误类别放开判定。
- 托管工具门禁：OpenAI Chat Completions、OpenAI Responses 与 Anthropic 三条链都按**最终序列化请求体**判定工具组成，`tools` 无法解析、元素非对象、`type` 非字符串，或 `type` 非空且不是 `function`，一律视为托管工具风险；响应流里出现未识别的 output item 时只置布尔事实。两者任一为真，L1（原始字节重发）与 L2（零事件重发）都不再发起第二次请求，并记录稳定抑制原因 `hosted_tool_present`。
- 恢复上限：一次。恢复轮次内部不再扩大 HTTP 重试，嵌套轮次也不会叠加。

## 诊断与观测

- 终态流诊断新增 8 个字段：`recovery_trigger`（`raw_bytes_eof` / `zero_byte_eof` / `pre_event_eof`）、`pre_recovery_raw_byte_count`、`pre_recovery_last_sse_event_type`、`pre_recovery_http_status`、`pre_recovery_http_attempt`、`pre_recovery_close_cause`、`hosted_tool_present`、`hosted_item_observed`。只记录计数、枚举与布尔，不含正文、工具参数或 URL。
- 恢复前观测采用 first-writer-wins：后续渠道或恢复不会覆盖首次恢复的事实，恢复成功后仍能还原首次触发原因与旧 attempt 状态。
- debug recorder 白名单同步补齐上述键，并新增回归测试，避免新增诊断字段被静默丢弃。

## 界面

- 主窗口默认高度 650 → 700：980×650 时总览面板会出现竖向滚动条，新高度按 980×700 适配首屏总览，最小尺寸仍为 640。

## 文档

- `README.md` 与 `README_EN.md` 按当前功能重写：B·Paper 纸感界面、四个一级导航（总览 / 接入 / 模型 / 设置）、Cursor 与 Gateway 状态卡、带价值估算与 52 周活跃度的首页指标、订阅授权账号状态、模型配置与适配器测试、网关令牌、开机自启、多语言。
- 20 张界面截图（`docs/images/screenshots/{zh,en}/`）按当前界面重新生成，文件名保持不变。
- 新增 6 篇证据文档（续办现场、安全重试分析、文案修正、零输出恢复的实现/加固/复核），`docs/process.md`、`task/todo.md` 与功能 plan 同步，缺口台账扩展为 GAP-01～GAP-19。

## 明确限制

- 本次切片仍为 `verified-partial`：代码与自动化测试通过（本机复跑 `go build ./...`、`go vet` 与 model/forwarder/app 三个受影响包测试），但运行实例未重建，生产与 GUI 的真实文案、`hosted_*` 字段均未验证。
- 不能声称“托管工具绝不会第二次执行”：零字节 + 托管工具被 L1 抑制后，错误仍会以可恢复截断进入 fallback 判定，`BlocksReplayOrSwitch` 尚未纳入托管事实，可能切换到其它渠道（GAP-18）。未识别 item 只覆盖已解析项，Anthropic `custom` 伪装不阻断，Codex managed 与畸形 `image_generation_call` 无专项测试，首次请求的副作用不可撤销（GAP-19）。
- HTTP 200 之后上游是否已计费不可证明；本版本只保证同渠道最多一次重发，不推断远端原因。
- 客户端断开后末尾只读工具无配对结果、checkpoint 快照跳过（GAP-16），以及续办末次调用 HTTP 200 后提前 EOF（GAP-17）仍待安装后以真实样本确认；线上 60 秒/502 的根因未闭合，仍按等待复现处理。
- macOS / Windows / Linux 安装包由 tag 触发的远端 CI 构建，本机未执行 `--build`。