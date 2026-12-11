# 真实长会话 Bidi 延迟只读归因（WS-A）

- 状态：`verified-partial`
- 分支：`feat/long-session-continuity`
- 目标会话：
  - `daca4cc7-524e-4af5-8326-238c9b4e5fba`（下文 `daca`）
  - `fb7f6d9c-0133-4304-a38a-b3b75dc8d303`（下文 `fb7f`）
- 数据窗口：`2026-12-10T06:09:00Z` ≤ `timestamp` < `2026-12-10T07:30:00Z`
- 时区：日志均为 UTC；本机 PST 为 UTC-8（`06:30Z` = 本机 `22:30`）
- 边界：只读真实 `~/.cursor-local-assistant-v2/logs/diagnostics/`、app 日志与 history 诊断元数据；未重启、未构建安装、未改配置、未发模型/API 请求、未 commit/push、未改产品代码或测试。本文只保留安全字段（时间、事件名、会话/请求标识、计数、阶段、时长、字节数），不含 prompt、业务正文、tool 参数/结果、blob 内容或键。
- 分工：checkpoint 的超时语义、ACK 时间线与合成测试由 WS-B 在 `docs/features/subagent-runtime-stability/evidence/checkpoint-timeout.md` 独立负责；本文只引用其与 Bidi 排队相关的结论，不重复其测试，也不改写其文件。

## 0. 结论摘要

1. **5–14s 是慢日志样本内的分布，不是总体延迟分布。** 阈值固定为 Bidi 阶段 5s、actor 命令 5s、store IO 2s；低于阈值的请求不落盘，总 BidiAppend 数没有直接记录。本文所有 p50/p90 都是“已经超过 5s 的慢样本”内部的分位数。
2. **主要链路是：单 stream actor 被 `provider_event` 命令占用 5–10s（日志未记录 subtype，推断主要是完成处理）→ 同期到达的 BidiAppend 在 `actor_wait` 等 actor → 同一 `cursor_request_id` 的 append sequence ticket 串行化，后续 append 的 `sequence_wait` ≈ 前一个 handler 的 `handler_total` → 形成 12–14s 级联。**
   - 55 条 >5s 的 `actor_command_timing` 中 47 条是 `provider_event`；07:20Z 之后 16 条 `actor_wait` 里有 15 条与 `provider_event` 的起止时间精确对齐（结束差 0–12ms）。
   - 377 条 `sequence_wait` 中，343 条（91.0%）在扣掉序列等待后自身工作量 ≤1s；相邻 append 的 `sequence_wait(n) / handler_total(n-1)` p50 = 1.000。
   - 3 个同时具备 `handler_total`、`sequence_wait`、`actor_wait` 的请求，三段账目相加与 `handler_total` 只差 1–3ms，证明 stage 是嵌套而非并列。
3. **checkpoint 超时是这条链上的反馈环，不是独立根因。** Blob ACK 本身也是同一 `cursor_request_id` 上的 BidiAppend（`kv_result` → `metadata` 命令），会排在同一 sequence ticket/actor 队列后面；服务端从 checkpoint Blob dispatch 到 ACK 被处理的时长达到约 11.4–12.7s（服务端计时，不是网络传输时间），远超 5s 窗口（timer 自身也可能被 mailbox 推迟），到期时仍未确认，timeout handler 又以 5.778s 的 actor 命令继续阻塞后续 append。WS-B 的 `checkpoint-timeout.md` 从 checkpoint 侧独立记录了同一组时间线；本文从 Bidi 侧给出交叉印证，但不把 WS-B 的数字当作 WS-A 独立复测。
4. **现有证据不支持“持久化是这两个会话的全局主导因素”。** 全窗口只有 2 条 >2s 的 `session_store_io`：`3,666,667` bytes / 4308ms（main 会话，06:22:20）与 `6,112,388` bytes / 2290ms（daca，07:21:01）。两次都与慢 actor/Bidi 时间窗相邻，但目标会话 `fb7f` 没有 >2s store 事件；sub-2s 写入、同步全量 checkpoint 投影/编译、日志落盘等未分段，不能排除其贡献，也不能据此把持久化排为第一位。
5. **压缩与慢日志增多只有时间相关，不能确认是触发/放大器。** 第一条慢 Bidi 出现在第一次压缩后约 2 分钟；压缩阶段慢事件率从 2.57/min 升到 14.87/min；07:27:31 有一条 `compaction_event` 6760ms 直接阻塞 actor。单次 compaction 占用 actor 有直接观测；06:56Z 后长时间没有已知压缩记录，慢事件仍持续并增长。不能排除压缩后状态（history/checkpoint 投影规模等）的持续影响，但也不能把压缩认定为触发/放大器或根因。
6. **外部模型流/网络不是 Bidi handler 的直接耗时阶段。** 窗口内 Bidi 最大 14,249ms，>30s/60s 为 0；没有 `backend_unavailable`、`timed_out`、502 或 60s 级事件。模型调用自身 12–13s 的 p95 与 Bidi 慢样本量级相近，但对象不同，不能跨对象借证据。
7. **不能解释线上 60s/502。** 本轮最大 Bidi 只有 14.249s，且没有 30s/60s 尾部、传输超时或 502 事件。把 5–14s 的本地排队外推为 60s/502 没有证据；需要失败时刻的完整错误码/传输事件捕获。

## 1. 数据快照、窗口与可复现性

### 1.1 快照边界

源文件：

```text
~/.cursor-local-assistant-v2/logs/diagnostics/diagnostics-20261210T060904.974543000Z-000001.jsonl
```

分析时先复制为固定快照，再只读快照：

