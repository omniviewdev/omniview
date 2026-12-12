package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const authorityLegacyFixture = `[{"plugin":"p","connection":"first/雪","provider":"native","resourceType":"objects","authority":"local:first"},{"plugin":"p","connection":"other","provider":"native","resourceType":"objects","authority":"local:other"}]`

func TestAuthorityMigratesOnlyChangedRouteAndPreservesRetirement(t *testing.T) {
	store, err := appstate.NewTestService(t).PluginStore("migration")
	require.NoError(t, err)
	require.NoError(t, store.WriteFile(authorityStoreName, []byte(authorityLegacyFixture), 0o600))
	first, other := authorityConnection{"p", "first/雪"}, authorityConnection{"p", "other"}
	firstFile, otherFile := authorityRoutePath(first), authorityRoutePath(other)
	resolver, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	require.True(t, resolver.Matches(first.plugin, first.connection, "native", "objects", "local:first"))
	_, published := resolver.Bound(first.plugin, first.connection, "native", "objects")
	require.False(t, published, "loading restart proof must not admit a previous source's authority")
	_, err = store.Stat(authorityRouteDir)
	require.ErrorIs(t, err, os.ErrNotExist, "opening legacy state is read-only")

	catalog := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"objects": nil, "added": nil})
	assignments, err := resolver.ObserveCatalog(first.plugin, first.connection, catalog)
	require.NoError(t, err)
	require.Equal(t, "local:first", assignments["objects"].Authority)
	_, err = store.Stat(firstFile)
	require.NoError(t, err)
	_, err = store.Stat(otherFile)
	require.ErrorIs(t, err, os.ErrNotExist, "an unrelated route must remain unmigrated")

	require.NoError(t, resolver.InvalidateConnection(first.plugin, first.connection))
	require.NoError(t, store.WriteFile(firstFile+".tmp", []byte("incomplete stage"), 0o600))
	restarted, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	_, err = store.Stat(firstFile + ".tmp")
	require.ErrorIs(t, err, os.ErrNotExist, "restart must discard an uncommitted stage")
	require.False(t, restarted.Matches(first.plugin, first.connection, "native", "objects", "local:first"))
	require.True(t, restarted.Matches(other.plugin, other.connection, "native", "objects", "local:other"))
	assignedAgain, err := restarted.ObserveCatalog(first.plugin, first.connection, catalog)
	require.NoError(t, err)
	require.NotEqual(t, "local:first", assignedAgain["objects"].Authority)
	legacy, err := store.ReadFile(authorityStoreName)
	require.NoError(t, err)
	if !bytes.Equal(legacy, []byte(authorityLegacyFixture)) {
		t.Fatal("v1 is never rewritten by the route store")
	}
}

