//go:build !ui_next

package categories

import "github.com/omniviewdev/plugin-sdk/settings"

// withNextCategories adds the categories only the next shell draws: none here. The current shell enumerates every
// category the host supplies, so a category that only the next shell can use is not in its list.
func withNextCategories(categories []settings.Category) []settings.Category {
	return categories
}
