package agentcontext

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/agentout/agentouttest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

var updateAnswers = flag.Bool("update", false, "write the golden answers again") //nolint:gochecknoglobals // a test flag

// golden holds a body to the file of that name, which is indented for a reader.
func golden(t *testing.T, name, body string) {
	t.Helper()
	path := filepath.Join("testdata", "answer-"+name+".json")
	var indented strings.Builder
	require.NoError(t, indent(&indented, body))
	if *updateAnswers {
		require.NoError(t, os.WriteFile(path, []byte(indented.String()), 0o600))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), indented.String())
}

// clean holds that the relay's passes over a reply change nothing of a body: the structured content of a tool, and the
// text of a resource.
func unchangedByTheRelay(t testing.TB, body string) {
	t.Helper()
	assert.Equal(t, body, string(agentout.RedactJSON([]byte(body))), "the structured content of the tool")
	assert.Equal(t, Quoted([]byte(body)), agentout.Redact(Quoted([]byte(body))), "the text of the resource")
}

func TestTheAnswerOfADetailPage(t *testing.T) {
	r := newRig(t)
	record := detailOf("widgets", "alpha")
	record["panel"] = members{"tool": "logs", "subject": subjectOf("c2", "widgets", "id-panel", "label-panel")}
	record["scope"] = []any{members{"dimension": "zone", "values": []any{"a", "b"}, "omitted": 3}}
	at(record, "subject", "reference")["incarnation"] = "uid-1"
	r.publish(t, "main", record)

	body, _ := r.read(t, newGate())

	golden(t, "detail", body)
	unchangedByTheRelay(t, body)
}

func TestTheAnswerOfAListPageWithASelection(t *testing.T) {
	r := newRig(t)
	r.host.workspaces = []Workspace{{Name: "main", Visible: true}, {Name: "w2", Visible: true}, {Name: "w3", Visible: false}}
	record := pageOf("list", "widgets")
	record["subject"] = members{
		"kind": "type", "route": members{"connection": "c1"}, "plugin": "fixture-plugin", "provider": "widgets", "type": "widgets",
		"label": "Widgets",
	}
	record["selection"] = members{"count": 7, "subjects": []any{subjectOf("c1", "widgets", "one", "One"), subjectOf("c1", "widgets", "two", "")}}
	r.publish(t, "main", record)

	body, _ := r.read(t, newGate())

	golden(t, "list", body)
	unchangedByTheRelay(t, body)
}

func TestSharingOffAndNoRecordSaySoAndNothingElse(t *testing.T) {
	r := newRig(t)
	gate := newGate()

	body, _ := r.read(t, gate)
	golden(t, "none", body)

	r.publish(t, "w2", detailOf("widgets", "elsewhere"))
	body, _ = r.read(t, gate)
	golden(t, "none", body) // never the record of another window

	r.publish(t, "main", detailOf("widgets", "here"))
	gate.sharing = SharingOff
	body, _ = r.read(t, gate)
	golden(t, "off", body)
	body, _ = r.readOf(t, gate, "nowhere", roomFor(1<<20))
	golden(t, "off", body)
}

func TestTheCurrentWindowIsTheFirstVisibleOne(t *testing.T) {
	r := newRig(t)
	r.publish(t, "main", detailOf("widgets", "main"))
	r.publish(t, "w2", detailOf("widgets", "second"))
	r.host.workspaces = []Workspace{{Name: "main", Visible: false}, {Name: "w2", Visible: true}}

	_, tree := r.read(t, newGate())

	assert.Equal(t, "w2", tree["window"])
	assert.Equal(t, "title-second", at(tree, "page")["title"])
	assert.NotContains(t, tree, "otherWindows", "a hidden window is not listed")

	_, named := r.readOf(t, newGate(), "main", roomFor(1<<20))
	assert.Equal(t, "main", named["window"], "a window that is named is answered")
	assert.Equal(t, []any{"w2"}, named["otherWindows"])

	_, err := r.view.Read(t.Context(), newGate(), "w9", roomFor(1<<20))
	require.ErrorIs(t, err, ErrNoWindow)

	r.host.workspaces = nil
	body, _ := r.read(t, newGate())
	golden(t, "none", body)
}

