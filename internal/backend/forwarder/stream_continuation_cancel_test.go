package forwarder

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
)

// 本文件覆盖 R14：续写子 pass 输出到达后被取消，落盘必须复用正常收尾的
// continuationFlushText 规则（去重父前缀/完全重合/尚未匹配/失配），并保留合法推理签名。
// 只用本地假 provider 与临时历史目录，不访问网络或真实会话。

const (
	r14ParentText      = "Parent settled text."
	r14ParentReasoning = "Parent settled reasoning."
	r14ChildSig        = "child-encrypted-signature"
)

type r14CancelCase struct {
	name            string
	childText       string
	childReasoning  string
	childSignature  string
	wantChildText   string
	wantChildReason string
	wantSignature   string
	wantChildEntry  bool
}

func r14TestEvents(text string, reasoning string, signature string) []modeladapter.ModelEvent {
	events := make([]modeladapter.ModelEvent, 0, 4)
	if reasoning != "" {
		events = append(events, modeladapter.ModelEvent{
			Kind:       modeladapter.ModelEventKindThinkingDelta,
			Text:       reasoning,
			OccurredAt: time.Now(),
		})
	}
	if signature != "" {
		events = append(events, modeladapter.ModelEvent{
			Kind:                    modeladapter.ModelEventKindThinkingCompleted,
			ThinkingSignature:       signature,
			ThinkingSignatureSource: modeladapter.ReasoningSignatureSourceOpenAIResponses,
			ProviderItemID:          "rsn_r14_child",
			ProviderStatus:          "completed",
			OccurredAt:              time.Now(),
		})
	}
	if text != "" {
		events = append(events, modeladapter.ModelEvent{
			Kind:       modeladapter.ModelEventKindTextDelta,
			Text:       text,
			OccurredAt: time.Now(),
		})
	}
	return events
}

func runR14CancelCase(t *testing.T, test r14CancelCase) (*Service, *ActiveStream, *ConversationFile, []modeladapter.Message) {
	t.Helper()
	service, stream, provider, _ := continuationFixture(t, true)
	service.compiler = realContinuationCompiler()

	outputArrived := make(chan struct{})
	providerDone := make(chan struct{})
	provider.handler = func(ctx context.Context, _ ProviderRequest, sink func(modeladapter.ModelEvent) error) error {
		defer close(providerDone)
		for _, event := range r14TestEvents(test.childText, test.childReasoning, test.childSignature) {
			if err := sink(event); err != nil {
				return err
			}
		}
		close(outputArrived)
		<-ctx.Done()
		return ctx.Err()
	}

	stream.mu.Lock()
	stream.CurrentProviderToken = 1
	stream.CurrentModelCallID = "model-call-parent"
	stream.ProviderPassCount = 1
	stream.ProviderActive = true
	stream.Status = StreamStatusStreaming
	stream.Phase = TurnPhaseProviderRunning
	stream.TurnProviderStartedAt = time.Now().UTC().Add(-time.Second)
	stream.ProviderStreamStats = ProviderStreamStats{
		Attempt:             1,
		ProtocolFinalStatus: "streaming",
		ToolDispatchState:   "not_dispatched",
		PotentialSideEffect: "none",
	}
	stream.mu.Unlock()
	if err := service.applyProviderModelEvent(stream, modeladapter.ModelEvent{
		Kind:       modeladapter.ModelEventKindThinkingDelta,
		Text:       r14ParentReasoning,
		OccurredAt: time.Now(),
	}); err != nil {
		t.Fatalf("apply parent reasoning: %v", err)
	}
	if err := service.applyProviderModelEvent(stream, modeladapter.ModelEvent{
		Kind:       modeladapter.ModelEventKindTextDelta,
		Text:       r14ParentText,
		OccurredAt: time.Now(),
	}); err != nil {
		t.Fatalf("apply parent text: %v", err)
	}
	if err := service.handleProviderDoneEvent(stream, &streamProviderEvent{Token: 1, Done: true}); err != nil {
		t.Fatalf("parent handleProviderDoneEvent() error = %v", err)
	}

	select {
	case <-outputArrived:
	case <-time.After(5 * time.Second):
		t.Fatal("child provider output was not applied before cancel")
	}
	if err := service.handleCancelIntent(InboundIntent{
		Kind:         "cancel",
		RequestID:    stream.RequestID,
		CancelReason: "[canceled] test cancel after child output",
	}); err != nil {
		t.Fatalf("handleCancelIntent() error = %v", err)
	}
	select {
	case <-providerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("child provider did not stop after cancel")
	}

	persisted, err := service.store.LoadConversation(stream.ConversationID)
	if err != nil {
		t.Fatalf("LoadConversation() error = %v", err)
	}
	// 实际下一轮编译：必须从重开后的历史投影出与持久化一致的结果。
	compiled, err := service.compiler.Compile(persisted, agentv1.AgentMode_AGENT_MODE_AGENT, "next question", "default")
	if err != nil {
		t.Fatalf("next Compile() error = %v", err)
	}
	return service, stream, persisted, compiled.Messages
}

