package resource

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// countsViewOwner is the owner of the counts that the counts arm of the data plane (viewdata.CountsArm) shares. The host already holds the rows of most types, for the graph and for the
// pages that are open, so a count is the size of a source session, and it is told again when the session changes. The owner opens no session and keeps none open.
//
// WHO IS COUNTED. A session answers a reader when a page of the reader would have joined it: the same plugin, audience, plugin generation and connection epoch, under a target that
// contains the reader's (sourceCover). The type is admitted for the audience as the open of a source is.
//
// A TYPE THAT NOBODY HOLDS. The plugin is asked once, for one record and the count of the rest, and the answer stays until a session of the type opens. The host asks nothing of a type
// that the graph is about to list: its number comes with that listing.
type countsViewOwner struct {
	c *controller

	mu      sync.Mutex
	follows map[schemaRoute]map[*countsViewReader]struct{}
}

var _ viewdata.CountsOwner = (*countsViewOwner)(nil)

const (
	// countsInterval is how long the changes of the sessions gather before the counts are read again.
	countsInterval = 250 * time.Millisecond
	// countsRetry is how long the owner waits before it tries again what failed, and countsTries how often it tries in all.
	countsRetry = 2 * time.Second
	countsTries = 4
	// maxCountAsks is how many types are asked of a plugin at once.
	maxCountAsks = 4
	// maxCountScopes is how many reads the count of several values of a dimension is made of. A plugin counts one namespace, or all of them, without reading them to the end.
	maxCountScopes = 8
)

// CountsArm is the arm of the data plane that counts: its views tell their windows on the one delivery that the source views tell theirs on.
func (c *controller) CountsArm() *viewdata.CountsArm { return c.countsArm }

func newCountsViewOwner(c *controller) *countsViewOwner {
	return &countsViewOwner{c: c, mu: sync.Mutex{}, follows: make(map[schemaRoute]map[*countsViewReader]struct{})}
}

// Admit asks the host whether the caller of ctx may read the connection. A type that the caller may not list has a row that says so (countsViewReader.count).
func (o *countsViewOwner) Admit(ctx context.Context, b viewdata.CountsBinding) (context.Context, error) {
	target := invocation.Target{Provider: b.Plugin, Connection: b.Connection, ResourceType: "", Object: "", Action: "", Scope: nil}
	return o.c.boundary.Admit(ctx, viewdata.OperationOpen, target)
}

// Reader makes what counts for an audience, under a principal of its own, as a source session runs. Only a person and the UI of a plugin hold views.
func (o *countsViewOwner) Reader(ctx context.Context, audience access.Audience, b viewdata.CountsBinding) (viewdata.CountsReader, error) {
	request, ok := invocation.FromContext(ctx)
	if !ok || (audience.Class() != access.ClassPerson && audience.Class() != access.ClassPlugin) {
		return nil, resourcev2.NewError(forbiddenCode, "Counts are not opened for this caller.")
	}
	reader := new(countsViewReader)
	reader.owner, reader.binding, reader.audience, reader.scope = o, b, audience, sessionScope(request.Principal(), audience)
	return reader, nil
}

// countsViewReader reads one binding for one audience. The owner's lock guards all of it that changes.
type countsViewReader struct {
	owner    *countsViewOwner
	binding  viewdata.CountsBinding
	audience access.Audience
	scope    *invocation.Scope

	changed, retired func()
	// pin is the plugin generation and connection epoch that the rows are of. waiting says that they were retired, and that the next catalog of the route is to be read.
	pin     catalogAdmission
	waiting bool
	rows    []viewdata.TypeCount
	// asked holds what the plugin said of each type that it was asked: that it is loading, until it answers.
	asked map[string]viewdata.TypeCount
	// dirty are the types to count at the next read. A read that finds none is a reader's refresh, which counts all of them and asks the plugin again.
	dirty map[string]struct{}
	// failures counts the reads that failed since the last that did not.
	failures int
	// stop ends the timer that has the arm read again, and is nil while none is set.
	stop func() bool
}

var _ viewdata.CountsReader = (*countsViewReader)(nil)

