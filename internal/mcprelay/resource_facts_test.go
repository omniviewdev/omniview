package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func derivedJSON(t *testing.T, facts *derived.EntityFacts) string {
	t.Helper()
	data, err := json.Marshal(facts)
	require.NoError(t, err)
	return string(data)
}

func recordOf(t *testing.T, value any) ResourceRecord {
	t.Helper()
	record, ok := value.(ResourceRecord)
	require.True(t, ok, "a read answered %T, not a record", value)
	return record
}

func collectionOf(t *testing.T, value any) ResourceCollection {
	t.Helper()
	collection, ok := value.(ResourceCollection)
	require.True(t, ok, "a list answered %T, not a collection", value)
	return collection
}

func tierFacts(values map[string]string) *resourcev2.DerivedFacts {
	facts := map[string]resourcev2.FactValue{}
	for name, value := range values {
		facts[name] = resourcev2.StringFact(value)
	}
	return &resourcev2.DerivedFacts{Facts: facts}
}

// MCP reads describe their records from the derived store: the plugin's facts
// reach the agent only as the host's summary, never as raw record content.
func TestResourceReadsCarryDerivedFactsAndIdentity(t *testing.T) {
	ctrl, source := generatedController(t)
	source.gets = true
	source.alternateRepresentation = "summary"
	source.facts = tierFacts(map[string]string{"tier": "gold"})
	engine := derived.NewEngine(derived.Options{})
	engine.Start()
	t.Cleanup(engine.Stop)
	tools := laneTools(t, ctrl, ResourceReaders{Facts: engine})
	get := findGenerated(t, tools, "route-a", "resource.Get")
	list := findGenerated(t, tools, "route-a", "resource.Enumerate")
	provider := get.Resource.Target.Provider
	rule := func(id, when, identity string) string {
		return fmt.Sprintf(`{"id":%q,"target":{"provider":%q,"type":"opaque/items"},"when":[%s],"style":{"identity":%q}}`, id, provider, when, identity)
	}
	engine.ApplySettings(`{"version":2,"revision":1,"rules":[`+
		rule("user/gold", `{"field":"tier","op":"eq","value":"gold"}`, "gold")+","+
		rule("user/first", `{"field":"name","op":"eq","value":"0"}`, "first")+`]}`, false)

	value, err := laneCall(t, ctrl, get, map[string]any{"reference": laneReference(get, "opaque/items")})
	require.NoError(t, err)
	record := recordOf(t, value)
	require.JSONEq(t, `{"facts":{"name":"item","tier":"gold","type":"opaque/items"},"identity":"gold"}`, derivedJSON(t, record.Derived))
	encoded, err := json.Marshal(record)
	require.NoError(t, err)
	var wire map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &wire))
	require.Contains(t, wire, "record", "the host record's own members stay at the top level")
	require.Contains(t, wire, "derived")
	require.NotContains(t, string(wire["record"]), `"derived"`, "the plugin's raw facts are not record content")

	// Plugin facts the type does not declare are not read.
	source.facts = tierFacts(map[string]string{"tier": "gold", "secret": "x"})
	value, err = laneCall(t, ctrl, get, map[string]any{"reference": laneReference(get, "opaque/items")})
	require.NoError(t, err)
	require.JSONEq(t, `{"facts":{"name":"item","type":"opaque/items"}}`, derivedJSON(t, recordOf(t, value).Derived))

	source.facts = tierFacts(map[string]string{"tier": "silver"})
	value, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, list, json.RawMessage(`{"limit":2}`))
	require.NoError(t, err)
	page := collectionOf(t, value)
	require.Len(t, page.Records, 2)
	require.JSONEq(t, `{"facts":{"name":"0","tier":"silver","type":"opaque/items"},"identity":"first"}`, derivedJSON(t, page.Records[0].Derived))
	require.Empty(t, page.Records[1].Derived.Identity)
	encoded, err = json.Marshal(page)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), `"derived":{"facts":{"tier"`, "no record carries the plugin's raw facts")
	pages := source.pages

	// A record a window holds reads with the facts the store holds.
	held := page.Records[1]
	facts, err := derived.NewFactSet(tierFacts(map[string]string{"tier": "gold"}), nil)
	require.NoError(t, err)
	holder := engine.NewHolder("window")
	tx := holder.Begin()
	tx.Upsert(derived.Observed{
		Key: held.AddressKey, Reference: &held.Record.Reference, Representation: held.Record.Representation, Route: held.Route,
		Complete: true, Name: "1", Labels: nil, HasLabels: false, Facts: facts,
	})
	tx.Commit()
	require.Eventually(t, func() bool {
		known, ok := engine.Facts(held.AddressKey)
		return ok && known.Identity == "gold"
	}, 5*time.Second, 5*time.Millisecond)
	value, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, list, json.RawMessage(`{"limit":2}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"facts":{"name":"1","tier":"gold","type":"opaque/items"},"identity":"gold"}`, derivedJSON(t, collectionOf(t, value).Records[1].Derived))
	require.Equal(t, pages+1, source.pages, "describing records costs no plugin call beyond the read")

	// The same address through an alternate representation cannot pick up
	// either held tier facts or type-wide plugin facts from its response.
	value, err = DispatchResource(invocation.HostContext(context.Background()), ctrl, list, json.RawMessage(`{"limit":2,"representation":"summary"}`))
	require.NoError(t, err)
	narrow := collectionOf(t, value).Records[1]
	require.Equal(t, held.AddressKey, narrow.AddressKey)
	require.Equal(t, "summary", narrow.Record.Representation.ID)
	require.JSONEq(t, `{"facts":{"name":"1","type":"opaque/items"}}`, derivedJSON(t, narrow.Derived))
	require.Nil(t, narrow.Visuals)
	require.Equal(t, pages+2, source.pages)
	args := map[string]any{"reference": laneReference(get, "opaque/items"), "representation": "summary"}
	value, err = laneCall(t, ctrl, get, args)
	require.NoError(t, err)
	require.JSONEq(t, `{"facts":{"name":"item","type":"opaque/items"}}`, derivedJSON(t, recordOf(t, value).Derived))
}
