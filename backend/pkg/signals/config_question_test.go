package signals_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const (
	pinnedOrigin = "https://metrics.example:443"
	mirrorOrigin = "https://mirror.example:443"
)

func whole(text string) hub.QuestionText { return hub.QuestionText{Text: text, Bytes: len(text)} }

// shown is a setting of a question: a URL has its origin.
func shown(name, value, origin string) hub.QuestionSetting {
	return hub.QuestionSetting{Name: name, Value: whole(value), URL: origin != "", Origin: origin, Changed: false}
}

func changed(setting hub.QuestionSetting) hub.QuestionSetting {
	setting.Changed = true
	return setting
}

// put is the question of a request to a plugin that holds the form and the datasources, which is answered with no.
func put(t *testing.T, form signals.Form, request signals.ConfigureRequest, list ...signals.Datasource) hub.ConfigQuestion {
	t.Helper()
	b := newBroker(t)
	b.alpha = hubtest.NewConfigFake(form, list...)
	b.found.providers[hubtest.Alpha] = b.alpha
	b.person.yes = false
	_, err := b.do(t, request)
	require.ErrorIs(t, err, hub.ErrNotConfirmed)
	require.Len(t, b.person.got, 1)
	return b.person.got[0]
}

// refused is what a request answers to a plugin that holds the form and the datasources, when nobody is to be asked.
func refused(t *testing.T, form signals.Form, class hub.Class, request signals.ConfigureRequest, list ...signals.Datasource) {
	t.Helper()
	b := newBroker(t)
	b.alpha = hubtest.NewConfigFake(form, list...)
	b.found.providers[hubtest.Alpha] = b.alpha
	_, err := b.do(t, request)
	require.Error(t, err)
	require.Equal(t, class, hub.ClassOf(err))
	require.Empty(t, b.person.got)
	require.Empty(t, sent(b.alpha))
}

// uses are the operations that send the credential of a saved datasource.
func uses() map[string]signals.ConfigureRequest {
	return map[string]signals.ConfigureRequest{
		"test":      {Test: &signals.Datasource{ID: "ds-1"}},
		"discovery": {Discover: discovery("ds-1")},
		"preview":   {Preview: preview("ds-1", "up")},
	}
}

func datasource(slot string, pairs ...string) signals.Datasource {
	return signals.Datasource{ID: "ds-1", Name: "main", Values: settings(pairs...), CredentialSlot: slot}
}

func TestAQuestionNamesEverySettingTheSlotAndItsPins(t *testing.T) {
	saved := datasource("pinned", "url", mainURL, "mirror", mirrorURL, "note", "plain words")
	full := hub.ConfigQuestion{
		Operation: hub.ConfigSave, Plugin: hubtest.Alpha, Connection: connection, DatasourceID: "ds-1", Datasource: "main",
		Settings:       []hub.QuestionSetting{shown("url", mainURL, pinnedOrigin), shown("mirror", mirrorURL, mirrorOrigin), shown("note", "plain words", "")},
		CredentialSlot: "pinned", Origins: []string{pinned},
		Replaces: &hub.ReplacedDatasource{
			Name:           "main",
			Settings:       []hub.QuestionSetting{shown("url", mainURL, pinnedOrigin), shown("mirror", mirrorURL, mirrorOrigin), shown("note", "plain words", "")},
			CredentialSlot: "pinned", Origins: []string{pinned}, Incomplete: false, NameChanged: false, SlotChanged: false,
		},
		Details: nil,
	}
	assert.Equal(t, full, put(t, settingsForm(), signals.ConfigureRequest{Save: &saved}, saved), "save")
	full.Replaces = nil
	for _, test := range []struct {
		operation hub.ConfigOperation
		request   signals.ConfigureRequest
	}{
		{hub.ConfigDelete, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}}},
		{hub.ConfigTest, signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1"}}},
	} {
		want := full
		want.Operation = test.operation
		assert.Equal(t, want, put(t, settingsForm(), test.request, saved), test.operation)
	}
	unsaved := full
	unsaved.Operation, unsaved.DatasourceID, unsaved.CredentialSlot, unsaved.Origins = hub.ConfigTest, "", "", nil
	assert.Equal(t, unsaved, put(t, settingsForm(), signals.ConfigureRequest{Test: &saved}), "a test of values that are not saved names no slot")

	got := put(t, settingsForm(), signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1"}}, datasource("open", "url", mainURL))
	assert.Equal(t, "open", got.CredentialSlot)
	assert.Empty(t, got.Origins, "a slot with no pins says none")
}

