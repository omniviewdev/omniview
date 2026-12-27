// Package views reads the list of problems for the data plane: it owns the answers of the problems arm of viewdata. An answer is a search of the list, the same one
// that the window service answers for the same words, told again when the list changes.
package views

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/problems/query"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// interval is how long the changes of the list gather before an answer is read again: a read is one pass over the list.
const interval = 250 * time.Millisecond

// Config is what the owner stands on. Every member is required.
type Config struct {
	Registry *problems.Registry
	// Host says what is served now, as for the window service.
	Host desktop.Host
	// Listed are the connections that the host lists, by plugin.
	Listed func() map[string][]string
	// Checks and FollowChecks are those of the window service: the connections the checks read, whether the list may lack what they first find, and a word after
	// each rebuild of the list from the checks, one that adds no row among them.
	Checks       func() ([]desktop.Read, bool)
	FollowChecks func(func()) func()
	// Boundary admits the reader.
	Boundary *invocation.Boundary
}

// Owner is the owner of the answers that the problems arm shares.
type Owner struct{ config Config }

var _ viewdata.ProblemsOwner = (*Owner)(nil)

// New returns the owner over the list.
func New(config Config) *Owner { return &Owner{config: config} }

// Admit asks the host whether the caller of ctx may read the problems of the plugin that the binding is of, or of the host's list.
func (o *Owner) Admit(ctx context.Context, b viewdata.ProblemsBinding) (context.Context, error) {
	target := invocation.Target{Provider: cmp.Or(b.Plugin, ident.HostPlugin), Connection: "", ResourceType: "", Object: "", Action: "", Scope: nil}
	return o.config.Boundary.Admit(ctx, viewdata.OperationOpen, target)
}

// Reader makes what searches for one binding. Only a person and the UI of a plugin hold views: agents read the list by their own tools.
func (o *Owner) Reader(_ context.Context, audience access.Audience, b viewdata.ProblemsBinding) (viewdata.ProblemsReader, error) {
	if audience.Class() != access.ClassPerson && audience.Class() != access.ClassPlugin {
		return nil, resourcev2.NewError("FORBIDDEN", "Problem views are not opened for this caller.")
	}
	return &reader{owner: o, binding: b, mu: sync.Mutex{}, changed: nil, stop: nil}, nil
}

type reader struct {
	owner   *Owner
	binding viewdata.ProblemsBinding

	mu sync.Mutex
	// changed is nil once the follow has stopped, and stop ends the pause during which changes gather, nil while there is none.
	changed func()
	stop    func() bool
}

var _ viewdata.ProblemsReader = (*reader)(nil)

// Read searches the list now.
func (r *reader) Read(context.Context, bool) (viewdata.ProblemsPayload, error) {
	var none viewdata.ProblemsPayload
	asked, err := query.Parse(r.binding.Filter, time.Now(), time.Local)
	if err != nil {
		// Decode read the same words.
		return none, resourcev2.NewError("INVALID_REQUEST", "The search of this data cannot be read.")
	}
	// Before the list is read: a list read first could lack rows that the checks have published by the time they say so.
	reads, checking := r.owner.config.Checks()
	seen := desktop.AccessOf(r.owner.config.Host)
	if plugin := r.binding.Plugin; plugin != "" {
		record, source := seen.Record, seen.Source
		seen = query.Access{
			Record: func(one *problems.Record) bool { return one.Subject.Plugin == plugin && record(one) },
			Source: func(one problems.Source) bool { return one.Plugin == plugin && source(one) },
		}
		checking = false
		for _, read := range reads {
			checking = checking || read.Plugin == plugin && !read.Answered
		}
	}
	found, err := query.Search(r.owner.config.Registry.Snapshot(), seen, asked, "", r.binding.Limit)
	if err != nil {
		return none, resourcev2.NewError("INTERNAL", "The problems could not be searched.")
	}
	out := viewdata.ProblemsPayload{
		Rows: make([]viewdata.ProblemRow, len(found.Rows)), Total: found.Total, Unsure: found.Unsure, LeftOut: found.LeftOut, Checking: checking,
		Unread: r.unread(reads),
	}
	for i, record := range found.Rows {
		out.Rows[i] = rowOf(record)
	}
	return out, nil
}

// unread counts the connections that are not read now, of the binding's plugin or of all: the listed ones that are not connected, those whose checks are off,
// and those that the list has not seen since a time. What no row says may be wrong there.
func (r *reader) unread(reads []desktop.Read) int {
	found := map[problems.Connection]bool{}
	add := func(plugin, connection string) {
		if r.binding.Plugin == "" || plugin == r.binding.Plugin {
			found[problems.Connection{Plugin: plugin, ID: connection}] = true
		}
	}
	for plugin, connections := range r.owner.config.Listed() {
		for _, connection := range connections {
			if !r.owner.config.Host.Connected(plugin, connection) {
				add(plugin, connection)
			}
		}
	}
	for _, read := range reads {
		if read.Off {
			add(read.Plugin, read.Connection)
		}
	}
	// A plugin that stopped lists no connection any more: a gap that lasts says of one that it is not read.
	for one, gaps := range r.owner.config.Registry.Gaps(time.Now()) {
		if gaps[len(gaps)-1].To.IsZero() {
			add(one.Plugin, one.ID)
		}
	}
	return len(found)
}

// rowOf is a row of the window service without what a view is not told: the key and the labels of the source, and what folds and causes say. Its id is a
// digest of the window's, which spells out the source and the key.
func rowOf(record *problems.Record) viewdata.ProblemRow {
	row := desktop.RowOf(record)
	id := sha256.Sum256([]byte(row.ID))
	return viewdata.ProblemRow{
		ID: base64.RawURLEncoding.EncodeToString(id[:16]), Source: row.Source, Severity: record.Severity, Category: row.Category, Class: row.Class, Label: row.Label, Title: row.Title,
		SourceName: row.SourceName, TargetName: row.TargetName, ConnectionName: row.ConnectionName,
		Subject: viewdata.ProblemSubject(row.Subject), State: row.State, Stale: row.Stale, Unknown: row.Unknown,
		FirstSeen: row.FirstSeen, LastSeen: row.LastSeen, Count: row.Count,
	}
}

// Current is always true: every answer is a search of the list as it was, which no authority of a plugin's holds.
func (*reader) Current() bool { return true }

// Follow tells changed, at most once in each interval, that the list or what the checks read may be another.
func (r *reader) Follow(changed, _ func()) func() {
	r.mu.Lock()
	r.changed = changed
	r.mu.Unlock()
	list := r.owner.config.Registry.Subscribe(func(uint64) { r.gather() })
	checks := r.owner.config.FollowChecks(r.gather)
	return func() {
		list()
		checks()
		r.mu.Lock()
		defer r.mu.Unlock()
		r.changed = nil
		if r.stop != nil {
			r.stop()
			r.stop = nil
		}
	}
}

func (r *reader) gather() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.changed == nil || r.stop != nil {
		return
	}
	r.stop = viewdata.AfterFunc(interval, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.stop = nil; r.changed != nil {
			r.changed()
		}
	})
}

// Close lets go of what the reader holds: nothing, once its Follow is stopped.
func (*reader) Close() {}
