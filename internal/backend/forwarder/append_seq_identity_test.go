package forwarder

import (
	"context"
	"errors"
	"testing"
	"time"

	"cursor/gen/agentv1"
	protocol "cursor/internal/backend/agent/protocol"

	"google.golang.org/protobuf/proto"
)

// 本文件覆盖 R02 的序号幂等账本本身：身份判定、代次隔离、落盘记账与重试语义。
// 全部为进程内合成消息，不读真实会话、不访问网络。

// appendIdentityFor 构造一个可辨识的合成身份：只要 digest 不同即视为不同消息。
func appendIdentityFor(conversationID string, messageID string, digest string) appendSequenceIdentity {
	return appendSequenceIdentity{
		ConversationID: conversationID,
		MessageID:      messageID,
		Digest:         digest,
	}
}

// TestAppendSequenceIdentityDeduplicatesRetransmittedRun 验证验收顺序 1,2,重复1,3：
// 重复的 seq=1 只返回 duplicate，不重置 next，因此紧接着的 seq=3 仍能推进。
func TestAppendSequenceIdentityDeduplicatesRetransmittedRun(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()
	runIdentity := appendIdentityFor("conv-1", "msg-1", "digest-run")

	first, disposition, err := tracker.Acquire(ctx, "req-seq", 1, runIdentity)
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("seq 1: disposition=%v err=%v", disposition, err)
	}
	first.Commit()

	second, disposition, err := tracker.Acquire(ctx, "req-seq", 2, appendIdentityFor("conv-1", "hb-1", "digest-heartbeat-1"))
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("seq 2: disposition=%v err=%v", disposition, err)
	}
	second.Commit()

	// 重复 seq=1：同会话、同 message_id、同摘要。
	_, disposition, err = tracker.Acquire(ctx, "req-seq", 1, runIdentity)
	if err != nil {
		t.Fatalf("duplicate seq 1 err=%v", err)
	}
	if disposition != appendSequenceDuplicate {
		t.Fatalf("重复 seq=1 disposition=%v, want duplicate", disposition)
	}

	// next 未被重置：seq=3 必须立即推进，而不是等待缺失的 seq=2。
	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	third, disposition, err := tracker.Acquire(waitCtx, "req-seq", 3, appendIdentityFor("conv-1", "hb-2", "digest-heartbeat-2"))
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("重复之后 seq 3: disposition=%v err=%v", disposition, err)
	}
	third.Commit()
}

// TestAppendSequenceIdentityKeepsStaleBackoffBelowNext 验证低于 next 且身份不同的回退仍是 stale。
func TestAppendSequenceIdentityKeepsStaleBackoffBelowNext(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()

	for seq := int64(1); seq <= 3; seq++ {
		ticket, disposition, err := tracker.Acquire(ctx, "req-backoff", seq, appendIdentityFor("conv-b", "msg", "digest-"+string(rune('0'+seq))))
		if err != nil || disposition != appendSequenceAccepted {
			t.Fatalf("seq %d: disposition=%v err=%v", seq, disposition, err)
		}
		ticket.Commit()
	}

	_, disposition, err := tracker.Acquire(ctx, "req-backoff", 2, appendIdentityFor("conv-b", "msg", "digest-different"))
	if err != nil {
		t.Fatalf("回退 acquire err=%v", err)
	}
	if disposition != appendSequenceStale {
		t.Fatalf("身份不同的回退 disposition=%v, want stale", disposition)
	}

	// 同身份重传视为重复，同样不派发。
	_, disposition, err = tracker.Acquire(ctx, "req-backoff", 2, appendIdentityFor("conv-b", "msg", "digest-2"))
	if err != nil {
		t.Fatalf("同身份重传 err=%v", err)
	}
	if disposition != appendSequenceDuplicate {
		t.Fatalf("同身份重传 disposition=%v, want duplicate", disposition)
	}
}

