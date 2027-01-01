package resource

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// What the host itself keeps of a connection, beside its profile: the name a person gave it (connection_book_names.go) and its look
// (connection_looks.go). Each kind is one file in the plugin's store, written whole by writeStoreFile.
//
// A list reads pluginEntries.shown and takes no lock a change holds. The holder of pluginEntries.lock changes a plugin's file, and every
// change takes the same steps: wait for the lock until a deadline (the request's, or quitWait), see that the request is alive and the
// plugin runs, change the file, install the entries, let go. No wait leaves a goroutine behind. A stop does not need the lock to count: it
// says so first, and a change that began before it is called off at the last moment before it replaces or removes the file.
//
// The order of the locks: pluginEntries.lock, never under connectionBook.syncMu, then one of the leaves (connectionStore.mu, pluginEntries.mu,
// connectionLooks.proposing, which may be held for a look at connectionStore.mu, the image store's). The profile lock may be held for forget alone. No path that holds pluginEntries.lock
// takes syncMu: a change lets the lock go before it tells the windows. It may read pluginsMu and connsMu, whose holders wait for no
// pluginEntries.lock. The names' lock and the looks' lock are never held together.
const (
	// maxConnectionNames is the most names kept for one plugin, and maxConnectionNamesBytes the largest file of them that is written or
	// read. An earlier release moves a file past either aside.
	maxConnectionNames      = 4096
	maxConnectionNamesBytes = 4 << 20
	// connectionStoreQuitWait is how long a stop, a start, a removal and an uninstall wait for a change that is running.
	connectionStoreQuitWait = 3 * time.Second
)

var (
	// errStoreStopped says the plugin's backend has stopped: a change did not begin, or was called off before it touched the file.
	errStoreStopped = errors.New("the store of the plugin's connections is stopped")
	// errStoreUnread says what was saved earlier could not be read, so that nothing is saved over it.
	errStoreUnread = errors.New("the entries saved earlier could not be read")
)

// connectionStore is what the host keeps of the connections of every plugin, in one file for each plugin (storeKind).
type connectionStore[V any] struct {
	mu      sync.Mutex
	plugins map[string]*pluginEntries[V]
	storeFn func(pluginID string) (*appstate.ScopedRoot, error)
	logger  logging.Logger
	// write replaces a file of a plugin's store with data, unless cancelled says the write is not wanted any more; tests replace it.
	write        func(root *appstate.ScopedRoot, name string, data []byte, cancelled func() bool) (committed bool, err error)
	maxFileBytes int
	// quitWait is how long a caller with no request of its own waits for the plugin's lock; tests lower it.
	quitWait time.Duration
	kind     storeKind[V]
}

// storeKind is what one kind of store differs in.
type storeKind[V any] struct {
	// file is the name of the file in a plugin's store, and entries is what the log calls what it holds.
	file, entries string
	// maxEntries is the most entries kept for one plugin, and maxBytes the largest file that is written or read.
	maxEntries, maxBytes int
	encode               func(entries map[string]V) ([]byte, error)
	// decode answers the entries of a file and how many were left out; an error says the file is not one that this version wrote.
	decode func(data []byte, limit int) (map[string]V, int, error)
	// notSaved and tooMany are the errors of a change that a person asked for, in the host's own words.
	notSaved func(cause error) error
	tooMany  func() error
	// hold, when there is one, is told every entry that the file or a list may refer to, before a change and after it.
	hold func(pluginID string, entries ...map[string]V)
}

func newConnectionStore[V any](logger logging.Logger, storeFn func(pluginID string) (*appstate.ScopedRoot, error), kind storeKind[V]) *connectionStore[V] {
	return &connectionStore[V]{
		mu: sync.Mutex{}, plugins: make(map[string]*pluginEntries[V]), storeFn: storeFn, logger: logger,
		write: writeStoreFileUnless, maxFileBytes: kind.maxBytes, quitWait: connectionStoreQuitWait, kind: kind,
	}
}

// pluginEntries is what is kept for one plugin.
type pluginEntries[V any] struct {
	// lock orders the plugin's file: its read, every change and its erasure, across their disk I/O. It is a one-slot semaphore rather
	// than a mutex so that a wait for it can end (acquire).
	lock chan struct{}
	// shown is what a list says: nil until the file has been read, and then a map that nothing changes after it is installed.
	shown atomic.Pointer[map[string]V]
	// stopped says the plugin's backend has stopped, and stops counts its stops: a change that began before a stop is called off, even
	// if the plugin has started again since. A stop sets both without the lock, so that it can always say so.
	stopped atomic.Bool
	stops   atomic.Uint64
	// told says a failed read of the file was reported, so that it is reported once. Guarded by lock.
	told bool
	// mu guards removed and is held for nothing else: no I/O under it, and no wait for lock. removed holds the connections whose removal
	// has not taken their entries away yet (the plugin was stopped, or the file could not be saved).
	mu      sync.Mutex
	removed map[string]struct{}
}