```bash
mkdir -p /tmp/ws-a-bidi-latency-7c3e
SNAP=/tmp/ws-a-bidi-latency-7c3e/diagnostics-snapshot.jsonl
cp "$HOME/.cursor-local-assistant-v2/logs/diagnostics/diagnostics-20261210T060904.974543000Z-000001.jsonl" "$SNAP"
shasum -a 256 "$SNAP"
```

| 项 | 值 |
| --- | --- |
| 快照 SHA256 | `5e8b2a3699386c2625b789074a99f9e14ba752891a35ddf719420ea49e42793f` |
| 快照大小 | 2,017,390 bytes |
| 快照行数 | 2,344 |
| 快照时间范围 | `2026-12-10T06:09:04.973009Z` — `2026-12-10T07:29:53.043274Z` |
| 坏行数 | 0 |

源文件在分析期间继续追加。复查时源文件已增长到 2,166,955 bytes / SHA `ffc35df5...`，用同一固定窗口重跑得到**完全相同的 2,344 行和全部计数**；更晚一次前缀检查时源文件为 2,326,360 bytes / 2,701 行，快照仍是其字节前缀（`cmp -n 2017390` 无差异，仅因快照先 EOF）。因此窗口内数据是稳定的；差异只来自窗口外的后追加。

### 1.2 固定分析命令

分析脚本位于 `/tmp/ws-a-bidi-latency-7c3e/`（仅安全字段聚合，无业务正文）：

```bash
cd /tmp/ws-a-bidi-latency-7c3e
export DIAG_PATH=/tmp/ws-a-bidi-latency-7c3e/diagnostics-snapshot.jsonl
export DIAG_END=2026-12-10T07:30:00

python3 -I analyze.py    # 事件计数、stage 分布、去重、分位数、actor/store 列表
python3 -I queue.py      # 相邻 append 的 sequence_wait/handler_total 链、残差、5min 桶
python3 -I phases.py     # 压缩阶段对比、首条慢事件
python3 -I timeline.py   # actor_wait 与 actor 命令、store/checkpoint 的邻接时间线
python3 -I context.py    # pending_exec、backend/request_finished、慢占比估算
```

窗口筛选条件固定为 `2026-12-10T06:09:00 <= timestamp < 2026-12-10T07:30:00`，不依赖文件末尾位置。`DIAG_END` 只影响脚本内的时间上界。诊断快照副本在分析后删除；重跑时把 `DIAG_PATH` 换成 §1.1 的源文件即可，窗口内行集已验证稳定。

### 1.3 慢日志阈值与分母限制

代码阈值（`internal/backend/forwarder/stage_diagnostics.go:18-20`）：

| 阈值 | 值 | 含义 |
| --- | --- | --- |
| `bidiStageSlowThreshold` | 5s | `handler_total` 及单个 stage 只在 ≥5s 或出错时记录 |
| `actorCommandSlowThreshold` | 5s | actor 命令只在执行 ≥5s 时记录 |
| `sessionStoreSlowThreshold` | 2s | store IO 只在 ≥2s 或出错时记录 |

因此：

- 没有事件 ≠ 该阶段耗时为 0，只表示低于阈值或没有采样。
- `actor_command_timing` 的 p50 是在“>5s 条件分布”内的 p50，不能解读为所有 actor 命令的典型耗时。
- BidiAppend 的总请求数没有直接记录。只能用 `append_seqno` 跨度估算慢占比：
  - `daca`：363 个慢 append，seq 范围 1060–3943（跨度 2,884）→ 12.59%
  - `fb7f`：337 个慢 append，seq 范围 1049–4025（跨度 2,977）→ 11.32%
  - 合并 700/5,861 ≈ 11.94%
  - 若假设 seq 从 1 连续，则 `daca` 363/3,943=9.21%、`fb7f` 337/4,025=8.37%、合并 700/7,968=8.79%
  - 这两个数只是量级区间，不是可审计的总体比例；seq 是否连续、是否有流重启均未由日志直接证明。

### 1.4 工单基线 790 条的复核

工单所述“截至 07:19Z，`bidi_stage_timing` 790 条”可以复现，且正好是**两个目标会话**的事件数：

| 截止 | 全部会话 Bidi 事件 | daca | fb7f | daca+fb7f | 其他 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 07:19:00Z | 812 | 419 | 371 | **790** | 22 |
| 07:19:30Z | 814 | — | — | — | — |
| 07:20:00Z | 823 | 420 | 381 | 801 | 22 |
| 07:30:00Z | 1,118 | 564 | 532 | 1,096 | 22 |

07:19Z 全窗口的 `handler_total` p50=6226ms、max=14249ms，与工单的“p50 6200ms/max 14249ms”一致。差异来自：工单的 790 是 daca+fb7f 的事件数，不是全部会话；且 07:19 之后文件仍在追加。**790 是慢事件数，不是 790 个 append，也不是总体请求数。**

## 2. Stage 语义、计时覆盖与防重复计数

### 2.1 各 stage 的计时边界

