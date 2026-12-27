package desktop

import (
	"encoding/json"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/problems/query"
)

// maxLists bounds the open lists whose rows are remembered: the ones asked for last.
const maxLists = 16

// lists remembers for each open list of a window which rows it has had (query.Shown).
type lists struct {
	mu   sync.Mutex
	held []openList
}

// openList is one list of one window: what it asks for, as of the revision of its first answer.
type openList struct {
	scope *invocation.Scope
	asked string
	asOf  uint64
	shown *query.Shown
}

// drop forgets the lists of a window that is gone.
func (l *lists) drop(scope *invocation.Scope) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.held = slices.DeleteFunc(l.held, func(one openList) bool { return one.scope == scope })
}

// of is the memory of the list that a request is a read of, or nil for a first read, which needs none.
func (l *lists) of(scope *invocation.Scope, in *searchRequest) *query.Shown {
	if in.AsOf == 0 {
		return nil
	}
	// Texts and a list of texts always encode.
	encoded, _ := json.Marshal([]any{in.Query, in.Scope, in.ChecksOf}) //nolint:errchkjson // See above.
	asked := openList{scope: scope, asked: string(encoded), asOf: in.AsOf, shown: nil}
	l.mu.Lock()
	defer l.mu.Unlock()
	at := slices.IndexFunc(l.held, func(one openList) bool {
		return one.scope == asked.scope && one.asOf == asked.asOf && one.asked == asked.asked
	})
	if at >= 0 {
		asked = l.held[at]
		l.held = slices.Delete(l.held, at, at+1)
	} else {
		asked.shown = &query.Shown{}
		if len(l.held) == maxLists {
			l.held = slices.Delete(l.held, 0, 1)
		}
	}
	l.held = append(l.held, asked)
	return asked.shown
}
