package pty

import "sync"

const DefaultRingBufferSize = 256 * 1024

// RingBuffer stores the most recent N bytes of terminal output.
type RingBuffer struct {
	mu   sync.RWMutex
	buf  []byte
	size int
	pos  int
	full bool
}

// NewRingBuffer creates a fixed-capacity ring buffer.
func NewRingBuffer(capacity int) *RingBuffer {
	if capacity <= 0 {
		capacity = DefaultRingBufferSize
	}
	return &RingBuffer{
		buf:  make([]byte, capacity),
		size: capacity,
	}
}

// Write appends data into the ring buffer, overwriting oldest bytes if full.
func (r *RingBuffer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(p) >= r.size {
		copy(r.buf, p[len(p)-r.size:])
		r.pos = 0
		r.full = true
		return len(p), nil
	}

	first := r.size - r.pos
	if first >= len(p) {
		copy(r.buf[r.pos:], p)
		r.pos += len(p)
		if r.pos == r.size {
			r.pos = 0
			r.full = true
		}
		return len(p), nil
	}

	copy(r.buf[r.pos:], p[:first])
	rem := len(p) - first
	copy(r.buf[0:], p[first:])
	r.pos = rem
	r.full = true
	return len(p), nil
}

// Bytes returns a chronological copy of all buffered bytes.
func (r *RingBuffer) Bytes() []byte {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if !r.full {
		out := make([]byte, r.pos)
		copy(out, r.buf[:r.pos])
		return out
	}
	out := make([]byte, r.size)
	n := copy(out, r.buf[r.pos:])
	copy(out[n:], r.buf[:r.pos])
	return out
}

// Tail returns up to the last n bytes stored in the buffer.
func (r *RingBuffer) Tail(n int) []byte {
	all := r.Bytes()
	if n <= 0 || len(all) <= n {
		return all
	}
	return all[len(all)-n:]
}