// TestAppendSequenceIdentityAllowsLegitimateRestart 验证合法重启：
// 同 request_id 的 seq=1 携带新身份（新 user message ID / 新内容）时仍开新代次。
func TestAppendSequenceIdentityAllowsLegitimateRestart(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()

	first, disposition, err := tracker.Acquire(ctx, "req-turn", 1, appendIdentityFor("conv-t", "msg-run-1", "digest-run-1"))
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("turn 1 seq 1: disposition=%v err=%v", disposition, err)
	}
	first.Commit()

	// 新回合：同 request_id、seq=1，但 message_id 与摘要都变了。
	restarted, disposition, err := tracker.Acquire(ctx, "req-turn", 1, appendIdentityFor("conv-t", "msg-run-2", "digest-run-2"))
	if err != nil {
		t.Fatalf("turn 2 seq 1 err=%v", err)
	}
	if disposition != appendSequenceRestarted {
		t.Fatalf("新身份 seq=1 disposition=%v, want restarted", disposition)
	}
	restarted.Commit()

	// 代次隔离：上一代次的已提交身份不再参与比较，因此再次出现旧身份仍是新代次重启。
	_, disposition, err = tracker.Acquire(ctx, "req-turn", 1, appendIdentityFor("conv-t", "msg-run-1", "digest-run-1"))
	if err != nil {
		t.Fatalf("cross generation seq 1 err=%v", err)
	}
	if disposition != appendSequenceRestarted {
		t.Fatalf("跨代次旧身份 disposition=%v, want restarted（仅当前代次参与去重）", disposition)
	}
}

// TestAppendSequenceIdentityAllowsRetryAfterPersistFailure 验证写失败可重试：
// 未落盘的失败会记录失败身份并推进 next；同身份重传同一序号仍获得执行权。
func TestAppendSequenceIdentityAllowsRetryAfterPersistFailure(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()
	retried := appendIdentityFor("conv-w", "msg-w", "digest-write")

	failed, disposition, err := tracker.Acquire(ctx, "req-write", 1, retried)
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("seq 1: disposition=%v err=%v", disposition, err)
	}
	// 落盘失败：Fail 推进 next 但标记未落盘。
	failed.Fail()

	// 客户端用同序号同载荷重试：允许重试（不重置到更早序号）。
	retry, disposition, err := tracker.Acquire(ctx, "req-write", 1, retried)
	if err != nil {
		t.Fatalf("retry seq 1 err=%v", err)
	}
	if disposition != appendSequenceAccepted {
		t.Fatalf("写失败后重试 disposition=%v, want accepted", disposition)
	}
	retry.Commit()

	// 提交后再次重传必须是重复，不能写第三遍。
	if _, disposition, err := tracker.Acquire(ctx, "req-write", 1, retried); err != nil || disposition != appendSequenceDuplicate {
		t.Fatalf("提交后重传 err=%v disposition=%v, want duplicate", err, disposition)
	}
}

// TestAppendSequenceIdentityDoesNotRewriteAfterPersistedFailure 验证落盘后失败不盲写：
// 已越过落盘点（Persisted）后命令才失败，重传只能被识别为 recoverable，
// 既不会被当成新回合再执行一遍，也不会被当成已收口的重传直接吞掉。
func TestAppendSequenceIdentityDoesNotRewriteAfterPersistedFailure(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()
	identity := appendIdentityFor("conv-p", "msg-p", "digest-persisted")

	ticket, disposition, err := tracker.Acquire(ctx, "req-persist", 1, identity)
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("seq 1: disposition=%v err=%v", disposition, err)
	}
	// 落盘点已越过（真实落盘 turn 以参数带回），随后步骤失败：Fail 不得撤销已落盘身份。
	ticket.Persisted(11)
	ticket.Fail()

	retryTicket, disposition, err := tracker.Acquire(ctx, "req-persist", 1, identity)
	if err != nil {
		t.Fatalf("落盘后失败的重传 err=%v", err)
	}
	if disposition != appendSequenceRecoverable {
		t.Fatalf("落盘后失败的重传 disposition=%v, want recoverable", disposition)
	}
	if got := retryTicket.PersistedTurn(); got != 11 {
		t.Fatalf("恢复票携带的落盘 turn = %d, want 11（恢复必须绑定真实落盘回合）", got)
	}

	// 安全恢复成功后标记收口：再重传只 ack，不重复恢复。
	retryTicket.Complete()
	if _, disposition, err := tracker.Acquire(ctx, "req-persist", 1, identity); err != nil || disposition != appendSequenceDuplicate {
		t.Fatalf("恢复后重传 err=%v disposition=%v, want duplicate", err, disposition)
	}

	// 恢复失败（没有 Complete）时，后续重传仍然只能恢复，不会重新落盘。
	other := appendIdentityFor("conv-p2", "msg-p2", "digest-persisted-2")
	otherTicket, disposition, err := tracker.Acquire(ctx, "req-persist-2", 1, other)
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("seq 1 (2): disposition=%v err=%v", disposition, err)
	}
	otherTicket.Persisted(21)
	otherTicket.Fail()
	otherRetry, disposition, err := tracker.Acquire(ctx, "req-persist-2", 1, other)
	if err != nil || disposition != appendSequenceRecoverable {
		t.Fatalf("恢复前重传 err=%v disposition=%v, want recoverable", err, disposition)
	}
	if got := otherRetry.PersistedTurn(); got != 21 {
		t.Fatalf("恢复票携带的落盘 turn = %d, want 21", got)
	}
}

