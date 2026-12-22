package signals

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// ConfigOperation is an operation that a person is asked about.
type ConfigOperation string

const (
	ConfigSave     ConfigOperation = "save"
	ConfigDelete   ConfigOperation = "delete"
	ConfigTest     ConfigOperation = "test"
	ConfigDiscover ConfigOperation = "discover"
	ConfigPreview  ConfigOperation = "preview"
)

// MaxQuestionTextBytes is the most of one text of a request or a setting that a question holds.
const MaxQuestionTextBytes = 512

// QuestionText is a text that may be cut: Bytes is the length of the whole.
type QuestionText struct {
	Text  string
	Bytes int
}

// QuestionSetting is a setting of a datasource that has a value.
type QuestionSetting struct {
	Name  string
	Value QuestionText
	// URL says that the value is a destination: the setting takes a URL, or the value reads as one.
	URL bool
	// Origin is where a URL sends, in canonical ASCII (scheme://host:port), and whole whatever Value was cut to. A name of another script is never here. It is empty for what
	// is no URL, and for a URL of a datasource that is only removed or replaced and that has none.
	Origin string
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

// ReplacedDatasource is the saved datasource that a Save replaces, as it is now.
type ReplacedDatasource struct {
	Name           string
	Settings       []QuestionSetting
	CredentialSlot string
	Origins        []string
	// Incomplete says that the plugin's answer left a value out for reading as a credential, of this datasource or another of the connection.
	Incomplete               bool
	NameChanged, SlotChanged bool
}

// ConfigQuestion is what a person is asked before the host does an operation that sends a credential or changes where one is sent. It is the approver's own: nothing that
// it holds is what the hub sends. Its texts are the window's and the plugin's, so a dialog cleans what it draws.
type ConfigQuestion struct {
	Operation          ConfigOperation
	Plugin, Connection string
	// DatasourceID and Datasource are the id and the name of the datasource. A test of values that are not saved has no id, and the connection's own source has neither.
	DatasourceID, Datasource string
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
}

var (
	// ErrBusy is an operation on the settings of a connection that has one running. Nothing is queued.
	ErrBusy = errors.New("signals: another operation on the settings of this connection is running")
	// ErrNotConfirmed is an operation that no person said yes to.
	ErrNotConfirmed = errors.New("signals: a person did not confirm the operation")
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
		Operation: "", Plugin: target.op.key.Plugin, Connection: target.op.key.Connection, DatasourceID: "", Datasource: "",
		Settings: nil, CredentialSlot: "", Origins: nil, Replaces: nil, Details: nil,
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
	case form.Check(*sending) != nil:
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

func detail(kind QuestionDetailKind, name, value string) QuestionDetail {
	return QuestionDetail{Kind: kind, Name: cutText(name, MaxQuestionTextBytes), Value: questionText(value)}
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
	out = append(out, detail(DetailSubject, "plugin", request.Subject.PluginID))
	if ref := subject.Reference; ref != nil {
		out = append(out, detail(DetailSubject, "type", ref.Address.Type))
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
		return "rows from " + instant(window.Rows.Since) + " to " + instant(window.Rows.Until) + ", at most " + strconv.Itoa(window.Rows.Limit)
	}
	return ""
}

// storedDestination is the saved datasource whose destination an operation uses. A credential goes with a test, a discovery and a preview, so one that the form does not
// accept as it is, or whose destination is missing or partly left out of the answer, is not asked about. A datasource can always be removed.
func (h *Hub) storedDestination(target configTarget, form *signals.Form, id string, removing bool) (signals.Datasource, error) {
	held, dropped, err := h.listed(target, id)
	if err != nil || removing {
		return held, err
	}
	if dropped != 0 || form.Check(held) != nil || (held.CredentialSlot != "" && lacksURL(form, &held)) {
		return held, NewError(ClassFailed)
	}
	return held, nil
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
		out.origins = slices.Clone(slot.Origins)
		for _, pin := range slot.Origins {
			if claim, err := credential.Origin(pin); err == nil {
				pins = append(pins, claim.Value)
			}
		}
	}
	for _, value := range datasource.Values {
		if value.Value == "" {
			continue
		}
		takesURL := slices.ContainsFunc(form.Fields, func(f signals.SettingField) bool { return f.Name == value.Name && f.Type == signals.SettingURL })
		setting := QuestionSetting{Name: value.Name, Value: questionText(value.Value), URL: takesURL || strings.Contains(value.Value, "://"), Origin: "", Changed: false}
		if setting.URL {
			origin, named := originOf(value.Value)
			setting.Origin = origin
			if !named || (takesURL && len(out.origins) != 0 && !slices.Contains(pins, origin)) {
				ok = false
			}
		}
		out.settings = append(out.settings, setting)
	}
	return out, ok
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
