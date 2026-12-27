package checks

import (
	"encoding/json"
	"errors"
	"fmt"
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
// of, ordered by type, check id and name. It leaves out what no evaluation would ask: a quarantined check, a type whose
// facts refuse the check, a type with sensitive objects for a check whose target is a pattern, and a binding that cannot
// be read whatever the subject is. It is worked out when asked, and waits for no evaluation. It is nil for a connection
// the engine does not watch, and once the engine is closed.
func (e *Engine) Reads(connection string) []Read {
	e.mu.Lock()
	c := e.conns[connection]
	closed := e.closed
	e.mu.Unlock()
	if c == nil || closed {
		return nil
	}
	var reads []Read
	for _, ts := range c.typeStates() {
		facts, sensitive := ts.declared.Load(), ts.sensitive.Load()
		for _, run := range c.runsFor(ts.typ) {
			if !run.binds || run.retired.Load() || run.quarantined.Load() ||
				(sensitive && !run.names(ts.typ)) || run.refusedBy(facts) || c.lentTo(run.fc.Plugin, ts.typ) {
				continue
			}
			for _, read := range run.c.Reads(run.params) {
				// What only links findings is no part of a verdict: the linker reads it.
				if read.Reason == "" && !read.LinkOnly {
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

// announce tells the port of the bindings of a type that it has not heard of as it is: one that is first seen, one whose
// objects turned out to be sensitive, one whose facts changed. It is called with no lock that an evaluation takes.
func (e *Engine) announce(c *connState, ts *typeState) {
	if !ts.told.Swap(true) {
		e.changed(c.conn.ID)
	}
}

// changed tells the port of the bindings that what Reads of a connection gives may have changed. It is called with no
// lock that an evaluation takes.
func (e *Engine) changed(connection string) {
	if e.ports.Bindings != nil {
		e.ports.Bindings.Changed(connection)
	}
}

// The refusals of ValidateParams. They name no param and hold no value: both are text of a pack or of a person.
var (
	errNoCheck       = errors.New("no check of this id is loaded")
	errWindowTooLong = fmt.Errorf("a window looks back further than a binding may: at most %s", check.MaxWindow)
	errWindow        = errors.New("a window is not a duration above zero")
)

// ValidateParams says why params must not be saved for a check: they do not satisfy the declaration of the check as it is
// loaded, or they leave a binding without a window it can be read with. Who saves a person's params asks it first. The
// engine takes what it is given all the same, and keeps what it had for params it cannot take.
func (e *Engine) ValidateParams(checkID string, params map[string]json.RawMessage) error {
	ck := e.lib.find(checkID)
	if ck == nil {
		return errNoCheck
	}
	bound, err := ck.BindParams(params)
	if err != nil {
		return err
	}
	for _, read := range ck.Reads(bound) {
		if read.Reason == check.ReasonOverBudget {
			return errWindowTooLong
		}
		if read.Reason != "" {
			return errWindow
		}
	}
	return nil
}