| 事件/字段 | 代码锚点 | 计时范围 | 是否嵌套 |
| --- | --- | --- | --- |
| `bidi_stage_timing.stage=sequence_wait` | `service.go:451`、`append_seq.go:37` | 从进入 `BidiAppend` 到 `appendSeq.Acquire` 拿到 ticket | 是，在 `handler_total` 内 |
| `bidi_stage_timing.stage=decode` | `service.go:462` 起 | payload 解码 | 是 |
| `bidi_stage_timing.stage=dispatch` | `service.go:504` | `dispatchInboundIntentWithTrace` 整体 | 是 |
| `bidi_stage_timing.stage=stream_lookup` | `actor.go:141-144` | 找到目标 stream | 是，在 `dispatch` 内 |
| `bidi_stage_timing.stage=late_recovery` | `actor.go:145-150` | 迟到 subagent 结果恢复 | 是 |
| `bidi_stage_timing.stage=actor_wait` | `actor.go:172-178` | `postStreamCommandWaitContext`：mailbox 排队 + actor handler 执行 | 是，在 `dispatch` 内 |
| `bidi_stage_timing.stage=handler_total` | `stage_diagnostics.go:159-177` | 从 BidiAppend 入口到 defer `finish()` | 最外层，包含以上全部 |
| `actor_command_timing` | `stage_diagnostics.go:309-340` | actor 出队后 `handleStreamCommand` 的执行时间（含 handler 内锁等待，不含 mailbox 排队） | 不包含 mailbox 排队 |
| `session_store_io` | `stage_diagnostics.go:342-380` | store observer 的 lock_wait/write | 独立对象，不与 Bidi stage 相加 |

**不能把 `handler_total`、`sequence_wait`、`actor_wait`、`actor_command_timing` 相加。** `handler_total` 包含 `sequence_wait` 和 `actor_wait`；`actor_wait` 又包含它等待的命令执行。`actor_command_timing` 是另一个观测对象，只有命令执行 >5s 时才出现。

### 2.2 时间戳口径

`bidi_stage_timing`、`actor_command_timing`、`session_store_io` 的 `timestamp` 都是**事件记录时间（阶段/命令结束）**，不是开始时间：

- stage 开始 = `timestamp - duration_ms`
- actor 命令开始 = `timestamp - duration_ms`
- 时间线中的“开始/结束”均按此换算

### 2.3 窗口内计数

| 项 | 数量 |
| --- | ---: |
| `bidi_stage_timing` 总事件 | 1,118 |
| 去重后的慢 append（`cursor_request_id`,`append_seqno`） | 715 |
| `handler_total` | 715 |
| `sequence_wait` | 377 |
| `actor_wait` | 26 |
| `actor_command_timing` | 55 |
| `session_store_io` | 2 |
| `checkpoint_blob_timeout` / `sync_skipped` / `result` | 3 / 3 / 3 |
| `pending_exec_observation` | 1,095 |
| `tls_handshake_failed` | 52 |
| `backend_forward_finished` | 7 |
| `request_finished` | 6 |

Stage 组合（每个慢 append 可能有多条）：

| 组合 | 数量 |
| --- | ---: |
| `handler_total` + `sequence_wait` | 374 |
| 仅 `handler_total` | 315 |
| `actor_wait` + `handler_total` | 23 |
| `sequence_wait` + `actor_wait` + `handler_total` | 3 |

全窗口无重复的 `(cursor_request_id, append_seqno, stage, duration)`；`(cursor_request_id, append_seqno)` 去重 715 个。`cursor_request_id` 是长生命周期 stream 请求 ID，不是每次 append 的唯一键；唯一键必须加上 `append_seqno`。

### 2.4 嵌套账目校验

3 个同时有 `sequence_wait` 和 `actor_wait` 的请求：

| 会话/request | seq | handler_total | sequence_wait | actor_wait | seq+actor | 残差 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| fb7f / `4d830732` | 1456 | 14,249 | 6,793 | 7,455 | 14,248 | 1ms |
| daca / `c13f154f` | 1505 | 10,965 | 5,684 | 5,279 | 10,963 | 2ms |
| daca / `c13f154f` | 1507 | 11,610 | 5,831 | 5,776 | 11,607 | 3ms |

这说明 `sequence_wait` 和 `actor_wait` 是前后相邻、互不重叠的两段；`handler_total ≈ sequence_wait + actor_wait + 极小自身工作`。26 个 `handler_total`+`actor_wait` 配对中，`handler_total - actor_wait` p50=59ms、max=6,794ms，`handler_total < actor_wait` 为 0，嵌套关系无违例。

## 3. 假设排序与核验

### 3.1 排序总表

| 排序 | 假设 | 角色 | 证据强度 | 关键反证/缺口 |
| ---: | --- | --- | --- | --- |
| 1 | 单 stream actor 被 `provider_event` 命令阻塞（子类型未记录） | 根瓶颈 | 高 | 07:20Z 后 15/16 精确对齐；早期窗口有 1 例更像独立 metadata |
| 2 | 每 request 的 append sequence ticket 串行化 | 放大器 | 高 | 91% 序列等待请求自身 ≤1s；但 315 条仅 `handler_total` 的慢请求无法分解 |
| 3 | checkpoint Blob ACK 与 5s timer 的反馈环 | 反馈放大 | 中高（跨 pane） | WS-B 独立时间线；WS-A 未重复采集 ACK 的服务端 dispatch 时间 |
| 4 | 持久化/全量 checkpoint 投影主导 | 贡献项 | 低—中 | 仅 2 条 >2s store 事件；sub-2s 与 CPU 未分段 |
| 5 | 压缩与慢日志增多的时间相关 | 时间相关/未证明因果 | 低—中 | 首次慢事件在首次压缩后；但无已知压缩时段仍持续慢；单次 compaction 阻塞 actor 有直接观测，压缩后状态的持续影响不能排除 |
| 6 | 外部模型流/网络直接主导 | 非直接对象 | 低 | 无 30/60s、无 502/timeout；模型调用与 Bidi handler 不同对象 |

### 3.2 H1：actor 队列/actor 命令阻塞（根瓶颈，高置信）

数据：

