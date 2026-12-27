package desktop_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

type windows struct {
	mu     sync.Mutex
	refuse error
	// scope is the one of the window that calls, and admitted is run after each admission.
	scope    *invocation.Scope
	admitted func()
	ends     func(invocation.WindowIdentity, *invocation.Scope)
}

func newWindows() *windows { return &windows{scope: invocation.NewScope(invocation.KindWindow)} }

func (w *windows) AdmitCaller(context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var identity invocation.WindowIdentity
	w.mu.Lock()
	scope, err, then := w.scope, w.refuse, w.admitted
	w.mu.Unlock()
	if then != nil {
		then()
	}
	return identity, scope, err
}

func (w *windows) OnScopeRetire(ends func(invocation.WindowIdentity, *invocation.Scope)) {
	w.ends = ends
}

// open makes the window that calls another one, and answers its scope.
func (w *windows) open() *invocation.Scope {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.scope = invocation.NewScope(invocation.KindWindow)
	return w.scope
}

func (w *windows) close(scope *invocation.Scope) {
	var identity invocation.WindowIdentity
	w.ends(identity, scope)
}

type host struct {
	mu                 sync.Mutex
	connected, serving bool
}

func (h *host) Connected(string, string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.connected
}

func (h *host) Serves(string, string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.serving
}

// reading is what the checks read, as the test says it.
type reading struct {
	mu       sync.Mutex
	read     []desktop.Read
	checking bool
	// lagging is the connection whose checks the list is behind, as "plugin/connection".
	lagging string
	// rechecked is what the service asked to be called with.
	rechecked func()
}

func (r *reading) lags(of string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lagging = of
}

func (r *reading) behind(plugin, connection string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lagging == plugin+"/"+connection
}

func (r *reading) follow(rechecked func()) func() {
	r.rechecked = rechecked
	return func() {}
}

func (r *reading) now() ([]desktop.Read, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.read, r.checking
}

func (r *reading) say(checking bool, read ...desktop.Read) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.read, r.checking = read, checking
}

type rig struct {
	checks   *reading
	registry *problems.Registry
	windows  *windows
	host     *host
	service  *desktop.Service
	mu       sync.Mutex
	events   []string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{checks: &reading{}, registry: problems.New(nil), windows: newWindows(), host: &host{connected: true, serving: true}}
	service, err := desktop.New(desktop.Config{
		Registry: r.registry, Windows: r.windows, Host: r.host, Checks: r.checks.now, FollowChecks: r.checks.follow, Behind: r.checks.behind,
		Emit: func(topic, payload string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.events = append(r.events, topic+" "+payload)
		},
	})
	require.NoError(t, err)
	r.service = service
	t.Cleanup(func() {
		require.NoError(t, service.ServiceShutdown())
		r.registry.Close()
	})
	return r
}

func (r *rig) sent() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

// found publishes a finding and a row that says what was not checked, of one connection.
func (r *rig) found() {
	source := problems.Source{Name: "checks", Plugin: "demo", Connection: "c1"}
	r.registry.Publish(source, []problems.Record{
		{Key: "f:1", Severity: severity.Error, Title: "it failed", Subject: problems.Subject{
			Kind: problems.SubjectResource, Plugin: "demo", Connection: "c1", AddressKey: "one",
		}},
		{Key: "unread", Severity: severity.Info, Title: "not read", Unknown: true},
	}, nil)
}

func (r *rig) titles(t *testing.T) []string {
	t.Helper()
	answer, err := r.service.Search(t.Context(), `{}`)
	require.NoError(t, err)
	titles := []string{}
	for _, row := range answer.Rows {
		titles = append(titles, row.Title)
	}
	return titles
}

const published = `{"source":"plugins","rows":[{"key":"checks:f:1","severity":"error","title":"bad\u202e bundle","subject":{"kind":"plugin","plugin":"demo"}}]}`