// TestAppendSequenceSkipWaitsInOrder 验证解码失败的跳过必须按序等待：
// 前序序号仍在执行时 Skip 不能被直接丢掉，否则后续序号会永久等待一个永远不会到达的号。
func TestAppendSequenceSkipWaitsInOrder(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()

	first, disposition, err := tracker.Acquire(ctx, "req-skip", 1, appendIdentityFor("conv-s", "msg-s", "digest-s"))
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("seq 1: disposition=%v err=%v", disposition, err)
	}

	// seq=2 解码失败：Skip 必须等 seq=1 收口后才能推进 2。
	skipped := make(chan struct{})
	go func() {
		tracker.Skip(ctx, "req-skip", 2)
		close(skipped)
	}()
	select {
	case <-skipped:
		t.Fatal("前端序号仍在执行时 Skip 提前返回：跳过操作被丢弃")
	case <-time.After(100 * time.Millisecond):
	}

	first.Commit()
	select {
	case <-skipped:
	case <-time.After(2 * time.Second):
		t.Fatal("前序收口后 Skip 仍未推进被跳过的序号")
	}

	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	third, disposition, err := tracker.Acquire(waitCtx, "req-skip", 3, appendIdentityFor("conv-s", "msg-s-3", "digest-s-3"))
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("跳过不可解码序号后 seq 3: disposition=%v err=%v", disposition, err)
	}
	third.Commit()
}

