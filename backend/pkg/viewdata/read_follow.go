package viewdata

import (
	"context"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// ChangeWatcher is what a follow of changes asks of the graph hub, for the one principal that follows: the host admits each read as the hub's service admits a window's. It never tells a
// window: a follow is held by a goroutine of the host, and the hub says what changed when it is asked.
type ChangeWatcher interface {
	// Watch takes a watch of the changes. It asks for no nudge: nothing is told to a window, and the follow reads the watch itself.
	Watch(ctx context.Context, changes graphquery.WatchChanges) (graphquery.Watch, error)
	// Next waits for a change after the cursor, loss of coverage or cancellation. It never polls.
	Next(ctx context.Context, token, cursor string) (graphquery.Delta, error)
	// Unwatch releases the opener's token even after read permission lapses.
	Unwatch(ctx context.Context, token string) error
}

// FollowChanges holds one watch of the hub for the changes, and calls changed(nil) each time the hub says that something in what the watch follows changed: a change of a resource, of the edges
// or keys that join it, a run of an action that touched one of them, or that the watcher must read what it follows again (a reset), which an owner of a read of it treats as a change. A
// delta that says none of these is quiet, and tells nobody. A delta that says that it has another page is read at once, from where it left off.
//
// changed(err) is called once, with the error of the read, if the watch ends on its own (it was let go of, its owner was retired, or the hub refused the read); after it nothing is called. The
// stop that it returns ends the follow: it ends the wait that the read is in, waits for the goroutine that runs it, and lets go of the watch. It is safe to call more than once. changed is
// called with no lock of the follow held, by the goroutine of the follow, and must not stop the follow.
func FollowChanges(ctx context.Context, watcher ChangeWatcher, changes graphquery.WatchChanges, changed func(error)) (func(), error) {
	watched, err := watcher.Watch(ctx, changes)
	if err != nil {
		return nil, err
	}
	loop, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = watcher.Unwatch(context.WithoutCancel(ctx), watched.Token) }()
		cursor := watched.Cursor
		for {
			delta, readErr := watcher.Next(loop, watched.Token, cursor)
			if loop.Err() != nil {
				return
			}
			if readErr != nil {
				changed(readErr)
				return
			}
			if delta.Cursor != "" {
				cursor = delta.Cursor
			}
			if deltaChanged(delta) {
				changed(nil)
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}, nil
}

// deltaChanged says that a delta tells a follower something: a change of any kind that the hub reports, or a reset.
func deltaChanged(d graphquery.Delta) bool {
	return d.Reset != nil || len(d.Nodes) > 0 || len(d.Edges) > 0 || len(d.Keys) > 0 || len(d.Runs) > 0
}
