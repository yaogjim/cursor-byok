## 收尾复核（当前结论）

- **取消时的实际渠道**：请求终态取同一请求、同一代次已经解析的实际渠道 ID/名称，回退取最后一次已上报的渠道，未解析留空。迟到的渠道回调不能改写终态或污染新请求。
- **取消来源**：服务端内部切换、被新请求取代、客户端断连、模型服务超时和上下文取消分别记录。导入失败不是取消；原生 `CancelAction.reason` 无法证明是谁触发取消，保留 `unknown_cancel`，不按空值或文案猜测。原生取消和历史回放行为保持不变。
- **回归覆盖**：已实测真实后端入口、模拟上游的快速换渠道、导入取消、首个终态和迟到回调隔离。逐 Blob 事件无 32 条上限；原生 root 图片和未知字段的严格校验保持不变。
- **基线失败**：两项请求索引失败由 `1d728f1` 修复；另一个基线可复现的 Host 清理竞态已通过服务级后台任务取消、等待及测试夹具清理处理，见[基线失败清单](基线失败清单.md)。
- **复核后的并发修复**：取消命令成功入队才提交取消状态；历史维护锁被旧服务持有时，新服务会等待并重试；关闭超时会返回错误，后续可继续等待后台任务和诊断写入真正结束。
- **验证范围**：上述并发修复以定向竞态回归验证。此前的全量后端、定向竞态及 Host 清理 1,000 次单核调度结果见[测试覆盖清单](../../testing-coverage-ledger.md)，不代表本次修复后又执行了全量。
- **范围**：已安装 Cursor 客户端和外部模型服务均未进行实机验收。

以下保留历史评审过程；其中阻塞项和静态判断不再代表当前工作区。

## Review 结论（历史）

当前实现的附件导入主链路已经基本完成，但**暂不建议合并**。原因是当前工作区的完整测试仍然失败，并且通道贯穿与取消来源建模还有实质性缺口。

没有发现需要修改原生 root 图片解析规则的问题；当前严格校验仍然保留，符合“不放宽协议校验”的约束。

## Blocking：完整测试未通过

本轮重新验证结果如下：

- 导入、取消、终态保护、代次隔离和通道并发相关的筛选测试通过：
  - `go test ./internal/backend/forwarder -count=1 -run ...`
  - 结果：`ok cursor/internal/backend/forwarder`
- `forwarder` 完整测试失败：
  - `TestRecordTurnUsageSnapshotWritesRequestIndexRow`
  - `TestRecordTurnUsageSnapshotRecordsProviderErrorStatus`
  - 两个测试均得到 `request index rows = 0, want 1`
- `internal/backend/...` 完整测试也失败：
  - `TestHostGetManagedSkillsUnsignedFallbackEmptySkills`
  - 失败发生在临时目录清理阶段，提示 `history: directory not empty`

其中，`request_index` 失败与本次附件、诊断和通道改动没有直接对应的差异，当前看起来更像已有基线问题或独立回归；但在没有确认基线之前，当前工作区仍不能视为全绿。

## P1：通道解析没有贯穿到 forwarder 运行时和终态事件

当前 provider 请求只携带模型 ID，没有保存实际解析出的渠道：

```498:520:internal/backend/forwarder/types.go
type ProviderRequest struct {
	RequestID      string
	ConversationID string
	RunID          string
	ModelCallID    string
	ModelID        string
	// Purpose 为空时按主对话调用处理。
	Purpose             providerPurpose
	Mode                agentv1.AgentMode
	ThinkingEffort      string
	Messages            []modeladapter.Message
	StableMessageCount  int
	Tools               []json.RawMessage
	MaxTokens           int
	EnforceOutputLimit  bool
	RequestKnobs        map[string]any
	CompileSummary      string
	ImageRetention      string
	Observer            modeladapter.LLMArtifactObserver
	ArtifactPaths       *modeladapter.LLMArtifactPaths
	RequestBodyOverride map[string]any
	StreamDiagnostics   *modeladapter.StreamDiagnostics
}
```

forwarder 构造 `ProviderRequest` 时同样没有写入渠道字段：

