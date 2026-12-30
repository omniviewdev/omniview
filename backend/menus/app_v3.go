package menus

import (
	"runtime"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	windowservice "github.com/omniviewdev/omniview/backend/window"
	"github.com/omniviewdev/omniview/internal/keymap"
)

// EventCommand is the event of an item that runs a command of the new shell. Its data is the id of a host command
// (ui-next/plugins/host/palette/palette.ts). It is sent to the window the item was chosen in alone, which runs it: the host knows
// which that is, and the page does not while the menu bar holds the keyboard.
const EventCommand = "menu/command"

// The events of the old shell (ui/), which the new shell does not hear. An item sends its command and then the old
// shell's event, so that one click serves either shell.
const (
	EventTerminalCreate       = "menu/view/terminal/create"
	EventBottomDrawerMinimize = "menu/view/bottomdrawer/minimize"
	EventZoomIn               = "menu/view/zoom/in"
	EventZoomOut              = "menu/view/zoom/out"
	EventZoomReset            = "menu/view/zoom/reset"
)

func init() {
	application.RegisterEvent[string](EventCommand)
	application.RegisterEvent[History](EventHistory)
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
	// CheckForUpdates adds "Check for Updates…" when it is set. The item runs it
	// on a new goroutine so the menu thread never waits on the network.
	CheckForUpdates func()
	// ReportProblem adds the Help menu, with "Report a Problem…" and "Report Slowness…", when it is set. It
	// is called with the report category, "bug" or "slow", on a new goroutine.
	ReportProblem func(category string)
	// OwnWindowMenus is called on Linux with what makes the menu of a window that does not show the application's, when it is set.
	OwnWindowMenus func(add func() (*application.Menu, func()))
	// WindowsHaveNoMenuBar is true on Windows, where no window draws the menu (window.FramelessWindows). Wails binds an item's
	// accelerator while it builds a window's bar, so the menu then binds each accelerator an item shows as a key binding of the
	// application that does what a click on the item does (follower).
	WindowsHaveNoMenuBar bool
}

// keyBinder is the part of the application's key bindings the menu needs when no window draws it.
type keyBinder interface {
	Add(accelerator string, callback func(window application.Window))
	Remove(accelerator string)
}

// viewLabel is the title by which macOS knows the menu that it adds its full screen item to.
const viewLabel = "View"

