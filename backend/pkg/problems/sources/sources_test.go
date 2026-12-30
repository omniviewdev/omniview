package sources_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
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

// settle lets the pause after a change pass, and what it starts end.
func settle() {
	time.Sleep(200 * time.Millisecond)
	synctest.Wait()
}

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

func pluginOf(record problems.Record) string { return cmp.Or(record.Subject.Plugin, "host") }

// states is a host's connections that a test changes: what it lists, and what each plugin answers.
type states struct {
	mu    sync.Mutex
	value map[string][]resource.ConnectionState
	fails map[string]bool
	// held keeps a plugin from answering until it is closed, whatever the context of the read says.
	held  map[string]chan struct{}
	reads map[string]int
}

func hostOf(value map[string][]resource.ConnectionState) *states {
	return &states{value: value, fails: map[string]bool{}, held: map[string]chan struct{}{}, reads: map[string]int{}}
}

func (s *states) listed() map[string][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]string{}
	for plugin, held := range s.value {
		ids := []string{}
		for _, one := range held {
			ids = append(ids, one.Connection.ID)
		}
		out[plugin] = ids
	}
	return out
}

func (s *states) read(_ context.Context, plugin string) ([]resource.ConnectionState, error) {
	s.mu.Lock()
	s.reads[plugin]++
	held := s.held[plugin]
	s.mu.Unlock()
	if held != nil {
		<-held
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fails[plugin] {
		return nil, errors.New("no answer")
	}
	return s.value[plugin], nil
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

func connections(t *testing.T, r *problems.Registry, host *states, readAgain func()) *sources.Connections {
	t.Helper()
	source := sources.NewConnections(sources.ConnectionsConfig{
		Registry: r, Listed: host.listed, States: host.read, PluginName: func(id string) string { return id }, Read: readAgain,
	})
	t.Cleanup(source.Close)
	settle()
	return source
}

// held is what the activity service has of records: one without a plugin is the host's own.
func held(records []sdkactivity.Record) []activity.Record {
	out := make([]activity.Record, len(records))
	for i, record := range records {
		out[i].Record, out[i].Via = record, "process"
		if record.Source.PluginID == "" {
			out[i].Via = activity.ViaHost
		}
	}
	return out
}

func alerts(t *testing.T, r *problems.Registry, records func() []sdkactivity.Record) *sources.Alerts {
	t.Helper()
	source := sources.NewAlerts(sources.AlertsConfig{
		Registry: r, PluginName: func(id string) string { return id },
		ConnectionName: func(string, string) (string, bool) { return "", false }, Records: func() []activity.Record { return held(records()) },
	})
	t.Cleanup(source.Close)
	settle()
	return source
}

func linked(t *testing.T, r *problems.Registry, plugins func() []devtools.Plugin) *sources.Devtools {
	t.Helper()
	source := sources.NewDevtools(sources.DevtoolsConfig{Registry: r, Plugins: plugins})
	t.Cleanup(source.Close)
	settle()
	return source
}

func TestTheCorpusOfTheWindowsFunctions(t *testing.T) {
	c := read(t)

	t.Run("connections", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := list(t)
			host := hostOf(c.Connections.States)
			source := sources.NewConnections(sources.ConnectionsConfig{
				Registry: r, PluginName: c.name, Read: nil, Listed: host.listed, States: host.read,
			})
			defer source.Close()
			settle()
			assert.Equal(t, ordered(c.Connections.Rows), ordered(rows(t, r, pluginOf)))
		})
	})

	t.Run("alerts", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := list(t)
			source := sources.NewAlerts(sources.AlertsConfig{
				Registry: r, PluginName: c.name,
				Records: func() []activity.Record { return held(c.Alerts.Records) },
				ConnectionName: func(plugin, id string) (string, bool) {
					name, ok := c.Alerts.ConnectionNames[plugin][id]
					return name, ok
				},
			})
			defer source.Close()
			settle()
			assert.Equal(t, ordered(c.Alerts.Rows), ordered(rows(t, r, pluginOf)))
		})
	})

	t.Run("devtools", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := list(t)
			linked(t, r, func() []devtools.Plugin { return c.DevPlugins.Plugins })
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

func stateOfTitles(r *problems.Registry) map[string]problems.State {
	out := map[string]problems.State{}
	for _, record := range r.Snapshot().Records {
		out[record.Title] = record.State
	}
	return out
}

func TestAFailedStartAppearsAndGoesOnStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{"demo": {connection("a", "FAILED"), connection("b", "FAILED")}})
		r := list(t)
		source := connections(t, r, host, nil)
		require.Len(t, stateOfTitles(r), 2)
		name, known := source.Name("demo", "a")
		require.True(t, known)
		require.Equal(t, "name a", name)

		// One is stopped, the other comes up: the stopped one is gone, the recovered one cools down.
		host.set(func() {
			host.value = map[string][]resource.ConnectionState{"demo": {connection("a", "DISCONNECTED"), connection("b", "CONNECTED")}}
		})
		source.Changed()
		settle()

		require.Equal(t, map[string]problems.State{"name b: Connection failed": problems.StateResolving}, stateOfTitles(r))

		// A plugin that is listed no more, as a stopped one, leaves nothing.
		host.set(func() { host.value = map[string][]resource.ConnectionState{} })
		source.Changed()
		settle()
		require.Empty(t, stateOfTitles(r))
		_, known = source.Name("demo", "a")
		require.False(t, known)
	})
}

