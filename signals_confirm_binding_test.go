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
	got := unwrapped(t, crossPreviewQuestion())
	assert.Contains(t, got, "This resource's name and query go to the plugin below, to run on its access.\n"+
		"Plugin: \"Beta\", id \"beta\"\nThe provider's connection: \"metrics\"\n  its id \"b1\"\n"+
		"Resource of: \"Alpha\", id \"alpha\"\n  connection \"first\"\n  its id \"c1\"\n")
	assert.Contains(t, got, "The access of the provider's connection is used.")
	assert.NotContains(t, got, "The connection's own access")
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

const eksCluster = "arn:aws:eks:us-east-1:123456789012:cluster/platform-production-use1"

// podPreview is a preview by one plugin of another's recipe about a pod of a cluster's connection, as a person would meet
// it: a saved datasource with several settings and no pinned address.
func podPreview(cluster, connection, datasource string) hubsignals.ConfigQuestion {
	q := fullPreviewQuestion()
	q.Datasource = datasource
	q.Receiver = &hubsignals.NamedConnection{Plugin: "grafana", PluginName: "Grafana", Connection: "default", ConnectionName: "Grafana"}
	q.Subject = &hubsignals.NamedConnection{Plugin: "kubernetes", PluginName: "Kubernetes", Connection: cluster, ConnectionName: connection}
	q.Settings = []hubsignals.QuestionSetting{
		{Name: "url", Value: "https://metrics.internal.example.com", URL: true, URLOrigins: []string{"https://metrics.internal.example.com:443"}},
		{Name: "kind", Value: "grafana"}, {Name: "datasource_uid", Value: "PBFA97CFB590B2093"}, {Name: "allow_insecure_http", Value: "false"},
	}
	q.Origins = nil
	q.Details = slices.Clone(q.Details)
	for i := range q.Details {
		switch q.Details[i].Name {
		case "type":
			q.Details[i] = detailOf(hubsignals.DetailSubject, "type", "core::v1::Pod")
		case "area":
			q.Details[i] = detailOf(hubsignals.DetailSubject, "namespace", "payments-production")
		}
	}
	return q
}

func TestOrdinaryPreviewsOfAnotherPluginFitWithRoomToSpare(t *testing.T) {
	long := "Production metrics, us-east-1 (platform)"
	expression := `sum by (cluster,namespace,pod,container) (rate(container_cpu_usage_seconds_total{cluster=~"$cluster",namespace="$namespace",pod="$name",` +
		`container!="",container!="POD",image!=""}[$window])) / on (cluster,namespace,pod,container) group_left sum by (cluster,namespace,pod,container) ` +
		`(kube_pod_container_resource_limits{resource="cpu"})`
	wordy := podPreview(eksCluster, eksCluster, long)
	for i := range wordy.Details {
		if wordy.Details[i].Kind == hubsignals.DetailExpression {
			wordy.Details[i] = detailOf(hubsignals.DetailExpression, "", expression)
		}
	}
	for name, c := range map[string]struct {
		question hubsignals.ConfigQuestion
		most     int
	}{
		"a kind cluster":            {podPreview("kind-dev", "kind-dev", "team metrics"), maxQuestionLines - 3},
		"an EKS cluster":            {podPreview(eksCluster, eksCluster, "team metrics"), maxQuestionLines - 3},
		"a renamed EKS connection":  {podPreview(eksCluster, "production", "team metrics"), maxQuestionLines - 3},
		"a long datasource name":    {podPreview(eksCluster, eksCluster, long), maxQuestionLines},
		"a long expression as well": {wordy, maxQuestionLines},
	} {
		t.Run(name, func(t *testing.T) {
			_, message, fits := configQuestionText(c.question)

			require.True(t, fits)
			assert.LessOrEqual(t, strings.Count(message, "\n")+1, c.most)
			t.Logf("%d lines", strings.Count(message, "\n")+1)
		})
	}
}

// unwrapped is the message with its wrapped lines joined and without the marks around quoted text.
func unwrapped(t *testing.T, q hubsignals.ConfigQuestion) string {
	t.Helper()
	_, message, fits := configQuestionText(q)
	require.True(t, fits)
	return strings.NewReplacer("\n"+continuation, "", isolate, "", isolateEnd, "", string(hardSpace), " ").Replace(message)
}

