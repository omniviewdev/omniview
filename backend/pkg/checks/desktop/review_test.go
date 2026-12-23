package desktop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// browserPage is the window of a page of a browser, which names itself by a client.
type browserPage struct{ application.Window }

func (browserPage) ClientID() string { return "client" }

// pages lists every page of one connection.
func (r *rig) pages(t *testing.T, filter map[string]any) []desktop.Finding {
	t.Helper()
	var all []desktop.Finding
	for range 1000 {
		answer := r.list(t, filter)
		all = append(all, answer.Findings...)
		if answer.Next == "" {
			return all
		}
		filter["cursor"] = answer.Next
	}
	t.Fatal("the pages do not end")
	return nil
}

func (r *rig) put(connection string, objects ...memports.Object) {
	r.inputs.Put(checks.Connection{ID: connectionID(connection), Provider: plugin}, widgetType, objects...)
	r.settle()
}

// A cursor holds no more of a long key than it needs, so that the service takes back every cursor it makes.
func TestLongKeysAndConnectionIDsArePaged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		long := strings.Repeat("c", 4000)
		r.connect(t, long, 0)
		prefix := strings.Repeat("k", 20_000)
		r.put(long, failed(prefix+"1"), failed(prefix+"2"), failed(prefix+"3"))

		all := r.pages(t, map[string]any{"plugin": plugin, "connection": long, "limit": 1})

		require.Len(t, all, 3)
		assert.Equal(t, prefix+"3", all[2].SubjectKey)
		assert.Len(t, r.list(t, map[string]any{"subjectKey": prefix + "2"}).Findings, 1)
	})
}

// The cursor of a long key is found again when that finding has resolved.
func TestAPageGoesOnAfterItsLastLongKeyResolved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 0)
		prefix := strings.Repeat("k", 20_000)
		r.put("one", failed(prefix+"1"), failed(prefix+"2"), failed(prefix+"3"))
		first := r.list(t, map[string]any{"limit": 2})
		require.Len(t, first.Findings, 2)

		r.inputs.Remove(checks.Connection{ID: connectionID("one"), Provider: plugin}, widgetType, prefix+"2")
		r.settle()
		rest := r.list(t, map[string]any{"limit": 2, "cursor": first.Next})

		require.Len(t, rest.Findings, 1)
		assert.Equal(t, prefix+"3", rest.Findings[0].SubjectKey)
	})
}

func TestTheFindingsOnPartsOfOneSubjectArePaged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		tags := widgetCheck()
		tags.Each = &check.Each{In: "self.facts.tags", As: "g", Key: "g", Part: "tag"}
		tags.When, tags.Evidence = `g != ""`, nil
		require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{tags}}}))
		r.connect(t, "one", 0)
		one := failed("w")
		one.Facts["tags"] = resourcev2.StringsFact([]string{"a", "b", "c"})
		r.put("one", one)

		all := r.pages(t, map[string]any{"limit": 1})

		require.Len(t, all, 3)
		assert.Equal(t, "c", all[2].Part.Name)
	})
}

func TestAPageEndsAtAByteLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 0)
		objects := make([]memports.Object, 100)
		for i := range objects {
			objects[i] = failed(fmt.Sprintf("%s%03d", strings.Repeat("k", 20_000), i))
		}
		r.put("one", objects...)

		first := r.list(t, map[string]any{"limit": 500})

		require.NotEmpty(t, first.Findings)
		require.Less(t, len(first.Findings), 100)
		assert.Len(t, r.pages(t, map[string]any{"limit": 500}), 100)
	})
}

// A window knows the address of what it shows, and not the key the host makes of it.
func TestFindingsAreListedByTheAddressOfTheirSubject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 2)
		detail, err := r.service.Get(t.Context(), request(t, map[string]any{
			"plugin": plugin, "connection": "one", "id": r.list(t, map[string]any{}).Findings[0].ID,
		}))
		require.NoError(t, err)
		address := detail.Subject.Reference.Address

		found := r.list(t, map[string]any{"plugin": plugin, "connection": "one", "address": map[string]any{
			"type": address.Type, "id": address.ID, "scope": address.Scope,
		}}).Findings

		require.Len(t, found, 1)
		assert.Equal(t, detail.Finding.SubjectKey, found[0].SubjectKey)
		_, err = r.service.List(t.Context(), `{"address":{"type":"widget","id":"w00000"}}`)
		require.Error(t, err, "an address is of a connection")
	})
}