// TestBuildAppendSequenceIdentityNarrowsToPlainRun 验证摘要范围收窄：
// 只有 seq=1 的普通用户 run（带稳定 user message ID）才生成身份；
// 预热、工具结果、控制/交互/心跳回执与更高序号一概不记账，保持旧的按序号语义。
func TestBuildAppendSequenceIdentityNarrowsToPlainRun(t *testing.T) {
	run := &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr("conv-narrow"),
			RunId:          stringPtr("run-narrow"),
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{
					UserMessage: &agentv1.UserMessage{Text: "普通 run", MessageId: "msg-narrow"},
				},
			}},
		},
	}}
	identity := buildAppendSequenceIdentity("req-narrow", 1, "run_request", run)
	if !identity.tracked() {
		t.Fatalf("seq=1 普通 run 必须参与身份记账: %+v", identity)
	}
	if identity.ConversationID != "conv-narrow" || identity.MessageID != "msg-narrow" {
		t.Fatalf("普通 run 身份字段错误: %+v", identity)
	}

	// 高序号的 run 不参与身份记账：只有 seq=1 才会开代次。
	if seqTwo := buildAppendSequenceIdentity("req-narrow", 2, "run_request", run); seqTwo.tracked() {
		t.Fatalf("非 seq=1 的 run 不应生成摘要: %+v", seqTwo)
	}

	// 缺少稳定 user message ID：不记账，退回按序号语义。
	noMessageID := &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr("conv-narrow"),
			RunId:          stringPtr("run-narrow"),
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{UserMessage: &agentv1.UserMessage{Text: "无 ID"}},
			}},
		},
	}}
	if got := buildAppendSequenceIdentity("req-narrow", 1, "run_request", noMessageID); got.tracked() {
		t.Fatalf("没有稳定 user message ID 时不应生成摘要: %+v", got)
	}

	// 预热排除：预热是预热，不是普通 run。
	prewarm := &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_PrewarmRequest{
		PrewarmRequest: &agentv1.PrewarmRequest{
			ConversationId: stringPtr("conv-narrow"),
			AgentSessionId: stringPtr("session-narrow"),
		},
	}}
	if got := buildAppendSequenceIdentity("req-narrow", 1, "prewarm_request", prewarm); got.tracked() {
		t.Fatalf("预热不得参与身份记账: %+v", got)
	}

	// 工具/控制/交互/心跳回执一律排除。
	excluded := []struct {
		kind    string
		message *agentv1.AgentClientMessage
	}{
		{"exec_client_message", &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_ExecClientMessage{
			ExecClientMessage: &agentv1.ExecClientMessage{Id: 7, ExecId: "exec-narrow"},
		}}},
		{"exec_client_control_message", &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_ExecClientControlMessage{
			ExecClientControlMessage: &agentv1.ExecClientControlMessage{Message: &agentv1.ExecClientControlMessage_StreamClose{
				StreamClose: &agentv1.ExecClientStreamClose{Id: 9},
			}},
		}}},
		{"interaction_response", &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_InteractionResponse{
			InteractionResponse: &agentv1.InteractionResponse{Id: 3},
		}}},
		{"kv_client_message", &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_KvClientMessage{
			KvClientMessage: &agentv1.KvClientMessage{Id: 4},
		}}},
		{"client_heartbeat", &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_ClientHeartbeat{
			ClientHeartbeat: &agentv1.ClientHeartbeat{},
		}}},
	}
	for _, item := range excluded {
		if got := buildAppendSequenceIdentity("req-narrow", 1, item.kind, item.message); got.tracked() {
			t.Fatalf("%s 不应参与身份记账: %+v", item.kind, got)
		}
	}

	// conversation_action 的用户消息就是普通 run：带稳定 user message ID 时参与记账。
	actionRun := &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_ConversationAction{
		ConversationAction: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
			UserMessageAction: &agentv1.UserMessageAction{
				UserMessage: &agentv1.UserMessage{Text: "普通 run", MessageId: "msg-action"},
			},
		}},
	}}
	if got := buildAppendSequenceIdentity("req-narrow", 1, "conversation_action", actionRun); got.MessageID != "msg-action" || !got.tracked() {
		t.Fatalf("conversation_action 用户消息身份错误: %+v", got)
	}
}

// TestBuildAppendSequenceIdentityIsDeterministic 验证同一载荷多次生成的身份完全一致，
// 且会话、稳定 message ID、确定性摘要任一变化都会改变身份。
func TestBuildAppendSequenceIdentityIsDeterministic(t *testing.T) {
	runRequest := &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr("conv-ident"),
			RunId:          stringPtr("run-ident"),
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{
					UserMessage: &agentv1.UserMessage{Text: "同一句话", MessageId: "msg-ident"},
				},
			}},
		},
	}}
	// 往返一次，确保比较的是解码后的消息而不是同一指针。
	payload, err := proto.Marshal(runRequest)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	decoded, clientKind, err := protocol.DecodeAgentClientMessageBytes(payload)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	first := buildAppendSequenceIdentity("req-ident", 1, clientKind, decoded)
	second := buildAppendSequenceIdentity("req-ident", 1, clientKind, decoded)
	if first != second {
		t.Fatalf("同一载荷身份不稳定: %+v vs %+v", first, second)
	}
	if first.ConversationID != "conv-ident" || first.MessageID != "msg-ident" || first.Digest == "" {
		t.Fatalf("身份字段不完整: %+v", first)
	}

	// 换 request_id、换会话、换稳定 ID、换 run_id 或正文都必须得到不同身份。
	if first.key() == buildAppendSequenceIdentity("req-other", 1, clientKind, decoded).key() {
		t.Fatal("request_id 未参与身份比较")
	}
	changedConversation := &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr("conv-other"),
			RunId:          stringPtr("run-ident"),
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{
					UserMessage: &agentv1.UserMessage{Text: "同一句话", MessageId: "msg-ident"},
				},
			}},
		},
	}}
	if first.key() == buildAppendSequenceIdentity("req-ident", 1, clientKind, changedConversation).key() {
		t.Fatal("conversation_id 未参与身份比较")
	}
	changedText := &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{
		RunRequest: &agentv1.AgentRunRequest{
			ConversationId: stringPtr("conv-ident"),
			RunId:          stringPtr("run-ident"),
			Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
				UserMessageAction: &agentv1.UserMessageAction{
					UserMessage: &agentv1.UserMessage{Text: "换了一句话", MessageId: "msg-ident"},
				},
			}},
		},
	}}
	if first.key() == buildAppendSequenceIdentity("req-ident", 1, clientKind, changedText).key() {
		t.Fatal("正文摘要未参与身份比较")
	}
}