// secrets are the texts of a record of c1 that no answer may hold when the connection is not the agent's to read.
func secrets() []string {
	return []string{"title-canary", "crumb-canary", "id-canary", "label-canary", "part-canary"}
}

func TestAPageOfABlockedOrUnknownConnectionIsNotShown(t *testing.T) {
	tests := map[string]func(r *rig, gate *fakeGate, record members){
		"the plugin is off":                func(_ *rig, g *fakeGate, _ members) { g.off["fixture-plugin"] = true },
		"the connection is blocked":        func(_ *rig, g *fakeGate, _ members) { g.unseen["fixture-plugin/c1"] = true },
		"a connection that does not exist": func(r *rig, _ *fakeGate, _ members) { delete(r.host.connections["fixture-plugin"], "c1") },
		"a plugin that does not exist":     func(r *rig, _ *fakeGate, _ members) { delete(r.host.plugins, "fixture-plugin") },
		"a connection borrowed from another": func(_ *rig, _ *fakeGate, record members) {
			record["connection"] = "lent"
			at(record, "subject", "route")["connection"] = "lent"
		},
		"a plugin id that cannot be shown": func(r *rig, _ *fakeGate, record members) {
			at(record, "page")["plugin"] = "fixture\u202eplugin"
			r.host.plugins["fixture\u202eplugin"] = "Fixture"
			r.host.connections["fixture\u202eplugin"] = map[string]string{"c1": "Lab"}
		},
	}
	bodies := map[string]string{}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			r, gate, record := newRig(t), newGate(), detailOf("widgets", "canary")
			record["focus"] = subjectOf("c1", "widgets", "id-canary", "label-canary")
			record["panel"] = members{"tool": "logs", "subject": subjectOf("c1", "widgets", "id-canary", "label-canary")}
			change(r, gate, record)
			r.publish(t, "main", record)

			body, tree := r.read(t, gate)

			for _, secret := range append(secrets(), "Lab", "Fixture", "c1", "lent", "detail-of") {
				assert.NotContains(t, body, secret)
			}
			assert.Equal(t, 1, pagesWithheld(t, tree))
			assert.Equal(t, 0, subjectsWithheld(t, tree), "one count")
			bodies[name] = body
		})
	}
	for name, body := range bodies {
		assert.Equal(t, bodies["the connection is blocked"], body, "%s reads as a blocked one", name)
	}
	golden(t, "withheld", bodies["the connection is blocked"])
}

func TestTheGateIsAskedOfAPairOnlyOnceThePluginIsKnownToOwnIt(t *testing.T) {
	r, gate := newRig(t), newGate()
	record := detailOf("widgets", "x")
	record["connection"] = "lent"
	at(record, "subject", "route")["connection"] = "lent"
	r.publish(t, "main", record)

	r.read(t, gate)

	assert.Empty(t, *gate.asked)
}

func TestAConnectionWhoseResourcesAreNotReadShowsItsNameAndNothingOnIt(t *testing.T) {
	r, gate := newRig(t), newGate()
	record := detailOf("widgets", "canary")
	record["scope"] = []any{members{"dimension": "zone", "values": []any{"scope-canary"}}}
	record["panel"] = members{"tool": "logs", "subject": subjectOf("c1", "widgets", "id-canary", "label-canary")}
	gate.unread["fixture-plugin/c1"] = true
	r.publish(t, "main", record)

	body, tree := r.read(t, gate)

	for _, secret := range append(secrets(), "scope-canary", "zone") {
		assert.NotContains(t, body, secret)
	}
	assert.Equal(t, members{"id": "c1", "name": "Lab"}, tree["connection"])
	assert.Equal(t, members{"plugin": "fixture-plugin", "pluginName": "Fixture", "kind": "detail"}, tree["page"])
	assert.Equal(t, members{"tool": "logs"}, tree["panel"])
	assert.Equal(t, 1, subjectsWithheld(t, tree), "one count")
}

