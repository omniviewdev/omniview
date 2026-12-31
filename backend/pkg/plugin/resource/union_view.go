package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/union"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A list of several connections (viewdata.UnionBinding) has a source view for each of them, which the arm of the lists opens for the window (UnionArm). It is a source view like any other: it joins the session
// that a list of that connection alone reads, its window is asked about at every frame, and it is told, refreshed and closed as they are. What it has beside them is here: it says to its list how it stands, it
// gives its first rows once and whole and only where the list has room for them, and its rows keep their keys when the connection is read again.

// unionMember is what a source view has as one connection of a list. A nil one is of no list, and does nothing.
type unionMember struct {
	watch union.Watch
	// plugin and connection are in the key of each row, and sensitive says that the type holds credentials.
	plugin, connection string
	sensitive          bool
}

// rowIdentity is the key of a row and of its address. The key of a row of a list is made of the connection, the address and the incarnation alone, so that it is the same after the connection was read
// again. It is no proof of a membership: nothing is done with a row by its key.
func (m *unionMember) rowIdentity(generationID, owner, targetID string, target resourcev2.ReadTarget, reference resourcev2.ResourceReference) (string, string, error) {
	if m == nil {
		return rowIdentity(generationID, owner, targetID, target, reference)
	}
	address, err := resourcev2.AddressKey(reference.Address)
	if err != nil {
		return "", "", err
	}
	identity, err := json.Marshal([]any{m.plugin, m.connection, address, reference.Incarnation})
	if err != nil {
		return "", "", err
	}
	digest := sha256.Sum256(identity)
	return "row:" + hex.EncodeToString(digest[:]), address, nil
}

// admits asks the list for room before the window is told the rows that the session holds. The caller holds the session's lock.
func (m *unionMember) admits(v *sourceView) bool {
	if m == nil || !v.session.hasSnapshot {
		return true
	}
	_, rows := v.rowsLocked()
	if !m.watch.Admit(rows) {
		return false
	}
	m.tell(v)
	return true
}

// tell says how the view stands. The caller holds the session's lock.
func (m *unionMember) tell(v *sourceView) {
	if m == nil {
		return
	}
	s := v.session
	progress := union.Progress{State: viewdata.UnionReading, Code: "", Answered: s.status.State != sourceStateOpening, Rows: 0, Complete: false, Since: time.Time{}}
	switch {
	case s.status.State == sourceStateFailed && (!s.hasSnapshot || sourceStatusDenied(&s.status)):
		progress = unionFailure(sourceReadFailure(s.readFailureCode))
	case s.hasSnapshot:
		_, rows := v.rowsLocked()
		progress.State, progress.Answered, progress.Rows = viewdata.UnionReady, true, rows
		progress.Complete = s.provenance != nil && s.provenance.coverage.Enumeration == resourcev2.EnumerationExhausted
		progress.Since = s.unansweredLocked()
		if s.status.State == sourceStateFailed {
			// Its rows stay as they were, and why it is not kept current is not always that nothing answers.
			progress.Code = s.readFailureCode
			if progress.Since.IsZero() {
				progress.Since = s.confirmedAt()
			}
		}
	case v.part == nil && s.object == nil:
		progress.Rows = len(s.staging)
	}
	m.watch.Tell(progress)
}

// untold says that the rows of the view cannot be told: a snapshot of them has no room, or the host cannot read one of them, and the next would be no better. It takes no lock but the list's own.
func (m *unionMember) untold(code string) {
	if m == nil {
		return
	}
	state := viewdata.UnionTooLarge
	if code == union.CodeUnreadable {
		state = viewdata.UnionFailed
	}
	m.watch.Tell(union.Progress{State: state, Code: code, Answered: true, Rows: 0, Complete: false, Since: time.Time{}})
}

// stood has the list look at the view again: the server behind it stopped answering, or answers again, or refuses the read. The caller holds the session's lock.
func (v *sourceView) stood() { v.member.tell(v) }

func (m *unionMember) moved() {
	if m != nil {
		m.watch.Moved()
	}
}

func (m *unionMember) ended() {
	if m != nil {
		m.watch.Ended()
	}
}

