# 流式错误提示修正证据（HTTP 200 + 流截断）

- 日期：2026-12-10
- 工单：`/tmp/ws-a-stream-error-detail-fix-20261210.md`
- 范围：只修正终态客户端错误详情；不实现、不启用任何重试。
- 结论状态：`verified-partial`。代码与 `internal/backend/forwarder` 包级测试通过；运行中的 BYOK 二进制未重新构建/重启，生产实例仍是旧行为，不能宣称生产已修复。

## 1. 问题与真实证据锚点

真实故障证据见 `docs/features/subagent-runtime-stability/evidence/interrupted-resume-stream-decode.md`：

- 请求最终收到 HTTP 200，响应仅 14 字节后 EOF，没有有效模型事件或完成标记。
- BYOK 发往客户端的终态错误为：
  - `detail = stream_decode (no HTTP status)`
  - `additionalInfo.http_status = 200`
  - `isRetryable = false`
  - `stream_recovery_attempts = 0`

同一终态里，`detail` 说“没有 HTTP 状态”，`additionalInfo` 却是 `200`，客户端看到互相矛盾的信息。

## 2. 根因

`safeProviderTerminalMessage` 只从 `HTTPStatusError` 提取 HTTP 状态。流截断走 `StreamTruncatedError`，其分类是 `ProviderErrorStreamDecode`，错误对象本身不携带 HTTP 状态，因此统一落到 `stream_decode (no HTTP status)`。

实际 HTTP 状态已经记录在 `ActiveStream.ProviderStreamStats.HTTPStatus`（由 `StreamDiagnostics` 写入）。`runSSEAdditionalInfo` 会从终态事件读取该状态并输出 `http_status=200`，但错误详情生成时没有读取它，导致两处不一致。

## 3. 修改点

只改三个文件，均为本任务必要代码/测试：

```text
internal/backend/forwarder/service.go                      | 34 +++++++-
internal/backend/forwarder/run_sse_terminal_error_test.go  | 107 +++++++++++++++++++++
internal/backend/forwarder/provider_stream_final_test.go   |  61 ++++++++++++
3 files changed, 197 insertions(+), 5 deletions(-)
```

### 3.1 新增受限的消息补全函数

`internal/backend/forwarder/service.go:2516`

```go
func safeProviderTerminalMessageWithHTTPStatus(err error, httpStatus string) string {
	message := safeProviderTerminalMessage(err)
	status := strings.TrimSpace(httpStatus)
	if status == "" || status == "not_recorded" || strings.IndexFunc(status, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return message
	}
	const noStatusSuffix = " (no HTTP status)"
	if !strings.HasSuffix(message, noStatusSuffix) {
		return message
	}
	category := strings.TrimSuffix(message, noStatusSuffix)
	if category != modeladapter.ProviderErrorStreamDecode {
		return message
	}
	// HTTP 已响应但流在完成标记前结束；不能把 200 写成完整成功，也不推断远端原因。
	return fmt.Sprintf("%s (HTTP %s; response stream incomplete)", category, status)
}
```

约束：

- 只对 `stream_decode` 且原消息以 `(no HTTP status)` 结尾的情况生效。
- HTTP 状态为空、`not_recorded` 或非纯数字时保持原消息。
- 不改变 `HTTPStatusError` 已有的 4xx/5xx 文案。
- 新文案明确是“流未完整结束”，不把 HTTP 200 写成成功，也不推断 EOF 来自 provider、网关还是传输层。

### 3.2 接入真实终态路径 `closeStreamWithProviderError`

`internal/backend/forwarder/service.go:2557`

```go
stream.mu.Lock()
terminalHTTPStatus := stream.ProviderStreamStats.HTTPStatus
stream.mu.Unlock()
errorText := safeProviderTerminalMessageWithHTTPStatus(providerErr, terminalHTTPStatus)
```

这是 `handleProviderDoneEvent` 处理 provider 终态错误时实际经过的路径。

### 3.3 接入直接失败路径 `failStream`

`internal/backend/forwarder/service.go:2880`

```go
stream.mu.Lock()
applyProviderTerminalErrorStats(&stream.ProviderStreamStats, cause)
terminalHTTPStatus := stream.ProviderStreamStats.HTTPStatus
stream.mu.Unlock()
errorText = safeProviderTerminalMessageWithHTTPStatus(cause, terminalHTTPStatus)
if resolvedTerminalCode == "unknown" {
	resolvedTerminalCode = "provider_error"
}
```

这里把 `applyProviderTerminalErrorStats` 提前到生成消息之前，确保错误对象自带状态时也先落入统计再取状态；错误分类与 `resolvedTerminalCode` 逻辑未改。

## 4. RED 证据

环境统一为工单指定的离线 Go 环境：