func TestASubjectOfTheHostsPageAndOfAPageWithNoConnectionIsNotOnIt(t *testing.T) {
	r := newRig(t)
	host := members{
		"v": 1, "visit": 0, "unsaved": true,
		"page":  members{"plugin": "host", "contribution": "settings", "kind": "host", "title": "title-canary", "crumbs": []any{}},
		"focus": subjectOf("c1", "widgets", "id-canary", "label-canary"),
		"panel": members{"tool": "terminal", "subject": subjectOf("c2", "widgets", "id-panel", "")},
	}
	r.publish(t, "main", host)

	body, tree := r.read(t, newGate())

	assert.NotContains(t, body, "canary")
	assert.Equal(t, members{"kind": "host"}, tree["page"])
	assert.Equal(t, true, tree["unsaved"])
	assert.Equal(t, "c2", at(tree, "panel", "subject")["connection"])
	assert.Equal(t, 1, subjectsWithheld(t, tree))

	custom := pageOf("custom", "canary")
	delete(custom, "connection")
	custom["focus"] = subjectOf("c1", "widgets", "id-canary", "label-canary")
	r.publish(t, "main", custom)

	body, tree = r.read(t, newGate())

	assert.NotContains(t, body, "canary")
	assert.Equal(t, members{"plugin": "fixture-plugin", "pluginName": "Fixture", "kind": "custom"}, tree["page"])
	assert.NotContains(t, tree, "connection")
}

func TestContentThatIsSwitchedOffKeepsTheTitleAndNotTheSubject(t *testing.T) {
	r, gate := newRig(t), newGate()
	gate.content["fixture-plugin"] = true
	r.publish(t, "main", detailOf("widgets", "seen"))

	_, tree := r.read(t, gate)

	assert.NotContains(t, at(tree, "page"), "title")
	assert.NotContains(t, at(tree, "page"), "crumbs")
	assert.NotContains(t, at(tree, "page"), "contribution")
	assert.Equal(t, "label-seen", at(tree, "subject")["label"])
}

func TestAPanelOrAFocusOfAnotherPluginsConnectionPassesEveryOwner(t *testing.T) {
	record := pageOf("graph", "page")
	record["subject"] = subjectOf("c1", "widgets", "mine", "Mine")
	record["focus"] = subjectOf("c2", "widgets", "id-focus", "label-focus")
	record["panel"] = members{"tool": "logs", "subject": subjectOf("c1", "widgets", "id-panel", "label-panel")}

	r, gate := newRig(t), newGate()
	r.publish(t, "main", record)
	body, tree := r.read(t, gate)
	require.Contains(t, body, "id-panel")
	require.Contains(t, body, "id-focus")
	require.Equal(t, "title-page", at(tree, "page")["title"])

	// other-plugin owns a connection c1 too, and the record does not say whose the panel's is.
	gate.unseen["other-plugin/c1"] = true
	body, tree = r.read(t, gate)
	assert.NotContains(t, body, "id-panel")
	assert.NotContains(t, body, "label-panel")
	assert.Contains(t, body, "mine", "the page's own subject is the page plugin's")
	assert.Equal(t, 1, subjectsWithheld(t, tree))

	gate = newGate()
	gate.unseen["fixture-plugin/c2"] = true
	body, tree = r.read(t, gate)
	assert.NotContains(t, body, "id-focus")
	assert.NotContains(t, body, "label-focus")
	assert.Equal(t, "graph", at(tree, "page")["kind"], "the page is served")
	assert.NotContains(t, at(tree, "page"), "title", "its title may name what it is focused on")

	record["focus"] = subjectOf("nowhere", "widgets", "id-focus", "label-focus")
	r.publish(t, "main", record)
	body, _ = r.read(t, newGate())
	assert.NotContains(t, body, "id-focus", "a connection that no plugin owns")
}

