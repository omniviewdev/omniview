package resource

import (
	"context"
	"maps"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// runReader is a plugin that can be asked how a write stands. It writes nothing.
type runReader interface {
	ObserveRun(ctx context.Context, ref resourcev2.RunRef) (resourcev2.RunAnswer, error)
}

// up says that the connection of a run runs, and reaches what a person last had it connected to.
func (r *createRuns) up(f runs.File) bool {
	connection := f.Head.Route.Connection
	_, waits := r.targets.move(f.Plugin, connection)
	return !waits && r.generations.connectionStarted(f.Plugin, connection)
}

func (r *createRuns) LookAtRun(ctx context.Context, f runs.File) (resourcev2.RunAnswer, error) {
	paused := func(word string) (resourcev2.RunAnswer, error) {
		return resourcev2.RunAnswer{Report: nil, Refused: nil, Paused: word}, nil
	}
	if !r.up(f) {
		return paused(resourcev2.PausedNotConnected)
	}
	provider, _, looking, release, err := r.generations.operationGeneration(ctx, f.Plugin, f.Head.Route)
	if err != nil {
		return resourcev2.RunAnswer{}, err
	}
	defer release()
	reader, ok := provider.(runReader)
	if !ok {
		return paused(resourcev2.PausedUnreadable)
	}
	byType, err := r.today(looking, f.Plugin, f.Head.Route)
	if err != nil {
		return resourcev2.RunAnswer{}, err
	}
	today := byType[f.Head.Target.Type]
	ref := resourcev2.RunRef{WriteHead: f.Head, Handle: resourcev2.Handle{Format: 0, Data: nil}}
	if today.authority != "" { // The type can be gone from the catalog, and its runs go on.
		ref.Target.Authority = today.authority
	}
	if f.Handle != nil {
		ref.Handle = resourcev2.Handle{Format: f.Handle.Format, Data: f.Handle.Data}
	}
	return reader.ObserveRun(looking, ref)
}

// runToday is what a live connection says of a type.
type runToday struct{ authority, hint string }

// today is what a live connection says now, by type.
func (r *createRuns) today(ctx context.Context, plugin string, route resourcev2.AccessRoute) (map[string]runToday, error) {
	provider, generation, ctx, release, err := r.generations.operationGeneration(ctx, plugin, route)
	if err != nil {
		return nil, err
	}
	defer release()
	defer r.host.beginCatalogRead()()
	catalog, read, err := r.host.askCatalog(ctx, provider, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return nil, err
	}
	if err = resourcev2.ValidateCatalog(catalog); err != nil {
		return nil, err
	}
	authorities, err := r.host.resolveCatalogAuthorities(ctx, plugin, route, catalog, catalogAcquisition{catalogAdmission: captureCatalogAdmission(ctx, generation), read: read})
	if err != nil {
		return nil, err
	}
	today := make(map[string]runToday, len(catalog.Types))
	for i := range catalog.Types {
		typ := &catalog.Types[i]
		today[typ.Type] = runToday{authority: authorities[typ.Type].Authority, hint: hintDigest(typ.NativeAuthorityHint)}
	}
	return today, nil
}

const (
	// runNowFor is how long what a connection said of its account, or that it did not, serves the runs of a list.
	runNowFor = 5 * time.Second
	// runNowWithin bounds one question for the account.
	runNowWithin = 15 * time.Second
)

type heardPlace struct {
	plugin string
	route  resourcev2.AccessRoute
}

// heardNow is one question for the account of a connection, which every run on it waits for. What follows done is written before that is closed.
type heardNow struct {
	of    resolvedFor // The start of the plugin and of the connection that was asked.
	done  chan struct{}
	at    time.Time
	known bool
	place string
	today map[string]runToday
}

func (n *heardNow) over() bool {
	select {
	case <-n.done:
		return time.Since(n.at) > runNowFor
	default:
		return false
	}
}

func (r *createRuns) RunNow(ctx context.Context, f runs.File, account actions.RunAccount) runs.Now {
	connection := f.Head.Route.Connection
	read := func() runs.Now {
		var now runs.Now
		_, now.Moving = r.targets.move(f.Plugin, connection)
		now.Moved, now.Up = r.targets.lastMove(f.Plugin, connection), r.generations.connectionStarted(f.Plugin, connection)
		now.System, _, _ = r.targets.ConnectionReach(f.Plugin, connection)
		return now
	}
	now := read()
	if account == actions.AccountNotAsked || !now.Up || now.Moving {
		return now
	}
	heard := r.ask(ctx, heardPlace{f.Plugin, f.Head.Route}, account == actions.AccountAnew)
	select {
	case <-heard.done:
	case <-ctx.Done(): // The question goes on for the others.
		return now
	}
	now = read() // The connection can have moved, or been started anew, while it was asked.
	// Without the account nothing is proven, so there is no reference.
	if of, _ := startOf(r.generations, f.Plugin, connection); heard.known && heard.of == of {
		today := heard.today[f.Head.Target.Type]
		now.Place, now.Authority, now.Hint = heard.place, today.authority, today.hint
	}
	return now
}

// ask asks a connection for its account. Unless it is to be asked anew, the question that was asked a moment ago, or is asked right now, answers too.
func (r *createRuns) ask(ctx context.Context, key heardPlace, anew bool) *heardNow {
	of, _ := startOf(r.generations, key.plugin, key.route.Connection)
	r.mu.Lock()
	defer r.mu.Unlock()
	maps.DeleteFunc(r.heard, func(_ heardPlace, one *heardNow) bool { return one.over() })
	if one := r.heard[key]; one != nil && one.of == of && !anew {
		return one
	}
	if r.heard == nil {
		r.heard = map[heardPlace]*heardNow{}
	}
	one := &heardNow{of: of, done: make(chan struct{}), at: time.Time{}, known: false, place: "", today: nil}
	r.heard[key] = one
	go func() {
		asking, cancel := context.WithTimeout(invocation.HostContext(context.WithoutCancel(ctx)), runNowWithin)
		defer cancel()
		defer func() { one.at = time.Now(); close(one.done) }()
		status, err := r.host.CheckConnection(asking, key.plugin, key.route.Connection)
		if err != nil || status.Status != types.ConnectionStatusConnected {
			return
		}
		one.place = status.Place
		one.today, err = r.today(asking, key.plugin, key.route)
		one.known = err == nil
	}()
	return one
}

func (r *createRuns) FindNamed(ctx context.Context, f runs.File) (*resourcev2.ResourceReference, error) {
	if !r.up(f) {
		return nil, resourcev2.NewError("CONNECTION_NOT_STARTED", "The connection is not connected.")
	}
	byType, err := r.today(ctx, f.Plugin, f.Head.Route)
	if err != nil {
		return nil, err
	}
	today := byType[f.Head.Target.Type]
	provider, _, ctx, release, err := r.generations.operationGeneration(ctx, f.Plugin, f.Head.Route)
	if err != nil {
		return nil, err
	}
	defer release()
	getter, ok := provider.(resourcev2.Getter)
	if !ok {
		return nil, resourcev2.NewError("UNSUPPORTED", "Objects of this type cannot be read.")
	}
	catalog, _, err := r.host.askCatalog(ctx, provider, resourcev2.CatalogRequest{Route: f.Head.Route, Refresh: false})
	if err != nil {
		return nil, err
	}
	for _, descriptor := range catalog.Types {
		if descriptor.Type != f.Head.Target.Type {
			continue
		}
		scope, scopeErr := createdScope(f.Head.Target, descriptor.IdentityDimensions)
		if scopeErr != nil {
			return nil, scopeErr
		}
		target := f.Head.Target
		reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
			Provider: target.Provider, Authority: today.authority, Type: target.Type, ID: f.Head.Name, Scope: scope,
		}, Incarnation: nil}
		if ctx, err = r.generations.admit(ctx, "resource.Get", referenceTarget(f.Plugin, f.Head.Route, reference)); err != nil {
			return nil, err
		}
		_, err = getter.Get(resourcev2.WithCatalogRevision(ctx, catalog.Revision), resourcev2.GetRequest{
			Route: f.Head.Route, Reference: reference, Representation: createRepresentation(descriptor).ID,
		})
		if resourcev2.ErrorCode(err) == hostGraphNotFoundCode {
			return nil, nil //nolint:nilnil // There is none, which is an answer.
		}
		if err != nil {
			return nil, err
		}
		return &reference, nil
	}
	return nil, resourcev2.NewError(hostGraphNotFoundCode, "The plugin does not offer this type now.")
}

func (r *createRuns) RunWrote(f runs.File) {
	var scope []resourcev2.ScopeEntry
	for _, constraint := range f.Head.Target.Scope {
		if constraint.Values != nil && len(*constraint.Values) == 1 {
			scope = append(scope, resourcev2.ScopeEntry{Dimension: constraint.Dimension, Value: (*constraint.Values)[0]})
		}
	}
	r.wrote(f.Plugin, f.Head.Route.Connection, f.Head.Target, scope)
}