// TestAppendSequenceIdentitySameMessageIDNewTurn 覆盖“同 ID 新 turn”反例：
// 同一会话、同一 user message ID，但载荷（新 run_id / 新正文）不同，必须按新回合执行，
// 不能被误判为重复而静默丢弃。
func TestAppendSequenceIdentitySameMessageIDNewTurn(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()

	first, disposition, err := tracker.Acquire(ctx, "req-same-id", 1, appendIdentityFor("conv-same", "msg-same", "digest-turn-1"))
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("turn 1: disposition=%v err=%v", disposition, err)
	}
	first.Commit()

	// 同一 user message ID，但内容/run_id 不同：属于新回合。
	second, disposition, err := tracker.Acquire(ctx, "req-same-id", 1, appendIdentityFor("conv-same", "msg-same", "digest-turn-2"))
	if err != nil {
		t.Fatalf("同 ID 新 turn err=%v", err)
	}
	if disposition != appendSequenceRestarted {
		t.Fatalf("同 ID 新 turn disposition=%v, want restarted（必须允许执行）", disposition)
	}
	second.Commit()
}

// TestAppendSequenceIdentityAllowsRollbackReplay 覆盖“编辑回退”反例：
// 用户把历史消息改回原样重新提交时，载荷可能与上一代次完全相同；
// 去重只看当前代次，新一代次里出现的旧载荷必须重新执行，不能被当成重传吞掉。
//
// 残留歧义（已知且有意保留）：同一代次内出现完全相同的载荷无法区分
// “响应丢失后的重传”和“原样重发同一回合”，此时按重传 ack 处理，
// 因为重复落盘/重复模型调用是更严重的错误。
func TestAppendSequenceIdentityAllowsRollbackReplay(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()
	rollbackIdentity := appendIdentityFor("conv-rb", "msg-rb", "digest-rollback")

	turn1, disposition, err := tracker.Acquire(ctx, "req-rb", 1, rollbackIdentity)
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("turn 1: disposition=%v err=%v", disposition, err)
	}
	turn1.Commit()

	// 后续回合推进代次。
	turn2, disposition, err := tracker.Acquire(ctx, "req-rb", 1, appendIdentityFor("conv-rb", "msg-rb-2", "digest-rollback-2"))
	if err != nil || disposition != appendSequenceRestarted {
		t.Fatalf("turn 2: disposition=%v err=%v", disposition, err)
	}
	turn2.Commit()

	// 编辑回退：重新提交第一回合的载荷，必须重新执行。
	replay, disposition, err := tracker.Acquire(ctx, "req-rb", 1, rollbackIdentity)
	if err != nil {
		t.Fatalf("回退重放 err=%v", err)
	}
	if disposition != appendSequenceRestarted {
		t.Fatalf("编辑回退 disposition=%v, want restarted（旧代次身份不得挡住回退）", disposition)
	}
	replay.Commit()
}

// acquireMustBlock 断言这次 acquire 在给定时间内拿不到判定：
// 执行权/恢复权仍被前序持有，序号门必须排队而不是放行。
func acquireMustBlock(t *testing.T, tracker *appendSequenceTracker, requestID string, seq int64, identity appendSequenceIdentity, timeout time.Duration, message string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if _, disposition, err := tracker.Acquire(ctx, requestID, seq, identity); err == nil {
		t.Fatalf("%s：acquire 直接返回 disposition=%s，执行权没有被保留到真实收口", message, disposition)
	} else if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%s：期望等待超时，实际 err=%v", message, err)
	}
}

