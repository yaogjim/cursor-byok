package runtimecore

import (
	"errors"
	"math"
	"sync"
	"testing"
)

func TestMessageIDAllocatorStartsAtOneAndIncreases(t *testing.T) {
	var allocator MessageIDAllocator
	for want := uint32(1); want <= 5; want++ {
		got, err := allocator.Next()
		if err != nil || got != want {
			t.Fatalf("Next() = (%d, %v), want (%d, nil)", got, err, want)
		}
	}
	if allocator.Last() != 5 {
		t.Fatalf("Last() = %d, want 5", allocator.Last())
	}
}

// 接近上限时：最后一个编号是 MaxUint32，随后显式失败；不回绕到 0 或 1，水位保持不变。
func TestMessageIDAllocatorExhaustsWithoutWrapping(t *testing.T) {
	var allocator MessageIDAllocator
	allocator.Seed(math.MaxUint32 - 2)
	for _, want := range []uint32{math.MaxUint32 - 1, math.MaxUint32} {
		got, err := allocator.Next()
		if err != nil || got != want {
			t.Fatalf("Next() = (%d, %v), want (%d, nil)", got, err, want)
		}
	}
	for i := 0; i < 3; i++ {
		got, err := allocator.Next()
		if !errors.Is(err, ErrMessageIDExhausted) || got != 0 {
			t.Fatalf("Next() after exhaustion = (%d, %v), want (0, ErrMessageIDExhausted)", got, err)
		}
	}
	if allocator.Last() != math.MaxUint32 {
		t.Fatalf("Last() = %d, want %d (exhaustion must not move the watermark)", allocator.Last(), uint32(math.MaxUint32))
	}
}

func TestMessageIDAllocatorSeedNeverMovesBackwards(t *testing.T) {
	var allocator MessageIDAllocator
	allocator.Seed(100)
	allocator.Seed(10)
	got, err := allocator.Next()
	if err != nil || got != 101 {
		t.Fatalf("Next() after lower Seed = (%d, %v), want (101, nil)", got, err)
	}
}

func TestMessageIDAllocatorConcurrentUniqueNonZero(t *testing.T) {
	var allocator MessageIDAllocator
	const workers, perWorker = 16, 500
	results := make(chan uint32, workers*perWorker)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				id, err := allocator.Next()
				if err != nil {
					t.Errorf("Next() error = %v", err)
					return
				}
				results <- id
			}
		}()
	}
	wg.Wait()
	close(results)
	seen := make(map[uint32]struct{}, workers*perWorker)
	for id := range results {
		if id == 0 {
			t.Fatal("allocated id 0")
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate id %d", id)
		}
		seen[id] = struct{}{}
	}
	if len(seen) != workers*perWorker {
		t.Fatalf("unique ids = %d, want %d", len(seen), workers*perWorker)
	}
}

func TestMessageIDAllocatorNilReceiverFails(t *testing.T) {
	var allocator *MessageIDAllocator
	if _, err := allocator.Next(); err == nil {
		t.Fatal("nil allocator must fail instead of returning an id")
	}
}
