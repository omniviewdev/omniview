package resource

import (
	"context"
	"crypto/rand"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/union"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// unionInterval is how long the changes of a list gather before its window is told of them.
const unionInterval = 100 * time.Millisecond

// unionSchemaLimit is how long the schema of a type that holds credentials has before its rows are told without it.
const unionSchemaLimit = 5 * time.Second

// errUnionFolder says that the folder of a list is not there.
var errUnionFolder = resourcev2.NewError(errorCodeNotFound, "The folder is not there.")

// UnionFolders says which connections a folder has, and what a person calls each connection.
type UnionFolders interface {
	Pin(ctx context.Context, selection organization.Selection) (organization.PinnedSet, error)
	Subscribe(told func(organization.Version)) func()
}

// UnionArm is the arm of the data plane that reads one type in several connections of a plugin: the bindings of the source union. Its view tells the window how each connection stands, and has a source view of the
// window for each that can be read (union_view.go). It connects nothing and writes nothing.
type UnionArm struct {
	c       *controller
	folders UnionFolders
	opens   *union.Opens
	maxRows int

	mu    sync.Mutex
	views map[string]*unionView
}

var _ viewdata.Arm = (*UnionArm)(nil)

// NewUnionArm makes the arm over the host's resource controller. folders is nil in a host that could not open what a person organized. Native composition only, once, before a window opens a view.
func NewUnionArm(ctrl Controller, folders UnionFolders) *UnionArm {
	implementation, ok := ctrl.(*controller)
	if !ok {
		panic("a list of several connections reads the host's own resource controller")
	}
	a := &UnionArm{c: implementation, folders: folders, opens: union.NewOpens(), maxRows: viewdata.MaxUnionRows, mu: sync.Mutex{}, views: make(map[string]*unionView)}
	each := func(owner string, do func(*unionView)) {
		for _, v := range a.viewsOf(owner) {
			do(v)
		}
	}
	implementation.viewOwners.join(viewOwnerHooks{
		retire: func(owner string) { each(owner, a.end) },
		viewsOf: func(owner string) []func() {
			var ends []func()
			each(owner, func(v *unionView) { ends = append(ends, func() { a.end(v) }) })
			return ends
		},
		resync:      func(owner string) { each(owner, (*unionView).again) },
		announce:    nil,
		connections: a.look,
	})
	return a
}

// Sources are the sources of bindings that the arm reads.
func (*UnionArm) Sources() []viewdata.Source { return []viewdata.Source{viewdata.SourceUnion} }

func (a *UnionArm) viewsOf(owner string) []*unionView {
	a.mu.Lock()
	defer a.mu.Unlock()
	var views []*unionView
	for _, v := range a.views {
		if v.owner == owner {
			views = append(views, v)
		}
	}
	return views
}

// look has each list ask again how its connections stand. It waits for nothing.
func (a *UnionArm) look() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, v := range a.views {
		v.set.Look()
	}
}

// Open opens a list for the calling window. It reads nothing before the window asks to sync it.
func (a *UnionArm) Open(ctx context.Context, binding viewdata.Binding, reader viewdata.Reader) (viewdata.Opened, error) {
	var opened viewdata.Opened
	b, ok := binding.(viewdata.UnionBinding)
	if !ok {
		return opened, resourcev2.NewError(scopeCodeUnsupported, "The arm reads the bindings of the source union only.")
	}
	if reader.TargetID != "" || reader.ExpectedProvider != nil || reader.ExpectedAuthority != nil || reader.Contributor != "" {
		return opened, resourcev2.NewError(scopeCodeInvalidRequest, "A list of several connections holds no resolved target and is lent to nobody.")
	}
	if len(reader.Projection.Fields) == 0 {
		return opened, resourcev2.NewError(scopeCodeInvalidRequest, "A list of several connections names the fields that its page reads.")
	}
	ctx, err := a.admit(ctx, viewdata.OperationOpen, b.Plugin)
	if err != nil {
		return opened, err
	}
	request, _ := invocation.FromContext(ctx)
	audience := access.AudienceOf(request.Principal())
	if audience.Class() != access.ClassPerson {
		return opened, resourcev2.NewError(errorCodeForbidden, "Lists of several connections are read by the windows of the host alone.")
	}
	key, err := viewdata.KeyOf(audience, b, graphquery.DetailTrimmed)
	if err != nil {
		return opened, err
	}
	var unsaid folderSaid
	v := &unionView{ //nolint:exhaustruct // Nothing is said of a member yet.
		id: uuid.NewString(), owner: request.Principal().Owner(), plugin: b.Plugin, arm: a, held: context.WithoutCancel(ctx), projection: reader.Projection, key: key,
		cursors: viewdata.Cursors{Current: rand.Text(), Next: ""}, hidden: new(viewdata.Hidden), wake: make(chan struct{}, 1), over: make(chan struct{}), detached: atomic.Bool{},
		set: nil, leave: nil, mu: sync.Mutex{}, binding: b, folder: unsaid, closed: false, synced: false, opening: true, revision: 0, generation: "", sequence: 0, told: nil,
	}
	if err = v.pin(ctx); err != nil {
		return opened, err
	}
	if err = a.c.sources.delivery.TakeView(v.owner); err != nil {
		v.shut()
		return opened, err
	}
	v.set = union.New(unionConnections{v}, a.opens, a.maxRows, v.signal)
	a.mu.Lock()
	a.views[v.id] = v
	a.mu.Unlock()
	go v.run()
	if a.c.sources.delivery.Retired(v.owner) {
		a.end(v) // The window went while it opened the list.
		return opened, errUnionGone()
	}
	opened.ViewID, opened.Mode, opened.PullCursor = v.id, resourcev2.SourceModeSnapshotAndUpdates, v.cursors.Current
	return opened, nil
}

