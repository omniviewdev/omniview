package resource

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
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
	// slots holds a place for each question to a plugin that is under way.
	slots chan struct{}

	mu      sync.Mutex
	follows map[schemaRoute]map[*countsViewReader]struct{}
}

var _ viewdata.CountsOwner = (*countsViewOwner)(nil)

const (
	// countsInterval is how long the changes of the sessions gather before the counts are read again.
	countsInterval = 250 * time.Millisecond
	// countsRetry is how long the owner waits before it tries again what failed. The wait doubles up to countsRetryMost for a question to a plugin.
	countsRetry     = 2 * time.Second
	countsRetryMost = time.Minute
	// countsTries is how often the catalog of the route is read before the counts are said to be unavailable, and a type asked of a plugin that says it is over
	// a limit.
	countsTries = 4
	// maxCountAsks is how many types are asked of plugins at once, and countsAskLimit how long one of them may take.
	maxCountAsks   = 4
	countsAskLimit = 30 * time.Second
	// maxCountScopes is how many reads the count of several values of a dimension is made of. A plugin counts one namespace, or all of them, without reading them to the end.
	maxCountScopes = 8
)

// CountsArm is the arm of the data plane that counts: its views tell their windows on the one delivery that the source views tell theirs on.
func (c *controller) CountsArm() *viewdata.CountsArm { return c.countsArm }

func newCountsViewOwner(c *controller) *countsViewOwner {
	return &countsViewOwner{c: c, slots: make(chan struct{}, maxCountAsks), mu: sync.Mutex{}, follows: make(map[schemaRoute]map[*countsViewReader]struct{})}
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
	reader.dirty = make(map[string]struct{}, len(b.Types))
	return reader, nil
}

// countsViewReader reads one binding for one audience. The owner's lock guards all of it that changes.
type countsViewReader struct {
	owner    *countsViewOwner
	binding  viewdata.CountsBinding
	audience access.Audience
	scope    *invocation.Scope

	changed, retired func()
	// pin is the plugin generation and connection epoch that the rows are of.
	pin  catalogAdmission
	rows []viewdata.TypeCount
	// questions are the types as the catalog of the pin serves them, and nil when the catalog is to be read. A change of a session is counted without a read of the catalog.
	questions map[string]countsQuestion
	// resolving says that the reader reads the catalog now, and catalogs counts the catalogs that were observed: one that another reader observed meanwhile is read as well.
	resolving bool
	catalogs  int
	// asked holds what the plugin said of each type that it was asked.
	asked map[string]*countsAnswer
	// dirty are the types to count at the next read. It is never nil.
	dirty map[string]struct{}
	// failures counts the reads that failed since the last that did not.
	failures int
	// stop ends the timer that has the arm read again, and is nil while none is set.
	stop func() bool
}

// countsAnswer is what the plugin said of a type, and whether it is still being asked.
type countsAnswer struct {
	row      viewdata.TypeCount
	question countsQuestion
	asking   bool
}

var _ viewdata.CountsReader = (*countsViewReader)(nil)

