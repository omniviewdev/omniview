package toolcatalog

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// requestCatalogue is testdata/catalogue.json: what the requests of the corpus are judged over.
type requestCatalogue struct {
	About   string `json:"about"`
	Actions map[string]struct {
		ID          string   `json:"id"`
		Label       string   `json:"label"`
		Description string   `json:"description"`
		Effect      string   `json:"effect"`
		Keywords    []string `json:"keywords"`
	} `json:"actions"`
	Plugins []requestPlugin `json:"plugins"`
}

type requestPlugin struct {
	ID            string   `json:"id"`
	Connection    string   `json:"connection"`
	Health        bool     `json:"health"`
	QueryLanguage string   `json:"queryLanguage"`
	Metrics       []string `json:"metrics"`
	Logs          []string `json:"logs"`
	Types         []struct {
		Type       string   `json:"type"`
		Kind       string   `json:"kind"`
		ShortNames []string `json:"shortNames"`
		Categories []string `json:"categories"`
		Operations []string `json:"operations"`
		Actions    []string `json:"actions"`
	} `json:"types"`
}

// declaredTypes are the types of one plugin of the catalogue as it declares them.
func declaredTypes(t *testing.T, plugin *requestPlugin) []resourcev2.ResourceType {
	t.Helper()
	operations := map[string]resourcev2.Operation{
		"get": resourcev2.OperationGet, "enumerate": resourcev2.OperationEnumerate, "create": resourcev2.OperationCreate,
		"update": resourcev2.OperationMutationUpdate, "delete": resourcev2.OperationDelete, "query": resourcev2.OperationNativeQuery,
	}
	types := make([]resourcev2.ResourceType, len(plugin.Types))
	for i, declared := range plugin.Types {
		out := &types[i]
		out.Type, out.DisplayName, out.ShortNames, out.Categories = declared.Type, declared.Kind, declared.ShortNames, declared.Categories
		for _, op := range declared.Operations {
			require.Contains(t, operations, op, declared.Type)
			out.Capabilities = append(out.Capabilities, resourcev2.Capability{Operation: operations[op]})
			if op == "query" {
				out.NativeQueries = []resourcev2.NativeQueryDescriptor{{Language: plugin.QueryLanguage, InputSchema: *closedSchema()}}
			}
		}
		if len(declared.Actions) > 0 {
			out.Capabilities = append(out.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationAction})
		}
	}
	return types
}

// builtCatalogue is the entries the builder makes of the catalogue, with the graph and development tools of the corpus.
func builtCatalogue(t *testing.T, corpus relevanceCorpus) []*Entry {
	t.Helper()
	raw, err := os.ReadFile("testdata/catalogue.json")
	require.NoError(t, err)
	var catalogue requestCatalogue
	require.NoError(t, json.Unmarshal(raw, &catalogue))
	source := newFakeSource()
	for i := range catalogue.Plugins {
		plugin := &catalogue.Plugins[i]
		types := declaredTypes(t, plugin)
		source.connect(plugin.ID, []string{plugin.Connection}, types...)
		key := plugin.ID + "/" + plugin.Connection
		for _, declared := range plugin.Types {
			var actions []sdkaction.Descriptor
			for _, name := range declared.Actions {
				require.Contains(t, catalogue.Actions, name)
				action := catalogue.Actions[name]
				descriptor := sdkaction.Descriptor{
					ID: action.ID, Label: action.Label, Description: action.Description, Scope: sdkaction.ScopeInstance,
					Effect: sdkaction.Effect(action.Effect), Keywords: action.Keywords, ParamsSchema: closedSchema(),
				}
				// A destructive action is admitted only with the words it asks before it runs.
				if descriptor.Effect == sdkaction.EffectDestructive {
					descriptor.Confirmation = &sdkaction.Confirmation{Title: action.Label + "?", Message: action.Description, Label: action.Label}
				}
				actions = append(actions, descriptor)
			}
			source.typeActions[key+"/"+declared.Type] = actions
		}
		answer := source.types[key]
		if plugin.Health {
			answer.Features = resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureHealth}}
		}
		metrics, logs := plugin.Metrics, plugin.Logs
		answer.Metrics = func(typ string) bool { return slices.Contains(metrics, typ) }
		answer.Logs = func(typ string) bool { return slices.Contains(logs, typ) }
		source.types[key] = answer
	}
	b := newBuilder(t, source)
	held(t, b)
	entries := slices.Clone(b.Snapshot().Entries)
	for _, entry := range corpusEntries(corpus) {
		if entry.Lane == LaneHost && !slices.ContainsFunc(corpus.Entries, func(c corpusEntry) bool { return c.ID == entry.ID && c.Provisional }) {
			entries = append(entries, entry)
		}
	}
	slices.SortFunc(entries, func(a, b *Entry) int { return strings.Compare(a.ID, b.ID) })
	return entries
}

// Every request has one of the tools it is after among its first three, but those the corpus lists as unmet, with why.
func TestTheRequestsOfTheCorpus(t *testing.T) {
	corpus := loadRelevanceCorpus(t)
	require.Len(t, corpus.Requests, 30)
	entries := builtCatalogue(t, corpus)
	for _, request := range corpus.Requests {
		t.Run(request.ID+" "+request.Query, func(t *testing.T) {
			require.NotEmpty(t, request.First3)
			for _, id := range request.First3 {
				require.NotNil(t, lookup(entries, id), "%s is not in the catalogue", id)
			}
			got := firstIDs8(entries, request.Query)
			first := got[:min(3, len(got))]
			met := slices.ContainsFunc(request.First3, func(id string) bool { return slices.Contains(first, id) })
			assert.Equal(t, request.Unmet == "", met, "first three are %v, want one of %v", first, request.First3)
		})
	}
}