// unionFailure says why a connection gives no rows, from the error of its read.
func unionFailure(err error) union.Progress {
	progress := union.Progress{State: viewdata.UnionFailed, Code: sourceReadFailureCode(err), Answered: true, Rows: 0, Complete: false, Since: time.Time{}}
	code, denied := sourceFailureClass(err)
	switch {
	case code == unauthorizedCode:
		progress.State = viewdata.UnionNeedsSignIn
	case denied:
		progress.State = viewdata.UnionDenied
	case progress.Code == errorCodeNotFound:
		progress.State = viewdata.UnionKindNotServed
	case progress.Code == scopeCodeResourceLimit && !apperror.IsBusy(err):
		progress.State = viewdata.UnionTooLarge
	case errors.Is(err, context.DeadlineExceeded) || apperror.ClassOf(progress.Code) == apperror.ClassOffline:
		progress.State = viewdata.UnionNoAnswer
	}
	return progress
}

// unionStanding is how a connection stands, from what the host holds. It asks the plugin nothing, and starts nothing.
func (a *UnionArm) unionStanding(pluginID, connection string) union.Standing {
	c := a.c
	of := func(state viewdata.UnionState, code string) union.Standing {
		return union.Standing{State: state, Code: code, Since: time.Time{}}
	}
	c.pluginsMu.RLock()
	plugin := c.plugins[pluginID]
	runs := plugin != nil && plugin.provider != nil && plugin.ctx != nil && plugin.ctx.Err() == nil
	reading := runs && plugin.reading.Load()
	c.pluginsMu.RUnlock()
	switch {
	case !runs:
		return of(viewdata.UnionPluginOff, "")
	case !c.connectionListed(pluginID, connection):
		if reading {
			return of(viewdata.UnionWaiting, "")
		}
		return of(viewdata.UnionRemoved, "")
	case c.targetMoved(pluginID, connection):
		return of(viewdata.UnionMoved, "")
	case c.connectionHeld(pluginID, connection):
		return of(viewdata.UnionNotConnected, "")
	case c.connectionStarted(pluginID, connection):
		return a.health(pluginID, connection)
	case c.LoginPending(pluginID, connection):
		return of(viewdata.UnionNeedsSignIn, "")
	case c.FirstStartRuns(pluginID, connection):
		return of(viewdata.UnionConnecting, "")
	}
	c.connsMu.RLock()
	failure := c.startFailures[pluginID][connection]
	c.connsMu.RUnlock()
	switch {
	case failure == nil:
		return of(viewdata.UnionNotConnected, "")
	case failure.Code == unauthorizedCode:
		return of(viewdata.UnionNeedsSignIn, failure.Code)
	case failure.Code == errorCodeForbidden:
		return of(viewdata.UnionDenied, failure.Code)
	}
	return of(viewdata.UnionNotConnected, failure.Code)
}

// health is how a started connection stands by its checks. One whose login is refused may show nothing any more; one that does not answer shows what it gave last.
func (a *UnionArm) health(pluginID, connection string) union.Standing {
	m := &a.c.health
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.entries[healthKey{pluginID, connection}]
	if entry == nil || entry.lost == nil {
		return union.Standing{State: "", Code: "", Since: time.Time{}}
	}
	if entry.lost.Code == unauthorizedCode || entry.lost.Code == errorCodeForbidden {
		return union.Standing{State: viewdata.UnionAccessLost, Code: entry.lost.Code, Since: time.Time{}}
	}
	return union.Standing{State: viewdata.UnionStale, Code: entry.lost.Code, Since: entry.answered}
}

// unionReader is the source view of one connection of a list.
type unionReader struct {
	c      *controller
	view   *sourceView
	opened viewdata.Opened
}

func (r *unionReader) Opened() viewdata.Opened { return r.opened }

// Close ends the view as its own window would. What waits to be told of it is let go.
func (r *unionReader) Close() { r.c.sources.hiddenView(r.view) }

// unionConnections opens the connections of a list as the window that reads it.
type unionConnections struct{ *unionView }

var _ union.Host = unionConnections{} //nolint:exhaustruct // Only its type counts.