- 55 条 >5s actor 命令：`provider_event` 47、`metadata` 2、`timer_fired` 2、`compaction_event` 2、`exec_result` 2；p50=5,268ms、p90=6,697ms、max=10,123ms。日志只有 `command_kind`，没有 `provider_event` 的 subtype，无法区分 done 事件与普通 model event；5–10s 的形态更像完成处理，但这是推断。
- 按会话：daca 28、fb7f 23、main 1、d24 3。
- 26 条 `actor_wait` 中 23 条能在同会话找到时间重叠的 actor 命令（±100ms/时长容差）。
- **07:20Z–07:30Z 的 16 条 `actor_wait` 中，15 条与 `provider_event` 的结束时间差 0–12ms、开始时间差 0–12ms；第 16 条（07:27:31.872，daca seq3848）与 `compaction_event` 6760ms 对齐。**

示例（结束时间对齐）：

| Bidi `actor_wait` | 会话/seq | 同时刻 actor 命令 | 对齐 |
| --- | --- | --- | --- |
| 07:21:10.258，5,568ms | daca / 3613 | `provider_event` 5,559ms，07:21:04.699–07:21:10.258 | 结束差 <1ms |
| 07:21:02.884，7,871ms | fb7f / 3694 | `provider_event` 7,876ms，07:20:55.008–07:21:02.884 | 结束差 <1ms |
| 07:29:08.628，5,191ms | fb7f / 3998 | `provider_event` 5,203ms，07:29:03.425–07:29:08.628 | 结束差 <1ms |
| 07:27:31.872，5,267ms | daca / 3848 | `compaction_event` 6,760ms，07:27:24.501–07:27:31.261 | 结束差 611ms，时间窗重叠 |

解释：Bidi `actor_wait` 的 `command_kind` 字段是**被等待的 Bidi 命令本身**（多为 `exec_control`/`exec_result`/`metadata`），不是阻塞它的 actor 命令。不能从该字段推断阻塞者类型；必须用同会话 actor 命令的时间线对齐。

反证边界：早期 06:22–06:30 的 10 条 `actor_wait` 中，有 metadata/timer_fired 等多条命令同时在场，无法一一绑定；其中 fb7f seq1049（10,462ms）最接近的是 `timer_fired` 10,123ms（结束差约 404ms），而不是同名 metadata。**“15/16 精确对齐”只适用于 07:20Z 后的窗口；早期窗口只能算时间重叠，不能算精确绑定。**

### 3.3 H2：append sequence ticket 串行化（放大器，高置信）

代码语义：

- `append_seq.go:37` 的 `Acquire` 按 `requestID` 维护 `processing`；同一 request 同时只允许一个 append 处理。
- `service.go:461` 在拿到 ticket 后 `defer appendTicket.Release()`；release 发生在整个 dispatch（包括 `actor_wait`）结束之后。
- 因此 append(n+1) 的 `sequence_wait` 覆盖 append(n) 从入口到 actor handler 完成的整段时间。

数据：

- 377 条 `sequence_wait`：p50=6,127ms、p90=8,247ms、p99=12,574ms、max=12,724ms。
- 对 377 条同时有 `handler_total` 的请求，扣掉 `sequence_wait` 后的残差：
  - p50=2ms、p90=915ms、p99=4,541ms、max=7,456ms
  - ≤1s：343/377 = **91.0%**
  - >1s：34；>2s：28；>3s：16；>5s：3
- 相邻 append 的 `sequence_wait(n) / handler_total(n-1)`：
  - daca：n=185，p50=1.000，min=0.649，max=1.029
  - fb7f：n=179，p50=1.000，min=0.487，max=1.023
  - main：n=5，p50=0.998
  - d24：n=1，1.000

解释：大多数慢 append 在拿到 ticket 后几乎瞬间完成；时间全部花在等前一个 append 释放 ticket。一个 7–10s 的 actor 命令会把它后面所有 append 的 `sequence_wait` 抬高到同一量级，形成 12–14s 的尾部。

反证边界：315 条只有 `handler_total` 的慢 append 没有 >5s 的子 stage。它们可能是两个 3–4s 的 sequence/actor 等待相加，也可能是未分段的 decode/dispatch/其他工作；**不能用“没有 sequence_wait 事件”证明它们没有排队**。慢日志阈值把 sub-5s 的等待全部截断，这是本轮最大的测量盲区。

### 3.4 H3：checkpoint Blob ACK 与 timer 的反馈环（中高，跨 pane）

WS-B 的 `checkpoint-timeout.md` 已核实：

- 06:30 两次 timeout 前，最后一条已处理 ACK 与 timeout 只差 176µs / 205µs；服务端 dispatch 到 ACK 处理时间约 11.7–12.7s（不是网络传输时间）。
- 07:21:04 的第三次 timeout 是另一种形态：`checkpoint_request_id=1436` 的 ACK 在 timeout 后 5.57s 才到，服务端 dispatch 到 ACK 处理时间约 11.42s；即使 timer 准时也会超时。
- timeout 后 `checkpoint_blob_sync_skipped`，迟到 ACK 记 `unmatched`；下一 cycle 重新 dispatch 未确认 Blob 并收到 ACK。
- `timer_fired` 命令自身在 daca 06:30:01.602 执行了 **5,778ms**，与 `checkpoint_blob_timeout` 相差 3ms 结束；这一命令直接阻塞了 actor。

WS-A 的 Bidi 侧交叉印证：