func assistantTextEntries(t *testing.T, conversation *ConversationFile) []assistantTextPayload {
	t.Helper()
	payloads := make([]assistantTextPayload, 0, len(conversation.Entries))
	for _, entry := range conversation.Entries {
		if strings.TrimSpace(entry.Kind) != "assistant_text" {
			continue
		}
		var payload assistantTextPayload
		if err := json.Unmarshal(entry.Payload, &payload); err != nil {
			t.Fatalf("decode assistant_text entry: %v", err)
		}
		payloads = append(payloads, payload)
	}
	return payloads
}

func countSubstring(values []string, needle string) int {
	if needle == "" {
		return 0
	}
	total := 0
	for _, value := range values {
		total += strings.Count(value, needle)
	}
	return total
}

func compiledAssistantTexts(messages []modeladapter.Message) ([]string, []string) {
	texts := make([]string, 0, len(messages))
	reasonings := make([]string, 0, len(messages))
	for _, message := range messages {
		if message.Role != "assistant" {
			continue
		}
		texts = append(texts, message.Content)
		reasonings = append(reasonings, message.ReasoningContent)
	}
	return texts, reasonings
}

func TestStreamContinuationCancelReusesFlushRulesAndNextCompile(t *testing.T) {
	cases := []r14CancelCase{
		{
			name:            "partial overlap keeps remainder and signature",
			childText:       r14ParentText + " Child tail.",
			childReasoning:  r14ParentReasoning + " Child thought.",
			childSignature:  r14ChildSig,
			wantChildText:   " Child tail.",
			wantChildReason: " Child thought.",
			wantSignature:   r14ChildSig,
			wantChildEntry:  true,
		},
		{
			name:           "complete overlap persists no child output",
			childText:      r14ParentText,
			childReasoning: r14ParentReasoning,
			childSignature: r14ChildSig,
		},
		{
			name:           "not yet matched persists no child output",
			childText:      "Parent set",
			childReasoning: "Parent settled",
			childSignature: r14ChildSig,
		},
		{
			name:           "mismatch persists no child output",
			childText:      "Unrelated child output.",
			childReasoning: "Unrelated child reasoning.",
			childSignature: r14ChildSig,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, _, persisted, messages := runR14CancelCase(t, test)
			entries := assistantTextEntries(t, persisted)
			childEntries := make([]assistantTextPayload, 0, 1)
			for _, entry := range entries {
				if strings.Contains(entry.Text, "Child tail.") ||
					strings.Contains(entry.Text, "Unrelated child") ||
					entry.Text == test.childText && entry.Text != r14ParentText {
					childEntries = append(childEntries, entry)
				}
			}
			if test.wantChildEntry {
				if len(childEntries) != 1 {
					t.Fatalf("child assistant entries = %d, want 1: %#v", len(childEntries), entries)
				}
				child := childEntries[0]
				if child.Text != test.wantChildText {
					t.Fatalf("persisted child text = %q, want %q", child.Text, test.wantChildText)
				}
				if child.ReasoningContent != test.wantChildReason {
					t.Fatalf("persisted child reasoning = %q, want %q", child.ReasoningContent, test.wantChildReason)
				}
				if child.ReasoningSignature != test.wantSignature {
					t.Fatalf("persisted child reasoning signature = %q, want %q", child.ReasoningSignature, test.wantSignature)
				}
			} else {
				if len(childEntries) != 0 {
					t.Fatalf("suppressed child output was persisted: %#v", childEntries)
				}
				if len(entries) != 1 { // parent entry only; no child entry should be appended
					t.Fatalf("assistant entries = %d, want 1: %#v", len(entries), entries)
				}
			}

			texts, reasonings := compiledAssistantTexts(messages)
			if got := countSubstring(texts, r14ParentText); got != 1 {
				t.Fatalf("next compile parent text occurrences = %d, want 1; assistant texts=%#v", got, texts)
			}
			if got := countSubstring(reasonings, r14ParentReasoning); got != 1 {
				t.Fatalf("next compile parent reasoning occurrences = %d, want 1; reasonings=%#v", got, reasonings)
			}
			if test.wantChildEntry {
				if got := countSubstring(texts, strings.TrimSpace(test.wantChildText)); got != 1 {
					t.Fatalf("next compile child remainder occurrences = %d, want 1; texts=%#v", got, texts)
				}
				if got := countSubstring(reasonings, test.wantChildReason); got != 1 {
					t.Fatalf("next compile child reasoning occurrences = %d, want 1; reasonings=%#v", got, reasonings)
				}
				foundSignature := false
				for _, message := range messages {
					if message.Role == "assistant" && message.ReasoningSignature == test.wantSignature {
						foundSignature = true
					}
				}
				if !foundSignature {
					t.Fatalf("next compile dropped child reasoning signature %q: %#v", test.wantSignature, messages)
				}
			} else {
				for _, text := range texts {
					if strings.Contains(text, "Child tail.") || strings.Contains(text, "Unrelated child") {
						t.Fatalf("next compile leaked suppressed child text %q", text)
					}
				}
				for _, reasoning := range reasonings {
					if strings.Contains(reasoning, "Child thought.") || strings.Contains(reasoning, "Unrelated child") {
						t.Fatalf("next compile leaked suppressed child reasoning %q", reasoning)
					}
				}
				for _, message := range messages {
					if message.Role == "assistant" && message.ReasoningSignature == r14ChildSig {
						t.Fatalf("next compile leaked suppressed child reasoning signature: %#v", message)
					}
				}
			}
		})
	}
}

