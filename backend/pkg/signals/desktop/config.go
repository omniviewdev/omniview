package desktop

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The sentences of what a window is refused of its datasources.
const (
	sentenceNotConfirmed = "The change was not confirmed."
	sentenceCancelled    = "Test cancelled."
	sentenceSignInUnread = "Omniview could not read which sign-in this data source has, so it did not ask you. Try again."
	sentenceTooSoon      = "Omniview did not ask: this was refused or not answered a moment ago. Wait a minute, then try again."
	sentenceBusy         = "Another operation on this connection is running."
	sentenceTooLong      = "This change is too long to show whole in a question, so it was not made. Make the datasource's settings shorter, or delete it."
)

// SettingsAnswer is the form of a connection's datasources.
type SettingsAnswer struct {
	// TakesSources is false for a plugin that keeps no datasources, whose form is then empty.
	TakesSources    bool             `json:"takesSources"`
	Fields          []SettingField   `json:"fields"`
	CredentialSlots []CredentialSlot `json:"credentialSlots"`
	// Types are the products that the plugin can add, and none for a plugin with one form.
	Types []SourceType `json:"types"`
}

// SettingField is one setting that a datasource takes.
type SettingField struct {
	Name     string   `json:"name"`
	Display  string   `json:"display"`
	Help     string   `json:"help"`
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Choices  []string `json:"choices"`
}

// CredentialSlot is a credential slot that a datasource may use, and the origins that the plugin pins it to.
type CredentialSlot struct {
	Name    string   `json:"name"`
	Origins []string `json:"origins"`
}

// Datasource is a saved datasource.
type Datasource struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	CredentialSlot string    `json:"credentialSlot"`
	Settings       []Setting `json:"settings"`
	// Type is the product of the form that the datasource is of, and empty for none.
	Type string `json:"type"`
}

// Setting is the value of one setting.
type Setting struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// DatasourceListAnswer is the saved datasources of a connection, and how many values were left out for reading as secrets.
type DatasourceListAnswer struct {
	Datasources   []Datasource `json:"datasources"`
	DroppedValues int          `json:"droppedValues"`
}

// SaveAnswer is the datasource as it was saved.
type SaveAnswer struct {
	Datasource Datasource `json:"datasource"`
}

// TestAnswer is what a test of a datasource found.
type TestAnswer struct {
	OK     bool    `json:"ok"`
	Issues []Issue `json:"issues"`
	// Checks are the steps of the test. A step that is not here is not checked.
	Checks []Check `json:"checks"`
	// Sample and Choices are null when the test read or offers none.
	Sample  *Sample  `json:"sample"`
	Choices *Choices `json:"choices"`
}

// Issue is one thing that a test found wrong.
type Issue struct {
	Field string `json:"field"`
	Code  string `json:"code"`
}

// DiscoverAnswer is the label values that a discovery read.
type DiscoverAnswer struct {
	Values    []string `json:"values"`
	Truncated bool     `json:"truncated"`
}

// connectionRequest names the connection of a plugin, which every request of the datasources starts with.
type connectionRequest struct {
	PluginID   string `json:"pluginId"`
	Connection string `json:"connection"`
}

type datasourceRequest struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	CredentialSlot string    `json:"credentialSlot"`
	Settings       []Setting `json:"settings"`
	Type           string    `json:"type"`
}

type saveRequest struct {
	PluginID   string            `json:"pluginId"`
	Connection string            `json:"connection"`
	Datasource datasourceRequest `json:"datasource"`
	// Front says that the call is the press of a button of the host's own form. Refusal does not read it.
	Front bool `json:"front"`
}

type deleteRequest struct {
	PluginID   string `json:"pluginId"`
	Connection string `json:"connection"`
	ID         string `json:"id"`
}

