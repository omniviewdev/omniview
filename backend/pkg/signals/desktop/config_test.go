package desktop_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const (
	onConnection = `"pluginId":"alpha","connection":"a"`
	savedURL     = "https://metrics.example/api"
	newSettings  = `{"name":"new","credentialSlot":"token","settings":[{"name":"url","value":"` + savedURL + `"}]}`
)

// person answers every question, after running what the test does while it stands.
type person struct {
	yes    bool
	cannot error
	during func()
	asked  []hub.ConfigQuestion
}

func (p *person) ApproveConfig(_ context.Context, q hub.ConfigQuestion) error {
	p.asked = append(p.asked, q)
	if p.during != nil {
		p.during()
	}
	switch {
	case p.cannot != nil:
		return p.cannot
	case p.yes:
		return nil
	}
	return hub.ErrNotConfirmed
}

type datasources struct {
	service *desktop.Service
	windows *realm
	fake    *hubtest.ConfigFake
	person  *person
	admit   []string
}

func newDatasources(t *testing.T) *datasources {
	t.Helper()
	d := &datasources{windows: newRealm(), person: &person{yes: true}, fake: hubtest.NewConfigFake(
		signals.Form{
			Fields:          []signals.SettingField{{Name: "url", Display: "URL", Help: "Where", Type: signals.SettingURL, Required: true}},
			CredentialSlots: []signals.CredentialSlot{{Name: "token", Origins: []string{"https://metrics.example"}}},
		},
		signals.Datasource{ID: "ds-1", Name: "main", CredentialSlot: "token", Values: []signals.SettingValue{{Name: "url", Value: savedURL}}},
	)}
	h, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: d.fake}, Policy: hubtest.Policy(nil), Approver: d.person})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	d.service, err = desktop.New(desktop.Config{
		Hub: h, Windows: d.windows,
		Admit: func(ctx context.Context, operation, _ string, _ resourcev2.AccessRoute, ref resourcev2.ResourceReference) (context.Context, error) {
			d.admit = append(d.admit, operation+" "+ref.Address.ID)
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit:    func(string, string) {},
		Retired: d.windows.onRetire,
	})
	require.NoError(t, err)
	return d
}

// calls is each method with a request that is good.
func (d *datasources) calls(ctx context.Context) map[string]func() (any, error) {
	connection := `{` + onConnection + `}`
	saved := `{` + onConnection + `,"datasource":{"id":"ds-1"}}`
	return map[string]func() (any, error){
		"Settings":        func() (any, error) { return d.service.Settings(ctx, connection) },
		"ListDatasources": func() (any, error) { return d.service.ListDatasources(ctx, connection) },
		"SaveDatasource": func() (any, error) {
			return d.service.SaveDatasource(ctx, `{`+onConnection+`,"datasource":`+newSettings+`}`)
		},
		"DeleteDatasource": func() (any, error) {
			return nil, d.service.DeleteDatasource(ctx, `{`+onConnection+`,"id":"ds-1"}`)
		},
		"TestDatasource": func() (any, error) { return d.service.TestDatasource(ctx, saved) },
		"DiscoverLabels": func() (any, error) {
			return d.service.DiscoverLabels(ctx, `{`+onConnection+`,"datasource":"ds-1","metric":"up","label":"job","matchers":[{"key":"zone","value":"a"}],"from":1,"to":2,"limit":5}`)
		},
		"PreviewRecipe": func() (any, error) { return d.service.PreviewRecipe(ctx, previewOf(currentWindow)) },
	}
}

func previewOf(window string) string {
	return `{` + onConnection + `,"datasource":"ds-1","recipe":{"id":"cpu","evaluator":"alpha","expression":"up","params":[{"name":"w","value":"5m"}]},"subject":` +
		subjectOne + `,"window":` + window + `}`
}

func problem(t *testing.T, err error) (string, string) {
	t.Helper()
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	return refused.Code, refused.Detail
}

func TestEveryDatasourceMethodAnswersItsWindow(t *testing.T) {
	d := newDatasources(t)
	ctx, _ := d.windows.window(t)
	d.fake.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		switch {
		case request.Test != nil:
			return signals.ConfigureResponse{Test: &signals.TestResult{OK: false, Issues: []signals.SettingIssue{{Field: "url", Code: signals.IssueUnreachable}}}}, nil
		case request.Discover != nil:
			return signals.ConfigureResponse{Discover: &signals.DiscoverResult{Values: []string{"api"}, Truncated: true}}, nil
		}
		return signals.ConfigureResponse{}, nil
	})
	got := map[string]string{}
	for name, call := range d.calls(ctx) {
		answer, err := call()
		require.NoError(t, err, name)
		encoded, err := json.Marshal(answer)
		require.NoError(t, err)
		got[name] = string(encoded)
	}
	stored := `{"id":"ds-1","name":"main","credentialSlot":"token","settings":[{"name":"url","value":"` + savedURL + `"}],"type":""}`
	assert.JSONEq(t, `{"takesSources":true,"fields":[{"name":"url","display":"URL","help":"Where","type":"url","required":true,"choices":[]}],`+
		`"credentialSlots":[{"name":"token","origins":["https://metrics.example"]}],"types":[]}`, got["Settings"])
	assert.JSONEq(t, `{"datasources":[`+stored+`],"droppedValues":0}`, got["ListDatasources"])
	assert.Regexp(t, `^\{"datasource":\{"id":"[0-9a-f-]{36}","name":"new","credentialSlot":"token","settings":\[\{"name":"url","value":"`+savedURL+`"\}\],"type":""\}\}$`, got["SaveDatasource"])
	assert.JSONEq(t, `{"ok":false,"issues":[{"field":"url","code":"unreachable"}],"checks":[],"sample":null,"choices":null}`, got["TestDatasource"])
	assert.JSONEq(t, `{"values":["api"],"truncated":true}`, got["DiscoverLabels"])
	assert.Len(t, d.person.asked, 5, "every operation but the two reads is put to the person")
}

