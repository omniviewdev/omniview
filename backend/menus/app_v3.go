package menus

import (
	"runtime"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	windowservice "github.com/omniviewdev/omniview/backend/window"
	"github.com/omniviewdev/omniview/internal/keymap"
)

// EventCommand is the event of an item that runs a command of the new shell. Its data is the id of a host command
// (ui-next/plugins/host/palette.ts): every window hears it, and the one that has the focus runs the command.
const EventCommand = "menu/command"

// The events of the old shell (ui/). The new shell hears none of them, so Zoom does nothing there. The items that run
// a command send theirs after it, so the old shell keeps them.
const (
	EventTerminalCreate       = "menu/view/terminal/create"
	EventBottomDrawerMinimize = "menu/view/bottomdrawer/minimize"
	EventZoomIn               = "menu/view/zoom/in"
	EventZoomOut              = "menu/view/zoom/out"
	EventZoomReset            = "menu/view/zoom/reset"
)

func init() {
	application.RegisterEvent[string](EventCommand)
	application.RegisterEvent[application.Void](EventTerminalCreate)
	application.RegisterEvent[application.Void](EventBottomDrawerMinimize)
	application.RegisterEvent[application.Void](EventZoomIn)
	application.RegisterEvent[application.Void](EventZoomOut)
	application.RegisterEvent[application.Void](EventZoomReset)
}

// AppMenuOptions selects the build-dependent parts of the application menu.
type AppMenuOptions struct {
	// Reload adds View > Reload (CmdOrCtrl+R). It reloads the whole window and
	// so every open tab, which is why it is kept for development instances and
	// dropped from packaged builds (decision A18). Force Reload stays in both.
	Reload bool
	// WindowsHaveNoMenuBar is true when no window draws the menu: on Windows every window is frameless (framelessWindows,
	// window_options.go), and Wails gives a frameless window no menu bar. Wails binds an item's accelerator while it builds a
	// window's bar, so the menu then binds each accelerator an item shows as an application key binding that does what a click
	// on the item does, and binds the new one when the keymap changes it (follower).
	WindowsHaveNoMenuBar bool
}

// keyBinder is the part of the application's key bindings the menu needs when no window draws it.
type keyBinder interface {
	Add(accelerator string, callback func(window application.Window))
	Remove(accelerator string)
}

// The GOOS of the systems whose menus differ from the others'.
const (
	darwin  = "darwin"
	windows = "windows"
)

// windowCloser is the part of a window the Close Window item needs.
type windowCloser interface {
	Close()
}

// emitter is the part of the application's event manager the command items need.
type emitter interface {
	Emit(name string, data ...any) bool
}

// commandRow is an item that runs a command of the new shell. It says the label and the command and nothing of the
// chord: what the menu binds or draws for the command is the keymap's (internal/keymap/defaults.json and what a person
// chose), so that a chord is never written twice. A command whose default row binds nothing here leaves the key to the
// page: the chord depends on what has the focus (Cmd+K clears a terminal that has it) or a terminal keeps it (Ctrl+Tab).
type commandRow struct {
	label  string
	id     string // host command the item runs
	legacy string // event the old shell listens to for the same action
}

func fileCommands() []commandRow {
	return []commandRow{
		{label: "Close Tab", id: "host.tab.close", legacy: ""},
		{label: "Reopen Closed Tab", id: "host.tab.reopen", legacy: ""},
	}
}

// viewCommands: Cmd+Shift+T is Reopen Closed Tab, so New Terminal takes Ctrl+Shift+` on macOS. Wails cannot match the
// backtick key on Windows and Linux (keys_windows.go names it OEM_3): there New Terminal stays Ctrl+Shift+T, and the
// page reopens with Ctrl+Alt+Shift+T. The rows of the defaults say so.
func viewCommands() []commandRow {
	return []commandRow{
		{label: "Search…", id: "host.search", legacy: ""},
		{label: "Toggle Panel", id: "host.panel.toggle", legacy: EventBottomDrawerMinimize},
		{label: "Toggle Maximized Panel", id: "host.panel.maximize", legacy: ""},
		{label: "New Terminal", id: "host.terminal.new", legacy: EventTerminalCreate},
		{label: "Next Tab", id: "host.tab.next", legacy: ""},
		{label: "Previous Tab", id: "host.tab.previous", legacy: ""},
	}
}

