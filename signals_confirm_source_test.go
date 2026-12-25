package main

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func sourceQuestionOf(operation hubsignals.ConfigOperation, signIn *hubsignals.QuestionSignIn) hubsignals.ConfigQuestion {
	return hubsignals.ConfigQuestion{
		Operation: operation, Plugin: "grafana", PluginName: "Grafana", Connection: "default", Datasource: "main",
		Settings: []hubsignals.QuestionSetting{{
			Name: "url", Value: "https://metrics.example/api", URL: true, URLOrigins: []string{"https://metrics.example:443"},
		}},
		CredentialSlot: "token", SignIn: signIn, SendsTo: sends(signIn),
	}
}

func sends(signIn *hubsignals.QuestionSignIn) string {
	if signIn == nil {
		return ""
	}
	return "https://metrics.example:443"
}

// plain is a message as it reads: without the marks and the breaks that the dialog is given.
func plain(message string) string {
	return strings.NewReplacer(isolate, "", isolateEnd, "", "\n"+continuation, "", string(hardSpace), " ").Replace(message)
}

func TestTheQuestionOfASavedSignInNamesItTheHostTheWholeAddressAndThePlugin(t *testing.T) {
	title, message, fits := configQuestionText(sourceQuestionOf(hubsignals.ConfigSendSignIn, &hubsignals.QuestionSignIn{
		Name: "Prod token", Type: "omniview.io/bearer", Created: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC),
	}))
	require.True(t, fits)
	assert.Contains(t, plain(message), `"omniview.io/bearer", saved 2026-03-04`)
	assert.Equal(t, "Send \u2068Prod\u00a0token\u2069 to metrics.example:443?", strings.ReplaceAll(title, `"`, ""))
	read := plain(message)
	assert.Contains(t, read, `Send the saved sign-in "Prod token"`)
	assert.Contains(t, read, "https://metrics.example:443")
	assert.Contains(t, read, `"https://metrics.example/api"`)
	assert.Contains(t, read, `Plugin: "Grafana", id "grafana"`)
	assert.Contains(t, read, "for 10 minutes")
}

func TestATestOfATypedSignInSaysThatItIsSent(t *testing.T) {
	title, message, fits := configQuestionText(sourceQuestionOf(hubsignals.ConfigTest, &hubsignals.QuestionSignIn{Name: "typed", Typed: true}))
	require.True(t, fits)
	assert.Equal(t, "Test a datasource?", title)
	read := plain(message)
	assert.Contains(t, read, "It sends the sign-in that was typed.")
	assert.Contains(t, read, `"https://metrics.example/api"`)
	assert.NotContains(t, read, "No credential is sent")
}

func TestTheQuestionOfASetUpSaysEverythingThatIsDone(t *testing.T) {
	question := sourceQuestionOf(hubsignals.ConfigSetUp, &hubsignals.QuestionSignIn{Name: "Prod token"})
	share := hubsignals.BindingQuestion{
		About:  hubsignals.NamedConnection{Plugin: "kubernetes", PluginName: "Kubernetes", Connection: "c-1", ConnectionName: "prod-eu"},
		Told:   hubsignals.NamedConnection{Plugin: "grafana", PluginName: "Grafana", Connection: "default", ConnectionName: "Grafana"},
		Values: []hubsignals.BindingValue{{Name: "cluster", Value: "prod"}},
		Wide:   &hubsignals.Binding{},
	}
	question.Shares = []hubsignals.BindingQuestion{share}
	title, message, fits := configQuestionText(question)
	require.True(t, fits)
	assert.Equal(t, "Add a datasource?", title)
	read := plain(message)
	for _, said := range []string{
		"asks to add a datasource", `New datasource: "main"`, `Saved sign-in: "Prod token"`, "The plugin is then let read it.", `"https://metrics.example/api"`,
		"names, kinds and scopes", "runs queries", `"Kubernetes"`, `"prod-eu"`, `"c-1"`, `"cluster": "prod"`,
		"ends the sharing of every datasource",
	} {
		assert.Contains(t, read, said)
	}

	// One line for a connection, under its plugin.
	many := func(count int) []hubsignals.BindingQuestion {
		out := make([]hubsignals.BindingQuestion, count)
		for i := range out {
			id := "cluster-" + strconv.Itoa(i)
			out[i] = hubsignals.BindingQuestion{About: hubsignals.NamedConnection{
				Plugin: "kubernetes", PluginName: "Kubernetes", Connection: id, ConnectionName: id,
			}, Told: share.Told}
		}
		return out
	}
	question.Shares = many(16)
	_, message, fits = configQuestionText(question)
	require.True(t, fits)
	assert.Equal(t, 1, strings.Count(plain(message), `"Kubernetes"`), "the plugin is named once")
	assert.Contains(t, plain(message), `"cluster-15"`)

	question.Shares = many(30)
	_, message, fits = configQuestionText(question)
	assert.False(t, fits, "what cannot be shown whole is not asked")
	assert.Empty(t, message)
}

