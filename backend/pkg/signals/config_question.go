package signals

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
)

// ConfigOperation is an operation that a person is asked about.
type ConfigOperation string

const (
	ConfigSave     ConfigOperation = "save"
	ConfigDelete   ConfigOperation = "delete"
	ConfigTest     ConfigOperation = "test"
	ConfigDiscover ConfigOperation = "discover"
	ConfigPreview  ConfigOperation = "preview"
	// ConfigBind lets another plugin be told of a connection's resources ([ConfigQuestion.Binding]).
	ConfigBind ConfigOperation = "bind"
	// ConfigSendSignIn sends a saved sign-in to an address for a test of a source that is not saved.
	ConfigSendSignIn ConfigOperation = "send sign-in"
	// ConfigSetUp saves a source, binds its sign-in and shares it with connections ([ConfigQuestion.Shares]).
	ConfigSetUp ConfigOperation = "set up"
)

// QuestionSignIn is the sign-in of a source that is tried or set up.
type QuestionSignIn struct {
	// Name is the name that the person gave the saved sign-in, or gives the typed one.
	Name string
	// Typed says that it was typed now, and is not a saved one.
	Typed bool
	// Type and Created are of a saved one, and tell it from another of the same name, which a page can give.
	Type    string
	Created time.Time
}

// NamedConnection is a connection with the names that a person knows it and its plugin by.
type NamedConnection struct {
	Plugin, PluginName, Connection, ConnectionName string
}

// BindingQuestion is who would be told of whose resources.
type BindingQuestion struct {
	// About is the connection whose resources are named, and Told the plugin's connection that is told of them.
	About, Told NamedConnection
	// Values are what would fill the inputs of the recipes that the provider evaluates for About.
	Values []BindingValue
	// Replaces is the saved binding of the same datasource, whose place this one takes, and Wide the saved binding of
	// every datasource that a binding of one ends; each is nil for none. Kept are the other saved bindings of the two
	// connections, which stay.
	Replaces, Wide *Binding
	Kept           []Binding
	// Names are the names of the datasources of Told by their ids, for those that its plugin lists.
	Names map[string]string
}

// MaxQuestionTextBytes is the most of one text of a request that a question holds.
const MaxQuestionTextBytes = 512

// MaxQuestionOrigins is the most origins that a question names for one setting.
const MaxQuestionOrigins = 16

// QuestionText is a text that may be cut: Bytes is the length of the whole.
type QuestionText struct {
	Text  string
	Bytes int
}

// QuestionSetting is a setting of a datasource that has a value.
type QuestionSetting struct {
	Name string
	// Value is the whole value, which the SDK bounds: what is not shown could name another destination.
	Value string
	// URL says that the value is or holds a destination: the setting takes a URL, or the value mentions one.
	URL bool
	// URLOrigins are where the URLs of the value send, in canonical ASCII (scheme://host:port): a name of another script is never here. A setting that takes a URL has
	// its one. Another text has the origin of every URL it mentions, or none when one of them has no origin or there are more than [MaxQuestionOrigins]. It is empty also
	// for a URL of a datasource that is only removed or replaced and that has no origin.
	URLOrigins []string
	// Changed says, of a Save that replaces a datasource, that the value is not the same on the other side, or has none there.
	Changed bool
}

// QuestionDetailKind names what a detail of a question is.
type QuestionDetailKind string

const (
	DetailMetric     QuestionDetailKind = "metric"
	DetailLabel      QuestionDetailKind = "label"
	DetailMatcher    QuestionDetailKind = "matcher"
	DetailWindow     QuestionDetailKind = "window"
	DetailRecipe     QuestionDetailKind = "recipe"
	DetailEvaluator  QuestionDetailKind = "evaluator"
	DetailExpression QuestionDetailKind = "expression"
	DetailParam      QuestionDetailKind = "param"
	DetailSubject    QuestionDetailKind = "subject"
)

// QuestionDetail is one thing that a discovery or a preview sends. Name is the name of a matcher, a parameter or a part of the subject, and empty otherwise.
type QuestionDetail struct {
	Kind  QuestionDetailKind
	Name  string
	Value QuestionText
}

// QuestionType is the product that a datasource is of: the id and the name that its plugin gives it, which are the plugin's text.
type QuestionType struct {
	ID, Name string
}

// ReplacedDatasource is the saved datasource that a Save replaces, as it is now.
type ReplacedDatasource struct {
	Name           string
	Settings       []QuestionSetting
	CredentialSlot string
	Origins        []string
	// Incomplete says that the plugin's answer left a value out for reading as a credential, of this datasource or another of the connection.
	Incomplete               bool
	NameChanged, SlotChanged bool
	// Type is the product that it is of, nil for none, and TypeChanged says that the Save gives it another.
	Type        *QuestionType
	TypeChanged bool
}

