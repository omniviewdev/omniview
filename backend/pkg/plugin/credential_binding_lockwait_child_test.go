package plugin

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gofrs/flock"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// A start that has to read the host's bindings of its connection waits for the credential store when another handle holds the lock
// of its directory (another process of the host, a backup tool): the real controller, the real plugin process, a real store file. Every
// start leaves the wait when its own context ends, whoever is ahead of it, and the start fails closed: the plugin is not asked for it
// and nothing is attached.

// loadAsked is the controller's hook with a note of each start that is about to load the bindings of its connection.
type loadAsked struct {
	*bindingHook
	asked chan string
}

func (l *loadAsked) LoadCredentialBindings(ctx context.Context, pluginID, connectionID string) error {
	l.asked <- connectionID
	return l.bindingHook.LoadCredentialBindings(ctx, pluginID, connectionID)
}

// listNoted is a store with a note of the first time that records are listed or read from it, whether the list that is asked for
// tells the records that cannot be read or fails for them.
type listNoted struct {
	recordStore
	listed chan struct{}
	once   *sync.Once
}

func (s *listNoted) List(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	s.once.Do(func() { close(s.listed) })
	return s.recordStore.List(ctx, owner, kind)
}

func (s *listNoted) Get(ctx context.Context, id string) (credentialstore.Record, error) {
	s.once.Do(func() { close(s.listed) })
	return s.recordStore.Get(ctx, id)
}

func (s *listNoted) ListWithDamaged(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	s.once.Do(func() { close(s.listed) })
	return s.recordStore.ListWithDamaged(ctx, owner, kind)
}

// noteFirstList puts a note on the stores that the chain's records are given, which closes the channel that this returns the first time
// that records are listed or read from one: the first start is in the store by then.
func noteFirstList(c *bindingChain) <-chan struct{} {
	listed, once := make(chan struct{}), &sync.Once{}
	source := c.records.storeFor
	c.records.storeFor = func(ctx context.Context) (recordStore, error) {
		store, err := source(ctx)
		if err != nil {
			return nil, err
		}
		return &listNoted{recordStore: store, listed: listed, once: once}, nil
	}
	return listed
}

// holdStoreLock takes the lock of the store's directory through a descriptor of its own, as a second handle on the store does, and
// returns what lets it go. The test lets it go when it ends, whatever happened.
func holdStoreLock(t *testing.T, c *bindingChain) func() {
	t.Helper()
	lock := flock.New(filepath.Join(c.cf.svc.Root(), credentialLockFile))
	require.NoError(t, lock.Lock())
	var once sync.Once
	release := func() { once.Do(func() { require.NoError(t, lock.Unlock()) }) }
	t.Cleanup(release)
	return release
}

// startUnder is the start of a connection as a window or the plugin's own start makes it, with the context of the caller.
func startUnder(ctx context.Context, c *bindingChain, connection string) error {
	_, err := c.ctrl.StartConnection(ctx, credentialPluginID, connection)
	return err
}

// requireNoneReturned requires that none of the starts has returned yet.
func requireNoneReturned(t *testing.T, starts map[string]chan error) {
	t.Helper()
	for name, answer := range starts {
		select {
		case err := <-answer:
			require.FailNow(t, "a start returned before its context ended and the lock was let go", "%s: %v", name, err)
		default:
		}
	}
}

