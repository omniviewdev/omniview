package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a connection serves changes under an open window, which asks its catalog again only when it is told: each window
// that was served the catalog of the connection is told its new revision, and no other window.
func TestANewCatalogRevisionIsToldToTheWindowsThatHoldTheCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newPresentationFixture(t, nil, presentedType("widgets", nil))
		elsewhere, page := &hintWindow{id: 3}, hintPage{&hintWindow{id: 4}}
		f.catalog(t)
		f.readAs(t, elsewhere, "conn-2")
		f.readAs(t, page, "conn-1")
		// What binds a revision in the host is its own use of a catalog: here the resolving of a type to read.
		resolve := func() {
			t.Helper()
			_, err := f.ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{
				Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets", Scope: resource.QueryScope{},
			})
			require.NoError(t, err)
		}
		resolve()
		resolve()
		synctest.Wait()
		assert.Empty(t, f.window.heard(&f.window.revisions), "the same revision is told to nobody")

		f.revision, f.declared = "r2", []resource.ResourceType{presentedType("widgets", nil), presentedType("cogs", nil)}
		resolve()
		synctest.Wait()

		// The revision told is the one that a window's catalog carries.
		assert.Equal(t, []string{`{"pluginId":"p1","connectionId":"conn-1","revision":"` + f.catalog(t).Revision + `"}`}, f.window.heard(&f.window.revisions))
		assert.Empty(t, elsewhere.heard(&elsewhere.revisions), "a window that holds another connection learns nothing")
		assert.Equal(t, []string{`{"pluginId":"","connectionId":"","revision":""}`}, page.heard(&page.revisions))
	})
}
