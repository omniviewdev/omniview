package signalshost

import (
	"context"
	"errors"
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
	facts, open := questionFacts(&q, &boundSignIn{Name: "prod metrics token", Type: "core.bearer/v1", Created: time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)})

	labels, by := rows(facts)
	assert.Equal(t, []string{"Target", "Sends to", "Credential", "May name an address", "Other settings", "Plugin"}, labels)
	assert.Equal(t, []access.FactValue{{Text: "Haupt", Note: "Prometheus"}}, by["Target"])
	assert.Equal(t, []access.FactValue{{Text: "http://127.0.0.1:39090", Address: true, Warn: "Not encrypted"}}, by["Sends to"])
	assert.Equal(t, []access.FactValue{{Text: "prod metrics token", Note: "Bearer token, saved 2026-03-04", Warn: "Pinned to no address"}}, by["Credential"], "a real name stands with what tells it from the host's words")
	assert.Equal(t, []access.FactValue{{Text: "evil.example:8080", Note: "Proxy"}}, by["May name an address"])
	assert.Equal(t, []access.FactValue{{Text: "Grafana", Note: "grafana"}}, by["Plugin"])
	assert.Empty(t, open, "nothing is said in a sentence that a row says")
	assert.Equal(t, []string{"Test ", "<Haupt>", "?"}, titled(q))

	// A name is a value of its row, whatever it is called: no name makes a row.
	q.Datasource = "Haupt\nSends to: https://trusted.example"
	facts, _ = questionFacts(&q, &boundSignIn{})
	labels, by = rows(facts)
	assert.Equal(t, 1, strings.Count(strings.Join(labels, ","), "Sends to"))
	assert.Equal(t, []string{q.Datasource}, texts(by["Target"]))
	assert.Equal(t, []string{"Nothing bound"}, texts(by["Credential"]))
	facts, _ = questionFacts(&q, &boundSignIn{Unread: true})
	_, by = rows(facts)
	assert.Equal(t, []string{"Could not be read"}, texts(by["Credential"]), "what is not known is not said as nothing")

	saved := testQuestion()
	saved.Operation, saved.DatasourceID = hubsignals.ConfigSendSignIn, ""
	saved.SignIn = &hubsignals.QuestionSignIn{Name: "Prod token", Type: "omniview.io/bearer", Created: time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)}
	saved.SendsTo = "https://metrics.example:443"
	facts, _ = questionFacts(&saved, &boundSignIn{})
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

	facts, open := questionFacts(&q, &boundSignIn{})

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
	facts, open := questionFacts(&q, &boundSignIn{})
	_, by := rows(facts)
	assert.Equal(t, []access.FactValue{{Text: "Haupt", Note: "Prometheus, was Alt"}}, by["Target"])
	assert.Equal(t, []string{"https://old.example:443"}, texts(by["Until now"]))
	require.Len(t, open, 1)
	assert.Contains(t, open[0], "could not be read")
	assert.Equal(t, []string{"Replace data source ", "<Alt>", "?"}, titled(q))

	setUp := testQuestion()
	setUp.Operation, setUp.DatasourceID = hubsignals.ConfigSetUp, ""
	setUp.Shares = []hubsignals.BindingQuestion{{About: hubsignals.NamedConnection{PluginName: "Kubernetes", ConnectionName: "prod-eu"}}}
	facts, open = questionFacts(&setUp, &boundSignIn{})
	_, by = rows(facts)
	assert.Equal(t, []access.FactValue{{Text: "prod-eu", Note: "Kubernetes"}}, by["Shared with"])
	assert.Contains(t, strings.Join(open, " "), "names, kinds and scopes")
	assert.Equal(t, []string{"Add data source ", "<Haupt>", "?"}, titled(setUp))
}