// A start with no deadline waits for the lock as long as it is held, and goes on when it is let go. The starts that come after it, each
// with a context of its own, leave when their own contexts end, in whatever order those end, and not before: they do not queue behind
// the one that has no deadline, nor behind each other. What they leave is no start of the plugin: nothing was attached for them and the
// plugin made no client for them. It holds for the first read of a run, which is made by the first start of the plugin, and for the
// check of a connection that is bound, which every start of one makes.
func TestEveryStartThatWaitsForTheStoreLeavesWhenItsOwnContextEndsAndOneWithNoDeadlineGoesOnWhenTheLockIsLet(t *testing.T) {
	for name, prime := range map[string]func(*bindingChain){
		"the first read of a run": func(*bindingChain) {},
		"the check of a bound connection after the plugin's bindings were read": func(n *bindingChain) {
			require.NoError(t, n.start("conn-2"))
			require.NoError(t, n.stop("conn-2"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newLoadedBindingChain(t, true)
			id := c.enter("secret-1")
			c.set("conn-1", id)
			c.set("conn-2", id)
			n := c.restart() // A new run of the host: nothing of the plugin's bindings is in memory.
			asked := &loadAsked{bindingHook: n.questions, asked: make(chan string, 8)}
			n.setHook(asked)
			prime(n)
			attached, made := len(n.observer.attaches()), len(n.plugin())
			listed := noteFirstList(n)
			release := holdStoreLock(t, n)

			noDeadline := make(chan error, 1)
			starts := map[string]chan error{"no deadline": noDeadline}
			go func() { noDeadline <- startUnder(n.hostContext(), n, "conn-1") }()
			receive(t, listed, "the first start to be in the store")
			for len(asked.asked) > 0 {
				<-asked.asked
			}
			ends := map[string]context.CancelFunc{}
			for _, wait := range []struct{ name, connection string }{{"first", "conn-2"}, {"second", "conn-1"}, {"third", "conn-2"}} {
				ctx, end := context.WithCancel(n.hostContext())
				answer := make(chan error, 1)
				ends[wait.name], starts[wait.name] = end, answer
				go func() { answer <- startUnder(ctx, n, wait.connection) }()
				receive(t, asked.asked, "the start to be about to load the bindings of its connection")
			}
			requireNoneReturned(t, starts)

			for _, which := range []string{"second", "third", "first"} {
				ends[which]()
				require.ErrorIs(t, receive(t, starts[which], "the start whose context ended: "+which), context.Canceled)
				delete(starts, which)
				requireNoneReturned(t, starts)
			}

			release()
			require.NoError(t, receive(t, noDeadline, "the start that has no deadline, once the lock is let go"))
			require.Len(t, n.observer.attaches(), attached+1, "nothing was attached for the starts whose contexts ended")
			require.Len(t, n.plugin(), made+1, "and the plugin made no client for them")
			require.Equal(t, "ok:1:"+digestOf("secret-1"), n.check("conn-1"))
		})
	}
}

// A start that needs nothing of the store does not wait for it: the plugin's bindings were read, and the connection is bound to
// nothing.
func TestAStartThatNeedsNoRecordOfTheStoreIsNotHeldUpByTheLockOfItsDirectory(t *testing.T) {
	c := newLoadedBindingChain(t, true)
	c.set("conn-1", c.enter("secret-1"))
	n := c.restart()
	require.NoError(t, n.start("conn-1"), "the plugin's bindings are read by the first start of the run")
	release := holdStoreLock(t, n)
	started := make(chan error, 1)

	go func() { started <- startUnder(n.hostContext(), n, "conn-3") }()

	require.NoError(t, receive(t, started, "a start of a connection that is bound to nothing, while the lock is held"))
	release()
}

// A start that is behind a writer of the store, which waits for the lock with no deadline and holds the store's own mutex while it
// does, leaves when its own context ends: the start is not queued on a mutex that no context can end the wait for.
func TestAStartThatIsBehindAWriterOfTheStoreWithNoDeadlineLeavesWhenItsOwnContextEnds(t *testing.T) {
	c := newLoadedBindingChain(t, true)
	id := c.enter("secret-1")
	c.set("conn-1", id)
	n := c.restart()
	asked := &loadAsked{bindingHook: n.questions, asked: make(chan string, 4)}
	n.setHook(asked)
	require.NoError(t, n.start("conn-1"), "the plugin's bindings are read by the first start of the run")
	require.NoError(t, n.stop("conn-1"))
	<-asked.asked
	listed := noteFirstList(n)
	release := holdStoreLock(t, n)
	written := make(chan error, 1)
	go func() {
		_, err := n.pm.SetCredentialBinding(n.hostContext(), credentialPluginID, "conn-2", api, id, BindingApplyAtNextStart)
		written <- err
	}()
	receive(t, listed, "the writer to be in the store")
	ctx, end := context.WithCancel(n.hostContext())
	started := make(chan error, 1)
	go func() { started <- startUnder(ctx, n, "conn-1") }()
	receive(t, asked.asked, "the start to be about to load the bindings of its connection")
	select {
	case err := <-started:
		require.FailNow(t, "the start returned before its context ended", "%v", err)
	case err := <-written:
		require.FailNow(t, "the writer returned while the lock was held", "%v", err)
	default:
	}

	end()

	require.ErrorIs(t, receive(t, started, "the start whose context ended"), context.Canceled)
	release()
	require.NoError(t, receive(t, written, "the writer, once the lock is let go"))
	require.NoError(t, n.start("conn-1"), "and the start that follows goes through")
}
