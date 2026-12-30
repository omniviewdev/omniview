package menus

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/keymap"
)

// menuRow is one View/File menu entry as the library reports it.
type menuRow struct {
	Label       string
	Accelerator string
	Separator   bool
}

// accel returns the accelerator string the library reports on this OS for the
// chord "CmdOrCtrl+<modifier>+<key>" (modifier "" for none). The expected rows
// below are written from the chords the menu is specified with; the library
// renders them per OS (Cmd on macOS, Ctrl elsewhere, modifiers sorted), so the
// expectation is rendered by the same library and never hand-encodes an OS.
func accel(modifier, key string) string {
	chord := "CmdOrCtrl+"
	if modifier != "" {
		chord += modifier + "+"
	}
	return rendered(chord + key)
}

// rendered returns the accelerator string the library reports for a chord written as the menu is specified.
func rendered(chord string) string {
	return application.NewMenu().Add("chord").SetAccelerator(chord).GetAccelerator()
}

// fileItems is the commands of the File menu on an OS, in order: the label (Windows draws the chord the page binds as
// text after a tab where the item binds none) and the accelerator the OS binds.
func fileItems(goos string) []menuRow {
	switch goos {
	case "darwin":
		return []menuRow{{Label: "New Tab"}, {Label: "Close Tab"}, {Label: "Reopen Closed Tab", Accelerator: rendered("Cmd+Shift+T")}}
	case "windows":
		return []menuRow{{Label: "New Tab\tCtrl+T"}, {Label: "Close Tab\tCtrl+W"}, {Label: "Reopen Closed Tab\tCtrl+Alt+Shift+T"}}
	default:
		return []menuRow{{Label: "New Tab"}, {Label: "Close Tab"}, {Label: "Reopen Closed Tab"}}
	}
}

// viewItems is the same for the commands of the View menu: the chords each OS binds are what the menu is specified with.
func viewItems(goos string) []menuRow {
	switch goos {
	case "darwin":
		return []menuRow{
			{Label: "Search…"},
			{Label: "Toggle Panel", Accelerator: rendered("Cmd+J")},
			{Label: "Toggle Maximized Panel", Accelerator: rendered("Cmd+Shift+J")},
			{Label: "Toggle Sidebar", Accelerator: rendered("Cmd+B")},
			{Label: "New Terminal", Accelerator: rendered("Ctrl+Shift+`")},
			{Label: "Next Tab", Accelerator: rendered("Cmd+Shift+]")},
			{Label: "Previous Tab", Accelerator: rendered("Cmd+Shift+[")},
		}
	case "windows":
		return []menuRow{
			{Label: "Search…\tCtrl+K"},
			{Label: "Toggle Panel\tCtrl+J"},
			{Label: "Toggle Maximized Panel", Accelerator: rendered("Ctrl+Alt+Shift+J")},
			{Label: "Toggle Sidebar\tCtrl+B"},
			{Label: "New Terminal", Accelerator: rendered("Ctrl+Shift+T")},
			{Label: "Next Tab\tCtrl+Tab"},
			{Label: "Previous Tab\tCtrl+Shift+Tab"},
		}
	default:
		return []menuRow{
			{Label: "Search…"},
			{Label: "Toggle Panel"},
			{Label: "Toggle Maximized Panel", Accelerator: rendered("Ctrl+Alt+Shift+J")},
			{Label: "Toggle Sidebar"},
			{Label: "New Terminal", Accelerator: rendered("Ctrl+Shift+T")},
			{Label: "Next Tab"},
			{Label: "Previous Tab"},
		}
	}
}

// developmentViewMenu is the View menu with every item: label, accelerator, separator, in order.
func developmentViewMenu() []menuRow {
	return append(viewItems(runtime.GOOS),
		menuRow{Separator: true},
		menuRow{Label: "Reload", Accelerator: accel("", "R")},
		menuRow{Label: "Force Reload", Accelerator: accel("Shift", "F")},
		menuRow{Separator: true},
		menuRow{Label: "Zoom In", Accelerator: accel("", "Plus")},
		menuRow{Label: "Zoom Out", Accelerator: accel("", "-")},
		menuRow{Label: "Reset Zoom", Accelerator: accel("", "0")},
	)
}

