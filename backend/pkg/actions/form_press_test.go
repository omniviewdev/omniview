package actions

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// A press on a form of the host's own is the person's yes only while the rails of every lane hold.
func TestAFormsPressStandsOnlyWhileTheRailsHold(t *testing.T) {
	var window invocation.Principal
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)

	for range pageBurstLimit {
		assert.True(t, rig.hub.FormStands(window))
	}
	assert.False(t, rig.hub.FormStands(window), "a burst")

	unbacked := newAskedRig(t, sdkaction.EffectDestructive, true)
	unbacked.hub.SetUnbackedUI(func() bool { return true })
	assert.False(t, unbacked.hub.FormStands(window), "a plugin with no process of its own")
}