func TestSearchGetAndForSubjectServeOnlyWhatStillHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.found()
		require.ElementsMatch(t, []string{"it failed", "not read"}, r.titles(t))
		answer, err := r.service.Search(t.Context(), `{"query":"severity:error"}`)
		require.NoError(t, err)
		require.Equal(t, 1, answer.Open)
		require.Equal(t, "error", answer.Worst)
		id := answer.Rows[0].ID
		subject := `{"plugin":"demo","connection":"c1","addressKey":"one"}`

		// Checks are off on the connection and the list is not told yet.
		r.host.mu.Lock()
		r.host.serving = false
		r.host.mu.Unlock()

		require.Equal(t, []string{"not read"}, r.titles(t))
		_, err = r.service.Get(t.Context(), `{"id":"`+id+`"}`)
		require.Error(t, err)
		of, err := r.service.ForSubject(t.Context(), subject)
		require.NoError(t, err)
		require.Empty(t, of.Rows)

		// The connection is retired.
		r.host.mu.Lock()
		r.host.connected = false
		r.host.mu.Unlock()
		require.Empty(t, r.titles(t))
		gone, err := r.service.Search(t.Context(), `{}`)
		require.NoError(t, err)
		require.Zero(t, gone.Open)
	})
}

// The window's list asks for folded rows: one row says how many it stands for and of what, and its members are asked for by its group.
func TestAFoldedSearchSaysWhatARowStandsForAndListsItsMembers(t *testing.T) {
	r := newRig(t)
	records := make([]problems.Record, 0, 2)
	for _, name := range []string{"web-b", "web-a"} {
		records = append(records, problems.Record{
			Key: "other:" + name, Severity: severity.Error, Label: "Cannot start", Title: name + " cannot start.", TargetName: name,
			Subject: problems.Subject{Kind: problems.SubjectResource, Plugin: "p", Connection: "c", AddressKey: name},
			Labels:  map[string]string{"check": "start", "owner": "web"}, TypeNames: [3]string{"Widget"},
		})
	}
	r.registry.Publish(problems.Source{Name: "checks", Plugin: "p", Connection: "c"}, records, nil)

	answer, err := r.service.Search(t.Context(), `{"fold":true}`)
	require.NoError(t, err)
	require.Len(t, answer.Rows, 1)
	row := answer.Rows[0]
	require.Equal(t, 2, row.Members)
	require.Equal(t, "Widget", row.TypeName)
	require.Equal(t, "web", row.Labels["owner"])
	require.Equal(t, 2, answer.Total)

	members, err := r.service.Search(t.Context(), `{"fold":true,"group":"`+row.Group+`"}`)
	require.NoError(t, err)
	require.Len(t, members.Rows, 2)
	require.Equal(t, []string{"web-a", "web-b"}, []string{members.Rows[0].TargetName, members.Rows[1].TargetName})
	require.Zero(t, members.Rows[0].Members)

	// A search that does not ask for folded rows, as before.
	plain, err := r.service.Search(t.Context(), `{}`)
	require.NoError(t, err)
	require.Len(t, plain.Rows, 2)
}

// A plugin's page must not read an empty list as clean while the list lacks what the checks of its connection say, and is told to read again once it no longer does, though another connection still keeps the checks from having answered.
func TestASearchForAConnectionSaysThatTheListIsBehindItsChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		one := desktop.Read{Plugin: "p", Connection: "c", Answered: true}
		r.checks.say(true, one, desktop.Read{Plugin: "q", Connection: "d"})
		r.checks.lags("p/c")
		behind := func(query string) bool {
			answer, err := r.service.Search(t.Context(), query)
			require.NoError(t, err)
			return answer.Behind
		}
		settle := func() int {
			r.checks.rechecked()
			time.Sleep(time.Second)
			synctest.Wait()
			return r.sent()
		}

		require.True(t, behind(`{"checksOf":{"plugin":"p","connection":"c"}}`))
		require.False(t, behind(`{"checksOf":{"plugin":"q","connection":"d"}}`), "of the connection asked alone")
		require.False(t, behind(`{}`))
		told := settle()
		require.Equal(t, told, settle(), "nothing is told while the list is still behind")

		r.checks.lags("")
		require.Equal(t, told+1, settle(), "that it has caught up is told")
		require.Equal(t, told+1, settle(), "once")
	})
}

