package views_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/problems/views"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

type served struct {
	off bool
	// lost are the connections that are not connected.
	lost map[string]bool
}

func (s served) Connected(_, connection string) bool { return !s.off && !s.lost[connection] }
func (s served) Serves(string, string) bool          { return !s.off }

type rig struct {
	list  *problems.Registry
	owner *views.Owner

	mu      sync.Mutex
	listed  map[string][]string
	reads   []desktop.Read
	rebuilt func()
}

func rigOf(t *testing.T, host served) *rig {
	t.Helper()
	r := &rig{list: problems.New(nil)}
	t.Cleanup(r.list.Close)
	r.owner = views.New(views.Config{
		Registry: r.list, Host: host, Boundary: invocation.NewBoundary(nil),
		Listed: func() map[string][]string { return r.listed },
		Checks: func() ([]desktop.Read, bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			checking := false
			for _, one := range r.reads {
				checking = checking || !one.Answered
			}
			return r.reads, checking
		},
		FollowChecks: func(rebuilt func()) func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.rebuilt = rebuilt
			return func() {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.rebuilt = nil
			}
		},
	})
	return r
}

// say publishes one row about a connection of plugin.
func (r *rig) say(source, plugin, key string, level severity.Severity) {
	r.list.Publish(problems.Source{Name: source, Plugin: plugin, Connection: "c1"}, []problems.Record{{
		Key: key, Severity: level, Label: "Label " + key, Title: "Title " + key, EvidenceDigest: "DIGEST",
		Labels:  map[string]string{"owner": "EVIDENCE"},
		Subject: problems.Subject{Kind: problems.SubjectConnection, Plugin: plugin, Connection: "c1"},
	}}, nil)
}

func (r *rig) read(t *testing.T, binding viewdata.ProblemsBinding) viewdata.ProblemsPayload {
	t.Helper()
	reader, err := r.owner.Reader(t.Context(), windowAudience(), binding)
	require.NoError(t, err)
	out, err := reader.Read(t.Context(), false)
	require.NoError(t, err)
	return out
}

func windowAudience() access.Audience {
	return access.AudienceOf(invocation.NewScope(invocation.KindWindow).Principal())
}

func titles(payload viewdata.ProblemsPayload) []string {
	out := make([]string, len(payload.Rows))
	for i := range payload.Rows {
		out[i] = payload.Rows[i].Title
	}
	return out
}

func TestAViewReadsTheRowsOfItsSearchInTheOrderOfTheList(t *testing.T) {
	r := rigOf(t, served{off: false, lost: nil})
	r.say("alerts", "acme", "a", severity.Warning)
	r.say("alerts", "other", "b", severity.Error)

	all := r.read(t, viewdata.ProblemsBinding{Limit: 50})
	assert.Equal(t, []string{"Title b", "Title a"}, titles(all))
	assert.Equal(t, 2, all.Total)

	assert.Equal(t, []string{"Title b"}, titles(r.read(t, viewdata.ProblemsBinding{Filter: "severity:>=error", Limit: 50})))

	cut := r.read(t, viewdata.ProblemsBinding{Limit: 1})
	assert.Len(t, cut.Rows, 1)
	assert.Equal(t, 2, cut.Total)

	encoded, err := json.Marshal(all)
	require.NoError(t, err)
	for _, kept := range []string{"DIGEST", "EVIDENCE", "evidence", "labels"} {
		assert.NotContains(t, string(encoded), kept)
	}
}

func TestAPluginsViewReadsItsOwnPluginOnly(t *testing.T) {
	r := rigOf(t, served{off: false, lost: nil})
	r.say("alerts", "acme", "a", severity.Warning)
	r.say("alerts", "other", "b", severity.Error)
	r.reads = []desktop.Read{{Plugin: "other", Connection: "c1"}}

	for _, filter := range []string{"", "plugin:other", "-plugin:acme"} {
		got := r.read(t, viewdata.ProblemsBinding{Plugin: "acme", Filter: filter, Limit: 50})
		assert.NotContains(t, strings.Join(titles(got), " "), "Title b", filter)
		assert.LessOrEqual(t, got.Total, 1, filter)
		assert.False(t, got.Checking, "another plugin's connection is not its concern: "+filter)
	}
	assert.True(t, r.read(t, viewdata.ProblemsBinding{Plugin: "other", Limit: 50}).Checking)
	assert.True(t, r.read(t, viewdata.ProblemsBinding{Limit: 50}).Checking)
}

