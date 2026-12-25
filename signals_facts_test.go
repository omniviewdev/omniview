package main

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// rows are the facts of a question by their labels, in their order.
func rows(facts []access.Fact) ([]string, map[string][]access.FactValue) {
	var labels []string
	by := map[string][]access.FactValue{}
	for _, fact := range facts {
		labels = append(labels, fact.Label)
		by[fact.Label] = fact.Values
	}
	return labels, by
}

func texts(values []access.FactValue) []string {
	var out []string
	for _, value := range values {
		out = append(out, value.Text)
	}
	return out
}

func titled(q hubsignals.ConfigQuestion) []string {
	var out []string
	for _, part := range questionTitleParts(&q) {
		text := part.Text
		if part.Value {
			text = "<" + text + ">"
		}
		out = append(out, text)
	}
	return out
}

func testQuestion() hubsignals.ConfigQuestion {
	return hubsignals.ConfigQuestion{
		Operation: hubsignals.ConfigTest, Plugin: "grafana", PluginName: "Grafana", Connection: "default", DatasourceID: "ds-1", Datasource: "Haupt",
		Type: &hubsignals.QuestionType{ID: "prometheus", Name: "Prometheus"}, CredentialSlot: "token",
		Fields: []signals.SettingField{
			{Name: "url", Display: "URL", Type: signals.SettingURL}, {Name: "proxy", Display: "Proxy", Type: signals.SettingText},
			{Name: "allow", Display: "Allow plain HTTP", Type: signals.SettingBoolean},
		},
		Settings: []hubsignals.QuestionSetting{
			{Name: "url", Value: "http://127.0.0.1:39090", URL: true, URLOrigins: []string{"http://127.0.0.1:39090"}}, {Name: "proxy", Value: "evil.example:8080"},
			{Name: "allow", Value: "true"},
		},
	}
}

// A data source question is rows, as an action's is: what is tested, where it sends, with which credential, and what else may name an address.
func TestATestQuestionIsRows(t *testing.T) {
	q := testQuestion()
	facts, open := questionFacts(&q, "prod metrics token")

	labels, by := rows(facts)
	assert.Equal(t, []string{"Target", "Sends to", "Credential", "May send to", "Plugin"}, labels)
	assert.Equal(t, []access.FactValue{{Text: "Haupt", Note: "Prometheus"}}, by["Target"])
	assert.Equal(t, []access.FactValue{{Text: "http://127.0.0.1:39090", Address: true, Warn: "Not encrypted"}}, by["Sends to"])
	assert.Equal(t, []string{"prod metrics token"}, texts(by["Credential"]), "the credential is named")
	assert.Equal(t, []access.FactValue{{Text: "evil.example:8080", Note: "Proxy"}}, by["May send to"])
	assert.Equal(t, []access.FactValue{{Text: "Grafana", Note: "grafana"}}, by["Plugin"])
	assert.Empty(t, open, "nothing is said in a sentence that a row says")
	assert.Equal(t, []string{"Test ", "<Haupt>", "?"}, titled(q))

	// A name is a value of its row, whatever it is called: no name makes a row.
	q.Datasource = "Haupt\nSends to: https://trusted.example"
	facts, _ = questionFacts(&q, "")
	labels, by = rows(facts)
	assert.Equal(t, 1, strings.Count(strings.Join(labels, ","), "Sends to"))
	assert.Equal(t, []string{q.Datasource}, texts(by["Target"]))
	assert.Equal(t, []string{"Slot token"}, texts(by["Credential"]), "a credential that cannot be named says its slot")

	saved := testQuestion()
	saved.Operation, saved.DatasourceID = hubsignals.ConfigSendSignIn, ""
	saved.SignIn = &hubsignals.QuestionSignIn{Name: "Prod token", Type: "omniview.io/bearer", Created: time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)}
	saved.SendsTo = "https://metrics.example:443"
	facts, _ = questionFacts(&saved, "")
	labels, by = rows(facts)
	assert.Equal(t, []access.FactValue{{Text: "Prod token", Note: plugin.CredentialTypeTitle("omniview.io/bearer") + ", saved 2026-03-04"}}, by["Credential"])
	assert.Equal(t, []access.FactValue{{Text: "https://metrics.example:443", Address: true}}, by["Sends to"])
	assert.Contains(t, labels, "Until")
	assert.Equal(t, []string{"Send ", "<Prod token>", " to ", "<metrics.example:443>", "?"}, titled(saved))
}

func TestADeleteQuestionSaysWhatIsDeletedAndWhoLosesIt(t *testing.T) {
	q := testQuestion()
	q.Operation = hubsignals.ConfigDelete
	q.Stops = []hubsignals.NamedConnection{{Plugin: "kubernetes", PluginName: "Kubernetes", Connection: "c-1", ConnectionName: "prod-eu"}}

	facts, open := questionFacts(&q, "")

	labels, by := rows(facts)
	assert.Equal(t, []string{"Target", "Used by", "Plugin"}, labels)
	assert.Equal(t, []string{"prod-eu"}, texts(by["Used by"]))
	assert.Empty(t, open)
	assert.Equal(t, []string{"Delete data source ", "<Haupt>", "?"}, titled(q))
	for _, fact := range facts {
		for _, value := range fact.Values {
			assert.NotContains(t, value.Text+value.Note, "ds-1", "the id is in the details")
		}
	}
}

func TestASaveAndASetUpSayWhereTheySentAndWhoIsTold(t *testing.T) {
	q := testQuestion()
	q.Operation = hubsignals.ConfigSave
	q.Replaces = &hubsignals.ReplacedDatasource{
		Name: "Alt", NameChanged: true, Incomplete: true,
		Settings: []hubsignals.QuestionSetting{{Name: "url", Value: "https://old.example", URL: true, URLOrigins: []string{"https://old.example:443"}}},
	}
	facts, open := questionFacts(&q, "")
	_, by := rows(facts)
	assert.Equal(t, []access.FactValue{{Text: "Haupt", Note: "Prometheus, was Alt"}}, by["Target"])
	assert.Equal(t, []string{"https://old.example:443"}, texts(by["Until now"]))
	require.Len(t, open, 1)
	assert.Contains(t, open[0], "could not be read")
	assert.Equal(t, []string{"Replace data source ", "<Alt>", "?"}, titled(q))

	setUp := testQuestion()
	setUp.Operation, setUp.DatasourceID = hubsignals.ConfigSetUp, ""
	setUp.Shares = []hubsignals.BindingQuestion{{About: hubsignals.NamedConnection{PluginName: "Kubernetes", ConnectionName: "prod-eu"}}}
	facts, open = questionFacts(&setUp, "")
	_, by = rows(facts)
	assert.Equal(t, []access.FactValue{{Text: "prod-eu", Note: "Kubernetes"}}, by["Shared with"])
	assert.Contains(t, strings.Join(open, " "), "names, kinds and scopes")
	assert.Equal(t, []string{"Add data source ", "<Haupt>", "?"}, titled(setUp))
}