// existing is the entries of a plugin the host has heard of, or nil. It makes none: a list names whatever plugin it is asked about.
func (n *connectionStore[V]) existing(pluginID string) *pluginEntries[V] {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.plugins[pluginID]
}

// pluginOf is the entries of a plugin, made if there are none: a plugin that starts, and a change or a removal for one, make them.
func (n *connectionStore[V]) pluginOf(pluginID string) *pluginEntries[V] {
	n.mu.Lock()
	defer n.mu.Unlock()
	p := n.plugins[pluginID]
	if p == nil {
		p = new(pluginEntries[V])
		p.lock = make(chan struct{}, 1)
		p.removed = make(map[string]struct{})
		n.plugins[pluginID] = p
	}
	return p
}

// acquire takes the plugin's lock, waiting until ctx ends; it answers ctx's error if ctx had ended. The caller lets go with release.
func (p *pluginEntries[V]) acquire(ctx context.Context) error {
	select {
	case p.lock <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		p.release()
		return err
	}
	return nil
}

func (p *pluginEntries[V]) release() { <-p.lock }

// overtaken says the plugin has stopped, or has stopped since a change began at stops: that change must not touch the file.
func (p *pluginEntries[V]) overtaken(stops uint64) bool {
	return p.stopped.Load() || p.stops.Load() != stops
}

// lockFor is acquire for a caller with no request: it waits for quitWait at most, and says in the log that it gave up.
func (n *connectionStore[V]) lockFor(p *pluginEntries[V], what string) error {
	ctx, cancel := context.WithTimeout(context.Background(), n.quitWait)
	defer cancel()
	err := p.acquire(ctx)
	if err != nil {
		n.logger.Warnw(context.Background(), "saved connection "+n.kind.entries+" were still being written; the wait for them was given up", "waitedFor", what)
	}
	return err
}

// of is what is kept of the connections of a plugin, by connection ID: a map nothing may change, and nil when there are none.
// It says what the plugin's start read and what a change has saved since: it takes no lock that a change holds and touches no disk, so
// a list never waits.
func (n *connectionStore[V]) of(pluginID string) map[string]V {
	if shown := n.current(pluginID); shown != nil {
		return *shown
	}
	return nil
}

// current is what of reads: another pointer after every change, and nil when nothing has been read.
func (n *connectionStore[V]) current(pluginID string) *map[string]V {
	if p := n.existing(pluginID); p != nil {
		return p.shown.Load()
	}
	return nil
}

// start is what the start of a plugin does: it accepts changes for the plugin again, reads its file before the first list of its
// connections, and takes away the entries of the connections that were removed while it was stopped. The first needs no lock. For the
// rest it waits for quitWait at most; a change that gets the lock later reads the file itself.
func (n *connectionStore[V]) start(pluginID string) {
	p := n.pluginOf(pluginID)
	p.stopped.Store(false)
	if n.lockFor(p, "the start of the plugin") == nil {
		defer p.release()
		n.readLocked(p, pluginID, p.stops.Load())
		_ = n.flushLocked(p, pluginID)
	}
}

// settle is what the stop of a plugin does: it refuses every change that has not begun, calls off the one that is running before it
// touches the file, and waits for quitWait at most for the lock, so that no change is writing under the store when the plugin's update
// moves it. A disk that hangs does not hold the stop up.
func (n *connectionStore[V]) settle(pluginID string) {
	if p := n.existing(pluginID); p != nil {
		p.stopped.Store(true)
		p.stops.Add(1)
		if n.lockFor(p, "the stop of the plugin") == nil {
			p.release()
		}
	}
}

// erase is what an uninstall does, after the stop: the plugin's entries go, in memory and on disk, after any change that is running. An
// uninstall that waits for quitWait in vain is answered with an error, and is tried again.
func (n *connectionStore[V]) erase(pluginID string) error {
	p := n.existing(pluginID)
	if p == nil {
		return nil
	}
	if err := n.lockFor(p, "the uninstall of the plugin"); err != nil {
		return err
	}
	defer p.release()
	p.shown.Store(nil)
	p.mu.Lock()
	clear(p.removed)
	p.mu.Unlock()
	return n.removeFile(pluginID, nil)
}