func TestAPluginThatCannotBeReadHoldsUpNoOtherAndIsReadAgain(t *testing.T) {
	for name, fail := range map[string]func(host *states) (mend func()){
		"errors": func(host *states) func() {
			host.fails["bad"] = true
			return func() { host.set(func() { host.fails["bad"] = false }) }
		},
		"hangs": func(host *states) func() {
			held := make(chan struct{})
			host.held["bad"] = held
			return func() {
				host.set(func() { delete(host.held, "bad") })
				close(held)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				host := hostOf(map[string][]resource.ConnectionState{"bad": {connection("a", "FAILED"), connection("b", "FAILED")}, "good": {connection("g", "FAILED")}})
				r := list(t)
				source := connections(t, r, host, nil)
				require.Len(t, stateOfTitles(r), 3)

				var restore func()
				host.set(func() {
					restore = fail(host)
					host.value["bad"] = host.value["bad"][:1]
					host.value["good"] = []resource.ConnectionState{connection("g2", "FAILED")}
				})
				source.Changed()
				settle()
				// The healthy one is said at once.
				require.Contains(t, stateOfTitles(r), "name g2: Connection failed")

				time.Sleep(30 * time.Second)
				synctest.Wait()
				titles := stateOfTitles(r)
				assert.Contains(t, titles, "Not checked: the connections of bad could not be read.")
				assert.Contains(t, titles, "name a: Connection failed", "what is listed still stays")
				assert.NotContains(t, titles, "name b: Connection failed", "what is listed no more leaves")

				restore()
				time.Sleep(2 * time.Minute)
				synctest.Wait()
				titles = stateOfTitles(r)
				assert.NotContains(t, titles, "Not checked: the connections of bad could not be read.")
				assert.Contains(t, titles, "name a: Connection failed")
			})
		})
	}
}

func TestAPluginThatStaysUnreadableIsAskedEverMoreRarely(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{"bad": {connection("a", "FAILED")}})
		host.fails["bad"] = true
		connections(t, list(t), host, nil)

		time.Sleep(time.Hour)
		synctest.Wait()

		host.set(func() {
			require.Greater(t, host.reads["bad"], 10)
			require.Less(t, host.reads["bad"], 100)
		})
	})
}

func TestManyChangesAreOneReadAfterAPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{"demo": {connection("a", "FAILED")}})
		source := connections(t, list(t), host, nil)

		for range 100 {
			source.Changed()
			time.Sleep(time.Millisecond / 2)
		}
		settle()

		host.set(func() { require.LessOrEqual(t, host.reads["demo"], 3) })
	})
}

func TestNothingIsPublishedAfterClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{"demo": {connection("a", "FAILED")}})
		held := make(chan struct{})
		host.held["demo"] = held
		r := list(t)
		source := connections(t, r, host, nil)
		others := alerts(t, r, func() []sdkactivity.Record { return []sdkactivity.Record{alert("1", "firing", "Disk")} })
		require.Len(t, stateOfTitles(r), 1, "a plugin that blocks blocks no other source")
		others.Close()

		source.Close()
		close(held)
		settle()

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
		source := alerts(t, r, func() []sdkactivity.Record {
			mu.Lock()
			defer mu.Unlock()
			return records
		})

		mu.Lock()
		records = []sdkactivity.Record{alert("1", "resolved", "One")}
		mu.Unlock()
		source.Changed()
		settle()

		require.Equal(t, map[string]problems.State{"One": problems.StateResolving}, stateOfTitles(r))
	})
}