- Blob ACK 是 `kv_result`，在 `actor.go:207` 被映射为 `streamCommandMetadata`，走与普通 append 相同的 `BidiAppend` 入口、同一 `appendSeq` ticket、同一 actor mailbox。
- daca seq1507 的时间线（见 §4.3）显示：`sequence_wait` 结束于 06:29:55.826，随后 `actor_wait` 5,776ms，与 `timer_fired` 5,778ms 对齐，最后在 06:30:01.605 结束（timeout 在 3ms 内落盘）；seq1508 从 06:29:49.994 一直等到 06:30:01.606，自身仅 1ms。
- 07:21:10.258 的 daca seq3613 与 `provider_event` 5,559ms 精确对齐；6.11MB `conversation_context` 写入（2,290ms）在前 3.3s 完成，checkpoint timeout 在 actor 命令开始前 1ms 触发。时间上是连续链，但不能仅凭邻接证明 store 写入导致 timeout。

**推断（非实验证明）**：慢 actor → 同一 request 的 ACK append 被序列等待 → ACK 超过 5s → timeout → timeout handler 再占用 actor 5.8s → 更多 append 被序列等待。这个反馈环能解释 06:30 的成对超时和 07:21 的超时，也解释了为什么 checkpoint 超时总与 11–14s 的 Bidi 慢链同时出现。**不能反向说 checkpoint 是 Bidi 延迟的第一根因**；它同时是结果和放大器。

### 3.5 H4：持久化/全量 checkpoint 投影主导（低—中，未证明）

直接证据只有 2 条 >2s store 事件：

| 时间 | 会话 | 类别 | 写入字节 | 耗时 | 邻接现象 |
| --- | --- | --- | ---: | ---: | --- |
| 06:22:20.518 | main `4919196a` | `conversation_context` write | 3,666,667 | 4,308ms | 与 main `metadata` actor 命令 9,901ms 的末段重叠；不是目标会话 |
| 07:21:01.365 | daca | `conversation_context` write | 6,112,388 | 2,290ms | 3.3s 后 checkpoint timeout；再 1ms 后 `provider_event` 5,559ms |

结论：

- 目标会话 fb7f 在整个窗口没有 >2s store 事件；daca 只有 07:21 一条（且在 07:20 基线之后）。因此“持久化是这两个会话 5–14s 延迟的全局主导因素”**没有证据支持**；可见的 >2s store 事件不足以解释大多数慢 append。
- 但 6.1MB/2.29s 的写入证明大 context 写入可以进入秒级；sub-2s 写入不会落盘，同步全量 checkpoint 投影/编译（`projector.go:814`、`service.go:2762` 的 `compiler.Compile`）也没有分段。它们可能藏在 `provider_event` 的 5–10s 里，当前日志无法拆开。
- 因此持久化/CPU 只能列为“贡献项/待验证”，不能排第一。

### 3.6 H5：压缩（时间相关，未证明因果）

输入来自 `long-session.md` §9：daca 压缩于 06:20:15.991（seq498）、06:43:43.299（seq1085）；fb7f 压缩于 06:24:09.682（seq588）、06:56:42.559（seq1437）。

阶段对比（`handler_total` 慢样本）：

| 阶段 | 时间范围 | 分钟 | handler 数 | 条/min | p50 | max | seq 数 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| A 首次压缩前 | 06:09–06:20:15 | 11.27 | 0 | 0.00 | — | — | 0 |
| B daca1 后 | 06:20:15–06:24:09 | 3.89 | 10 | 2.57 | 5,337 | 10,463 | 6 |
| C fb1 后 | 06:24:09–06:43:43 | 19.56 | 77 | 3.94 | 5,888 | 14,249 | 38 |
| D daca2 后 | 06:43:43–06:56:42 | 12.99 | 133 | 10.24 | 5,972 | 8,778 | 62 |
| E fb2 后 | 06:56:42–07:30 | 33.29 | 495 | 14.87 | 6,603 | 12,756 | 271 |

- 第一条慢 Bidi 是 06:22:16.400，距第一次压缩约 2 分钟；首次压缩前 11 分钟没有慢事件。
- 慢事件率随阶段上升，5 分钟桶在 07:10 达到 90 条；p50 从 5.3s 升到 6.6s。
- 07:27:31.261 的 daca `compaction_event` 6,760ms 直接阻塞 actor，Bidi seq3848 `actor_wait` 5,267ms 与之重叠；这是单次 compaction 命令直接占用 actor 的一次观测。
- 但 06:56:42 之后到 07:27:31 之前没有已知压缩记录，慢事件仍持续并增长；因此无法从现有记录证明压缩是必要条件。同时也可能存在未记录/低于阈值的压缩，或压缩后状态（history/checkpoint 投影规模等）的持续影响，不能排除。阶段划分也不是受控实验，模型负载、append 到达率、history 大小都在变化。

**结论：压缩与慢日志增多只能确认时间相关；单次 `compaction_event` 占用 actor 有直接观测；不能排除压缩后状态的持续影响，也不能证明压缩是触发/放大器或根因。**

### 3.7 H6：外部流/网络直接主导（不支持）

- Bidi 最大 14,249ms；`>30s`=0，`>60s`=0。
- 全部 1,118 条 Bidi 事件状态为 `degraded/slow`，无 `failed`、`canceled`、`timeout`。
- 本窗口内没有 `backend_unavailable`、`timed_out`、502；`backend_forward_finished` 的 7 条错误全是 06:09:08–06:09:22 启动期：3 个 404（ListMarketplaces/ListMarketplacePlugins/GetTeamCommands）、3 个 525（CppEditHistoryStatus/FSIsEnabledForUser/AvailableModels）、1 个 404（UpdateVscodeProfile）；`request_finished` 6 条 525 也在启动期。它们早于第一条慢 Bidi（06:22:16），不构成本窗口的 5–14s 解释。
- §9 的 602 次真实 DeepSeek 调用 p95 12.7/13.1s、0 错误；模型调用本身是另一个观测对象，不能拿它的 p95 证明 Bidi handler 的耗时。
- `pending_exec_observation` 1,095 条中 1,090 条是 `ignored_stale_control`（`stream_close`），5 条 `ignored_recently_completed`（`shell_stream`），没有 `missing_control`；这些在代码中直接返回，不进入 actor dispatch，不能解释 5–14s 排队。它们是高频噪声，不是主因。

