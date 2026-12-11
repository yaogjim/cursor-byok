package forwarder

import (
	"bytes"
	"reflect"
	"testing"

	"cursor/gen/agentv1"
)

// TestCheckpointTimeoutDiagnosisLateAckAndNextCycleRecovery 用注入的超时事件驱动真实
// checkpoint 同步路径（不等待真实 5s），固定诊断需要的三件事：
//  1. 超时只丢弃本轮对外快照发布，不清本地会话历史与本地内容 Blob；
//  2. 超时后迟到的 ACK 记 unmatched，且不会补发快照；
//  3. 下一次投影只重发未确认 Blob，收齐后正常发布快照。
//
// 本条验证当前既有的降级语义，预期 PASS；若实现回归（清本地历史、迟到 ACK 被当作
// 正常确认、下一轮重发全部 Blob），本用例会失败，因此可作为 red-capable 反馈。
func TestCheckpointTimeoutDiagnosisLateAckAndNextCycleRecovery(t *testing.T) {
	service, stream, projection := testCheckpointBlobProjection(t)
	if len(projection.Blobs) < 2 {
		t.Fatalf("projection blobs = %d, want >= 2", len(projection.Blobs))
	}
	service.contentBlobs = NewContentBlobStore(t.TempDir())
	capture := &debugRecorderTestCapture{}
	service.debug = newDebugRecorder(t.TempDir(), service.broker, debugRecorderTestConfig("basic"), capture)
	t.Cleanup(service.debug.Close)

	before, _, _, err := service.snapshotCheckpointConversation(stream)
	if err != nil {
		t.Fatalf("snapshot before timeout error = %v", err)
	}
	beforeEntries := append([]HistoryEntry(nil), before.Entries...)

	if err := service.queueCheckpointProjection(stream, projection, nil); err != nil {
		t.Fatalf("queueCheckpointProjection() error = %v", err)
	}
	if dispatches := checkpointTestCaptureEvents(capture, "checkpoint_blob_dispatch"); len(dispatches) != len(projection.Blobs) {
		t.Fatalf("dispatches = %d, want %d", len(dispatches), len(projection.Blobs))
	}

	// 只保留恰好一条未确认写入，复刻真实窗口 missing_blob_count=1。
	stream.mu.Lock()
	pendingIDs := make([]uint32, 0, len(stream.PendingCheckpointBlobWrites))
	for requestID := range stream.PendingCheckpointBlobWrites {
		pendingIDs = append(pendingIDs, requestID)
	}
	stream.mu.Unlock()
	if len(pendingIDs) != len(projection.Blobs) {
		t.Fatalf("pending writes = %d, want %d", len(pendingIDs), len(projection.Blobs))
	}
	lateID := pendingIDs[len(pendingIDs)-1]
	for _, requestID := range pendingIDs[:len(pendingIDs)-1] {
		acknowledgeCheckpointBlobID(t, service, stream, requestID)
	}
	assertNoCheckpointUpdate(t, service, stream, "partial ACK")

	if err := service.handleCheckpointBlobTimeout(stream); err != nil {
		t.Fatalf("handleCheckpointBlobTimeout() error = %v", err)
	}
	timeouts := checkpointTestCaptureEvents(capture, "checkpoint_blob_timeout")
	if len(timeouts) != 1 || checkpointTestFieldInt(timeouts[0].Event, "missing_blob_count") != 1 {
		t.Fatalf("timeout events = %#v, want one with missing_blob_count=1", timeouts)
	}

	stream.mu.Lock()
	pendingCleared := stream.PendingCheckpoint == nil && len(stream.PendingCheckpointBlobWrites) == 0
	confirmed := len(stream.ConfirmedCheckpointBlobs)
	stream.mu.Unlock()
	if !pendingCleared {
		t.Fatal("timeout must clear the pending checkpoint and pending Blob writes")
	}
	if confirmed != len(projection.Blobs)-1 {
		t.Fatalf("confirmed blobs after timeout = %d, want %d", confirmed, len(projection.Blobs)-1)
	}

	after, _, _, err := service.snapshotCheckpointConversation(stream)
	if err != nil {
		t.Fatalf("snapshot after timeout error = %v", err)
	}
	if !reflect.DeepEqual(beforeEntries, after.Entries) {
		t.Fatal("timeout changed local conversation entries")
	}
	for _, blob := range projection.Blobs {
		data, err := service.contentBlobs.Get(blob.ID)
		if err != nil {
			t.Fatalf("local content blob missing after timeout: %v", err)
		}
		if !bytes.Equal(data, blob.Data) {
			t.Fatal("local content blob changed after timeout")
		}
	}
	assertNoCheckpointUpdate(t, service, stream, "timeout")

	// 超时后迟到 ACK：只能记 unmatched，且不能补发快照。
	acknowledgeCheckpointBlobID(t, service, stream, lateID)
	results := checkpointTestCaptureEvents(capture, "checkpoint_blob_result")
	if len(results) == 0 || checkpointTestFieldString(results[len(results)-1].Event, "checkpoint_result") != "unmatched" {
		t.Fatalf("late ACK result = %#v, want unmatched", results)
	}
	assertNoCheckpointUpdate(t, service, stream, "late ACK")

	// 下一轮投影：只重发未确认的那一条，收齐后发布快照。
	if err := service.queueCheckpointProjection(stream, projection, nil); err != nil {
		t.Fatalf("queueCheckpointProjection() second cycle error = %v", err)
	}
	dispatches := checkpointTestCaptureEvents(capture, "checkpoint_blob_dispatch")
	if len(dispatches) != len(projection.Blobs)+1 {
		t.Fatalf("dispatches after second cycle = %d, want %d (only the missing Blob resent)", len(dispatches), len(projection.Blobs)+1)
	}
	stream.mu.Lock()
	retryIDs := make([]uint32, 0, len(stream.PendingCheckpointBlobWrites))
	for requestID := range stream.PendingCheckpointBlobWrites {
		retryIDs = append(retryIDs, requestID)
	}
	stream.mu.Unlock()
	if len(retryIDs) != 1 {
		t.Fatalf("re-dispatched writes = %d, want 1", len(retryIDs))
	}
	if retryIDs[0] == lateID {
		t.Fatal("re-dispatched Blob reused the timed-out request id")
	}
	acknowledgeCheckpointBlobID(t, service, stream, retryIDs[0])
	checkpoints := 0
	for _, event := range readCheckpointTestEvents(t, service, stream) {
		if event.Message.GetConversationCheckpointUpdate() != nil {
			checkpoints++
		}
	}
	if checkpoints != 1 {
		t.Fatalf("checkpoints after recovery = %d, want 1", checkpoints)
	}
}

func acknowledgeCheckpointBlobID(t *testing.T, service *Service, stream *ActiveStream, requestID uint32) {
	t.Helper()
	if err := service.handleCheckpointBlobResult(stream, &agentv1.KvClientMessage{
		Id: requestID,
		Message: &agentv1.KvClientMessage_SetBlobResult{
			SetBlobResult: &agentv1.SetBlobResult{},
		},
	}); err != nil {
		t.Fatalf("handleCheckpointBlobResult(%d) error = %v", requestID, err)
	}
}

func assertNoCheckpointUpdate(t *testing.T, service *Service, stream *ActiveStream, phase string) {
	t.Helper()
	for _, event := range readCheckpointTestEvents(t, service, stream) {
		if event.Message.GetConversationCheckpointUpdate() != nil {
			t.Fatalf("checkpoint published before blob sync completed (%s)", phase)
		}
	}
}
