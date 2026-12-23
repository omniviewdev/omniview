package signals_test

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// A removal is a later request than the addition that it finds under way: it wins, whether the addition replaces a binding
// or makes one.
func TestARemovalAskedWhileAnAdditionIsSavedWins(t *testing.T) {
	for name, before := range map[string][]hub.Binding{"a replacement": {valued("east")}, "a new binding": nil} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := newDocuments()
				r := recipeRouted(t, store)
				for _, binding := range before {
					require.NoError(t, r.bind(t, binding))
				}
				reached, release := store.holdNext()
				added, removed := make(chan error, 1), make(chan error, 1)
				ctx := t.Context()
				go func() { added <- r.hub.AddBinding(ctx, window(), r.call(valued("west"))) }()
				<-reached
				go func() { removed <- r.hub.RemoveBinding(ctx, window(), bound()) }()
				synctest.Wait()
				readMemory(t, r)
				require.Empty(t, r.other.Queries(), "the removal is in force at once")

				release()

				require.Error(t, <-added)
				require.NoError(t, <-removed)
				bindings, err := r.hub.ListBindings(window(), about())
				require.NoError(t, err)
				require.Empty(t, bindings)
				again, err := hub.NewSaved(store)
				require.NoError(t, err)
				require.Empty(t, again.Bindings(about()))
				readMemory(t, r)
				require.Empty(t, r.other.Queries())
			})
		})
	}
}

func TestARemovalAskedWhileTheQuestionStandsWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		r.person.during = func(ctx context.Context, _ hub.ConfigQuestion) {
			require.NoError(t, r.hub.RemoveBinding(ctx, window(), bound()))
		}

		require.Error(t, r.bind(t, valued("east")))

		require.Empty(t, r.saved.Bindings(about()))
	})
}

// twoDatasources is a provider that lists memory for two datasources of its own, and serves it itself.
func twoDatasources(t *testing.T, r *routed, uids ...string) {
	t.Helper()
	var descriptors []signals.Descriptor
	for _, uid := range uids {
		d := descriptor(beta, "memory")
		d.Source = betaDatasource(uid)
		descriptors = append(descriptors, d)
	}
	r.alpha.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
	r.other.SetCatalog(signals.Catalog{Descriptors: descriptors})
	r.other.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
		return respond(numeric(betaDatasource(uids[0]), "memory", q.Subjects, time.Now().UnixMicro())), nil
	})
}

// A query names no datasource for a claim that its provider serves itself, so that under a grant of one datasource a
// provider of several cannot be told which.
func TestANarrowGrantRefusesADirectClaimOfSeveralDatasources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		twoDatasources(t, r, "ds-1", "ds-2")
		require.NoError(t, r.bind(t, bound()))

		frame := readMemory(t, r)

		require.Equal(t, signals.StatusUnsupported, frame.Meta.Status)
		require.Contains(t, frame.Meta.Message, "more than one datasource")
		require.Empty(t, r.other.Queries())
		catalog, err := r.hub.Catalog(t.Context(), window(), hub.CatalogRequest{Subject: thing(connection)})
		require.NoError(t, err)
		var messages []string
		for _, choice := range catalog.Descriptors {
			if choice.Selected.Descriptor.ID == "memory" {
				assert.Equal(t, signals.StatusUnsupported, choice.Selected.Status)
				messages = append(messages, choice.Selected.Message)
			}
		}
		require.Len(t, messages, 1)
		assert.Contains(t, messages[0], "more than one datasource")
	})
}

func TestANarrowGrantServesADirectClaimOfOneDatasource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		twoDatasources(t, r, "ds-1")
		require.NoError(t, r.bind(t, bound()))

		require.Equal(t, signals.StatusOK, readMemory(t, r).Meta.Status)
		require.Len(t, r.other.Queries(), 1)
	})
}

// Grants that cover every datasource of the signal leave the provider nothing to read that was not shared.
func TestNarrowGrantsOfEveryDatasourceOfASignalServeIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		second := signals.Datasource{ID: "ds-2", Name: "other", Values: settings("url", mainURL), CredentialSlot: "pinned"}
		r.providers[beta] = settingsProvider{r.other, hubtest.NewConfigFake(settingsForm(), stored(), second)}
		twoDatasources(t, r, "ds-1", "ds-2")
		require.NoError(t, r.bind(t, bound()))
		next := bound()
		next.Datasource = "ds-2"
		require.NoError(t, r.bind(t, next))

		require.Equal(t, signals.StatusOK, readMemory(t, r).Meta.Status)
	})
}

