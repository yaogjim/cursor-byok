package forwarder

import (
	"errors"
	"fmt"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
)

type recoverableToolInvocationError struct {
	cause error
}

func (err recoverableToolInvocationError) Error() string {
	if err.cause == nil {
		return "recoverable tool invocation error"
	}
	return err.cause.Error()
}

func (err recoverableToolInvocationError) Unwrap() error {
	return err.cause
}

func newRecoverableToolInvocationError(cause error) error {
	if cause == nil {
		return nil
	}
	return recoverableToolInvocationError{cause: cause}
}

func recoverableToolInvocationCause(err error) (error, bool) {
	if err == nil {
		return nil, false
	}
	var recoverable recoverableToolInvocationError
	if !errors.As(err, &recoverable) {
		return nil, false
	}
	if recoverable.cause == nil {
		return err, true
	}
	return recoverable.cause, true
}

// completePreDispatchToolError 保留给旧测试的兼容包装器。
func (service *Service) completePreDispatchToolError(
	stream *ActiveStream,
	invocation runtimecore.ToolInvocation,
	startedToolCall *agentv1.ToolCall,
	startedHistoryAppended bool,
	startedEmitted bool,
	cause error,
) error {
	return service.completePreDispatchToolErrorAtSource(stream, handlerSourceForStream(stream), invocation, startedToolCall, startedHistoryAppended, startedEmitted, cause)
}

func (service *Service) completePreDispatchToolErrorAtSource(
	stream *ActiveStream,
	source streamSource,
	invocation runtimecore.ToolInvocation,
	startedToolCall *agentv1.ToolCall,
	startedHistoryAppended bool,
	startedEmitted bool,
	cause error,
) error {
	if stream == nil || cause == nil {
		return cause
	}
	if !source.bound {
		return errStreamSourceSuperseded
	}
	if strings.TrimSpace(invocation.CallID) == "" {
		return cause
	}
	requestID, conversationID, turnSeq, _, ok := sourceIdentitySnapshot(stream, source)
	if !ok {
		return errStreamSourceSuperseded
	}
	if startedToolCall == nil {
		startedToolCall = buildStartedToolCall(invocation)
	}
	if !startedHistoryAppended && startedToolCall != nil {
		toolCallPayload, err := protojson.Marshal(startedToolCall)
		if err != nil {
			return err
		}
		if _, err := service.appendConversationEntriesAtSource(stream, source, conversationID, []HistoryEntry{
			overlayHistoryReasoningOrigin(withHistoryModelCallID(newToolCallEntryWithProviderMetadata(turnSeq, requestID, invocation.CallID, invocation.ToolName, invocation.ReasoningContent, invocation.ReasoningSignature, invocation.ReasoningSignatureSource, invocation.ReasoningProviderItemID, invocation.ReasoningProviderStatus, invocation.ReasoningProviderSummary, invocation.ProviderItemID, invocation.ProviderCallID, invocation.ProviderStatus, toolCallPayload), invocation.ModelCallID), activeStreamReasoningOrigin(stream)),
		}); err != nil {
			return err
		}
	}
	if !startedEmitted {
		if err := service.broker.publishAtSource(stream, source, StreamEvent{
			Message: buildToolCallStartedMessage(invocation.CallID, invocation.ModelCallID, startedToolCall),
		}); err != nil {
			return err
		}
	}
	resultText := formatPreDispatchToolError(invocation, cause)
	if err := service.appendToolResultWithEvidenceAtSource(stream, source, invocation.CallID, strings.TrimSpace(invocation.ToolName), invocation.ArgsJSON, resultText, invocation.ReasoningContent, nil, invocation.ModelCallID, executionEvidenceHintFailed, ""); err != nil {
		return err
	}
	if err := service.publishToolCallCompletedAtSource(stream, source, invocation.CallID, invocation.ModelCallID, nil); err != nil {
		return err
	}
	if err := service.syncSummaryCarryForwardAtSource(stream, source, requestID, invocation.ModelCallID); err != nil {
		return err
	}
	if err := service.publishCheckpointAtSource(stream, source, conversationID); err != nil {
		return err
	}
	return service.reconcileStreamAtSource(stream, source)
}

func formatPreDispatchToolError(invocation runtimecore.ToolInvocation, cause error) string {
	toolName := strings.TrimSpace(invocation.ToolName)
	if toolName == "" {
		toolName = "Tool"
	}
	message := "unknown error"
	if cause != nil && strings.TrimSpace(cause.Error()) != "" {
		message = strings.TrimSpace(cause.Error())
	}
	return fmt.Sprintf("%s error: %s", toolName, message)
}
