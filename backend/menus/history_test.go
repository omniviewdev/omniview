package menus

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/keymap"
)

func TestBackAndForwardAreDimmedByTheWindowInFront(t *testing.T) {
	follow := newFollower(keymap.New(nil))
	menu := application.NewMenu()
	addCommands(menu, goCommands(), &recordedEvents{}, darwin, follow)
	enabled := func() [2]bool { return [2]bool{menu.ItemAt(0).Enabled(), menu.ItemAt(1).Enabled()} }
	all := newHistories()
	all.said("main", History{Back: true, Forward: false})
	all.said("workspace-2", History{Back: false, Forward: true})

	all.show(follow, "main")
	require.Equal(t, [2]bool{true, false}, enabled())
	all.show(follow, "workspace-2")
	require.Equal(t, [2]bool{false, true}, enabled())
	all.show(follow, "settings")
	require.Equal(t, [2]bool{false, false}, enabled(), "a window with no tabs")
	all.show(follow, "")
	require.Equal(t, [2]bool{false, false}, enabled(), "no window in front")
}

func TestGoMenuTakesNoKeyFromThePage(t *testing.T) {
	for _, goos := range []string{darwin, windows, linux} {
		menu := application.NewMenu()
		addCommands(menu, goCommands(), &recordedEvents{}, goos, newFollower(keymap.New(nil)))
		require.Equal(t, []menuRow{{Label: "Back"}, {Label: "Forward"}}, rowsOf(menu), goos)
	}
}
