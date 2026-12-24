package inference

import (
	"container/list"
	"context"
	"sync"
)

// SessionSlotPool pins each active SessionID to a dedicated llama.cpp KV-cache slot index [0..slots-1] with LRU
// eviction, and optionally enforces a concurrency semaphore across all backends.
type SessionSlotPool struct {
	mu      sync.Mutex
	slots   int
	order   *list.List // *slotEntry, most recently used at front
	byKey   map[string]*list.Element
	nextNew int

	sem chan struct{}
}

type slotEntry struct {
	session string
	slotID  int
}

// NewSessionSlotPool builds a pool with slotCount KV slots (0 disables slot pinning) and maxConcurrent in-flight
// requests (0 means unlimited).
func NewSessionSlotPool(slotCount, maxConcurrent int) *SessionSlotPool {
	var sem chan struct{}
	if maxConcurrent > 0 {
		sem = make(chan struct{}, maxConcurrent)
	}
	return &SessionSlotPool{
		slots: slotCount,
		order: list.New(),
		byKey: map[string]*list.Element{},
		sem:   sem,
	}
}

// Acquire waits for a concurrency slot (if configured) and returns a release function.
func (p *SessionSlotPool) Acquire(ctx context.Context) (func(), error) {
	if p == nil || p.sem == nil {
		return func() {}, nil
	}
	select {
	case p.sem <- struct{}{}:
		return func() { <-p.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// SlotFor returns the pinned slot index for sessionID, or -1 if slot pinning is disabled or sessionID is empty.
// Existing sessions keep their slot; new sessions take a free slot or evict the least-recently-used session's slot.
func (p *SessionSlotPool) SlotFor(sessionID string) int {
	if p == nil || p.slots <= 0 || sessionID == "" {
		return -1
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if el, ok := p.byKey[sessionID]; ok {
		p.order.MoveToFront(el)
		return el.Value.(*slotEntry).slotID
	}
	var assigned int
	if p.nextNew < p.slots {
		assigned = p.nextNew
		p.nextNew++
	} else {
		oldest := p.order.Back()
		old := oldest.Value.(*slotEntry)
		assigned = old.slotID
		delete(p.byKey, old.session)
		p.order.Remove(oldest)
	}
	el := p.order.PushFront(&slotEntry{session: sessionID, slotID: assigned})
	p.byKey[sessionID] = el
	return assigned
}
