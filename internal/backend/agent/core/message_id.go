package runtimecore

import (
	"errors"
	"math"
	"sync/atomic"
)

// ErrMessageIDExhausted 表示桥消息编号已经分配到 uint32 上限。
//
// 编号一旦耗尽就显式失败，不回绕：回绕后的新编号会与仍在途或已退役的旧编号重合，
// 而协议里的部分控制消息只有数字编号，接收端无法区分两份数字相同的回执。
var ErrMessageIDExhausted = errors.New("bridge message id space exhausted")

// MessageIDAllocator 为桥消息分配严格递增、非零、永不回绕的 uint32 编号。
//
// 内部使用 uint64 记录“已分配的最大编号”，输出始终落在 [1, math.MaxUint32]。
// 零值可直接使用，首个编号为 1；并发安全。
type MessageIDAllocator struct {
	last atomic.Uint64
}

// Next 分配下一个编号；耗尽时返回 ErrMessageIDExhausted，且不改变内部状态。
func (allocator *MessageIDAllocator) Next() (uint32, error) {
	if allocator == nil {
		return 0, errors.New("message id allocator is nil")
	}
	for {
		current := allocator.last.Load()
		if current >= math.MaxUint32 {
			return 0, ErrMessageIDExhausted
		}
		if allocator.last.CompareAndSwap(current, current+1) {
			return uint32(current + 1), nil
		}
	}
}

// Seed 把“已分配的最大编号”设为 last，使下一个编号为 last+1。
//
// 仅用于测试接近上限的行为或从已知水位恢复；不会让水位倒退，避免重新发出已用编号。
func (allocator *MessageIDAllocator) Seed(last uint32) {
	if allocator == nil {
		return
	}
	for {
		current := allocator.last.Load()
		if uint64(last) <= current {
			return
		}
		if allocator.last.CompareAndSwap(current, uint64(last)) {
			return
		}
	}
}

// Last 返回已分配的最大编号；尚未分配时为 0。
func (allocator *MessageIDAllocator) Last() uint32 {
	if allocator == nil {
		return 0
	}
	return uint32(allocator.last.Load())
}
