# cursor-byok v2.2.0

本版本聚焦子会话与长会话运行的稳定性：给会话元数据同步加轻量快路径、补齐可观测诊断、收口 actor 取消与派发顺序、修正 DeepSeek Responses 的明文 reasoning 回放，并启用界面语言切换。不改变配置语义、授权、服务启停与既有模型字段。

## 会话存储与同步

- 新增 `syncConversationMetadata` 快路径：在单会话锁内按完整记录只写一次 `state`，不再先建会话再更新元数据；完整记录与非完整记录分别处理，单文件缺失、损坏、身份或版本不一致时拒绝写入，不产生半更新。
- 旧 schema（`<v0.3.8`）会话在该路径中被明确拒绝，不自动迁移；这是已知取舍，不承诺自动修复。
- transcript 原子写入改为返回实际写入字节数，短写按 `io.ErrShortWrite` 判失败，避免把残缺文件当成写入成功。

## 诊断与观测

- 新增 `session_store_io`（锁等待、写入耗时与真实字节数）与 `actor_command_timing`，并给派发链路补 `stream_lookup` / `actor_wait` / `late_recovery` 阶段计时。
- `provider_fallback_attempt` 新增 5 个历史 reasoning 统计字段（消息数、明文 reasoning 条数、总字节与最大字节），只记录计数与长度，不含正文。
- MITM 后端转发失败新增 `transport_error_kind` 固定枚举（`request_canceled` / `connection_refused` / `connection_reset` / `upstream_timeout` / `response_header_timeout` / `other`），不落原始错误文本或 URL。

## 取消与派发顺序

- 新 run 派发前先取消同会话其他 actor，避免在 actor handler 内同步等待其他 actor 形成循环等待；只取消确有在途工作的 stream，占位/空闲 stream 跳过，避免两个新 run 互发取消。
- 命令等待支持调用方 `ctx`：入队前取消不投递；取消类命令必须先入队再按 `ctx` 有界等待，避免调用方取消导致 cancel 丢失。
- 测试钩子改为 Service 实例上的原子指针，生产路径保持 nil。

## 模型适配

- DeepSeek Responses 目标回放历史明文 `reasoning_text`，修复多轮工具历史续轮 400；去重 key 带上轮次标识（优先 tool call ID，否则消息序号），避免不同轮次相同明文被吞。

## 界面

- 设置页界面语言切换启用：`zh-CN` / `en-US` / `ja-JP` / `ru-RU` 四语即时切换，刷新与重启后保持；移除禁用态与「计划中」徽标，补齐属性与 `aria-label` 反应性，新增 `test:i18n-reactivity` 脚本。

## 文档

- 新增长会话接力设计与 Mini Spec 草案（`docs/features/long-session-continuity/`），当前 `Design Readiness=not-ready`，仅设计，不授权实施。
- 新增子会话稳定性设计、计划与证据（`docs/features/subagent-runtime-stability/`）、语言切换证据与 `docs/lessons.md`；`docs/process.md` 与 `task/todo.md` 同步。

## 明确限制

- 后端稳定性各切片仍为 `verified-partial`：元数据快路径未在真实运行实例承载；真实 GUI fork 正反对照因隔离闸门未执行；尾延迟改善未证明；线上 60s/502 根因未闭合；压缩后的语义保真与真实最终任务未验收。缺口台账见 `task/todo.md`。
- 界面语言切换为 `accepted`（用户原生确认）；en/ja/ru 部分既有条目译文为空时仍回退中文，属既有翻译覆盖问题。
- 长会话接力仅有设计文档，未实现。

## 验证边界

- 本次提交未编译、未安装、未推送、未打 tag：未传 `--build`，仅执行 `git diff --check` 与暂存区复核。
- 各切片此前的门禁结果（`go test` / `go vet` / 前端 `test:config-projection`、`test:i18n-reactivity`、`npm run build`）记录在 `docs/process.md`、`task/todo.md` 与对应证据文件中，本次未复跑。
- 运行实例仍为 2.1.0 构建，不含本版本的快路径与诊断改动；安装与发布由用户另行决定。