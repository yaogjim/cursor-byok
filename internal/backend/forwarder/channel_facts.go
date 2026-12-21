package forwarder

import (
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
)

// recordResolvedChannel 把 provider 层上报的“实际渠道”写入当前 provider pass 的统计。
//
// 回调运行在 provider goroutine 内，因此写入前必须在 stream.mu 内同时校验：
//   - 流未退役（Detached）；
//   - 流尚未进入终态（终态一旦提交，实际渠道事实不可再改）；
//   - 来源代次仍是当前代次；
//   - provider token 仍是当前 pass 的 token；
//   - 当前代次尚未提交取消来源。取消一旦在入队时提交，provider 终态、请求终态与
//     model_call 终态必须共享同一份渠道快照；否则 providerTerminal 先采字段、随后
//     broker.cancelAtSource 才置终态之间的迟到 fallback 回调会让三个终态事件渠道不一致。
//
// 任一不满足说明这是终态后/取消已提交后/旧代/旧 pass 的迟到回调，直接丢弃，不得改已提交终态或污染新一代/新 pass 的渠道事实。
// fallback 时本函数会被调用多次，后一次覆盖前一次；失败终态因此保留“最后一次实际尝试”的渠道。
func (service *Service) recordResolvedChannel(stream *ActiveStream, source streamSource, token uint64, resolution modeladapter.ChannelResolution) bool {
	if service == nil || stream == nil || token == 0 {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.Detached || isTerminalStreamStatus(stream.Status) || stream.CurrentProviderToken != token {
		return false
	}
	if source.bound && stream.Generation != source.generation {
		return false
	}
	if currentCancellationLocked(stream) != nil {
		return false
	}
	stats := &stream.ProviderStreamStats
	stats.ResolvedChannelID = strings.TrimSpace(resolution.ID)
	stats.ResolvedChannelName = strings.TrimSpace(resolution.Name)
	stats.ResolvedProvider = strings.TrimSpace(resolution.Provider)
	stats.ResolvedProviderModel = strings.TrimSpace(resolution.ProviderModel)
	stats.ChannelAttemptIndex = resolution.AttemptIndex
	stats.FallbackUsed = resolution.IsFallback
	stats.FallbackFromChannelID = strings.TrimSpace(resolution.FallbackFromID)
	return true
}

// providerChannelFields 返回终态事件里的“实际渠道”字段。
// 字段名带 actual_ 前缀，与导入诊断里的 planned_channel_id（计划渠道）严格区分。
// 尚未上报（例如请求在选渠道/取凭据阶段就失败）时输出 not_recorded，而不是回落到计划渠道。
func providerChannelFields(stats ProviderStreamStats) map[string]any {
	fields := map[string]any{
		"actual_channel_id":     firstNonEmpty(stats.ResolvedChannelID, "not_recorded"),
		"actual_channel_name":   firstNonEmpty(stats.ResolvedChannelName, "not_recorded"),
		"actual_provider":       firstNonEmpty(stats.ResolvedProvider, "not_recorded"),
		"actual_provider_model": firstNonEmpty(stats.ResolvedProviderModel, "not_recorded"),
		"channel_attempt_index": stats.ChannelAttemptIndex,
		"fallback_used":         stats.FallbackUsed,
	}
	if from := strings.TrimSpace(stats.FallbackFromChannelID); from != "" {
		fields["fallback_from_channel_id"] = from
	}
	return fields
}
