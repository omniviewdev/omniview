package sources_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devtools"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/sources"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

type row struct {
	Key      string `json:"key,omitempty"`
	Severity string `json:"severity"`
	Label    string `json:"label"`
	Title    string `json:"title"`
	Source   struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"source"`
	Target  string `json:"target,omitempty"`
	Subject *struct {
		Kind       string `json:"kind"`
		Plugin     string `json:"plugin,omitempty"`
		Connection string `json:"connection,omitempty"`
		Page       string `json:"page,omitempty"`
	} `json:"subject,omitempty"`
}

type corpus struct {
	PluginNames map[string]string `json:"pluginNames"`
	Connections struct {
		States map[string][]resource.ConnectionState `json:"states"`
		Rows   []row                                 `json:"rows"`
	} `json:"connections"`
	Alerts struct {
		ConnectionNames map[string]map[string]string `json:"connectionNames"`
		Records         []sdkactivity.Record         `json:"records"`
		Rows            []row                        `json:"rows"`
	} `json:"alerts"`
	DevPlugins struct {
		Plugins []devtools.Plugin `json:"plugins"`
		Rows    []row             `json:"rows"`
	} `json:"devPlugins"`
}

func read(t *testing.T) corpus {
	t.Helper()
	encoded, err := os.ReadFile("testdata/conditions.json")
	require.NoError(t, err)
	var out corpus
	require.NoError(t, json.Unmarshal(encoded, &out))
	return out
}

func (c corpus) name(plugin string) string { return cmp.Or(c.PluginNames[plugin], plugin) }

// rows are the records of the list as the corpus writes a row.
func rows(t *testing.T, list *problems.Registry, sourceID func(problems.Record) string) []row {
	t.Helper()
	var out []row
	for _, record := range list.Snapshot().Records {
		one := row{Key: record.Key, Severity: string(record.Severity), Label: record.Label, Title: record.Title, Target: record.TargetName}
		one.Source.ID, one.Source.Name = sourceID(*record), record.SourceName
		if s := record.Subject; s.Kind != problems.SubjectNone {
			one.Subject = &struct {
				Kind       string `json:"kind"`
				Plugin     string `json:"plugin,omitempty"`
				Connection string `json:"connection,omitempty"`
				Page       string `json:"page,omitempty"`
			}{Kind: string(s.Kind), Plugin: s.Plugin, Connection: s.Connection, Page: s.Page}
			if s.Kind == problems.SubjectPage {
				one.Subject.Kind, one.Subject.Plugin = "host", ""
			}
		}
		out = append(out, one)
	}
	return out
}

func ordered(in []row) []row {
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b row) int { return strings.Compare(a.Title, b.Title) })
	return out
}

func list(t *testing.T) *problems.Registry {
	t.Helper()
	out := problems.New(nil)
	t.Cleanup(out.Close)
	return out
}

func pluginOf(record problems.Record) string {
	return cmp.Or(record.Subject.Plugin, "host")
}

// states is a host's list of connections that a test changes.
type states struct {
	mu    sync.Mutex
	value map[string][]resource.ConnectionState
	err   error
	reads int
	held  chan struct{}
}

func (s *states) read(context.Context) (map[string][]resource.ConnectionState, error) {
	s.mu.Lock()
	s.reads++
	value, err, held := s.value, s.err, s.held
	s.mu.Unlock()
	if held != nil {
		<-held
	}
	return value, err
}

func (s *states) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func connection(id, readiness string) resource.ConnectionState {
	var out resource.ConnectionState
	out.Connection.ID, out.Connection.Name = id, "name "+id
	_ = json.Unmarshal([]byte(`"`+readiness+`"`), &out.Readiness)
	return out
}

func connections(t *testing.T, r *problems.Registry, host *states) *sources.Connections {
	t.Helper()
	source := sources.NewConnections(sources.ConnectionsConfig{
		Registry: r, States: host.read, PluginName: func(id string) string { return id }, Read: nil,
	})
	t.Cleanup(source.Close)
	synctest.Wait()
	return source
}

func TestTheCorpusOfTheWindowsFunctions(t *testing.T) {
	c := read(t)

	t.Run("connections", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := list(t)
			source := sources.NewConnections(sources.ConnectionsConfig{
				Registry: r, PluginName: c.name, Read: nil,
				States: func(context.Context) (map[string][]resource.ConnectionState, error) { return c.Connections.States, nil },
			})
			defer source.Close()
			synctest.Wait()
			assert.Equal(t, ordered(c.Connections.Rows), ordered(rows(t, r, pluginOf)))
		})
	})

	t.Run("alerts", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := list(t)
			source := sources.NewAlerts(sources.AlertsConfig{
				Registry: r, PluginName: c.name,
				Records: func() []sdkactivity.Record { return c.Alerts.Records },
				ConnectionName: func(plugin, id string) (string, bool) {
					name, ok := c.Alerts.ConnectionNames[plugin][id]
					return name, ok
				},
			})
			defer source.Close()
			synctest.Wait()
			assert.Equal(t, ordered(c.Alerts.Rows), ordered(rows(t, r, pluginOf)))
		})
	})

	t.Run("devtools", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := list(t)
			source := sources.NewDevtools(sources.DevtoolsConfig{Registry: r, Plugins: func() []devtools.Plugin { return c.DevPlugins.Plugins }})
			defer source.Close()
			synctest.Wait()
			got := rows(t, r, func(record problems.Record) string { return record.Subject.Plugin })
			keys := map[string]bool{}
			for i := range got {
				keys[got[i].Key] = true
				got[i].Key = ""
			}
			assert.Equal(t, ordered(c.DevPlugins.Rows), ordered(got))
			assert.Len(t, keys, len(c.DevPlugins.Rows), "every row has a key of its own")
		})
	})
}

// rowsByTitle are the states of the records by their titles.
func stateOfTitles(r *problems.Registry) map[string]problems.State {
	out := map[string]problems.State{}
	for _, record := range r.Snapshot().Records {
		out[record.Title] = record.State
	}
	return out
}

func TestAFailedStartAppearsAndGoesOnStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &states{value: map[string][]resource.ConnectionState{"demo": {connection("a", "FAILED"), connection("b", "FAILED")}}}
		r := list(t)
		source := connections(t, r, host)
		require.Len(t, stateOfTitles(r), 2)
		name, known := source.Name("demo", "a")
		require.True(t, known)
		require.Equal(t, "name a", name)

		// One is stopped, the other comes up: the stopped one is gone, the recovered one cools down.
		host.set(func() {
			host.value = map[string][]resource.ConnectionState{"demo": {connection("a", "DISCONNECTED"), connection("b", "CONNECTED")}}
		})
		source.Changed()
		synctest.Wait()

		require.Equal(t, map[string]problems.State{"name b: Connection failed": problems.StateResolving}, stateOfTitles(r))

		// One that is listed no more is gone.
		host.set(func() { host.value = map[string][]resource.ConnectionState{} })
		source.Changed()
		synctest.Wait()
		require.Empty(t, stateOfTitles(r))
	})
}

func TestAReadThatFailsKeepsWhatWasSaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := &states{value: map[string][]resource.ConnectionState{"demo": {connection("a", "FAILED")}}}
		r := list(t)
		source := connections(t, r, host)

		host.set(func() { host.value, host.err = nil, errors.New("no answer") })
		source.Changed()
		synctest.Wait()

		require.Equal(t, map[string]problems.State{"name a: Connection failed": problems.StateOpen}, stateOfTitles(r))
	})
}

func TestOneReadRunsAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := make(chan struct{})
		host := &states{held: held}
		r := list(t)
		source := connections(t, r, host)

		for range 100 {
			source.Changed()
		}
		synctest.Wait()
		host.set(func() { require.Equal(t, 1, host.reads) })
		host.set(func() { host.held = nil })
		close(held)
		synctest.Wait()

		host.set(func() { require.Equal(t, 2, host.reads, "one more for all the changes made meanwhile") })
	})
}

func TestAPluginThatBlocksBlocksNoOtherSourceAndCloseReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := make(chan struct{})
		host := &states{held: held}
		r := list(t)
		source := connections(t, r, host)
		alerts := sources.NewAlerts(sources.AlertsConfig{
			Registry: r, PluginName: func(id string) string { return id },
			ConnectionName: func(string, string) (string, bool) { return "", false },
			Records: func() []sdkactivity.Record {
				return []sdkactivity.Record{alert("1", "firing", "Disk")}
			},
		})
		defer alerts.Close()
		synctest.Wait()
		require.Len(t, stateOfTitles(r), 1)

		source.Close()

		// What the held read answers after the close is not published.
		host.set(func() { host.value = map[string][]resource.ConnectionState{"demo": {connection("a", "FAILED")}} })
		close(held)
		synctest.Wait()
		require.Len(t, stateOfTitles(r), 1)
	})
}

func alert(id, state, title string) sdkactivity.Record {
	var out sdkactivity.Record
	out.ID, out.Kind, out.Severity = id, "alert", "error"
	out.Source.PluginID = "demo"
	out.Presentation.Title = title
	out.Alert = &sdkactivity.Alert{Key: id, State: state}
	return out
}

func TestAnAlertThatResolvesCoolsAndOneThatIsForgottenLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		records := []sdkactivity.Record{alert("1", "firing", "One"), alert("2", "firing", "Two")}
		r := list(t)
		source := sources.NewAlerts(sources.AlertsConfig{
			Registry: r, PluginName: func(id string) string { return id },
			ConnectionName: func(string, string) (string, bool) { return "", false },
			Records: func() []sdkactivity.Record {
				mu.Lock()
				defer mu.Unlock()
				return records
			},
		})
		defer source.Close()
		synctest.Wait()

		mu.Lock()
		records = []sdkactivity.Record{alert("1", "resolved", "One")}
		mu.Unlock()
		source.Changed()
		synctest.Wait()

		require.Equal(t, map[string]problems.State{"One": problems.StateResolving}, stateOfTitles(r))
	})
}

func TestAProblemThatABuildFixedCoolsAndAnUnlinkedPluginLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var linked []devtools.Plugin
		require.NoError(t, json.Unmarshal([]byte(`[
			{"id":"a","name":"A","phase":"failed","problems":[{"source":"vite","severity":"error","message":"one"}]},
			{"id":"b","name":"B","phase":"failed","problems":[{"source":"vite","severity":"error","message":"two"}]}]`), &linked))
		r := list(t)
		source := sources.NewDevtools(sources.DevtoolsConfig{Registry: r, Plugins: func() []devtools.Plugin {
			mu.Lock()
			defer mu.Unlock()
			return linked
		}})
		defer source.Close()
		synctest.Wait()

		mu.Lock()
		fixed := linked[0]
		fixed.Phase, fixed.Problems = "ready", nil
		linked = []devtools.Plugin{fixed}
		mu.Unlock()
		source.Changed()
		synctest.Wait()

		require.Equal(t, map[string]problems.State{"A: one": problems.StateResolving}, stateOfTitles(r))
	})
}

func TestWhatIsSaidIsCleanedAndALongIdIsStillListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		long := strings.Repeat("c", 700)
		failed := connection(long, "FAILED")
		failed.Connection.Name = "na\u202eme\nof"
		failed.ReadinessError = &apperror.AppError{Status: 500, Detail: "det\u202eail"}
		host := &states{value: map[string][]resource.ConnectionState{"demo": {failed, connection(long+"2", "FAILED")}}}
		r := list(t)
		connections(t, r, host)

		titles := stateOfTitles(r)
		require.Len(t, titles, 2)
		require.Contains(t, titles, "nameof: detail")
	})
}