func TestAPluginThatTakesNoSourceIsAnAnswer(t *testing.T) {
	d := newDatasources(t)
	ctx, _ := d.windows.window(t)
	d.fake.OnConfigure(func(context.Context, signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		return signals.ConfigureResponse{}, status.Error(codes.Unimplemented, "no settings")
	})
	calls := d.calls(ctx)
	answer, err := calls["Settings"]()
	require.NoError(t, err)
	encoded, err := json.Marshal(answer)
	require.NoError(t, err)
	assert.JSONEq(t, `{"takesSources":false,"fields":[],"credentialSlots":[],"types":[]}`, string(encoded))

	for _, name := range []string{"SaveDatasource", "DeleteDatasource", "TestDatasource"} {
		_, err = calls[name]()
		code, _ := problem(t, err)
		assert.Equal(t, "UNSUPPORTED", code, name)
	}
}

func TestOnlyAnAuthenticatedWindowReachesDatasources(t *testing.T) {
	d := newDatasources(t)
	for name, call := range d.calls(t.Context()) {
		_, err := call()
		require.Error(t, err, name)
		code, _ := problem(t, err)
		assert.Equal(t, "FORBIDDEN", code, name)
	}
	assert.Empty(t, d.fake.Requests())
	assert.Empty(t, d.person.asked)
}

func TestAWindowThatClosedDuringTheQuestionSendsNothing(t *testing.T) {
	for name := range newDatasources(t).calls(t.Context()) {
		if name == "Settings" || name == "ListDatasources" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			d := newDatasources(t)
			ctx, scope := d.windows.window(t)
			d.person.during = func() { d.windows.retire(scope) }
			_, err := d.calls(ctx)[name]()
			require.Error(t, err)
			require.Len(t, d.person.asked, 1)
			for _, request := range d.fake.Requests() {
				assert.True(t, request.Settings != nil || request.List != nil, "nothing that was asked about is sent")
			}
		})
	}
}

func TestAPreviewAnswerIsWindowFrames(t *testing.T) {
	d := newDatasources(t)
	ctx, _ := d.windows.window(t)
	frame := hubtest.NumericFrame(signals.Source{PluginID: hubtest.Alpha, ConnectionID: "a", ProviderID: hubtest.Alpha, DatasourceUID: "ds-1"}, "cpu",
		[]signals.QuerySubject{hubtest.Subject(hubtest.Alpha, "a", "box", "one")}, []float64{2}, 946684800000000)
	d.fake.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		if request.Preview == nil {
			return signals.ConfigureResponse{}, nil
		}
		return signals.ConfigureResponse{Preview: &signals.QueryResponse{Frames: []signals.Frame{frame}}}, nil
	})
	answer, err := d.service.PreviewRecipe(ctx, previewOf(currentWindow))
	require.NoError(t, err)
	require.Len(t, answer.Frames, 1)
	written, err := frame.AppendJSON(nil)
	require.NoError(t, err)
	assert.JSONEq(t, string(written), string(answer.Frames[0]))
	assert.Equal(t, []desktop.NoData{}, answer.NoData)
	assert.Equal(t, []string{"signals.Read one"}, d.admit, "the subject's reference is admitted")
}

func TestADatasourceRefusalIsTheHostsSentence(t *testing.T) {
	d := newDatasources(t)
	ctx, _ := d.windows.window(t)
	save := func() error {
		_, err := d.service.SaveDatasource(ctx, `{`+onConnection+`,"datasource":`+newSettings+`}`)
		return err
	}
	d.person.yes = false
	err := save()
	code, detail := problem(t, err)
	assert.Equal(t, "FORBIDDEN", code)
	assert.Equal(t, "The change was not confirmed.", detail)

	d.person.cannot = hub.ErrQuestionTooLong
	code, detail = problem(t, save())
	assert.Equal(t, "RESOURCE_LIMIT", code)
	assert.Equal(t, "This change is too long to show whole in a question, so it was not made. Make the datasource's settings shorter, or delete it.", detail)
	d.person.cannot = nil

	d.person.yes = true
	var busy error
	d.person.during = func() {
		d.person.during = nil
		busy = save()
	}
	require.NoError(t, save())
	code, detail = problem(t, busy)
	assert.Equal(t, "UNAVAILABLE", code)
	assert.Equal(t, "Another operation on this connection is running.", detail)

	d.fake.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		if request.Save == nil {
			return signals.ConfigureResponse{}, nil
		}
		return signals.ConfigureResponse{}, status.Error(codes.Internal, "the plugin's words "+savedURL)
	})
	code, detail = problem(t, save())
	assert.Equal(t, "UNAVAILABLE", code)
	assert.Regexp(t, `^The plugin did not say whether datasource [0-9a-f-]{36} was saved\. Look in the list before you save it again\.$`, detail)
}