func TestASnoozedAlertStaysSnoozedUntilItsSeverityOrTitleChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		said := alert("1", "firing", "Disk")
		said.Presentation.Message = "91% full"
		r := list(t)
		source := alerts(t, r, func() []sdkactivity.Record {
			mu.Lock()
			defer mu.Unlock()
			return []sdkactivity.Record{said}
		})
		record := r.Snapshot().Records[0]
		seen, ok := r.Seen(record.Source, record.Key)
		require.True(t, ok)
		require.NoError(t, r.SnoozeSeen(seen, time.Now().Add(time.Hour), true))
		state := func(change func()) problems.State {
			mu.Lock()
			change()
			mu.Unlock()
			source.Changed()
			settle()
			return r.Snapshot().Records[0].State
		}

		require.Equal(t, problems.StateSnoozed, state(func() { said.Presentation.Message = "92% full" }))
		require.Equal(t, problems.StateSnoozed, state(func() { said.Alert = &sdkactivity.Alert{Key: "1", State: "unknown"} }), "not confirmed is the host's word")
		require.Equal(t, problems.StateSnoozed, state(func() { said.Alert = &sdkactivity.Alert{Key: "1", State: "firing"} }))
		require.Equal(t, problems.StateOpen, state(func() { said.Severity = "fatal" }))
	})
}

func TestASnoozedConnectionStaysSnoozedUntilTheClassOfItsFailureChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failed := func(status int, detail string) map[string][]resource.ConnectionState {
			one := connection("a", "FAILED")
			one.ReadinessError = &apperror.AppError{Status: status, Detail: detail}
			return map[string][]resource.ConnectionState{"demo": {one}}
		}
		host := hostOf(failed(503, "dial 10.0.0.2:52344 refused"))
		r := list(t)
		source := connections(t, r, host, nil)
		record := r.Snapshot().Records[0]
		seen, ok := r.Seen(record.Source, record.Key)
		require.True(t, ok)
		require.NoError(t, r.SnoozeSeen(seen, time.Now().Add(time.Hour), true))
		state := func(value map[string][]resource.ConnectionState) problems.State {
			host.set(func() { host.value = value })
			source.Changed()
			settle()
			return r.Snapshot().Records[0].State
		}

		require.Equal(t, problems.StateSnoozed, state(failed(503, "dial 10.0.0.2:52345 refused")))
		require.Equal(t, problems.StateOpen, state(failed(403, "no")))
	})
}

// spoken is one alert a test changes, and the list a source says it in.
type spoken struct {
	mu     sync.Mutex
	alert  sdkactivity.Record
	list   *problems.Registry
	source *sources.Alerts
}

func speak(t *testing.T) *spoken {
	t.Helper()
	out := &spoken{alert: alert("1", "firing", "Disk"), list: list(t)}
	out.alert.Presentation.Message = "91% full"
	out.source = alerts(t, out.list, func() []sdkactivity.Record {
		out.mu.Lock()
		defer out.mu.Unlock()
		return []sdkactivity.Record{out.alert}
	})
	return out
}

func (s *spoken) say(change func(*sdkactivity.Record)) problems.State {
	s.mu.Lock()
	change(&s.alert)
	s.mu.Unlock()
	s.source.Changed()
	settle()
	return s.list.Snapshot().Records[0].State
}

func (s *spoken) seen(t *testing.T) problems.Seen {
	t.Helper()
	record := s.list.Snapshot().Records[0]
	seen, ok := s.list.Seen(record.Source, record.Key)
	require.True(t, ok)
	return seen
}

func unconfirmed(a *sdkactivity.Record) { a.Alert = &sdkactivity.Alert{Key: "1", State: "unknown"} }

func TestASnoozedAlertWithNoEndIsHeldToAllThatThePluginWrote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := speak(t)
		require.NoError(t, s.list.SnoozeSeen(s.seen(t), time.Time{}, true))

		require.Equal(t, problems.StateSnoozed, s.say(unconfirmed), "not confirmed is the host's word")
		require.Equal(t, problems.StateOpen, s.say(func(a *sdkactivity.Record) { a.Presentation.Message = "99% full" }))
	})
}

func TestASnoozedAlertWithAnEndIsHeldToItsTitle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := speak(t)
		require.NoError(t, s.list.SnoozeSeen(s.seen(t), time.Now().Add(time.Hour), true))

		require.Equal(t, problems.StateOpen, s.say(func(a *sdkactivity.Record) { a.Presentation.Title = "Inodes" }))
	})
}