type matcherRequest struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type discoverRequest struct {
	PluginID   string           `json:"pluginId"`
	Connection string           `json:"connection"`
	Datasource string           `json:"datasource"`
	Metric     string           `json:"metric"`
	Label      string           `json:"label"`
	Matchers   []matcherRequest `json:"matchers"`
	From       int64            `json:"from"`
	To         int64            `json:"to"`
	Limit      int              `json:"limit"`
}

type recipeRequest struct {
	ID         string    `json:"id"`
	Evaluator  string    `json:"evaluator"`
	Expression string    `json:"expression"`
	Params     []Setting `json:"params"`
}

type previewRequest struct {
	PluginID   string         `json:"pluginId"`
	Connection string         `json:"connection"`
	Datasource string         `json:"datasource"`
	Recipe     recipeRequest  `json:"recipe"`
	Subject    subjectRequest `json:"subject"`
	Window     windowRequest  `json:"window"`
}

func (d datasourceRequest) sdk() *signals.Datasource {
	out := &signals.Datasource{ID: d.ID, Name: d.Name, Values: nil, CredentialSlot: d.CredentialSlot, Type: d.Type}
	for _, setting := range d.Settings {
		out.Values = append(out.Values, signals.SettingValue{Name: setting.Name, Value: setting.Value})
	}
	return out
}

