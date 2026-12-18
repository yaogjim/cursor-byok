package forwarder

import (
	"fmt"
	"log"
	"strings"
	"time"

	"cursor/gen/agentv1"
	runtimecore "cursor/internal/backend/agent/core"
)

// receiptVerdict 是工具回执（exec 结果、exec 控制消息、交互响应）与流内待处理工具的统一判定结果。
type receiptVerdict uint8

const (
	// receiptUnknown：流内没有任何证据，保持原有“未找到”处理。
	receiptUnknown receiptVerdict = iota
	// receiptCurrent：恰好命中当前代次的唯一待处理项，可以按它处理。
	receiptCurrent
	// receiptRetired：命中旧代次记录、墓碑或区间摘要，回执属于已退役的工具，应静默忽略。
	receiptRetired
	// receiptCompleted：命中近期已完成的 exec 编号，属于重复或迟到的回执，应静默忽略。
	receiptCompleted
	// receiptAmbiguous：仅凭数字无法判断属于哪一份（同号既有当前项又有旧记录/已完成项，或同号多个当前项），
	// 不得修改任何待处理项。
	receiptAmbiguous
	// receiptIdentityConflict：exec_id 命中了某个待处理项，但回执携带的数字编号与该项不同，
	// 不能认定它属于该工具，也不能退化为按数字去猜另一个工具。
	receiptIdentityConflict
)

func (verdict receiptVerdict) String() string {
	switch verdict {
	case receiptCurrent:
		return "current"
	case receiptRetired:
		return "retired"
	case receiptCompleted:
		return "completed"
	case receiptAmbiguous:
		return "ambiguous"
	case receiptIdentityConflict:
		return "identity_conflict"
	default:
		return "unknown"
	}
}

// ignorable 表示该回执应当按“旧轮/重复回执”静默忽略，而不是报缺失。
func (verdict receiptVerdict) ignorable() bool {
	switch verdict {
	case receiptRetired, receiptCompleted, receiptAmbiguous:
		return true
	default:
		return false
	}
}

// execReceiptMatch 是一次 exec 回执判定的结果；Pending 仅在 receiptCurrent 时有效。
type execReceiptMatch struct {
	Verdict receiptVerdict
	Pending runtimecore.PendingExec
	// Reason 是判定所依据的证据分支，仅用于诊断日志与观测，不含载荷内容。
	Reason string
}

// backgroundShellReceiptMatch 是已有后台 shell 记录的 locked 分类结果；
// ShellID 与 Pending 只在 receiptCurrent 时有效，且全部从记录复制，不从回执输入拼接。
type backgroundShellReceiptMatch struct {
	Verdict receiptVerdict
	Reason  string
	ShellID string
	Pending runtimecore.PendingExec
}

// interactionReceiptMatch 是一次交互响应判定的结果；Pending 仅在 receiptCurrent 时有效。
type interactionReceiptMatch struct {
	Verdict receiptVerdict
	Pending runtimecore.PendingInteraction
	Reason  string
}

