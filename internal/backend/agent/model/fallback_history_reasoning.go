package modeladapter

import "strings"

// fallbackHistoryReasoningStats 是请求历史中明文 reasoning 的安全长度摘要。
// 只保留计数与字节长度，不保留任何正文内容。
type fallbackHistoryReasoningStats struct {
	Messages               int
	AssistantMessages      int
	PlainReasoningMessages int
	PlainReasoningBytes    int
	PlainReasoningMaxBytes int
}

// analyzeFallbackHistoryReasoning 统计请求历史中可回放的明文 reasoning。
// 判定与 Responses 明文回放一致：assistant 消息的 ReasoningContent
// 经 TrimSpace 后非空才计入；长度按原始字节计算。
func analyzeFallbackHistoryReasoning(messages []Message) fallbackHistoryReasoningStats {
	stats := fallbackHistoryReasoningStats{Messages: len(messages)}
	for _, message := range messages {
		if strings.TrimSpace(message.Role) == "assistant" {
			stats.AssistantMessages++
		}
		content := message.ReasoningContent
		if strings.TrimSpace(content) == "" {
			continue
		}
		stats.PlainReasoningMessages++
		size := len(content)
		stats.PlainReasoningBytes += size
		if size > stats.PlainReasoningMaxBytes {
			stats.PlainReasoningMaxBytes = size
		}
	}
	return stats
}
