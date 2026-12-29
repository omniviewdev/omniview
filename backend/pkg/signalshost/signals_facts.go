package signalshost

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The window draws a question of datasource settings as it draws one of an action: a title with its names as values, and a row for each thing that a person decides
// by. The labels are the host's; every value is drawn as a value, whoever chose it, so that none passes for a row. The whole of the question in lines is in the
// details ([configQuestionText]).

// questionTitleParts is the title: the action and the object first.
func questionTitleParts(q *hubsignals.ConfigQuestion) []access.TitlePart {
	words := func(text string) access.TitlePart { return access.TitlePart{Text: text, Value: false, Name: ""} }
	value := func(text string) access.TitlePart {
		return access.TitlePart{Text: visible(text), Value: true, Name: ""}
	}
	titled := func(action, object, unnamed string) []access.TitlePart {
		if object == "" {
			return []access.TitlePart{words(unnamed)}
		}
		return []access.TitlePart{words(action + " "), value(object), words("?")}
	}
	switch q.Operation {
	case hubsignals.ConfigSave:
		if q.Replaces != nil {
			return titled("Replace data source", q.Replaces.Name, "Replace a data source?")
		}
		return titled("Save data source", q.Datasource, "Save a new data source?")
	case hubsignals.ConfigDelete:
		return titled("Delete data source", q.Datasource, "Delete a data source?")
	case hubsignals.ConfigTest:
		return titled("Test", q.Datasource, "Test a data source?")
	case hubsignals.ConfigDiscover:
		return titled("Read label values from", q.Datasource, "Read label values?")
	case hubsignals.ConfigPreview:
		recipe := ""
		if len(q.Details) != 0 && q.Details[0].Kind == hubsignals.DetailRecipe {
			recipe = q.Details[0].Value.Text
		}
		return titled("Run query preview", recipe, "Run a query preview?")
	case hubsignals.ConfigBind:
		told := ""
		if q.Binding != nil {
			told = q.Binding.Told.PluginName
		}
		return titled("Share resource names with", told, "Share resource names with a plugin?")
	case hubsignals.ConfigSendSignIn:
		_, host, _ := strings.Cut(q.SendsTo, "://")
		return []access.TitlePart{words("Send "), value(q.SignIn.Name), words(" to "), value(host), words("?")}
	case hubsignals.ConfigSetUp:
		return titled("Add data source", q.Datasource, "Add a data source?")
	}
	return []access.TitlePart{words("Change data source settings?")}
}

// boundSignIn is what a datasource's slot holds: a credential, nothing where Name is empty, or what could not be read.
type boundSignIn struct {
	Name, Type string
	Created    time.Time
	Unread     bool
	// OfConnection is a credential bound to the plugin's connection, which no change of a data source removes.
	OfConnection bool
}

// errBoundUnknown is a slot whose binding the host cannot name.
var errBoundUnknown = errors.New("the credential of the slot cannot be read")

// factList gathers the rows: a label stands once, with each of its values once.
type factList struct{ facts []access.Fact }

func (f *factList) add(label string, value access.FactValue) {
	at := slices.IndexFunc(f.facts, func(fact access.Fact) bool { return fact.Label == label })
	if at < 0 {
		f.facts = append(f.facts, access.Fact{Label: label, Values: []access.FactValue{value}})
		return
	}
	if !slices.Contains(f.facts[at].Values, value) {
		f.facts[at].Values = append(f.facts[at].Values, value)
	}
}

func (f *factList) say(label, text, note string) {
	f.add(label, access.FactValue{Text: text, Was: "", Note: note, Help: "", Warn: "", Address: false})
}

// address is an address that the settings send to, marked where it is not encrypted or is not what it looks like.
func (f *factList) address(label, origin string, ascii bool) {
	warn := ""
	switch {
	case !ascii:
		warn = "Not plain ASCII"
	case strings.HasPrefix(origin, "http://"):
		warn = "Not encrypted"
	}
	f.add(label, access.FactValue{Text: origin, Was: "", Note: "", Help: "", Warn: warn, Address: true})
}

// connection is a connection by the name that a person knows it by, which the window draws with its tile.
func (f *factList) connection(label string, c hubsignals.NamedConnection, note string) {
	f.add(label, access.FactValue{
		Text: cmp.Or(c.ConnectionName, c.Connection), Was: "", Note: note, Help: "", Warn: "", Address: false,
		Connection: access.ConnectionRef{Plugin: c.Plugin, Connection: c.Connection}, Tile: nil,
	})
}

// connectionID is what stands beside the name of a connection: its id, where that is another.
func connectionID(c hubsignals.NamedConnection) string {
	if c.ConnectionName == "" || c.ConnectionName == c.Connection {
		return ""
	}
	return c.Connection
}