```2621:2639:internal/backend/forwarder/service.go
providerRequest := ProviderRequest{
	RequestID:          requestID,
	ConversationID:     conversationID,
	RunID:              requestID,
	ModelCallID:        modelCallID,
	ModelID:            modelID,
	Mode:               compiled.Mode,
	ThinkingEffort:     compiled.Mode.String(),
	Messages:           compiled.Messages,
	StableMessageCount: compiled.StableMessageCount,
	Tools:              compiled.Tools,
	MaxTokens:          maxTokens,
	RequestKnobs:       requestKnobs,
	CompileSummary:     compiled.CompileSummary,
	ImageRetention:     imageRetention,
	Observer:           service.recorder,
	ArtifactPaths:      &modeladapter.LLMArtifactPaths{},
	StreamDiagnostics:  diagnostics,
}
```

模型层确实会在单次 provider 调用中把 `ResolvedChannelID` 和 `ResolvedChannelName` 写入请求副本，但这些字段没有回写到 `ActiveStream`、`ProviderStreamStats` 或终态诊断。因此：

- 单次请求可能实际使用了 fallback 渠道；
- `provider_stream_finished` 和 `model_call_final` 仍无法说明最终使用的渠道；
- 同一个请求在多渠道 fallback 后无法判断到底哪个渠道成功；
- 导入诊断中的 `channel_id` 只是重新调用 `SelectChannelForModel` 得到的渠道，不一定是实际 provider pass 使用的渠道。

导入诊断当前的解析方式如下：

```209:219:internal/backend/forwarder/import_diagnostics.go
// withChannel 仅在诊断捕获开启且确实需要发事件时解析渠道 ID。
// 绝不用模型 ID、Base URL 或密钥冒充 channel_id；解析失败就省略该字段。
func (service *Service) withImportChannel(diag importDiagContext, intent InboundIntent) importDiagContext {
	if service == nil || service.stageCapture() == nil || service.resolver == nil || diag.ChannelID != "" {
		return diag
	}
	channel, err := service.resolver.SelectChannelForModel(context.Background(), strings.TrimSpace(intent.ModelID))
	if err == nil && channel != nil {
		diag.ChannelID = strings.TrimSpace(channel.ID)
	}
	return diag
}
```

这对单渠道场景基本可用，但对 fallback 或切换渠道场景不准确。建议将“实际 resolved channel”作为一次 provider pass 的事实字段，从 router 传回 forwarder，并在以下位置统一记录：

- `ActiveStream`
- `ProviderStreamStats`
- provider request prepared 事件
- `provider_stream_finished`
- `model_call_final`
- import/cancel/terminal 诊断事件

## P1：取消来源仍无法稳定区分

当前代码把所有 `context.Canceled` 终态归为客户端取消：

```1122:1131:internal/backend/forwarder/actor.go
func providerTerminalAttribution(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), modeladapter.ClassifyProviderError(err) == modeladapter.ProviderErrorStreamIdleTimeout:
		return "deadline"
	case errors.Is(err, context.Canceled):
		return "client"
	default:
		return "provider"
	}
}
```

这会把以下来源混淆：

- 用户主动停止；
- 同一会话的新请求导致旧请求换代；
- 通道切换触发的旧 provider 取消；
- 客户端断连；
- 内部 provider context 被取消；
- 其他内部清理动作。

代码中虽然定义了 `channel_switch` 和 `context_canceled`，但它们目前只是预留值：

```25:38:internal/backend/forwarder/import_diagnostics.go
// 取消来源枚举。无法判断时必须是 unknown_cancel，而不是默认归因给用户。
const (
	cancelSourceUser       = "user_cancel"
	cancelSourceSuperseded = "request_superseded"
	cancelSourceDisconnect = "client_disconnect"
	cancelSourceUnknown    = "unknown_cancel"
	// cancelSourceChannelSwitch 为预留值：后端目前没有明确的“换通道”信号，
	// 换通道只表现为同会话新 run 的 request_superseded，因此不会主动产生该值。
	cancelSourceChannelSwitch = "channel_switch"
	// cancelSourceContext 为预留值：context.Canceled 目前不经取消 intent 传播。
	cancelSourceContext = "context_canceled"
	cancelSourceNotApplicable = "not_applicable"
)
```

因此当前实现可以正确记录显式用户取消、客户端断连、请求被新请求取代和导入失败，但还不能满足“所有取消来源稳定区分”的目标。尤其是 provider timeout、内部 context 取消和真实通道切换，仍可能落入错误的 `client` 或 `provider` 归因。

