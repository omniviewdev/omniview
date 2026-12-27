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