// ConfigQuestion is what a person is asked before the host does an operation that sends a credential or changes where one is sent. It is the approver's own: nothing that
// it holds is what the hub sends. Its texts are the window's and the plugin's, so a dialog cleans what it draws.
type ConfigQuestion struct {
	Operation          ConfigOperation
	Plugin, Connection string
	// Session is the window that asks, and Fields the settings of the plugin's form, by which the question says the settings in words.
	Session string
	Fields  []signals.SettingField
	// DatasourceID and Datasource are the id and the name of the datasource. A test of values that are not saved has no id, and the connection's own source has neither.
	DatasourceID, Datasource string
	// Type is the product that the datasource is of, and nil for one of a form with no products.
	Type *QuestionType
	// Settings are every setting of the datasource that has a value: a destination need not be a URL.
	Settings []QuestionSetting
	// CredentialSlot is the slot whose credential the datasource is given, and Origins are the only origins that the plugin says it sends it to. No origin is a slot that the
	// plugin pins to none: the destination is then the person's choice alone.
	CredentialSlot string
	Origins        []string
	// Replaces is the datasource that a Save replaces, and nil for a Save that makes one and for every other operation.
	Replaces *ReplacedDatasource
	// Details are what a discovery or a preview sends besides the destination.
	Details []QuestionDetail
	// Binding is set for [ConfigBind] alone. DatasourceID and Datasource are then the datasource that is recorded with the binding, and both empty for none.
	Binding *BindingQuestion
	// PluginName is the name that a person knows the plugin by, for a source that is tried or set up.
	PluginName string
	// SignIn is the sign-in that a source is tried or set up with, and nil for none.
	SignIn *QuestionSignIn
	// SendsTo is the one origin that a sign-in goes to, which the lease of the test is opened for, and empty with no sign-in. It is the URL of the
	// source and never an address that another setting holds.
	SendsTo string
	// Shares are the connections that are told of their resources to a source that is set up.
	Shares []BindingQuestion
	// Stops are the connections that read the datasource of a [ConfigDelete], and stop reading from it with a yes.
	Stops []NamedConnection
	// Subject is set for a preview of a subject of another plugin's connection, and names it. Receiver is then set too,
	// and names the provider and its connection.
	Subject, Receiver *NamedConnection
}

var (
	// ErrBusy is an operation on the settings of a connection that has one running. Nothing is queued.
	ErrBusy = errors.New("signals: another operation on the settings of this connection is running")
	// ErrNotConfirmed is an operation that no person said yes to.
	ErrNotConfirmed = errors.New("signals: a person did not confirm the operation")
	// ErrAskedTooSoon is an operation that was not put to a person, because the same one, or too many of its plugin, were refused or not answered a moment ago.
	ErrAskedTooSoon = fmt.Errorf("%w: it was not asked again so soon", ErrNotConfirmed)
	// ErrSignInUnread is an operation that was not put to a person, because the host could not say which sign-in it would send.
	ErrSignInUnread = errors.New("signals: the sign-in of the data source could not be read")
	// ErrQuestionTooLong is an operation that nobody was asked about, because the question could not be shown whole.
	ErrQuestionTooLong = errors.New("signals: the question of the operation is too long to show")
)

// UncertainSaveError is a Save of a new datasource that was sent and whose outcome is not known: the plugin may hold it under DatasourceID, which List says. It unwraps to
// the hub's error.
type UncertainSaveError struct {
	DatasourceID string
	cause        error
}

func (e *UncertainSaveError) Error() string { return e.cause.Error() }

// Unwrap answers the hub's error, by which the failure is classified.
func (e *UncertainSaveError) Unwrap() error { return e.cause }