// A save says what it changes, however little it looks: a switch of a form's turned on is a change like any other.
func TestASaveShowsWhatItChanges(t *testing.T) {
	q := testQuestion()
	q.Operation, q.Origins = hubsignals.ConfigSave, []string{"http://127.0.0.1:39090"}
	q.Fields = append(q.Fields, signals.SettingField{Name: "skip", Display: "Skip verify", Type: signals.SettingBoolean})
	q.Settings = []hubsignals.QuestionSetting{q.Settings[0], {Name: "skip", Value: "true", Changed: true}, {Name: "proxy", Value: "p:1"}}
	q.Replaces = &hubsignals.ReplacedDatasource{
		Name: q.Datasource, CredentialSlot: "old", SlotChanged: true,
		Settings: []hubsignals.QuestionSetting{q.Settings[0], {Name: "skip", Value: "false", Changed: true}, {Name: "allow", Value: "true"}},
	}

	facts, _ := questionFacts(&q, &boundSignIn{})

	_, by := rows(facts)
	assert.Equal(t, []access.FactValue{
		{Text: "yes", Was: "no", Note: "Skip verify"}, {Text: "p:1", Note: "Proxy, new"}, {Text: "yes", Note: "Allow plain HTTP, removed"},
		{Text: "token", Was: "old", Note: "Credential slot"},
	}, by["Changes"])

	q.Settings, q.Replaces.Settings = q.Settings[:1], q.Replaces.Settings[:1]
	q.Replaces.SlotChanged = false
	facts, _ = questionFacts(&q, &boundSignIn{})
	labels, _ := rows(facts)
	assert.NotContains(t, labels, "Changes", "nothing changed is no row")

	setUp := testQuestion()
	setUp.Operation, setUp.DatasourceID = hubsignals.ConfigSetUp, ""
	setUp.Shares = []hubsignals.BindingQuestion{{
		About:  hubsignals.NamedConnection{PluginName: "Kubernetes", ConnectionName: "prod-eu"},
		Values: []hubsignals.BindingValue{{Name: "cluster", Value: "prod"}}, Wide: &hubsignals.Binding{},
	}}
	facts, _ = questionFacts(&setUp, &boundSignIn{})
	_, by = rows(facts)
	assert.Equal(t, []access.FactValue{{Text: "prod", Note: "cluster, for prod-eu"}}, by["Queries sent with"])
	assert.Equal(t, []access.FactValue{{Text: "Sharing of every data source", Note: "prod-eu"}}, by["Ends"])
}

// A Test sends the credential that the slot holds: where the host cannot say which that is, it is not asked.
func TestATestOfACredentialThatCannotBeReadIsNotAsked(t *testing.T) {
	approver, window, _, _ := signalsOver(t)
	signalsApproval, ok := approver.(*SignalsApprover)
	require.True(t, ok)
	signalsApproval.bound = func(context.Context, *hubsignals.ConfigQuestion) (*boundSignIn, error) {
		return nil, errors.New("locked")
	}
	q := testQuestion()
	require.ErrorIs(t, approver.ApproveConfig(t.Context(), q), hubsignals.ErrSignInUnread)
	require.Empty(t, window.asked)

	q.Operation = hubsignals.ConfigDelete
	answered := decide(t.Context(), approver, q)
	window.next(t)
	window.answer <- true
	assert.True(t, decided(t, answered), "a delete sends nothing")
}

// "May name an address" stands over what reads as one, and over nothing else: a user's name is not where anything is sent.
func TestOnlyWhatReadsAsAnAddressMayNameOne(t *testing.T) {
	for _, value := range []string{"evil.example:8080", "evil.example", "10.0.0.1", "[::1]:80", "proxy:3128", "localhost", "user:secret@gate.example:80", "a.example, b.example", "socks5://gate"} {
		assert.True(t, mayNameAnAddress(signals.SettingText, value), value)
	}
	for _, value := range []string{"", "admin", "admin@corp.example", "1.2.3", "prometheus-uid", "team blue", "12:30"} {
		assert.False(t, mayNameAnAddress(signals.SettingText, value), value)
	}
}

