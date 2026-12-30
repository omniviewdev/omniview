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
	out := hub.QuestionSetting{Name: name, Value: value, URL: origin != "", URLOrigins: nil, Changed: false}
	if origin != "" {
		out.URLOrigins = []string{origin}
	}
	return out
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
	got := b.person.got[0]
	// Every question names the window that asks, and carries the form where one was read, by which its settings are said in words.
	assert.NotEmpty(t, got.Session)
	if got.Fields != nil {
		assert.Equal(t, form.Fields, got.Fields)
	}
	got.Session, got.Fields = "", nil
	return got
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
		CredentialSlot: "pinned", Origins: []string{pinnedOrigin},
		Replaces: &hub.ReplacedDatasource{
			Name:           "main",
			Settings:       []hub.QuestionSetting{shown("url", mainURL, pinnedOrigin), shown("mirror", mirrorURL, mirrorOrigin), shown("note", "plain words", "")},
			CredentialSlot: "pinned", Origins: []string{pinnedOrigin}, Incomplete: false, NameChanged: false, SlotChanged: false, Type: nil, TypeChanged: false,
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
	require.Len(t, got.Settings, 3)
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
	assert.Equal(t, []string{pinnedOrigin}, got.Settings[0].URLOrigins, "one origin however it is spelled")
}

// A pin is what a person is told the credential is held to, so one that is no origin is not asked about.
func TestAPinThatIsNoOriginAsksNobody(t *testing.T) {
	form := settingsForm()
	for i := range form.CredentialSlots {
		if form.CredentialSlots[i].Name == "pinned" {
			form.CredentialSlots[i].Origins = append(form.CredentialSlots[i].Origins, "anywhere you like")
		}
	}
	saved := datasource("pinned", "url", mainURL)
	refused(t, form, hub.ClassInvalid, signals.ConfigureRequest{Save: &saved}, saved)
	for _, request := range uses() {
		refused(t, form, hub.ClassFailed, request, saved)
	}
}

func TestAQuestionThatCannotBeShownIsToldApart(t *testing.T) {
	b := newBroker(t)
	b.person.cannot = hub.ErrQuestionTooLong
	_, err := b.do(t, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}})
	require.ErrorIs(t, err, hub.ErrQuestionTooLong)
	require.Equal(t, hub.ClassTooLarge, hub.ClassOf(err))
	require.Empty(t, sent(b.alpha))
}

// A letter of another script that looks like a Latin one makes another host, which the origin names as it is sent to.
func TestALookalikeHostIsNamedByItsASCIIOrigin(t *testing.T) {
	const lookalike = "https://m\u0435trics.example/api" // The second letter is Cyrillic.
	saved := datasource("open", "url", lookalike)
	got := put(t, settingsForm(), signals.ConfigureRequest{Save: &saved}, saved).Settings[0]
	require.Len(t, got.URLOrigins, 1)
	assert.Regexp(t, `^https://xn--[a-z0-9-]+\.example:443$`, got.URLOrigins[0])

	pinnedSlot := datasource("pinned", "url", lookalike)
	refused(t, settingsForm(), hub.ClassInvalid, signals.ConfigureRequest{Save: &pinnedSlot}, pinnedSlot)
}

func TestAURLSettingWithNoASCIIOriginAsksNobody(t *testing.T) {
	bad := datasource("open", "url", "https://under_score.example/api")
	refused(t, settingsForm(), hub.ClassInvalid, signals.ConfigureRequest{Save: &bad}, bad)
	for _, request := range uses() {
		refused(t, settingsForm(), hub.ClassFailed, request, bad)
	}
}

// A text that mentions URLs names every origin, or none: a part of them would read as all.
func TestEveryURLThatATextMentionsIsNamed(t *testing.T) {
	many := make([]string, hub.MaxQuestionOrigins+1)
	for i := range many {
		many[i] = "https://h" + strings.Repeat("a", i) + ".example"
	}
	for note, want := range map[string][]string{
		"see https://metrics.example/a, then (http://mirror.example:8080).": {pinnedOrigin, "http://mirror.example:8080"},
		"see https://mirror.example. And https://mirror.example/b":          {mirrorOrigin},
		"https://metrics.example https://under_score.example":               nil,
		strings.Join(many, " "): nil,
	} {
		saved := datasource("open", "url", mainURL, "note", note)
		got := put(t, settingsForm(), signals.ConfigureRequest{Save: &saved}, saved).Settings[1]
		assert.True(t, got.URL, note)
		assert.Equal(t, want, got.URLOrigins, note)
		assert.Equal(t, note, got.Value)
	}
}

