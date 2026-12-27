package query

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The list of one error and thirty notes, as a window asks for it.
func TestNotesAreNoProblems(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	records := []problems.Record{{Key: "broken", Severity: severity.Error, Title: "It is down."}}
	for i := range 30 {
		records = append(records, problems.Record{Key: "note" + strconv.Itoa(i), Severity: severity.Info, Title: "It may break."})
	}
	// Not known is no note, and a note that somebody made a warning is counted.
	records = append(records,
		problems.Record{Key: "unread", Severity: severity.Info, Unknown: true, Title: "Not checked."},
		problems.Record{Key: "snoozed", Severity: severity.Info, State: problems.StateSnoozed, Title: "It may break."},
		problems.Record{Key: "stale", Severity: severity.Info, Stale: true, Title: "It may break."},
	)
	r.Publish(problems.Source{Name: "checks"}, records, nil)

	search := func(text string) Answer {
		q, err := Parse(text, now, time.UTC)
		require.NoError(t, err)
		answer, err := Search(r.Snapshot(), all(), q, "", 0)
		require.NoError(t, err)
		return answer
	}

	listed := search("-is:snoozed -is:suppressed -is:note")
	assert.Equal(t, 1, listed.Open)
	assert.Equal(t, severity.Error, listed.Worst)
	assert.Equal(t, 31, listed.Notes, "the stale one is behind the chip too")
	assert.Equal(t, 2, listed.Total, "the error and what was not checked")
	assert.Equal(t, 1, listed.Unsure)

	notes := search("is:note -is:snoozed -is:suppressed")
	assert.Equal(t, 31, notes.Total, "the thirty, and the stale one apart")
	assert.Equal(t, 1, notes.Unsure)
	assert.Zero(t, notes.PutAway)
	assert.Equal(t, 1, notes.Open)

	typed := search("severity:info")
	assert.Equal(t, 33, typed.Total)
	assert.Equal(t, 1, typed.PutAway, "a note is put away only by somebody")
}

func TestARaisedNoteIsCounted(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	r.Publish(problems.Source{Name: "checks"}, []problems.Record{{Key: "raised", Severity: severity.Warning, Title: "It may break."}}, nil)
	q, err := Parse("is:note", now, time.UTC)
	require.NoError(t, err)
	answer, err := Search(r.Snapshot(), all(), q, "", 0)
	require.NoError(t, err)
	assert.Zero(t, answer.Total)
	assert.Zero(t, answer.Notes)
	assert.Equal(t, 1, answer.Open)
}

// A cause that is only a note is a note. One that joins a problem and notes is a problem, and its notes are behind the
// chip.
func TestNotesAndCauses(t *testing.T) {
	checks := problems.Source{Name: "checks"}
	ref := func(key string) problems.Ref { return problems.Ref{Source: checks, Key: key} }
	under := func(cause, key string) problems.Link {
		return problems.Link{To: ref(key), From: ref(cause), Kind: problems.LinkCauses}
	}
	thing := func(name, key string) problems.Link {
		return problems.Link{To: ref(key), Thing: &problems.Thing{Key: name, Name: name, TypeName: "Secret"}, Kind: problems.LinkCauses}
	}
	for name, tc := range map[string]struct {
		records     map[string]severity.Severity
		links       []problems.Link
		open, notes int
		listed      []string
		behind      []string
	}{
		"only notes": {
			records: map[string]severity.Severity{"cause": severity.Info, "a": severity.Info, "b": severity.Info},
			links:   []problems.Link{under("cause", "a"), under("cause", "b")},
			notes:   1, listed: []string{}, behind: []string{"cause"},
		},
		"a note causes a problem": {
			records: map[string]severity.Severity{"cause": severity.Info, "a": severity.Error, "b": severity.Info},
			links:   []problems.Link{under("cause", "a"), under("cause", "b")},
			open:    1, notes: 1, listed: []string{"cause"}, behind: []string{"b"},
		},
		"a problem causes a note": {
			records: map[string]severity.Severity{"cause": severity.Error, "b": severity.Info},
			links:   []problems.Link{under("cause", "b")},
			open:    1, notes: 1, listed: []string{"cause"}, behind: []string{"b"},
		},
		"a note causes a note that causes a problem": {
			records: map[string]severity.Severity{"cause": severity.Info, "a": severity.Info, "b": severity.Error},
			links:   []problems.Link{under("cause", "a"), under("a", "b")},
			open:    1, listed: []string{"cause"}, behind: []string{},
		},
		"a problem causes a note that causes a note": {
			records: map[string]severity.Severity{"cause": severity.Error, "a": severity.Info, "b": severity.Info},
			links:   []problems.Link{under("cause", "a"), under("a", "b")},
			open:    1, notes: 1, listed: []string{"cause"}, behind: []string{"a"},
		},
		"a thing with notes only": {
			records: map[string]severity.Severity{"a": severity.Info, "b": severity.Info},
			links:   []problems.Link{thing("tls", "a"), thing("tls", "b")},
			notes:   1, listed: []string{}, behind: []string{"tls"},
		},
		"a thing with a problem and a note": {
			records: map[string]severity.Severity{"a": severity.Error, "b": severity.Info},
			links:   []problems.Link{thing("tls", "a"), thing("tls", "b")},
			open:    1, notes: 1, listed: []string{"tls"}, behind: []string{"b"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := problems.New(nil)
			t.Cleanup(r.Close)
			var records []problems.Record
			for key, step := range tc.records {
				records = append(records, problems.Record{Key: key, Severity: step, Title: "Said.", TargetName: key})
			}
			r.Publish(checks, records, nil)
			r.Link(checks, tc.links, nil)
			for text, want := range map[string][]string{"-is:snoozed -is:suppressed -is:note": tc.listed, "is:note": tc.behind} {
				q, err := Parse(text, now, time.UTC)
				require.NoError(t, err)
				q.Causes = true
				answer, err := Search(r.Snapshot(), all(), q, "", 0)
				require.NoError(t, err)
				keys := []string{}
				for _, record := range answer.Rows {
					keys = append(keys, record.Key)
				}
				assert.Equal(t, want, keys, text)
				assert.Equal(t, len(want), answer.Total, text)
				assert.Equal(t, tc.open, answer.Open, "the number of the tab")
				assert.Equal(t, tc.notes, answer.Notes, "the number of the chip")
				// The chips of severity say what the rows listed are, so that the list finds no note where it has none.
				listedNotes := slices.ContainsFunc(answer.Facets.Severity, func(c Count) bool { return c.Value == "info" })
				assert.Equal(t, text == "is:note" && len(tc.behind) > 0, listedNotes, "the chip info of the facets")
			}
		})
	}
}