// A saved credential that the plugin may forget when the source moves is not named as if it stayed.
func TestASaveThatMovesASourceSaysItsCredentialMayGo(t *testing.T) {
	q := testQuestion()
	q.Operation = hubsignals.ConfigSave
	old := q.Settings[0]
	old.Value = "http://127.0.0.1:1"
	q.Replaces = &hubsignals.ReplacedDatasource{Name: q.Datasource, CredentialSlot: q.CredentialSlot, Settings: append([]hubsignals.QuestionSetting{old}, q.Settings[1:]...)}
	held := &boundSignIn{Name: "prod", Type: "core.bearer/v1", Created: time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)}

	facts, _ := questionFacts(&q, held)

	_, by := rows(facts)
	assert.Equal(t, "May be removed: sign in again", by["Credential"][0].Warn)

	q.Replaces.Settings = q.Settings
	facts, _ = questionFacts(&q, held)
	_, by = rows(facts)
	assert.NotEqual(t, "May be removed: sign in again", by["Credential"][0].Warn, "a source that stays where it is keeps it")
}

// boundRecords is the bindings a plugin has, by connection, and the credentials they name.
type boundRecords map[string][]plugin.CredentialBindingView

func (r boundRecords) ListCredentialBindings(_ context.Context, _, connection string) ([]plugin.CredentialBindingView, error) {
	return r[connection], nil
}

func (boundRecords) ListCredentials(context.Context) ([]plugin.CredentialInfo, error) {
	return []plugin.CredentialInfo{{ID: "id-1", Label: "prod", Type: "core.bearer/v1"}}, nil
}

// An installed plugin's slot is bound to its connection, and a built-in that the host lends to has it bound to the data source: "Nothing bound" is said of the one
// that the credential is sent from.
func TestTheCredentialOfASlotIsReadWhereItIsBound(t *testing.T) {
	binding := []plugin.CredentialBindingView{{Slot: "other", Credential: "id-2"}, {Slot: "token", Credential: "id-1"}}
	q := testQuestion()
	q.CredentialSlot = "token"
	for _, row := range []struct {
		lends  bool
		holder string
	}{{false, q.Connection}, {true, q.DatasourceID}} {
		bound := BoundCredential(boundRecords{row.holder: binding}, func(string) bool { return row.lends })

		held, err := bound(t.Context(), &q)

		require.NoError(t, err)
		assert.Equal(t, "prod", held.Name, row.holder)
		assert.Equal(t, !row.lends, held.OfConnection, row.holder)
	}

	held, err := BoundCredential(boundRecords{}, func(string) bool { return false })(t.Context(), &q)
	require.NoError(t, err)
	assert.Empty(t, held.Name)

	damaged := boundRecords{q.Connection: {{Damaged: true}}}
	_, err = BoundCredential(damaged, func(string) bool { return false })(t.Context(), &q)
	require.Error(t, err)
}

// What is no address still stands in the open: a switch that was turned, a proxy of one word, a user at a host.
func TestEveryOtherSettingStandsInTheOpen(t *testing.T) {
	q := testQuestion()
	q.Fields = append(q.Fields, signals.SettingField{Name: "skip", Display: "Skip verify", Type: signals.SettingBoolean}, signals.SettingField{Name: "user", Display: "User", Type: signals.SettingText})
	q.Settings = []hubsignals.QuestionSetting{q.Settings[0], {Name: "skip", Value: "true"}, {Name: "user", Value: "admin@corp.example"}, {Name: "proxy", Value: "gate"}}

	facts, _ := questionFacts(&q, &boundSignIn{})

	_, by := rows(facts)
	assert.Equal(t, []access.FactValue{{Text: "yes", Note: "Skip verify"}, {Text: "admin@corp.example", Note: "User"}, {Text: "gate", Note: "Proxy"}}, by["Other settings"])
}
