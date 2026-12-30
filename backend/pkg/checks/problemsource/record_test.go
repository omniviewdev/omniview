package problemsource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type names struct{ Host }

func (names) TypeNamed(string, string, string) string { return "" }

func (names) TypeNames(string, string, string) [3]string { return [3]string{"Widget"} }

func (names) Suggestible(_, _, borrower, _ string) []string {
	if borrower == "acme" {
		return []string{"scale"}
	}
	return nil
}

func TestAFindingsTextIsDrawnAsOneCleanLine(t *testing.T) {
	s := New(Config{Host: names{}})
	found := checks.Finding{ID: "1", Check: "demo/wid\u202eget", Message: "one\u202e \ntwo\u2028"}

	record := s.finding(connection{plugin: "demo", id: "c1"}, &found, checks.LoadedCheck{})

	assert.Equal(t, "one two", record.Title)
	assert.Equal(t, "demo/widget", record.Label)
}

func TestAFindingsMarksAndEvidenceReachItsRecord(t *testing.T) {
	s := New(Config{Host: names{}})
	of := connection{plugin: "demo", id: "c1"}
	part := &resourcev2.Part{}
	found := checks.Finding{
		ID: "1", Check: "demo/widget", Type: "widget", Key: "one", Part: part, State: checks.StateSuppressed,
		Stale: &checks.Stale{}, Evidence: []check.EvidenceItem{{Name: "status"}},
	}

	record := s.finding(of, &found, checks.LoadedCheck{})

	assert.Equal(t, problems.StateSuppressed, record.State)
	assert.True(t, record.Stale)
	assert.Same(t, part, record.Subject.Part)
	require.NotEmpty(t, record.EvidenceDigest)
	other := found
	other.Evidence = []check.EvidenceItem{{Name: "other"}}
	assert.NotEqual(t, record.EvidenceDigest, s.finding(of, &other, checks.LoadedCheck{}).EvidenceDigest)
}

// A row offers a fix where the check declares one that runs: a fix that a person carries out is not one.
func TestARecordSaysThatItsCheckHasAFixThatRuns(t *testing.T) {
	s := New(Config{Host: names{}})
	of := connection{plugin: "demo", id: "c1"}
	found := checks.Finding{ID: "1", Check: "demo/widget", Type: "widget", Key: "one"}
	declaring := func(fixes ...check.Fix) bool {
		var loaded checks.LoadedCheck
		loaded.Data.Fixes = fixes
		return s.finding(of, &found, loaded).Fixable
	}

	assert.False(t, declaring())
	assert.False(t, declaring(check.Fix{ID: "by-hand"}))
	assert.True(t, declaring(check.Fix{ID: "by-hand"}, check.Fix{ID: "scale", Action: &check.ActionRef{Plugin: "demo"}}))
}

// On a type that is lent, only an action that the connection's plugin names is offered to the plugin it names it for.
func TestARowOfALentTypeHasAFixOnlyWhereTheActionIsNamed(t *testing.T) {
	s := New(Config{Host: names{}})
	of := connection{plugin: "demo", id: "c1"}
	declaring := func(plugin, action string) bool {
		var loaded checks.LoadedCheck
		loaded.Data.Fixes = []check.Fix{{ID: "fix", Action: &check.ActionRef{Plugin: "demo", ID: action}}}
		return s.finding(of, &checks.Finding{ID: "1", Check: plugin + "/widget", Plugin: plugin, Type: "widget", Key: "one"}, loaded).Fixable
	}

	assert.True(t, declaring("acme", "scale"))
	assert.False(t, declaring("acme", "other"))
	assert.False(t, declaring("borrower-with-no-write", "scale"))
	assert.True(t, declaring("demo", "other"))
}