## 4. 可审计慢请求时间线

约定：所有时间均为 UTC；事件 `timestamp` 是结束时间；`start = end - duration`；`duration` 单位 ms。只列安全字段。短 request id：`c13f154f`=daca，`4d830732`=fb7f，`a463d12e`=main。

### 4.1 T1：fb7f seq1456，最大 14,249ms（actor 直接阻塞 + 序列放大）

| 事件 | 结束时间 | 耗时 | 开始时间 | 说明 |
| --- | --- | ---: | --- | --- |
| `handler_total` | 06:30:01.552 | 14,249 | 06:29:47.303 | 本轮最慢 |
| `sequence_wait` | 06:29:54.096 | 6,793 | 06:29:47.303 | 等前一个 append 释放 ticket |
| `actor_wait` | 06:30:01.552 | 7,455 | 06:29:54.097 | Bidi 命令 `exec_control` 等 actor |
| `actor_command_timing` `provider_event` | 06:30:01.552 | 7,462 | 06:29:54.090 | 阻塞 actor 的命令；与 actor_wait 同刻结束 |
| `checkpoint_blob_timeout` | 06:30:06.812 | — | — | 本轮结束 5.26s 后超时；属于后续反馈 |

解释：seq1456 在 06:29:54.096 拿到 ticket，6ms 前一个 `provider_event` 刚开始；它自己的命令排在该 provider_event 后面，直到 06:30:01.552 才执行完。总耗时 = 6,793ms 序列等待 + 7,455ms actor 等待 + 1ms 自身。**这是“actor 阻塞 + 序列票据”最干净的单请求证据。**

### 4.2 T2：fb7f seq1457，12,626ms（几乎纯序列等待）

| 事件 | 结束时间 | 耗时 | 开始时间 | 说明 |
| --- | --- | ---: | --- | --- |
| `handler_total` | 06:30:01.553 | 12,626 | 06:29:48.927 | 在 seq1456 持有 ticket 期间到达 |
| `sequence_wait` | 06:30:01.552 | 12,626 | 06:29:48.926 | 全程等 seq1456 释放 ticket |
| 无 `actor_wait` | — | — | — | 拿到 ticket 后 1ms 完成 |

同一串行链上的后续：seq1458 `sequence_wait` 12,574/handler 12,575；seq1459 12,599/12,600；seq1461 8,103/12,644；seq1462 12,650/12,651。**一个 14.2s 的头部请求把同一 request 的后续 append 全部抬到 12.6s 量级。** 这是“慢日志 p50 6s、max 14s”中长尾的直接生成机制。

### 4.3 T3：daca seq1507 + seq1508，11,610/11,613ms（timer/checkpoint 阻塞 + 级联）

| 事件 | 结束时间 | 耗时 | 开始时间 | 说明 |
| --- | --- | ---: | --- | --- |
| seq1507 `handler_total` | 06:30:01.605 | 11,610 | 06:29:49.995 | |
| seq1507 `sequence_wait` | 06:29:55.826 | 5,831 | 06:29:49.995 | 等前一个 append |
| seq1507 `actor_wait` | 06:30:01.605 | 5,776 | 06:29:55.829 | Bidi 命令 `metadata` |
| `actor_command_timing` `timer_fired` | 06:30:01.602 | 5,778 | 06:29:55.824 | 阻塞 actor 的 timer 命令 |
| `checkpoint_blob_timeout`（daca） | 06:30:01.605 | — | — | `missing_blob_count=1` |
| `checkpoint_blob_sync_skipped` | 06:30:01.605 | — | — | `reason=blob_sync` |
| `checkpoint_blob_result` `unmatched` | 06:30:01.622 | — | — | `checkpoint_request_id=731` |
| seq1508 `sequence_wait` | 06:30:01.606 | 11,612 | 06:29:49.994 | 全程等 seq1507 |
| seq1508 `handler_total` | 06:30:01.607 | 11,613 | 06:29:49.994 | 自身约 1ms |

解释：seq1507 在 06:29:55.826 拿到 ticket，2ms 前 `timer_fired` 开始；它等 timer 执行完（5,778ms）后才完成，timeout 事件在 3ms 后落盘。seq1508 从 06:29:49.994 起就排在 seq1507 后面，整整等了 11.6s，拿到 ticket 后 1ms 完成。WS-B 将这条 `metadata` 识别为 Blob ACK 对应的 metadata 命令：它在 timeout 之后才被 actor 处理，因此 id731 记 `unmatched`。**checkpoint timeout 不是孤立事件：它对应的 timer 命令本身就在 actor 上阻塞了 5.8s，并且是 seq1507/1508 的直接阻塞源；而被 timeout 等待的 ACK 本身又在同一条 Bidi 队列里，形成自我强化的反馈环。**

### 4.4 T4：daca seq3613，07:21:10.258，8,341ms（store 写入 + timeout + provider_event 的连续链）