// rowsOf reads the items of a menu.
func rowsOf(menu *application.Menu) []menuRow {
	var rows []menuRow
	for i := 0; menu.ItemAt(i) != nil; i++ {
		item := menu.ItemAt(i)
		rows = append(rows, menuRow{
			Label:       item.Label(),
			Accelerator: item.GetAccelerator(),
			Separator:   item.IsSeparator(),
		})
	}
	return rows
}

// submenuRows builds a bare menu with build, then returns the rows of the one
// submenu it added.
func submenuRows(t *testing.T, wantLabel string, build func(*application.Menu)) []menuRow {
	t.Helper()
	menu := application.NewMenu()
	build(menu)

	top := menu.ItemAt(0)
	require.NotNil(t, top, "builder added no top-level item")
	require.Nil(t, menu.ItemAt(1), "builder added more than one top-level item")
	require.True(t, top.IsSubmenu())
	require.Equal(t, wantLabel, top.Label())

	sub := top.GetSubmenu()
	require.NotNil(t, sub)
	return rowsOf(sub)
}

func viewRows(t *testing.T, reload bool) []menuRow {
	t.Helper()
	return submenuRows(t, "View", func(menu *application.Menu) {
		addViewMenu(menu, &recordedEvents{}, nil, reload, newFollower(keymap.New(nil)))
	})
}

func hasAccelerator(rows []menuRow, accelerator string) bool {
	for _, row := range rows {
		if row.Accelerator == accelerator {
			return true
		}
	}
	return false
}

// recordedEvents records what a click emits.
type recordedEvents struct {
	emitted [][]any
	window  commandTarget
}

func (r *recordedEvents) front() commandTarget { return r.window }

func (r *recordedEvents) Emit(name string, data ...any) bool {
	r.emitted = append(r.emitted, append([]any{name}, data...))
	return false
}

func TestViewMenuDevelopment(t *testing.T) {
	assert.Equal(t, developmentViewMenu(), viewRows(t, true))
}

func TestViewMenuPackagedDropsOnlyReload(t *testing.T) {
	var want []menuRow
	for _, row := range developmentViewMenu() {
		if row.Label != "Reload" {
			want = append(want, row)
		}
	}

	assert.Equal(t, want, viewRows(t, false))
}

func TestReloadAcceleratorOnlyInDevelopment(t *testing.T) {
	reloadChord := accel("", "R")

	development := viewRows(t, true)
	assert.True(t, hasAccelerator(development, reloadChord), "development View menu must keep Reload")
	assert.Contains(t, development, menuRow{Label: "Reload", Accelerator: reloadChord})

	packaged := viewRows(t, false)
	assert.False(t, hasAccelerator(packaged, reloadChord), "packaged View menu must not claim the reload chord")
	for _, row := range packaged {
		assert.NotEqual(t, "Reload", row.Label)
	}
}

func TestCommandRowsHaveALabelAndAnID(t *testing.T) {
	ids := map[string]bool{}
	for _, row := range slices.Concat(fileCommands(), viewCommands(), zoomCommands()) {
		assert.NotEmpty(t, row.label)
		assert.NotEmpty(t, row.id, row.label)
		assert.False(t, ids[row.id], "%s is the id of two rows", row.id)
		ids[row.id] = true
		// Every row has what the keymap gives it on some system, or it would be a row with no chord at all.
		var bound bool
		for _, goos := range []string{"darwin", "windows", "linux"} {
			mode, _ := keymap.New(nil).Menu(row.id, goos)
			bound = bound || mode != keymap.None
		}
		assert.True(t, bound, row.label)
	}
}

func TestCommandItemsOnEachOS(t *testing.T) {
	for _, goos := range []string{"darwin", "windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			file := application.NewMenu()
			addCommands(file, fileCommands(), &recordedEvents{}, goos, newFollower(keymap.New(nil)))
			assert.Equal(t, fileItems(goos), rowsOf(file))

			view := application.NewMenu()
			addCommands(view, viewCommands(), &recordedEvents{}, goos, newFollower(keymap.New(nil)))
			assert.Equal(t, viewItems(goos), rowsOf(view))
		})
	}
}