// A removal that names no connections is no removal.
func TestARemovalIsHeldToTheShapeOfABinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		binding := bound()
		binding.Datasource = "a\nb"

		err := r.hub.RemoveBinding(t.Context(), window(), binding)

		require.Equal(t, hub.ClassInvalid, hub.ClassOf(err))
	})
}

func TestANarrowGrantRefusesALiveOpenOfSeveralDatasources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newDocuments()
		require.NoError(t, store.Save("routes", []byte(`{"version":1,"bindings":[{"about":{"plugin":"alpha","connection":"c1"},`+
			`"datasource":"ds-1","told":{"plugin":"beta","connection":"b1"}}],"preferences":null}`)))
		saved, err := hub.NewSaved(store)
		require.NoError(t, err)
		other := streamer(beta)
		var descriptors []signals.Descriptor
		for _, uid := range []string{"ds-1", "ds-2"} {
			d := streamed(beta, logsSignal, signals.KindLogs)
			d.Source = betaDatasource(uid)
			descriptors = append(descriptors, d)
		}
		other.SetCatalog(signals.Catalog{Descriptors: descriptors})
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: hubtest.NewFake(), beta: other}, Saved: saved})

		_, err = h.Open(t.Context(), window(), liveLogs(connection), &recorder{})

		require.Equal(t, hub.ClassUnsupported, hub.ClassOf(err))
		require.Empty(t, other.Sessions())
	})
}

func every(values ...hub.BindingValue) hub.Binding {
	binding := bound()
	binding.Datasource, binding.Values = "", values
	return binding
}

func TestANarrowBindingReplacesTheOneOfEveryDatasource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		require.NoError(t, r.bind(t, every()))

		require.NoError(t, r.bind(t, bound()))

		require.Len(t, r.person.got, 2)
		question := r.person.got[1].Binding
		require.NotNil(t, question.Wide)
		assert.Empty(t, question.Wide.Datasource)
		assert.Nil(t, question.Replaces)
		assert.Empty(t, question.Kept)
		assert.Equal(t, []hub.Binding{bound()}, r.saved.Bindings(about()))
	})
}

func TestOtherNarrowBindingsStayAndAreNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		second := signals.Datasource{ID: "ds-2", Name: "other", Values: settings("url", mainURL), CredentialSlot: "pinned"}
		r.providers[beta] = settingsProvider{r.other, hubtest.NewConfigFake(settingsForm(), stored(), second)}
		require.NoError(t, r.bind(t, bound()))
		next := bound()
		next.Datasource = "ds-2"

		require.NoError(t, r.bind(t, next))

		question := r.person.got[1].Binding
		assert.Nil(t, question.Replaces)
		assert.Equal(t, []hub.Binding{bound()}, question.Kept)
		assert.Equal(t, "main", question.Names["ds-1"])
		assert.Equal(t, []hub.Binding{bound(), next}, r.saved.Bindings(about()))

		require.NoError(t, r.bind(t, every()))
		assert.Equal(t, []hub.Binding{bound(), next}, r.person.got[2].Binding.Kept, "they keep their own values")
		assert.Len(t, r.saved.Bindings(about()), 3)
	})
}

func TestAReplacementSaysWhatItReplaces(t *testing.T) {
	for name, next := range map[string]hub.Binding{"other values": valued("west"), "no values": bound()} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := recipeRouted(t, newDocuments())
				require.NoError(t, r.bind(t, valued("east")))

				require.NoError(t, r.bind(t, next))

				question := r.person.got[1].Binding
				require.NotNil(t, question.Replaces)
				assert.Equal(t, valued("east").Values, question.Replaces.Values)
				assert.Equal(t, next.Values, question.Values)
			})
		})
	}
}

func TestAValueOrANameThatReadsAsACredentialIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := recipeRouted(t, newDocuments())
		named := bound()
		named.Values = []hub.BindingValue{{Name: "token", Value: "plain"}}
		for name, binding := range map[string]hub.Binding{"a value": valued(secret), "a name": named} {
			err := r.bind(t, binding)
			require.Equal(t, hub.ClassInvalid, hub.ClassOf(err), name)
			encoded, marshalErr := json.Marshal(err.Error())
			require.NoError(t, marshalErr)
			require.NotContains(t, string(encoded), "plain", name)
			require.NotContains(t, err.Error(), secret, name)
		}
		require.Empty(t, r.person.got)
	})
}