建议：

1. 取消 provider context 时携带结构化取消原因，而不是只依赖 `context.Canceled`。
2. provider 终态收口使用保存的取消来源。
3. 对 `channel_switch`、`provider_timeout`、`context_canceled` 分别增加终态测试。
4. 保留 `unknown_cancel`，不要根据任意错误文案默认推断为用户取消。

## P1：8.3 测试名义上覆盖通道切换，实际只覆盖同一请求的换代

测试 helper 只是向同一个 `request_id` 发送不同首包：

```24:38:internal/backend/forwarder/channel_switch_concurrency_test.go
// channelSwitchStartTurn 以真实 BidiAppend 投递“同 request_id、不同首包”的第 n 轮。
func channelSwitchStartTurn(t *testing.T, harness *r17Harness, requestID string, conversationID string, turn int) <-chan error {
	t.Helper()
	payload := runPayload(t, conversationID,
		fmt.Sprintf("run-%s-%d", requestID, turn),
		fmt.Sprintf("msg-%s-%d", requestID, turn),
		fmt.Sprintf("question %d", turn))
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
		done <- err
	}()
	return done
}
```

这些测试没有：

- 修改模型或渠道配置；
- 构造真实 `ChannelPlan`；
- 触发 fallback；
- 验证实际渠道发生变化；
- 验证旧渠道取消来源是否为 `channel_switch`。

所以它们有效覆盖了**同一个 `request_id` 的 generation 隔离和迟到事件保护**，但不能证明“跨渠道切换”已经完成。

另外，文档 8.3 明确要求“导入过程中取消”，当前没有对应测试。现有测试覆盖的是“导入失败后收到迟到取消”，两者不是同一场景。

## P2：附件逐条诊断事件存在截断行为

当前实现最多发送 32 个 `conversation_import_blob_resolved` 事件：

```246:274:internal/backend/forwarder/import_diagnostics.go
// maxImportedBlobResolvedEvents 限制单次导入逐条 blob 事件数量，防止带大量图片的长历史刷屏；
// 超出部分仍计入完成事件的汇总计数。
const maxImportedBlobResolvedEvents = 32

// recordImportedAttachments 发出去重后的 conversation_import_blob_resolved 事件，并返回
// 要合并进 conversation_import_completed 的汇总计数。
func (service *Service) recordImportedAttachments(intent InboundIntent, diag importDiagContext, report *importedAttachmentReport) map[string]any {
	// ...
	for _, record := range unique {
		// ...
		if emitted >= maxImportedBlobResolvedEvents {
			break
		}
		emitted++
		// ...
	}
	return summary
}
```

此外，inline 附件只进入汇总计数，不会产生逐条 resolved 事件。

如果协议要求“每个附件逐个发出诊断事件”，这与要求不一致。若确实需要限制事件数量，至少应：

- 在完成事件中明确记录 `resolved_event_truncated`；
- 记录被截断的数量；
- 在测试中明确约定“逐条事件只保证前 32 个”；
- 或改成分批事件，而不是静默截断。

## 已通过的主要场景

本轮筛选测试通过，确认以下行为已经具备较好的回归保护：

- `blob_id`、`blob_id_with_data`、inline data 的附件解析和完整性校验；
- prefetched blob 与本地 blob 的恢复；
- 图片内容进入 provider 请求；
- 历史顺序、重复引用和工具调用/结果配对；
- 历史导入失败后不写入半份会话历史；
- 导入失败终态不会被迟到取消覆盖；
- 导入失败后新 generation 可以继续工作；
- 用户取消后 provider 迟到完成不会覆盖取消终态；
- provider 完成与取消竞争时只记录一组终态；
- 同一 `request_id` 的旧 generation 事件不能污染新 generation；
- 旧取消消息不能取消新 generation；
- 终态后的重复取消不会重新写入终态；
- 诊断字段有白名单，未发现将附件内容、凭据或完整原始错误写入结构化事件的路径；
- 未修改原生 root 图片 payload 的严格解析逻辑。

本轮实际筛选命令最终通过：