// markLocked marks the types to be counted again, and has the arm read after a while: what else changes until then is read with them.
func (r *countsViewReader) markLocked(wait time.Duration, types ...string) {
	if r.dirty == nil {
		r.dirty = make(map[string]struct{}, len(types))
	}
	for _, typ := range types {
		r.dirty[typ] = struct{}{}
	}
	if r.changed == nil || r.stop != nil {
		return
	}
	r.stop = viewdata.AfterFunc(wait, func() {
		r.owner.mu.Lock()
		defer r.owner.mu.Unlock()
		if r.stop = nil; r.changed != nil {
			r.changed()
		}
	})
}

// Read counts the types that were marked since the last read, and answers every row.
func (r *countsViewReader) Read(ctx context.Context) (viewdata.CountsPayload, error) {
	payload, err := r.read(r.scope.Context(ctx))
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	if err == nil {
		r.failures = 0
		return payload, nil
	}
	if r.failures++; r.failures < countsTries && !refusedByPlugin(err) {
		r.markLocked(countsRetry, r.binding.Types...)
	}
	return payload, schemaCoded(err)
}

func (r *countsViewReader) read(ctx context.Context) (viewdata.CountsPayload, error) {
	var none viewdata.CountsPayload
	route := resourcev2.AccessRoute{Connection: r.binding.Connection}
	admission, catalog, err := r.owner.c.routeCatalog(ctx, r.binding.Plugin, route)
	if err != nil {
		return none, err
	}
	authorities, err := r.owner.c.resolveCatalogAuthorities(ctx, r.binding.Plugin, route, catalog, admission)
	if err != nil {
		return none, err
	}
	refresh := r.begin(admission.catalogAdmission)
	counted := make(map[string]viewdata.TypeCount)
	var unheld []countsQuestion
	for _, typ := range refresh.types {
		question, served := r.question(catalog, admission.catalogAdmission, authorities, typ)
		if !served {
			counted[typ] = uncounted(typ, viewdata.CountUnavailable)
			continue
		}
		row, held := r.count(ctx, question)
		if held {
			counted[typ] = row
		} else {
			unheld = append(unheld, question)
		}
	}
	return r.finish(ctx, counted, unheld, refresh.again), nil
}

// countsRefresh is what one read counts, and whether it asks the plugin again for what it was asked before.
type countsRefresh struct {
	types []string
	again bool
}

// begin takes the marked types. What was said under another plugin generation or connection epoch is let go of.
func (r *countsViewReader) begin(pin catalogAdmission) countsRefresh {
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	if r.pin != pin {
		r.pin, r.waiting = pin, false
		r.rows, r.asked = make([]viewdata.TypeCount, len(r.binding.Types)), make(map[string]viewdata.TypeCount)
		for i, typ := range r.binding.Types {
			r.rows[i] = uncounted(typ, viewdata.CountLoading)
		}
		r.dirty = nil
		return countsRefresh{types: r.binding.Types, again: false}
	}
	if len(r.dirty) == 0 {
		return countsRefresh{types: r.binding.Types, again: true}
	}
	types := slices.Collect(maps.Keys(r.dirty))
	r.dirty = nil
	return countsRefresh{types: types, again: false}
}

// finish keeps the rows that were counted, and has the plugin asked, once, for the types that nobody holds.
func (r *countsViewReader) finish(ctx context.Context, counted map[string]viewdata.TypeCount, unheld []countsQuestion, again bool) viewdata.CountsPayload {
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	for typ, row := range counted {
		if row.Count != nil {
			// A session holds the type, which is newer than what the plugin said once.
			delete(r.asked, typ)
		}
	}
	due := unheld[:0]
	for _, question := range unheld {
		typ := question.target.Type
		answer, asked := r.asked[typ]
		row := r.rows[slices.Index(r.binding.Types, typ)]
		switch {
		case asked && (!again || answer.Reason == viewdata.CountLoading):
			counted[typ] = answer
		case row.Count != nil && !again:
			// The session that said the number closed. No number is closer.
		default:
			r.asked[typ] = uncounted(typ, viewdata.CountLoading)
			due = append(due, question)
		}
	}
	for i, typ := range r.binding.Types {
		// A number stays while the next is on its way.
		if row, ok := counted[typ]; ok && (row.Reason != viewdata.CountLoading || r.rows[i].Count == nil) {
			r.rows[i] = row
		}
	}
	if len(due) != 0 {
		go r.ask(ctx, r.pin, due)
	}
	return viewdata.CountsPayload{Rows: slices.Clone(r.rows)}
}

