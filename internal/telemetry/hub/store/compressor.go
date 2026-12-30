package store

import (
	"context"
	"errors"
	"sync"
)

// compressor gzips closed segments on its own goroutine, so rotation never
// waits for compression.
type compressor struct {
	s       *Store
	mu      sync.Mutex
	pending []string
	notify  chan struct{}
	ctx     context.Context //nolint:containedctx // Cancelled by Store.Close to stop the goroutine.
	cancel  context.CancelFunc
	done    chan struct{}
}

func (c *compressor) init(s *Store) {
	c.s = s
	c.notify = make(chan struct{}, 1)
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.done = make(chan struct{})
}

func (c *compressor) add(path string) {
	c.mu.Lock()
	c.pending = append(c.pending, path)
	c.mu.Unlock()
	select {
	case c.notify <- struct{}{}:
	default:
	}
}

func (c *compressor) next() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.pending) == 0 {
		return "", false
	}
	p := c.pending[0]
	c.pending = c.pending[1:]
	return p, true
}

func (c *compressor) stop() { c.cancel() }

func (c *compressor) run() {
	defer close(c.done)
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.notify:
		}
		for path, ok := c.next(); ok; path, ok = c.next() {
			err := compressSegment(c.ctx, path, &c.s.fsMu)
			switch {
			case errors.Is(err, errStopped):
				return
			case err != nil:
				c.s.fail(err)
			default:
				c.s.count(func(st *Stats) { st.Compressed++ })
			}
		}
	}
}