```bash
HOME=$(mktemp -d) GOENV=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off \
  GOFLAGS=-mod=readonly GOPATH=/Users/yaogj/go \
  GOMODCACHE=/Users/yaogj/go/pkg/mod \
  GOCACHE=/Users/yaogj/Library/Caches/go-build
```

### 4.1 RED：消息函数与 `failStream` 直接路径

实现前先加入同签名空实现仅保证测试可编译，运行：

```bash
go test ./internal/backend/forwarder \
  -run 'TestFailStreamHTTP200TruncatedDetailMatchesAdditionalInfo|TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages' \
  -count=1 -v
```

输出：

```text
--- FAIL: TestFailStreamHTTP200TruncatedDetailMatchesAdditionalInfo (0.02s)
    run_sse_terminal_error_test.go:177: terminal message = "stream_decode (no HTTP status)", want "stream_decode (HTTP 200; response stream incomplete)"
--- FAIL: TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages (0.00s)
    --- FAIL: TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/truncated_after_HTTP_200 (0.00s)
        run_sse_terminal_error_test.go:246: message = "stream_decode (no HTTP status)", want "stream_decode (HTTP 200; response stream incomplete)"
FAIL
FAIL	cursor/internal/backend/forwarder	0.701s
```

### 4.2 RED：真实终态链 `handleProviderDoneEvent`

为确认入口链测试本身能捕获缺陷，临时把 `closeStreamWithProviderError` 的消息计算还原为旧调用 `safeProviderTerminalMessage(providerErr)`，只运行该测试：

```bash
go test ./internal/backend/forwarder \
  -run '^TestProviderStreamHTTP200TruncatedTerminalDetailMatchesAdditionalInfo$' \
  -count=1 -v
```

输出：

```text
=== RUN   TestProviderStreamHTTP200TruncatedTerminalDetailMatchesAdditionalInfo
    provider_stream_final_test.go:824: terminal message = "stream_decode (no HTTP status)", want "stream_decode (HTTP 200; response stream incomplete)"
--- FAIL: TestProviderStreamHTTP200TruncatedTerminalDetailMatchesAdditionalInfo (0.04s)
FAIL
FAIL	cursor/internal/backend/forwarder	0.714s
```

临时还原已恢复，最终代码中不存在该旧调用；`git diff --check` 通过。

## 5. GREEN 证据

### 5.1 定向测试（最终代码）

```bash
go test ./internal/backend/forwarder \
  -run 'TestFailStreamHTTP200TruncatedDetailMatchesAdditionalInfo|TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages|TestProviderStreamHTTP200TruncatedTerminalDetailMatchesAdditionalInfo' \
  -count=1 -v
```

输出：

```text
=== RUN   TestProviderStreamHTTP200TruncatedTerminalDetailMatchesAdditionalInfo
--- PASS: TestProviderStreamHTTP200TruncatedTerminalDetailMatchesAdditionalInfo (0.04s)
=== RUN   TestFailStreamHTTP200TruncatedDetailMatchesAdditionalInfo
--- PASS: TestFailStreamHTTP200TruncatedDetailMatchesAdditionalInfo (0.01s)
=== RUN   TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages
=== RUN   TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/typed_524
=== RUN   TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/typed_401
=== RUN   TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/transport_without_response
=== RUN   TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/truncated_after_HTTP_200
=== RUN   TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/truncated_without_status
--- PASS: TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages (0.00s)
    --- PASS: TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/typed_524 (0.00s)
    --- PASS: TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/typed_401 (0.00s)
    --- PASS: TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/transport_without_response (0.00s)
    --- PASS: TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/truncated_after_HTTP_200 (0.00s)
    --- PASS: TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages/truncated_without_status (0.00s)
PASS
ok  	cursor/internal/backend/forwarder	0.549s
```

### 5.2 全 forwarder 包回归（最终代码）

```bash
go test ./internal/backend/forwarder -count=1
```

输出：

```text
ok  	cursor/internal/backend/forwarder	117.168s
```

### 5.3 格式检查

```bash
gofmt -l internal/backend/forwarder/service.go \
  internal/backend/forwarder/run_sse_terminal_error_test.go \
  internal/backend/forwarder/provider_stream_final_test.go
```

无输出；`git diff --check` 退出码 0。

## 6. 测试覆盖与真实入口范围

### 6.1 真实终态链覆盖

`TestProviderStreamHTTP200TruncatedTerminalDetailMatchesAdditionalInfo`（`provider_stream_final_test.go:778`）使用 `providerTerminalCaptureFixture`，并通过 `StreamDiagnostics` 构造真实形状：

```go
RecordHeader(http.StatusOK, 1, headerAt)
RecordBytes(14, firstByteAt)
RecordClose(io.ErrUnexpectedEOF)
```