// markLocked marks the types to be counted at the next read, which the arm makes after a while: what else changes until then is read with them.
func (r *countsViewReader) markLocked(wait time.Duration, types ...string) {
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

// Read counts the types that were marked since the last read, or all of them when a person asks again, and answers every row.
func (r *countsViewReader) Read(ctx context.Context, again bool) (viewdata.CountsPayload, error) {
	ctx = r.scope.Context(ctx)
	questions, err := r.resolve(ctx)
	if err != nil {
		r.owner.mu.Lock()
		defer r.owner.mu.Unlock()
		if r.failures++; r.failures < countsTries && !refusedByPlugin(err) {
			r.markLocked(countsRetry, r.binding.Types...)
		}
		var none viewdata.CountsPayload
		return none, schemaCoded(err)
	}
	types := r.begin(again)
	counted := make(map[string]viewdata.TypeCount, len(types))
	var unheld []string
	for _, typ := range types {
		question, served := questions[typ]
		if !served {
			counted[typ] = uncounted(typ, viewdata.CountUnavailable)
			continue
		}
		row, held := r.count(ctx, question)
		if held {
			counted[typ] = row
		} else {
			unheld = append(unheld, typ)
		}
	}
	return r.finish(ctx, questions, counted, unheld, again), nil
}

// resolve reads the catalog of the route, when it is not read yet or may be another. What was said under another plugin generation or connection epoch is let go of.
func (r *countsViewReader) resolve(ctx context.Context) (map[string]countsQuestion, error) {
	r.owner.mu.Lock()
	questions, catalogs := r.questions, r.catalogs
	r.resolving = questions == nil
	r.owner.mu.Unlock()
	if questions != nil {
		return questions, nil
	}

	pin, questions, err := r.ofCatalog(ctx)

	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	r.resolving = false
	if err != nil {
		return nil, err
	}
	r.failures = 0
	if r.pin != pin {
		r.pin = pin
		r.rows, r.asked = make([]viewdata.TypeCount, len(r.binding.Types)), make(map[string]*countsAnswer)
		for i, typ := range r.binding.Types {
			r.rows[i] = uncounted(typ, viewdata.CountLoading)
		}
	}
	if r.catalogs == catalogs {
		r.questions = questions
	}
	for _, typ := range r.binding.Types {
		r.dirty[typ] = struct{}{}
	}
	return questions, nil
}

// ofCatalog resolves the types of the binding in the catalog of the route.
func (r *countsViewReader) ofCatalog(ctx context.Context) (catalogAdmission, map[string]countsQuestion, error) {
	var none catalogAdmission
	route := resourcev2.AccessRoute{Connection: r.binding.Connection}
	admission, catalog, err := r.owner.c.routeCatalog(ctx, r.binding.Plugin, route)
	if err != nil {
		return none, nil, err
	}
	authorities, err := r.owner.c.resolveCatalogAuthorities(ctx, r.binding.Plugin, route, catalog, admission)
	if err != nil {
		return none, nil, err
	}
	questions := make(map[string]countsQuestion, len(r.binding.Types))
	for _, typ := range r.binding.Types {
		if question, served := r.question(catalog, admission.catalogAdmission, authorities, typ); served {
			questions[typ] = question
		}
	}
	return admission.catalogAdmission, questions, nil
}

// begin takes the marked types, or all of them.
func (r *countsViewReader) begin(all bool) []string {
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	types := r.binding.Types
	if !all {
		types = slices.Collect(maps.Keys(r.dirty))
	}
	clear(r.dirty)
	return types
}

// finish keeps the rows that were counted, and has the plugin asked, once, for the types that nobody holds.
func (r *countsViewReader) finish(ctx context.Context, questions map[string]countsQuestion, counted map[string]viewdata.TypeCount, unheld []string, again bool) viewdata.CountsPayload {
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	if r.pin.generation == nil {
		// The counts were taken back meanwhile, and so is this answer.
		return viewdata.CountsPayload{Rows: nil}
	}
	for typ, row := range counted {
		if row.Reason != viewdata.CountLoading {
			// A session holds the type, or was refused it, which is newer than what the plugin said once.
			delete(r.asked, typ)
		}
	}
	for _, typ := range unheld {
		answer := r.asked[typ]
		switch {
		case answer != nil && (answer.asking || !again):
			counted[typ] = answer.row
		case !again && r.rows[slices.Index(r.binding.Types, typ)].Count != nil:
			// The session that said the number closed. No number is closer.
		default:
			answer = &countsAnswer{row: uncounted(typ, viewdata.CountLoading), question: questions[typ], asking: true}
			r.asked[typ] = answer
			counted[typ] = answer.row
			go r.ask(ctx, typ, answer)
		}
	}
	for i, typ := range r.binding.Types {
		// A number stays while the next is on its way.
		if row, ok := counted[typ]; ok && (row.Reason != viewdata.CountLoading || r.rows[i].Count == nil) {
			r.rows[i] = row
		}
	}
	return viewdata.CountsPayload{Rows: slices.Clone(r.rows)}
}

// ask asks the plugin for a type until it answers, and has each answer told. It ends when the answer is of no use any more: a session holds the type, or the plugin or the connection is
// another.
func (r *countsViewReader) ask(ctx context.Context, typ string, answer *countsAnswer) {
	over := 0
	for wait := countsRetry; ; wait = min(wait+wait, countsRetryMost) {
		question, wanted := r.asks(typ, answer)
		if !wanted {
			return
		}
		row, err := r.owner.askPlugin(ctx, r.binding.Plugin, question)
		// Over a limit: of a cluster that throttles for a moment, or of what one answer holds, which the same question meets again. The two are said in the
		// same words, so it is asked countsTries times, and then the answer stands until the connection is another, a session holds the type, or a person asks
		// again. A host that is only busy says so, and is not counted.
		if resourcev2.ErrorCode(err) == scopeCodeResourceLimit && !apperror.IsBusy(err) {
			over++
		}
		answered := err == nil || over == countsTries
		if ctx.Err() != nil || !r.answer(answer, row, answered) || answered {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// asks is the question about the type as the catalog has it now, and whether the answer is still wanted.
func (r *countsViewReader) asks(typ string, answer *countsAnswer) (countsQuestion, bool) {
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	if question, served := r.questions[typ]; served {
		answer.question = question
	}
	return answer.question, r.asked[typ] == answer
}

// answer keeps what the plugin said, and says whether it was wanted.
func (r *countsViewReader) answer(answer *countsAnswer, row viewdata.TypeCount, answered bool) bool {
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	if r.asked[row.Type] != answer {
		return false
	}
	if answer.asking = !answered; answer.row != row {
		answer.row = row
		r.markLocked(countsInterval, row.Type)
	}
	return true
}

// askPlugin asks for one count, once there is a place for the question. It fails when the plugin gave no answer.
func (o *countsViewOwner) askPlugin(ctx context.Context, pluginID string, question countsQuestion) (viewdata.TypeCount, error) {
	select {
	case o.slots <- struct{}{}:
		defer func() { <-o.slots }()
	case <-ctx.Done():
		return uncounted(question.target.Type, viewdata.CountUnavailable), ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, countsAskLimit)
	defer cancel()
	return o.c.countOfPlugin(ctx, pluginID, question)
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
	r.pin, r.questions, r.asked = none, nil, nil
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
		// The first read of a catalog counts every type.
		if r.questions != nil && slices.Contains(r.binding.Types, typ) {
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

// catalogObserved says that a catalog of the connection was read, and whether it or an authority in it is another. The controller calls it under pluginsMu.
func (o *countsViewOwner) catalogObserved(pluginID, connection string, changed bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for r := range o.follows[schemaRoute{pluginID: pluginID, connection: connection}] {
		if changed {
			r.questions = nil
			r.catalogs++
		}
		// A connection whose catalog could not be read, or that was stopped, is read again once it answers anyone.
		if changed || (r.questions == nil && !r.resolving) {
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