| 事件 | 结束时间 | 耗时 | 开始时间 | 说明 |
| --- | --- | ---: | --- | --- |
| `session_store_io` daca | 07:21:01.365 | 2,290 | 07:20:59.075 | `conversation_context` write，6,112,388 bytes |
| `checkpoint_blob_timeout`（daca） | 07:21:04.698 | — | — | `missing_blob_count=1` |
| `checkpoint_blob_sync_skipped` | 07:21:04.699 | — | — | `reason=blob_sync` |
| `actor_command_timing` `provider_event` | 07:21:10.258 | 5,559 | 07:21:04.699 | timeout 后 1ms 开始 |
| seq3613 `actor_wait` | 07:21:10.258 | 5,568 | 07:21:04.690 | Bidi 命令 `exec_result` |
| seq3613 `handler_total` | 07:21:10.258 | 8,341 | 07:21:01.917 | |
| `checkpoint_blob_result` `unmatched` | 07:21:10.262 | — | — | `checkpoint_request_id=1436`；ACK 比 timeout 晚 5.57s（WS-B） |

解释：大 context 写入 2.29s 结束后 3.3s，checkpoint timeout；timeout 后 1ms，`provider_event` 开始并占用 actor 5.56s；seq3613 在 07:21:04.690 开始等 actor，直到 provider_event 结束。ACK 在 provider_event 结束后 4ms 才被处理。**这条链证明持久化/checkpoint/actor/Bidi 四者在同一时间窗内连续发生，但不能仅凭相邻证明“6.1MB 写入导致 timeout”；ACK 也可能是被同一 Bidi 队列拖晚的。**

### 4.5 T5：daca seq3848，07:27:31.872，5,267ms（compaction 直接阻塞）

| 事件 | 结束时间 | 耗时 | 开始时间 | 说明 |
| --- | --- | ---: | --- | --- |
| `actor_command_timing` `compaction_event` | 07:27:31.261 | 6,760 | 07:27:24.501 | 压缩命令占用 actor |
| seq3848 `actor_wait` | 07:27:31.872 | 5,267 | 07:27:26.605 | Bidi 命令 `metadata` |
| seq3848 `handler_total` | 07:27:31.872 | 5,268 | 07:27:26.604 | |

解释：这是单次 compaction 命令直接占用 actor 的一次观测。compaction_event 比 actor_wait 早 611ms 结束，时间窗重叠但并非精确同刻；仍可确认压缩命令与 Bidi 等待在同一 actor 上串行。

## 5. 压缩前后对比与因果边界

§3.6 的阶段表显示：首次压缩前没有慢事件；压缩后慢事件率逐阶段上升；但 06:56 后没有已知压缩的约 30 分钟里慢事件仍持续。可得到的边界：

- **已核实**：第一条慢 Bidi 在第一次压缩后约 2 分钟；07:27 有一条 compaction_event 直接阻塞 actor 6.76s。
- **推断/待验证**：压缩后的 history/checkpoint 投影规模、store 写入、actor 完成处理可能持续影响 `provider_event` 耗时；单次 compaction 本身会短暂占用 actor（07:27 有直接观测）。但本轮没有压缩前后同请求对照，不能确认这种持续影响的大小。
- **未知**：没有压缩前后的同请求对照，也没有总 append 分母；无法量化压缩贡献的毫秒数或证明因果。模型负载、客户端 append 到达率、会话历史增长都是混杂因素。
- **结论**：压缩与慢日志增多只能确认时间相关；单次 compaction 占用 actor 有直接观测；不能排除压缩后状态的持续影响，也不能证明压缩是触发/放大器或根因。

## 6. 对线上 60s/502 的判断

**不足以解释，且不得外推。**

- 本窗口 Bidi 最大 14,249ms；`>30s`=0、`>60s`=0。
- 无 `failed`/`timeout`/`canceled` Bidi 事件；无 `backend_unavailable`/`timed_out`/502；启动期 525/404 与慢 Bidi 无时间重叠。
- 5–14s 的本地 actor/sequence 排队可以解释用户感到的“长会话变慢”，但不能解释 60s 级 stall 或 502。60s/502 可能来自其他路径（客户端/代理/上游/连接生命周期），当前日志没有对应证据。
- 要解释 60s/502，需要在失败时刻捕获：完整 Bidi 请求计数与取消/超时事件、Connect/HTTP 传输错误、RunSSE 连接状态、上游模型调用终态。不能把本轮的 14.249s 尾部当作 60s 的证据。

## 7. 最小代码改动候选（仅记录，不实现）

优先级：先取证，再评估行为改动。WS-B 负责 checkpoint 语义，以下诊断项中与 checkpoint 相关的部分应由 WS-B 主导或协同。

### A. 诊断（低风险，建议先做）

1. **`actor_command_timing` 增加**：`provider_event` 子类型（done vs 普通 model event）、命令入队时间/ mailbox 等待、`timer_fired` 的 timer kind、`compaction_event` 的阶段。当前只有 `command_kind`，无法区分 47 条 `provider_event` 里哪些是完成处理，也无法解释 timer 5.778s 的内部构成。
2. **`handleProviderDoneEvent` 内部分段**：flush assistant text、usage 持久化、token state、summary sync、checkpoint projection/compile、publish，各自耗时。当前只能看到 5–10s 的黑盒。
3. **Bidi 全量分母**：记录每个 `cursor_request_id` 的 append 总数/慢 append 数，或至少记录首末 seq 与缺口；否则无法把慢样本比例提升为总体比例。
4. **checkpoint 侧**（WS-B）：记录 dispatch→timeout 的 wall-clock、timer 到期→handler 执行的延迟、timeout 时 pending 数量、`terminal.kind` 安全枚举。WS-B 已在其文档中列为候选 A。

### B. 行为（需设计评审，不建议本轮直接改）

