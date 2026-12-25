package query

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// pod is a problem of one thing that has an owner.
func pod(name, owner, check, connection, namespace string) problems.Record {
	return problems.Record{
		Key: check + "/" + connection + "/" + namespace + "/" + name, Severity: severity.Error, Label: check,
		Title: name + " cannot start.", SourceName: "Fixture", TargetName: name,
		Subject: problems.Subject{Kind: problems.SubjectResource, Plugin: "fixture-plugin", Connection: connection, AddressKey: name},
		Labels:  map[string]string{"check": check, "type": "pods", "scope.namespace": namespace, "owner": owner},
	}
}

type published map[string][]problems.Record

// publish says each connection's records anew.
func (p published) publish(r *problems.Registry, connection string, records ...problems.Record) {
	p[connection] = append(p[connection], records...)
	r.Publish(problems.Source{Name: "checks", Plugin: "fixture-plugin", Connection: connection}, p[connection], nil)
}

func folded(t *testing.T, r *problems.Registry, text, cursor string, limit int) Answer {
	t.Helper()
	q, err := Parse(text, time.Now(), time.UTC)
	require.NoError(t, err)
	q.Fold = true
	answer, err := Search(r.Snapshot(), all(), q, cursor, limit)
	require.NoError(t, err)
	return answer
}

// shown is each row as "target xN".
func shown(answer Answer) []string {
	out := make([]string, len(answer.Rows))
	for i, row := range answer.Rows {
		count := 1
		if i < len(answer.Folds) {
			count = answer.Folds[i].Count
		}
		out[i] = row.TargetName + " x" + string(rune('0'+count))
	}
	return out
}

func TestTheProblemsOfOneOwnerAreOneRowAndCountOnce(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	said := published{}
	said.publish(r, "c1",
		pod("web-a", "web", "pull", "c1", "shop"), pod("web-b", "web", "pull", "c1", "shop"),
		pod("web-c", "web", "pull", "c1", "shop"), pod("api-a", "api", "pull", "c1", "shop"),
		// Each of these differs in one thing: the check, the namespace.
		pod("web-d", "web", "loop", "c1", "shop"), pod("web-e", "web", "pull", "c1", "lab"),
		// What has no owner is never folded, though two of them are alike.
		pod("lone-a", "", "pull", "c1", "shop"), pod("lone-b", "", "pull", "c1", "shop"),
	)
	said.publish(r, "c2", pod("web-f", "web", "pull", "c2", "shop"))

	answer := folded(t, r, "", "", 0)
	assert.ElementsMatch(t, []string{"api-a x1", "lone-a x1", "lone-b x1", "web-a x3", "web-d x1", "web-e x1", "web-f x1"}, shown(answer))
	// The totals and the chips count problems, not rows.
	assert.Equal(t, 9, answer.Total)
	assert.Equal(t, []Count{{"error", 9}}, answer.Facets.Severity)
	assert.Equal(t, 9, answer.Badge)
}

func TestAFoldedRowIsOneRowOfAPageAndKeepsItsPlace(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	said := published{}
	said.publish(r, "c1", pod("api", "", "pull", "c1", "shop"), pod("web-b", "web", "pull", "c1", "shop"), pod("zed", "", "pull", "c1", "shop"))
	one := folded(t, r, "", "", 0)
	require.Equal(t, []string{"api x1", "web-b x1", "zed x1"}, shown(one))

	// A second and a third thing of the owner leave the row where it was, though their names sort elsewhere.
	said.publish(r, "c1", pod("aaa", "web", "pull", "c1", "shop"))
	require.Equal(t, []string{"api x1", "aaa x2", "zed x1"}, shown(folded(t, r, "", "", 0)))
	said.publish(r, "c1", pod("zzz", "web", "pull", "c1", "shop"))
	require.Equal(t, []string{"api x1", "aaa x3", "zed x1"}, shown(folded(t, r, "", "", 0)))

	// A limit counts rows, and a cursor is past the whole of a folded one, also of a thing that joins between two pages.
	first := folded(t, r, "", "", 2)
	require.Equal(t, []string{"api x1", "aaa x3"}, shown(first))
	require.NotEmpty(t, first.Cursor)
	said.publish(r, "c1", pod("zzzz", "web", "pull", "c1", "shop"))
	next := folded(t, r, "", first.Cursor, 2)
	assert.Equal(t, []string{"zed x1"}, shown(next))
	assert.Empty(t, next.Cursor)
}

func TestAFoldedRowListsItsMembersAndHonoursTheSearch(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	said := published{}
	said.publish(r, "c1", pod("web-b", "web", "pull", "c1", "shop"), pod("web-a", "web", "pull", "c1", "shop"), pod("web-c", "web", "pull", "c1", "shop"))
	source := problems.Source{Name: "checks", Plugin: "fixture-plugin", Connection: "c1"}
	require.NoError(t, r.Snooze(source, said["c1"][0].Key, time.Time{}))

	// One that was snoozed is in neither the count of the row nor its members, and is found by searching for it.
	answer := folded(t, r, "-is:snoozed", "", 0)
	require.Equal(t, []string{"web-a x2"}, shown(answer))
	assert.Equal(t, 2, answer.Total)
	assert.Equal(t, []string{"web-b x1"}, shown(folded(t, r, "is:snoozed", "", 0)))

	require.NotEmpty(t, answer.Rows[0].Group)
	q, err := Parse("-is:snoozed", time.Now(), time.UTC)
	require.NoError(t, err)
	q.Group = answer.Rows[0].Group
	members, err := Search(r.Snapshot(), all(), q, "", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"web-a x1", "web-c x1"}, shown(members))

	// A row whose members stand differently is open.
	require.NoError(t, r.Unsnooze(source, said["c1"][0].Key))
	require.NoError(t, r.Snooze(source, said["c1"][1].Key, time.Time{}))
	mixed := folded(t, r, "", "", 0)
	require.Len(t, mixed.Folds, 1)
	assert.Equal(t, problems.StateOpen, mixed.Folds[0].State)
}
