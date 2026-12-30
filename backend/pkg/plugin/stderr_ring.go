package plugin

import "sync"

// stderrRingSize is how much of a plugin process's raw stderr the host keeps, for the crash report.
const stderrRingSize = 64 << 10

// stderrRing keeps the last stderrRingSize bytes written to it. It is the raw stderr of one plugin process: it stays in memory,
// is read only to complete a crash report (which scrubs what it takes), and is never logged.
type stderrRing struct {
	mu   sync.Mutex
	buf  []byte
	next int  // where the next byte goes
	full bool // the buffer has wrapped
}

func newStderrRing() *stderrRing { return &stderrRing{buf: make([]byte, stderrRingSize)} } //nolint:exhaustruct // the cursor starts at zero

// Write keeps the last bytes of p. It never fails.
func (r *stderrRing) Write(p []byte) (int, error) {
	n := len(p)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(p) >= len(r.buf) {
		copy(r.buf, p[len(p)-len(r.buf):])
		r.next, r.full = 0, true
		return n, nil
	}
	c := copy(r.buf[r.next:], p)
	if c < len(p) {
		copy(r.buf, p[c:])
		r.full = true
	}
	r.next = (r.next + len(p)) % len(r.buf)
	if r.next == 0 && n > 0 {
		r.full = true // the write ended exactly at the end of the buffer
	}
	return n, nil
}

// Tail returns what the ring holds, oldest byte first. Nil-safe.
func (r *stderrRing) Tail() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.full {
		return string(r.buf[:r.next])
	}
	return string(r.buf[r.next:]) + string(r.buf[:r.next])
}