// commandClick is the click of a row: every window hears the command, and the one that has the focus runs it.
func commandClick(row commandRow, events emitter) func(*application.Context) {
	return func(_ *application.Context) {
		events.Emit(EventCommand, row.id)
		if row.legacy != "" {
			events.Emit(row.legacy)
		}
	}
}

// acceleratorModifier writes a modifier of the SDK's chord notation as Wails writes it in an accelerator.
func acceleratorModifier(modifier string) string {
	switch modifier {
	case "Mod":
		return "CmdOrCtrl"
	case "Control":
		return "Ctrl"
	case "Meta":
		return "Super"
	default:
		return modifier
	}
}

// textModifier writes the same for a label that draws the chord after a tab, on Windows.
func textModifier(modifier string) string {
	switch modifier {
	case "Mod", "Control":
		return "Ctrl"
	default:
		return modifier
	}
}

// direction writes an arrow key as the direction it points: Wails writes Left, Right, Up and Down, and reads the case of a named key itself.
func direction(key string) string {
	if pointed, ok := strings.CutPrefix(key, "Arrow"); ok {
		return pointed
	}
	return key
}

// acceleratorKey writes a key of the SDK's notation as Wails names it in an accelerator, or says that it has no name there: Wails reads "page up" and
// "page down" with a space, and has no Insert.
func acceleratorKey(key string) (string, bool) {
	switch key {
	case "PageUp":
		return "page up", true
	case "PageDown":
		return "page down", true
	case "Insert":
		return "", false
	default:
		return direction(key), true
	}
}

// textKey writes a key as a label draws it after a tab.
func textKey(key string) (string, bool) {
	return direction(key), true
}

// join writes a chord of the SDK's notation with its modifiers written as modifier writes them and its key as key writes it. It writes "" for a key that
// has no writing.
func join(chord string, modifier func(string) string, key func(string) (string, bool)) string {
	parts := strings.Split(chord, "+")
	last := len(parts) - 1
	name, ok := key(parts[last])
	if !ok {
		return ""
	}
	written := make([]string, 0, len(parts))
	for _, part := range parts[:last] {
		written = append(written, modifier(part))
	}
	return strings.Join(append(written, name), "+")
}

// acceleratorOf writes a chord as the accelerator Wails takes, or "" for a chord the menu cannot express: the webview still answers it and the item binds
// none.
func acceleratorOf(chord string) string {
	return join(chord, acceleratorModifier, acceleratorKey)
}

// textOf writes a chord as the text that follows a label.
func textOf(chord string) string {
	return join(chord, textModifier, textKey)
}

// shown is what the keymap gives an item on a system: the accelerator it binds, or the chord drawn after its label, and neither when it gives none.
type shown struct {
	accelerator string
	text        string
}

// followed is an item whose accelerator and label are what the keymap says for its command.
type followed struct {
	item    *application.MenuItem
	click   func(*application.Context)
	command string
	label   string // the label before any chord
	goos    string
	now     shown
}

// wanted is what the keymap gives the item now.
func (f *followed) wanted(keys keymap.Keymap) shown {
	var want shown
	mode, chord := keys.Menu(f.command, f.goos)
	switch mode {
	case keymap.Accelerator:
		want.accelerator = acceleratorOf(chord)
	case keymap.Text:
		want.text = textOf(chord)
	case keymap.None:
	}
	return want
}