// TestAppendSequencePersistedHoldsGateUntilSettled 覆盖阻断用例一：
// 落盘只登记事实、不归还执行权——旧票收口前新一代次不得开始；
// 并且旧代次的票绝不能结算新代次的执行权。
func TestAppendSequencePersistedHoldsGateUntilSettled(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()
	identityA := appendIdentityFor("conv-gen", "msg-gen-a", "digest-gen-a")
	identityB := appendIdentityFor("conv-gen", "msg-gen-b", "digest-gen-b")

	ticketA, disposition, err := tracker.Acquire(ctx, "req-gen", 1, identityA)
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("代次 1 seq=1: disposition=%v err=%v", disposition, err)
	}
	ticketA.Persisted(41)

	// 落盘之后、真实收口之前：新 seq=1 不得开始新代次。
	acquireMustBlock(t, tracker, "req-gen", 1, identityB, 150*time.Millisecond, "落盘后未收口时的新回合")
	// 后续序号也不得越过未收口的执行权。
	acquireMustBlock(t, tracker, "req-gen", 2, appendIdentityFor("conv-gen", "hb-gen", "digest-gen-hb"), 100*time.Millisecond, "落盘后未收口时的后续序号")

	// 代次 1 真实收口后才允许开新代次。
	ticketA.Complete()
	ticketB, disposition, err := tracker.Acquire(ctx, "req-gen", 1, identityB)
	if err != nil || disposition != appendSequenceRestarted {
		t.Fatalf("代次 2 seq=1: disposition=%v err=%v", disposition, err)
	}
	ticketB.Persisted(42)

	// 过期票（代次 1）既不能 Complete 也不能 Fail 代次 2。
	ticketA.Complete()
	ticketA.Fail()

	acquireMustBlock(t, tracker, "req-gen", 1, identityB, 150*time.Millisecond, "过期票结算后代次 2 的重复 seq=1")
	acquireMustBlock(t, tracker, "req-gen", 2, appendIdentityFor("conv-gen", "hb-gen", "digest-gen-hb"), 100*time.Millisecond, "过期票结算后代次 2 的后续序号")

	// 代次 2 自己收口后，重传才只 ack。
	ticketB.Complete()
	if _, disposition, err := tracker.Acquire(ctx, "req-gen", 1, identityB); err != nil || disposition != appendSequenceDuplicate {
		t.Fatalf("代次 2 收口后的重传 err=%v disposition=%v, want duplicate", err, disposition)
	}
}

// TestAppendSequenceRecoveryHoldsGateForSingleRetransmit 覆盖阻断用例二：
// 已落盘但未收口的身份，任意多个并发重传里只能有一个拿到恢复权，
// 其余必须排队，避免重复启动模型。
func TestAppendSequenceRecoveryHoldsGateForSingleRetransmit(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()
	identity := appendIdentityFor("conv-recover", "msg-recover", "digest-recover")

	first, disposition, err := tracker.Acquire(ctx, "req-recover", 1, identity)
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("seq=1: disposition=%v err=%v", disposition, err)
	}
	first.Persisted(51)
	first.Fail()

	const retransmits = 4
	type recoveryResult struct {
		ticket      appendSequenceTicket
		disposition appendSequenceDisposition
		err         error
	}
	results := make(chan recoveryResult, retransmits)
	for index := 0; index < retransmits; index++ {
		go func() {
			waited, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			ticket, disposition, err := tracker.Acquire(waited, "req-recover", 1, identity)
			results <- recoveryResult{ticket: ticket, disposition: disposition, err: err}
		}()
	}

	var recovery appendSequenceTicket
	recovered := 0
	for received := 0; received < retransmits; received++ {
		select {
		case res := <-results:
			if res.err == nil && res.disposition == appendSequenceRecoverable {
				recovered++
				recovery = res.ticket
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("并发重传未在限时内返回（已收到 %d/%d）", received, retransmits)
		}
	}
	if recovered != 1 {
		t.Fatalf("并发重传中 recoverable 次数 = %d, want 1（恢复必须持有同一把互斥门，否则会重复启动）", recovered)
	}
	if got := recovery.PersistedTurn(); got != 51 {
		t.Fatalf("恢复票携带的落盘 turn = %d, want 51", got)
	}

	// 恢复收口后：再重传只 ack，不再授予恢复权。
	recovery.Complete()
	if _, disposition, err := tracker.Acquire(ctx, "req-recover", 1, identity); err != nil || disposition != appendSequenceDuplicate {
		t.Fatalf("恢复收口后的重传 err=%v disposition=%v, want duplicate", err, disposition)
	}

	// 恢复失败时归还恢复权，后续重传仍可再试一次恢复，且仍然只有一个能拿到。
	failed := appendIdentityFor("conv-recover-2", "msg-recover-2", "digest-recover-2")
	second, disposition, err := tracker.Acquire(ctx, "req-recover-2", 1, failed)
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("seq=1 (2): disposition=%v err=%v", disposition, err)
	}
	second.Persisted(61)
	second.Fail()
	retry, disposition, err := tracker.Acquire(ctx, "req-recover-2", 1, failed)
	if err != nil || disposition != appendSequenceRecoverable {
		t.Fatalf("恢复失败前重传 err=%v disposition=%v, want recoverable", err, disposition)
	}
	if got := retry.PersistedTurn(); got != 61 {
		t.Fatalf("恢复票携带的落盘 turn = %d, want 61", got)
	}
	retry.Fail()
	// 恢复失败只是归还恢复权：后续重传仍可再试一次恢复。
	retryAgain, disposition, err := tracker.Acquire(ctx, "req-recover-2", 1, failed)
	if err != nil || disposition != appendSequenceRecoverable {
		t.Fatalf("恢复失败后可再次恢复 err=%v disposition=%v, want recoverable", err, disposition)
	}
	if got := retryAgain.PersistedTurn(); got != 61 {
		t.Fatalf("恢复失败后再次恢复携带的落盘 turn = %d, want 61", got)
	}
	retryAgain.Complete()
}