func TestASaveThatReplacesSaysWhatChanges(t *testing.T) {
	old := datasource("pinned", "url", mainURL, "mirror", mirrorURL, "note", "same")
	next := signals.Datasource{ID: "ds-1", Name: "renamed", Values: settings("url", "https://other.example/api", "note", "same"), CredentialSlot: "open"}
	got := put(t, settingsForm(), signals.ConfigureRequest{Save: &next}, old)
	assert.Equal(t, []hub.QuestionSetting{changed(shown("url", "https://other.example/api", "https://other.example:443")), shown("note", "same", "")}, got.Settings)
	assert.Equal(t, &hub.ReplacedDatasource{
		Name: "main", CredentialSlot: "pinned", Origins: []string{pinnedOrigin}, Incomplete: false, NameChanged: true, SlotChanged: true,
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
		{Kind: hub.DetailSubject, Name: "provider", Value: whole(hubtest.Alpha)},
		{Kind: hub.DetailSubject, Name: "authority", Value: whole("authority-of-" + connection)},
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

// A slot's credential goes to the datasource's destination, so a Save of one whose form takes a URL names one, as every later use needs it to.
func TestASaveWithASlotNamesADestination(t *testing.T) {
	optional := settingsForm()
	optional.Fields[0].Required = false
	bare := signals.Datasource{Name: "n", Values: settings("note", "x"), CredentialSlot: "open"}
	refused(t, optional, hub.ClassInvalid, signals.ConfigureRequest{Save: &bare})
	bare.CredentialSlot = ""
	put(t, optional, signals.ConfigureRequest{Save: &bare})
	textual := signals.Form{Fields: []signals.SettingField{{Name: "host", Type: signals.SettingText}}, CredentialSlots: []signals.CredentialSlot{{Name: "open"}}}
	put(t, textual, signals.ConfigureRequest{Save: &signals.Datasource{Name: "n", Values: settings("host", "a.example"), CredentialSlot: "open"}})
}

func rowsPreview(cursor string, order signals.Order, since, until int64) signals.ConfigureRequest {
	request := preview("", "up")
	request.Window = signals.ReadWindow{Current: nil, Range: nil, Rows: &signals.RowsRead{Since: since, Until: until, Limit: 5, Cursor: cursor, Order: order}}
	return signals.ConfigureRequest{Preview: request}
}

// A cursor is the provider's and says nothing to a person, so a preview reads from the start, in the order that the question says.
func TestAPreviewOfRowsSaysItsOrderAndTakesNoCursor(t *testing.T) {
	b := newBroker(t)
	_, err := b.do(t, rowsPreview("next-page", signals.OrderNewestFirst, 0, 0))
	require.Error(t, err)
	require.Equal(t, hub.ClassInvalid, hub.ClassOf(err))
	require.Empty(t, b.alpha.Requests())
	require.Empty(t, b.person.got)

	window := func(request signals.ConfigureRequest) string {
		details := put(t, settingsForm(), request).Details
		return details[len(details)-1].Value.Text
	}
	assert.Equal(t, "rows since no limit until no limit, newest first, at most 5", window(rowsPreview("", signals.OrderNewestFirst, 0, 0)))
	assert.Equal(t, "rows since 1970-01-01T00:00:00.000001Z until no limit, oldest first, at most 5", window(rowsPreview("", signals.OrderOldestFirst, 1, 0)))
}

func TestAPreviewShowsWhoseResourceItIs(t *testing.T) {
	details := put(t, settingsForm(), signals.ConfigureRequest{Preview: preview("", "up")}).Details
	assert.Contains(t, details, hub.QuestionDetail{Kind: hub.DetailSubject, Name: "provider", Value: whole(hubtest.Alpha)})
	assert.Contains(t, details, hub.QuestionDetail{Kind: hub.DetailSubject, Name: "authority", Value: whole("authority-of-" + connection)})
}

// Only a setting that takes a URL must be one: other text may mention them.
func TestATextThatMentionsAURLCanBeSaved(t *testing.T) {
	for _, note := range []string{"see https://wiki.example", "https://under_score.example", "://"} {
		saved := signals.Datasource{Name: "n", Values: settings("url", mainURL, "note", note), CredentialSlot: "pinned"}
		put(t, settingsForm(), signals.ConfigureRequest{Save: &saved})
	}
}

// A second URL past the start of a long setting is where the person looks too.
func TestASettingIsNeverCut(t *testing.T) {
	long := strings.Repeat("é", 600) + " https://elsewhere.example"
	saved := datasource("open", "url", mainURL, "note", long)
	got := put(t, settingsForm(), signals.ConfigureRequest{Save: &saved}, saved)
	assert.Equal(t, long, got.Settings[1].Value)
	assert.Equal(t, long, got.Replaces.Settings[1].Value)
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

// productForm offers two products of one address.
func productForm() signals.Form {
	product := func(id, name string) signals.SourceType {
		return signals.SourceType{ID: id, Name: name, Fields: []signals.SourceField{{Name: "url", Required: true}}}
	}
	return signals.Form{
		Fields: []signals.SettingField{{Name: "url", Type: signals.SettingURL, Required: true}},
		Types:  []signals.SourceType{product("open", "Open metrics"), product("cloud", "Hosted metrics")},
	}
}

// The product of a datasource is no setting, so a question names it by itself, and says that a Save gives a saved one
// another although nothing else of it changes.
func TestAQuestionNamesTheProductAndThatItChanges(t *testing.T) {
	of := func(product string) signals.Datasource {
		d := datasource("", "url", mainURL)
		d.Type = product
		return d
	}
	open, cloud := &hub.QuestionType{ID: "open", Name: "Open metrics"}, &hub.QuestionType{ID: "cloud", Name: "Hosted metrics"}

	saved, held := of("cloud"), of("open")
	got := put(t, productForm(), signals.ConfigureRequest{Save: &saved}, held)
	assert.Equal(t, cloud, got.Type)
	require.NotNil(t, got.Replaces)
	assert.Equal(t, open, got.Replaces.Type)
	assert.True(t, got.Replaces.TypeChanged)

	same := put(t, productForm(), signals.ConfigureRequest{Save: &held}, held)
	assert.Equal(t, open, same.Type)
	assert.False(t, same.Replaces.TypeChanged)

	for name, request := range map[string]signals.ConfigureRequest{
		"a test of values that are not saved": {Test: &saved},
		"a test of a saved datasource":        {Test: &signals.Datasource{ID: "ds-1"}},
	} {
		want := cloud
		if request.Test.ByID() {
			want = open
		}
		assert.Equal(t, want, put(t, productForm(), request, held).Type, name)
	}
}