// show gives the item what it should show, and answers the accelerator it took from it, if one changed or went: a system may keep holding it.
func (f *followed) show(want shown) string {
	dropped := ""
	if want.accelerator != f.now.accelerator {
		if f.now.accelerator != "" {
			dropped = f.item.GetAccelerator()
			// Windows binds an accelerator for each window and Linux for the application, and both must let go of the old one. macOS replaces the key equivalent when the new one is set, and cannot
			// be asked to clear one (see `update`).
			if f.goos != darwin {
				f.item.RemoveAccelerator()
			}
		}
		if want.accelerator != "" {
			f.item.SetAccelerator(want.accelerator)
		}
	}
	label := f.label
	if want.text != "" {
		label += "\t" + want.text
	}
	if label != f.item.Label() {
		f.item.SetLabel(label)
	}
	f.now = want
	return dropped
}

// follower holds the items of the menu that follow the keymap, so that a change of bindings is shown on the items the menu has, which are never made
// again: a rebuilt menu would leave the old items in Wails' table of items for good, and on Windows and Linux the system does not take another menu.
type follower struct {
	// keys is what the items are made to show while the menu is built.
	keys  keymap.Keymap
	items []*followed
	// bindings holds the accelerators the items show as application key bindings when no window draws the menu bar
	// (AppMenuOptions.WindowsHaveNoMenuBar). It is nil while the windows' bars bind them.
	bindings keyBinder
}

func newFollower(keys keymap.Keymap) *follower {
	return &follower{keys: keys, items: nil, bindings: nil}
}

// followerFor makes the follower of a menu built with options: when no window draws the menu bar, it binds the accelerators
// the items show in bindings.
func followerFor(keys keymap.Keymap, options AppMenuOptions, bindings keyBinder) *follower {
	follow := newFollower(keys)
	if options.WindowsHaveNoMenuBar {
		follow.bindings = bindings
	}
	return follow
}

// add adds an item that runs click and shows what the keymap gives command on goos, now and after every update.
func (f *follower) add(menu *application.Menu, label, command, goos string, click func(*application.Context)) {
	entry := &followed{
		item: menu.Add(label).OnClick(click), click: click, command: command, label: label, goos: goos,
		now: shown{accelerator: "", text: ""},
	}
	f.items = append(f.items, entry)
	entry.show(entry.wanted(f.keys))
	if f.bindings != nil {
		f.bind(entry)
	}
}

// bind makes the accelerator the item shows, if any, an application key binding that does what a click on the item does.
// Wails looks a pressed key up by the accelerator as it writes it, and runs a click on a goroutine of its own
// (MenuItem.handleClick): the binding does both the same way.
func (f *follower) bind(entry *followed) {
	if accelerator := entry.item.GetAccelerator(); accelerator != "" {
		f.bindings.Add(accelerator, func(application.Window) { go entry.click(nil) })
	}
}

// updateResult is what giving the items the bindings of a keymap came to.
type updateResult struct {
	// rebuild is set where the system cannot take the change on the items it has, and nothing was changed: the menu is made again.
	rebuild bool
	// changed is whether any item shows something other than it did. A commit that changes none (the chord of an action a person accepted, or of a command the menu has no item for) leaves the menus of
	// the windows alone.
	changed bool
	// dropped are the accelerators taken off items, which the system may still hold (Windows keeps one for the window and one for the application).
	dropped []string
}

// update gives every item what keys says. macOS can replace the key equivalent of an item that is on screen and cannot clear it (Wails 3.1.0 hands AppKit a NULL string, which raises), so where an item
// would lose its chord there nothing is changed, and the result says to build the menu again.
func (f *follower) update(keys keymap.Keymap) updateResult {
	wanted := make([]shown, len(f.items))
	for i, item := range f.items {
		wanted[i] = item.wanted(keys)
		if item.goos == darwin && item.now.accelerator != "" && wanted[i].accelerator == "" {
			return updateResult{rebuild: true, changed: false, dropped: nil}
		}
	}
	var result updateResult
	for i, item := range f.items {
		if wanted[i] == item.now {
			continue
		}
		result.changed = true
		if gone := item.show(wanted[i]); gone != "" {
			result.dropped = append(result.dropped, gone)
		}
	}
	if f.bindings != nil && result.changed {
		// Every accelerator taken off an item is let go before any is bound: an item may take the one another gave up.
		for _, accelerator := range result.dropped {
			f.bindings.Remove(accelerator)
		}
		for _, item := range f.items {
			f.bind(item)
		}
	}
	return result
}