// named is a plugin by the name that a person knows it by, with its id where it differs.
func (f *factList) named(label, name, id string) {
	if name == "" || name == id {
		f.say(label, id, "")
		return
	}
	f.say(label, name, id)
}

// questionFacts is the question as rows, and the sentences that say what a yes does beyond them. bound is the credential that the datasource's slot holds, by the
// name that a person gave it, and empty where the host cannot say.
func questionFacts(q *hubsignals.ConfigQuestion, bound *boundSignIn) ([]access.Fact, []string) {
	out := &factList{facts: nil}
	var open []string
	switch q.Operation {
	case hubsignals.ConfigBind:
		open = bindingFacts(out, q)
	case hubsignals.ConfigPreview, hubsignals.ConfigDiscover:
		open = readFacts(out, q, bound)
	case hubsignals.ConfigDelete:
		targetFacts(out, q)
		for _, reader := range q.Stops {
			out.connection("Used by", reader, "")
		}
		pluginFacts(out, q)
	case hubsignals.ConfigSave, hubsignals.ConfigTest, hubsignals.ConfigSendSignIn, hubsignals.ConfigSetUp:
		targetFacts(out, q)
		addressFacts(out, q)
		credentialFacts(out, q, bound)
		otherAddressFacts(out, q)
		changeFacts(out, q)
		shareFacts(out, q.Shares)
		pluginFacts(out, q)
		if q.Operation == hubsignals.ConfigSendSignIn {
			out.say("Until", fmt.Sprintf("%d minutes, for this window and these settings", hubsignals.SignInYes/time.Minute), "")
		}
		if q.Operation == hubsignals.ConfigSetUp && q.SignIn != nil {
			open = append(open, "The plugin is then let read the sign-in.")
		}
		if len(q.Shares) != 0 {
			open = append(open, "The names, kinds and scopes of their resources are told to it, and it runs queries for them, until you remove the sharing.")
		}
	}
	if q.Replaces != nil && q.Replaces.Incomplete {
		open = append(open, "Some saved values could not be read, so this may not show every change.")
	}
	return out.facts, open
}

// targetFacts names the datasource, with its product, and what it was called where a save renames it.
func targetFacts(out *factList, q *hubsignals.ConfigQuestion) {
	if q.Datasource == "" {
		out.say("Target", "The connection's own source", "")
		return
	}
	note := ""
	if q.Type != nil {
		note = q.Type.Name
	}
	if old := q.Replaces; old != nil {
		if old.TypeChanged && old.Type != nil {
			note += ", was " + old.Type.Name
		}
		if old.NameChanged {
			note = strings.TrimPrefix(note+", was "+old.Name, ", ")
		}
	}
	out.say("Target", q.Datasource, note)
}

func pluginFacts(out *factList, q *hubsignals.ConfigQuestion) {
	out.named("Plugin", q.PluginName, q.Plugin)
	if fixed, ok := fixedConnections()[q.Plugin]; !ok || fixed.ID != q.Connection {
		out.connection("Connection", hubsignals.NamedConnection{Plugin: q.Plugin, PluginName: q.PluginName, Connection: q.Connection, ConnectionName: q.Connection}, "")
	}
}

// addressFacts says where the datasource sends, and where the one that it replaces sent.
func addressFacts(out *factList, q *hubsignals.ConfigQuestion) {
	ascii := func(setting hubsignals.QuestionSetting) bool {
		return !strings.ContainsFunc(setting.Value, func(r rune) bool { return r >= utf8.RuneSelf })
	}
	send := func(label string, settings []hubsignals.QuestionSetting) {
		for _, setting := range settings {
			for _, origin := range setting.URLOrigins {
				out.address(label, origin, ascii(setting))
			}
			if setting.URL && len(setting.URLOrigins) == 0 {
				name, _ := settingName(q, setting.Name)
				out.say(label, "An address that cannot be named", name)
			}
		}
	}
	// Where a sign-in goes is one origin, the one that the host holds its lease to, and no setting adds to it.
	if q.SendsTo != "" {
		out.address("Sends to", q.SendsTo, true)
	} else {
		send("Sends to", q.Settings)
	}
	if len(out.facts) != 0 && out.facts[len(out.facts)-1].Label != "Sends to" && len(q.Settings) != 0 {
		out.say("Sends to", "No address could be read from the settings", "")
	}
	if old := q.Replaces; old != nil {
		var moved []hubsignals.QuestionSetting
		for _, setting := range old.Settings {
			if !slices.ContainsFunc(q.Settings, func(s hubsignals.QuestionSetting) bool { return s.Name == setting.Name && s.Value == setting.Value }) {
				moved = append(moved, setting)
			}
		}
		send("Until now", moved)
	}
}