func TestACommandGoesToTheWindowItWasChosenInAlone(t *testing.T) {
	// New Terminal and Toggle Panel also send the event the old shell listens to for the same action.
	old := map[string]string{
		"host.terminal.new": EventTerminalCreate, "host.panel.toggle": EventBottomDrawerMinimize,
		"host.view.zoomIn": EventZoomIn, "host.view.zoomOut": EventZoomOut, "host.view.zoomReset": EventZoomReset,
	}

	rows := slices.Concat(fileCommands(), viewCommands(), zoomCommands())
	require.Len(t, rows, len(fileCommands())+len(viewCommands())+3)
	for _, row := range rows {
		first, second := &commandedWindow{}, &commandedWindow{}
		events := &recordedEvents{window: second}
		commandClick(row, events)(nil)

		assert.Empty(t, first.heard, row.id)
		assert.Equal(t, [][2]any{{EventCommand, row.id}}, second.heard, row.id)
		var want [][]any
		if legacy, ok := old[row.id]; ok {
			want = [][]any{{legacy}}
		}
		assert.Equal(t, want, events.emitted, "only the old shell's event is every window's: %s", row.id)
	}
}

// With no window in front, as when every window is hidden, a command runs nowhere.
func TestACommandWithNoWindowInFrontRunsNowhere(t *testing.T) {
	assert.NotPanics(t, func() {
		commandClick(viewCommands()[0], &recordedEvents{})(nil)
	})
}

// commandedWindow records the events sent to it alone.
type commandedWindow struct {
	heard [][2]any
}

func (w *commandedWindow) DispatchWailsEvent(event *application.CustomEvent) {
	w.heard = append(w.heard, [2]any{event.Name, event.Data})
}

func TestFileMenu(t *testing.T) {
	rows := submenuRows(t, "File", func(menu *application.Menu) {
		addFileMenu(menu, &recordedEvents{}, func() windowCloser { return &fakeWindow{} }, newFollower(keymap.New(nil)))
	})

	want := fileItems("darwin")
	want = append(want, menuRow{Separator: true}, menuRow{Label: "Close Window", Accelerator: accel("Shift", "W")})
	assert.Equal(t, want, rows)
}

// fakeWindow records every call it receives.
type fakeWindow struct {
	calls []string
}

func (w *fakeWindow) Close() { w.calls = append(w.calls, "Close") }

// strayWindow is a window the focused lookup does not return.
type strayWindow struct {
	calls []string
}

func (w *strayWindow) Close() { w.calls = append(w.calls, "Close") }

func TestCloseFocusedClosesTheFocusedWindowOnce(t *testing.T) {
	focused := &fakeWindow{}
	stray := &strayWindow{}
	lookups := 0

	handler := closeFocused(func() windowCloser {
		lookups++
		return focused
	})
	handler(nil)

	assert.Equal(t, []string{"Close"}, focused.calls)
	assert.Empty(t, stray.calls)
	assert.Equal(t, 1, lookups, "the focused window must be looked up once per click")
}

// What a person bound is what the library reports: the accelerator of a row follows the keymap, a chord drawn as text follows it too,
// a command left without a chord has none, and a row the page owns on a system stays the page's.
func TestAChangedBindingChangesTheAcceleratorTheLibraryReports(t *testing.T) {
	custom := "Mod+Shift+Y"
	var none *string
	toggle := func(goos string, bound keymap.Bound) menuRow {
		menu := application.NewMenu()
		addCommands(menu, viewCommands(), &recordedEvents{}, goos, newFollower(keymap.New(bound)))
		for _, row := range rowsOf(menu) {
			if strings.HasPrefix(row.Label, "Toggle Panel") && !strings.HasPrefix(row.Label, "Toggle Panel M") && !strings.HasPrefix(row.Label, "Toggle Maximized") {
				return row
			}
		}
		t.Fatal("no Toggle Panel row")
		return menuRow{}
	}

	assert.Equal(t, menuRow{Label: "Toggle Panel", Accelerator: rendered("Cmd+J")}, toggle("darwin", nil))
	assert.Equal(t, menuRow{Label: "Toggle Panel", Accelerator: rendered("Cmd+Shift+Y")}, toggle("darwin", keymap.Bound{"host.panel.toggle": &custom}))
	assert.Equal(t, menuRow{Label: "Toggle Panel\tCtrl+Shift+Y"}, toggle("windows", keymap.Bound{"host.panel.toggle": &custom}))
	assert.Equal(t, menuRow{Label: "Toggle Panel"}, toggle("linux", keymap.Bound{"host.panel.toggle": &custom}))
	assert.Equal(t, menuRow{Label: "Toggle Panel"}, toggle("darwin", keymap.Bound{"host.panel.toggle": none}))
}