func TestTheChecksAreListedWithOneReadOfTheSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		other := widgetCheck()
		other.ID, other.Target.Provider = plugin+"/elsewhere", "another"
		require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{widgetCheck(), other}}}))
		r.connect(t, "one", 0)

		answer, err := r.service.ListChecks(t.Context(), `{"plugin":"demo","connection":"one"}`)

		require.NoError(t, err)
		require.Len(t, answer.Checks, 2)
		assert.Equal(t, 1, r.host.reads)
		assert.Equal(t, []string{"provider"}, answer.Checks[0].Refusals)
		assert.Empty(t, answer.Checks[1].Refusals)
	})
}

// A value a person set that the check no longer takes leaves it not running, and it says so.
func TestACheckWhoseStoredValueNoLongerFitsSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 0)
		r.host.params = map[string]json.RawMessage{"gone": json.RawMessage(`1`)}

		answer, err := r.service.ListChecks(t.Context(), `{"plugin":"demo","connection":"one"}`)

		require.NoError(t, err)
		assert.Equal(t, []string{"params"}, answer.Checks[0].Refusals)
	})
}

func TestAResolvedFindingSaysWhy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 2)
		cleared := failed("w00000")
		cleared.Facts["status"] = resourcev2.StringFact("ok")
		r.put("one", cleared)
		r.inputs.Remove(checks.Connection{ID: connectionID("one"), Provider: plugin}, widgetType, "w00001")
		r.settle()

		resolved := r.list(t, map[string]any{"state": "resolved"}).Findings

		require.Len(t, resolved, 2)
		why := map[string]string{}
		for _, f := range resolved {
			why[f.SubjectKey] = f.Resolution
			detail, err := r.service.Get(t.Context(), request(t, map[string]any{"plugin": plugin, "connection": "one", "id": f.ID}))
			require.NoError(t, err)
			assert.Equal(t, "resolved", detail.Finding.State)
			assert.NotNil(t, detail.Finding.ResolvedAt)
		}
		assert.Equal(t, map[string]string{"w00000": "cleared", "w00001": "subject-gone"}, why)
	})
}

// A page of a browser is what the audit gateway lets through: it is told no value a person set and no count of findings.
func TestABrowserPageIsToldNoParamsAndNoFiredCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		r.host.params = map[string]json.RawMessage{"gone": json.RawMessage(`"canary"`)}
		r.host.coverage = resource.CheckConnectionCoverage{
			Off: false, Unread: "", Types: nil, Skipped: nil, Sources: nil, Engine: r.engine.Coverage(connectionID("one")),
		}
		page := context.WithValue(t.Context(), application.WindowKey, application.Window(browserPage{}))
		const of = `{"plugin":"demo","connection":"one"}`

		listed, err := r.service.ListChecks(page, of)
		require.NoError(t, err)
		covered, err := r.service.Coverage(page, of)
		require.NoError(t, err)
		local, err := r.service.Coverage(t.Context(), of)
		require.NoError(t, err)

		assert.NotContains(t, request(t, listed), "canary")
		require.NotEmpty(t, covered.Rows)
		assert.NotContains(t, request(t, covered), `"fired"`)
		assert.NotContains(t, request(t, covered), `"evaluated"`)
		require.NotEmpty(t, local.Rows)
		assert.EqualValues(t, 1, local.Rows[0].Fired)
	})
}

func TestOnlyTheConnectionsStillServedAreListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		r.connect(t, "two", 1)
		r.host.mu.Lock()
		r.host.watched = r.host.watched[:1]
		r.host.mu.Unlock()

		all := r.list(t, map[string]any{}).Findings

		require.Len(t, all, 1)
		assert.Equal(t, "one", all[0].Connection)
	})
}