// question is what the person is asked about a request, which is the hub's own copy. It reads the form and the list of the provider to name the destination, and refuses
// what would be refused after a yes, and what cannot be named. fresh says that the id of a Save is the hub's.
func (h *Hub) question(target configTarget, request signals.ConfigureRequest, fresh bool) (ConfigQuestion, error) {
	question := ConfigQuestion{
		Operation: "", Plugin: target.op.key.Plugin, Connection: target.op.key.Connection, DatasourceID: "", Datasource: "", Type: nil,
		Settings: nil, CredentialSlot: "", Origins: nil, Replaces: nil, Details: nil, Binding: nil, Subject: nil, Receiver: nil,
		PluginName: "", SignIn: nil, SendsTo: "", Shares: nil, Stops: nil, Session: "", Fields: nil,
	}
	sending, stored := asksAbout(&question, request)
	var replaced *signals.Datasource
	var dropped int
	if request.Save != nil && !fresh {
		held, left, err := h.listed(target, request.Save.ID)
		if err != nil {
			return question, err
		}
		replaced, dropped = &held, left
	}
	if sending == nil && stored == "" {
		return question, nil // The connection's own source, which has no destination to name.
	}
	var ask signals.ConfigureRequest
	ask.Settings = &signals.ReadSettings{}
	response, err := h.lookUp(target, ask)
	if err != nil {
		return question, err
	}
	form := response.Settings
	question.Fields = form.Fields
	// refusal is what a destination that cannot be named answers, and nothing for a removal, which sends no credential.
	refusal := ClassInvalid
	switch {
	case sending == nil:
		held, listErr := h.storedDestination(target, form, stored, request.Delete != nil)
		if listErr != nil {
			return question, listErr
		}
		sending, question.DatasourceID, refusal = &held, held.ID, ClassFailed
		if request.Delete != nil {
			refusal = ""
		}
	case !holds(form, request, *sending):
		return question, NewError(ClassInvalid)
	// Every later use of a saved datasource with a slot needs a URL where the form takes one, so none is saved without.
	case request.Save != nil && sending.CredentialSlot != "" && lacksURL(form, sending):
		return question, NewError(ClassInvalid)
	case request.Test == nil:
		question.DatasourceID = sending.ID
	}
	named, ok := nameDestination(form, sending)
	if !ok && refusal != "" {
		return question, NewError(refusal)
	}
	question.Datasource, question.CredentialSlot = sending.Name, sending.CredentialSlot
	question.Settings, question.Origins = named.settings, named.origins
	question.Type = productOf(form, sending.Type)
	if replaced != nil {
		question.Replaces = replacing(form, replaced, dropped, sending, &question)
	}
	return question, nil
}

// replacing describes the datasource that a Save replaces, and marks on both sides what is not the same.
func replacing(form *signals.Form, old *signals.Datasource, dropped int, sending *signals.Datasource, question *ConfigQuestion) *ReplacedDatasource {
	named, _ := nameDestination(form, old)
	out := &ReplacedDatasource{
		Name: old.Name, Settings: named.settings, CredentialSlot: old.CredentialSlot, Origins: named.origins, Incomplete: dropped != 0,
		NameChanged: old.Name != question.Datasource, SlotChanged: old.CredentialSlot != question.CredentialSlot,
		Type: productOf(form, old.Type), TypeChanged: old.Type != sending.Type,
	}
	// The whole values are compared, not what a question was cut to. A setting with no value on one side differs from any value.
	before, after := settingValues(old), settingValues(sending)
	for _, settings := range [][]QuestionSetting{out.Settings, question.Settings} {
		for i := range settings {
			settings[i].Changed = before[settings[i].Name] != after[settings[i].Name]
		}
	}
	return out
}

// productOf is the product of the id as a question names it, and nil for none.
func productOf(form *signals.Form, id string) *QuestionType {
	if id == "" {
		return nil
	}
	out := &QuestionType{ID: id, Name: id}
	if known := typeOf(form, id); known != nil {
		out.Name = known.Name
	}
	return out
}

// asksAbout says in the question which operation it is and what it sends besides a destination, and answers where its destination comes from: the values that are sent, or
// the id of a saved datasource.
func asksAbout(question *ConfigQuestion, request signals.ConfigureRequest) (*signals.Datasource, string) {
	switch {
	case request.Save != nil:
		question.Operation = ConfigSave
		return request.Save, ""
	case request.Delete != nil:
		question.Operation = ConfigDelete
		return nil, request.Delete.ID
	case request.Test != nil:
		question.Operation = ConfigTest
		if request.Test.ByID() {
			return nil, request.Test.ID
		}
		return request.Test, ""
	case request.Discover != nil:
		question.Operation = ConfigDiscover
		question.Details = discoveryDetails(request.Discover)
		return nil, request.Discover.Datasource
	case request.Preview != nil:
		question.Operation = ConfigPreview
		question.Details = previewDetails(request.Preview)
		return nil, request.Preview.Datasource
	}
	return nil, ""
}

// detail is one detail of a question. A name is not cut: the SDK bounds it, and what a question cannot show whole is not asked.
func detail(kind QuestionDetailKind, name, value string) QuestionDetail {
	return QuestionDetail{Kind: kind, Name: name, Value: questionText(value)}
}