// The GOOS of the systems whose menus differ from the others'.
const (
	darwin  = "darwin"
	linux   = "linux"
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

// commandTarget is the part of a window a command is sent to.
type commandTarget interface {
	DispatchWailsEvent(event *application.CustomEvent)
}

// commandBus is where the command items send: front is the window whose menu or key was used, or nil when there is
// none, or a dialog is in front.
type commandBus interface {
	emitter
	front() commandTarget
}

// appCommands is the bus of the running application.
type appCommands struct {
	emitter
	app *application.App
}

func (a appCommands) front() commandTarget {
	if window := windowservice.InFront(a.app); window != nil {
		return window
	}
	return nil
}

// commandRow is an item that runs a command of the new shell. It says the label and the command and nothing of the
// chord: what the menu binds or draws for the command is the keymap's (internal/keymap/schemes/omniview.json and what a person
// chose), so that a chord is never written twice. A command whose default row binds nothing here leaves the key to the
// page: the chord depends on what has the focus (Cmd+K clears a terminal that has it) or a terminal keeps it (Ctrl+Tab).
type commandRow struct {
	label  string
	id     string // host command the item runs
	legacy string // event the old shell listens to for the same action
}

func fileCommands() []commandRow {
	return []commandRow{
		{label: "New Tab", id: "host.tab.new", legacy: ""},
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
		{label: "Toggle Sidebar", id: "host.sidebar.toggle", legacy: ""},
		{label: "New Terminal", id: "host.terminal.new", legacy: EventTerminalCreate},
		{label: "Next Tab", id: "host.tab.next", legacy: ""},
		{label: "Previous Tab", id: "host.tab.previous", legacy: ""},
	}
}

// zoomCommands step the text size in either shell.
func zoomCommands() []commandRow {
	return []commandRow{
		{label: "Zoom In", id: "host.view.zoomIn", legacy: EventZoomIn},
		{label: "Zoom Out", id: "host.view.zoomOut", legacy: EventZoomOut},
		{label: "Reset Zoom", id: "host.view.zoomReset", legacy: EventZoomReset},
	}
}

// commandClick is the click of a row: the window in front gets the command, and with no window in front it runs
// nowhere. Every window of the old shell hears its event, as before.
func commandClick(row commandRow, bus commandBus) func(*application.Context) {
	return func(_ *application.Context) {
		if window := bus.front(); window != nil {
			window.DispatchWailsEvent(&application.CustomEvent{Name: EventCommand, Data: row.id})
		}
		if row.legacy != "" {
			bus.Emit(row.legacy)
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
	// bindings holds the accelerators the items show when no window draws the menu (AppMenuOptions.WindowsHaveNoMenuBar), and is
	// nil where the system binds them.
	bindings keyBinder
}

func newFollower(keys keymap.Keymap) *follower {
	return &follower{keys: keys, items: nil, bindings: nil}
}

// add adds an item that runs click and shows what the keymap gives its command on goos, now and after every update.
func (f *follower) add(menu *application.Menu, label, command, goos string, click func(*application.Context)) {
	entry := &followed{
		item: menu.Add(label).OnClick(click), click: click, command: command, label: label, goos: goos,
		now: shown{accelerator: "", text: ""},
	}
	f.items = append(f.items, entry)
	entry.show(entry.wanted(f.keys))
	f.bind(entry)
}

// bind makes the accelerator the item shows, if any, a key binding of the application, where the system does not bind it. Wails
// finds a pressed key by the accelerator as it writes it, and calls the binding on the UI thread, where a click never runs.
func (f *follower) bind(entry *followed) {
	accelerator := entry.item.GetAccelerator()
	if f.bindings == nil || accelerator == "" {
		return
	}
	f.bindings.Add(pressed(accelerator), func(application.Window) { go entry.click(nil) })
}

// pressed writes an accelerator as Wails writes a press of it on Windows, where it calls the minus key OEM_MINUS (keys_windows.go) and an
// item's accelerator says "-". The plus and comma keys have the same fault, and are left alone: the page answers Ctrl+= and Ctrl+,
// itself, and Wails gives it every key that it has a binding for as well.
func pressed(accelerator string) string {
	if modifiers, minus := strings.CutSuffix(accelerator, "-"); minus {
		return modifiers + "OEM_MINUS"
	}
	return accelerator
}

// updateResult is what giving the items the bindings of a keymap came to.
type updateResult struct {
	// rebuild is set where the system cannot take the change on the items it has, and nothing was changed: the menu is made again.
	rebuild bool
	// changed is whether any item shows something other than it did. A commit that changes none (the chord of an action a person accepted, or of a command the menu has no item for) leaves the menus of
	// the windows alone.
	changed bool
	// dropped are the accelerators taken off items.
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
			f.bindings.Remove(pressed(accelerator))
		}
		for _, item := range f.items {
			f.bind(item)
		}
	}
	return result
}

// addCommands adds an item for each row, with what the keymap gives it on goos: an accelerator, the chord drawn as text
// where the menu cannot bind it (Windows shows what follows a tab without binding it, which macOS and GTK cannot), or nothing.
func addCommands(menu *application.Menu, rows []commandRow, bus commandBus, goos string, follow *follower) {
	for _, row := range rows {
		follow.add(menu, row.label, row.id, goos, commandClick(row, bus))
	}
}

// addSettings adds the Settings… item, which opens the Settings window.
func addSettings(menu *application.Menu, follow *follower, goos string, openSettings func()) {
	follow.add(menu, "Settings…", "host.settings.open", goos, func(_ *application.Context) {
		go openSettings()
	})
}

// ownMenus are the menus of the windows that do not show the application's: Wails 3.1.0 on GTK4 empties and fills again the menu each window is shown with,
// under the bars already there, and the next pointer that leaves one of those reads freed memory. Each has items of its own, as Wails names an item's action
// by the item: a chord set on one menu would reach its own actions alone. Used on the main thread alone, but for the first add.
type ownMenus struct {
	build func(keys keymap.Keymap) (*application.Menu, *follower)
	keys  keymap.Keymap
	open  map[*application.Menu]*follower
}

func newOwnMenus(build func(keys keymap.Keymap) (*application.Menu, *follower), keys keymap.Keymap) *ownMenus {
	return &ownMenus{build: build, keys: keys, open: map[*application.Menu]*follower{}}
}

// add makes the menu of a window, and answers what lets it go once the window is closed.
func (m *ownMenus) add() (*application.Menu, func()) {
	menu, follow := m.build(m.keys)
	m.open[menu] = follow
	return menu, func() {
		delete(m.open, menu)
		unbind(menu)
		menu.Destroy()
	}
}

// update shows what keys says on each window's menu.
func (m *ownMenus) update(keys keymap.Keymap) {
	m.keys = keys
	for _, follow := range m.open {
		follow.update(keys)
	}
}

// unbind takes the accelerator off each item: an action stays bound after its window is gone, and would be given the key.
func unbind(menu *application.Menu) {
	for i := 0; menu.ItemAt(i) != nil; i++ {
		item := menu.ItemAt(i)
		if submenu := item.GetSubmenu(); submenu != nil {
			unbind(submenu)
		} else if item.GetAccelerator() != "" {
			item.RemoveAccelerator()
		}
	}
}

// SetupAppMenu creates and sets the application menu for Wails v3.
// It mirrors the v2 menu structure from GetMenus/CreateViewMenu but uses
// the v3 menu builder API. The menu is shared by every window; reload items
// act on the focused window and fall back to mainWindow. Its accelerators are the keymap's: the defaults and
// what a person bound. The function it returns shows the bindings a person has now on the items the menu has, on the
// main thread: Wails sets a menu as the window's only on macOS, so a menu made again would leave the old accelerators,
// and the old items, in force on Linux. A commit that changes no item touches nothing.
func SetupAppMenu(
	app *application.App,
	mainWindow *application.WebviewWindow,
	openSettings func(),
	options AppMenuOptions,
	selection keymap.Selection,
) func(keymap.Selection) {
	build := func(keys keymap.Keymap) (*application.Menu, *follower) {
		follow := newFollower(keys)
		if options.WindowsHaveNoMenuBar {
			follow.bindings = app.KeyBinding
		}
		return buildAppMenu(app, mainWindow, openSettings, options, follow), follow
	}
	menu, follow := build(keymap.NewSelection(selection))
	app.Menu.Set(menu)
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		application.InvokeAsync(followFullScreen)
	})
	history := newHistories()
	showHistory := func() { history.show(follow, frontName(app)) }
	if runtime.GOOS == darwin {
		showHistory()
		followHistory(app, mainWindow, history, showHistory)
	}
	keepPageFocus(mainWindow)
	app.Window.OnCreate(keepPageFocus)
	own := newOwnMenus(build, keymap.NewSelection(selection))
	if options.OwnWindowMenus != nil && runtime.GOOS == linux {
		options.OwnWindowMenus(own.add)
	}
	return func(next keymap.Selection) {
		keys := keymap.NewSelection(next)
		application.InvokeSync(func() {
			own.update(keys)
			if follow.update(keys).rebuild {
				menu, follow = build(keys)
				app.Menu.Set(menu)
				followFullScreen()
				if runtime.GOOS == darwin {
					showHistory()
				}
			}
		})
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
		return inFrontOrMain(windowservice.InFront(app), mainWindow, runtime.GOOS)
	}
	bus := appCommands{emitter: app.Event, app: app}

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
		if options.CheckForUpdates != nil {
			aboutMenu.Add("Check for Updates…").OnClick(func(_ *application.Context) {
				go options.CheckForUpdates()
			})
		}
		aboutMenu.AddSeparator()
		addSettings(aboutMenu, follow, runtime.GOOS, openSettings)
		appMenu.Prepend(aboutMenu)
		addFileMenu(menu, bus, func() windowCloser { return focusedWindow() }, follow)
		menu.AddRole(application.EditMenu)
		menu.AddRole(application.WindowMenu)
	}
	if runtime.GOOS != darwin {
		fileMenu := menu.AddSubmenu("File")
		addSettings(fileMenu, follow, runtime.GOOS, openSettings)
		if options.CheckForUpdates != nil {
			fileMenu.Add("Check for Updates…").OnClick(func(_ *application.Context) {
				go options.CheckForUpdates()
			})
		}
		addCommands(fileMenu, fileCommands(), bus, runtime.GOOS, follow)
		addQuit(fileMenu, app.Quit, runtime.GOOS)
	}

	addViewMenu(menu, bus, focusedWindow, options.Reload, follow)
	addCommands(menu.AddSubmenu("Go"), goCommands(), bus, runtime.GOOS, follow)
	if options.ReportProblem != nil {
		addHelpMenu(menu, options.ReportProblem)
	}
	return menu
}