// itemsOf lists the items of a menu and of every submenu under it, in order.
func itemsOf(menu *application.Menu) []*application.MenuItem {
	var items []*application.MenuItem
	for i := 0; menu.ItemAt(i) != nil; i++ {
		item := menu.ItemAt(i)
		items = append(items, item)
		if item.IsSubmenu() {
			items = append(items, itemsOf(item.GetSubmenu())...)
		}
	}
	return items
}

// A rebind shows on the items the menu has: the same objects carry the new accelerator or label, and the menu holds no item it did not hold before.
func TestARebindShowsOnTheItemsTheMenuHas(t *testing.T) {
	custom := "Mod+Shift+Y"
	for _, goos := range []string{"darwin", "windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			follow := newFollower(keymap.New(nil))
			menu := application.NewMenu()
			submenu := menu.AddSubmenu("View")
			addCommands(submenu, viewCommands(), &recordedEvents{}, goos, follow)
			before := itemsOf(menu)
			unchanged := rowsOf(submenu)

			result := follow.update(keymap.New(keymap.Bound{"host.panel.toggle": &custom}))
			require.False(t, result.rebuild)
			after := itemsOf(menu)
			require.Len(t, after, len(before))
			for i := range before {
				assert.Same(t, before[i], after[i])
			}

			rows := rowsOf(submenu)
			switch goos {
			case "darwin":
				assert.True(t, result.changed)
				assert.Equal(t, menuRow{Label: "Toggle Panel", Accelerator: rendered("Cmd+Shift+Y")}, rows[1])
				assert.Equal(t, []string{rendered("Cmd+J")}, result.dropped)
			case "windows":
				assert.True(t, result.changed)
				assert.Equal(t, menuRow{Label: "Toggle Panel\tCtrl+Shift+Y"}, rows[1])
				assert.Empty(t, result.dropped)
			default:
				assert.False(t, result.changed)
				assert.Equal(t, unchanged, rows)
				assert.Empty(t, result.dropped)
			}
			assert.Equal(t, unchanged[0], rows[0], "an item the keymap did not change is left as it was")

			// The same bindings again change nothing, and the defaults come back on the same items.
			result = follow.update(keymap.New(keymap.Bound{"host.panel.toggle": &custom}))
			assert.False(t, result.rebuild)
			assert.False(t, result.changed)
			assert.Empty(t, result.dropped)
			result = follow.update(keymap.New(nil))
			require.False(t, result.rebuild)
			assert.Equal(t, unchanged, rowsOf(submenu))
			for i, item := range itemsOf(menu) {
				assert.Same(t, before[i], item)
			}
		})
	}
}

// A chord a person takes off a command leaves its item with none. macOS cannot take a key equivalent off an item that is on screen in Wails 3.1.0 (it hands AppKit a NULL
// string, which raises), so there the update changes nothing and says to build the menu again; elsewhere the item loses it in place.
func TestAClearedChordLeavesTheItemWithNone(t *testing.T) {
	var none *string
	for _, goos := range []string{"darwin", "windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			follow := newFollower(keymap.New(nil))
			menu := application.NewMenu()
			addSettings(menu, follow, goos, func() {})
			settings := menu.ItemAt(0)
			held := rendered("CmdOrCtrl+,")
			require.Equal(t, held, settings.GetAccelerator())

			result := follow.update(keymap.New(keymap.Bound{"host.settings.open": none}))
			if goos == darwin {
				assert.True(t, result.rebuild)
				assert.False(t, result.changed)
				assert.Equal(t, held, settings.GetAccelerator())
				return
			}

			require.False(t, result.rebuild)
			assert.True(t, result.changed)
			assert.Equal(t, []string{held}, result.dropped)
			assert.Empty(t, settings.GetAccelerator())
			result = follow.update(keymap.New(nil))
			require.False(t, result.rebuild)
			assert.Equal(t, held, settings.GetAccelerator())
		})
	}
}

// boundKeys is the application's key bindings as the menu leaves them, by accelerator.
type boundKeys map[string]func(application.Window)

func (k boundKeys) Add(accelerator string, callback func(application.Window)) {
	k[accelerator] = callback
}

func (k boundKeys) Remove(accelerator string) {
	delete(k, accelerator)
}