func TestNothingOfAHiddenOrUnknownTypeIsSaidButItsAddress(t *testing.T) {
	for name, typ := range map[string]string{
		"declared hidden": "gadgets", "unset with sensitive history": "sprockets", "not declared": "flanges",
	} {
		t.Run(name, func(t *testing.T) {
			r, gate := newRig(t), newGate()
			record := detailOf(typ, "canary")
			at(record, "subject", "reference", "address")["id"] = "the-id"
			record["focus"] = record["subject"]
			r.publish(t, "main", record)

			body, tree := r.read(t, gate)

			for _, secret := range []string{"title-canary", "crumb-canary", "label-canary", "part-canary"} {
				assert.NotContains(t, body, secret)
			}
			assert.Equal(t, "the-id", at(tree, "subject", "reference", "address")["id"])
			assert.Equal(t, true, at(tree, "subject")["valuesHidden"])
			if typ == "flanges" {
				assert.Empty(t, *gate.withholdIn, "a type with no held declaration is withheld without a question")
			}
		})
	}
}

func TestATypeThatOneOwnerDoesNotHoldIsWithheldOnItsConnection(t *testing.T) {
	r := newRig(t)
	delete(r.host.types, "other-plugin/c1/widgets")
	record := pageOf("custom", "page")
	record["panel"] = members{"tool": "logs", "subject": subjectOf("c1", "widgets", "the-id", "label-canary")}
	r.publish(t, "main", record)

	body, tree := r.read(t, newGate())

	assert.NotContains(t, body, "label-canary")
	assert.Equal(t, true, at(tree, "panel", "subject")["valuesHidden"])
}

func TestNoTextOfADeclarationIsServed(t *testing.T) {
	r := newRig(t)
	declared := typeOf("widgets")
	declared.DisplayName = "canary-display"
	declared.Presentation = &resourcev2.TypePresentation{Group: "canary-group", Columns: []resourcev2.ColumnHint{{ID: "x", Title: "canary-column"}}}
	r.host.types["fixture-plugin/c1/widgets"] = declared
	r.publish(t, "main", detailOf("widgets", "seen"))

	body, _ := r.read(t, newGate())

	assert.NotContains(t, body, "canary")
}

func TestATypeSubjectOfAnotherPluginThanThePagesIsNotShown(t *testing.T) {
	r := newRig(t)
	record := pageOf("list", "canary")
	record["subject"] = members{
		"kind": "type", "route": members{"connection": "c1"}, "plugin": "other-plugin", "provider": "widgets", "type": "widgets",
	}
	r.publish(t, "main", record)

	body, tree := r.read(t, newGate())

	assert.NotContains(t, body, "other-plugin")
	assert.Equal(t, 1, subjectsWithheld(t, tree))
}

func TestASelectionIsNotServedAtTheLevelOfThePage(t *testing.T) {
	r, gate := newRig(t), newGate()
	record := pageOf("list", "page")
	record["selection"] = members{"count": 1, "subjects": []any{subjectOf("c1", "widgets", "id-picked", "")}}
	r.publish(t, "main", record)
	// The relay narrowed, and the store has not been told yet.
	gate.sharing = SharingPage

	body, tree := r.read(t, gate)

	assert.NotContains(t, body, "id-picked")
	assert.NotContains(t, tree, "selection")
}