func errUnionGone() error {
	return resourcev2.NewError(errorCodeNotFound, "Source view not found.")
}

func (a *UnionArm) admit(ctx context.Context, operation, pluginID string) (context.Context, error) {
	var target invocation.Target
	target.Provider = pluginID
	return a.c.boundary.Admit(ctx, operation, target)
}

// viewOf is the view of the caller. One that is not the caller's, and one that does not exist, are not found alike.
func (a *UnionArm) viewOf(ctx context.Context, operation, id string) (*unionView, error) {
	a.mu.Lock()
	v := a.views[id]
	a.mu.Unlock()
	if v == nil {
		return nil, errUnionGone()
	}
	if opener, ok := invocation.FromContext(v.held); !ok || !opener.OwnedBy(ctx) {
		return nil, errUnionGone()
	}
	if _, err := a.admit(ctx, operation, v.plugin); err != nil {
		a.end(v)
		return nil, err
	}
	return v, nil
}

// Sync tells the window how the connections stand, whole, and begins to read them the first time.
func (a *UnionArm) Sync(ctx context.Context, id string) error {
	v, err := a.viewOf(ctx, viewdata.OperationSync, id)
	if err != nil {
		return err
	}
	v.mu.Lock()
	if !v.synced {
		v.synced = true
		v.readLocked()
	}
	v.mu.Unlock()
	v.again()
	return nil
}

// unionRefreshParallel is how many connections of a list are read again at once.
const unionRefreshParallel = 8

// Refresh reads the connections that give rows again, as a refresh of the list of each would, and tries those that gave none once more.
func (a *UnionArm) Refresh(ctx context.Context, id string) error {
	v, err := a.viewOf(ctx, viewdata.OperationRefresh, id)
	if err != nil {
		return err
	}
	members := v.set.Members()
	v.mu.Lock()
	v.retry = true
	v.readLocked()
	v.mu.Unlock()
	// All at once, as each source is asked and one can be slow to answer: what it says is of its rows alone. The refresh fails when one was not answered, after the others were.
	var reads errgroup.Group
	reads.SetLimit(unionRefreshParallel)
	for i := range members {
		if members[i].View == nil {
			continue
		}
		reads.Go(func() error {
			_, readErr := a.c.refreshViewFor(ctx, v.plugin, members[i].View.ViewID, true)
			// One that ended meanwhile is read again by itself.
			if readErr == nil || resourcev2.ErrorCode(readErr) == errorCodeNotFound {
				return nil
			}
			a.c.logger.Debugw(ctx, "a connection of a list was not read again", "pluginID", v.plugin, "errorClass", resourcev2.ErrorCode(readErr))
			return readErr
		})
	}
	return reads.Wait()
}

// Change gives the list other connections, and tries those that gave no rows once more (viewdata.Service.Change).
func (a *UnionArm) Change(ctx context.Context, id string, binding viewdata.UnionBinding) error {
	v, err := a.viewOf(ctx, viewdata.OperationChange, id)
	if err != nil {
		return err
	}
	v.mu.Lock()
	before := v.binding
	if !before.SameRows(binding) {
		v.mu.Unlock()
		return resourcev2.NewError(scopeCodeInvalidRequest, "Another type, scope or representation is another list.")
	}
	v.binding, v.retry = binding, true
	v.changes++
	change := v.changes
	v.mu.Unlock()
	switch err = v.pin(ctx); {
	case err == nil:
	case errors.Is(err, errUnionFolder) && binding.Folder == before.Folder:
		v.folderGone()
	default:
		v.mu.Lock()
		if v.changes == change {
			v.binding = before
		}
		v.mu.Unlock()
		if errors.Is(err, errUnionFolder) {
			// A list that is not found is lost to its window. This one goes on as it was.
			return resourcev2.NewError(scopeCodeInvalidRequest, "The folder is not there.")
		}
		return err
	}
	v.signal()
	return nil
}