func TestAViewReadsNothingOfAConnectionThatChecksDoNotServe(t *testing.T) {
	r := rigOf(t, served{off: true, lost: nil})
	r.say("checks", "acme", "f:one", severity.Error)

	got := r.read(t, viewdata.ProblemsBinding{Limit: 50})

	assert.Empty(t, got.Rows)
	assert.Zero(t, got.Total)
}

// An empty answer is not all of it where a connection is not read: not connected, its checks off, or not seen since a
// time.
func TestAViewIsToldWhichConnectionsAreNotRead(t *testing.T) {
	r := rigOf(t, served{off: false, lost: map[string]bool{"c2": true}})
	r.listed = map[string][]string{"acme": {"c1", "c2"}, "other": {"c1", "c3"}}
	r.reads = []desktop.Read{{Plugin: "acme", Connection: "c1", Answered: true, Off: true}, {Plugin: "other", Connection: "c1", Answered: true}}
	// A plugin that stopped lists no connection any more: what was not read of it is still not read.
	r.list.Watching("gone", "c9", problems.Watched, time.Now())
	r.list.Watching("gone", "c9", problems.NotReadable, time.Now())

	// c2 is not connected, c1 of acme has its checks off, and c9 is not read.
	assert.Equal(t, 3, r.read(t, viewdata.ProblemsBinding{Limit: 50}).Unread)
	assert.Equal(t, 2, r.read(t, viewdata.ProblemsBinding{Plugin: "acme", Limit: 50}).Unread)
	assert.Zero(t, r.read(t, viewdata.ProblemsBinding{Plugin: "third", Limit: 50}).Unread)
}

func TestARowIsNamedWithoutItsKey(t *testing.T) {
	r := rigOf(t, served{off: false, lost: nil})
	r.say("alerts", "acme", "SECRETKEY", severity.Error)
	r.say("alerts", "acme", "other", severity.Error)

	rows := r.read(t, viewdata.ProblemsBinding{Limit: 50}).Rows

	require.Len(t, rows, 2)
	assert.NotEqual(t, rows[0].ID, rows[1].ID)
	for _, row := range rows {
		decoded, err := base64.RawURLEncoding.DecodeString(row.ID)
		require.NoError(t, err)
		assert.NotContains(t, string(decoded), "alerts")
		assert.NotContains(t, string(decoded), "SECRETKEY")
	}
}

func TestAViewIsToldOfChangesOnceInAPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t, served{off: false, lost: nil})
		reader, err := r.owner.Reader(t.Context(), windowAudience(), viewdata.ProblemsBinding{Limit: 50})
		require.NoError(t, err)
		told := 0
		stop := reader.Follow(func() { told++ }, func() { t.Error("no authority ends") })

		for range 20 {
			r.say("alerts", "acme", "a", severity.Warning)
			r.say("alerts", "acme", "b", severity.Error)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		assert.Equal(t, 1, told)

		// A rebuild from the checks that adds no row is news of what is not checked.
		r.mu.Lock()
		rebuilt := r.rebuilt
		r.mu.Unlock()
		rebuilt()
		time.Sleep(time.Second)
		synctest.Wait()
		assert.Equal(t, 2, told)

		stop()
		r.say("alerts", "acme", "c", severity.Error)
		time.Sleep(time.Second)
		synctest.Wait()
		assert.Equal(t, 2, told)
		reader.Close()
	})
}

func TestOnlyAPersonAndAPluginsPageReadThroughAView(t *testing.T) {
	r := rigOf(t, served{off: false, lost: nil})
	agent := access.AudienceOf(invocation.NewScope(invocation.KindAgent).Principal())

	_, err := r.owner.Reader(t.Context(), agent, viewdata.ProblemsBinding{Limit: 50})
	require.Error(t, err)

	_, err = r.owner.Admit(invocation.NewScope(invocation.KindAgent).Context(context.Background()), viewdata.ProblemsBinding{Limit: 50})
	require.Error(t, err, "an agent with no authorizer is refused")
	_, err = r.owner.Admit(invocation.NewScope(invocation.KindWindow).Context(context.Background()), viewdata.ProblemsBinding{Limit: 50})
	require.NoError(t, err)
}
