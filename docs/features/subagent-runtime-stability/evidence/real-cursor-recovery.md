# 真实 Cursor 恢复验收（AC-3 双路径）

- 日期：2026-12-10；活动任务：`subagent-runtime-stability-20261209`（沿用，不新建 Todo）。
- 候选源码：`internal/backend/forwarder/file_store.go` = `f90422ec0de06aa8c81908bc3530f7abb3c7310c19eeb83fccf5235da550eec5`；`runtime_summary.go` = `ff3ff98ae2991df626aca66d346025ecab1c14c2ecb09d994a6c5b42970e831f`（与工单预期一致，隔离构建副本复算相同）。
- 客户端：真实 `cursor-agent` 2026.11.13-eacade1（`--version` exit 0）。本轮未安装、未升级、未重启运行实例。
- 隔离根：`/tmp/wsb-real-recovery-20261210/`。仅使用本地 mock；所有夹具合成。
- 结论：**路径 A = FAIL（客户端快照不足，不是客户端未收到）**；**路径 B = PASS（ACK 延迟为传输夹具故障注入，非自然超时）**。AC-3 整体 **`verified-partial`**：A 未满足、RunSSE.Send 失败注入未做、仅 CLI 单版本单样本。

## 1. 隔离与来源排除

| 项 | 记录 |
|---|---|
| 客户端隔离 | `env -i HOME=<ISO>/home TMPDIR=<ISO>/tmp XDG_CONFIG_HOME=<ISO>/xdg-config XDG_DATA_HOME=<ISO>/xdg-data XDG_CACHE_HOME=<ISO>/xdg-cache CURSOR_API_ENDPOINT=http://127.0.0.1:<port> CURSOR_AUTH_TOKEN=<synthetic> sandbox-exec -f <ISO>/profile.sb cursor-agent ...` |
| sandbox | 拒绝读写 `~/.cursor`、`~/.cursor-local-assistant-v2`，拒绝写 `~/Library/Application Support/Cursor` 与 `/Applications` |
| 隔离证据 | CLI 把 `cli-config.json` 写入 `<ISO>/xdg-config/cursor/`，`<ISO>/home/.cursor` 仅出现于隔离 HOME；未出现真实目录写入 |
| Host 隔离 | 每个 Host 独立 `HOME=<ISO>/host-home*`、独立 history root、独立 config/logs；不共享内容 Blob 库 |
| 真实配置 | 验收前后哈希完全一致：`~/.cursor/cli-config.json` `d03791da…d0630c`；`~/.cursor-local-assistant-v2/config.yaml` `b11f8d84…fd6f2`；`~/Library/Application Support/Cursor/User/settings.json` `cd3aefca…ea29a`；`~/.cursor/agent-cli-state.json` `e6f84a13…6f6d5` |
| 真实实例 | PID 1365 仍在 127.0.0.1:18080/18090；未停止、未重启 |
| 外部模型 | 0 次；mock provider 累计 16 次（上限 30）；未运行 login |
| CLI 警告 | CLI 每次启动打印 keychain 保存失败警告并继续；未执行 `login`，会话以合成 `CURSOR_AUTH_TOKEN` 启动 |

构建：隔离源码副本 `/tmp/wsb-real-recovery-20261210/candidate-src/`，用
`GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOFLAGS=-mod=readonly go build` 构建；
产物 `bin/wsbhost` `2a7b9967…b1916`、`bin/wsbgate` `d72e424e…3704`。未改动主工作树产品代码，未走 `task build`，未安装。

进程/端口归属（本轮自行启动，收尾已全部停止，端口已释放）：

| 组件 | 端口 | 说明 |
|---|---|---|
| Host A | 18190 | 源 Host，候选代码，保留本轮会话与本地 Blob |
| Host B | 18191 | 干净 Host，fresh HOME/history，无源 Entries、无本地 Blob |
| Host C/D | 18192/18193 | 路径 B 隔离 Host（C 为首轮，D 为自包含复跑） |
| gate B/C/D | 18188/18189/18187 | 传输夹具：只观测/延迟客户端 ACK，不改产品 timer/顺序 |
| mock | 18200 | 本地 OpenAI Responses 替身，脚本化 Shell 工具调用，合成标记 |

## 2. 路径 A：真实客户端快照 → 干净 Host

### 2.1 真实入口与首轮 checkpoint

命令（干净新会话，直连 Host A）：
`cursor-agent --disable-auto-update -p --output-format stream-json --model <model> --workspace <ISO>/ws --force --trust "<synthetic prompt>"`

- 退出码 0；mock 2 次（先 Shell function_call，后终态文本）；工具副作用文件 1 行。
- Host A 该轮 checkpoint Blob：dispatch 8、客户端 ACK 8、timeout 0（按时间窗最后 8 条 dispatch/8 条 ack，时间 10:50:52Z 前后）。
- ACK 是客户端经真实 BidiAppend 上报的 `kv_client_message`，不是 `broker.Publish`、`Send` 返回或 `MarkAcknowledged`。

### 2.2 恢复请求 → 干净 Host B（结果判定）

把同一真实会话 `--resume <session-id>` 指向干净 Host B；传输夹具只抓取、不延迟 ACK：

- 退出码 1（3 次真实重试后失败）。
- 夹具在该请求内捕获：`has_conversation_state=true`、`turns=1`、`root_messages=6`、`prefetched_blobs=0`、`prefetched_nonempty=0`、`root_has_tool=false`、`turn_has_tool=false`、`root_has_final=true`。即客户端携带了可见的最终文本，但没有工具结果正文，也没有任何预取 Blob 内容。
- Host B 对每次重试均在真实 `run` 入口返回 `missing imported turn blob`（最新一次引用的 Blob：源 Host A 本地库存在 = true；Host B/C/D 均不存在 = true，按布尔核对，不记录键值）。
- 结果：干净 Host 不能从客户端请求重建父任务历史与唯一工具结果；**路径 A `FAIL`**。
- 这不是环境/认证失败：同一客户端、同一 sandbox 下 `--list-models` exit 0，Host A 正常 200/0 退出；失败点是客户端请求未携带被引用 Blob 的正文（`prefetched=0`），Design §AC-3 所述“客户端不随请求携带足够内容”的客户端验收缺口。