// Open opens the view of one connection for the window of the list, as the window itself would open a list of that connection alone.
func (h unionConnections) Open(ctx context.Context, connection string, watch union.Watch) (union.Reader, error) {
	v := h.unionView
	c, b := v.arm.c, v.reads()
	ctx, cancel := v.caller(ctx)
	defer cancel()
	resolved, err := c.ResolveTarget(ctx, b.Plugin, ResolveTargetRequest{
		Route: resourcev2.AccessRoute{Connection: connection}, Type: b.Type, Representation: b.Representation, Scope: b.Scope,
	})
	if err != nil {
		return nil, err
	}
	_, sensitive := v.arm.describe(b.Plugin, connection, b.Type)
	if sensitive {
		v.arm.judge(ctx, b.Plugin, resourcev2.AccessRoute{Connection: connection}, b.Type)
	}
	target := resolved.Target
	opened, err := c.openView(ctx, b.Plugin, HostSourceViewRequest{
		TargetID: uuid.NewString(), Target: target, Updates: string(viewdata.UpdatesIfSupported), point: false, loaded: nil, lent: nil, projection: v.projection,
		binding: viewdata.ResourcesBinding{Plugin: b.Plugin, Connection: connection, Type: b.Type, Scope: target.Scope, Representation: target.Representation, Updates: viewdata.UpdatesIfSupported},
		member:  &unionMember{watch: watch, plugin: b.Plugin, connection: connection, sensitive: sensitive},
	})
	if err != nil {
		return nil, err
	}
	c.sources.mu.Lock()
	view := c.sources.views[opened.ViewID]
	c.sources.mu.Unlock()
	if view == nil {
		return nil, resourcev2.NewError(scopeCodeResetRequired, "Source retired while the view was opened.")
	}
	view.session.mu.Lock()
	view.member.tell(view)
	view.session.mu.Unlock()
	return &unionReader{c: c, view: view, opened: opened}, nil
}

func (unionConnections) Failure(err error) union.Progress { return unionFailure(err) }

// Standing is how a connection of the list stands.
func (h unionConnections) Standing(connection string) union.Standing {
	return h.arm.unionStanding(h.plugin, connection)
}

// describe is what the catalog of a connection says of a type: which system is behind it, and whether it holds credentials, which it does as long as the host does not know.
func (a *UnionArm) describe(pluginID, connection, typ string) (string, bool) {
	a.c.presentationMu.Lock()
	defer a.c.presentationMu.Unlock()
	record := a.c.hintRoutes[schemaRoute{pluginID: pluginID, connection: connection}]
	if record == nil {
		return "", true
	}
	i := slices.IndexFunc(record.catalog.Types, func(t resourcev2.ResourceType) bool { return t.Type == typ })
	if i < 0 {
		return "", true
	}
	return unionSystem(record.catalog.Types[i].Environment), SensitiveType(&record.catalog.Types[i])
}

// judge reads the schema of a type that holds credentials before the first of its rows is told, since it says which values those are. Where it cannot be read in time, every text of a row is covered (coversOf).
func (a *UnionArm) judge(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) {
	if _, _, known := a.c.sensitivePlaces(pluginID, route.Connection, typ); known || !a.c.resolvesSchemas(ctx, pluginID) {
		return
	}
	a.c.presentationMu.Lock()
	record := a.c.hintRoutes[schemaRoute{pluginID: pluginID, connection: route.Connection}]
	if record == nil {
		a.c.presentationMu.Unlock()
		return
	}
	catalog, read := record.catalog, record.order
	a.c.presentationMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, unionSchemaLimit)
	defer cancel()
	a.c.vetHints(ctx, pluginID, route, catalog, read, typ)
}

// hint names, for each connection that may lead to the same system as one before it, that one. What a plugin says is behind both and what the two connections say they reach have to be equal and said. It is no proof, and nothing
// is left out for it: a system that was restored from a copy of another says the same of itself.
func (a *UnionArm) hint(pluginID, typ string, members []viewdata.UnionMember) {
	first := make(map[string]string, len(members))
	for i := range members {
		connection := members[i].Connection
		reach := a.c.listedTarget(pluginID, connection)
		system, _ := a.describe(pluginID, connection, typ)
		if reach == "" || system == "" {
			continue
		}
		at := system + "\x00" + reach
		if one, there := first[at]; there {
			members[i].MaySameAs = one
			continue
		}
		first[at] = connection
	}
}

// unionSystem names the system that a plugin says a connection leads to, by every fact that no other system is to share, and is empty where it says none.
// The authority of a type says nothing of it: the host makes one for each connection.
func unionSystem(environment []resourcev2.EnvironmentIdentity) string {
	var facts []string
	for _, fact := range environment {
		if fact.Strength == resourcev2.EnvironmentStrong && fact.Exclusive {
			facts = append(facts, fact.Scheme+"\x00"+fact.ID)
		}
	}
	slices.Sort(facts)
	return strings.Join(facts, "\x00")
}