// Visible says that the panel is shown or hidden. One that stays hidden for viewdata.HiddenPause has its list closed, with every connection of it.
func (a *UnionArm) Visible(ctx context.Context, id string, visible bool) error {
	v, err := a.viewOf(ctx, viewdata.OperationVisible, id)
	if err != nil {
		return err
	}
	if visible {
		if !v.hidden.Show() {
			return errUnionGone()
		}
		return nil
	}
	v.hidden.Hide(a.c.sources.runAfterFunc, func() { a.end(v) })
	return nil
}

// Close closes the list. One that is not the caller's, or does not exist, is no error and no effect.
func (a *UnionArm) Close(ctx context.Context, id string) error {
	a.mu.Lock()
	v := a.views[id]
	a.mu.Unlock()
	if v == nil {
		return nil
	}
	if opener, ok := invocation.FromContext(v.held); ok && opener.OwnedBy(ctx) {
		a.end(v)
	}
	return nil
}

// end closes the list and the view of each of its connections. The sessions behind them stay for their other readers, as those of any view do.
func (a *UnionArm) end(v *unionView) {
	v.hidden.Stop()
	if !v.shut() {
		return
	}
	a.c.sources.delivery.Cancel(v)
	a.mu.Lock()
	delete(a.views, v.id)
	a.mu.Unlock()
	a.c.sources.delivery.ReleaseView(v.owner)
	v.set.Close()
}

// shut says that the list is over and leaves the folders, once.
func (v *unionView) shut() bool {
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return false
	}
	v.closed = true
	v.revision++
	leave := v.leave
	v.leave = nil
	v.mu.Unlock()
	v.detached.Store(true)
	close(v.over)
	if leave != nil {
		leave()
	}
	return true
}

// unionView is a list that one window reads.
type unionView struct {
	id, owner, plugin string
	arm               *UnionArm
	// held is the context that the window opened the list with, without its end: the connections are opened as that window, and it is asked about at every hand-off.
	held       context.Context
	projection viewdata.Projection
	key        viewdata.Key
	cursors    viewdata.Cursors
	hidden     *viewdata.Hidden
	wake       chan struct{}
	over       chan struct{}
	detached   atomic.Bool
	set        *union.Set

	mu      sync.Mutex
	binding viewdata.UnionBinding
	members []union.Member
	extra   []union.Member
	folder  folderSaid
	// asked numbers the questions to the folders, and pinned is the one whose answer the list has: an answer that comes after a later one is let go. changes numbers the bindings, and retry says that a person waits for those
	// that gave no rows to be tried again.
	asked, pinned, changes uint64
	retry                  bool
	// leave ends the subscription to the folders.
	leave          func()
	closed, synced bool
	opening        bool
	revision       uint64
	generation     string
	sequence       uint64
	told           []byte
}

// folderSaid is what a list says of its folder beside its connections.
type folderSaid struct {
	name    string
	gone    bool
	others  []viewdata.UnionOther
	unnamed int
	unsure  bool
}

var _ viewdata.View = (*unionView)(nil)

func (v *unionView) reads() viewdata.UnionBinding {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.binding
}

// caller is a context of the window that ends with ctx.
func (v *unionView) caller(ctx context.Context) (context.Context, context.CancelFunc) {
	out, cancel := context.WithCancel(v.held)
	stop := context.AfterFunc(ctx, cancel)
	return out, func() { stop(); cancel() }
}

// pin finds the connections of the binding as they are now. Which they are says nothing of what may be read: each is admitted as the window opens it.
func (v *unionView) pin(ctx context.Context) error {
	v.mu.Lock()
	v.asked++
	b, question := v.binding, v.asked
	v.mu.Unlock()
	selection := organization.Selection{Folder: b.Folder, Keys: nil}
	for _, connection := range b.Connections {
		selection.Keys = append(selection.Keys, organization.AddressKey{Plugin: b.Plugin, Connection: connection})
	}
	var members []union.Member
	var said folderSaid
	if v.arm.folders == nil {
		if b.Folder != "" {
			return resourcev2.NewError(sourceReadUnavailableCode, "What you organized cannot be read.")
		}
		for _, connection := range b.Connections {
			members = append(members, union.Member{Connection: connection, Name: ""})
		}
	} else {
		set, err := v.arm.folders.Pin(ctx, selection)
		switch {
		case errors.Is(err, organization.ErrNoFolder):
			return errUnionFolder
		case err != nil:
			return resourcev2.NewError(scopeCodeInvalidRequest, "The connections of the list cannot be told.")
		}
		said.name, said.unnamed, said.unsure = set.Name, set.Waiting+set.Unlisted, set.Rule != ""
		for _, one := range set.In {
			if one.Key.Plugin != b.Plugin {
				said.others = append(said.others, viewdata.UnionOther{Plugin: one.Key.Plugin, Connection: one.Key.Connection, Name: one.Name})
				continue
			}
			members = append(members, union.Member{Connection: one.Key.Connection, Name: one.Name})
		}
	}
	at := min(len(members), viewdata.MaxUnionConnections)
	v.mu.Lock()
	defer v.mu.Unlock()
	if question < v.pinned {
		return nil
	}
	v.pinned, v.members, v.extra, v.folder = question, members[:at:at], members[at:], said
	v.follow()
	v.readLocked()
	return nil
}

