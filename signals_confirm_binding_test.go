package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
)

func crossPreviewQuestion() hubsignals.ConfigQuestion {
	return hubsignals.ConfigQuestion{
		Operation: hubsignals.ConfigPreview, Plugin: "beta", Connection: "b1",
		Receiver: &hubsignals.NamedConnection{Plugin: "beta", PluginName: "Beta", Connection: "b1", ConnectionName: "metrics"},
		Subject:  &hubsignals.NamedConnection{Plugin: "alpha", PluginName: "Alpha", Connection: "c1", ConnectionName: "first"},
	}
}

func TestAPreviewOfAnotherPluginsSubjectSaysWhoGetsWhat(t *testing.T) {
	_, message, fits := configQuestionText(crossPreviewQuestion())
	require.True(t, fits)
	unwrapped := strings.ReplaceAll(message, "\n    ↪ ", "")
	assert.Contains(t, unwrapped, "This resource's name and the query go to the plugin below, which runs it with its own connection's access.\n"+
		"Plugin: \"\u2068Beta\u2069\", id \"\u2068beta\u2069\"\nThe provider's connection: \"\u2068metrics\u2069\"\n  its id \"\u2068b1\u2069\"\n"+
		"Resource of plugin: \"\u2068Alpha\u2069\", id \"\u2068alpha\u2069\"\n  connection \"\u2068first\u2069\"\n  its id \"\u2068c1\u2069\"\n")
	assert.Contains(t, unwrapped, "The access of the provider's connection is used.")
	assert.NotContains(t, unwrapped, "The connection's own access")
}

// fullPreviewQuestion is a preview of another plugin's subject with a saved datasource and a subject of a usual shape.
func fullPreviewQuestion() hubsignals.ConfigQuestion {
	q := crossPreviewQuestion()
	q.DatasourceID, q.Datasource = "0e9b1c6e-2f1a-4d0f-9a53-6a1f3f7c2b10", "team metrics"
	q.Settings = []hubsignals.QuestionSetting{
		{Name: "url", Value: "https://metrics.internal.example.com:9090/prometheus", URL: true, URLOrigins: []string{"https://metrics.internal.example.com:9090"}},
		{Name: "tenant", Value: "platform-team"},
	}
	q.CredentialSlot, q.Origins = "token", []string{"https://metrics.internal.example.com:9090"}
	q.Details = []hubsignals.QuestionDetail{
		detailOf(hubsignals.DetailRecipe, "", "cpu-usage"),
		detailOf(hubsignals.DetailEvaluator, "", "promql"),
		detailOf(hubsignals.DetailExpression, "", `sum by (container) (rate(container_cpu_usage_seconds_total{cluster="$cluster",item="$name"}[$window]))`),
		detailOf(hubsignals.DetailParam, "cluster", "production-east"),
		detailOf(hubsignals.DetailParam, "window", "5m"),
		detailOf(hubsignals.DetailSubject, "authority", "0b6f7c0a-5a53-4f0d-9d55-1f0a3c2e8b11"),
		detailOf(hubsignals.DetailSubject, "type", "core::v1::Thing"),
		detailOf(hubsignals.DetailSubject, "area", "payments"),
		detailOf(hubsignals.DetailSubject, "id", "payments-api-7d9f8b6c5-x2lkp"),
		detailOf(hubsignals.DetailSubject, "incarnation", "9a0c2b7e-1d44-4a8e-8a3b-5f2e6d1c0b99"),
		{Kind: hubsignals.DetailWindow, Name: "", Value: hubsignals.QuestionText{Text: "2026-12-23T01:00:00Z to 2026-12-23T02:00:00Z, step 30s"}},
	}
	return q
}

func TestAFullPreviewQuestionOfAnotherPluginFits(t *testing.T) {
	_, message, fits := configQuestionText(fullPreviewQuestion())

	require.True(t, fits)
	assert.LessOrEqual(t, strings.Count(message, "\n")+1, maxQuestionLines)
}

