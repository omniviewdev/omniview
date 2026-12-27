package query

import (
	"math/rand/v2"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// What the number of the tab says is the number of rows of the list, and what the chip says the number of rows that it
// lists, whatever is linked to what.
func TestTheNumbersAreTheRowsOfTheirSearches(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // The same lists in every run.
	source := problems.Source{Name: "checks"}
	steps := []severity.Severity{severity.Info, severity.Info, severity.Warning, severity.Error}
	search := func(r *problems.Registry, text string) Answer {
		q, err := Parse(text, now, time.UTC)
		require.NoError(t, err)
		q.Causes = true
		answer, err := Search(r.Snapshot(), all(), q, "", 0)
		require.NoError(t, err)
		return answer
	}
	for list := range 2000 {
		r := problems.New(nil)
		records := make([]problems.Record, 2+random.IntN(5))
		for i := range records {
			records[i] = problems.Record{
				Key: strconv.Itoa(i), Severity: steps[random.IntN(len(steps))], Title: "Said.",
				Stale: random.IntN(8) == 0, Unknown: random.IntN(10) == 0,
			}
			if random.IntN(8) == 0 {
				records[i].State = problems.StateSnoozed
			}
		}
		r.Publish(source, records, nil)
		var links []problems.Link
		said := []string{}
		for range random.IntN(6) {
			link := problems.Link{
				To:   problems.Ref{Source: source, Key: strconv.Itoa(random.IntN(len(records)))},
				From: problems.Ref{Source: source, Key: strconv.Itoa(random.IntN(len(records)))},
				Kind: problems.LinkCauses, Weak: random.IntN(8) == 0,
			}
			if random.IntN(6) == 0 {
				link.Kind = problems.LinkPartOf
			}
			if random.IntN(4) == 0 {
				name := "thing" + strconv.Itoa(random.IntN(2))
				link.From, link.Thing = problems.Ref{}, &problems.Thing{Key: name, Name: name, TypeName: "Secret"}
			}
			links = append(links, link)
			from := link.From.Key
			if link.Thing != nil {
				from = link.Thing.Key
			}
			said = append(said, from+">"+link.To.Key+" "+string(link.Kind))
		}
		r.Link(source, links, nil)
		listed, notes := search(r, "-is:snoozed -is:suppressed -is:note"), search(r, "-is:snoozed -is:suppressed is:note")
		described := func() string {
			out := "list " + strconv.Itoa(list) + " links " + strconv.Quote(strconv.Itoa(len(said)))
			for _, one := range records {
				out += "\n" + one.Key + " " + string(one.Severity) + " " + string(one.State) + " stale=" +
					strconv.FormatBool(one.Stale) + " unknown=" + strconv.FormatBool(one.Unknown)
			}
			for _, one := range said {
				out += "\n" + one
			}
			return out
		}
		for _, answer := range []Answer{listed, notes} {
			require.Equal(t, listed.Total-listed.Unsure, answer.Open, "the tab: %s", described())
			require.Equal(t, notes.Total, answer.Notes, "the chip: %s", described())
			require.Len(t, answer.Rows, answer.Total, described())
		}
		infos := func(answer Answer) int {
			for _, one := range answer.Facets.Severity {
				if one.Value == string(severity.Info) {
					return one.Count
				}
			}
			return 0
		}
		require.Zero(t, infos(listed), "no note among the problems: %s", described())
		require.Equal(t, notes.Total-notes.Unsure, infos(notes), "the foot counts rows: %s", described())
		r.Close()
	}
}