```bash
go test ./internal/backend/forwarder -count=1 -run 'TestImportedAttachments|TestImportFailureTerminal|TestLateCancelAfterImportFailure|TestChannelSwitch|TestCancel|Test.*Generation|TestConversationImportDiagnostics|TestImportBlobResolved|TestImportFailureEvent|TestImportedBlobSourcesReport' -v
```

结果为：

```text
ok cursor/internal/backend/forwarder 4.746s
```

## Partial / unverified 场景

以下场景目前不能视为完成：

- 真实 fallback 渠道之间的切换；
- provider pass 终态事件中的最终 `channel_id`；
- import 诊断中的 `channel_id` 与实际 provider 渠道一致性；
- channel switch 的专用取消来源；
- provider 连接超时、首事件超时、整段调用超时的来源区分；
- 内部 `context.Canceled` 与用户取消的区分；
- 导入执行中途收到取消；
- 超过 32 个附件时每个附件是否都有诊断事件；
- 完整 `internal/backend/forwarder` 和 `internal/backend/...` 测试全绿。

## 工作区与差异检查

当前工作区的 `git status --short` 和 `git diff --check` 已通过检查：

- 没有 whitespace 错误；
- 修改涉及附件导入、诊断、代次并发、存储测试注入、token usage、测试脚本和文档；
- 发现未跟踪路径：
  - `docs/features/通道切顺/`
  - `internal/backend/forwarder/channel_switch_concurrency_test.go`
  - `internal/backend/forwarder/import_diagnostics.go`
  - `internal/backend/forwarder/import_diagnostics_test.go`
  - `internal/backend/forwarder/imported_attachments_test.go`
  - `scripts/test-scenarios.test.mjs`

这些未跟踪文件看起来是本次开发新增内容，但提交前仍应确认它们均为有意纳入的文件。

## 最终建议

**当前不建议合并。**

合并前至少需要完成：

1. 先解释或修复两个 `request_index` 测试失败，并再次跑完整 `forwarder` 测试。
2. 确认并处理 backend 临时目录清理失败。
3. 将实际 resolved channel 贯穿 provider pass、stream 状态和终态事件。
4. 为 channel switch、provider timeout、内部 context cancellation 建立结构化取消来源。
5. 增加真实 fallback/通道切换测试。
6. 增加“导入过程中取消”测试。
7. 明确或修正逐附件诊断事件的 32 条上限。



# 二次确认：
已确认 `docs/features/通道切顺/切换通道方案改进2review.md`，整体结论仍然成立：**当前不建议合并**。

### 已确认的结论

1. **附件导入主链路基本完成**
   - `blob_id`、`blob_id_with_data`、inline data 的校验和恢复路径已覆盖。
   - 历史顺序、重复引用、图片内容、工具调用配对和导入失败终态已有回归测试。
   - 没有发现放宽原生 root 图片 payload 严格解析的改动。

2. **代次和终态保护已经有效**
   - 当前核心筛选测试重新通过：
     ```text
     ok cursor/internal/backend/forwarder 4.692s
     ```
   - 已确认旧 generation 的 provider、取消和工具事件不会污染新 generation。
   - 导入失败不会被迟到取消覆盖。
   - 取消与 provider 完成竞争时只保留一个有效终态。

3. **通道贯穿问题仍存在**
   当前 `ProviderRequest` 和 forwarder 构造请求仍没有保存实际解析出的 `ResolvedChannelID`/`ResolvedChannelName`。模型层只在单次请求副本中填充渠道信息，forwarder 的 `ActiveStream`、`ProviderStreamStats`、provider 终态事件仍无法可靠表达最终实际渠道。

   当前代码中仍然只有模型层出现这些字段：

   ```156:159:internal/backend/agent/model/types.go
   // ResolvedChannelID 表示本次请求实际命中的 adapter 渠道 ID。
   ResolvedChannelID string
   // ResolvedChannelName 表示本次请求实际命中的 adapter 展示名。
   ResolvedChannelName string
   ```

   而 forwarder 的 `ProviderRequest` 仍没有对应字段：

   ```498:520:internal/backend/forwarder/types.go
   type ProviderRequest struct {
   	RequestID      string
   	ConversationID string
   	RunID          string
   	ModelCallID    string
   	ModelID        string
   	// ...
   	StreamDiagnostics   *modeladapter.StreamDiagnostics
   }
   ```

   因此 review 文档中关于 fallback 实际渠道无法贯穿到终态诊断的判断仍然准确。