随后调用实际入口 `handleProviderDoneEvent`，错误为 `providerTerminalError{cause: &modeladapter.StreamTruncatedError{...}}`，经过：

```text
handleProviderDoneEvent
  -> closeStreamWithProviderError
  -> failActiveStream / providerFailedCheckpointTerminal
  -> checkpoint
  -> finishFailedTurnAfterCheckpoint
  -> FailEvent
  -> buildTerminalStreamError
  -> buildRunSSEProviderError
  -> buildRunSSEStructuredErrorWithDetail
```

断言：

- 终态 `StreamEvent` 详情精确等于 `stream_decode (HTTP 200; response stream incomplete)`。
- `TerminalHTTPStatus == "200"`。
- 由 `buildTerminalStreamError` 提取的 RunSSE `ErrorDetails.custom.detail` 与终态详情一致。
- `additionalInfo.http_status == "200"`。
- `error_category == "stream_decode"`。
- 详情不包含注入的 secret / prompt 文本。

### 6.2 `failStream` 直接路径覆盖

`TestFailStreamHTTP200TruncatedDetailMatchesAdditionalInfo`（`run_sse_terminal_error_test.go:148`）直接调用 `failStream`，设置 `ProviderStreamStats{Attempt: 1, HTTPStatus: "200"}`，断言同上，并额外确认详情与 `additionalInfo` 一致、无敏感内容泄漏。

### 6.3 既有错误文案回归

`TestSafeProviderTerminalMessageWithHTTPStatusPreservesExistingMessages`（`run_sse_terminal_error_test.go:204`）覆盖：

| 场景 | 期望文案 |
| --- | --- |
| 已带类型的 524 | `server_5xx status=524` |
| 已带类型的 401 | `status_4xx status=401` |
| 传输层无响应 | `transport error (no HTTP response)` |
| HTTP 200 后截断 | `stream_decode (HTTP 200; response stream incomplete)` |
| 截断且无状态 | `stream_decode (no HTTP status)` |

所有分支均断言不包含 `sk-secret` 与完整 prompt 文本。

## 7. 明确未改变的行为

本次没有改动：

- 错误分类：仍为 `ProviderErrorStreamDecode` / `stream_decode`。
- 重试策略与次数：没有新增、启用或修改重试；真实证据中的 `stream_recovery_attempts=0` 语义不受影响。
- fallback、checkpoint、模型输入、历史存储。
- 真实配置与运行实例。
- `additionalInfo` 的生成逻辑；只是让 `detail` 与其一致。

## 8. 未验证边界

1. 未重新构建、安装、发布或重启 BYOK；当前运行实例仍是旧二进制，生产环境尚未获得此修复。
2. 未调用真实 API/模型，未使用真实 HTTP 传输；HTTP 200 + 14 字节 + EOF 是通过合成 `StreamDiagnostics` 与类型化错误构造的。
3. 未在 Cursor 客户端 UI 中验证展示效果；只验证了服务端终态事件与 RunSSE proto `ErrorDetails`。
4. 未验证 `stream_decode` 以外、且错误对象不带 HTTP 状态但统计中有状态的分类；这些分类按设计保持原文案。
5. 未运行全仓测试，只运行了 `internal/backend/forwarder` 全包及上述定向测试。
6. 未读写真实配置或真实会话。

## 9. 收口判断

- 实现：完成。
- 接线：`closeStreamWithProviderError` 与 `failStream` 两条终态发布路径均已接入。
- 验证：包级与入口链测试通过，属于 `verified-partial`。
- 生产状态：未修复。需由主控在获授权后构建/安装/重启，才能让运行实例生效。

## 主控独立复核（2026-12-10）

- 复核 `git diff internal/backend/forwarder/`：改动集中在 `safeProviderTerminalMessageWithHTTPStatus` 与 `closeStreamWithProviderError`、`failStream` 两处调用；`failStream` 中把 `applyProviderTerminalErrorStats` 移到取状态之前，逻辑等价，仅状态可用。非 `stream_decode` 或无数字状态时原样返回，未触及分类/重试/fallback。
- 主控独立复跑定向组：`go test ./internal/backend/forwarder/ -run 'TestProviderStreamHTTP200TruncatedTerminalDetailMatchesAdditionalInfo|TestFailStreamHTTP200TruncatedDetailMatchesAdditionalInfo|TestSafeProviderTerminalMessage' -count=1 -v` → 全部 PASS（ok 0.551s）。包级全量由 WS-A 报告 117.168s PASS，主控未重复全包。
- 维护性备注：正则式尾缀判断依赖 `safeProviderTerminalMessage` 的字符串格式；后续若改分类文案需同步单测（已覆盖 524/401/无响应/有状态截断/无状态截断五例）。
- 现状：单元/集成层 `verified-partial`；真实运行实例仍是旧二进制，生产未生效；GUI 文案未验证。