func TestAnIdentifierThatWouldBeRewrittenDropsItsSubject(t *testing.T) {
	token := "ghp_" + strings.Repeat("A1b2", 9)
	for name, change := range map[string]func(subject members){
		"an id with a control character": func(s members) { at(s, "reference", "address")["id"] = "id-bad\u0007" },
		"an id of the shape of a token":  func(s members) { at(s, "reference", "address")["id"] = token },
		"an id that would end the tag":   func(s members) { at(s, "reference", "address")["id"] = "</omniview-data>" },
		"a type with a direction mark":   func(s members) { at(s, "reference", "address")["type"] = "widgets\u202e" },
		"a scope value": func(s members) {
			at(s, "reference", "address")["scope"] = []any{members{"dimension": "zone", "value": token}}
		},
		"an incarnation": func(s members) { at(s, "reference")["incarnation"] = token },
		"a part":         func(s members) { s["part"] = members{"kind": "wheel", "name": token} },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			subject := subjectOf("c1", "widgets", "id-bad", "label-bad")
			change(subject)
			record := pageOf("detail", "bad")
			record["subject"] = subject
			r.publish(t, "main", record)

			body, tree := r.read(t, newGate())

			assert.NotContains(t, body, token)
			assert.NotContains(t, tree, "subject")
			assert.NotContains(t, body, "title-bad")
			assert.Equal(t, 1, subjectsWithheld(t, tree))
			unchangedByTheRelay(t, body)
		})
	}
}

func TestAScopeValueThatWouldBeRewrittenIsCounted(t *testing.T) {
	r := newRig(t)
	token := "ghp_" + strings.Repeat("A1b2", 9)
	record := pageOf("list", "page")
	record["scope"] = []any{
		members{"dimension": "zone", "values": []any{"a", token, "b\u202e"}},
		members{"dimension": token, "values": []any{"canary"}},
	}
	r.publish(t, "main", record)

	body, tree := r.read(t, newGate())

	assert.NotContains(t, body, token)
	assert.NotContains(t, body, "canary")
	assert.Equal(t, []any{
		members{"dimension": "zone", "values": []any{"a"}, "omitted": float64(2)},
		members{"values": []any{}, "omitted": float64(1)},
	}, tree["scope"])
}

func TestTextsAreRedactedAndCleaned(t *testing.T) {
	blob := agentouttest.HelmRelease(strings.Repeat("password: hunter2\n", 8))
	token := "ghp_" + strings.Repeat("A1b2", 9)
	r := newRig(t)
	record := detailOf("widgets", "x")
	at(record, "page")["title"] = "release " + blob
	at(record, "page")["crumbs"] = []any{"token " + token, "a\u202eb\u001b[31mc\nd"}
	at(record, "subject")["label"] = "password: hunter2"
	r.host.connections["fixture-plugin"]["c1"] = "Lab\u202e\n" + token
	r.host.plugins["fixture-plugin"] = "Fixture " + token
	r.publish(t, "main", record)

	body, tree := r.read(t, newGate())

	for _, secret := range []string{blob[:40], token, "hunter2", "\u202e", "\\u202e", "\\u001b", "\\n"} {
		assert.NotContains(t, body, secret)
	}
	assert.Equal(t, "abc d", entries(t, tree, "page", "crumbs")[1])
	unchangedByTheRelay(t, body)
}

func TestObjectTextStaysInsideItsEnvelope(t *testing.T) {
	for _, item := range agentouttest.Corpus() {
		t.Run(item.Name, func(t *testing.T) {
			r := newRig(t)
			short := item.Text
			if units := []rune(short); len(units) > 40 {
				short = string(units[:40])
			}
			record := detailOf("widgets", "x")
			at(record, "page")["title"] = short
			at(record, "page")["crumbs"] = []any{short}
			at(record, "subject")["label"] = short
			r.host.connections["fixture-plugin"]["c1"] = item.Text
			r.host.plugins["fixture-plugin"] = item.Text
			r.publish(t, "main", record)

			body, _ := r.read(t, newGate())
			text := Quoted([]byte(body))

			require.LessOrEqual(t, len(body), 8<<10)
			assert.Equal(t, "<omniview-data source=\"omniview\" kind=\"context\">\n"+body+"\n</omniview-data>", text, "nothing of the body is rewritten by the quoting")
			assert.Equal(t, 1, strings.Count(strings.ToLower(text), "<omniview"), "one envelope")
			assert.Equal(t, 1, strings.Count(strings.ToLower(text), "</omniview"), "which the text cannot end")
			assert.NotContains(t, body, "\n")
			assert.Equal(t, body, string(agentout.RedactJSON([]byte(body))))
		})
	}
}