func discoveryDetails(request *signals.DiscoverRequest) []QuestionDetail {
	out := []QuestionDetail{detail(DetailMetric, "", request.Metric), detail(DetailLabel, "", request.Label)}
	for _, matcher := range request.Matchers {
		out = append(out, detail(DetailMatcher, matcher.Key, matcher.Value))
	}
	return append(out, detail(DetailWindow, "", instant(request.From)+" to "+instant(request.To)+", at most "+strconv.Itoa(request.Limit)+" values"))
}

func previewDetails(request *signals.PreviewRequest) []QuestionDetail {
	recipe := &request.Recipe
	out := []QuestionDetail{detail(DetailRecipe, "", recipe.ID), detail(DetailEvaluator, "", recipe.Evaluator), detail(DetailExpression, "", recipe.Expression)}
	for _, param := range recipe.Params {
		out = append(out, detail(DetailParam, param.Name, param.Value))
	}
	subject := &request.Subject.Subject
	if ref := subject.Reference; ref != nil {
		out = append(out, detail(DetailSubject, "provider", ref.Address.Provider), detail(DetailSubject, "authority", ref.Address.Authority),
			detail(DetailSubject, "type", ref.Address.Type))
		for _, scope := range ref.Address.Scope {
			out = append(out, detail(DetailSubject, scope.Dimension, scope.Value))
		}
		out = append(out, detail(DetailSubject, "id", ref.Address.ID))
		if ref.Incarnation != nil {
			out = append(out, detail(DetailSubject, "incarnation", *ref.Incarnation))
		}
	}
	if part := subject.Part; part != nil {
		out = append(out, detail(DetailSubject, part.Kind, part.Name))
	}
	return append(out, detail(DetailWindow, "", windowText(request.Window)))
}

func instant(micros int64) string { return time.UnixMicro(micros).UTC().Format(time.RFC3339Nano) }

func windowText(window signals.ReadWindow) string {
	switch {
	case window.Current != nil:
		return "current at " + instant(window.Current.At) + ", samples at most " + window.Current.MaxSampleAge.String() + " old"
	case window.Range != nil:
		return instant(window.Range.From) + " to " + instant(window.Range.To) + ", step " + (time.Duration(window.Range.Step) * time.Microsecond).String()
	case window.Rows != nil:
		order := "newest first"
		if window.Rows.Order == signals.OrderOldestFirst {
			order = "oldest first"
		}
		return "rows since " + rowsEnd(window.Rows.Since) + " until " + rowsEnd(window.Rows.Until) + ", " + order + ", at most " + strconv.Itoa(window.Rows.Limit)
	}
	return ""
}

// rowsEnd is one end of a span of rows, which is zero for none.
func rowsEnd(micros int64) string {
	if micros == 0 {
		return "no limit"
	}
	return instant(micros)
}

// storedDestination is the saved datasource whose destination an operation uses. A credential goes with a test, a discovery and a preview, so one that the form does not
// accept as it is, or whose destination is missing or partly left out of the answer, is not asked about. A datasource can always be removed.
func (h *Hub) storedDestination(target configTarget, form *signals.Form, id string, removing bool) (signals.Datasource, error) {
	held, dropped, err := h.listed(target, id)
	if err != nil || removing {
		return held, err
	}
	if dropped != 0 || form.CheckSave(held) != nil || signalsplugin.CheckPins(*form, held) != nil || (held.CredentialSlot != "" && lacksURL(form, &held)) {
		return held, NewError(ClassFailed)
	}
	return held, nil
}

// holds is the host's own run of the form's rules on the values that a save or a test sends: the plugin's run of them is not believed. A form with
// types takes no datasource with none.
func holds(form *signals.Form, request signals.ConfigureRequest, sending signals.Datasource) bool {
	if len(form.Types) != 0 && sending.Type == "" {
		return false
	}
	if request.Save == nil {
		return form.CheckTest(sending) == nil
	}
	return form.CheckSave(sending) == nil && signalsplugin.CheckPins(*form, sending) == nil
}

// lacksURL reports whether the form has settings that take a URL and the datasource has a value for none of them.
func lacksURL(form *signals.Form, datasource *signals.Datasource) bool {
	takes := false
	for _, field := range form.Fields {
		if field.Type != signals.SettingURL {
			continue
		}
		takes = true
		if slices.ContainsFunc(datasource.Values, func(v signals.SettingValue) bool { return v.Name == field.Name && v.Value != "" }) {
			return false
		}
	}
	return takes
}

