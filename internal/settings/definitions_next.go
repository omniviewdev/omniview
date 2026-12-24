//go:build ui_next

package categories

import "github.com/omniviewdev/plugin-sdk/settings"

// withNextCategories adds the categories only the next shell draws.
func withNextCategories(categories []settings.Category) []settings.Category {
	return append(categories, Extensions, ResourceVisuals, Graph, GraphHistory, Layout, Keymap, Notifications, Network, AgentAccess)
}
