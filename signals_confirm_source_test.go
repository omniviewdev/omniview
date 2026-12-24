package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
)

func sourceQuestionOf(operation hubsignals.ConfigOperation, signIn *hubsignals.QuestionSignIn) hubsignals.ConfigQuestion {
	return hubsignals.ConfigQuestion{
		Operation: operation, Plugin: "grafana", PluginName: "Grafana", Connection: "default", Datasource: "main",
		Settings: []hubsignals.QuestionSetting{{
			Name: "url", Value: "https://metrics.example/api", URL: true, URLOrigins: []string{"https://metrics.example:443"},
		}},
		CredentialSlot: "token", SignIn: signIn,
	}
}

// plain is a message as it reads: without the marks and the breaks that the dialog is given.
func plain(message string) string {
	return strings.NewReplacer(isolate, "", isolateEnd, "", "\n"+continuation, "", string(hardSpace), " ").Replace(message)
}

func TestTheQuestionOfASavedSignInNamesItTheHostTheWholeAddressAndThePlugin(t *testing.T) {
	title, message, fits := configQuestionText(sourceQuestionOf(hubsignals.ConfigSendSignIn, &hubsignals.QuestionSignIn{Name: "Prod token"}))
	require.True(t, fits)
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

	question.Shares = make([]hubsignals.BindingQuestion, hubsignals.MaxBindingsPerConnection)
	for i := range question.Shares {
		question.Shares[i] = share
	}
	_, message, fits = configQuestionText(question)
	assert.False(t, fits, "what cannot be shown whole is not asked")
	assert.Empty(t, message)
}