// A frameless window on Windows has no menu bar, and Wails binds an item's accelerator while it builds one: every accelerator the
// menu shows is then a key binding of the application that does what a click on its item does, and a person's new chord moves it.
func TestTheMenuBindsItsKeysWhereNoWindowDrawsIt(t *testing.T) {
	keys := boundKeys{}
	follow := newFollower(keymap.New(nil))
	follow.bindings = keys
	menu := application.NewMenu()
	clicked := make(chan string, 1)
	click := func(name string) func(*application.Context) {
		return func(*application.Context) { clicked <- name }
	}
	follow.add(menu, "New Tab", "host.tab.new", windows, click("New Tab"))
	follow.add(menu, "Settings…", "host.settings.open", windows, click("Settings"))
	follow.add(menu, "Force Reload", "host.window.forceReload", windows, click("Force Reload"))
	follow.add(menu, "Zoom Out", "host.view.zoomOut", windows, click("Zoom Out"))
	settings, forceReload, custom := accel("", ","), accel("Shift", "F"), accel("Alt", "S")
	// Wails on Windows says OEM_MINUS of a press of the minus key.
	zoomOut := strings.TrimSuffix(accel("", "-"), "-") + "OEM_MINUS"
	requireKeys := func(want map[string]string) {
		t.Helper()
		require.Len(t, keys, len(want))
		for accelerator, name := range want {
			require.Contains(t, keys, accelerator)
			keys[accelerator](nil)
			require.Equal(t, name, <-clicked)
		}
	}
	// New Tab draws its chord as text and leaves the key to the page.
	requireKeys(map[string]string{settings: "Settings", forceReload: "Force Reload", zoomOut: "Zoom Out"})

	moved := "Mod+Alt+S"
	follow.update(keymap.New(keymap.Bound{"host.settings.open": &moved, "host.view.zoomOut": nil}))
	requireKeys(map[string]string{custom: "Settings", forceReload: "Force Reload"})

	// Two items trade chords in one change, and each keeps the one it took.
	taken, given := "Mod+Shift+F", "Mod+,"
	follow.update(keymap.New(keymap.Bound{"host.settings.open": &taken, "host.window.forceReload": &given}))
	requireKeys(map[string]string{forceReload: "Settings", settings: "Force Reload", zoomOut: "Zoom Out"})

	follow.update(keymap.New(keymap.Bound{"host.settings.open": nil}))
	requireKeys(map[string]string{forceReload: "Force Reload", zoomOut: "Zoom Out"})

	follow.update(keymap.New(nil))
	requireKeys(map[string]string{settings: "Settings", forceReload: "Force Reload", zoomOut: "Zoom Out"})
}

// The windows' menus are drawn again only for a change they show: a commit that wrote the chord of an action a person accepted, or a chord for a command the menu has no item for, or the chord
// an item already shows, changes no item.
func TestAnUpdateSaysWhetherAnyItemShowsSomethingElse(t *testing.T) {
	custom, same := "Mod+Shift+Y", "Mod+J"
	var none *string
	accepted := keymap.ParseSelection(`{"version":2,"revision":4,"active":"omniview","schemes":[{"id":"mine","title":"Mine","parent":"omniview","bindings":[],"actions":[{"kind":"action","pluginID":"acme","action":"restart","scope":"plugin","chord":"Mod+Alt+R","revision":"r"}]}]}`).Bound
	require.Empty(t, accepted)
	for _, tc := range []struct {
		name    string
		goos    string
		bound   keymap.Bound
		changed bool
	}{
		{"the chord of an accepted action, which the menu has no item for", "darwin", accepted, false},
		{"a chord for a command the menu has no item for", "darwin", keymap.Bound{"host.region.next": &custom}, false},
		{"the chord an item already shows", "darwin", keymap.Bound{"host.panel.toggle": &same}, false},
		{"a chord the page owns where the menu shows none", "linux", keymap.Bound{"host.panel.toggle": &custom}, false},
		{"another accelerator", "darwin", keymap.Bound{"host.panel.toggle": &custom}, true},
		{"another chord drawn as text", "windows", keymap.Bound{"host.panel.toggle": &custom}, true},
		{"a chord drawn as text, taken off", "windows", keymap.Bound{"host.panel.toggle": none}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			follow := newFollower(keymap.New(nil))
			menu := application.NewMenu()
			addCommands(menu, viewCommands(), &recordedEvents{}, tc.goos, follow)
			before := rowsOf(menu)

			result := follow.update(keymap.New(tc.bound))
			assert.False(t, result.rebuild)
			assert.Equal(t, tc.changed, result.changed)
			if !tc.changed {
				assert.Empty(t, result.dropped)
				assert.Equal(t, before, rowsOf(menu))
			}
		})
	}
}