// classifyExecReceipt 在 stream.mu 下对 exec 回执给出唯一判定。
//
// 规则：
//   - 带 exec_id：只按 exec_id 认定“当前”命中，绝不降级为按数字编号猜测；
//     exec_id 未命中任何记录时，数字编号只用于“忽略”判断（旧代/墓碑/近期完成），不会用来认定当前项。
//   - 仅数字编号：当前代次必须恰好一个同号项，且没有旧代记录、墓碑、区间摘要或近期完成项与之同号，
//     否则视为歧义，不修改任何待处理项。
func classifyExecReceipt(stream *ActiveStream, execID string, messageID uint32) execReceiptMatch {
	if stream == nil {
		return execReceiptMatch{Verdict: receiptUnknown, Reason: "no_stream"}
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return classifyExecReceiptLocked(stream, execID, messageID, time.Now().UTC())
}

func classifyExecReceiptLocked(stream *ActiveStream, execID string, messageID uint32, now time.Time) execReceiptMatch {
	execID = strings.TrimSpace(execID)
	if stream == nil {
		return execReceiptMatch{Verdict: receiptUnknown, Reason: "no_stream"}
	}
	if execID != "" {
		if item, ok := stream.PendingExecs[execID]; ok {
			if !pendingExecIsCurrentLocked(stream, execID) {
				return execReceiptMatch{Verdict: receiptRetired, Reason: "exec_id_prior_generation_record"}
			}
			if messageID != 0 && item.MessageID != 0 && item.MessageID != messageID {
				return execReceiptMatch{Verdict: receiptIdentityConflict, Reason: "exec_id_message_id_mismatch"}
			}
			return execReceiptMatch{Verdict: receiptCurrent, Pending: item, Reason: "exec_id_current"}
		}
		if stream.RetiredPendingExecTombstones.containsID(execID) {
			return execReceiptMatch{Verdict: receiptRetired, Reason: "exec_id_tombstone"}
		}
		if messageID == 0 {
			return execReceiptMatch{Verdict: receiptUnknown, Reason: "exec_id_unknown"}
		}
		// exec_id 没有任何记录：数字编号只能用来确认“这是旧轮/已完成的回执”，不能用来认定当前项。
		for key, item := range stream.PendingExecs {
			if item.MessageID == messageID && !pendingExecIsCurrentLocked(stream, key) {
				return execReceiptMatch{Verdict: receiptRetired, Reason: "exec_id_unknown_message_id_prior_generation_record"}
			}
		}
		if stream.RetiredPendingExecTombstones.containsNumber(messageID) {
			return execReceiptMatch{Verdict: receiptRetired, Reason: "exec_id_unknown_message_id_tombstone"}
		}
		if recentlyCompletedExecLocked(stream, messageID, now) {
			return execReceiptMatch{Verdict: receiptCompleted, Reason: "exec_id_unknown_message_id_recent_completed"}
		}
		return execReceiptMatch{Verdict: receiptUnknown, Reason: "exec_id_unknown"}
	}
	if messageID == 0 {
		return execReceiptMatch{Verdict: receiptUnknown, Reason: "no_identity"}
	}
	currentCount := 0
	var current runtimecore.PendingExec
	retiredRecord := false
	for key, item := range stream.PendingExecs {
		if item.MessageID != messageID {
			continue
		}
		if pendingExecIsCurrentLocked(stream, key) {
			currentCount++
			current = item
		} else {
			retiredRecord = true
		}
	}
	retiredEvidence := retiredRecord || stream.RetiredPendingExecTombstones.containsNumber(messageID)
	completed := recentlyCompletedExecLocked(stream, messageID, now)
	backgroundShellIDs := backgroundShellIDsByMessageIDLocked(stream, messageID)
	if len(backgroundShellIDs) > 1 {
		return execReceiptMatch{Verdict: receiptAmbiguous, Reason: "message_id_background_shell_multiple"}
	}
	switch {
	case currentCount > 1:
		return execReceiptMatch{Verdict: receiptAmbiguous, Reason: "message_id_multiple_current"}
	case currentCount == 1 && (retiredEvidence || completed):
		return execReceiptMatch{Verdict: receiptAmbiguous, Reason: "message_id_reused"}
	case currentCount == 1:
		if len(backgroundShellIDs) == 1 &&
			!pendingMatchesBackgroundShellIdentity(current, stream.BackgroundShells[backgroundShellIDs[0]]) {
			return execReceiptMatch{Verdict: receiptAmbiguous, Reason: "message_id_background_shell_identity_mismatch"}
		}
		return execReceiptMatch{Verdict: receiptCurrent, Pending: current, Reason: "message_id_unique_current"}
	case retiredEvidence:
		return execReceiptMatch{Verdict: receiptRetired, Reason: "message_id_retired"}
	case completed:
		return execReceiptMatch{Verdict: receiptCompleted, Reason: "message_id_recent_completed"}
	default:
		return execReceiptMatch{Verdict: receiptUnknown, Reason: "message_id_unknown"}
	}
}

// classifyInteractionReceipt 在 stream.mu 下对交互响应给出唯一判定。
// 交互响应只携带数字编号；当前代次命中且没有同号旧证据才算唯一命中。
func classifyInteractionReceipt(stream *ActiveStream, interactionNumberValue uint32) interactionReceiptMatch {
	if stream == nil {
		return interactionReceiptMatch{Verdict: receiptUnknown, Reason: "no_stream"}
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return classifyInteractionReceiptLocked(stream, interactionNumberValue)
}

func classifyInteractionReceiptLocked(stream *ActiveStream, number uint32) interactionReceiptMatch {
	if stream == nil || number == 0 {
		return interactionReceiptMatch{Verdict: receiptUnknown, Reason: "no_identity"}
	}
	id := fmt.Sprintf("%d", number)
	ledger := &stream.RetiredPendingInteractionTombstones
	retiredEvidence := ledger.containsID(id) || ledger.containsNumber(number)
	if item, ok := stream.PendingInteractions[id]; ok {
		if !pendingInteractionIsCurrentLocked(stream, id) {
			return interactionReceiptMatch{Verdict: receiptRetired, Reason: "interaction_prior_generation_record"}
		}
		if retiredEvidence {
			return interactionReceiptMatch{Verdict: receiptAmbiguous, Reason: "interaction_id_reused"}
		}
		return interactionReceiptMatch{Verdict: receiptCurrent, Pending: item, Reason: "interaction_current"}
	}
	if retiredEvidence {
		return interactionReceiptMatch{Verdict: receiptRetired, Reason: "interaction_retired"}
	}
	return interactionReceiptMatch{Verdict: receiptUnknown, Reason: "interaction_unknown"}
}

// logReceiptIdentity 记录非“当前唯一命中”的回执判定（含证据耗尽后的 unknown），便于诊断歧义；只含类别与编号，不含载荷。
func logReceiptIdentity(stream *ActiveStream, channel string, verdict receiptVerdict, reason string, execID string, number uint32) {
	if stream == nil || verdict == receiptCurrent {
		return
	}
	// 日志可能在换代并发时写入，身份字段与 OpenStream 的重写共享 stream.mu，必须取锁内快照。
	requestID, _, _, _ := streamIdentitySnapshot(stream)
	log.Printf("receipt identity: request_id=%s channel=%s verdict=%s reason=%s exec_id=%q number=%d",
		requestID, channel, verdict, reason, strings.TrimSpace(execID), number)
}

// recentlyCompletedExecLocked 只读判断编号是否仍在近期完成保留期内；调用方必须持有 stream.mu。
func recentlyCompletedExecLocked(stream *ActiveStream, messageID uint32, now time.Time) bool {
	_, ok := activeRecentCompletedExecAtLocked(stream, messageID, now)
	return ok
}

func activeRecentCompletedExecAtLocked(stream *ActiveStream, messageID uint32, now time.Time) (time.Time, bool) {
	if stream == nil || messageID == 0 || len(stream.RecentCompletedExecs) == 0 {
		return time.Time{}, false
	}
	completedAt, ok := stream.RecentCompletedExecs[messageID]
	if !ok || completedAt.Before(now.Add(-completedExecRetention)) {
		return time.Time{}, false
	}
	return completedAt, true
}

// pruneExpiredRecentCompletedExecsLocked 同步清理完成时间 map 与身份 map，确保两者生命周期一致。
func pruneExpiredRecentCompletedExecsLocked(stream *ActiveStream, cutoff time.Time) {
	if stream == nil {
		return
	}
	for messageID, completedAt := range stream.RecentCompletedExecs {
		if completedAt.Before(cutoff) {
			delete(stream.RecentCompletedExecs, messageID)
			delete(stream.RecentCompletedExecIdentities, messageID)
		}
	}
	for messageID := range stream.RecentCompletedExecIdentities {
		if _, ok := stream.RecentCompletedExecs[messageID]; !ok {
			delete(stream.RecentCompletedExecIdentities, messageID)
		}
	}
}

func backgroundShellIDsByExecIDLocked(stream *ActiveStream, execID string) []string {
	trimmedExecID := strings.TrimSpace(execID)
	if stream == nil || trimmedExecID == "" {
		return nil
	}
	var shellIDs []string
	for key, state := range stream.BackgroundShells {
		if state == nil || strings.TrimSpace(state.OriginalExecID) != trimmedExecID {
			continue
		}
		shellID := strings.TrimSpace(key)
		if shellID == "" {
			continue
		}
		shellIDs = append(shellIDs, shellID)
	}
	return shellIDs
}

func backgroundShellIDsByMessageIDLocked(stream *ActiveStream, messageID uint32) []string {
	if stream == nil || messageID == 0 {
		return nil
	}
	var shellIDs []string
	for key, state := range stream.BackgroundShells {
		if state == nil || state.OriginalMessageID != messageID {
			continue
		}
		shellID := strings.TrimSpace(key)
		if shellID == "" {
			continue
		}
		shellIDs = append(shellIDs, shellID)
	}
	return shellIDs
}

func backgroundShellCanonicalPending(state *BackgroundShellState) runtimecore.PendingExec {
	if state == nil {
		return runtimecore.PendingExec{}
	}
	return runtimecore.PendingExec{
		MessageID:   state.OriginalMessageID,
		ExecID:      strings.TrimSpace(state.OriginalExecID),
		ExecKind:    "shell",
		ToolCallID:  strings.TrimSpace(state.OriginalToolCallID),
		ArgsJSON:    append([]byte(nil), state.ArgsJSON...),
		ModelCallID: strings.TrimSpace(state.ModelCallID),
	}
}

func pendingMatchesBackgroundShellIdentity(pending runtimecore.PendingExec, state *BackgroundShellState) bool {
	if state == nil {
		return false
	}
	return strings.TrimSpace(pending.ExecID) == strings.TrimSpace(state.OriginalExecID) &&
		strings.TrimSpace(pending.ToolCallID) == strings.TrimSpace(state.OriginalToolCallID)
}

// classifyBackgroundShellReceiptLocked 对已有后台 shell 记录按 canonical 身份分类；
// 调用方必须持有 stream.mu，非 receiptCurrent 结果不得修改任何状态。
func classifyBackgroundShellReceiptLocked(stream *ActiveStream, execID string, messageID uint32, now time.Time) backgroundShellReceiptMatch {
	if stream == nil {
		return backgroundShellReceiptMatch{Verdict: receiptUnknown, Reason: "no_stream"}
	}
	execID = strings.TrimSpace(execID)
	if execID != "" {
		shellIDs := backgroundShellIDsByExecIDLocked(stream, execID)
		switch len(shellIDs) {
		case 0:
			return backgroundShellReceiptUnmatchedExecLocked(stream, messageID, now)
		case 1:
			state := stream.BackgroundShells[shellIDs[0]]
			if state == nil {
				return backgroundShellReceiptMatch{Verdict: receiptUnknown, Reason: "background_shell_missing"}
			}
			if messageID != 0 && state.OriginalMessageID != messageID {
				return backgroundShellReceiptMatch{Verdict: receiptIdentityConflict, Reason: "background_exec_id_message_id_mismatch"}
			}
			return backgroundShellReceiptMatch{
				Verdict: receiptCurrent,
				Reason:  "background_exec_id_exact",
				ShellID: shellIDs[0],
				Pending: backgroundShellCanonicalPending(state),
			}
		default:
			return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_exec_id_multiple"}
		}
	}
	if messageID == 0 {
		return backgroundShellReceiptMatch{Verdict: receiptUnknown, Reason: "no_identity"}
	}
	shellIDs := backgroundShellIDsByMessageIDLocked(stream, messageID)
	if len(shellIDs) == 0 {
		return backgroundShellReceiptMatch{Verdict: receiptUnknown, Reason: "message_id_unknown"}
	}
	if len(shellIDs) > 1 {
		return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_message_id_multiple"}
	}
	shellID := shellIDs[0]
	state := stream.BackgroundShells[shellID]
	if state == nil {
		return backgroundShellReceiptMatch{Verdict: receiptUnknown, Reason: "background_shell_missing"}
	}

	currentCount := 0
	var current runtimecore.PendingExec
	retiredPending := false
	for key, item := range stream.PendingExecs {
		if item.MessageID != messageID {
			continue
		}
		if pendingExecIsCurrentLocked(stream, key) {
			currentCount++
			current = item
		} else {
			retiredPending = true
		}
	}
	if retiredPending {
		return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_message_id_retired_pending"}
	}
	if currentCount > 1 {
		return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_message_id_multiple_current"}
	}
	if currentCount == 1 && !pendingMatchesBackgroundShellIdentity(current, state) {
		return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_message_id_current_identity_mismatch"}
	}
	if stream.RetiredPendingExecTombstones.containsNumber(messageID) {
		return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_message_id_retired_evidence"}
	}
	if completedAt, completed := activeRecentCompletedExecAtLocked(stream, messageID, now); completed {
		identity, hasIdentity := stream.RecentCompletedExecIdentities[messageID]
		if !hasIdentity {
			return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_message_id_recent_identity_missing"}
		}
		if identity.CompletedAt.IsZero() || !identity.CompletedAt.Equal(completedAt) {
			return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_message_id_recent_identity_time_mismatch"}
		}
		if identity.Generation != stream.Generation {
			return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_message_id_recent_generation_mismatch"}
		}
		backgroundExecID := strings.TrimSpace(state.OriginalExecID)
		backgroundToolCallID := strings.TrimSpace(state.OriginalToolCallID)
		completedExecID := strings.TrimSpace(identity.ExecID)
		completedToolCallID := strings.TrimSpace(identity.ToolCallID)
		if backgroundExecID == "" || backgroundToolCallID == "" || completedExecID == "" || completedToolCallID == "" {
			return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_message_id_recent_identity_empty"}
		}
		if backgroundExecID != completedExecID || backgroundToolCallID != completedToolCallID {
			return backgroundShellReceiptMatch{Verdict: receiptAmbiguous, Reason: "background_message_id_recent_identity_mismatch"}
		}
		return backgroundShellReceiptMatch{
			Verdict: receiptCurrent,
			Reason:  "background_message_id_recent_completed_match",
			ShellID: shellID,
			Pending: backgroundShellCanonicalPending(state),
		}
	}
	return backgroundShellReceiptMatch{
		Verdict: receiptCurrent,
		Reason:  "background_message_id_unique",
		ShellID: shellID,
		Pending: backgroundShellCanonicalPending(state),
	}
}

func backgroundShellReceiptUnmatchedExecLocked(stream *ActiveStream, messageID uint32, now time.Time) backgroundShellReceiptMatch {
	if messageID == 0 {
		return backgroundShellReceiptMatch{Verdict: receiptUnknown, Reason: "exec_id_unknown"}
	}
	for key, item := range stream.PendingExecs {
		if item.MessageID == messageID && !pendingExecIsCurrentLocked(stream, key) {
			return backgroundShellReceiptMatch{Verdict: receiptRetired, Reason: "exec_id_unknown_message_id_prior_generation_record"}
		}
	}
	if stream.RetiredPendingExecTombstones.containsNumber(messageID) {
		return backgroundShellReceiptMatch{Verdict: receiptRetired, Reason: "exec_id_unknown_message_id_tombstone"}
	}
	if _, completed := activeRecentCompletedExecAtLocked(stream, messageID, now); completed {
		return backgroundShellReceiptMatch{Verdict: receiptCompleted, Reason: "exec_id_unknown_message_id_recent_completed"}
	}
	return backgroundShellReceiptMatch{Verdict: receiptUnknown, Reason: "exec_id_unknown"}
}

// checkPendingExecRegistrationLocked 在登记新 exec 待处理项前检查标识冲突：
// exec_id 或数字编号与任一代次的现存记录、墓碑、区间摘要或近期完成项重合都会失败，
// 绝不覆盖旧记录，也不让两份只有相同数字的回执同时有效。
func checkPendingExecRegistrationLocked(stream *ActiveStream, pending runtimecore.PendingExec, now time.Time) error {
	if stream == nil {
		return fmt.Errorf("active stream is required")
	}
	execID := strings.TrimSpace(pending.ExecID)
	if execID == "" {
		return fmt.Errorf("exec identity conflict: exec_id is required")
	}
	if _, exists := stream.PendingExecs[execID]; exists {
		return fmt.Errorf("exec identity conflict: exec_id %q is already registered", execID)
	}
	if stream.RetiredPendingExecTombstones.containsID(execID) {
		return fmt.Errorf("exec identity conflict: exec_id %q was retired in this stream", execID)
	}
	if pending.MessageID == 0 {
		return nil
	}
	for key, item := range stream.PendingExecs {
		if item.MessageID == pending.MessageID {
			return fmt.Errorf("exec identity conflict: message_id %d is held by %q (generation %d)",
				pending.MessageID, key, pendingExecGenerationLocked(stream, key))
		}
	}
	if stream.RetiredPendingExecTombstones.containsNumber(pending.MessageID) {
		return fmt.Errorf("exec identity conflict: message_id %d was retired in this stream", pending.MessageID)
	}
	if recentlyCompletedExecLocked(stream, pending.MessageID, now) {
		return fmt.Errorf("exec identity conflict: message_id %d completed recently in this stream", pending.MessageID)
	}
	return nil
}

// reservePendingExecLocked 先检查冲突再登记；失败时不改动任何状态。
func reservePendingExecLocked(stream *ActiveStream, pending runtimecore.PendingExec) error {
	if err := checkPendingExecRegistrationLocked(stream, pending, time.Now().UTC()); err != nil {
		return err
	}
	registerPendingExecLocked(stream, pending)
	return nil
}

// checkPendingInteractionRegistrationLocked 与 exec 版本同理，交互编号同时是它唯一的标识和数字编号。
func checkPendingInteractionRegistrationLocked(stream *ActiveStream, pending runtimecore.PendingInteraction) error {
	if stream == nil {
		return fmt.Errorf("active stream is required")
	}
	id := strings.TrimSpace(pending.InteractionID)
	if id == "" {
		return fmt.Errorf("interaction identity conflict: interaction_id is required")
	}
	if _, exists := stream.PendingInteractions[id]; exists {
		return fmt.Errorf("interaction identity conflict: interaction_id %q is already registered", id)
	}
	ledger := &stream.RetiredPendingInteractionTombstones
	if ledger.containsID(id) || ledger.containsNumber(interactionNumber(id)) {
		return fmt.Errorf("interaction identity conflict: interaction_id %q was retired in this stream", id)
	}
	return nil
}

// reservePendingInteractionLocked 先检查冲突再登记；失败时不改动任何状态。
func reservePendingInteractionLocked(stream *ActiveStream, pending runtimecore.PendingInteraction) error {
	if err := checkPendingInteractionRegistrationLocked(stream, pending); err != nil {
		return err
	}
	registerPendingInteractionLocked(stream, pending)
	return nil
}

// precheckPendingExecRegistration 在派发前（可能先落盘子任务记录之前）做一次无副作用的冲突预检。
func precheckPendingExecRegistration(stream *ActiveStream, pending runtimecore.PendingExec) error {
	if stream == nil {
		return fmt.Errorf("active stream is required")
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return checkPendingExecRegistrationLocked(stream, pending, time.Now().UTC())
}

// execControlReceiptMatch 判定 exec 控制消息；控制消息只有数字编号。
func execControlReceiptMatch(message *agentv1.ExecClientControlMessage, stream *ActiveStream) (execReceiptMatch, uint32, bool) {
	messageID, ok := execControlMessageID(message)
	if !ok {
		return execReceiptMatch{Verdict: receiptUnknown, Reason: "control_without_id"}, 0, false
	}
	return classifyExecReceipt(stream, "", messageID), messageID, true
}