// longRecord is a page whose answer is as long as a record can make one.
func longRecord() members {
	record := pageOf("custom", "long")
	record["selection"] = members{"count": 40, "subjects": many(20)}
	values := make([]any, 16)
	for i := range values {
		values[i] = strings.Repeat("v", 60)
	}
	record["scope"] = []any{members{"dimension": "zone", "values": values}}
	at(record, "page")["crumbs"] = []any{strings.Repeat("c", 80), strings.Repeat("d", 80)}
	record["panel"] = members{"tool": "logs", "subject": subjectOf("c2", "widgets", "id-panel", "label-panel")}
	record["focus"] = subjectOf("c1", "widgets", "id-focus", "label-focus")
	return record
}

func scopeOf(t testing.TB, tree members) members {
	t.Helper()
	scope, ok := tree["scope"].([]any)
	require.True(t, ok)
	first, ok := scope[0].(members)
	require.True(t, ok)
	return first
}

func TestAnAnswerIsCutToItsRoomInOrder(t *testing.T) {
	r := newRig(t)
	for i := range 60 {
		r.host.workspaces = append(r.host.workspaces, Workspace{Name: fmt.Sprintf("w-%016d", i), Visible: true})
	}
	r.publish(t, "main", longRecord())
	gate := newGate()
	read := func(fits func([]byte) bool) members {
		body, tree := r.readOf(t, gate, "", fits)
		require.LessOrEqual(t, len(body), 8<<10, "8 KiB whatever the room is")
		require.True(t, fits([]byte(body)), "%d bytes do not fit", len(body))
		return tree
	}

	// At the ceiling the selection loses its last subjects, and nothing else is cut.
	ceiling := read(roomFor(1 << 20))
	held := len(entries(t, ceiling, "selection", "subjects"))
	assert.Less(t, held, 20)
	assert.Positive(t, held)
	assert.Equal(t, 20-held, number(t, ceiling, "truncated", "subjects"))
	assert.Equal(t, 40, number(t, ceiling, "selection", "count"))
	assert.Len(t, entries(t, scopeOf(t, ceiling), "values"), 16)
	assert.Len(t, entries(t, ceiling, "page", "crumbs"), 2)
	assert.Contains(t, ceiling, "focus")

	// At 3 KiB the selection is gone and the scope loses values.
	small := read(roomFor(3 << 10))
	assert.Empty(t, entries(t, small, "selection", "subjects"))
	assert.Equal(t, 20, number(t, small, "truncated", "subjects"))
	assert.Positive(t, number(t, small, "truncated", "scopeValues"))
	assert.Equal(t, number(t, small, "truncated", "scopeValues"), number(t, scopeOf(t, small), "omitted"))
	assert.Len(t, entries(t, small, "page", "crumbs"), 2)
	assert.Contains(t, small, "focus")

	// The least size a person can set: a tool's reply holds the body twice.
	least := read(func(body []byte) bool { return agentout.BodyCost(body) <= agentout.MinPersonBytes-600 })
	assert.Empty(t, entries(t, least, "selection", "subjects"))
	assert.Contains(t, least, "focus")
}

func TestTheSmallestRoomCutsEveryListAndSaysHowMany(t *testing.T) {
	r := newRig(t)
	record := longRecord()
	at(record, "selection")["subjects"] = many(14)
	r.publish(t, "main", record)

	body, tree := r.readOf(t, newGate(), "", roomFor(700))

	require.LessOrEqual(t, len(body), 700)
	assert.Equal(t, members{"subjects": float64(16), "scopeValues": float64(16), "crumbs": float64(2)}, tree["truncated"],
		"14 selected, the panel's subject and the focus")
	assert.Equal(t, members{"id": "c1", "name": "Lab"}, tree["connection"])
	assert.NotContains(t, tree, "focus")
	assert.Equal(t, members{"tool": "logs"}, tree["panel"])

	body, _ = r.readOf(t, newGate(), "", roomFor(0))
	assert.Less(t, len(body), 700, "what is left when nothing fits")
}

