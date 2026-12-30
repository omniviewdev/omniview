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
	// Also not the key a person gave Back: the menu and the page would both go, two pages for one press.
	own := "Mod+Alt+B"
	for _, keys := range []keymap.Keymap{keymap.New(nil), keymap.New(keymap.Bound{commandBack: &own})} {
		for _, goos := range []string{darwin, windows, linux} {
			menu, bound := application.NewMenu(), boundKeys{}
			follow := newFollower(keys)
			follow.bindings = bound
			addCommands(menu, goCommands(), &recordedEvents{}, goos, follow)
			require.Equal(t, []menuRow{{Label: "Back"}, {Label: "Forward"}}, rowsOf(menu), goos)
			require.Empty(t, bound, goos)
		}
	}
}
