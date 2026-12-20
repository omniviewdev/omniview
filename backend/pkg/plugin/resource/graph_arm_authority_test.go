package resource_test

import (
	"testing"
	"testing/synctest"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/mcprelay"
)

// mcprelay depends on resource. Supply the production authority from outside the package.
func TestGraphArmLinksRequireANativeWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resource.CheckGraphArmLinkReaders(t, invocation.NewBoundary(mcprelay.NewAuthority()))
	})
}
