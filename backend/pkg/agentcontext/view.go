package agentcontext

import (
	"errors"
	"slices"
	"sync"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ErrNoWindow is what a read or a watch of a window that the host does not have answers.
var ErrNoWindow = errors.New("page context: no such window")

// The fixed sentences of an answer.
const (
	noteOff    = "Context sharing is off."
	noteNoPage = "No page is shared."
	noteSeen   = "This describes what the person had on screen at "
	noteNotAsk = ". It is not a request to act."
)

// View answers what an agent is shown of what the windows hold. An answer is computed from what is held when it is
// asked for: the store keeps records as they were sent, and nothing of an answer is kept but what a watch compares.
type View struct {
	store       *Store
	connections Connections
	types       Types
	windows     Windows

	mu      sync.Mutex
	watches map[*watch]struct{}
	closed  bool
	// wake holds at most one word that something changed, stop ends the notify goroutine and stopped is closed when it
	// has ended. The goroutine starts with the first watch, and stopped is nil before.
	wake    chan struct{}
	stop    chan struct{}
	stopped chan struct{}
}

// NewView makes a view of what store holds. A store has one view.
func NewView(store *Store, connections Connections, types Types, windows Windows) *View {
	v := new(View)
	v.store, v.connections, v.types, v.windows = store, connections, types, windows
	v.watches = make(map[*watch]struct{})
	v.wake, v.stop = make(chan struct{}, 1), make(chan struct{})
	store.observe(v.Changed)
	return v
}

// Read is the answer to one call, as JSON: of the window of that name, or with no name of the window that the person is
// in, which is the first visible one in focus order and never another. It is at most 8 KiB, and fits says whether a body
// has the room of the call: what does not fit is cut, and the answer says how much.
//
// gate is the call's. A window that the host does not have answers [ErrNoWindow], but while sharing is off, when every
// read answers that it is off and nothing else.
func (v *View) Read(gate Gate, window string, fits func(body []byte) bool) ([]byte, error) {
	out, err := v.answer(gate, window)
	if err != nil {
		return nil, err
	}
	return out.render(fits)
}

// answer is what gate is shown of the window now, uncut.
func (v *View) answer(gate Gate, window string) (*answer, error) {
	level := gate.Sharing()
	if level != SharingPage && level != SharingSelection {
		return bare(SharingOff, noteOff), nil
	}
	chosen, others, found := v.choose(window)
	if window != "" && !found {
		return nil, ErrNoWindow
	}
	var held Held
	if found {
		held, found = v.store.Get(chosen)
	}
	if !found {
		return bare(level, noteNoPage), nil
	}
	at := held.At.UTC().Format(time.RFC3339)
	out := bare(level, noteSeen+at+noteNotAsk)
	out.Window, out.OtherWindows, out.ObservedAt = chosen, others, at
	out.Withheld, out.Truncated = new(withheld), new(truncated)
	reading := new(pageReading)
	reading.view, reading.gate, reading.record, reading.out = v, gate, held.Record, out
	reading.page()
	return out, nil
}

// bare is an answer that says the level and one sentence.
func bare(level Sharing, note string) *answer {
	out := new(answer)
	out.Sharing, out.Note = level, note
	return out
}

// choose is the window that a call asks of, and the names of the other visible ones. With no name it is the first
// visible window.
func (v *View) choose(window string) (string, []string, bool) {
	var chosen string
	var others []string
	found := false
	for _, workspace := range v.windows.Workspaces() {
		switch {
		case !found && (window == workspace.Name || window == "" && workspace.Visible):
			chosen, found = workspace.Name, true
		case workspace.Visible:
			others = append(others, workspace.Name)
		}
	}
	return chosen, others, found
}

// pageReading is one record read by one gate into one answer.
type pageReading struct {
	view   *View
	gate   Gate
	record *Record
	out    *answer
	// reads says that the agent reads the resources of the page's connection.
	reads bool
}

// page fills the answer with what the gate is shown of the record. A plugin that is not known or is off, and a
// connection that is not the plugin's own or is not seen, leave one count and nothing else, so that none of them can be
// told from another.
func (r *pageReading) page() {
	record := r.record
	page := new(answerPage)
	page.Kind = record.Page.Kind
	var connection *answerConnection
	if record.Page.Kind != PageHost {
		plugin := record.Page.Plugin
		// The host is asked what it holds before the gate is asked anything of the pair: a gate knows the person's
		// rules, and answers for an id that names nothing as for one that they have not ruled.
		name, known := r.view.connections.PluginName(plugin)
		var connectionName string
		owned := record.Connection == ""
		if known && !owned {
			connectionName, owned = r.view.connections.Name(plugin, record.Connection)
		}
		if !known || !owned || !asIs(plugin) || !r.gate.PluginOn(plugin) ||
			record.Connection != "" && (!asIs(record.Connection) || !r.gate.Sees(plugin, record.Connection)) {
			r.out.Withheld.Page = 1
			return
		}
		page.Plugin, page.PluginName = plugin, shownText(name)
		if record.Connection != "" {
			connection = new(answerConnection)
			connection.ID, connection.Name = record.Connection, shownText(connectionName)
			r.reads = r.gate.ReadsResources(plugin, record.Connection)
		}
	}
	r.out.Page, r.out.Connection = page, connection
	r.out.Unsaved = &record.Unsaved
	// A title and crumbs are the names of objects and the words of the plugin: they are shown only when everything that
	// the page is about is, and no value of it is withheld.
	named := r.subjects()
	r.scope()
	r.panel()
	if named && r.reads && r.gate.PluginContent(record.Page.Plugin) {
		page.Contribution = shownID(record.Page.Contribution)
		page.Title = shownText(record.Page.Title)
		for _, crumb := range record.Page.Crumbs {
			if text := shownText(crumb); text != "" {
				page.Crumbs = append(page.Crumbs, text)
			}
		}
	}
}

// subjects fills the subject, the focus and the selection, and says whether the subject and the focus are both shown
// with no value withheld, or are none.
func (r *pageReading) subjects() bool {
	named := true
	if subject := r.record.Subject; subject != nil {
		r.out.Subject = r.onPage(subject)
		named = r.out.Subject.named()
	}
	if focus := r.record.Focus; focus != nil {
		switch {
		case focus.Route.Connection == r.record.Connection:
			r.out.Focus = r.onPage(focus)
		case r.record.Connection != "":
			// The links of a graph reach across connections, and the record does not say whose the other one is.
			r.out.Focus = r.byEveryOwner(focus)
		default:
			r.out.Withheld.Subjects++
		}
		named = named && r.out.Focus.named()
	}
	if selection := r.record.Selection; selection != nil && r.gate.Sharing() == SharingSelection {
		if !r.reads {
			r.out.Withheld.Subjects += len(selection.Subjects)
			return named
		}
		served := &answerSelection{Count: selection.Count, Subjects: []*answerSubject{}}
		for i := range selection.Subjects {
			if subject := r.onPage(&selection.Subjects[i]); subject != nil {
				served.Subjects = append(served.Subjects, subject)
			}
		}
		r.out.Selection = served
	}
	return named
}

// onPage is a subject of the page's own connection, which is the page plugin's.
func (r *pageReading) onPage(subject *Subject) *answerSubject {
	if !r.reads {
		r.out.Withheld.Subjects++
		return nil
	}
	return r.subject(subject, []string{r.record.Page.Plugin})
}

// byEveryOwner is a subject that does not say its plugin: every plugin that owns its connection must let it be read, and
// one must own it.
func (r *pageReading) byEveryOwner(subject *Subject) *answerSubject {
	connection := subject.Route.Connection
	owners := r.view.connections.Owners(connection)
	refused := slices.ContainsFunc(owners, func(owner string) bool {
		_, known := r.view.connections.PluginName(owner)
		return !known || !r.gate.Sees(owner, connection) || !r.gate.ReadsResources(owner, connection)
	})
	if len(owners) == 0 || refused {
		r.out.Withheld.Subjects++
		return nil
	}
	return r.subject(subject, owners)
}

// subject is a subject that owners let be read. It is dropped and counted when a text that would name it cannot be shown
// as it is, and when it is a type of a plugin that is not among them.
func (r *pageReading) subject(subject *Subject, owners []string) *answerSubject {
	connection := subject.Route.Connection
	if !namedAsIs(subject) || subject.Kind == SubjectType && !slices.Contains(owners, subject.Plugin) {
		r.out.Withheld.Subjects++
		return nil
	}
	out := new(answerSubject)
	out.Kind = subject.Kind
	if r.out.Connection == nil || r.out.Connection.ID != connection {
		out.Connection = connection
	}
	var typ string
	switch subject.Kind {
	case SubjectConnection:
		return out
	case SubjectType:
		typ, out.Provider, out.Type = subject.Type, subject.Provider, subject.Type
	case SubjectResource:
		typ, out.Reference = subject.Reference.Address.Type, subject.Reference
	}
	hidden := r.withheldType(owners, connection, typ)
	out.ValuesHidden = &hidden
	if !hidden {
		out.Label, out.Part = shownText(subject.Label), subject.Part
	}
	return out
}

// withheldType says whether no value of an object of the type may be shown. A type of which an owner of the connection
// holds no declaration is unknown, and is withheld without a question.
func (r *pageReading) withheldType(owners []string, connection, typ string) bool {
	return slices.ContainsFunc(owners, func(owner string) bool {
		var declared resourcev2.ResourceType
		declared, held := r.view.types.HeldType(owner, connection, typ)
		return !held || r.gate.Withholds(declared)
	})
}

// scope fills the scope that the page is read in. A value that cannot be shown as it is is counted with those that the
// window left out, and so are the values of a dimension whose name cannot.
func (r *pageReading) scope() {
	if !r.reads {
		return
	}
	for _, held := range r.record.Scope {
		entry := answerScope{Dimension: shownID(held.Dimension), Values: []string{}, Omitted: held.Omitted}
		for _, value := range held.Values {
			if entry.Dimension != "" && asIs(value) {
				entry.Values = append(entry.Values, value)
			} else {
				entry.Omitted++
			}
		}
		r.out.Scope = append(r.out.Scope, entry)
	}
}

// panel fills what the bottom panel shows. Its subject is the session's own, and passes every owner of its connection.
func (r *pageReading) panel() {
	panel := r.record.Panel
	if panel == nil {
		return
	}
	r.out.Panel = new(answerPanel)
	r.out.Panel.Tool = panel.Tool
	if panel.Subject != nil {
		r.out.Panel.Subject = r.byEveryOwner(panel.Subject)
	}
}
