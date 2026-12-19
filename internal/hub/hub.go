package hub

import (
	"encoding/json"
	"sync"

	"wslbridge/internal/msg"
)

const ringCap = 400

// Hub keeps the latest snapshot and fans messages out between one node and any phones.
type Hub struct {
	mu      sync.Mutex
	snapRaw []byte
	events  map[string][]msg.Event
	more    map[string]bool
	toNode  func([]byte)
	phones  map[chan []byte]*phoneBox
}

func New() *Hub {
	return &Hub{events: map[string][]msg.Event{}, more: map[string]bool{}, phones: map[chan []byte]*phoneBox{}}
}

func (h *Hub) SetNode(send func([]byte)) {
	h.mu.Lock()
	h.toNode = send
	online := send != nil
	phones := h.phoneBoxesLocked()
	h.mu.Unlock()
	h.pushPresence(phones, online)
}

// NodeOnline reports whether a terminal is attached to the relay.
func (h *Hub) NodeOnline() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.toNode != nil
}

func (h *Hub) AddPhone(send chan []byte) {
	box := newPhoneBox()
	h.mu.Lock()
	h.phones[send] = box
	snap := h.snapshotLocked()
	h.mu.Unlock()
	go box.pump(send)
	h.mu.Lock()
	online := h.toNode != nil
	h.mu.Unlock()
	box.push(presenceJSON(online), true)
	if len(snap) > 0 {
		box.push(snap, false)
	}
}

func (h *Hub) RemovePhone(send chan []byte) {
	h.mu.Lock()
	box := h.phones[send]
	delete(h.phones, send)
	h.mu.Unlock()
	if box != nil {
		box.stop()
	}
}

func (h *Hub) FromNode(b []byte) {
	var env msg.Envelope
	if json.Unmarshal(b, &env) != nil {
		return
	}
	h.mu.Lock()
	switch env.Type {
	case "snapshot":
		h.snapRaw = append([]byte(nil), b...)
	case "event":
		if env.Event != nil {
			h.appendLocked(env.Event.SessionID, *env.Event)
		}
	case "history":
		if env.SessionID != "" && env.Before == "" {
			h.events[env.SessionID] = append([]msg.Event(nil), env.Events...)
			h.more[env.SessionID] = env.HasMore
		}
	}
	phones := h.phoneBoxesLocked()
	h.mu.Unlock()
	important := env.Type != "snapshot"
	for _, box := range phones {
		box.push(b, important)
	}
}

func (h *Hub) FromPhone(b []byte, reply func([]byte)) {
	var env msg.Envelope
	if json.Unmarshal(b, &env) != nil {
		return
	}
	h.mu.Lock()
	if env.Type == "hello" || env.Type == "refresh" {
		snap := h.snapshotLocked()
		h.mu.Unlock()
		if len(snap) > 0 && reply != nil {
			reply(snap)
		}
		h.forward(b)
		return
	}
	if env.Type == "watch" && env.SessionID != "" {
		var cached []msg.Event
		var hasMore bool
		if env.Before == "" {
			cached = append([]msg.Event(nil), h.events[env.SessionID]...)
			hasMore = h.more[env.SessionID]
		}
		h.mu.Unlock()
		if reply != nil && len(cached) > 0 {
			raw, _ := json.Marshal(msg.Envelope{Type: "history", SessionID: env.SessionID, Events: cached, HasMore: hasMore})
			reply(raw)
		}
		h.forward(b)
		return
	}
	h.mu.Unlock()
	h.forward(b)
}

func (h *Hub) forward(b []byte) {
	h.mu.Lock()
	send := h.toNode
	h.mu.Unlock()
	if send != nil {
		send(b)
	}
}

func (h *Hub) snapshotLocked() []byte {
	return h.snapRaw
}

func (h *Hub) pushPresence(phones []*phoneBox, online bool) {
	raw := presenceJSON(online)
	for _, box := range phones {
		box.push(raw, true)
	}
}

func presenceJSON(online bool) []byte {
	raw, _ := json.Marshal(struct {
		Type string `json:"type"`
		Node bool   `json:"node"`
	}{Type: "presence", Node: online})
	return raw
}

func (h *Hub) appendLocked(id string, ev msg.Event) {
	list := append(h.events[id], ev)
	if len(list) > ringCap {
		list = list[len(list)-ringCap:]
	}
	h.events[id] = list
}

func (h *Hub) phoneBoxesLocked() []*phoneBox {
	out := make([]*phoneBox, 0, len(h.phones))
	for _, box := range h.phones {
		out = append(out, box)
	}
	return out
}

// phoneBox keeps the newest snapshot and a queue of history, events, and results.
// A snapshot must not sit in front of the transcript the phone just asked for.
type phoneBox struct {
	mu   sync.Mutex
	snap []byte
	q    [][]byte
	wake chan struct{}
	done chan struct{}
	once sync.Once
}

func newPhoneBox() *phoneBox {
	return &phoneBox{wake: make(chan struct{}, 1), done: make(chan struct{})}
}

func (p *phoneBox) push(b []byte, important bool) {
	if len(b) == 0 {
		return
	}
	p.mu.Lock()
	if important {
		if len(p.q) >= 4000 {
			p.q = append([][]byte(nil), p.q[len(p.q)-2000:]...)
		}
		p.q = append(p.q, append([]byte(nil), b...))
	} else {
		p.snap = append([]byte(nil), b...)
	}
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *phoneBox) pop() ([]byte, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.q) > 0 {
		b := p.q[0]
		p.q = p.q[1:]
		return b, true
	}
	if p.snap != nil {
		b := p.snap
		p.snap = nil
		return b, true
	}
	return nil, false
}

func (p *phoneBox) pump(out chan []byte) {
	for {
		select {
		case <-p.done:
			return
		case <-p.wake:
		}
		for {
			b, ok := p.pop()
			if !ok {
				break
			}
			select {
			case out <- b:
			case <-p.done:
				return
			}
		}
	}
}

func (p *phoneBox) stop() {
	p.once.Do(func() { close(p.done) })
}