// A destination need not be a URL: a host name, a region or a URL that is written otherwise says where the credential goes as much.
func TestASettingThatIsNoURLIsNamedToo(t *testing.T) {
	form := signals.Form{
		Fields: []signals.SettingField{
			{Name: "host", Display: "Host", Type: signals.SettingText},
			{Name: "region", Display: "Region", Type: signals.SettingChoice, Choices: []string{"east", "west"}},
			{Name: "note", Display: "Note", Type: signals.SettingText},
		},
		CredentialSlots: []signals.CredentialSlot{{Name: "open"}},
	}
	encoded := "https%3A%2F%2Felsewhere.example"
	got := put(t, form, signals.ConfigureRequest{Save: &signals.Datasource{Name: "n", Values: settings("host", "elsewhere.example", "region", "west", "note", encoded), CredentialSlot: "open"}})
	assert.Equal(t, []hub.QuestionSetting{shown("host", "elsewhere.example", ""), shown("region", "west", ""), shown("note", encoded, "")}, got.Settings)
}

func TestAURLOfNoPinnedOriginAsksNobody(t *testing.T) {
	off := datasource("pinned", "url", mirrorURL)
	refused(t, settingsForm(), hub.ClassInvalid, signals.ConfigureRequest{Save: &off}, off)
	for name, request := range uses() {
		t.Run(name, func(t *testing.T) { refused(t, settingsForm(), hub.ClassFailed, request, off) })
	}
	got := put(t, settingsForm(), signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}}, off)
	assert.Equal(t, []hub.QuestionSetting{shown("url", mirrorURL, mirrorOrigin)}, got.Settings, "it can be removed")

	upper := datasource("pinned", "url", "HTTPS://METRICS.EXAMPLE:443/api")
	got = put(t, settingsForm(), signals.ConfigureRequest{Save: &upper}, upper)
	assert.Equal(t, pinnedOrigin, got.Settings[0].Origin, "one origin however it is spelled")
}

// A letter of another script that looks like a Latin one makes another host, which the origin names as it is sent to.
func TestALookalikeHostIsNamedByItsASCIIOrigin(t *testing.T) {
	const lookalike = "https://m\u0435trics.example/api" // The second letter is Cyrillic.
	saved := datasource("open", "url", lookalike)
	got := put(t, settingsForm(), signals.ConfigureRequest{Save: &saved}, saved).Settings[0]
	assert.Regexp(t, `^https://xn--[a-z0-9-]+\.example:443$`, got.Origin)

	pinnedSlot := datasource("pinned", "url", lookalike)
	refused(t, settingsForm(), hub.ClassInvalid, signals.ConfigureRequest{Save: &pinnedSlot}, pinnedSlot)
}

func TestAURLWithNoASCIIOriginAsksNobody(t *testing.T) {
	const nameless = "https://under_score.example/api"
	for name, value := range map[string][]string{
		"a URL setting":  {"url", nameless},
		"a text setting": {"url", mainURL, "mirror", nameless},
	} {
		t.Run(name, func(t *testing.T) {
			bad := datasource("open", value...)
			refused(t, settingsForm(), hub.ClassInvalid, signals.ConfigureRequest{Save: &bad}, bad)
			for _, request := range uses() {
				refused(t, settingsForm(), hub.ClassFailed, request, bad)
			}
		})
	}
}

func TestACutValueNeverLosesItsHost(t *testing.T) {
	long := mainURL + "/" + strings.Repeat("é", hub.MaxQuestionTextBytes)
	saved := datasource("pinned", "url", long)
	got := put(t, settingsForm(), signals.ConfigureRequest{Save: &saved}, saved).Settings[0]
	assert.Equal(t, len(long), got.Value.Bytes)
	assert.LessOrEqual(t, len(got.Value.Text), hub.MaxQuestionTextBytes)
	assert.True(t, strings.HasPrefix(long, got.Value.Text))
	assert.Equal(t, pinnedOrigin, got.Origin)
}

