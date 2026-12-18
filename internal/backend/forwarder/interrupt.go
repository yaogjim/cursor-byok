package forwarder

import (
	"context"
	"errors"
	"strings"
)

var errProviderLoopInterrupted = errors.New("provider loop interrupted")

func isTerminalStreamStatus(status StreamStatus) bool {
	switch status {
	case StreamStatusCanceled, StreamStatusCompleted, StreamStatusFailed:
		return true
	default:
		return false
	}
}

func providerLoopInterruptErr(ctx context.Context, stream *ActiveStream, modelCallID string) error {
	return providerLoopInterruptErrAtSource(ctx, stream, modelCallID, streamSource{})
}

// providerLoopInterruptErrAtSource 在原有取消/终态/调用标识检查之外复核显式捕获的来源代次，
// 供压缩摘要等异步任务使用，避免换代后仍继续驱动旧 provider 循环。
func providerLoopInterruptErrAtSource(ctx context.Context, stream *ActiveStream, modelCallID string, source streamSource) error {
	if ctx != nil && ctx.Err() != nil {
		return errProviderLoopInterrupted
	}
	if stream == nil {
		return nil
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if sourceRejectsLocked(stream, source) {
		return errProviderLoopInterrupted
	}
	if isTerminalStreamStatus(stream.Status) {
		return errProviderLoopInterrupted
	}
	switch stream.Phase {
	case TurnPhaseCanceled, TurnPhaseCompleted, TurnPhaseFailed:
		return errProviderLoopInterrupted
	}
	expectedModelCallID := strings.TrimSpace(modelCallID)
	currentModelCallID := strings.TrimSpace(stream.CurrentModelCallID)
	if expectedModelCallID != "" && currentModelCallID != "" && currentModelCallID != expectedModelCallID {
		return errProviderLoopInterrupted
	}
	return nil
}
