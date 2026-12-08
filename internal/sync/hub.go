// Package sync keeps the SQLite cache in step with Jira: board hydration and
// delta polling, the optimistic write-behind queue with rollback, and the SSE
// hub that fans events out to browsers.
package sync

import (
	"encoding/json"
	gosync "sync"
)

// Event is a named, pre-encoded SSE message.
type Event struct {
	Name string
	Data []byte
}

type topic struct {
	site  string
	board int
}

// Subscriber receives events for one (site, board). C is closed when the hub
// drops a client that cannot keep up or the hub shuts down; the browser then
// reconnects and rehydrates.
type Subscriber struct {
	C  chan Event
	t  topic
	ok bool
}

type Hub struct {
	mu     gosync.Mutex
	subs   map[topic]map[*Subscriber]struct{}
	closed bool
	buffer int
}

func NewHub() *Hub { return &Hub{subs: map[topic]map[*Subscriber]struct{}{}, buffer: 256} }

// Subscribe registers a subscriber; call the returned func to unsubscribe.
func (h *Hub) Subscribe(siteID string, boardID int) (*Subscriber, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := &Subscriber{C: make(chan Event, h.buffer), t: topic{siteID, boardID}, ok: true}
	if h.closed {
		close(s.C)
		s.ok = false
		return s, func() {}
	}
	if h.subs[s.t] == nil {
		h.subs[s.t] = map[*Subscriber]struct{}{}
	}
	h.subs[s.t][s] = struct{}{}
	return s, func() { h.remove(s) }
}

// remove must not be called with mu held.
func (h *Hub) remove(s *Subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dropLocked(s)
}

func (h *Hub) dropLocked(s *Subscriber) {
	if !s.ok {
		return
	}
	s.ok = false
	close(s.C)
	if set := h.subs[s.t]; set != nil {
		delete(set, s)
		if len(set) == 0 {
			delete(h.subs, s.t)
		}
	}
}

// Publish encodes v once and delivers it without blocking.
func (h *Hub) Publish(siteID string, boardID int, name string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	ev := Event{Name: name, Data: data}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[topic{siteID, boardID}] {
		select {
		case s.C <- ev:
		default:
			h.dropLocked(s)
		}
	}
}

// Count returns the number of subscribers on a board.
func (h *Hub) Count(siteID string, boardID int) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs[topic{siteID, boardID}])
}

// Close disconnects every subscriber (used on server shutdown).
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, set := range h.subs {
		for s := range set {
			h.dropLocked(s)
		}
	}
}