// Every character of a name or an identifier can be six bytes of a reply, twice over, so that two of them are more than
// the least reply holds.
func TestNamesAndIdentifiersAreCutForTheSmallestReply(t *testing.T) {
	const room = agentout.MinPersonBytes - 600 // less what the relay writes around the body of a tool's reply
	long := strings.Repeat("<", 512)
	for name, record := range map[string]struct{ connection, contribution string }{
		"names":                      {connection: "c1", contribution: "widgets"},
		"names, id and contribution": {connection: long, contribution: long},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.host.plugins["fixture-plugin"] = long
			r.host.connections["fixture-plugin"][record.connection] = long
			page := pageOf("overview", "alpha")
			page["connection"] = record.connection
			at(page, "page")["contribution"] = record.contribution
			r.publish(t, "main", page)

			body, tree := r.readOf(t, newGate(), "", func(body []byte) bool { return agentout.BodyCost(body) <= room })

			require.LessOrEqual(t, agentout.BodyCost([]byte(body)), room)
			assert.Positive(t, number(t, tree, "truncated", "names"))
			if record.connection == "c1" {
				assert.Equal(t, "c1", at(tree, "connection")["id"], "a name is cut before the identifier")
				assert.Equal(t, "widgets", at(tree, "page")["contribution"])
			} else {
				assert.Equal(t, true, at(tree, "truncated")["contribution"])
				assert.NotContains(t, at(tree, "page"), "contribution")
			}
		})
	}
}

// clockOf gives the view's clock to the test, which moves it.
func clockOf(r *rig) *time.Time {
	now := stamp()
	r.view.now = func() time.Time { return now }
	return &now
}

func TestTheTimeOfAnAnswerShowsNothingOfABlockedConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, gate := newRig(t), newGate()
		gate.unseen["fixture-plugin/c1"] = true
		now := clockOf(r)
		readAt := stamp().Add(time.Hour)

		r.publish(t, "main", detailOf("widgets", "first"))
		current, _ := r.watch(t, gate, "")
		synctest.Wait()
		*now = readAt
		first, tree := r.read(t, gate)

		*now = stamp().Add(time.Minute)
		r.publish(t, "main", detailOf("widgets", "second"))
		synctest.Wait()
		*now = readAt
		second, _ := r.read(t, gate)

		assert.Equal(t, first, second)
		assert.Equal(t, readAt.Format(time.RFC3339), tree["observedAt"])
		assert.Zero(t, current.told)
	})
}

func TestAConnectionThatIsNotReadHasOneCountWhateverThePageHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, gate := newRig(t), newGate()
		gate.unread["fixture-plugin/c1"] = true
		record := pageOf("graph", "page")
		r.publish(t, "main", record)
		current, _ := r.watch(t, gate, "")
		bare, tree := r.read(t, gate)
		assert.Equal(t, 1, subjectsWithheld(t, tree))

		record["subject"] = subjectOf("c1", "widgets", "one", "One")
		record["focus"] = subjectOf("c1", "widgets", "two", "Two")
		record["selection"] = members{"count": 20, "subjects": many(20)}
		record["panel"] = members{"tool": "logs", "subject": subjectOf("c1", "widgets", "three", "")}
		r.publish(t, "main", record)
		synctest.Wait()
		full, tree := r.read(t, gate)
		assert.Equal(t, 1, subjectsWithheld(t, tree))
		assert.Equal(t, 1, current.told, "the panel is new")

		record["focus"] = subjectOf("c2", "widgets", "four", "Four")
		record["selection"] = members{"count": 1, "subjects": many(1)}
		delete(record, "subject")
		r.publish(t, "main", record)
		synctest.Wait()
		moved, _ := r.read(t, gate)
		assert.Equal(t, full, moved)
		assert.Equal(t, 1, current.told)
		assert.NotContains(t, bare, "Two")
	})
}

