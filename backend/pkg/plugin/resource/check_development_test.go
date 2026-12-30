package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// A sandbox check is on without being asked for only in a development profile.
func TestASandboxCheckIsOnInDevelopment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		sandbox := []checks.CheckInfo{{ID: "p1/phase", Maturity: check.MaturitySandbox}}

		assert.False(t, rig.host.CheckSettings("p1", checkRigConnection, sandbox)[0].Enabled)
		rig.host.development = true
		assert.True(t, rig.host.CheckSettings("p1", checkRigConnection, sandbox)[0].Enabled)
	})
}
