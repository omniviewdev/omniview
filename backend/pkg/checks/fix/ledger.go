package fix

import (
	"sync"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// maxRuns is how many findings can have a run under way at once.
const maxRuns = 64

// ledger holds the findings that have a run under way. It is in memory: a restart forgets them, with the findings.
type ledger struct {
	mu   sync.Mutex
	runs map[Finding]struct{}
}

func (l *ledger) held(f Finding) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, held := l.runs[f]
	return held
}

// reserve holds the finding for one run, and returns what gives it back, once.
func (l *ledger) reserve(f Finding) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, held := l.runs[f]; held {
		return nil, resourcev2.NewError("CONFLICT", "A run of this finding is under way.")
	}
	if len(l.runs) >= maxRuns {
		return nil, resourcev2.NewError("RESOURCE_EXHAUSTED", "Too many fixes are under way.")
	}
	if l.runs == nil {
		l.runs = make(map[Finding]struct{})
	}
	l.runs[f] = struct{}{}
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.runs, f)
	}), nil
}