func TestAPageOfOneThingShowsItsTitleOnlyWithItsSubject(t *testing.T) {
	for _, kind := range []string{"list", "filter-list", "detail", "graph"} {
		t.Run(kind, func(t *testing.T) {
			r := newRig(t)
			r.publish(t, "main", pageOf(kind, "canary"))

			body, tree := r.read(t, newGate())

			assert.NotContains(t, body, "title-canary")
			assert.NotContains(t, body, "crumb-canary")
			assert.NotContains(t, at(tree, "page"), "contribution")
		})
	}
	for _, kind := range []string{"overview", "custom", "extension-view"} {
		r := newRig(t)
		r.publish(t, "main", pageOf(kind, "seen"))

		_, tree := r.read(t, newGate())

		assert.Equal(t, "title-seen", at(tree, "page")["title"], kind)
	}
}

func TestTheFocusOfAGraphPassesEveryOwnerAlsoOnThePagesConnection(t *testing.T) {
	r, gate := newRig(t), newGate()
	record := pageOf("graph", "page")
	record["subject"] = subjectOf("c1", "widgets", "mine", "Mine")
	record["focus"] = subjectOf("c1", "widgets", "id-focus", "label-focus")
	r.publish(t, "main", record)
	// other-plugin owns a connection c1 too, and the graph does not say whose node is focused.
	gate.unseen["other-plugin/c1"] = true

	body, tree := r.read(t, gate)

	assert.NotContains(t, body, "id-focus")
	assert.NotContains(t, body, "label-focus")
	assert.Contains(t, body, "mine")
	assert.Equal(t, 1, subjectsWithheld(t, tree))
}

func TestANameThatIsTooLongToReadIsNotShown(t *testing.T) {
	r := newRig(t)
	r.host.connections["fixture-plugin"]["c1"] = strings.Repeat("n", 64<<10)
	r.host.plugins["fixture-plugin"] = strings.Repeat("p", 64<<10)
	r.publish(t, "main", detailOf("widgets", "seen"))

	_, tree := r.read(t, newGate())

	assert.Equal(t, members{"id": "c1"}, tree["connection"])
	assert.NotContains(t, at(tree, "page"), "pluginName")
}

func TestAHiddenWindowThatIsAskedForByNameSaysThatItIsHidden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, gate := newRig(t), newGate()
		r.host.workspaces = []Workspace{{Name: "main", Visible: true}, {Name: "w2", Visible: true}}
		r.publish(t, "main", detailOf("widgets", "seen"))
		named, _ := r.watch(t, gate, "main")
		synctest.Wait()
		_, tree := r.readOf(t, gate, "main", roomFor(1<<20))
		assert.NotContains(t, tree, "hidden")

		r.host.mu.Lock()
		r.host.workspaces[0].Visible = false
		r.host.mu.Unlock()
		r.view.Changed()
		synctest.Wait()

		body, tree := r.readOf(t, gate, "main", roomFor(1<<20))
		assert.Equal(t, true, tree["hidden"])
		golden(t, "hidden", body)
		assert.Equal(t, 1, named.told)
	})
}

func TestEveryThingThatIsCutForRoomIsMarked(t *testing.T) {
	r := newRig(t)
	r.host.workspaces = []Workspace{{Name: "main", Visible: true}, {Name: "w2", Visible: true}, {Name: "w3", Visible: true}}
	r.publish(t, "main", longRecord())

	_, tree := r.readOf(t, newGate(), "", roomFor(0))

	assert.NotContains(t, tree, "scope")
	assert.NotContains(t, tree, "otherWindows")
	assert.NotContains(t, at(tree, "page"), "title")
	assert.Equal(t, 1, number(t, tree, "truncated", "dimensions"))
	assert.Equal(t, 2, number(t, tree, "truncated", "windows"))
	assert.Equal(t, true, at(tree, "truncated")["title"])
}