func TestCancelWithoutContinuationStillPersistsFullOutputAndSignature(t *testing.T) {
	service, stream, _ := testCheckpointBlobProjection(t)
	service.compiler = realContinuationCompiler()
	conversation, _, _, err := service.snapshotCheckpointConversation(stream)
	if err != nil {
		t.Fatalf("snapshotCheckpointConversation() error = %v", err)
	}
	if _, err := service.store.SaveConversationWithEntries(stream.ConversationID, conversation, conversation.Entries); err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	stream.mu.Lock()
	stream.CurrentModelCallID = "model-call-plain"
	stream.ProviderAccumulatedText = "plain cancelled answer"
	stream.ProviderAccumulatedReasoning = "plain cancelled reasoning"
	stream.ProviderAccumulatedReasoningSignature = "plain-signature"
	stream.ProviderAccumulatedReasoningSignatureSource = modeladapter.ReasoningSignatureSourceOpenAIResponses
	stream.mu.Unlock()
	if err := service.handleCancelIntent(InboundIntent{
		Kind:         "cancel",
		RequestID:    stream.RequestID,
		CancelReason: "user aborted",
	}); err != nil {
		t.Fatalf("handleCancelIntent() error = %v", err)
	}
	persisted, err := service.store.LoadConversation(stream.ConversationID)
	if err != nil {
		t.Fatalf("LoadConversation() error = %v", err)
	}
	found := false
	for _, entry := range assistantTextEntries(t, persisted) {
		if entry.Text == "plain cancelled answer" {
			found = true
			if entry.ReasoningContent != "plain cancelled reasoning" {
				t.Fatalf("plain cancel reasoning = %q", entry.ReasoningContent)
			}
			if entry.ReasoningSignature != "plain-signature" {
				t.Fatalf("plain cancel signature = %q", entry.ReasoningSignature)
			}
		}
	}
	if !found {
		t.Fatal("plain cancel lost interrupted output")
	}
	compiled, err := service.compiler.Compile(persisted, agentv1.AgentMode_AGENT_MODE_AGENT, "next question", "default")
	if err != nil {
		t.Fatalf("next Compile() error = %v", err)
	}
	texts, _ := compiledAssistantTexts(compiled.Messages)
	if got := countSubstring(texts, "plain cancelled answer"); got != 1 {
		t.Fatalf("plain cancel next compile occurrences = %d, want 1; texts=%#v", got, texts)
	}
}