func TestADatasourceTextIsHeldToTheBoundOfItsField(t *testing.T) {
	d := newDatasources(t)
	ctx, _ := d.windows.window(t)
	long := func(limit int) string { return `"` + strings.Repeat("a", limit+1) + `"` }
	save := func(datasource string) error {
		_, err := d.service.SaveDatasource(ctx, `{`+onConnection+`,"datasource":`+datasource+`}`)
		return err
	}
	discover := func(member string) error {
		_, err := d.service.DiscoverLabels(ctx, `{`+onConnection+`,`+member+`}`)
		return err
	}
	preview := func(member string) error {
		_, err := d.service.PreviewRecipe(ctx, `{`+onConnection+`,`+member+`}`)
		return err
	}
	for name, err := range map[string]error{
		"datasource id":   save(`{"id":` + long(signals.MaxDatasourceIDBytes) + `}`),
		"datasource name": save(`{"name":` + long(signals.MaxDisplayBytes) + `}`),
		"slot":            save(`{"credentialSlot":` + long(signals.MaxNameBytes) + `}`),
		"setting name":    save(`{"settings":[{"name":` + long(signals.MaxSettingNameBytes) + `}]}`),
		"setting value":   save(`{"settings":[{"value":` + long(signals.MaxSettingValueBytes) + `}]}`),
		"datasource":      discover(`"datasource":` + long(signals.MaxDatasourceIDBytes)),
		"metric":          discover(`"metric":` + long(signals.MaxMetricNameBytes)),
		"label":           discover(`"label":` + long(signals.MaxLabelKeyBytes)),
		"matcher key":     discover(`"matchers":[{"key":` + long(signals.MaxLabelKeyBytes) + `}]`),
		"matcher value":   discover(`"matchers":[{"value":` + long(signals.MaxLabelValueBytes) + `}]`),
		"recipe id":       preview(`"recipe":{"id":` + long(signals.MaxNameBytes) + `}`),
		"evaluator":       preview(`"recipe":{"evaluator":` + long(signals.MaxIDBytes) + `}`),
		"expression":      preview(`"recipe":{"expression":` + long(signals.MaxRecipeExpressionBytes) + `}`),
		"param name":      preview(`"recipe":{"params":[{"name":` + long(signals.MaxNameBytes) + `}]}`),
		"param value":     preview(`"recipe":{"params":[{"value":` + long(signals.MaxLabelValueBytes) + `}]}`),
	} {
		require.Error(t, err, name)
		code, _ := problem(t, err)
		assert.Equal(t, "RESOURCE_LIMIT", code, name)
	}
	assert.Empty(t, d.fake.Requests())
	assert.Empty(t, d.admit)
}

func TestADatasourceRequestIsHeldToItsBounds(t *testing.T) {
	d := newDatasources(t)
	ctx, _ := d.windows.window(t)
	many := func(item string, count int) string { return strings.TrimSuffix(strings.Repeat(item+",", count), ",") }
	_, listed := d.service.SaveDatasource(ctx, `{`+onConnection+`,"datasource":{"name":"n","settings":[`+many(`{"name":"url","value":"x"}`, signals.MaxSettingFields+1)+`]}}`)
	overCap, _ := problem(t, listed)
	assert.Equal(t, "RESOURCE_LIMIT", overCap, "a list over its cap is refused before it is decoded")
	for name, request := range map[string]string{
		"a value":  `{` + onConnection + `,"datasource":{"name":"n","settings":[{"name":"url","value":"` + strings.Repeat("a", signals.MaxSubjectEntryBytes+1) + `"}]}}`,
		"a member": `{` + onConnection + `,"datasource":{"name":"n"},"confirmed":true}`,
	} {
		_, err := d.service.SaveDatasource(ctx, request)
		require.Error(t, err, name)
		code, _ := problem(t, err)
		assert.Contains(t, []string{"RESOURCE_LIMIT", "INVALID_REQUEST"}, code, name)
	}
	_, err := d.service.DiscoverLabels(ctx, `{`+onConnection+`,"matchers":[`+many(`{"key":"k","value":"v"}`, signals.MaxDiscoveryMatchers+1)+`]}`)
	code, _ := problem(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", code)
	assert.Empty(t, d.fake.Requests())
}