func TestAYesToAnAlertHoldsWhatWasShownAndNotWhetherItIsConfirmed(t *testing.T) {
	for name, until := range map[string]time.Duration{"with an end": time.Hour, "with none": 0} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := speak(t)
				end := time.Time{}
				if until != 0 {
					end = time.Now().Add(until)
				}
				seen := s.seen(t)
				s.say(func(a *sdkactivity.Record) { a.Presentation.Message = "99% full" })
				require.ErrorIs(t, s.list.SnoozeSeen(seen, end, true), problems.ErrChanged)

				seen = s.seen(t)
				s.say(unconfirmed)
				require.NoError(t, s.list.SnoozeSeen(seen, end, true))
			})
		})
	}
}

func TestASnoozedConnectionShowsAgainWhenItsCredentialIsRefused(t *testing.T) {
	for name, until := range map[string]time.Duration{"with an end": time.Hour, "with none": 0} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				failedWith := func(code, detail string) map[string][]resource.ConnectionState {
					one := connection("a", "FAILED")
					one.ReadinessError = &apperror.AppError{Status: 500, Code: code, Detail: detail}
					return map[string][]resource.ConnectionState{"demo": {one}}
				}
				host := hostOf(failedWith("", "The connection did not start."))
				r := list(t)
				source := connections(t, r, host, nil)
				record := r.Snapshot().Records[0]
				say := func(value map[string][]resource.ConnectionState) problems.State {
					host.set(func() { host.value = value })
					source.Changed()
					settle()
					return r.Snapshot().Records[0].State
				}
				end := time.Time{}
				if until != 0 {
					end = time.Now().Add(until)
				}
				seen, ok := r.Seen(record.Source, record.Key)
				require.True(t, ok)
				say(failedWith("", "Something else went wrong."))
				require.ErrorIs(t, r.SnoozeSeen(seen, end, true), problems.ErrChanged, "the yes holds the sentence that was shown")
				seen, ok = r.Seen(record.Source, record.Key)
				require.True(t, ok)
				require.NoError(t, r.SnoozeSeen(seen, end, true))

				require.Equal(t, problems.StateSnoozed, say(failedWith("", "And another.")))
				require.Equal(t, problems.StateOpen, say(failedWith("CREDENTIAL_TARGET_MISMATCH", "")))
			})
		})
	}
}

func TestOnlyThePluginThatDidNotAnswerIsAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{"bad": {connection("a", "FAILED")}, "good": {connection("g", "FAILED")}})
		host.fails["bad"] = true
		connections(t, list(t), host, nil)

		time.Sleep(10 * time.Minute)
		synctest.Wait()

		host.set(func() {
			require.Equal(t, 1, host.reads["good"])
			require.InDelta(t, 14, host.reads["bad"], 4)
			host.reads["bad"] = 0
		})
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		host.set(func() { require.InDelta(t, 10, host.reads["bad"], 1, "the pause grows to a minute and no longer") })
	})
}

func TestAChangeDuringAReadIsOneMoreReadAndNeverASecondBesideIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{"demo": {connection("a", "FAILED")}})
		held := make(chan struct{})
		host.held["demo"] = held
		r := list(t)
		source := connections(t, r, host, nil)

		for range 3 {
			source.Changed()
			settle()
		}
		host.set(func() {
			require.Equal(t, 1, host.reads["demo"], "one read of a plugin at a time")
			delete(host.held, "demo")
		})
		close(held)
		settle()

		host.set(func() { require.Equal(t, 2, host.reads["demo"]) })
	})
}

func TestALateAnswerOfAPluginThatIsListedNoMoreIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{"demo": {connection("a", "FAILED")}})
		held := make(chan struct{})
		host.held["demo"] = held
		r := list(t)
		source := connections(t, r, host, nil)
		listed := host.value
		host.set(func() { host.value = map[string][]resource.ConnectionState{} })
		source.Changed()
		settle()
		// It is listed again with another connection, and the first read answers only now, with what it was asked then.
		host.set(func() { host.value = map[string][]resource.ConnectionState{"demo": {connection("b", "FAILED")}} })
		host.set(func() { delete(host.held, "demo") })
		source.Changed()
		settle()
		host.set(func() { host.value = listed })
		close(held)
		settle()

		require.Equal(t, map[string]problems.State{"name b: Connection failed": problems.StateOpen}, stateOfTitles(r))
	})
}

