package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
)

// The host wires this before it makes the plugin manager: wiring it reads nothing, and asking it early finds no plugin.
func TestUnbackedUIIsWiredBeforeThereIsAPluginManager(t *testing.T) {
	var manager plugin.Manager
	ask := unbackedUI(&manager)
	require.False(t, ask())
}