### 2.3 负对照

同一干净 Host B、同一起始条件、不携带本轮快照输入（全新会话、无 `--resume`）：

- 退出码 0；mock provider 请求体 `marker=no`、`tool=no`、`final=no`；工具副作用计数不变。
- 结论：缺少快照输入时不能恢复该轮合成标记，负对照通过。

## 3. 路径 B：实际超时/跳过 → 本地历史恢复

### 3.1 真实入口与故障注入（隔离传输夹具）

- Host D fresh HOME，18193；gate D 18187→18193，仅对“工具结果之后”的 4 个真实 ACK 延迟 7s 放行；产品 5s timer、发布顺序、actor 逻辑未改。该延迟是**人为故障注入**，不是自然超时。
- 首轮命令：真实 `cursor-agent` 新会话经 gate 发往 Host D；退出码 0；mock 2 次；工具副作用文件 1 行。
- 证据：gate `ack_delayed` ×4（约 10:53:52.62–52.94Z）；Host D `checkpoint_blob_timeout`（`blob_count=4`、`missing_blob_count=4`）于 10:53:50.89Z 触发；随后 `checkpoint_blob_sync_skipped`（`skip_reason=blob_sync`）；该轮终态快照未发布，只有工具结果之前的初始 checkpoint 更新。
- 客户端在该轮确实收到 SetBlob 并发出 ACK，只是 ACK 被夹具扣留至 5s 之后；超时路径按设计跳过发布并完成终态。

### 3.2 下一真实请求 → 本地持久历史

紧接的 `--resume <session-id>`（同一真实客户端、同一 Host D、无故障注入）：

- 退出码 0。
- 客户端状态：`prefetched_blobs=0`、`prefetched_nonempty=0`、`turns=1`、`root_messages=5`、`root_has_tool=false`、`turn_has_tool=false`、`root_has_final=false`、`turn_has_final=false`。即客户端状态不含本轮工具结果内容与最终文本。
- 随后一轮（累计状态）对“含工具结果文本的本地 Blob ID”引用命中 `result_ref_hits=0`；客户端状态连结果 Blob 引用也未携带。
- 同一请求的 provider 请求体：`marker=yes`、`tool=yes`、`final=yes`。工具结果只能来自 Host D 本地持久会话/Blob，因为客户端未提供正文或预取内容。
- Host D 持久会话 `context.json`：`items=22`；含工具标记的条目为 `tool_call=1`、`tool_result=1`；工具副作用文件全程 1 行。后续两轮均 exit 0，checkpoint 正常发布（总更新 5，仅首轮 1 次 timeout）。
- 结论：**路径 B `PASS`**（故障注入条件下）：实际跳过发布、下一请求状态不含新增结果正文/引用、服务端从本地历史恢复、父任务看到唯一结果、工具未重派、副作用与持久结果均恰 1。

## 4. 判定与缺口

| 验收项 | 判定 | 依据 |
|---|---|---|
| 路径 A 客户端快照恢复 | **FAIL（客户端验收缺口）** | 真实客户端收到并 ACK 8 个 checkpoint Blob、恢复请求携带 turn 结构，但 `prefetched_blobs=0`，干净 Host 无法重建，父任务看不到工具结果；未人工补填/构造请求 |
| 路径 A 负对照 | PASS | 无快照输入时 provider 请求无标记 |
| 路径 B 本地历史恢复 | **PASS（故障注入）** | 真实 timeout/skip；下一请求状态无结果正文/引用；provider 请求有结果；副作用与持久结果各 1；后续轮成功 |
| AC-3 整体 | **`verified-partial`** | A 未通过；仅 CLI 2026.11.13-eacade1 单版本单样本；GUI/fork 入口未验证 |

未完成/既有缺口：

- **路径 A 客户端快照内容不足**：CLI `--resume` 只带 turn 结构与可见最终文本，不带被引用 Blob 正文；干净 Host 无法恢复。CLI 无显式 fork 入口，GUI fork 是否发送 `prefetched_blobs` 未验证；本轮不把 CLI 样本外推到 GUI。
- **RunSSE.Send 失败注入**：本轮未做，仍为既有独立缺口（与 broker.Publish 失败不是同一分支）。
- **认证/密钥链**：CLI 打印 keychain 保存失败警告；未运行 login、未复用真实模型/API。该警告不影响本轮本地协议判定，但属于客户端环境噪声。
- 未在真实用户会话、生产入口或安装版上验证；真实配置、应用与 PID 1365 未动。

## 5. 收尾

- 本轮自行启动的 Host A/B/C/D、gate、mock 已全部停止；18187–18193、18188/18189、18200 已释放；真实 PID 1365 仍在 18080/18090。
- 真实配置四个哈希与验收前一致（见 §1）。
- 隔离根与合成日志保留在 `/tmp/wsb-real-recovery-20261210/`（仅合成载荷）：`logs/`、`logs-b/`、`logs-c/`、`logs-d/`、`gate-*.log`、`mock-requests.log`、`*-turn*.out`、`profile.sb`、`candidate-src/`、`bin/`。
- 未提交、未推送、未安装、未修改产品代码、未改动 `plan.md`/`todo.md`/`process.md`/`design.md`。