func TestAPluginThatLeftDuringItsReadIsNotReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{"demo": {connection("a", "FAILED")}})
		held := make(chan struct{})
		host.held["demo"] = held
		r := list(t)
		source := connections(t, r, host, nil)
		source.Changed()
		settle()
		host.set(func() {
			host.value = map[string][]resource.ConnectionState{}
			delete(host.held, "demo")
		})
		source.Changed()
		settle()

		close(held)
		settle()

		require.Empty(t, stateOfTitles(r), "its late answer is dropped")
		host.set(func() { require.Equal(t, 1, host.reads["demo"]) })
	})
}

func TestCloseAsksNoPluginAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{"bad": {connection("a", "FAILED")}})
		host.fails["bad"] = true
		source := connections(t, list(t), host, nil)

		source.Close()
		time.Sleep(time.Hour)
		synctest.Wait()

		host.set(func() { require.Equal(t, 1, host.reads["bad"]) })
	})
}

// A page of a plugin tells an alert too, and cannot say of which plugin it is. That it names none makes it nobody's, and not the host's.
func TestAnAlertIsTheHostsOnlyWhereTheHostToldIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := list(t)
		page, own := alert("1", "unknown", "Your licence ends today"), alert("2", "firing", "Disk")
		page.Source.PluginID, own.Source.PluginID = "", ""
		source := sources.NewAlerts(sources.AlertsConfig{
			Registry: r, PluginName: func(id string) string { return id },
			ConnectionName: func(string, string) (string, bool) { return "", false },
			Records: func() []activity.Record {
				both := held([]sdkactivity.Record{page, own})
				both[0].Via = "page"
				return both
			},
		})
		t.Cleanup(source.Close)
		settle()
		from := map[string]string{}
		for _, record := range r.Snapshot().Records {
			from[record.Title] = record.SourceName
		}
		require.Equal(t, map[string]string{
			"Your licence ends today. Unknown plugin is not reporting, so it is not known whether this is still true.": "Unknown plugin", "Disk": "Omniview",
		}, from)
	})
}

// The row of an alert of a connection that the host lists no such thing as goes to the plugin, and still says whose it is.
func TestAnAlertOfAConnectionThatIsNotListedKeepsWhichItIsOf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := list(t)
		said := alert("1", "firing", "Disk")
		said.Source.ConnectionID = "c-removed"
		alerts(t, r, func() []sdkactivity.Record { return []sdkactivity.Record{said} })

		records := r.Snapshot().Records
		require.Len(t, records, 1)
		assert.Equal(t, problems.SubjectPlugin, records[0].Subject.Kind)
		assert.Equal(t, "c-removed", records[0].Unlisted)
	})
}

// A plugin that is not loaded has no name, so its row says its id: the host says Changed once the plugin has one.
func TestAlertsAreWordedAgainWithAPluginNameThatCameLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := list(t)
		var loaded atomic.Bool
		source := sources.NewAlerts(sources.AlertsConfig{
			Registry: r,
			PluginName: func(id string) string {
				if loaded.Load() {
					return "Demo Plugin"
				}
				return id
			},
			ConnectionName: func(string, string) (string, bool) { return "", false },
			Records: func() []activity.Record {
				return held([]sdkactivity.Record{alert("1", "unknown", "Disk")})
			},
		})
		t.Cleanup(source.Close)
		settle()
		require.Equal(t, "Disk. demo is not reporting, so it is not known whether this is still true.", r.Snapshot().Records[0].Title)

		loaded.Store(true)
		source.Changed()
		settle()

		require.Len(t, r.Snapshot().Records, 1)
		assert.Equal(t, "Disk. Demo Plugin is not reporting, so it is not known whether this is still true.", r.Snapshot().Records[0].Title)
		assert.Equal(t, "Demo Plugin", r.Snapshot().Records[0].SourceName)
	})
}