4. **取消来源建模仍不完整**
   `channel_switch` 和 `context_canceled` 仍只是预留枚举，没有形成完整生产链路。`context.Canceled` 仍会被统一归为 `client`：

   ```1122:1131:internal/backend/forwarder/actor.go
   func providerTerminalAttribution(err error) string {
   	switch {
   	case errors.Is(err, context.DeadlineExceeded), modeladapter.ClassifyProviderError(err) == modeladapter.ProviderErrorStreamIdleTimeout:
   		return "deadline"
   	case errors.Is(err, context.Canceled):
   		return "client"
   	default:
   		return "provider"
   	}
   }
   ```

   因此用户取消、请求换代、通道切换、内部 context 取消之间仍可能发生错误归因。review 文档的 P1 判断需要保留。

5. **8.3 测试仍主要验证 generation 切换，不是真实渠道切换**
   `channelSwitchStartTurn` 仍只是使用同一个 `request_id` 发送不同首包：

   ```24:38:internal/backend/forwarder/channel_switch_concurrency_test.go
   func channelSwitchStartTurn(t *testing.T, harness *r17Harness, requestID string, conversationID string, turn int) <-chan error {
   	t.Helper()
   	payload := runPayload(t, conversationID,
   		fmt.Sprintf("run-%s-%d", requestID, turn),
   		fmt.Sprintf("msg-%s-%d", requestID, turn),
   		fmt.Sprintf("question %d", turn))
   	// ...
   	_, err := harness.service.BidiAppend(ctx, appendRequestFor(requestID, 1, payload))
   }
   ```

   这可以证明同一请求的 generation 隔离，但不能证明真实 `ChannelPlan`、fallback 或跨渠道切换行为。文档中指出的“缺少导入过程中取消测试”也仍然成立。

6. **附件诊断事件的 32 条上限确实存在**
   当前实现仍保留：

   ```246:248:internal/backend/forwarder/import_diagnostics.go
   // maxImportedBlobResolvedEvents 限制单次导入逐条 blob 事件数量，防止带大量图片的长历史刷屏；
   // 超出部分仍计入完成事件的汇总计数。
   const maxImportedBlobResolvedEvents = 32
   ```

   并且现有测试明确断言事件数等于该上限。因此这不是未验证行为，而是已实现的截断策略。它是否构成缺陷取决于产品协议是否要求每个附件必须有独立事件；如果要求逐附件事件，则 review 中的 P2 仍应保留。如果 32 条是有意的诊断限流策略，则至少需要记录截断标志和截断数量，避免诊断结果看起来像完整结果。

### 关于完整测试

工作区当前仍有以下状态：

- `git diff --check` 通过；
- 核心附件、取消、终态和 generation 筛选测试通过；
- 工作区仍有未提交修改和新增文件；
- 之前记录的完整测试结果仍包含：
  - `TestRecordTurnUsageSnapshotWritesRequestIndexRow` 失败；
  - `TestRecordTurnUsageSnapshotRecordsProviderErrorStatus` 失败；
  - `TestHostGetManagedSkillsUnsignedFallbackEmptySkills` 临时目录清理失败。

需要特别说明：本轮没有重新执行完整 `go test ./internal/backend/forwarder -count=1` 和 `go test ./internal/backend/... -count=1`，因此不能把完整测试结果表述为“本轮已再次确认失败”；准确表述应是：**已有完整测试失败证据尚未被新的完整测试通过结果推翻**。`request_index.go` 本身没有出现在当前差异中，且 `token_usage.go` 的差异只涉及附件导入报告接线，暂未发现这两个 request index 失败由本次改动直接引起的证据。

### 最终确认

该 review 文档目前可以作为有效 review 结论保留，建议维持：

> **附件导入主链路基本完成，但当前不建议合并。**

合并前仍需完成：

1. 重新执行并解释完整 forwarder/backend 测试失败；
2. 将实际 resolved channel 贯穿 provider pass、stream 状态和终态事件；
3. 建立 `channel_switch`、`provider_timeout`、`context_canceled` 的结构化来源；
4. 增加真实 fallback/跨渠道切换测试；
5. 增加导入执行期间取消测试；
6. 明确 32 条诊断事件上限，或改为不丢失逐附件诊断。