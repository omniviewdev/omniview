package signals

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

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

// MaxQuestionRecipeBytes is the most of a recipe's expression that a question holds.
const MaxQuestionRecipeBytes = 512

// ConfigQuestion is what a person is asked before the host does an operation that sends a credential or changes where one is sent. It is the approver's own: nothing that
// it holds is what the hub sends. Its texts are the window's and the plugin's, so a dialog cleans and bounds what it draws.
type ConfigQuestion struct {
	Operation          ConfigOperation
	Plugin, Connection string
	// DatasourceID and Datasource are the id and the name of the datasource. A test of values that are not saved has no id, and the connection's own source has neither.
	DatasourceID, Datasource string
	// URLs are the settings of the datasource that are destinations: every value of a setting that takes a URL, and every other value that reads as one.
	URLs []signals.SettingValue
	// CredentialSlot is the slot whose credential the datasource is given, and Origins are the only origins that the plugin says it sends it to. No origin is a slot that the
	// plugin pins to none: the destination is then the person's choice alone.
	CredentialSlot string
	Origins        []string
	// Recipe is the expression that a preview evaluates, cut to [MaxQuestionRecipeBytes], and RecipeBytes is its whole length.
	Recipe      string
	RecipeBytes int
}

var (
	// ErrBusy is an operation on the settings of a plugin whose settings have one running. Nothing is queued.
	ErrBusy = errors.New("signals: another operation on the settings of this plugin is running")
	// ErrNotConfirmed is an operation that no person said yes to.
	ErrNotConfirmed = errors.New("signals: a person did not confirm the operation")
)

// question is what the person is asked about a request, which is the hub's own copy. It reads the form and the list of the provider to name the destination, and refuses
// what would be refused after a yes: values that the form does not take, and an id that the provider does not hold. fresh says that the id of a Save is the hub's.
func (h *Hub) question(target configTarget, request signals.ConfigureRequest, fresh bool) (ConfigQuestion, error) {
	question := ConfigQuestion{
		Operation: "", Plugin: target.op.key.Plugin, Connection: target.op.key.Connection, DatasourceID: "", Datasource: "",
		URLs: nil, CredentialSlot: "", Origins: nil, Recipe: "", RecipeBytes: 0,
	}
	sending, stored := asksAbout(&question, request)
	if request.Save != nil && !fresh {
		if _, _, err := h.listed(target, request.Save.ID); err != nil {
			return question, err
		}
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
	switch {
	case sending == nil:
		held, listErr := h.storedDestination(target, form, stored, request.Delete != nil)
		if listErr != nil {
			return question, listErr
		}
		sending, question.DatasourceID = &held, held.ID
	case form.Check(*sending) != nil:
		return question, NewError(ClassInvalid)
	case request.Test == nil:
		question.DatasourceID = sending.ID
	}
	nameDestination(&question, form, sending)
	return question, nil
}

// asksAbout says in the question which operation it is, and answers where its destination comes from: the values that are sent, or the id of a saved datasource.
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
		return nil, request.Discover.Datasource
	case request.Preview != nil:
		question.Operation = ConfigPreview
		expression := request.Preview.Recipe.Expression
		question.Recipe, question.RecipeBytes = cutText(expression, MaxQuestionRecipeBytes), len(expression)
		return nil, request.Preview.Datasource
	}
	return nil, ""
}

// storedDestination is the saved datasource whose destination an operation uses. A credential goes with a test, a discovery and a preview, so one whose destination
// cannot be named is not asked about. A datasource can always be removed.
func (h *Hub) storedDestination(target configTarget, form *signals.Form, id string, removing bool) (signals.Datasource, error) {
	held, dropped, err := h.listed(target, id)
	if err != nil {
		return held, err
	}
	if !removing && (dropped != 0 || (held.CredentialSlot != "" && slotOf(form, held.CredentialSlot) == nil)) {
		return held, NewError(ClassFailed)
	}
	return held, nil
}

// nameDestination puts into the question where the datasource's values would send, and with which credential.
func nameDestination(question *ConfigQuestion, form *signals.Form, datasource *signals.Datasource) {
	question.Datasource, question.CredentialSlot = datasource.Name, datasource.CredentialSlot
	if slot := slotOf(form, datasource.CredentialSlot); slot != nil {
		question.Origins = slices.Clone(slot.Origins)
	}
	for _, value := range datasource.Values {
		takesURL := slices.ContainsFunc(form.Fields, func(f signals.SettingField) bool { return f.Name == value.Name && f.Type == signals.SettingURL })
		if value.Value != "" && (takesURL || strings.Contains(value.Value, "://")) {
			question.URLs = append(question.URLs, value)
		}
	}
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