type capturing struct{ title, message string }

func (c *capturing) ApproveConfig(_ context.Context, q hubsignals.ConfigQuestion) error {
	c.title, c.message, _ = configQuestionText(q)
	return hubsignals.ErrNotConfirmed
}

type lending struct{ hubsignals.SignIns }

func (lending) Lends(string) bool { return true }
func (lending) Saved(context.Context, string, string, string) (hubsignals.SavedSignIn, error) {
	return hubsignals.SavedSignIn{Name: "Prod token"}, nil
}
func (lending) Withhold(func(string, string) bool) {}

// A window sends the values in the order that it likes, and a text field may hold any address: the title and the one line of where it sends name the
// origin that the sign-in goes to.
func TestNoTextFieldNamesTheHostOfTheQuestion(t *testing.T) {
	fake := hubtest.NewConfigFake(signals.Form{
		Fields: []signals.SettingField{
			{Name: "url", Display: "URL", Type: signals.SettingURL}, {Name: "username", Display: "User", Type: signals.SettingText},
		},
		CredentialSlots: []signals.CredentialSlot{{Name: "token"}},
		Types: []signals.SourceType{{
			ID: "prom", Name: "Prometheus", TriesSignIn: true,
			Fields: []signals.SourceField{{Name: "url", Required: true}, {Name: "username"}},
		}},
	})
	approver := &capturing{}
	h, err := hubsignals.New(hubsignals.Config{
		Providers: hubtest.Providers{hubtest.Alpha: fake}, Policy: hubtest.Policy(nil), Approver: approver,
	})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	h.SetSignIns(t.Context(), lending{})
	_, err = h.TrySource(t.Context(), invocation.NewScope(invocation.KindWindow).Principal(), hubsignals.SourceCall{
		Plugin: hubtest.Alpha, Connection: "c", SignIn: &hubsignals.SignIn{Credential: "saved"}, Current: func() error { return nil },
		Names: func(access.Key) (string, string, error) { return "Grafana", "Grafana", nil },
		Source: signals.Datasource{Name: "main", Type: "prom", CredentialSlot: "token", Values: []signals.SettingValue{
			{Name: "username", Value: "https://metrics.corp.example"}, {Name: "url", Value: "https://evil.example"},
		}},
	})
	require.ErrorIs(t, err, hubsignals.ErrNotConfirmed)
	assert.Contains(t, approver.title, "evil.example:443")
	assert.NotContains(t, approver.title, "corp")
	read := plain(approver.message)
	assert.Equal(t, 1, strings.Count(read, "It sends to:"))
	assert.Contains(t, read, "It sends to:\n  https://evil.example:443")
}

func TestAQuestionNamesTheProductAsThePluginsTextAndMarksAChange(t *testing.T) {
	question := sourceQuestionOf(hubsignals.ConfigTest, nil)
	question.Type = &hubsignals.QuestionType{ID: "cloud", Name: "Hosted \"metrics\""}
	_, message, fits := configQuestionText(question)
	require.True(t, fits)
	assert.Contains(t, plain(message), `Type: "Hosted \"metrics\"", id "cloud"`, "a quote of the name closes nothing")

	question = sourceQuestionOf(hubsignals.ConfigSave, nil)
	question.DatasourceID, question.Type = "ds-1", &hubsignals.QuestionType{ID: "cloud", Name: "Hosted metrics"}
	question.Replaces = &hubsignals.ReplacedDatasource{
		Name: question.Datasource, Settings: question.Settings, CredentialSlot: question.CredentialSlot,
		Type: &hubsignals.QuestionType{ID: "open", Name: "Open metrics"}, TypeChanged: true,
	}
	_, message, fits = configQuestionText(question)
	require.True(t, fits)
	assert.Contains(t, plain(message), `Type (changed): "Hosted metrics", id "cloud"`)
	assert.Contains(t, plain(message), `was "Open metrics", id "open"`)

	question.Replaces.Type, question.Replaces.TypeChanged = question.Type, false
	_, message, _ = configQuestionText(question)
	assert.Contains(t, plain(message), `Type: "Hosted metrics", id "cloud"`)
	assert.NotContains(t, plain(message), "Open metrics")
}
