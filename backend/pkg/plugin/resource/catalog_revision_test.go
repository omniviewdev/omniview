package resource

import (
	"crypto/sha256"
	"encoding/base64"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A catalog read by another client of the plugin, after the first was replaced, binds anew: its windows are told too.
func TestARevisionUnderAnotherClientBindingIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newPresentationFixture(t, nil, presentedType("widgets", nil))
		part := func(of string) string {
			sum := sha256.Sum256([]byte(of))
			return base64.RawURLEncoding.EncodeToString(sum[:])
		}
		f.revision = "ovc1." + part("first client") + "." + part("r1")
		resolve := func() error {
			_, err := f.ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{
				Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets", Scope: resource.QueryScope{},
			})
			return err
		}
		f.catalog(t)
		require.NoError(t, resolve())

		f.revision = "ovc1." + part("second client") + "." + part("r2")
		// The rebinding commits the revision and asks its caller to read the catalog afresh.
		require.ErrorContains(t, resolve(), "RESET_REQUIRED")
		synctest.Wait()

		assert.Equal(t, []string{`{"pluginId":"p1","connectionId":"conn-1","revision":"` + f.revision + `"}`}, f.window.heard(&f.window.revisions))
	})
}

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