1. **把全量 checkpoint 投影/编译移出 actor 同步路径**：缓存/增量投影，或异步生成后发布；风险是快照版本、顺序、terminal 完成语义，必须重新验证 `publishReadyCheckpoint`/`finishSuccessfulTurnAfterCheckpoint`。
2. **避免在 actor 上做阻塞式诊断/日志写入**：如果后续分段证明 5.8s timer 或 5–10s provider_event 中有日志/落盘阻塞，应改为有界异步；风险是丢诊断与内存增长。
3. **不要简单地提前释放 append ticket**：ticket 在 dispatch 完成后释放是当前顺序/ACK 语义的一部分；提前释放可能让同一 request 的 append 乱序，风险高于收益。若要做，必须先定义 per-append 顺序与幂等契约。
4. **checkpoint timeout/ACK 去竞速**（WS-B 候选 C）：让 timeout 检查已排队的 ACK，或把 timer 移出同一 actor 队列；改动并发/终态语义，需 WS-B 主导。

### C. 回归 seam

- `internal/backend/forwarder/stage_diagnostics_test.go`（stage 字段白名单、阈值、actor 计时）
- `internal/backend/forwarder/append_seq_test.go`（顺序、stale、重启）
- `internal/backend/forwarder/checkpoint_blobs_test.go`、`checkpoint_timeout_diagnosis_test.go`（超时/迟到 ACK/下一 cycle）
- `internal/backend/forwarder/long_session_result_consistency_test.go`（长会话结果一致性）
- B3 相关回归测试（cancel/close 顺序），以及 `TestLongSessionSubagentResultsExactlyOnce` 一类整链用例
- 若改 provider done 分段/异步，还需覆盖 `handleProviderDoneEvent` 的 tool-call、resume、terminal、compact 分支

## 8. 验证边界、状态与缺口

- 本轮未改真实实例、未重启、未构建安装、未改配置、未发模型/API 请求、未 commit/push；只读 diagnostics、app 日志、history 诊断元数据与产品代码。
- 未修改产品代码、已有测试或其他 pane 文件；唯一产物是本文件。
- 交付状态：**`verified-partial`**。
- 已核实：慢样本计数/分位、stage 嵌套账目、actor/provider_event 对齐、sequence ticket 链、压缩与慢日志的时间相关、无 60s/502 事件。
- 未核实：315 条仅 `handler_total` 慢请求的内部构成；provider_event 5–10s 的内部子步骤；sub-2s store 写入与全量投影/编译的贡献；ACK 晚到是客户端延迟还是后端排队（WS-B 也未区分）；线上 60s/502 的根因。

| 事实层级 | 内容 |
| --- | --- |
| 已核实（真实日志） | 1,118 条慢事件、715 个慢 append；3 个三段嵌套请求账目差 1–3ms；377 条 sequence_wait 中 343 条残差 ≤1s；相邻 sequence_wait/handler_total p50=1.000；07:20Z 后 15/16 actor_wait 与 provider_event 精确对齐；55 条 actor 命令中 47 条 provider_event；checkpoint timeout 3 次、store >2s 2 次；无 >30s/60s、无 502/timeout |
| 基于证据的推断 | 47 条 provider_event 中多数是完成处理（subtype 未记录）；checkpoint ACK 与 timer 构成反馈环（WS-B 交叉证据）；持久化/全量投影可能是 provider_event 内部贡献项；压缩后状态（history/checkpoint 投影规模等）可能持续影响耗时，但未证明 |
| 未知 | 315 条仅 handler_total 慢请求的内部构成；provider_event 5–10s 的子步骤；sub-2s store 写入与 CPU 投影/编译的占比；ACK 晚到是客户端还是后端排队；线上 60s/502 的根因 |

- 证据缺口分类：
  - `data`：慢日志无总体分母、无命令 subtype/入队时间、无 actor 队列深度；app 日志轮转很快，目标窗口旧 app log 已不可用，本轮未把 app log 作为时间线来源；history 聚合数据只引用 `long-session.md` §9 与 WS-B 的结论，未由 WS-A 重新查询。
  - `test`：没有真实客户端 E2E 的慢路径注入；合成测试不能证明线上时序。
  - `env`：只读窗口、未做受控实验；压缩/负载/到达率不可控。
  - `product-decision`：checkpoint 超时的降级语义与是否接受“下轮补齐”需产品/架构确认（WS-B 已列）。

## 9. 复现说明

- 诊断快照副本在分析后删除（避免遗留日志副本）；源文件按固定时间窗仍可复现上述行集，且已验证窗口内结果不随后追加变化。
- 分析脚本保留在 `/tmp/ws-a-bidi-latency-7c3e/`，仅做安全字段聚合，不含 prompt/正文/tool 参数或结果。重跑方式：

```bash
export DIAG_PATH="$HOME/.cursor-local-assistant-v2/logs/diagnostics/diagnostics-20261210T060904.974543000Z-000001.jsonl"
export DIAG_END=2026-12-10T07:30:00
python3 -I /tmp/ws-a-bidi-latency-7c3e/analyze.py
python3 -I /tmp/ws-a-bidi-latency-7c3e/queue.py
python3 -I /tmp/ws-a-bidi-latency-7c3e/phases.py
python3 -I /tmp/ws-a-bidi-latency-7c3e/timeline.py
python3 -I /tmp/ws-a-bidi-latency-7c3e/context.py
```

- 由于源文件继续追加，`shasum` 会变化；窗口筛选条件固定，窗口内行集已验证稳定。若源文件轮转/删除，需用同一窗口的历史副本；本文件记录的快照 SHA 可用于确认副本身份。