// addCommands adds an item for each row, with what the keymap gives it on goos: an accelerator, the chord drawn as text
// where the menu cannot bind it (Windows shows what follows a tab without binding it, which macOS and GTK cannot), or nothing.
func addCommands(menu *application.Menu, rows []commandRow, events emitter, goos string, follow *follower) {
	for _, row := range rows {
		follow.add(menu, row.label, row.id, goos, commandClick(row, events))
	}
}

// addSettings adds the Settings… item, which opens the Settings window.
func addSettings(menu *application.Menu, follow *follower, goos string, openSettings func()) {
	follow.add(menu, "Settings…", "host.settings.open", goos, func(_ *application.Context) {
		go openSettings()
	})
}

// SetupAppMenu creates and sets the application menu for Wails v3.
// It mirrors the v2 menu structure from GetMenus/CreateViewMenu but uses
// the v3 menu builder API. The menu is shared by every window; reload items
// act on the focused window and fall back to mainWindow. Its accelerators are the keymap's: the defaults and
// what a person bound. The function it returns shows the bindings a person has now on the items the menu has, on the
// main thread: Wails sets a menu as the window's only on macOS, so a menu made again would leave the old accelerators,
// and the old items, in force on Windows and Linux. A commit that changes no item touches nothing. When no window draws
// the menu bar (AppMenuOptions.WindowsHaveNoMenuBar), the follower binds what the items show and there is no bar to draw again.
func SetupAppMenu(
	app *application.App,
	mainWindow *application.WebviewWindow,
	openSettings func(),
	options AppMenuOptions,
	bound keymap.Bound,
) func(keymap.Bound) {
	build := func(keys keymap.Keymap) (*application.Menu, *follower) {
		follow := followerFor(keys, options, app.KeyBinding)
		return buildAppMenu(app, mainWindow, openSettings, options, follow), follow
	}
	menu, follow := build(keymap.New(bound))
	app.Menu.Set(menu)
	return func(next keymap.Bound) {
		keys := keymap.New(next)
		application.InvokeSync(func() {
			result := follow.update(keys)
			switch {
			case result.rebuild:
				menu, follow = build(keys)
				app.Menu.Set(menu)
			case result.changed && !options.WindowsHaveNoMenuBar:
				refreshWindows(app, menu, result.dropped)
			}
		})
	}
}

// refreshWindows is what Windows needs once an item shows another accelerator or another label: it drops the accelerators the application still holds for
// them, and sets the menu again as each window's bar, which draws the items as they are and binds their accelerators for the window. It is for a change that
// an item shows, and costs every window a redraw of its bar. The Settings window has no bar, and a bar set on it would be a new one. macOS and Linux bind and
// draw an item's accelerator when it is set.
func refreshWindows(app *application.App, menu *application.Menu, dropped []string) {
	if runtime.GOOS != windows {
		return
	}
	for _, accelerator := range dropped {
		app.KeyBinding.Remove(accelerator)
	}
	for _, window := range app.Window.GetAll() {
		if bar, ok := window.(*application.WebviewWindow); ok && bar.Name() != windowservice.SettingsWindowName {
			bar.SetMenu(menu)
		}
	}
}

