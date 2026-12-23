package checks

import (
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// Read is what a running check asks of the Bindings for the subjects of one type of one connection.
type Read struct {
	// Check is the id of the check.
	Check string
	// Type is the type of the subjects.
	Type string
	// Name is the name of the binding.
	Name string
	// Binding is the declaration. It is the check's own: a caller does not change it.
	Binding check.Binding
	// Window is the window of the binding with a param read for its value, and zero for a binding with no window.
	Window time.Duration
}

// Reads returns what the checks that run on a connection ask of the Bindings, for each type the engine has seen objects
// of, ordered by type, check id and name. It leaves out a quarantined check and a binding that cannot be read whatever
// the subject is. It is worked out when asked, and waits for no evaluation. It is nil for a connection the engine does
// not watch.
func (e *Engine) Reads(connection string) []Read {
	e.mu.Lock()
	c := e.conns[connection]
	e.mu.Unlock()
	if c == nil {
		return nil
	}
	var reads []Read
	for _, ts := range c.typeStates() {
		for _, run := range c.runsFor(ts.typ) {
			if run.retired.Load() || run.quarantined.Load() {
				continue
			}
			for _, read := range run.c.Reads(run.params) {
				if read.Reason == "" {
					reads = append(reads, Read{
						Check: run.fc.ID, Type: ts.typ, Name: read.Name, Binding: read.Binding, Window: read.Window,
					})
				}
			}
		}
	}
	return reads
}

// Rejudge judges the objects of a connection again with checks, because what the Bindings answer for them changed. A
// check that does not run on the connection is left out. It returns at once: the objects are judged as background work,
// after those that changed, and Flush waits for it.
func (e *Engine) Rejudge(connection string, checkIDs []string) {
	e.mu.Lock()
	c := e.conns[connection]
	e.mu.Unlock()
	if c == nil {
		return
	}
	var runs []*checkRun
	for _, id := range checkIDs {
		if run := c.run(id); run != nil && !run.quarantined.Load() {
			runs = append(runs, run)
		}
	}
	e.scanRuns(c, runs...)
}

// changed tells the port of the bindings that what Reads of a connection gives may have changed. It is called with no
// lock that an evaluation takes.
func (e *Engine) changed(connection string) {
	if e.ports.Bindings != nil {
		e.ports.Bindings.Changed(connection)
	}
}