// credentialFacts says which credential goes with it: the sign-in of a try, or what the datasource's slot holds.
func credentialFacts(out *factList, q *hubsignals.ConfigQuestion, bound *boundSignIn) {
	switch signIn := q.SignIn; {
	case signIn != nil && signIn.Typed:
		out.say("Credential", cmp.Or(signIn.Name, "A sign-in"), "typed now")
	case signIn != nil:
		out.say("Credential", signIn.Name, plugin.CredentialTypeTitle(signIn.Type)+", saved "+signIn.Created.UTC().Format(time.DateOnly))
	case q.CredentialSlot != "":
		slotFacts(out, q, bound)
	default:
		note := ""
		// A test of values that are not saved says nothing of a token, which a passed test would be read to.
		if q.Operation == hubsignals.ConfigTest && q.DatasourceID == "" {
			note = "none is tested"
		}
		out.say("Credential", "None", note)
	}
}

// slotFacts says what the datasource's slot holds. A real name stands with its type and when it was saved, so that no name passes for the host's own words.
func slotFacts(out *factList, q *hubsignals.ConfigQuestion, bound *boundSignIn) {
	value := access.FactValue{Text: "Nothing bound", Was: "", Note: "", Help: "", Warn: "", Address: false}
	switch {
	case bound.Unread:
		value.Text = "Could not be read"
	case bound.Name != "":
		value.Text, value.Note = bound.Name, plugin.CredentialTypeTitle(bound.Type)+", saved "+bound.Created.UTC().Format(time.DateOnly)
		if len(q.Origins) == 0 {
			value.Warn = "Pinned to no address"
		}
		if q.Replaces != nil && !bound.OfConnection && moves(q) {
			// A plugin may forget a credential that was bound for where a source was until now.
			value.Warn = "May be removed: sign in again"
		}
	}
	out.add("Credential", value)
}

// moves says whether a save changes a source's kind, or a setting that can say where it goes or as whom: a yes, a no and a number cannot.
func moves(q *hubsignals.ConfigQuestion) bool {
	says := func(of, in []hubsignals.QuestionSetting) bool {
		return slices.ContainsFunc(of, func(setting hubsignals.QuestionSetting) bool {
			_, kind := settingName(q, setting.Name)
			return kind != signals.SettingBoolean && kind != signals.SettingInteger &&
				!slices.ContainsFunc(in, func(s hubsignals.QuestionSetting) bool { return s.Name == setting.Name && s.Value == setting.Value })
		})
	}
	return q.Replaces.TypeChanged || says(q.Settings, q.Replaces.Settings) || says(q.Replaces.Settings, q.Settings)
}

// changeFacts is what a save changes of the datasource that it replaces, each setting with what it was; nothing changed is no row.
func changeFacts(out *factList, q *hubsignals.ConfigQuestion) {
	old := q.Replaces
	if old == nil {
		return
	}
	named := func(name string) func(hubsignals.QuestionSetting) bool {
		return func(s hubsignals.QuestionSetting) bool { return s.Name == name }
	}
	change := func(text, was, note string) {
		out.add("Changes", access.FactValue{Text: text, Was: was, Note: note, Help: "", Warn: "", Address: false})
	}
	words := func(setting hubsignals.QuestionSetting) (string, string) {
		name, kind := settingName(q, setting.Name)
		return name, saidValue(kind, setting.Value)
	}
	for _, setting := range q.Settings {
		name, value := words(setting)
		switch at := slices.IndexFunc(old.Settings, named(setting.Name)); {
		case at < 0:
			change(value, "", name+", new")
		case old.Settings[at].Value != setting.Value:
			_, was := words(old.Settings[at])
			change(value, was, name)
		}
	}
	for _, setting := range old.Settings {
		if !slices.ContainsFunc(q.Settings, named(setting.Name)) {
			name, value := words(setting)
			change(value, "", name+", removed")
		}
	}
	if old.SlotChanged {
		change(cmp.Or(q.CredentialSlot, "none"), cmp.Or(old.CredentialSlot, "none"), "Credential slot")
	}
}

// shareFacts is which connections a new source is told of, what their queries are sent with and which sharing it ends.
func shareFacts(out *factList, shares []hubsignals.BindingQuestion) {
	for _, share := range shares {
		out.connection("Shared with", share.About, share.About.PluginName)
		for _, value := range share.Values {
			out.say("Queries sent with", value.Value, value.Name+", for "+share.About.ConnectionName)
		}
		if share.Wide != nil {
			out.say("Ends", "Sharing of every data source", share.About.ConnectionName)
		}
	}
}

