package settings

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	categories "github.com/omniviewdev/omniview/internal/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

func layoutService(t *testing.T, store *settingsstore.Store) *Service {
	t.Helper()
	service, err := Initialize(Options{
		Store:      store,
		Categories: []pkgsettings.Category{categories.Layout},
		Guards:     map[string]Guard{categories.LayoutDocument: categories.GuardLayout()},
	})
	require.NoError(t, err)
	return service
}

func layoutDocument(t *testing.T, service *Service) string {
	t.Helper()
	live, err := service.GetSnapshot(Scope{Kind: hostScopeKind})
	require.NoError(t, err)
	value, ok := live.Categories["layout"].Settings["document"].Value.(string)
	require.True(t, ok)
	return value
}

func layoutOf(revision int, lists string) string {
	return fmt.Sprintf(`{"version":1,"revision":%d,"lists":{%s},"details":{},"chrome":{}}`, revision, lists)
}

func TestLayoutRejectsAStaleWindowCommit(t *testing.T) {
	store := openStore(t)
	service := layoutService(t, store)
	scope := Scope{Kind: hostScopeKind}
	first := layoutOf(1, `"kubernetes/k8s:/pods":{"columns":[{"id":"name"}]}`)
	second := layoutOf(1, `"kubernetes/k8s:/pods":{"columns":[{"id":"age"}]}`) // Both windows read revision zero.
	_, err := service.Commit(scope, map[string]any{categories.LayoutDocument: first})
	require.NoError(t, err)
	_, err = service.Commit(scope, map[string]any{categories.LayoutDocument: second})
	require.Equal(t, codes.Aborted, status.Code(err))

	require.Equal(t, first, layoutDocument(t, service))
	saved, err := store.LoadCategory("layout")
	require.NoError(t, err)
	require.Equal(t, first, saved["document"])
}

func TestALayoutCommitTellsEveryWindowThatOnlyTheLayoutCategoryChanged(t *testing.T) {
	service := layoutService(t, openStore(t))
	var told []Change
	service.SetChangeHandler(func(change Change) { told = append(told, change) })
	scope := Scope{Kind: hostScopeKind}

	_, err := service.Commit(scope, map[string]any{categories.LayoutDocument: layoutOf(1, `"kubernetes/k8s:/pods":{"columns":[{"id":"name"}]}`)})
	require.NoError(t, err)
	_, err = service.Commit(scope, map[string]any{categories.LayoutDocument: layoutOf(1, "")})
	require.Equal(t, codes.Aborted, status.Code(err))

	require.Equal(t, []Change{{Scope: scope, Categories: []string{"layout"}}}, told, "a taken layout commit names the layout and nothing else; a refused one tells no one")
}

func TestLayoutRefusesADocumentOver256KiBAndKeepsWhatWasThere(t *testing.T) {
	service := layoutService(t, openStore(t))
	scope := Scope{Kind: hostScopeKind}
	kept := layoutOf(1, `"kubernetes/k8s:/pods":{"columns":[{"id":"name"}]}`)
	_, err := service.Commit(scope, map[string]any{categories.LayoutDocument: kept})
	require.NoError(t, err)

	tooLarge := layoutOf(2, `"kubernetes/k8s:/pods":{"columns":[{"id":"`+strings.Repeat("x", 256<<10)+`"}]}`)
	_, err = service.Commit(scope, map[string]any{categories.LayoutDocument: tooLarge})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.Equal(t, kept, layoutDocument(t, service))
}

func TestLayoutResetToAFreshDocumentPassesAndTheNextEditContinuesFromIt(t *testing.T) {
	service := layoutService(t, openStore(t))
	scope := Scope{Kind: hostScopeKind}
	_, err := service.Commit(scope, map[string]any{categories.LayoutDocument: layoutOf(1, `"kubernetes/k8s:/pods":{"columns":[{"id":"name"}]}`)})
	require.NoError(t, err)
	fresh := layoutOf(2, "")
	_, err = service.Commit(scope, map[string]any{categories.LayoutDocument: fresh})
	require.NoError(t, err)
	require.Equal(t, fresh, layoutDocument(t, service))
	_, err = service.Commit(scope, map[string]any{categories.LayoutDocument: layoutOf(3, `"aws/aws:ec2/instances":{"columns":[{"id":"id"}]}`)})
	require.NoError(t, err)
}

func TestLayoutFallsBackToTheEmptyDocumentWhenTheStoredOneIsDamaged(t *testing.T) {
	store := openStore(t)
	require.NoError(t, store.SaveCategory("layout", map[string]any{"document": `{"version":1,"revision":`}))
	service := layoutService(t, store)
	require.Equal(t, []string{categories.LayoutDocument}, service.RejectedSettingIDs())
	require.JSONEq(t, `{"version":1,"revision":0,"lists":{},"details":{},"chrome":{}}`, layoutDocument(t, service))

	_, err := service.Commit(Scope{Kind: hostScopeKind}, map[string]any{categories.LayoutDocument: layoutOf(1, "")})
	require.NoError(t, err, "the next write replaces the damaged text")
}
