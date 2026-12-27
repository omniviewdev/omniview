package window

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTheMenusOfClosedWindowsAreLetGoOf(t *testing.T) {
	var released []string
	release := func(name string) func() { return func() { released = append(released, name) } }
	menus := map[string]func(){"report": release("report"), "settings": release("settings")}

	releaseClosed(menus, []string{"main", "settings"})

	assert.Equal(t, []string{"report"}, released)
	assert.Contains(t, menus, "settings")
	assert.NotContains(t, menus, "report")
}
