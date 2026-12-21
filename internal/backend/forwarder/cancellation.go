package forwarder

import (
	"context"
	"errors"
	"strings"
	"time"

	modeladapter "cursor/internal/backend/agent/model"
)

// CancellationState 是某一个 stream generation 内“已提交的取消来源”。
//
// 终态收口只读取这里已经提交的事实，而不是从 context.Canceled 反推取消原因。
//   - 在取消命令入队时（而不是 actor 出队时）同步写入，所以 actor 正忙于历史导入等
//     长耗时命令时，导入检查点也能看到取消请求；
//   - 先到先得：一旦提交，后到的取消请求不改写来源；
//   - 严格按 Generation 隔离：换代时被清空，读取方还要再校验代次，旧代取消不会污染新代。
//
// ReasonCode 是固定枚举，不存放客户端传来的任何文本。
type CancellationState struct {
	Source      string
	ReasonCode  string
	RequestedAt time.Time
	Generation  uint64
	// Terminalized 表示该取消已经被提交为请求终态（或被导入检查点消费为终态）。
	Terminalized bool
}

// 取消原因码（固定枚举）。
const (
	cancelReasonUserRequested     = "user_requested"
	cancelReasonNewRequest        = "new_request_supersedes"
	cancelReasonChannelChanged    = "channel_changed"
	cancelReasonClientDisconnect  = "client_disconnected"
	cancelReasonProviderTimeout   = "provider_timeout"
	cancelReasonContextCanceled   = "context_canceled"
	cancelReasonUnspecifiedSource = "unspecified"
)

// cancelReasonCodeForSource 把取消来源映射为固定的原因码。
func cancelReasonCodeForSource(source string) string {
	switch source {
	case cancelSourceUser:
		return cancelReasonUserRequested
	case cancelSourceSuperseded:
		return cancelReasonNewRequest
	case cancelSourceChannelSwitch:
		return cancelReasonChannelChanged
	case cancelSourceDisconnect:
		return cancelReasonClientDisconnect
	case cancelSourceProviderTimeout:
		return cancelReasonProviderTimeout
	case cancelSourceContext:
		return cancelReasonContextCanceled
	default:
		return cancelReasonUnspecifiedSource
	}
}

// currentCancellationLocked 返回当前代次已提交的取消状态；旧代残留一律视为不存在。
// 调用方必须持有 stream.mu。
func currentCancellationLocked(stream *ActiveStream) *CancellationState {
	if stream == nil || stream.Cancellation == nil || stream.Cancellation.Generation != stream.Generation {
		return nil
	}
	return stream.Cancellation
}

// commitCancellationLocked 在 generation 仍是当前代次且流未退役/未终态时提交取消来源。
// 已存在同代状态时保持先到先得，返回已提交的状态与“本次是否为首次提交”。
// 调用方必须持有 stream.mu。
func commitCancellationLocked(stream *ActiveStream, generation uint64, source string, now time.Time) (*CancellationState, bool) {
	if stream == nil || stream.Detached || stream.Generation != generation || isTerminalStreamStatus(stream.Status) {
		return nil, false
	}
	if existing := currentCancellationLocked(stream); existing != nil {
		return existing, false
	}
	source = normalizeCancelSource(source)
	stream.Cancellation = &CancellationState{
		Source:      source,
		ReasonCode:  cancelReasonCodeForSource(source),
		RequestedAt: now.UTC(),
		Generation:  generation,
	}
	return stream.Cancellation, true
}

// cancelTargetConversationMatchesLocked 与 handleCancelIntent 的会话校验保持一致：
// 取消会被 handler 忽略的目标不得提前提交取消来源。
func cancelTargetConversationMatchesLocked(stream *ActiveStream, intent InboundIntent) bool {
	target := strings.TrimSpace(intent.ConversationID)
	return target == "" || strings.TrimSpace(stream.ConversationID) == target
}