func buildAppMenu(
	app *application.App,
	mainWindow *application.WebviewWindow,
	openSettings func(),
	options AppMenuOptions,
	follow *follower,
) *application.Menu {
	menu := app.NewMenu()
	focusedWindow := func() application.Window {
		if current := app.Window.Current(); current != nil {
			return current
		}
		return mainWindow
	}

	// macOS-specific role menus
	if runtime.GOOS == darwin {
		menu.AddRole(application.AppMenu)
		// The About role opens the standard panel, which shows the numeric
		// CFBundleShortVersionString stamped by CI (a nightly reads "0.0.0").
		// ShowAbout shows Options.Description, which has the full build version.
		appMenu := menu.FindByRole(application.AppMenu).GetSubmenu()
		appMenu.RemoveMenuItem(appMenu.FindByRole(application.About))
		aboutMenu := app.NewMenu()
		aboutMenu.Add("About " + app.Config().Name).OnClick(func(_ *application.Context) {
			app.Menu.ShowAbout()
		})
		aboutMenu.AddSeparator()
		addSettings(aboutMenu, follow, runtime.GOOS, openSettings)
		appMenu.Prepend(aboutMenu)
		addFileMenu(menu, app.Event, func() windowCloser { return focusedWindow() }, follow)
		menu.AddRole(application.EditMenu)
		menu.AddRole(application.WindowMenu)
	}
	if runtime.GOOS != darwin {
		fileMenu := menu.AddSubmenu("File")
		addSettings(fileMenu, follow, runtime.GOOS, openSettings)
		addCommands(fileMenu, fileCommands(), app.Event, runtime.GOOS, follow)
	}

	addViewMenu(menu, app.Event, focusedWindow, options.Reload, follow)
	return menu
}

// addFileMenu adds the macOS File submenu: the tab commands, then Close Window.
// macOS has no other menu item for the window: the Window role lacks one, and the
// page owns Cmd+W (it closes a tab), so the window chord is Cmd+Shift+W.
func addFileMenu(menu *application.Menu, events emitter, focused func() windowCloser, follow *follower) {
	fileMenu := menu.AddSubmenu("File")
	addCommands(fileMenu, fileCommands(), events, darwin, follow)
	fileMenu.AddSeparator()
	follow.add(fileMenu, "Close Window", "host.window.close", darwin, closeFocused(focused))
}

// closeFocused returns the Close Window click handler. It calls Close on the
// focused window, so the close goes through the window's close hook: the main
// window and the Settings window hide and the app keeps running; any other
// window closes.
func closeFocused(focused func() windowCloser) func(*application.Context) {
	return func(_ *application.Context) {
		focused().Close()
	}
}

// addViewMenu adds the View submenu: the commands of the new shell, Reload and
// Force Reload, and the old shell's zoom. Reload is added only when reload is true.
func addViewMenu(
	menu *application.Menu,
	events emitter,
	focusedWindow func() application.Window,
	reload bool,
	follow *follower,
) {
	viewMenu := menu.AddSubmenu("View")

	addCommands(viewMenu, viewCommands(), events, runtime.GOOS, follow)
	viewMenu.AddSeparator()

	if reload {
		follow.add(viewMenu, "Reload", "host.window.reload", runtime.GOOS, func(_ *application.Context) {
			focusedWindow().Reload()
		})
	}

	follow.add(viewMenu, "Force Reload", "host.window.forceReload", runtime.GOOS, func(_ *application.Context) {
		focusedWindow().ForceReload()
	})

	// The new shell reads no text size yet, so these three do nothing in it.
	viewMenu.AddSeparator()
	follow.add(viewMenu, "Zoom In", "host.view.zoomIn", runtime.GOOS, func(_ *application.Context) {
		focusedWindow().EmitEvent(EventZoomIn)
	})
	follow.add(viewMenu, "Zoom Out", "host.view.zoomOut", runtime.GOOS, func(_ *application.Context) {
		focusedWindow().EmitEvent(EventZoomOut)
	})
	follow.add(viewMenu, "Reset Zoom", "host.view.zoomReset", runtime.GOOS, func(_ *application.Context) {
		focusedWindow().EmitEvent(EventZoomReset)
	})
}