// A chord the menu cannot express is bound by the page alone: the item binds nothing and is not refused by Wails.
func TestAChordTheMenuCannotExpressIsLeftToThePage(t *testing.T) {
	custom := "Mod+Insert"
	menu := application.NewMenu()
	addCommands(menu, viewCommands(), &recordedEvents{}, darwin, newFollower(keymap.New(keymap.Bound{"host.panel.toggle": &custom})))
	assert.Equal(t, menuRow{Label: "Toggle Panel"}, rowsOf(menu)[1])

	menu = application.NewMenu()
	addCommands(menu, viewCommands(), &recordedEvents{}, windows, newFollower(keymap.New(keymap.Bound{"host.panel.toggle": &custom})))
	assert.Equal(t, menuRow{Label: "Toggle Panel\tCtrl+Insert"}, rowsOf(menu)[1])
}

func TestSettingsFollowsTheKeymapOnEverySystem(t *testing.T) {
	custom := "Mod+Alt+S"
	for _, goos := range []string{"darwin", "windows", "linux"} {
		menu := application.NewMenu()
		addSettings(menu, newFollower(keymap.New(nil)), goos, func() {})
		assert.Equal(t, []menuRow{{Label: "Settings…", Accelerator: rendered("CmdOrCtrl+,")}}, rowsOf(menu), goos)

		menu = application.NewMenu()
		addSettings(menu, newFollower(keymap.New(keymap.Bound{"host.settings.open": &custom})), goos, func() {})
		assert.Equal(t, []menuRow{{Label: "Settings…", Accelerator: rendered("CmdOrCtrl+Alt+S")}}, rowsOf(menu), goos)
	}
}

func TestAcceleratorsAndTextAreWrittenAsTheLibraryAndTheMenuTakeThem(t *testing.T) {
	for chord, want := range map[string]string{
		"Mod+Shift+T":            "CmdOrCtrl+Shift+T",
		"Control+Shift+`":        "Ctrl+Shift+`",
		"Control+Alt+Shift+J":    "Ctrl+Alt+Shift+J",
		"Mod+Plus":               "CmdOrCtrl+Plus",
		"Control+Alt+ArrowRight": "Ctrl+Alt+Right",
		"Mod+Shift+]":            "CmdOrCtrl+Shift+]",
		"Control+Tab":            "Ctrl+Tab",
		"Mod+PageUp":             "CmdOrCtrl+page up",
		"Control+Shift+PageDown": "Ctrl+Shift+page down",
	} {
		assert.Equal(t, want, acceleratorOf(chord), chord)
		_ = rendered(acceleratorOf(chord))
	}
	// Wails has no Insert, so the menu does not bind it; the page still does, and the text a label draws is not an accelerator.
	assert.Empty(t, acceleratorOf("Mod+Insert"))
	assert.Equal(t, "Ctrl+Insert", textOf("Mod+Insert"))
	assert.Equal(t, "Ctrl+PageUp", textOf("Mod+PageUp"))
	assert.Equal(t, "Ctrl+Alt+Right", textOf("Control+Alt+ArrowRight"))
	assert.Equal(t, "Ctrl+Shift+Tab", textOf("Control+Shift+Tab"))
	assert.Equal(t, "Ctrl+W", textOf("Mod+W"))
}

func TestHelpMenuHoldsTheTwoReportItems(t *testing.T) {
	rows := submenuRows(t, "Help", func(menu *application.Menu) {
		addHelpMenu(menu, func(string) {})
	})
	assert.Equal(t, []menuRow{{Label: "Report a Problem…"}, {Label: "Report Slowness…"}}, rows)
}

// With a dialog up no window is in front on Linux, and nothing behind it is reloaded.
func TestNothingIsActedOnBehindADialogOnLinux(t *testing.T) {
	main, front := &application.WebviewWindow{}, &application.WebviewWindow{}
	assert.Same(t, front, inFrontOrMain(front, main, "linux"))
	assert.Nil(t, inFrontOrMain(nil, main, "linux"))
	assert.Same(t, main, inFrontOrMain(nil, main, "darwin"), "elsewhere none in front is no window focused")
	assert.NotPanics(t, func() { reloadInFront(func() application.Window { return nil }, true)(nil) })
}