type destination struct {
	settings []QuestionSetting
	origins  []string
}

// nameDestination is what a question says of where the datasource's values would send. It is false when a URL has no canonical origin, or when the URL of a setting is of
// no origin that the slot is pinned to.
func nameDestination(form *signals.Form, datasource *signals.Datasource) (destination, bool) {
	var out destination
	ok := true
	var pins []string
	if slot := slotOf(form, datasource.CredentialSlot); slot != nil {
		// A person is told the pins in their canonical form. One that is no origin would tell them nothing true, so nothing is asked.
		for _, pin := range slot.Origins {
			claim, err := credential.Origin(pin)
			if err != nil {
				ok = false
				continue
			}
			pins = append(pins, claim.Value)
		}
		out.origins = pins
	}
	for _, value := range datasource.Values {
		if value.Value == "" {
			continue
		}
		takesURL := slices.ContainsFunc(form.Fields, func(f signals.SettingField) bool { return f.Name == value.Name && f.Type == signals.SettingURL })
		setting := nameSetting(value, takesURL)
		// A setting that takes a URL is where the datasource sends: it has an origin, and one that the slot is pinned to if it is pinned.
		if takesURL && (len(setting.URLOrigins) == 0 || (len(out.origins) != 0 && !slices.Contains(pins, setting.URLOrigins[0]))) {
			ok = false
		}
		out.settings = append(out.settings, setting)
	}
	return out, ok
}

// nameSetting is what a question says of one value.
func nameSetting(value signals.SettingValue, takesURL bool) QuestionSetting {
	setting := QuestionSetting{Name: value.Name, Value: value.Value, URL: takesURL || strings.Contains(value.Value, "://"), URLOrigins: nil, Changed: false}
	switch {
	case takesURL:
		if origin, named := originOf(value.Value); named {
			setting.URLOrigins = []string{origin}
		}
	case setting.URL:
		setting.URLOrigins = mentionedOrigins(value.Value)
	}
	return setting
}

// originOf is the canonical ASCII origin of a URL, and false for a text that has none.
func originOf(text string) (string, bool) {
	parsed, err := url.Parse(text)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", false
	}
	claim, err := credential.Origin(parsed.Scheme + "://" + parsed.Host)
	if err != nil {
		return "", false
	}
	return claim.Value, true
}

// mentionedOrigins are the origins of the URLs that a text mentions, each once. It answers none when it cannot name every one of them.
func mentionedOrigins(text string) []string {
	var out []string
	for rest := text; ; {
		before, after, found := strings.Cut(rest, "://")
		if !found {
			return out
		}
		scheme := len(before)
		for scheme > 0 && isSchemeByte(before[scheme-1]) {
			scheme--
		}
		end := strings.IndexFunc(after, endsAuthority)
		if end < 0 {
			end = len(after)
		}
		// A sentence may end after a URL.
		origin, named := originOf(before[scheme:] + "://" + strings.TrimRight(after[:end], ".:!?"))
		if !named {
			return nil
		}
		if !slices.Contains(out, origin) {
			if len(out) == MaxQuestionOrigins {
				return nil
			}
			out = append(out, origin)
		}
		rest = after[end:]
	}
}

func isSchemeByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'
}

func endsAuthority(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("/?#\\\"'`<>(){},;|", r)
}

func settingValues(datasource *signals.Datasource) map[string]string {
	out := make(map[string]string, len(datasource.Values))
	for _, value := range datasource.Values {
		out[value.Name] = value.Value
	}
	return out
}

// listed is the saved datasource of an id, and how many values the list left out for reading as credentials.
func (h *Hub) listed(target configTarget, id string) (signals.Datasource, int, error) {
	var ask signals.ConfigureRequest
	ask.List = &signals.ListDatasources{}
	response, err := h.lookUp(target, ask)
	if err != nil {
		return signals.Datasource{}, 0, err
	}
	for _, datasource := range response.List.Datasources {
		if datasource.ID == id {
			return datasource, response.DroppedValues, nil
		}
	}
	return signals.Datasource{}, 0, NewError(ClassNotFound)
}

func slotOf(form *signals.Form, name string) *signals.CredentialSlot {
	for i := range form.CredentialSlots {
		if form.CredentialSlots[i].Name == name {
			return &form.CredentialSlots[i]
		}
	}
	return nil
}

func questionText(text string) QuestionText {
	return QuestionText{Text: cutText(text, MaxQuestionTextBytes), Bytes: len(text)}
}

// cutText is the text, cut between two characters to at most limit bytes.
func cutText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}