// commitCancellationAtEnqueue 在取消命令入队时同步提交取消来源。
// 仅当该取消在 handleCancelIntent 中也会被接受（同代、同会话、未终态）时才提交，
// 因此提交的状态不会来自会被忽略的迟到取消。
func (service *Service) commitCancellationAtEnqueue(stream *ActiveStream, source streamSource, intent InboundIntent, cancelSource string) bool {
	if service == nil || stream == nil || !source.bound {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if !cancelTargetConversationMatchesLocked(stream, intent) {
		return false
	}
	_, committed := commitCancellationLocked(stream, source.generation, cancelSource, time.Now())
	return committed
}

// markCancellationTerminalizedLocked 标记该代取消已被提交为终态。调用方必须持有 stream.mu。
func markCancellationTerminalizedLocked(stream *ActiveStream, generation uint64) {
	if state := currentCancellationLocked(stream); state != nil && state.Generation == generation {
		state.Terminalized = true
	}
}

// providerTerminalCancelSource 给出 provider 终态路径上的取消来源，只用于诊断。
//
// 判定顺序：
//  1. 已提交的显式取消来源——仅当 provider 错误本身表现为取消（context.Canceled）时才采用，
//     避免把 provider 自身先行失败（如 503）误记成后到的取消；
//  2. typed 超时（建连/首事件/整呼/流空闲）→ provider_timeout；
//  3. context.DeadlineExceeded → provider_timeout；
//  4. 其他 provider 错误或成功：不是取消，返回 not_applicable；
//  5. 无已提交来源的 context.Canceled → context_canceled，不再当作用户取消。
func providerTerminalCancelSource(committed *CancellationState, err error) string {
	if err == nil {
		return cancelSourceNotApplicable
	}
	if isProviderTimeoutError(err) {
		return cancelSourceProviderTimeout
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return cancelSourceProviderTimeout
	}
	if errors.Is(err, context.Canceled) {
		if committed != nil && strings.TrimSpace(committed.Source) != "" {
			return normalizeCancelSource(committed.Source)
		}
		return cancelSourceContext
	}
	return cancelSourceNotApplicable
}

// isProviderTimeoutError 用 errors.As 识别网关生成的 typed 超时，不依赖错误文案。
func isProviderTimeoutError(err error) bool {
	var liveness *modeladapter.LivenessTimeoutError
	if errors.As(err, &liveness) {
		return true
	}
	var idle *modeladapter.StreamIdleTimeoutError
	return errors.As(err, &idle)
}

// plannedChannelIDForModel 返回模型当前计划选中的渠道 ID；无法解析时为空。
func (service *Service) plannedChannelIDForModel(modelID string) string {
	if service == nil || service.resolver == nil || strings.TrimSpace(modelID) == "" {
		return ""
	}
	channel, err := service.resolver.SelectChannelForModel(context.Background(), strings.TrimSpace(modelID))
	if err != nil || channel == nil {
		return ""
	}
	return strings.TrimSpace(channel.ID)
}

// supersedeCancelSource 判定同会话新 run 取消旧流时的来源。
// 只有“新模型的当前计划渠道”与“旧流本次已上报的实际渠道”都能确认且不同时才是 channel_switch；
// 旧侧绝不查询 resolver：resolver 可变，事后查询得到的是配置/计划而非旧请求实际走过的渠道，
// 未实测到旧流实际渠道时直接退回 request_superseded，绝不伪造 channel_switch。
// fallback 内部切换不是取消，不经过这里。
func (*Service) supersedeCancelSource(old *ActiveStream, newPlannedChannelID string) string {
	newPlannedChannelID = strings.TrimSpace(newPlannedChannelID)
	if old == nil || newPlannedChannelID == "" {
		return cancelSourceSuperseded
	}
	old.mu.Lock()
	oldChannelID := ""
	if old.ProviderActive {
		oldChannelID = strings.TrimSpace(old.ProviderStreamStats.ResolvedChannelID)
	}
	old.mu.Unlock()
	if oldChannelID != "" && oldChannelID != newPlannedChannelID {
		return cancelSourceChannelSwitch
	}
	return cancelSourceSuperseded
}