// Settings answers the form of a connection's datasources.
func (s *Service) Settings(ctx context.Context, request string) (*SettingsAnswer, error) {
	var in connectionRequest
	call, err := s.datasources(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	var ask signals.ConfigureRequest
	ask.Settings = &signals.ReadSettings{}
	response, err := call.do(ctx, in.PluginID, in.Connection, ask)
	if err != nil {
		return nil, err
	}
	form := response.Settings
	if form == nil {
		return &SettingsAnswer{TakesSources: false, Fields: []SettingField{}, CredentialSlots: []CredentialSlot{}, Types: []SourceType{}}, nil
	}
	out := &SettingsAnswer{
		TakesSources: true,
		Fields:       make([]SettingField, 0, len(form.Fields)), CredentialSlots: make([]CredentialSlot, 0, len(form.CredentialSlots)),
		Types: sourceTypes(form.Types),
	}
	for _, field := range form.Fields {
		out.Fields = append(out.Fields, SettingField{
			Name: field.Name, Display: field.Display, Help: field.Help, Type: string(field.Type), Required: field.Required,
			Choices: append([]string{}, field.Choices...),
		})
	}
	for _, slot := range form.CredentialSlots {
		out.CredentialSlots = append(out.CredentialSlots, CredentialSlot{Name: slot.Name, Origins: append([]string{}, slot.Origins...)})
	}
	return out, nil
}

// ListDatasources answers the saved datasources of a connection.
func (s *Service) ListDatasources(ctx context.Context, request string) (*DatasourceListAnswer, error) {
	var in connectionRequest
	call, err := s.datasources(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	var ask signals.ConfigureRequest
	ask.List = &signals.ListDatasources{}
	response, err := call.do(ctx, in.PluginID, in.Connection, ask)
	if err != nil {
		return nil, err
	}
	out := &DatasourceListAnswer{Datasources: make([]Datasource, 0, len(response.List.Datasources)), DroppedValues: response.DroppedValues}
	for i := range response.List.Datasources {
		out.Datasources = append(out.Datasources, datasourceAnswer(&response.List.Datasources[i]))
	}
	return out, nil
}

// SaveDatasource saves a datasource, after a person has allowed it.
func (s *Service) SaveDatasource(ctx context.Context, request string) (*SaveAnswer, error) {
	var in saveRequest
	call, err := s.datasources(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	var ask signals.ConfigureRequest
	ask.Save = in.Datasource.sdk()
	call.front = s.front(ctx, call.caller, in.Front)
	response, err := call.do(ctx, in.PluginID, in.Connection, ask)
	if err != nil {
		return nil, err
	}
	return &SaveAnswer{Datasource: datasourceAnswer(response.Saved)}, nil
}

// DeleteDatasource removes a datasource, after a person has allowed it.
func (s *Service) DeleteDatasource(ctx context.Context, request string) error {
	var in deleteRequest
	call, err := s.datasources(ctx, request, &in)
	if err != nil {
		return err
	}
	var ask signals.ConfigureRequest
	ask.Delete = &signals.DeleteDatasource{ID: in.ID}
	_, err = call.do(ctx, in.PluginID, in.Connection, ask)
	return err
}

// TestDatasource tries a datasource, after a person has allowed it.
func (s *Service) TestDatasource(ctx context.Context, request string) (*TestAnswer, error) {
	var in saveRequest
	call, err := s.datasources(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	var ask signals.ConfigureRequest
	ask.Test = in.Datasource.sdk()
	call.front = s.front(ctx, call.caller, in.Front)
	response, err := call.do(ctx, in.PluginID, in.Connection, ask)
	if err != nil {
		return nil, err
	}
	return testAnswer(response.Test), nil
}

// Refusal answers what a built-in refuses of a source as it is typed, and null for nothing. It asks no person and sends nothing.
func (s *Service) Refusal(ctx context.Context, request string) (*TestAnswer, error) {
	var in saveRequest
	caller, err := s.admitted(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	refused, err := s.config.Hub.Refusal(caller, access.Key{Plugin: in.PluginID, Connection: in.Connection}, *in.Datasource.sdk())
	if err != nil {
		return nil, appError(err)
	}
	if refused == nil {
		return nil, nil //nolint:nilnil // Nothing is refused: the page's null.
	}
	return testAnswer(refused), nil
}

// DiscoverLabels reads the values of a label, after a person has allowed it.
func (s *Service) DiscoverLabels(ctx context.Context, request string) (*DiscoverAnswer, error) {
	var in discoverRequest
	call, err := s.datasources(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	discover := &signals.DiscoverRequest{
		Datasource: in.Datasource, Metric: in.Metric, Label: in.Label, Matchers: nil, From: in.From, To: in.To, Limit: in.Limit,
	}
	for _, matcher := range in.Matchers {
		discover.Matchers = append(discover.Matchers, signals.Label{Key: matcher.Key, Value: matcher.Value})
	}
	var ask signals.ConfigureRequest
	ask.Discover = discover
	response, err := call.do(ctx, in.PluginID, in.Connection, ask)
	if err != nil {
		return nil, err
	}
	return &DiscoverAnswer{Values: append([]string{}, response.Discover.Values...), Truncated: response.Discover.Truncated}, nil
}

// PreviewRecipe reads what a recipe reads for one subject, after a person has allowed it. The subject's reference is admitted as that of a read is.
func (s *Service) PreviewRecipe(ctx context.Context, request string) (*QueryAnswer, error) {
	var in previewRequest
	call, err := s.datasources(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	window, err := in.Window.sdk()
	if err != nil {
		return nil, err
	}
	subjects, admitted, err := s.admit(ctx, []subjectRequest{in.Subject})
	if err != nil {
		return nil, err
	}
	if admitted != nil {
		// What admitted the reference is asked together with the window, after the person has answered.
		open := call.current
		call.current = func() error {
			if gone := open(); gone != nil {
				return gone
			}
			return admitted()
		}
	}
	recipe := signals.Recipe{ID: in.Recipe.ID, Evaluator: in.Recipe.Evaluator, Expression: in.Recipe.Expression, Params: nil, Unit: ""}
	for _, param := range in.Recipe.Params {
		recipe.Params = append(recipe.Params, signals.RecipeParam{Name: param.Name, Value: param.Value})
	}
	var ask signals.ConfigureRequest
	ask.Preview = &signals.PreviewRequest{Datasource: in.Datasource, Recipe: recipe, Subject: subjects[0], Window: window}
	response, err := call.do(ctx, in.PluginID, in.Connection, ask)
	if err != nil {
		return nil, err
	}
	out := &QueryAnswer{Frames: make([]json.RawMessage, 0, len(response.Preview.Frames)), NoData: []NoData{}}
	for i := range response.Preview.Frames {
		frame, encodeErr := encodeFrame(&response.Preview.Frames[i])
		if encodeErr != nil {
			return nil, encodeErr
		}
		out.Frames = append(out.Frames, frame)
	}
	return out, nil
}

// datasourceCall is one call on datasource settings by an admitted window.
type datasourceCall struct {
	service *Service
	caller  invocation.Principal
	// current says whether the window is still the one that called, which the hub asks after the person has answered.
	current func() error
	// front is set where the call is taken as the press of the host's own form.
	front bool
}

// datasources admits the window that calls, and then reads its request.
func (s *Service) datasources(ctx context.Context, request string, out any) (*datasourceCall, error) {
	caller, err := s.window(ctx)
	if err != nil {
		return nil, err
	}
	if err = decode(request, out); err != nil {
		return nil, err
	}
	return &datasourceCall{service: s, caller: caller, current: func() error {
		if !s.config.Windows.CallerCurrent(ctx, caller) {
			return classError(hub.ClassUnavailable)
		}
		return nil
	}}, nil
}

func (c *datasourceCall) do(ctx context.Context, plugin, connection string, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	request.Connection = connection
	var names hub.ConnectionNames
	if told := c.service.config.Names; told != nil {
		names = func(key access.Key) (string, string, error) { return told(ctx, key.Plugin, key.Connection) }
	}
	response, err := c.service.config.Hub.Configure(ctx, c.caller, hub.ConfigCall{Plugin: plugin, Request: request, Current: c.current, Names: names, Front: c.front, Changed: c.service.changed(ctx)})
	switch {
	case err != nil && request.Test != nil:
		return response, testError(err)
	case err != nil:
		return response, datasourceError(err)
	}
	return response, nil
}

// testError is [datasourceError] for a test, of which a no leaves no change unmade.
func testError(err error) error {
	// One that was not asked again so soon is a no of the same kind, and keeps its own sentence.
	if errors.Is(err, hub.ErrNotConfirmed) && !errors.Is(err, hub.ErrAskedTooSoon) {
		return sessionError(hub.ClassDenied, sentenceCancelled)
	}
	return datasourceError(err)
}

// datasourceError is a failure of the hub as a window is told it. What became of a save, a second operation and a person's no are told apart from their class.
func datasourceError(err error) error {
	var unsure *hub.UncertainSaveError
	switch {
	case errors.As(err, &unsure):
		// The id is the host's own, and all a caller needs to find out what became of the save.
		return sessionError(hub.ClassUnavailable, "The plugin did not say whether datasource "+unsure.DatasourceID+" was saved. Look in the list before you save it again.")
	case errors.Is(err, hub.ErrBusy):
		return sessionError(hub.ClassUnavailable, sentenceBusy)
	case errors.Is(err, hub.ErrSignInUnread):
		return sessionError(hub.ClassUnavailable, sentenceSignInUnread)
	case errors.Is(err, hub.ErrQuestionTooLong):
		return sessionError(hub.ClassTooLarge, sentenceTooLong)
	case errors.Is(err, hub.ErrAskedTooSoon):
		return sessionError(hub.ClassDenied, sentenceTooSoon)
	case errors.Is(err, hub.ErrNotConfirmed):
		return sessionError(hub.ClassDenied, sentenceNotConfirmed)
	}
	return appError(err)
}

func datasourceAnswer(d *signals.Datasource) Datasource {
	out := Datasource{ID: d.ID, Name: d.Name, CredentialSlot: d.CredentialSlot, Settings: make([]Setting, 0, len(d.Values)), Type: d.Type}
	for _, value := range d.Values {
		out.Settings = append(out.Settings, Setting{Name: value.Name, Value: value.Value})
	}
	return out
}
