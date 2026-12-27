package telemetry

// deadPage is a window whose page keeps ending and is not loaded by itself. A window that is on screen is asked about;
// one that is not asks nobody. Either way the page is loaded when the window is opened next, unless it was before. Its
// methods run on one goroutine.
type deadPage struct {
	owed bool
	// shown says whether the window is on screen, ask says in a dialog of the window that it keeps crashing and calls
	// reload if the person asks for it, and load loads the page.
	shown func() bool
	ask   func(reload func())
	load  func()
}

func (p *deadPage) keepsEnding(reload func()) {
	p.owed = true
	if p.shown() {
		p.ask(reload)
	}
}

// reload loads the page: it is owed no longer.
func (p *deadPage) reload() {
	p.owed = false
	p.load()
}

// opened is told that the window came on screen.
func (p *deadPage) opened() {
	if p.owed {
		p.reload()
	}
}
