package resource

import (
	"context"
	"io"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkgraph "github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph"
)

// The watch of a plugin's backend. The plugin takes a watch of the hub for the principal of its generation, and its stream reads the watch with a wait: the hub wakes the read when something that the watch
// follows is committed, and by nothing else, so that nothing here polls and no timer of the host's runs for it. A plugin follows recorded populations only: the hub follows no live source for this kind of
// caller, so a watch of a population that nobody records is taken and stays silent. A stream that is not read holds the registry back no more than a window's watch does: what the registry cannot keep
// arrives as a reset.

// emptyTarget names no connection, for the admission of a call that takes a watch: each connection and the root are admitted one by one under it.
func emptyTarget() graphquery.Target {
	return graphquery.Target{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}
}

// Watch takes a watch of the populations of some connections of the plugin, or of the neighbourhood of one resource of it, and answers the stream that reads it. A watch that the host refuses is the error
// of this call, before the stream: another plugin's connection is FORBIDDEN, and the seventeenth watch of a generation is RESOURCE_LIMIT.
func (p *HostGraphProcess) Watch(ctx context.Context, request sdkgraph.WatchRequest) (sdkgraph.Stream, error) {
	var taken *hostGraphWatch
	var targets []sdkgraph.Target
	if request.Root != nil {
		targets = []sdkgraph.Target{request.Root.Target}
	}
	err := p.charged(ctx, graphquery.OperationWatch, targets, request.Connections, func(registration context.Context, event *HostGraphEvent) error {
		return p.take(registration, ctx, event, &request, &taken)
	})
	if err != nil {
		if taken != nil {
			_ = taken.Close()
		}
		return nil, err
	}
	return taken, nil
}

func (p *HostGraphProcess) take(ctx, stream context.Context, event *HostGraphEvent, request *sdkgraph.WatchRequest, into **hostGraphWatch) error {
	changes, err := p.changesOf(ctx, request)
	if err != nil {
		return err
	}
	if root := changes.Root; root != nil && request.Root.Target.Handle != "" {
		event.Connections = append(event.Connections, root.Target.Route.Connection)
	}
	admission := p.server.admission
	return admission.serveWith(ctx, p.scope, graphquery.OperationWatch, emptyTarget(), nil, admission.readTimeout, false, p.require,
		func(readCtx context.Context, _ *graphHistoryCall) error {
			if err = p.admitChanges(readCtx, changes); err != nil {
				return err
			}
			readCtx = context.WithValue(readCtx, pluginSelectionKey{}, changes)
			watched, watchErr := p.server.hub.Watch(readCtx, p.principal, graphquery.WatchRequest{
				Changes: changes, State: nil, Notify: false, Load: "", Replaces: "", Cursor: request.Cursor,
			}, graphquery.DetailTrimmed)
			if watchErr != nil {
				return watchErr
			}
			life, cancel := context.WithCancel(context.WithValue(stream, pluginSelectionKey{}, changes))
			*into = &hostGraphWatch{process: p, life: life, cancel: cancel, token: watched.Token, mu: sync.Mutex{}, cursor: watched.Cursor, closed: false}
			return nil
		})
}

// changesOf names what a watch follows in the hub's terms: the connections of the plugin, or the root, which may be named by a handle. It refuses another plugin's before the host is asked anything.
func (p *HostGraphProcess) changesOf(ctx context.Context, request *sdkgraph.WatchRequest) (*graphquery.WatchChanges, error) {
	connections, err := p.watchConnections(request.Connections)
	if err != nil {
		return nil, err
	}
	changes := &graphquery.WatchChanges{Connections: connections, Root: nil}
	if root := request.Root; root != nil {
		target, resolveErr := p.resolve(ctx, graphquery.OperationWatch, root.Target)
		if resolveErr != nil {
			return nil, resolveErr
		}
		changes.Root = &graphquery.WatchRoot{Target: target, Up: root.Up, Down: root.Down, Relationships: root.Relationships, Links: false}
	}
	if err = changes.CheckTargetLimit(); err != nil {
		return nil, err
	}
	return changes, nil
}