// A plugin's page asks for what its own checks found in some of a connection's scopes: not what a person's check found there, nor another plugin's.
func TestASearchNarrowedByItsRequest(t *testing.T) {
	r := newRig(t)
	record := func(name, namespace, check string) problems.Record {
		return problems.Record{
			Key: "other:" + name, Severity: severity.Error, Label: "Cannot start", Title: name + " cannot start.", TargetName: name,
			Subject: problems.Subject{Kind: problems.SubjectResource, Plugin: "p", Connection: "c", AddressKey: name},
			Labels:  map[string]string{"scope.namespace": namespace, "check": check},
		}
	}
	r.registry.Publish(problems.Source{Name: "checks", Plugin: "p", Connection: "c"}, []problems.Record{record("web", "shop", "p/start"), record("db", "data", "p/start"), record("mine", "shop", "user/mine"), record("node", "shop", "karpenter/drift")}, nil)

	answer, err := r.service.Search(t.Context(), `{"checksOf":{"plugin":"p","connection":"c"},"scope":{"dimension":"namespace","values":["shop","nowhere"]}}`)

	require.NoError(t, err)
	require.Len(t, answer.Rows, 1)
	require.Equal(t, "web", answer.Rows[0].TargetName)
	require.Equal(t, 1, answer.Total)
	_, err = r.service.Search(t.Context(), `{"scope":{"dimension":"namespace","values":[]}}`)
	require.Error(t, err)
}

// The request of `ctx.findings.connection` (ui-next/plugins/host/checks/connectionFindings.ts): no note, nothing put away and nothing that is only not known, at most 200 rows and the count of all.
func TestASearchForAPluginsPage(t *testing.T) {
	r := newRig(t)
	source := problems.Source{Name: "checks", Plugin: "p", Connection: "c"}
	records := make([]problems.Record, 0, 205)
	record := func(name string, level severity.Severity) problems.Record {
		return problems.Record{
			Key: "other:" + name, Severity: level, Label: "Cannot start", Title: name + " cannot start.", TargetName: name,
			Subject: problems.Subject{Kind: problems.SubjectResource, Plugin: "p", Connection: "c", AddressKey: name},
			Labels:  map[string]string{"check": "p/start"},
		}
	}
	note, suppressed, unsure := record("note", severity.Info), record("suppressed", severity.Error), record("unsure", severity.Error)
	suppressed.State, unsure.Unknown = problems.StateSuppressed, true
	records = append(records, note, suppressed, unsure, record("snoozed", severity.Error))
	for i := range 201 {
		records = append(records, record("web-"+strconv.Itoa(i), severity.Warning))
	}
	r.registry.Publish(source, records, nil)
	require.NoError(t, r.registry.Snooze(source, "other:snoozed", time.Now().Add(time.Hour)))

	answer, err := r.service.Search(t.Context(), `{"query":"is:open severity:>=warning -is:unknown","limit":200,"fold":true,"checksOf":{"plugin":"p","connection":"c"}}`)

	require.NoError(t, err)
	require.Len(t, answer.Rows, 200)
	require.Equal(t, 201, answer.Total)
	for _, row := range answer.Rows {
		require.Contains(t, row.TargetName, "web-")
	}

	// What it asks beside: how many somebody put away.
	muted, err := r.service.Search(t.Context(), `{"query":"is:snoozed is:suppressed severity:>=warning -is:unknown","limit":1,"checksOf":{"plugin":"p","connection":"c"}}`)

	require.NoError(t, err)
	require.Equal(t, 2, muted.Total)
}

func TestAWindowPublishesItsOwnRowsUntilItCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		_, err := r.service.Publish(t.Context(), published)
		require.NoError(t, err)

		answer, err := r.service.Search(t.Context(), `{}`)
		require.NoError(t, err)
		require.Len(t, answer.Rows, 1)
		require.Equal(t, "bad bundle", answer.Rows[0].Title)
		require.Equal(t, "window:plugins", answer.Rows[0].Source)
		require.Equal(t, "reportedByWindow", answer.Rows[0].Reason)

		// One that the window stopped saying cools, and is the window's all the same.
		_, err = r.service.Publish(t.Context(), `{"source":"plugins","rows":[]}`)
		require.NoError(t, err)
		require.Len(t, r.titles(t), 1)

		r.windows.close(r.windows.scope)

		require.Empty(t, r.titles(t))
	})
}

func TestAPageForgesNoHostRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		long := strings.Repeat("x", 3000)
		for name, request := range map[string]string{
			"the checks":       `{"source":"checks","rows":[]}`,
			"the alerts":       `{"source":"alerts","rows":[]}`,
			"an unknown name":  `{"source":"mine","rows":[]}`,
			"a resource":       `{"source":"plugins","rows":[{"key":"k","severity":"error","subject":{"kind":"resource"}}]}`,
			"a reference":      `{"source":"plugins","rows":[{"key":"k","severity":"error","subject":{"reference":{}}}]}`,
			"no key":           `{"source":"plugins","rows":[{"severity":"error"}]}`,
			"no severity":      `{"source":"plugins","rows":[{"key":"k","severity":"loud"}]}`,
			"a long title":     `{"source":"plugins","rows":[{"key":"k","severity":"error","title":"` + long + `"}]}`,
			"a long label":     `{"source":"plugins","rows":[{"key":"k","severity":"error","label":"` + long + `"}]}`,
			"too many rows":    `{"source":"plugins","rows":[` + strings.Repeat(`{"key":"k","severity":"error"},`, 500) + `{"key":"k","severity":"error"}]}`,
			"an unknown field": `{"source":"plugins","window":"other","rows":[]}`,
		} {
			_, err := r.service.Publish(t.Context(), request)
			require.Error(t, err, name)
			require.NotContains(t, err.Error(), long, name)
		}
		require.Empty(t, r.titles(t))
	})
}

func TestOnlyAWindowReadsTheList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.found()
		r.windows.refuse = errors.New("not a window")
		for name, call := range map[string]func() error{
			"search": func() error { _, err := r.service.Search(t.Context(), `{}`); return err },
			"get":    func() error { _, err := r.service.Get(t.Context(), `{"id":"a"}`); return err },
			"subject": func() error {
				_, err := r.service.ForSubject(t.Context(), `{"plugin":"demo","connection":"c1","addressKey":"one"}`)
				return err
			},
			"publish": func() error { _, err := r.service.Publish(t.Context(), published); return err },
		} {
			require.Error(t, call(), name)
		}
	})
}

func TestManyChangesAreAtMostTenEventsASecondAndCarryNoRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		for range 100 {
			r.found()
			r.registry.Publish(problems.Source{Name: "checks", Plugin: "demo", Connection: "c1"}, nil, []string{"f:1", "unread"})
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(time.Second)
		synctest.Wait()

		require.InDelta(t, 10, r.sent(), 1)
		require.NotContains(t, r.events[0], "it failed")
		time.Sleep(time.Hour)
		synctest.Wait()
		require.InDelta(t, 10, r.sent(), 1)
	})
}

func TestASnoozeIsAskedAndHidesTheProblem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.found()
		entry := desktop.SnoozeEntry(r.service)
		catalog := actions.NewHostCatalog()
		t.Cleanup(catalog.Close)
		require.NoError(t, catalog.RegisterHub(entry))
		answer, err := r.service.Search(t.Context(), `{"query":"severity:error"}`)
		require.NoError(t, err)
		id := answer.Rows[0].ID
		state := func() string {
			row, getErr := r.service.Get(t.Context(), `{"id":"`+id+`"}`)
			require.NoError(t, getErr)
			return row.State
		}

		past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
		for _, input := range []string{`{"id":"nope"}`, `{"id":"` + id + `","until":"` + past + `"}`, `{}`} {
			_, err = entry.Run.Prepare(t.Context(), []byte(input))
			require.Error(t, err, input)
		}
		call, err := entry.Run.Prepare(t.Context(), []byte(`{"id":"`+id+`"}`))
		require.NoError(t, err)
		require.Contains(t, string(call.Arguments), "it failed")
		require.Equal(t, "open", state(), "nothing is hidden before the yes")
		require.NoError(t, call.Commit(t.Context()))
		require.Equal(t, "snoozed", state())

		ending, err := entry.Run.Prepare(t.Context(), []byte(`{"id":"`+id+`","clear":true}`))
		require.NoError(t, err)
		require.NoError(t, ending.Commit(t.Context()))
		require.Equal(t, "open", state())

		showing, err := entry.Run.Prepare(t.Context(), []byte(`{"id":"`+id+`","clear":true}`))
		require.NoError(t, err)
		r.registry.Publish(problems.Source{Name: "checks", Plugin: "demo", Connection: "c1"}, nil, []string{"f:1", "unread"})
		require.ErrorIs(t, call.Commit(t.Context()), actions.ErrNothingWritten)
		require.ErrorIs(t, showing.Commit(t.Context()), actions.ErrNothingWritten)
	})
}

