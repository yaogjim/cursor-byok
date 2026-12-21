package modeladapter

import "strings"

// ChannelResolution 描述一次“真正发起上游调用前”确定下来的实际渠道事实。
// 它只含渠道身份与尝试序号，禁止携带 API Key、BaseURL、自定义 header、凭据 ID 或原始错误，
// 因而可以安全地进入诊断事件。
type ChannelResolution struct {
	// ID/Name 是命中的 adapter 渠道 ID 与展示名。
	ID   string
	Name string
	// Provider 是 provider 类型（openai/anthropic）。
	Provider string
	// ProviderModel 是 provider 侧真实模型标识。
	ProviderModel string
	// AttemptIndex 是该渠道在渠道链中的位置（从 1 开始）；单渠道路径恒为 1。
	// 它与 fallback 日志中的 channel_attempt 同口径：被兼容性检查跳过的候选也占位。
	AttemptIndex int
	// IsFallback 表示本次尝试是由前一个渠道失败后切换而来。
	IsFallback bool
	// FallbackFromID 是切换前最后一个实际尝试的渠道 ID；非 fallback 时为空。
	FallbackFromID string
}

// channelResolutionFromRequest 从已完成渠道与凭据解析的请求构造渠道事实。
func channelResolutionFromRequest(req StreamRequest) ChannelResolution {
	attempt := req.ChannelAttemptIndex
	if attempt < 1 {
		attempt = 1
	}
	from := strings.TrimSpace(req.FallbackFromChannelID)
	return ChannelResolution{
		ID:             strings.TrimSpace(req.ResolvedChannelID),
		Name:           strings.TrimSpace(req.ResolvedChannelName),
		Provider:       strings.TrimSpace(req.Provider),
		ProviderModel:  strings.TrimSpace(req.ProviderModelID),
		AttemptIndex:   attempt,
		IsFallback:     from != "",
		FallbackFromID: from,
	}
}

// notifyChannelResolved 在真正派发上游调用前同步上报实际渠道。
// 回调是纯观测：panic 被吞掉，绝不能影响请求本身。
func notifyChannelResolved(req StreamRequest) {
	callback := req.OnChannelResolved
	if callback == nil {
		return
	}
	defer func() { _ = recover() }()
	callback(channelResolutionFromRequest(req))
}