// ask asks the plugin for the types, a few at a time, and marks each as it is answered.
func (r *countsViewReader) ask(ctx context.Context, pin catalogAdmission, questions []countsQuestion) {
	slots := make(chan struct{}, maxCountAsks)
	for _, question := range questions {
		go func() {
			var row viewdata.TypeCount
			for try := 1; ; try++ {
				slots <- struct{}{}
				answer, err := r.owner.c.countOfPlugin(ctx, r.binding.Plugin, question)
				<-slots
				if row = answer; err == nil || try == countsTries {
					break
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(countsRetry):
				}
			}
			r.owner.mu.Lock()
			defer r.owner.mu.Unlock()
			if _, waiting := r.asked[row.Type]; waiting && ctx.Err() == nil && r.pin == pin {
				r.asked[row.Type] = row
				r.markLocked(countsInterval, row.Type)
			}
		}()
	}
}

// Current is the final fence of a hand-off: the rows are of the plugin generation and the connection epoch that serve now.
func (r *countsViewReader) Current() bool {
	c := r.owner.c
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	generation := r.pin.generation
	if generation != nil && c.plugins[r.binding.Plugin] == generation && generation.provider != nil && generation.ctx.Err() == nil &&
		generation.sourceEpoch[r.binding.Connection] == r.pin.epoch.Epoch {
		return true
	}
	r.retireLocked()
	return false
}

// retireLocked takes back what was said. The next catalog of the route is read.
func (r *countsViewReader) retireLocked() {
	if r.pin.generation == nil {
		return
	}
	var none catalogAdmission
	r.pin, r.waiting = none, true
	if r.retired != nil {
		r.retired()
	}
}

// Follow subscribes to the sessions, the graph and the catalog of the connection.
func (r *countsViewReader) Follow(changed, retired func()) func() {
	o := r.owner
	route := schemaRoute{pluginID: r.binding.Plugin, connection: r.binding.Connection}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.follows[route] == nil {
		o.follows[route] = make(map[*countsViewReader]struct{})
	}
	r.changed, r.retired = changed, retired
	o.follows[route][r] = struct{}{}
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		r.changed, r.retired = nil, nil
		if r.stop != nil {
			r.stop()
			r.stop = nil
		}
		delete(o.follows[route], r)
		if len(o.follows[route]) == 0 {
			delete(o.follows, route)
		}
	}
}

// Close lets go of what the reader holds: nothing, once its Follow is stopped.
func (*countsViewReader) Close() {}

// sourceChanged says that a session of the type opened, changed or closed. It is called under the session's lock: it marks the type and sets a timer.
func (o *countsViewOwner) sourceChanged(pluginID, connection, typ string) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for r := range o.follows[schemaRoute{pluginID: pluginID, connection: connection}] {
		if slices.Contains(r.binding.Types, typ) {
			r.markLocked(countsInterval, typ)
		}
	}
}

// graphChanged says that what the graph lists of the connection may have changed: a type that waits for its listing may have to be asked for.
func (o *countsViewOwner) graphChanged(pluginID, connection string) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for r := range o.follows[schemaRoute{pluginID: pluginID, connection: connection}] {
		for i := range r.rows {
			if r.rows[i].Reason == viewdata.CountLoading {
				r.markLocked(countsInterval, r.rows[i].Type)
			}
		}
	}
}

// catalogObserved says that a catalog of the connection was read, and whether it is another. The controller calls it under pluginsMu.
func (o *countsViewOwner) catalogObserved(pluginID, connection string, revisionChanged bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for r := range o.follows[schemaRoute{pluginID: pluginID, connection: connection}] {
		if revisionChanged || r.waiting {
			r.markLocked(countsInterval, r.binding.Types...)
		}
	}
}

// retire takes back the counts of a connection, or of every connection of the plugin.
func (o *countsViewOwner) retire(pluginID, connection string) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for route, readers := range o.follows {
		if route.pluginID == pluginID && (connection == "" || route.connection == connection) {
			for r := range readers {
				r.retireLocked()
			}
		}
	}
}