func TestAuthorityCorruptRouteNeverFallsBackToLegacy(t *testing.T) {
	for name, data := range map[string]string{
		"empty":       "",
		"wrong route": `{"plugin":"p","connection":"other","bindings":[]}`,
		"null rows":   `{"plugin":"p","connection":"first/雪","bindings":null}`,
		"duplicate":   `{"plugin":"p","connection":"first/雪","bindings":[{"provider":"native","resourceType":"objects","authority":"local:a"},{"provider":"native","resourceType":"objects","authority":"local:b"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			store, err := appstate.NewTestService(t).PluginStore("corruption")
			require.NoError(t, err)
			require.NoError(t, store.WriteFile(authorityStoreName, []byte(authorityLegacyFixture), 0o600))
			require.NoError(t, store.MkdirAll(authorityRouteDir, 0o700))
			first := authorityConnection{"p", "first/雪"}
			require.NoError(t, store.WriteFile(authorityRoutePath(first), []byte(data), 0o600))
			resolver, err := NewAuthorityResolver(store)
			require.NoError(t, err, "the corrupted route body is read on demand")
			catalog := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"objects": nil})
			_, err = resolver.ObserveCatalog(first.plugin, first.connection, catalog)
			require.Error(t, err)
			require.False(t, resolver.Matches(first.plugin, first.connection, "native", "objects", "local:first"))
			require.True(t, resolver.Matches("p", "other", "native", "objects", "local:other"))
		})
	}
}

func TestAuthorityRouteStoreEnforcesAggregateByteLimit(t *testing.T) {
	store, err := appstate.NewTestService(t).PluginStore("sparse-routes")
	require.NoError(t, err)
	require.NoError(t, store.MkdirAll(authorityRouteDir, 0o700))
	for _, key := range []authorityConnection{{"p", "a"}, {"p", "b"}} {
		file, openErr := store.OpenFile(authorityRoutePath(key), os.O_CREATE|os.O_RDWR, 0o600)
		require.NoError(t, openErr)
		require.NoError(t, file.Truncate(maxAuthorityStoreBytes/2+1))
		require.NoError(t, file.Close())
	}
	_, err = NewAuthorityResolver(store)
	require.ErrorContains(t, err, "route store limit exceeded")
}

type authorityStoreFault struct {
	authorityFileStore
	denyOpen     string
	beforeOpen   func(string)
	beforeRename func(string) error
	beforeRemove func(string) error
}

var errAuthoritySync = errors.New("uncertain authority directory flush")

func (r *authorityStoreFault) OpenFile(name string, flag int, mode os.FileMode) (*os.File, error) {
	if r.beforeOpen != nil {
		r.beforeOpen(name)
	}
	if name == r.denyOpen {
		return nil, errAuthoritySync
	}
	return r.authorityFileStore.OpenFile(name, flag, mode)
}

func (r *authorityStoreFault) Rename(from, to string) error {
	if r.beforeRename != nil {
		if err := r.beforeRename(to); err != nil {
			return err
		}
	}
	return r.authorityFileStore.Rename(from, to)
}

func (r *authorityStoreFault) Remove(path string) error {
	if r.beforeRemove != nil {
		if err := r.beforeRemove(path); err != nil {
			return err
		}
	}
	return r.authorityFileStore.Remove(path)
}

func TestAuthorityFirstMutationSyncsParentAfterRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not flush read-only directory handles")
	}
	store, err := appstate.NewTestService(t).PluginStore("parent-sync")
	require.NoError(t, err)
	resolver, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	fault := &authorityStoreFault{authorityFileStore: store, denyOpen: "."}
	resolver.root = fault
	catalog := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"objects": nil})
	_, err = resolver.ObserveCatalog("p", "route", catalog)
	require.ErrorIs(t, err, errAuthoritySync)
	_, err = store.Stat(authorityRouteDir)
	require.NoError(t, err, "mkdir completed before the failed parent sync")

	restarted, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	restarted.root = fault
	_, err = restarted.ObserveCatalog("p", "route", catalog)
	require.ErrorIs(t, err, errAuthoritySync, "directory lookup after process restart is not a durability barrier")
	path := authorityRoutePath(authorityConnection{"p", "route"})
	_, err = store.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist)
	fault.denyOpen = ""
	_, err = restarted.ObserveCatalog("p", "route", catalog)
	require.NoError(t, err)

	retiring, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	fault.denyOpen, retiring.root = ".", fault
	require.ErrorIs(t, retiring.InvalidateConnection("p", "route"), errAuthoritySync, "removal is also a mutation")
	_, err = store.Stat(path)
	require.NoError(t, err)
	fault.denyOpen = ""
	require.NoError(t, retiring.InvalidateConnection("p", "route"))
}

func TestAuthorityRetriesUncertainRename(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not flush read-only directory handles")
	}
	store, err := appstate.NewTestService(t).PluginStore("directory-sync")
	require.NoError(t, err)
	resolver, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	first, err := resolver.ObserveCatalog("p", "route", authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"objects": nil}))
	require.NoError(t, err)
	fault := &authorityStoreFault{authorityFileStore: store, denyOpen: authorityRouteDir}
	resolver.root = fault
	replacement := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"replacement": nil})
	_, err = resolver.ObserveCatalog("p", "route", replacement)
	require.ErrorIs(t, err, errAuthoritySync)
	path := authorityRoutePath(authorityConnection{"p", "route"})
	persisted, err := store.ReadFile(path)
	require.NoError(t, err)
	var record authorityRouteRecord
	require.NoError(t, json.Unmarshal(persisted, &record))
	require.Len(t, record.Bindings, 1)
	proposed := record.Bindings[0].Authority

	require.False(t, resolver.Matches("p", "route", "native", "objects", first["objects"].Authority))
	require.False(t, resolver.Matches("p", "route", "native", "replacement", proposed))
	_, err = resolver.ObserveCatalog("p", "route", replacement)
	require.ErrorIs(t, err, errAuthoritySync)
	_, admitted := resolver.Bound("p", "route", "native", "replacement")
	require.False(t, admitted)

	fault.denyOpen = path
	_, err = resolver.ObserveCatalog("p", "route", replacement)
	require.ErrorIs(t, err, errAuthoritySync, "recovery must verify the renamed record")
	require.False(t, resolver.Matches("p", "route", "native", "replacement", proposed))

	fault.denyOpen = ""
	resolved, err := resolver.ObserveCatalog("p", "route", replacement)
	require.NoError(t, err)
	require.Equal(t, proposed, resolved["replacement"].Authority, "retry must reconcile the committed record, not mint another ID")
	require.True(t, resolver.Matches("p", "route", "native", "replacement", proposed))
}

func TestAuthorityRetriesUncertainLegacyTombstone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not flush read-only directory handles")
	}
	store, err := appstate.NewTestService(t).PluginStore("tombstone-sync")
	require.NoError(t, err)
	require.NoError(t, store.WriteFile(authorityStoreName, []byte(authorityLegacyFixture), 0o600))
	resolver, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	fault := &authorityStoreFault{authorityFileStore: store, denyOpen: authorityRouteDir}
	resolver.root = fault
	require.ErrorIs(t, resolver.InvalidateConnection("p", "first/雪"), errAuthoritySync)
	require.False(t, resolver.Matches("p", "first/雪", "native", "objects", "local:first"))
	require.True(t, resolver.Matches("p", "other", "native", "objects", "local:other"))
	require.ErrorIs(t, resolver.InvalidateConnection("p", "first/雪"), errAuthoritySync)
	fault.denyOpen = ""
	require.NoError(t, resolver.InvalidateConnection("p", "first/雪"))

	reopened, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	require.False(t, reopened.Matches("p", "first/雪", "native", "objects", "local:first"))
	catalog := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"objects": nil})
	resolved, err := reopened.ObserveCatalog("p", "first/雪", catalog)
	require.NoError(t, err)
	require.NotEqual(t, "local:first", resolved["objects"].Authority)
}

func TestAuthorityRetriesAfterStageCleanupFailure(t *testing.T) {
	store, err := appstate.NewTestService(t).PluginStore("stage-cleanup")
	require.NoError(t, err)
	resolver, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	catalog := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"objects": nil})
	first, err := resolver.ObserveCatalog("p", "route", catalog)
	require.NoError(t, err)
	fault := &authorityStoreFault{
		authorityFileStore: store,
		beforeRename:       func(string) error { return os.ErrPermission },
		beforeRemove:       func(string) error { return os.ErrPermission },
	}
	resolver.root = fault
	replacement := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"replacement": nil})
	_, err = resolver.ObserveCatalog("p", "route", replacement)
	require.ErrorIs(t, err, os.ErrPermission)
	require.True(t, resolver.Matches("p", "route", "native", "objects", first["objects"].Authority))
	temp := authorityRoutePath(authorityConnection{"p", "route"}) + ".tmp"
	_, err = store.Stat(temp)
	require.NoError(t, err, "the failed cleanup left a stage behind")

	fault.beforeRename, fault.beforeRemove = nil, nil
	second, err := resolver.ObserveCatalog("p", "route", replacement)
	require.NoError(t, err)
	require.False(t, resolver.Matches("p", "route", "native", "objects", first["objects"].Authority))
	require.True(t, resolver.Matches("p", "route", "native", "replacement", second["replacement"].Authority))
	_, err = store.Stat(temp)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestAuthorityCountsUnreadBindingsAndReservesQuotaAtomically(t *testing.T) {
	store, err := appstate.NewTestService(t).PluginStore("binding-quota")
	require.NoError(t, err)
	require.NoError(t, store.WriteFile(authorityStoreName, []byte(authorityLegacyFixture), 0o600))
	require.NoError(t, store.MkdirAll(authorityRouteDir, 0o700))
	// Keep the limit fixture to a few bounded records, not 65,535 files.
	rows := make([]authorityDiskBinding, 1024)
	for i := range rows {
		rows[i] = authorityDiskBinding{Provider: "native", ResourceType: strconv.Itoa(i), Authority: "local:fixture"}
	}
	tombstone := authorityConnection{"p", "first/雪"}
	tombstoneData, err := json.Marshal(authorityRouteRecord{Plugin: tombstone.plugin, Connection: tombstone.connection, Bindings: rows[:0]})
	require.NoError(t, err)
	require.NoError(t, store.WriteFile(authorityRoutePath(tombstone), tombstoneData, 0o600))
	// One unshadowed v1 binding and all v2 records leave exactly one slot.
	for remaining, i := maxAuthorityBindings-2, 0; remaining > 0; i++ {
		key := authorityConnection{"p", strconv.Itoa(i)}
		n := min(remaining, len(rows))
		data, marshalErr := json.Marshal(authorityRouteRecord{Plugin: key.plugin, Connection: key.connection, Bindings: rows[:n]})
		require.NoError(t, marshalErr)
		require.NoError(t, store.WriteFile(authorityRoutePath(key), data, 0o600))
		remaining -= n
	}
	resolver, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	fault := &authorityStoreFault{authorityFileStore: store, denyOpen: authorityRoutePath(authorityConnection{"p", "0"})}
	resolver.root = fault
	two := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"objects": nil, "extra": nil})
	_, err = resolver.ObserveCatalog("p", "contender", two)
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "unread routes consume binding quota on restart")
	one := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"objects": nil})
	_, err = resolver.ObserveCatalog("p", "contender", one)
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "unreadable records retain their conservative charge")
	require.True(t, resolver.Matches("p", "other", "native", "objects", "local:other"), "quota refinement cannot fence unrelated reads")
	fault.denyOpen = ""

	entered, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	path := authorityRoutePath(authorityConnection{"p", "winner"})
	fault.beforeRename = func(target string) error {
		if target == path {
			close(entered)
			<-release
			return os.ErrPermission
		}
		return nil
	}
	done := make(chan struct{})
	var winnerErr error
	go func() {
		defer close(done)
		_, winnerErr = resolver.ObserveCatalog("p", "winner", one)
	}()
	t.Cleanup(func() {
		resume()
		<-done
	})
	select {
	case <-entered:
	case <-done:
		t.Fatalf("the exact remaining slot was not available: %v", winnerErr)
	case <-time.After(time.Second):
		t.Fatal("quota reservation never reached the rename")
	}
	contenderDone := make(chan struct{})
	var contenderErr error
	go func() {
		defer close(contenderDone)
		_, contenderErr = resolver.ObserveCatalog("p", "contender", one)
	}()
	t.Cleanup(func() {
		resume()
		<-contenderDone
	})
	select {
	case <-contenderDone:
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(contenderErr), "an in-flight write reserves its quota without blocking other routes")
	case <-time.After(time.Second):
		t.Fatal("unrelated route waited for the staged write")
	}
	resume()
	<-done
	require.ErrorIs(t, winnerErr, os.ErrPermission)
	fault.beforeRename = nil
	_, err = resolver.ObserveCatalog("p", "winner", one)
	require.NoError(t, err, "a failed rename releases the reservation")

	if runtime.GOOS != "windows" {
		fault.denyOpen = authorityRouteDir
		require.ErrorIs(t, resolver.InvalidateConnection("p", "winner"), errAuthoritySync)
		_, admitted := resolver.Bound("p", "winner", "native", "objects")
		require.False(t, admitted)
		_, err = resolver.ObserveCatalog("p", "contender", one)
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "uncertain removal cannot release quota")
		fault.denyOpen = ""
	}
	require.NoError(t, resolver.InvalidateConnection("p", "winner"))
	_, err = resolver.ObserveCatalog("p", "contender", one)
	require.NoError(t, err, "durable retirement frees capacity for another route")
}

func TestAuthorityRouteSlotsSurviveChurnAndKeepLiveUsersPinned(t *testing.T) {
	store, err := appstate.NewTestService(t).PluginStore("route-churn")
	require.NoError(t, err)
	resolver, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	for i := range maxAuthorityBindings + 1 {
		require.NoError(t, resolver.InvalidateConnection("p", strconv.Itoa(i)), "empty routes must not consume a lifetime slot")
	}
	key := authorityConnection{"p", "route"}
	catalog := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"objects": nil})
	first, err := resolver.ObserveCatalog(key.plugin, key.connection, catalog)
	require.NoError(t, err)
	pinned, err := resolver.route(t.Context(), key)
	require.NoError(t, err)
	func() {
		defer resolver.releaseRoute(pinned)
		require.NoError(t, resolver.InvalidateConnection(key.plugin, key.connection))
		waiter, acquireErr := resolver.route(t.Context(), key)
		require.NoError(t, acquireErr)
		defer resolver.releaseRoute(waiter)
		require.Same(t, pinned, waiter, "a queued operation still owns the original route lock")
	}()
	reused, err := resolver.route(t.Context(), key)
	require.NoError(t, err)
	defer resolver.releaseRoute(reused)
	require.NotSame(t, pinned, reused, "durable retirement and the last user release reclaim the slot")
	next, err := resolver.ObserveCatalog(key.plugin, key.connection, catalog)
	require.NoError(t, err)
	require.NotEqual(t, first["objects"].Authority, next["objects"].Authority)
}

func TestAuthorityStopRetiresAtRouteLimitWithAbandonedStage(t *testing.T) {
	f := newAuthorityLifecycleFixture(t, nil)
	first := f.mustResolve()
	resolver := f.ctrl.finite.authorities[lifecyclePlugin]
	key := authorityConnection{lifecyclePlugin, lifecycleRoute}
	store := resolver.root
	path := authorityRoutePath(key)
	stage := path + ".tmp"
	// Model other live users in memory; only the final slot needs disk I/O.
	pinned := make([]*authorityRoute, 0, maxAuthorityBindings-1)
	defer func() {
		for _, route := range pinned {
			resolver.releaseRoute(route)
		}
	}()
	for i := range maxAuthorityBindings - 1 {
		route, acquireErr := resolver.route(t.Context(), authorityConnection{key.plugin, strconv.Itoa(i)})
		require.NoError(t, acquireErr)
		pinned = append(pinned, route)
	}
	fault := &authorityStoreFault{
		authorityFileStore: store,
		beforeRename:       func(string) error { return os.ErrPermission },
		beforeRemove: func(path string) error {
			if path == stage {
				return os.ErrPermission
			}
			return nil
		},
	}
	resolver.root = fault
	catalog := authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"replacement": nil})
	_, err := resolver.ObserveCatalog(key.plugin, key.connection, catalog)
	require.ErrorIs(t, err, os.ErrPermission)
	_, err = store.Stat(stage)
	require.NoError(t, err, "the failed authority write left a stage")

	stops := 0
	f.provider.StopConnectionFunc = func(_ context.Context, connection string) (types.Connection, error) {
		_, statErr := store.Stat(path)
		require.ErrorIs(t, statErr, os.ErrNotExist, "retirement precedes the native stop")
		stops++
		return types.Connection{ID: connection}, nil
	}
	_, err = f.ctrl.StopConnection(testInvocationContext(), key.plugin, key.connection)
	require.NoError(t, err, "a stranded stage must not prevent the native stop")
	require.Equal(t, 1, stops)
	require.False(t, resolver.Matches(key.plugin, key.connection, first.Reference.Address.Provider, "objects", first.Reference.Address.Authority))
	_, err = store.Stat(stage)
	require.NoError(t, err, "the abandoned stage still needs cleanup")
	_, err = f.ctrl.StopConnection(testInvocationContext(), key.plugin, key.connection)
	require.NoError(t, err, "a cleanup-only retry must not prevent the native stop")
	require.Equal(t, 2, stops)

	for _, connection := range []string{"another", "third"} {
		_, err = resolver.ObserveCatalog(key.plugin, connection, catalog)
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "each stranded stage still owns a slot")
		_, err = store.Stat(authorityRoutePath(authorityConnection{key.plugin, connection}) + ".tmp")
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	fault.beforeRemove = nil
	require.NoError(t, resolver.InvalidateConnection(key.plugin, key.connection))
	_, err = store.Stat(stage)
	require.ErrorIs(t, err, os.ErrNotExist)
	fault.beforeRename = nil
	_, err = resolver.ObserveCatalog(key.plugin, "another", catalog)
	require.NoError(t, err, "retiring the abandoned stage frees its slot")
}
