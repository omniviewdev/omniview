// Package sources says, in the list of problems, what the host itself knows is wrong: connections that failed, the
// alerts of plugins, the problems of plugins linked from a checkout, and the runs of actions that failed or are stalled.
// The words of the first three are those of the window's functions that it takes the place of, held by one corpus that
// both read (testdata/conditions.json).
package sources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

// quiet is how long a source waits after a change before it reads, so that a burst of changes is one read.
const quiet = 100 * time.Millisecond

// maxKeyBytes bounds the key of a row that is made of ids: a longer one is told apart by its digest, so that its row
// is still listed.
const maxKeyBytes = 512

// warningWord is how a plugin and a tool write the lesser severity.
const warningWord = "warning"

// Registry is the list a source publishes into.
type Registry interface {
	Publish(source problems.Source, records []problems.Record, gone []string)
	Keys(source problems.Source) []string
	Unproven(source problems.Source, keys []string)
	Watching(plugin, connection string, missing problems.Why, asked time.Time)
	Link(source problems.Source, links []problems.Link, unread map[string]int)
}

// runner reads what one source says on its own goroutine, one read at a time and under no lock, each time it was told
// of a change.
type runner struct {
	dirty  chan struct{}
	ctx    context.Context //nolint:containedctx // The lifetime of the source, which close ends.
	cancel context.CancelFunc

	mu     sync.Mutex
	closed bool
}

func newRunner() *runner {
	ctx, cancel := context.WithCancel(context.Background())
	return &runner{dirty: make(chan struct{}, 1), ctx: ctx, cancel: cancel, mu: sync.Mutex{}, closed: false}
}

// serve reads now and after each change, until close. The source holds the runner before it is called, as a read
// publishes through it.
func (r *runner) serve(read func(context.Context)) {
	r.changed()
	go func() {
		for {
			select {
			case <-r.ctx.Done():
				return
			case <-r.dirty:
				select {
				case <-r.ctx.Done():
					return
				case <-time.After(quiet):
				}
				// What was asked during the pause is this read.
				select {
				case <-r.dirty:
				default:
				}
				read(r.ctx)
			}
		}
	}()
}

// changed asks for one more read. It does not block, and many asked while one runs are one.
func (r *runner) changed() {
	select {
	case r.dirty <- struct{}{}:
	default:
	}
}

// publish replaces what a source says with records, unless the runner is closed. A record the list holds that is among
// neither the records nor those that cool is gone at once. One that cools is proven where the source saw it to be well,
// and only such a one is listed as resolved.
func (r *runner) publish(
	list Registry, source problems.Source, records []problems.Record, cools func(key string) (cooling, proven bool),
) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	said := make(map[string]bool, len(records))
	for i := range records {
		said[records[i].Key] = true
	}
	var gone, unproven []string
	for _, key := range list.Keys(source) {
		if said[key] {
			continue
		}
		switch cooling, proven := cools(key); {
		case !cooling:
			gone = append(gone, key)
		case !proven:
			unproven = append(unproven, key)
		}
	}
	list.Publish(source, records, gone)
	list.Unproven(source, unproven)
}

// close ends the runner. It does not wait for a read that is under way: what it answers is not published.
func (r *runner) close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.cancel()
}

// sourceOf is the one instance of a source of the host.
func sourceOf(name string) problems.Source {
	return problems.Source{Name: name, Plugin: "", Connection: "", Window: ""}
}

// keyOf is the key of a row of a kind that is told apart by ids.
func keyOf(kind, ids string) string {
	if len(ids) > maxKeyBytes {
		sum := sha256.Sum256([]byte(ids))
		ids = hex.EncodeToString(sum[:])
	}
	return kind + ":" + ids
}

// clean is a text of a plugin as a row draws it: one line.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, text)
}