// inFrontOrMain is the window the items that act on a window act on: the one in front, and the main window where there
// is none. On Linux none in front is a dialog up, behind which nothing is done.
func inFrontOrMain(front, main application.Window, goos string) application.Window {
	switch {
	case front != nil:
		return front
	case goos == linux:
		return nil
	default:
		return main
	}
}

// reloadInFront is the click of Reload, and with bypassCache of Force Reload.
func reloadInFront(focused func() application.Window, bypassCache bool) func(*application.Context) {
	return func(_ *application.Context) {
		if window := focused(); window != nil {
			windowservice.Reload(window, bypassCache)
		}
	}
}

// addQuit ends the File menu with Quit, on the systems that have no application menu. It is a quit of the person, and asks as one. On Linux
// its chord is Ctrl+Shift+Q, which quits from a terminal too: a chord of the menu is taken before the page, and Ctrl+Q is the terminal's
// (XON), so the page binds that one (useQuitChord).
func addQuit(fileMenu *application.Menu, quit func(), goos string) {
	fileMenu.AddSeparator()
	item := fileMenu.Add("Quit").OnClick(func(*application.Context) { quit() })
	if goos == linux {
		item.SetAccelerator("CmdOrCtrl+Shift+Q")
	}
}

// addHelpMenu adds the Help submenu: the two ways into the Report a problem window.
func addHelpMenu(menu *application.Menu, report func(category string)) {
	helpMenu := menu.AddSubmenu("Help")
	helpMenu.Add("Report a Problem…").OnClick(func(_ *application.Context) {
		go report("bug")
	})
	helpMenu.Add("Report Slowness…").OnClick(func(_ *application.Context) {
		go report("slow")
	})
}