// readLocked reads the plugin's file unless that has succeeded already. The caller holds the lock, and stops is the count of stops at
// which its change began. A read that fails leaves the entries unread, so that nothing is saved over a file that could not be read, and is
// reported once; one that the plugin's stop calls off before it moves the file aside is neither.
func (n *connectionStore[V]) readLocked(p *pluginEntries[V], pluginID string, stops uint64) {
	if p.shown.Load() != nil {
		return
	}
	entries, err := n.read(pluginID, func() bool { return p.overtaken(stops) })
	if errors.Is(err, errStoreStopped) {
		return
	}
	if err != nil {
		if !p.told {
			p.told = true
			n.logger.Warnw(context.Background(), "saved connection "+n.kind.entries+" could not be read; the defaults are shown until they can be",
				"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
		}
		return
	}
	p.told = false
	p.shown.Store(&entries)
	n.holding(pluginID, entries)
}

// read is what the plugin's file holds: nothing for a plugin with no file or no store. A file that this version did not write is moved
// aside, unless cancelled says the plugin has stopped, and counts as empty, and an entry of one that is good is left out when it is not
// one; a failure to read is returned.
func (n *connectionStore[V]) read(pluginID string, cancelled func() bool) (map[string]V, error) {
	empty := map[string]V{}
	root, err := n.storeFn(pluginID)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return empty, nil
		}
		return nil, err
	}
	data, found, err := readStoredEntries(root, n.kind.file, n.maxFileBytes)
	if err != nil {
		return nil, err
	}
	if !found {
		return empty, nil
	}
	entries, leftOut, err := n.kind.decode(data, n.maxFileBytes)
	if err != nil {
		if cancelled() {
			return nil, errStoreStopped
		}
		moved, quarantineErr := root.Quarantine(n.kind.file)
		if quarantineErr != nil {
			return nil, quarantineErr
		}
		n.logger.Warnw(context.Background(), "saved connection "+n.kind.entries+" could not be used; moved aside, and the defaults are shown",
			"pluginID", pluginID, "quarantine", moved, "errorClass", telemetryutil.ErrorClass(err))
		return empty, nil
	}
	if leftOut > 0 {
		n.logger.Warnw(context.Background(), "saved connection "+n.kind.entries+" held entries that this version does not accept; they are left out and the others are shown",
			"pluginID", pluginID, "leftOut", leftOut)
	}
	return entries, nil
}