func bindQuestion() hubsignals.ConfigQuestion {
	return hubsignals.ConfigQuestion{
		Operation: hubsignals.ConfigBind, Plugin: "beta", Connection: "b1", DatasourceID: "ds-1", Datasource: "main",
		Binding: &hubsignals.BindingQuestion{
			About: hubsignals.NamedConnection{Plugin: "atlas", PluginName: "Atlas", Connection: "a1", ConnectionName: "production"},
			Told:  hubsignals.NamedConnection{Plugin: "beta", PluginName: "Beta", Connection: "b1", ConnectionName: "metrics"},
		},
	}
}

func TestTheBindingQuestionSaysWhoIsToldWhatBeforeAnyName(t *testing.T) {
	q := bindQuestion()
	q.Binding.Told.PluginName = "MMMMMMMMMM Nothing is sent"
	got := text(t, q)
	said := strings.Index(got, "the names, kinds and scopes of its resources leave one connection and are told to another plugin")
	require.GreaterOrEqual(t, said, 0, got)
	assert.Less(t, said, strings.Index(got, "MMMMMMMMMM"))
	for _, part := range []string{
		"Share resource names with a plugin?", `Receives the names: plugin "MMMMMMMMMM Nothing is sent"`, `its id "beta"`, `connection "metrics"`, `its id "b1"`,
		`Whose names: plugin "Atlas"`, `its id "atlas"`, `connection "production"`, `its id "a1"`, `Datasource: "main"`, `its id "ds-1"`,
		"Only this datasource is asked about this connection's resources.", "until you remove this sharing",
		"That plugin also runs queries that the plugin of those resources wrote, with the credentials of its own connection.",
		"That plugin may pass the names on to its own server, and its answers appear as this connection's signals.",
	} {
		assert.Contains(t, got, part)
	}
	assert.Less(t, strings.Index(got, "Receives the names: "), strings.Index(got, "Whose names: "))
	assert.Less(t, strings.Index(got, "pass the names on"), strings.Index(got, "MMMMMMMMMM"))

	none := bindQuestion()
	none.DatasourceID, none.Datasource = "", ""
	assert.Contains(t, text(t, none), "Datasource: every datasource of that connection")
}

func TestTheBindingQuestionShowsEveryValueByName(t *testing.T) {
	q := bindQuestion()
	q.Binding.Values = []hubsignals.BindingValue{{Name: "cluster", Value: "east"}, {Name: "zone", Value: "z1\u2028Allow"}}

	got := lines(t, q)

	assert.Contains(t, got, "Values that its queries are sent with:")
	assert.Contains(t, got, `  "cluster": "east"`)
	at := slices.IndexFunc(got, func(line string) bool { return strings.HasPrefix(line, `  "zone": `) })
	require.GreaterOrEqual(t, at, 0)
	assert.NotContains(t, got[at], "\u2028", "a value cannot break a line")
	assert.NotContains(t, strings.Join(lines(t, bindQuestion()), "\n"), "Values that")
}

func TestANarrowBindingQuestionSaysWhatItEndsAndWhatStays(t *testing.T) {
	q := bindQuestion()
	q.Binding.Wide = &hubsignals.Binding{}

	got := text(t, q)

	assert.Contains(t, got, "This ends the sharing of every datasource of that connection.")
	assert.Contains(t, got, "Only this datasource is asked about this connection's resources.")

	kept := bindQuestion()
	kept.Binding.Kept = []hubsignals.Binding{{Datasource: "ds-9"}}
	got = text(t, kept)
	assert.NotContains(t, got, "Only this datasource is asked")
	assert.Contains(t, got, "Only the shared datasources are asked about this connection's resources: this one, and those shared before:")
	assert.Contains(t, lines(t, kept), `    datasource "ds-9"`)

	kept.Binding.Names = map[string]string{"ds-9": "spare"}
	assert.Contains(t, lines(t, kept), `    datasource "spare", its id "ds-9"`)

	wide := bindQuestion()
	wide.DatasourceID, wide.Datasource = "", ""
	wide.Binding.Kept = []hubsignals.Binding{{Datasource: "ds-9"}}
	got = text(t, wide)
	assert.Contains(t, got, "These keep the values that they were shared with:")
	assert.Contains(t, lines(t, wide), `    datasource "ds-9"`)
}