// addFileMenu adds the macOS File submenu: the tab commands, then Close Window.
// macOS has no other menu item for the window: the Window role lacks one, and the
// page owns Cmd+W (it closes a tab), so the window chord is Cmd+Shift+W.
func addFileMenu(menu *application.Menu, bus commandBus, focused func() windowCloser, follow *follower) {
	fileMenu := menu.AddSubmenu("File")
	addCommands(fileMenu, fileCommands(), bus, darwin, follow)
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
// Force Reload, and zoom. Reload is added only when reload is true.
func addViewMenu(
	menu *application.Menu,
	bus commandBus,
	focusedWindow func() application.Window,
	reload bool,
	follow *follower,
) {
	viewMenu := menu.AddSubmenu(viewLabel)

	addCommands(viewMenu, viewCommands(), bus, runtime.GOOS, follow)
	viewMenu.AddSeparator()

	if reload {
		follow.add(viewMenu, "Reload", "host.window.reload", runtime.GOOS, reloadInFront(focusedWindow, false))
	}

	follow.add(viewMenu, "Force Reload", "host.window.forceReload", runtime.GOOS, reloadInFront(focusedWindow, true))

	viewMenu.AddSeparator()
	addCommands(viewMenu, zoomCommands(), bus, runtime.GOOS, follow)
}