// follow subscribes to the folders once: a folder that changes changes its list, and so does the name of a connection. The caller holds mu.
func (v *unionView) follow() {
	if v.arm.folders == nil || v.leave != nil || v.closed {
		return
	}
	v.leave = v.arm.folders.Subscribe(func(organization.Version) { go v.repin() })
}

// repin reads the folder again. One that is gone leaves its list as it was.
func (v *unionView) repin() {
	if err := v.pin(v.held); errors.Is(err, errUnionFolder) {
		v.folderGone()
	}
	v.signal()
}

// folderGone keeps the connections that the list has.
func (v *unionView) folderGone() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.folder.gone = true
	v.readLocked()
}

// readLocked has the connections read that the list has now, once its window has asked for it. The caller holds mu.
func (v *unionView) readLocked() {
	if v.synced && !v.closed {
		v.set.Read(v.members, v.extra, v.retry)
		v.retry = false
	}
}

// signal says that how the connections stand may have changed. It waits for nothing.
func (v *unionView) signal() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// again begins a new delivery: the window is told everything.
func (v *unionView) again() {
	v.mu.Lock()
	v.revision++
	v.opening = true
	v.mu.Unlock()
	v.arm.c.sources.delivery.Cancel(v)
	v.signal()
}

// run tells the window of each change, the changes of a while together.
func (v *unionView) run() {
	for {
		select {
		case <-v.over:
			return
		case <-v.wake:
		}
		if item, owed := v.next(); owed {
			v.arm.c.sources.delivery.Add(item)
		}
		select {
		case <-v.over:
			return
		case <-time.After(unionInterval):
		}
	}
}

// next is the event that the window is owed, if there is one.
func (v *unionView) next() (viewdata.Item, bool) {
	var item viewdata.Item
	v.mu.Lock()
	typ, members := v.binding.Type, v.set.Members()
	v.mu.Unlock()
	v.arm.hint(v.plugin, typ, members)
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || !v.synced {
		return item, false
	}
	payload := &viewdata.UnionPayload{
		Members: members, Name: v.folder.name, FolderGone: v.folder.gone, Others: v.folder.others, Unnamed: v.folder.unnamed, Unsure: v.folder.unsure, MaxRows: v.arm.maxRows,
	}
	text, err := jsonv2.Marshal(payload)
	if err != nil || !v.opening && string(text) == string(v.told) {
		return item, false
	}
	if v.opening {
		v.generation, v.sequence, v.opening = uuid.NewString(), 0, false
	}
	v.told = text
	v.sequence++
	state := viewdata.StateOfUnion(v.key, payload)
	item.View, item.Revision, item.Immediate = v, v.revision, true
	item.Event = newViewEvent(v.id, v.generation, strconv.FormatUint(v.sequence, 10), viewdata.KindUnion)
	item.Event.Union, item.Event.State = payload, &state
	item.Bytes = max(len(text)+viewdata.StateBytes, viewdata.ControlBytes)
	return item, true
}

// ID names the view.
func (v *unionView) ID() string { return v.id }

// Owner is the window the view tells.
func (v *unionView) Owner() string { return v.owner }

// Cursors are the private pull cursors of the view's page. The window's queue reads and advances them under its lock.
func (v *unionView) Cursors() *viewdata.Cursors { return &v.cursors }

// Standing is what the view is at the moment the delivery asks.
func (v *unionView) Standing() viewdata.Standing {
	v.mu.Lock()
	defer v.mu.Unlock()
	return viewdata.Standing{Closed: v.closed, Detached: v.detached.Load(), Unsubscribed: v.closed, Revision: v.revision}
}

// Detached says that the view was closed. It takes no lock.
func (v *unionView) Detached() bool { return v.detached.Load() }

// Admitter is the view itself: it asks the host about its window.
func (v *unionView) Admitter() viewdata.Admitter { return v }

// AdmitDelivery asks the host again whether the window may be told how the connections stand.
func (v *unionView) AdmitDelivery(owner string) bool {
	if owner != v.owner {
		return false
	}
	_, err := v.arm.admit(v.held, viewdata.OperationOpen, v.plugin)
	return err == nil
}
