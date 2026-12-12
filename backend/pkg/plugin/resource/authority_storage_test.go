package resource

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	prior, err := resolver.hasUnprovenRestartBindings(first.plugin, first.connection)
	require.NoError(t, err)
	require.True(t, prior)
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

type authoritySyncFailure struct{ authorityFileStore }

func (r authoritySyncFailure) OpenFile(name string, flag int, mode os.FileMode) (*os.File, error) {
	if name == authorityRouteDir {
		return nil, errors.New("uncertain authority directory flush")
	}
	return r.authorityFileStore.OpenFile(name, flag, mode)
}

func TestAuthorityRouteDoesNotPublishUncertainRename(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not flush read-only directory handles")
	}
	store, err := appstate.NewTestService(t).PluginStore("directory-sync")
	require.NoError(t, err)
	resolver, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	first, err := resolver.ObserveCatalog("p", "route", authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"objects": nil}))
	require.NoError(t, err)
	resolver.root = authoritySyncFailure{resolver.root}
	_, err = resolver.ObserveCatalog("p", "route", authorityTestCatalog("native", map[string]*resourcev2.NativeAuthorityHint{"replacement": nil}))
	require.ErrorContains(t, err, "uncertain authority directory flush")
	require.False(t, resolver.Matches("p", "route", "native", "objects", first["objects"].Authority))
	_, admitted := resolver.Bound("p", "route", "native", "replacement")
	require.False(t, admitted)
}
