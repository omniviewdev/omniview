package categories

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The window cuts a text that is longer than its limit (LIMITS in ui-next/shell/core/fields/types.ts), because a plugin's can have any length.
// A text of the host is never cut: a sentence that says what leaves the computer would be missing, and nobody would see that it is.
func TestTheWindowCutsNoTextOfTheHost(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "ui-next", "shell", "core", "fields", "types.ts"))
	require.NoError(t, err)
	limits := map[string]int{}
	for _, name := range []string{"label", "help", "hint", "text"} {
		found := regexp.MustCompile(`(?m)^  `+name+`: ([\d_]+),$`).FindAllSubmatch(raw, -1)
		require.Len(t, found, 1, "the window's limit of a %s", name)
		limits[name], err = strconv.Atoi(string(found[0][1]))
		require.NoError(t, err)
	}
	fits := func(where, text, limit string) {
		assert.LessOrEqual(t, utf8.RuneCountInString(text), limits[limit], "the window cuts %s: %q", where, text)
	}
	for _, isDev := range []bool{false, true} {
		for _, category := range Definitions(isDev) {
			// The page of a category without groups says them as a section's.
			fits(category.ID+" (label)", category.Label, "label")
			fits(category.ID+" (description)", category.Description, "help")
			for _, group := range category.Groups {
				fits(category.ID+"/"+group.ID+" (label)", group.Label, "label")
				fits(category.ID+"/"+group.ID+" (description)", group.Description, "help")
			}
			for id, setting := range category.Settings {
				where := category.ID + "." + id
				fits(where+" (label)", setting.Label, "label")
				fits(where+" (description)", setting.Description, "help")
				fits(where+" (placeholder)", setting.Placeholder, "hint")
				fits(where+" (disabled reason)", setting.DisabledReason, "text")
				fits(where+" (deprecated)", setting.Deprecated, "text")
				for _, option := range setting.Options {
					fits(where+" (option label)", option.Label, "label")
					fits(where+" (option description)", option.Description, "text")
				}
			}
		}
	}
}
