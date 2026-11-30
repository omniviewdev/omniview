//go:build ui_next

package categories

import "github.com/omniviewdev/plugin-sdk/settings"

// withNextCategories adds the categories only the next shell draws. The extensions category is the recovery control
// of the next shell's extension points: the current shell would list its switch and its raw JSON list as settings.
func withNextCategories(categories []settings.Category) []settings.Category {
	return append(categories, Extensions)
}