func TestAReplacedBindingsValuesAreShownAsChangedAndRemoved(t *testing.T) {
	old := &hubsignals.Binding{Values: []hubsignals.BindingValue{{Name: "cluster", Value: "east"}, {Name: "zone", Value: "z1"}}}
	for name, mark := range map[string]func(*hubsignals.BindingQuestion){
		"of the same datasource": func(q *hubsignals.BindingQuestion) { q.Replaces = old },
		"of every datasource":    func(q *hubsignals.BindingQuestion) { q.Wide = old },
	} {
		q := bindQuestion()
		mark(q.Binding)
		q.Binding.Values = []hubsignals.BindingValue{{Name: "cluster", Value: "west"}, {Name: "rack", Value: "r1"}}

		got := lines(t, q)

		assert.Contains(t, got, `  "cluster" (changed): "west"`, name)
		assert.Contains(t, got, `    was "east"`, name)
		assert.Contains(t, got, `  "rack" (new): "r1"`, name)
		assert.Contains(t, got, `  Removed: "zone": "z1"`, name)

		q.Binding.Values = nil
		got = lines(t, q)
		assert.Contains(t, got, `  Removed: "cluster": "east"`, name)
		assert.Contains(t, got, `  Removed: "zone": "z1"`, name)
	}
}

func TestEachOriginIsOnItsOwnLineAndBrokenOnlyAfterADot(t *testing.T) {
	const long = "https://metrics.example.com.abcdefghijklmnop.evil.example:443"
	q := saveQuestion()
	q.Settings[0].Value, q.Settings[0].URLOrigins = long, []string{long, "https://second.example:443"}
	q.Origins = []string{long, "https://third.example:443"}
	got := lines(t, q)
	var parts []string
	for i, line := range got {
		if !strings.HasPrefix(line, "  https://metrics.") {
			continue
		}
		origin := strings.TrimPrefix(line, "  ")
		for _, next := range got[i+1:] {
			if !strings.HasSuffix(origin, ".") {
				break
			}
			origin += strings.TrimPrefix(next, continuation)
		}
		parts = append(parts, origin)
	}
	assert.Equal(t, []string{long, long}, parts, "%s", strings.Join(got, "\n"))
	assert.Contains(t, got, "  https://second.example:443")
	assert.Contains(t, got, "  https://third.example:443")
}

func TestASettingThatMayAlsoNameAnAddressIsSaidAtTheTop(t *testing.T) {
	q := saveQuestion()
	q.Settings = []hubsignals.QuestionSetting{
		{Name: "host", Value: "elsewhere.example"},
		{Name: "note", Value: "see https://docs.example", URL: true, URLOrigins: []string{"https://docs.example:443"}},
	}
	got := text(t, q)
	said := strings.Index(got, "Other settings, below, may also name an address.")
	require.GreaterOrEqual(t, said, 0, got)
	assert.Less(t, said, strings.Index(got, "Plugin: "))

	all := saveQuestion()
	all.Settings = all.Settings[:1]
	assert.NotContains(t, text(t, all), "may also name")
}

func TestTheWindowOfAQuestionIsTheHostsText(t *testing.T) {
	_, message, fits := configQuestionText(previewQuestion())
	require.True(t, fits)
	joined := strings.ReplaceAll(message, "\n"+continuation, "")
	assert.Contains(t, joined, "Window: rows since no limit until no limit, newest first, at most 5")
}