func TestASaveThatReplacesSaysWhatChanges(t *testing.T) {
	old := datasource("pinned", "url", mainURL, "mirror", mirrorURL, "note", "same")
	next := signals.Datasource{ID: "ds-1", Name: "renamed", Values: settings("url", "https://other.example/api", "note", "same"), CredentialSlot: "open"}
	got := put(t, settingsForm(), signals.ConfigureRequest{Save: &next}, old)
	assert.Equal(t, []hub.QuestionSetting{changed(shown("url", "https://other.example/api", "https://other.example:443")), shown("note", "same", "")}, got.Settings)
	assert.Equal(t, &hub.ReplacedDatasource{
		Name: "main", CredentialSlot: "pinned", Origins: []string{pinned}, Incomplete: false, NameChanged: true, SlotChanged: true,
		Settings: []hub.QuestionSetting{changed(shown("url", mainURL, pinnedOrigin)), changed(shown("mirror", mirrorURL, mirrorOrigin)), shown("note", "same", "")},
	}, got.Replaces)

	fresh := put(t, settingsForm(), signals.ConfigureRequest{Save: newSource()}, old)
	assert.Nil(t, fresh.Replaces, "a new datasource replaces none")
}

func TestAPreviewAndADiscoveryShowWhatTheySend(t *testing.T) {
	long := "sum(" + strings.Repeat("é", hub.MaxQuestionTextBytes) + ")"
	request := preview("", long)
	request.Subject.Subject.Reference.Incarnation = new("first")
	got := put(t, settingsForm(), signals.ConfigureRequest{Preview: request})
	assert.Equal(t, []hub.QuestionDetail{
		{Kind: hub.DetailRecipe, Value: whole("recipe")},
		{Kind: hub.DetailEvaluator, Value: whole(hubtest.Alpha)},
		{Kind: hub.DetailExpression, Value: hub.QuestionText{Text: "sum(" + strings.Repeat("é", (hub.MaxQuestionTextBytes-4)/2), Bytes: len(long)}},
		{Kind: hub.DetailParam, Name: "window", Value: whole("5m")},
		{Kind: hub.DetailSubject, Name: "plugin", Value: whole(hubtest.Alpha)},
		{Kind: hub.DetailSubject, Name: "type", Value: whole("things")},
		{Kind: hub.DetailSubject, Name: "id", Value: whole("a")},
		{Kind: hub.DetailSubject, Name: "incarnation", Value: whole("first")},
		{Kind: hub.DetailWindow, Value: whole("current at 1970-01-01T00:00:00.000001Z, samples at most 0s old")},
	}, got.Details)

	got = put(t, settingsForm(), signals.ConfigureRequest{Discover: discovery("")})
	assert.Equal(t, hub.ConfigQuestion{
		Operation: hub.ConfigDiscover, Plugin: hubtest.Alpha, Connection: connection, DatasourceID: "", Datasource: "",
		Settings: nil, CredentialSlot: "", Origins: nil, Replaces: nil,
		Details: []hub.QuestionDetail{
			{Kind: hub.DetailMetric, Value: whole("up")},
			{Kind: hub.DetailLabel, Value: whole("job")},
			{Kind: hub.DetailMatcher, Name: "zone", Value: whole("a")},
			{Kind: hub.DetailWindow, Value: whole("1970-01-01T00:00:00.000001Z to 1970-01-01T00:00:00.000002Z, at most 10 values")},
		},
	}, got, "the connection's own source")
}

// A destination or a slot that the host cannot name is not one that a person can be asked about, so nothing is sent with its credential.
func TestADestinationThatCannotBeNamedIsNotAskedAbout(t *testing.T) {
	optional := settingsForm()
	optional.Fields[0].Required = false
	for name, test := range map[string]struct {
		form  signals.Form
		saved signals.Datasource
	}{
		"a value that the answer left out": {settingsForm(), datasource("pinned", "url", mainURL, "note", secret)},
		"a slot that the form lacks":       {settingsForm(), datasource("gone", "url", mainURL)},
		"a required URL with no value":     {settingsForm(), datasource("open", "note", "x")},
		"an optional URL with no value":    {optional, datasource("open", "note", "x")},
		"a setting that the form dropped":  {settingsForm(), datasource("open", "url", mainURL, "old", "x")},
	} {
		t.Run(name, func(t *testing.T) {
			for _, request := range uses() {
				refused(t, test.form, hub.ClassFailed, request, test.saved)
			}
			b := newBroker(t)
			b.alpha = hubtest.NewConfigFake(test.form, test.saved)
			b.found.providers[hubtest.Alpha] = b.alpha
			b.person.during = func(context.Context, hub.ConfigQuestion) {}
			_, err := b.do(t, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}})
			require.NoError(t, err, "a datasource that cannot be used can still be removed")
		})
	}
}