func TestAPreviewOfAnotherPluginShortensWithoutHidingWhichOneIsMeant(t *testing.T) {
	got := unwrapped(t, podPreview(eksCluster, eksCluster, "team metrics"))
	assert.Equal(t, 1, strings.Count(got, eksCluster), "a name that is the id is said once")
	assert.Contains(t, got, `"authority": "0b6f7c0a-5a53-4f0d-9d55-1f0a3c2e8b11"`)
	assert.Contains(t, got, `"incarnation": "9a0c2b7e..6d1c0b99" (cut, 36 bytes)`)
	assert.Contains(t, got, `https://metrics.internal.example.com:443`)
	assert.Contains(t, got, `Parameter "cluster": "production-east"`)

	renamed := strings.Repeat("a very long connection name ", 4) + "of production"
	got = unwrapped(t, podPreview(eksCluster, renamed, "team metrics"))
	assert.Contains(t, got, eksCluster, "an id is never cut")
	assert.NotContains(t, got, renamed)
	assert.Contains(t, got, `of production" (cut, `, "a cut name keeps its end")
}

func TestANameOfInvalidTextIsCutWithinItsBounds(t *testing.T) {
	name := strings.Repeat("\x80", 100)
	assert.NotPanics(t, func() {
		configQuestionText(podPreview("kind-dev", name, "team metrics"))
		configQuestionText(podPreview(name, name, "team metrics"))
	})
}

func withExpression(q hubsignals.ConfigQuestion, expression string) hubsignals.ConfigQuestion {
	q.Details = slices.Clone(q.Details)
	for i := range q.Details {
		if q.Details[i].Kind == hubsignals.DetailExpression {
			q.Details[i] = detailOf(hubsignals.DetailExpression, "", expression)
		}
	}
	return q
}

// The expression is cut no further than the room asks: what says which metric is read is kept while it can be.
func TestAnExpressionIsCutNoFurtherThanItMustBe(t *testing.T) {
	long := strings.Repeat("sum(x) + ", 100) + "the_metric_name"
	_, message, fits := configQuestionText(withExpression(fullPreviewQuestion(), long))

	require.True(t, fits)
	lines := strings.Count(message, "\n") + 1
	assert.LessOrEqual(t, lines, maxQuestionLines-spareQuestionLines)
	assert.GreaterOrEqual(t, lines, maxQuestionLines-spareQuestionLines-1, "the room is used")
}

// fiveParams is the query of a resource as a recipe of five params has it.
func fiveParams() hubsignals.ConfigQuestion {
	q := podPreview(eksCluster, eksCluster, "Production metrics, us-east-1 (platform)")
	q.Settings = []hubsignals.QuestionSetting{
		{Name: "url", Value: "https://prometheus-prod-13-prod-us-east-0.grafana.net", URL: true, URLOrigins: []string{"https://prometheus-prod-13-prod-us-east-0.grafana.net:443"}},
		{Name: "kind", Value: "cloud"}, {Name: "username", Value: "1234567"},
	}
	params := []hubsignals.QuestionDetail{
		detailOf(hubsignals.DetailParam, "cluster", "production-east"),
		detailOf(hubsignals.DetailParam, "namespace", "subject.scope.namespace"),
		detailOf(hubsignals.DetailParam, "pod", "subject.id"),
		detailOf(hubsignals.DetailParam, "container", "subject.scope.container"),
		detailOf(hubsignals.DetailParam, "node", "subject.scope.node"),
	}
	q.Details = slices.DeleteFunc(slices.Clone(q.Details), func(d hubsignals.QuestionDetail) bool { return d.Kind == hubsignals.DetailParam })
	q.Details = slices.Insert(q.Details, 3, params...)
	return q
}

func TestParametersFilledFromTheResourceShareALine(t *testing.T) {
	got := unwrapped(t, fiveParams())

	assert.Contains(t, got, `Parameter "cluster": "production-east"`)
	assert.Contains(t, got, `From the resource: "namespace" = "subject.scope.namespace", "pod" = "subject.id", `+
		`"container" = "subject.scope.container", "node" = "subject.scope.node"`+"\n")
}

func TestALongAuthorityIsShownWhole(t *testing.T) {
	q := podPreview("kind-dev", "kind-dev", "team metrics")
	for i := range q.Details {
		if q.Details[i].Name == "authority" {
			q.Details[i] = detailOf(hubsignals.DetailSubject, "authority", eksCluster)
		}
	}

	assert.Contains(t, unwrapped(t, q), `"authority": "`+eksCluster+`"`)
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
	said := strings.Index(got, "Other settings may also name an address.")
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