func TestAlertsAreWordedAgainWithTheNamesThatWereRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{})
		r := list(t)
		var source atomic.Pointer[sources.Connections]
		said := alert("1", "firing", "Disk\u202e")
		said.Source.ConnectionID = "a"
		worded := sources.NewAlerts(sources.AlertsConfig{
			Registry: r, PluginName: func(id string) string { return id },
			ConnectionName: func(plugin, id string) (string, bool) {
				if held := source.Load(); held != nil {
					return held.Name(plugin, id)
				}
				return "", false
			},
			Records: func() []activity.Record { return held([]sdkactivity.Record{said}) },
		})
		t.Cleanup(worded.Close)
		settle()
		require.Equal(t, "Disk", r.Snapshot().Records[0].Title, "an alert's text is cleaned")

		long := connection("a", "FAILED")
		long.Connection.Name = strings.Repeat("n", 300)
		host.set(func() { host.value = map[string][]resource.ConnectionState{"demo": {long}} })
		made := sources.NewConnections(sources.ConnectionsConfig{
			Registry: r, Listed: host.listed, States: host.read, PluginName: func(id string) string { return id }, Read: worded.Changed,
		})
		t.Cleanup(made.Close)
		source.Store(made)
		settle()
		settle()

		titles := stateOfTitles(r)
		require.Contains(t, titles, strings.Repeat("n", 200)+": Connection failed", "a name is cut where a window cuts it")
		for _, record := range r.Snapshot().Records {
			require.True(t, strings.HasPrefix(record.TargetName, "nnn"), "the alert names the connection once it is read")
		}
	})
}

func plugins(t *testing.T, encoded string) []devtools.Plugin {
	t.Helper()
	var out []devtools.Plugin
	require.NoError(t, json.Unmarshal([]byte(encoded), &out))
	return out
}

func TestAProblemThatABuildFixedCoolsAndAStoppedOrUnlinkedPluginLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		held := plugins(t, `[
			{"id":"a","name":"A","phase":"failed","problems":[{"source":"vite","severity":"error","message":"one"}]},
			{"id":"b","name":"B","phase":"failed","problems":[{"source":"vite","severity":"error","message":"two"}]},
			{"id":"c","name":"C","phase":"failed","problems":[{"source":"vite","severity":"error","message":"three"}]}]`)
		r := list(t)
		source := linked(t, r, func() []devtools.Plugin {
			mu.Lock()
			defer mu.Unlock()
			return held
		})

		mu.Lock()
		fixed, stopped := held[0], held[2]
		fixed.Phase, fixed.Problems = "ready", nil
		stopped.Phase, stopped.Problems = "stopped", nil
		held = []devtools.Plugin{fixed, stopped}
		mu.Unlock()
		source.Changed()
		settle()

		require.Equal(t, map[string]problems.State{"A: one": problems.StateResolving}, stateOfTitles(r))
	})
}

func TestTheProblemsOfALinkedPluginAreBoundedCleanedAndEachARow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		many := make([]string, 0, 600)
		for i := range 600 {
			many = append(many, fmt.Sprintf(`{"severity":"error","message":"m%d"}`, i))
		}
		long := strings.Repeat("x", 5000)
		held := plugins(t, `[
			{"id":"many","name":"Many","problems":[`+strings.Join(many, ",")+`]},
			{"id":"alike","name":"Alike","problems":[{"message":"same"},{"message":"same"}]},
			{"id":"odd","name":"Odd\u202e","problems":[{"message":"a\u202eb","location":"c\u202ed","source":"e\u202ef"}]},
			{"id":"long","name":"Long","problems":[{"message":"`+long+`","location":"`+long+`","source":"`+long+`"}]}]`)
		r := list(t)
		linked(t, r, func() []devtools.Plugin { return held })

		count := map[string]int{}
		for _, record := range r.Snapshot().Records {
			count[record.Subject.Plugin]++
			switch record.Subject.Plugin {
			case "odd":
				require.Equal(t, "Odd: ab (cd)", record.Title)
				require.Equal(t, "ef error", record.Label)
			case "long":
				require.Equal(t, "Long: "+strings.Repeat("x", 762), record.Title, "cut by the list's bound of a title")
				require.LessOrEqual(t, len(record.Label), 32+len(" error"))
			}
		}
		require.Equal(t, map[string]int{"many": 500, "alike": 2, "odd": 1, "long": 1}, maps.Clone(count))
	})
}

func TestWhatIsSaidOfAConnectionIsCleaned(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failed := connection("a", "FAILED")
		failed.Connection.Name = "na\u202eme\nof"
		failed.ReadinessError = &apperror.AppError{Status: 500, Detail: "det\u202eail"}
		r := list(t)
		connections(t, r, hostOf(map[string][]resource.ConnectionState{"demo": {failed}}), nil)

		require.Contains(t, stateOfTitles(r), "nameof: detail")
	})
}
