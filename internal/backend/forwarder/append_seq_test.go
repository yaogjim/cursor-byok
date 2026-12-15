package forwarder

import (
	"context"
	"errors"
	"testing"
	"time"
)

// appendRejected 判断判定结果是否拒绝执行：stale 与 duplicate 都不允许派发。
func appendRejected(disposition appendSequenceDisposition) bool {
	return disposition == appendSequenceStale || disposition == appendSequenceDuplicate
}

func TestAppendSequenceTrackerOrderedAcquire(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()

	ticket1, disposition, err := tracker.Acquire(ctx, "req-1", 1, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("seq 1: disposition=%s err=%v", disposition, err)
	}
	ticket1.Release()

	ticket2, disposition, err := tracker.Acquire(ctx, "req-1", 2, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("seq 2: disposition=%s err=%v", disposition, err)
	}
	ticket2.Release()
}

func TestAppendSequenceTrackerRestartFromOne(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()

	for seq := int64(1); seq <= 5; seq++ {
		ticket, disposition, err := tracker.Acquire(ctx, "req-restart", seq, appendSequenceIdentity{})
		if err != nil || appendRejected(disposition) {
			t.Fatalf("seq %d: disposition=%s err=%v", seq, disposition, err)
		}
		ticket.Release()
	}

	// Same request_id, Cursor restarts append_seqno from 1 for a new turn.
	ticket, disposition, err := tracker.Acquire(ctx, "req-restart", 1, appendSequenceIdentity{})
	if err != nil {
		t.Fatalf("restart seq 1 err=%v", err)
	}
	if disposition != appendSequenceRestarted {
		t.Fatalf("append_seqno=1 after progress: disposition=%s, want restarted", disposition)
	}
	ticket.Release()

	ticket2, disposition, err := tracker.Acquire(ctx, "req-restart", 2, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("post-restart seq 2: disposition=%s err=%v", disposition, err)
	}
	ticket2.Release()
}

func TestAppendSequenceTrackerMidGapStillStale(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx := context.Background()

	for seq := int64(1); seq <= 3; seq++ {
		ticket, disposition, err := tracker.Acquire(ctx, "req-gap", seq, appendSequenceIdentity{})
		if err != nil || appendRejected(disposition) {
			t.Fatalf("seq %d: disposition=%s err=%v", seq, disposition, err)
		}
		ticket.Release()
	}

	_, disposition, err := tracker.Acquire(ctx, "req-gap", 2, appendSequenceIdentity{})
	if err != nil {
		t.Fatalf("gap retransmit err=%v", err)
	}
	if disposition != appendSequenceStale {
		t.Fatalf("mid-sequence retransmit below next (but not 1): disposition=%s, want stale", disposition)
	}
}

func TestAppendSequenceTrackerWaitsForInOrder(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	ticket1, disposition, err := tracker.Acquire(ctx, "req-wait", 1, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("seq 1: disposition=%s err=%v", disposition, err)
	}

	done := make(chan error, 1)
	go func() {
		ticket2, disposition, err := tracker.Acquire(ctx, "req-wait", 2, appendSequenceIdentity{})
		if err != nil {
			done <- err
			return
		}
		if appendRejected(disposition) {
			done <- errors.New("seq 2 unexpectedly rejected")
			return
		}
		ticket2.Release()
		done <- nil
	}()

	time.Sleep(50 * time.Millisecond)
	ticket1.Release()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("waiting seq 2 failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for ordered seq 2")
	}
}

func TestAppendSequenceTrackerRestartWaitsUntilIdle(t *testing.T) {
	tracker := newAppendSequenceTracker()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Advance to next=3.
	for seq := int64(1); seq <= 2; seq++ {
		ticket, disposition, err := tracker.Acquire(ctx, "req-idle", seq, appendSequenceIdentity{})
		if err != nil || appendRejected(disposition) {
			t.Fatalf("seq %d: disposition=%s err=%v", seq, disposition, err)
		}
		ticket.Release()
	}

	// Hold seq 3 so a concurrent restart must wait.
	hold, disposition, err := tracker.Acquire(ctx, "req-idle", 3, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("seq 3 hold: disposition=%s err=%v", disposition, err)
	}

	done := make(chan error, 1)
	go func() {
		ticket, disposition, err := tracker.Acquire(ctx, "req-idle", 1, appendSequenceIdentity{})
		if err != nil {
			done <- err
			return
		}
		if appendRejected(disposition) {
			done <- errors.New("restart seq 1 unexpectedly rejected")
			return
		}
		ticket.Release()
		done <- nil
	}()

	time.Sleep(50 * time.Millisecond)
	hold.Release()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("restart while busy failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for restart after idle")
	}

	ticket2, disposition, err := tracker.Acquire(ctx, "req-idle", 2, appendSequenceIdentity{})
	if err != nil || appendRejected(disposition) {
		t.Fatalf("post-restart seq 2: disposition=%s err=%v", disposition, err)
	}
	ticket2.Release()
}