// TestAppendSequencePersistedTurnStaysWithHolder 覆盖落盘 turn 的归属：
// 只有当前持票人能登记/读出真实落盘 turn；过期代次或已释放的票既不能覆盖，
// 也不能让恢复方看到别人的 turn，避免恢复错回合。
func TestAppendSequencePersistedTurnStaysWithHolder(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()
	identityA := appendIdentityFor("conv-persist-turn", "msg-persist-turn-a", "digest-persist-turn-a")
	identityB := appendIdentityFor("conv-persist-turn", "msg-persist-turn-b", "digest-persist-turn-b")

	ticketA, disposition, err := tracker.Acquire(ctx, "req-persist-turn", 1, identityA)
	if err != nil || disposition != appendSequenceAccepted {
		t.Fatalf("代次 1 seq=1: disposition=%v err=%v", disposition, err)
	}
	if got := ticketA.PersistedTurn(); got != 0 {
		t.Fatalf("落盘前 PersistedTurn = %d, want 0", got)
	}
	ticketA.Persisted(7)
	if got := ticketA.PersistedTurn(); got != 7 {
		t.Fatalf("落盘后 PersistedTurn = %d, want 7", got)
	}
	ticketA.Complete()
	if got := ticketA.PersistedTurn(); got != 0 {
		t.Fatalf("已收口票 PersistedTurn = %d, want 0（过期票不得读出落盘 turn）", got)
	}

	ticketB, disposition, err := tracker.Acquire(ctx, "req-persist-turn", 1, identityB)
	if err != nil || disposition != appendSequenceRestarted {
		t.Fatalf("代次 2 seq=1: disposition=%v err=%v", disposition, err)
	}
	ticketB.Persisted(8)
	// 旧代次的票既不能覆盖新代次的落盘 turn，也不能读出新代次的 turn。
	ticketA.Persisted(9)
	if got := ticketB.PersistedTurn(); got != 8 {
		t.Fatalf("旧票覆盖后新票 PersistedTurn = %d, want 8", got)
	}
	if got := ticketA.PersistedTurn(); got != 0 {
		t.Fatalf("旧票 PersistedTurn = %d, want 0", got)
	}

	// 落盘后失败：恢复票必须精确携带同一个落盘 turn。
	ticketB.Fail()
	recovery, disposition, err := tracker.Acquire(ctx, "req-persist-turn", 1, identityB)
	if err != nil || disposition != appendSequenceRecoverable {
		t.Fatalf("落盘后失败的重传 err=%v disposition=%v, want recoverable", err, disposition)
	}
	if got := recovery.PersistedTurn(); got != 8 {
		t.Fatalf("恢复票携带的落盘 turn = %d, want 8", got)
	}
	recovery.Complete()
}
