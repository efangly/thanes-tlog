// Package eventbus is an in-memory fan-out used for SSE.
package eventbus

import (
	"sync"

	"foam/internal/port"
)

type Bus struct {
	mu   sync.RWMutex
	next int
	subs map[int]sub
}

type sub struct {
	ch     chan port.Event
	filter func(port.Event) bool
}

var _ port.EventBus = (*Bus)(nil)

func New() *Bus { return &Bus{subs: map[int]sub{}} }

// Publish never blocks: a slow subscriber (64-event buffer) loses events.
func (b *Bus) Publish(e port.Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, s := range b.subs {
		if s.filter != nil && !s.filter(e) {
			continue
		}
		select {
		case s.ch <- e:
		default:
		}
	}
}

func (b *Bus) Subscribe(filter func(port.Event) bool) (<-chan port.Event, func()) {
	b.mu.Lock()
	id := b.next
	b.next++
	s := sub{ch: make(chan port.Event, 64), filter: filter}
	b.subs[id] = s
	b.mu.Unlock()
	return s.ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(s.ch)
		}
		b.mu.Unlock()
	}
}