// A list with no row is not yet a list with no problem: the answer says whether the checks still owe their first one, and
// the windows that were told so are told when it has come, though the list itself did not change.
func TestAWindowIsToldWhenTheChecksHaveFirstAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		one := desktop.Read{Plugin: "demo", Connection: "c1"}
		r.checks.say(true, one)
		answer, err := r.service.Search(t.Context(), `{}`)
		require.NoError(t, err)
		require.True(t, answer.Checking)
		require.Equal(t, []desktop.Read{one}, answer.Reads)
		r.checks.rechecked()
		time.Sleep(time.Second)
		synctest.Wait()
		told := r.sent()

		r.checks.say(false, one)
		r.checks.rechecked()
		time.Sleep(time.Second)
		synctest.Wait()
		require.Equal(t, told+1, r.sent(), "the first answer is told")

		r.checks.rechecked()
		time.Sleep(time.Second)
		synctest.Wait()
		require.Equal(t, told+1, r.sent(), "nothing is told while nothing changed")

		r.checks.say(false, one, desktop.Read{Plugin: "demo", Connection: "c2"})
		r.checks.rechecked()
		time.Sleep(time.Second)
		synctest.Wait()
		require.Equal(t, told+2, r.sent(), "another connection that is read is told")
	})
}

// The answer says since when a loss lasts, and none for what a person switched off.
func TestTheAnswerSaysSinceWhenALossLasts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		lost := func() string {
			answer, err := r.service.Search(t.Context(), `{"query":""}`)
			require.NoError(t, err)
			return answer.Lost
		}
		read := func(connection string, missing problems.Why) {
			time.Sleep(time.Minute * 2)
			r.registry.Watching("demo", connection, missing, time.Now())
		}
		read("c1", problems.Watched)
		read("c2", problems.Watched)
		require.Empty(t, lost())

		read("c1", problems.NotReadable)
		since := time.Now().UTC().Format(time.RFC3339Nano)
		read("c2", problems.NotConnected)
		require.Equal(t, since, lost(), "the beginning of the loss that lasts longest")

		read("c1", problems.LeftOff)
		read("c2", problems.PluginOff)
		require.Empty(t, lost())
		read("c2", problems.Watched)
		read("c2", problems.NotConnected)
		require.NotEmpty(t, lost())
		read("c2", problems.Watched)
		require.Empty(t, lost())
	})
}

// A failed connection whose row is not counted in the number is not all read, and every new loss is waited for.
func TestALossIsSaidUnlessItsRowIsCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		lost := func() string {
			answer, err := r.service.Search(t.Context(), `{"query":""}`)
			require.NoError(t, err)
			return answer.Lost
		}
		at := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
		read := func(after time.Duration, missing problems.Why) {
			time.Sleep(after)
			r.registry.Watching("demo", "c1", missing, time.Now())
		}
		read(time.Minute, problems.Watched)
		read(time.Minute, problems.NotConnected)
		since := at()
		source := problems.Source{Name: "connections"}
		r.registry.Publish(source, []problems.Record{{
			Key: "failed", Severity: severity.Error, Title: "It failed.",
			Subject: problems.Subject{Kind: problems.SubjectConnection, Plugin: "demo", Connection: "c1"},
		}}, nil)
		require.Empty(t, lost(), "its row is counted")
		require.NoError(t, r.registry.Snooze(source, "failed", time.Time{}))
		require.Equal(t, since, lost(), "a snoozed row counts nowhere")
		r.registry.Publish(source, nil, []string{"failed"})

		// Back after 2 s and lost again 40 s later: the gap of a moment ago is taken up again, and the loss is new.
		read(time.Minute, problems.Watched)
		read(time.Minute, problems.NotConnected)
		read(2*time.Second, problems.Watched)
		read(40*time.Second, problems.NotConnected)
		require.Equal(t, at(), lost())
		answer, err := r.service.Search(t.Context(), `{"query":""}`)
		require.NoError(t, err)
		require.Equal(t, []desktop.LostConnection{{Plugin: "demo", Connection: "c1"}}, answer.LostConnections)

		// After a sleep it is counted from the wake.
		read(time.Minute, problems.Watched)
		read(2*time.Minute, problems.NotConnected)
		r.registry.Slept()
		time.Sleep(8 * time.Hour)
		r.registry.Woke()
		require.Equal(t, at(), lost())
	})
}
