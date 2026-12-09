package api

import (
	"encoding/json"
	"sync"
	"sync/atomic"
)

// EventMessage is broadcast over /ws/events.
type EventMessage struct {
	Type    string `json:"type"`
	Payload any    `json:"payload"`
}

// EventHub fans out backend events to connected /ws/events WebSocket clients.
type EventHub struct {
	mu      sync.RWMutex
	clients map[uint64]chan []byte
	nextID  atomic.Uint64
}

// NewEventHub creates a new global event hub.
func NewEventHub() *EventHub {
	return &EventHub{
		clients: make(map[uint64]chan []byte),
	}
}

// Subscribe registers a listener channel and returns an unsubscribe function.
func (h *EventHub) Subscribe() (<-chan []byte, func()) {
	id := h.nextID.Add(1)
	ch := make(chan []byte, 64)
	h.mu.Lock()
	h.clients[id] = ch
	h.mu.Unlock()

	cancel := func() {
		h.mu.Lock()
		if c, ok := h.clients[id]; ok {
			delete(h.clients, id)
			close(c)
		}
		h.mu.Unlock()
	}
	return ch, cancel
}

// Publish serializes and sends an event to all subscribers without blocking.
func (h *EventHub) Publish(eventType string, payload any) {
	data, err := json.Marshal(EventMessage{
		Type:    eventType,
		Payload: payload,
	})
	if err != nil {
		return
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, ch := range h.clients {
		select {
		case ch <- data:
		default:
			// Drop oldest if client is slow
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- data:
			default:
			}
		}
	}
}