// readStoredEntries reads the plugin's file, up to one byte more than limit so that a file past it is known to be.
func readStoredEntries(root *appstate.ScopedRoot, name string, limit int) ([]byte, bool, error) {
	file, err := root.OpenFile(name, os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	// Closed before any rename of the file: Windows refuses to move one that is open.
	h3Close(file, "connection_store_close")
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// commitLocked makes next the plugin's entries: in the file, and then in what a list says, unless the plugin has stopped since a change
// that began at stops did. The caller holds the lock.
func (n *connectionStore[V]) commitLocked(p *pluginEntries[V], pluginID string, stops uint64, next map[string]V) error {
	if len(next) > n.kind.maxEntries {
		return n.kind.tooMany()
	}
	shown := *p.shown.Load()
	n.holding(pluginID, shown, next)
	if err := n.persist(pluginID, next, func() bool { return p.overtaken(stops) }); err != nil {
		n.holding(pluginID, shown)
		return err
	}
	p.shown.Store(&next)
	n.holding(pluginID, next)
	return nil
}

func (n *connectionStore[V]) holding(pluginID string, entries ...map[string]V) {
	if n.kind.hold != nil {
		n.kind.hold(pluginID, entries...)
	}
}

// change replaces the plugin's entries with what edit makes of them. edit is given a map that it must not change and answers another,
// or the same one for no change; it runs with the plugin's lock held. A write that fails changes nothing. change answers
// errStoreStopped when the plugin has stopped, or stops before the file is replaced, and the request's error when it ended first. The
// removals recorded before are done first, so that an entry made for a connection that has come back is not taken away by a removal
// that was waiting, and a failure to do them is its failure.
func (n *connectionStore[V]) change(ctx context.Context, pluginID string, edit func(entries map[string]V) (map[string]V, bool, error)) (bool, error) {
	p := n.pluginOf(pluginID)
	if err := p.acquire(ctx); err != nil {
		return false, err
	}
	defer p.release()
	stops := p.stops.Load()
	if p.overtaken(stops) {
		return false, errStoreStopped
	}
	if err := n.flushLocked(p, pluginID); err != nil {
		return false, err
	}
	n.readLocked(p, pluginID, stops)
	shown := p.shown.Load()
	if shown == nil {
		if p.overtaken(stops) {
			return false, errStoreStopped
		}
		return false, n.kind.notSaved(errStoreUnread)
	}
	next, changed, err := edit(*shown)
	if err != nil || !changed {
		return false, err
	}
	if err = n.commitLocked(p, pluginID, stops, next); err != nil {
		return false, err
	}
	return true, nil
}

// forget records that the removal of a connection has committed: its entry goes at the next flush. It does no I/O and waits for no lock
// that is held across I/O, so the profile lock can be held while it runs.
func (n *connectionStore[V]) forget(pluginID, connectionID string) {
	p := n.pluginOf(pluginID)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.removed[connectionID] = struct{}{}
}

// flush takes the entries of the removed connections away, if it can: it waits for the plugin's lock for quitWait at most. What it cannot
// do now (the plugin is stopped, a write that hangs holds the lock, the file could not be saved) is done by the next flush, which a
// plugin's start, every removal and every change make. An entry that is left is only what a connection with that ID will have if one
// comes back.
func (n *connectionStore[V]) flush(pluginID string) {
	p := n.pluginOf(pluginID)
	if n.lockFor(p, "the removal of a connection") == nil {
		defer p.release()
		_ = n.flushLocked(p, pluginID)
	}
}

// flushLocked is flush with the lock held: it saves the entries without those of the removed connections, if the plugin runs, and then
// forgets the removals it saw (one that came in meanwhile stays). A save that fails is logged and answered, and leaves them all.
func (n *connectionStore[V]) flushLocked(p *pluginEntries[V], pluginID string) error {
	stops := p.stops.Load()
	p.mu.Lock()
	pending := maps.Clone(p.removed)
	p.mu.Unlock()
	if p.overtaken(stops) || len(pending) == 0 {
		return nil
	}
	n.readLocked(p, pluginID, stops)
	shown := p.shown.Load()
	if shown == nil {
		return nil
	}
	next := maps.Clone(*shown)
	for id := range pending {
		delete(next, id)
	}
	if len(next) < len(*shown) {
		if err := n.commitLocked(p, pluginID, stops, next); err != nil {
			n.logger.Warnw(context.Background(), "the entries of removed connections could not be erased from the saved connection "+n.kind.entries,
				"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for id := range pending {
		delete(p.removed, id)
	}
	return nil
}

// persist makes entries the file of the plugin's store: all of it, or no file for no entries. A change that cancelled calls off, before the
// file is replaced or removed, changes nothing and answers errStoreStopped.
func (n *connectionStore[V]) persist(pluginID string, entries map[string]V, cancelled func() bool) error {
	if len(entries) == 0 {
		return n.failure(n.removeFile(pluginID, cancelled))
	}
	data, err := n.kind.encode(entries)
	if err != nil {
		return n.failure(err)
	}
	if len(data) > n.maxFileBytes {
		return n.kind.tooMany()
	}
	root, err := n.storeFn(pluginID)
	if err != nil {
		return n.failure(err)
	}
	// A rename that took effect is the write: only the directory entry's durability is left unknown.
	committed, writeErr := n.write(root, n.kind.file, data, cancelled)
	if committed {
		return nil
	}
	if errors.Is(writeErr, errStoreWriteCancelled) {
		return errStoreStopped
	}
	return n.failure(writeErr)
}

// removeFile removes the file of a plugin, unless cancelled (when it is not nil) says the plugin has stopped. A plugin whose store is
// gone has nothing left to remove.
func (n *connectionStore[V]) removeFile(pluginID string, cancelled func() bool) error {
	root, err := n.storeFn(pluginID)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if cancelled != nil && cancelled() {
		return errStoreStopped
	}
	if err = root.Remove(n.kind.file); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, os.ErrClosed) {
		return err
	}
	return nil
}

// failure is the error of a write that failed, in the host's own words: the cause stays attached for the log. A stop is not a failure.
func (n *connectionStore[V]) failure(err error) error {
	if err == nil || errors.Is(err, errStoreStopped) {
		return err
	}
	return n.kind.notSaved(err)
}