// settingName is what the form calls a setting, and the type it is of.
func settingName(q *hubsignals.ConfigQuestion, name string) (string, signals.SettingType) {
	if at := slices.IndexFunc(q.Fields, func(f signals.SettingField) bool { return f.Name == name }); at >= 0 {
		return cmp.Or(q.Fields[at].Display, name), q.Fields[at].Type
	}
	return name, ""
}

// otherAddressFacts names the settings with no address that was read which may still name one, as a proxy's host does.
func otherAddressFacts(out *factList, q *hubsignals.ConfigQuestion) {
	var others []hubsignals.QuestionSetting
	for _, setting := range q.Settings {
		name, kind := settingName(q, setting.Name)
		switch {
		case setting.URL || len(setting.URLOrigins) != 0 || setting.Value == "":
		case mayNameAnAddress(kind, setting.Value):
			out.say("May name an address", setting.Value, name)
		default:
			others = append(others, setting)
		}
	}
	for _, setting := range others {
		name, kind := settingName(q, setting.Name)
		out.say("Other settings", saidValue(kind, setting.Value), name)
	}
}

// saidValue is a setting's value as a person reads it: yes or no for a switch.
func saidValue(kind signals.SettingType, value string) string {
	if said, ok := map[string]string{"true": "yes", "false": "no"}[value]; ok && kind == signals.SettingBoolean {
		return said
	}
	return value
}

// readFacts is a preview or a read of label values: whose source answers, and what is asked of it.
func readFacts(out *factList, q *hubsignals.ConfigQuestion, bound *boundSignIn) []string {
	var open []string
	if q.Receiver != nil && q.Subject != nil {
		open = append(open, "This resource's name and query go to the plugin below, to run on its access.")
		out.named("Goes to", q.Receiver.PluginName, q.Receiver.Plugin)
		out.connection("Its connection", *q.Receiver, connectionID(*q.Receiver))
		out.named("Resource of", q.Subject.PluginName, q.Subject.Plugin)
		out.connection("Resource's connection", *q.Subject, connectionID(*q.Subject))
	} else {
		targetFacts(out, q)
	}
	addressFacts(out, q)
	if q.CredentialSlot != "" {
		credentialFacts(out, q, bound)
	}
	otherAddressFacts(out, q)
	for _, detail := range q.Details {
		text := detail.Value.Text
		note := detail.Name
		if detail.Value.Bytes > len(text) {
			note = strings.TrimPrefix(note+fmt.Sprintf(", cut: %d bytes in all", detail.Value.Bytes), ", ")
		}
		label := map[hubsignals.QuestionDetailKind]string{
			hubsignals.DetailMetric: "Metric", hubsignals.DetailLabel: "Label", hubsignals.DetailMatcher: "Matching", hubsignals.DetailRecipe: "Recipe",
			hubsignals.DetailEvaluator: "Evaluator", hubsignals.DetailExpression: "Expression", hubsignals.DetailParam: "Parameter",
			hubsignals.DetailSubject: "Subject", hubsignals.DetailWindow: "Window",
		}[detail.Kind]
		out.say(cmp.Or(label, "Asked"), text, note)
	}
	if q.Receiver == nil {
		pluginFacts(out, q)
	}
	return open
}

// bindingFacts says who is told of whose resources, and what else of the sharing changes.
func bindingFacts(out *factList, q *hubsignals.ConfigQuestion) []string {
	binding := q.Binding
	out.named("Told", binding.Told.PluginName, binding.Told.Plugin)
	out.connection("Its connection", binding.Told, "")
	out.connection("Whose names", binding.About, binding.About.PluginName)
	if q.DatasourceID == "" {
		out.say("Data source", "Every data source of that connection", "")
	} else {
		out.say("Data source", q.Datasource, "")
	}
	replaced := cmp.Or(binding.Replaces, binding.Wide)
	for _, value := range binding.Values {
		out.say("Queries sent with", value.Value, value.Name)
	}
	if replaced != nil {
		for _, old := range replaced.Values {
			at := slices.IndexFunc(binding.Values, func(v hubsignals.BindingValue) bool { return v.Name == old.Name })
			switch {
			case at < 0:
				out.say("Changes", old.Value, old.Name+", removed")
			case binding.Values[at].Value != old.Value:
				out.add("Changes", access.FactValue{Text: binding.Values[at].Value, Was: old.Value, Note: old.Name, Help: "", Warn: "", Address: false})
			}
		}
	}
	for _, kept := range binding.Kept {
		out.say("Stays shared", cmp.Or(binding.Names[kept.Datasource], kept.Datasource), "")
	}
	open := []string{
		"The names, kinds and scopes of its resources are told to that plugin, until you remove this sharing.",
		"That plugin also runs queries that the plugin of those resources wrote, on its own connection.",
	}
	if binding.Wide != nil {
		open = append(open, "This ends the sharing of every data source of that connection.")
	}
	return open
}
