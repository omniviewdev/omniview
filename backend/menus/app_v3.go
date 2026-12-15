package menus

import (
	"runtime"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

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
}

// darwin is the GOOS of macOS, whose menu differs from the other platforms'.
const darwin = "darwin"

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

// keyName writes a key of the SDK's notation as Wails writes it: an arrow is Left, Right, Up or Down. Wails reads the
// case of a named key itself.
func keyName(key string) string {
	if direction, ok := strings.CutPrefix(key, "Arrow"); ok {
		return direction
	}
	return key
}

// join writes a chord of the SDK's notation with its modifiers written as modifier writes them.
func join(chord string, modifier func(string) string) string {
	parts := strings.Split(chord, "+")
	last := len(parts) - 1
	written := make([]string, 0, len(parts))
	for _, part := range parts[:last] {
		written = append(written, modifier(part))
	}
	return strings.Join(append(written, keyName(parts[last])), "+")
}

// acceleratorOf writes a chord as the accelerator Wails takes.
func acceleratorOf(chord string) string {
	return join(chord, acceleratorModifier)
}

// textOf writes a chord as the text that follows a label.
func textOf(chord string) string {
	return join(chord, textModifier)
}

// bind gives an item the accelerator the keymap binds for the command on this system, if it binds one.
func bind(item *application.MenuItem, keys keymap.Keymap, command, goos string) {
	if mode, chord := keys.Menu(command, goos); mode == keymap.Accelerator {
		item.SetAccelerator(acceleratorOf(chord))
	}
}

// addCommands adds an item for each row, with what the keymap gives it on goos: an accelerator, the chord drawn as text
// where the menu cannot bind it (Windows shows what follows a tab without binding it, which macOS and GTK cannot), or nothing.
func addCommands(menu *application.Menu, rows []commandRow, events emitter, goos string, keys keymap.Keymap) {
	for _, row := range rows {
		mode, chord := keys.Menu(row.id, goos)
		label := row.label
		if mode == keymap.Text {
			label += "\t" + textOf(chord)
		}

		item := menu.Add(label).OnClick(commandClick(row, events))
		if mode == keymap.Accelerator {
			item.SetAccelerator(acceleratorOf(chord))
		}
	}
}

// addSettings adds the Settings… item, which opens the Settings window.
func addSettings(menu *application.Menu, keys keymap.Keymap, goos string, openSettings func()) {
	item := menu.Add("Settings…").OnClick(func(_ *application.Context) {
		go openSettings()
	})
	bind(item, keys, "host.settings.open", goos)
}

// SetupAppMenu creates and sets the application menu for Wails v3.
// It mirrors the v2 menu structure from GetMenus/CreateViewMenu but uses
// the v3 menu builder API. The menu is shared by every window; reload items
// act on the focused window and fall back to mainWindow. Its accelerators are the keymap's: the defaults and
// what a person bound. The function it returns builds the menu again for the bindings a person has now, and
// sets it as the application's.
func SetupAppMenu(
	app *application.App,
	mainWindow *application.WebviewWindow,
	openSettings func(),
	options AppMenuOptions,
	bound keymap.Bound,
) func(keymap.Bound) {
	build := func(bound keymap.Bound) *application.Menu {
		return buildAppMenu(app, mainWindow, openSettings, options, keymap.New(bound))
	}
	app.Menu.Set(build(bound))
	return func(next keymap.Bound) {
		menu := build(next)
		application.InvokeSync(func() {
			app.Menu.Set(menu)
		})
	}
}

func buildAppMenu(
	app *application.App,
	mainWindow *application.WebviewWindow,
	openSettings func(),
	options AppMenuOptions,
	keys keymap.Keymap,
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
		addSettings(aboutMenu, keys, runtime.GOOS, openSettings)
		appMenu.Prepend(aboutMenu)
		addFileMenu(menu, app.Event, func() windowCloser { return focusedWindow() }, keys)
		menu.AddRole(application.EditMenu)
		menu.AddRole(application.WindowMenu)
	}
	if runtime.GOOS != darwin {
		fileMenu := menu.AddSubmenu("File")
		addSettings(fileMenu, keys, runtime.GOOS, openSettings)
		addCommands(fileMenu, fileCommands(), app.Event, runtime.GOOS, keys)
	}

	addViewMenu(menu, app, focusedWindow, options.Reload, keys)
	return menu
}

// addFileMenu adds the macOS File submenu: the tab commands, then Close Window.
// macOS has no other menu item for the window: the Window role lacks one, and the
// page owns Cmd+W (it closes a tab), so the window chord is Cmd+Shift+W.
func addFileMenu(menu *application.Menu, events emitter, focused func() windowCloser, keys keymap.Keymap) {
	fileMenu := menu.AddSubmenu("File")
	addCommands(fileMenu, fileCommands(), events, darwin, keys)
	fileMenu.AddSeparator()
	closeWindow := fileMenu.Add("Close Window").OnClick(closeFocused(focused))
	bind(closeWindow, keys, "host.window.close", darwin)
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
	app *application.App,
	focusedWindow func() application.Window,
	reload bool,
	keys keymap.Keymap,
) {
	viewMenu := menu.AddSubmenu("View")

	addCommands(viewMenu, viewCommands(), app.Event, runtime.GOOS, keys)
	viewMenu.AddSeparator()

	if reload {
		bind(viewMenu.Add("Reload").OnClick(func(_ *application.Context) {
			focusedWindow().Reload()
		}), keys, "host.window.reload", runtime.GOOS)
	}

	bind(viewMenu.Add("Force Reload").OnClick(func(_ *application.Context) {
		focusedWindow().ForceReload()
	}), keys, "host.window.forceReload", runtime.GOOS)

	// The new shell reads no text size yet, so these three do nothing in it.
	viewMenu.AddSeparator()
	bind(viewMenu.Add("Zoom In").OnClick(func(_ *application.Context) {
		focusedWindow().EmitEvent(EventZoomIn)
	}), keys, "host.view.zoomIn", runtime.GOOS)
	bind(viewMenu.Add("Zoom Out").OnClick(func(_ *application.Context) {
		focusedWindow().EmitEvent(EventZoomOut)
	}), keys, "host.view.zoomOut", runtime.GOOS)
	bind(viewMenu.Add("Reset Zoom").OnClick(func(_ *application.Context) {
		focusedWindow().EmitEvent(EventZoomReset)
	}), keys, "host.view.zoomReset", runtime.GOOS)
}
