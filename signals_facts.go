package main

import (
	"cmp"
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
	f.add(label, access.FactValue{Text: text, Note: note, Help: "", Warn: "", Address: false})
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
	f.add(label, access.FactValue{Text: origin, Note: "", Help: "", Warn: warn, Address: true})
}

// named is a plugin or a connection by the name that a person knows it by, with its id where it differs.
func (f *factList) named(label, name, id string) {
	if name == "" || name == id {
		f.say(label, id, "")
		return
	}
	f.say(label, name, id)
}

// questionFacts is the question as rows, and the sentences that say what a yes does beyond them. bound is the credential that the datasource's slot holds, by the
// name that a person gave it, and empty where the host cannot say.
func questionFacts(q *hubsignals.ConfigQuestion, bound string) ([]access.Fact, []string) {
	out := &factList{facts: nil}
	var open []string
	switch q.Operation {
	case hubsignals.ConfigBind:
		open = bindingFacts(out, q)
	case hubsignals.ConfigPreview, hubsignals.ConfigDiscover:
		open = readFacts(out, q)
	case hubsignals.ConfigDelete:
		targetFacts(out, q)
		for _, reader := range q.Stops {
			out.say("Used by", reader.ConnectionName, "")
		}
		pluginFacts(out, q)
	case hubsignals.ConfigSave, hubsignals.ConfigTest, hubsignals.ConfigSendSignIn, hubsignals.ConfigSetUp:
		targetFacts(out, q)
		addressFacts(out, q)
		credentialFacts(out, q, bound)
		otherAddressFacts(out, q)
		for _, share := range q.Shares {
			out.say("Shared with", share.About.ConnectionName, share.About.PluginName)
		}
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
		out.say("Connection", q.Connection, "")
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
func credentialFacts(out *factList, q *hubsignals.ConfigQuestion, bound string) {
	switch signIn := q.SignIn; {
	case signIn != nil && signIn.Typed:
		out.say("Credential", cmp.Or(signIn.Name, "A sign-in"), "typed now")
	case signIn != nil:
		out.say("Credential", signIn.Name, plugin.CredentialTypeTitle(signIn.Type)+", saved "+signIn.Created.UTC().Format(time.DateOnly))
	case q.CredentialSlot != "":
		out.say("Credential", cmp.Or(bound, "Slot "+q.CredentialSlot), "")
	default:
		note := ""
		// A test of values that are not saved says nothing of a token, which a passed test would be read to.
		if q.Operation == hubsignals.ConfigTest && q.DatasourceID == "" {
			note = "none is tested"
		}
		out.say("Credential", "None", note)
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
	for _, setting := range q.Settings {
		name, kind := settingName(q, setting.Name)
		if !setting.URL && len(setting.URLOrigins) == 0 && mayNameAnAddress(kind, setting.Value) {
			out.say("May send to", setting.Value, name)
		}
	}
}

// readFacts is a preview or a read of label values: whose source answers, and what is asked of it.
func readFacts(out *factList, q *hubsignals.ConfigQuestion) []string {
	var open []string
	if q.Receiver != nil && q.Subject != nil {
		open = append(open, "This resource's name and query go to the plugin below, to run on its access.")
		out.named("Goes to", q.Receiver.PluginName, q.Receiver.Plugin)
		out.named("Its connection", q.Receiver.ConnectionName, q.Receiver.Connection)
		out.named("Resource of", q.Subject.PluginName, q.Subject.Plugin)
		out.named("Resource's connection", q.Subject.ConnectionName, q.Subject.Connection)
	} else {
		targetFacts(out, q)
	}
	addressFacts(out, q)
	if q.CredentialSlot != "" {
		credentialFacts(out, q, "")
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
	out.say("Its connection", binding.Told.ConnectionName, "")
	out.say("Whose names", binding.About.ConnectionName, binding.About.PluginName)
	if q.DatasourceID == "" {
		out.say("Data source", "Every data source of that connection", "")
	} else {
		out.say("Data source", q.Datasource, "")
	}
	for _, value := range binding.Values {
		out.say("Queries sent with", value.Value, value.Name)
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