// admitChanges admits the resource and the connections that a watch names, as for a read of the history, before anything is held for it.
func (p *HostGraphProcess) admitChanges(ctx context.Context, changes *graphquery.WatchChanges) error {
	if root := changes.Root; root != nil {
		if _, err := p.server.admission.admitTarget(ctx, graphquery.OperationWatch, root.Target, nil); err != nil {
			return err
		}
	}
	return p.admitConnections(ctx, graphquery.OperationWatch, changes.Connections)
}

// hostGraphWatch is a watch that was taken, as the plugin reads it.
type hostGraphWatch struct {
	process *HostGraphProcess
	life    context.Context //nolint:containedctx // The life of a stream is the context that took it.
	cancel  context.CancelFunc
	token   string
	mu      sync.Mutex
	cursor  string
	closed  bool
}

var _ sdkgraph.Stream = (*hostGraphWatch)(nil)

// Recv blocks until the next delta, the end of the watch or the end of the context the watch was taken with. A delta that tells nothing is not sent: the read goes on, from the cursor that it moved.
func (w *hostGraphWatch) Recv() (sdkgraph.Delta, error) {
	for {
		if err := w.ended(nil); err != nil {
			return sdkgraph.Delta{}, err
		}
		delta, err := w.read()
		if err != nil {
			return sdkgraph.Delta{}, w.ended(err)
		}
		w.advance(delta.Cursor)
		if !delta.More && delta.Reset == nil && len(delta.Nodes)+len(delta.Edges)+len(delta.Runs) == 0 {
			continue
		}
		var held hostGraphAnswer
		told := held.delta(&delta)
		if err = held.resultError(); err != nil {
			return sdkgraph.Delta{}, hostGraphError(err)
		}
		if err = w.ended(nil); err != nil {
			return sdkgraph.Delta{}, err
		}
		return told, nil
	}
}

// read asks the hub for what the watch has after the cursor, and waits for it for as long as the hub lets a call wait. It takes a place of the plugin and a slot of the pool for each read it makes, and
// none while it waits.
func (w *hostGraphWatch) read() (graphquery.Delta, error) {
	p := w.process
	admitted, err := p.server.admission.boundary.Admit(p.scope.Context(w.life), graphquery.OperationWatch, noTarget())
	if err != nil {
		return graphquery.Delta{}, err
	}
	if err = p.require(admitted); err != nil {
		return graphquery.Delta{}, err
	}
	w.mu.Lock()
	cursor := w.cursor
	w.mu.Unlock()
	return p.server.hub.NextIn(admitted, p.principal, w.token, cursor, graphquery.MaxWatchWait, graphquery.DetailTrimmed, p.server.reads.Run, nil)
}

func (w *hostGraphWatch) advance(cursor string) {
	if cursor == "" {
		return
	}
	w.mu.Lock()
	w.cursor = cursor
	w.mu.Unlock()
}

func (w *hostGraphWatch) isClosed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closed
}

// ended is what a stream that cannot go on is told: the end of the file when the host ended it (the process was retired or the plugin closed it), the error of the context when the context ended, and
// otherwise the class of what failed. It is nil for a stream that can go on, when err is nil.
func (w *hostGraphWatch) ended(err error) error {
	switch {
	case w.process.isRetired() || w.isClosed():
		return io.EOF
	case w.life.Err() != nil:
		return w.life.Err()
	case err == nil:
		return nil
	}
	return hostGraphError(err)
}

// Close lets go of the watch. It is safe to call more than once, and after Recv returned an error.
func (w *hostGraphWatch) Close() error {
	w.mu.Lock()
	first := !w.closed
	w.closed = true
	w.mu.Unlock()
	w.cancel()
	if first {
		w.unwatch()
	}
	return nil
}

// unwatch lets go of the watch in the registry. It takes no slot, so that a plugin that cannot let go of what it took has no way to be refused for want of one.
func (w *hostGraphWatch) unwatch() {
	p := w.process
	admitted, err := p.server.admission.boundary.Admit(p.scope.Context(context.Background()), graphquery.OperationWatch, noTarget())
	if err != nil {
		return
	}
	// A watch that is already gone is no error of the registry, and a plugin that closed its stream has nobody to tell of one.
	_ = p.server.hub.Unwatch(admitted, p.principal, w.token)
}
