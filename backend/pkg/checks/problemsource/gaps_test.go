package problemsource_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// readers gives the rig a note check and a counted one, and says what each reads.
func readers(t *testing.T, r *rig) []checks.Target {
	t.Helper()
	one := func(id, title string, step severity.Severity) check.Check {
		return check.Check{
			ID: id, Version: "1.0.0", Title: title, Category: check.CategorySecurity, Severity: step,
			Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: "widget"},
			When: "true", Message: "it is so",
		}
	}
	require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{
		one("demo/note", "Anybody has rights", severity.Info), one("demo/fault", "Widget has failed", severity.Error),
	}}}))
	read := func(id, typ string) checks.Target {
		return checks.Target{Check: checks.CheckInfo{ID: id}, Type: typ, Provider: plugin}
	}
	return []checks.Target{read("demo/note", "binding"), read("demo/note", "shared"), read("demo/fault", "shared")}
}

func denied(types ...string) []resource.CheckTypeCoverage {
	out := make([]resource.CheckTypeCoverage, len(types))
	for i, typ := range types {
		out[i] = resource.CheckTypeCoverage{Type: typ, Reason: resource.CheckCoverageDenied}
	}
	return out
}

func TestWhatWasNotCheckedIsNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		reads := readers(t, r)
		said := func(types ...string) *problems.Record {
			r.host.set(func() {
				r.host.coverage = resource.CheckConnectionCoverage{Types: denied(types...), Reads: reads}
			})
			r.changed()
			row := r.rows()["types:denied"]
			require.NotNil(t, row)
			return row
		}

		// Only note checks read it: it is a note.
		only := said("binding")
		assert.Equal(t, "Not checked: 1 type (denied): binding. Checks: Anybody has rights.", only.Title)
		assert.True(t, only.Note())

		// A counted check reads it too: it stays with what could not be evaluated.
		both := said("shared")
		assert.Equal(t, "Not checked: 1 type (denied): shared. Checks: Widget has failed, Anybody has rights.", both.Title)
		assert.True(t, both.Unknown)
		assert.False(t, both.Note())

		// A note check that a person raised is counted.
		reads[0].Severity = severity.Warning
		assert.True(t, said("binding").Unknown)
		reads[0].Severity = ""

		ten := make([]string, 10)
		for i := range ten {
			ten[i] = "t" + strconv.Itoa(i)
		}
		many := said(ten...)
		assert.Equal(t, "Not checked: 10 types (denied): t0, t1, t2, t3, t4, t5, t6, t7, t8, t9.", many.Title)
		assert.True(t, many.Unknown, "what nobody is known to read is not called a note")
	})
}

// Security checks are named first, by the category that they declare, and the row holds the whole list, within its bounds.
func TestSecurityIsNamedFirstAndTheRowHoldsTheWholeList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		var packed []check.Check
		var reads []checks.Target
		for _, id := range []string{"demo/a", "demo/b", "demo/c", "demo/z"} {
			category := check.CategoryReliability
			if id == "demo/z" {
				category = check.CategorySecurity
			}
			packed = append(packed, check.Check{
				ID: id, Version: "1.0.0", Title: "Title of " + id, Category: category, Severity: severity.Info,
				Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: "binding"}, When: "true", Message: "it is so",
			})
			reads = append(reads, checks.Target{Check: checks.CheckInfo{ID: id}, Type: "*", Provider: plugin})
		}
		require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: packed}}))
		said := func(types []string) string {
			r.host.set(func() {
				r.host.named = 0
				r.host.coverage = resource.CheckConnectionCoverage{Types: denied(types...), Reads: reads}
			})
			r.changed()
			return r.rows()["types:denied"].Title
		}
		assert.Equal(t, "Not checked: 1 type (denied): binding. Checks: Title of demo/z, Title of demo/a, Title of demo/b, Title of demo/c.",
			said([]string{"binding"}))

		many := make([]string, 10_000)
		for i := range many {
			many[i] = "t" + strconv.Itoa(100_000+i)
		}
		title := said(many)
		assert.Regexp(t, `^Not checked: 10000 types \(denied\): t100000, .* and \d+ more\. Checks: Title of demo/z, .*demo/c\.$`, title)
		r.host.mu.Lock()
		defer r.host.mu.Unlock()
		assert.LessOrEqual(t, r.host.named, 100, "only the names that are shown are looked up")
	})
}

// The names of the security checks take what room the sentence has, and where that is not enough it says how many of
// the hidden ones are of security.
func TestNoSecurityCheckIsHiddenUncounted(t *testing.T) {
	for name, tc := range map[string]struct {
		count  int
		letter string
		all    bool
	}{
		"ten":                  {count: 10, letter: "x", all: true},
		"ten in a long script": {count: 10, letter: "\u6f22"},
		"thirty":               {count: 30, letter: "x"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				var packed []check.Check
				var reads []checks.Target
				title := func(i int) string { return fmt.Sprintf("Security %02d %s", i, strings.Repeat(tc.letter, 33)) }
				for i := range tc.count {
					id := fmt.Sprintf("demo/s%02d", i)
					packed = append(packed, check.Check{
						ID: id, Version: "1.0.0", Title: title(i), Category: check.CategorySecurity, Severity: severity.Info,
						Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: "binding"}, When: "true", Message: "it is so",
					})
					reads = append(reads, checks.Target{Check: checks.CheckInfo{ID: id}, Type: "*", Provider: plugin})
				}
				require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: packed}}))
				types := make([]string, 20)
				for i := range types {
					types[i] = fmt.Sprintf("a-rather-long-type-name-%02d", i)
				}
				r.host.set(func() {
					r.host.coverage = resource.CheckConnectionCoverage{Types: denied(types...), Reads: reads}
				})
				r.changed()
				assertSecurityNamed(t, r.rows()["types:denied"].Title, tc.count, tc.all, title)
			})
		})
	}
}

// assertSecurityNamed holds that a sentence names all of count security checks, or counts the hidden ones as such.
func assertSecurityNamed(t *testing.T, said string, count int, all bool, title func(int) string) {
	t.Helper()
	assert.LessOrEqual(t, len(said), 768)
	shown := 0
	for i := range count {
		if strings.Contains(said, title(i)) {
			shown++
		}
	}
	if all {
		assert.Equal(t, count, shown, said)
		assert.True(t, strings.HasSuffix(said, title(count-1)+"."), said)
		return
	}
	assert.Positive(t, shown, said)
	assert.True(t, strings.HasSuffix(said, fmt.Sprintf(" and %d more, %d of security.", count-shown, count-shown)), said)
}

func TestASnoozeOfWhatWasNotCheckedHoldsWhileTheSameIsNotChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		reads := readers(t, r)
		say := func(reads []checks.Target, types ...string) problems.State {
			r.host.set(func() {
				r.host.coverage = resource.CheckConnectionCoverage{Types: denied(types...), Reads: reads}
			})
			r.changed()
			return r.rows()["types:denied"].State
		}
		say(reads, "binding")
		source := r.rows()["types:denied"].Source
		require.NoError(t, r.registry.Snooze(source, "types:denied", time.Time{}))
		assert.Equal(t, problems.StateSnoozed, say(reads, "binding"))
		// The words of a plugin may change: what is not checked does not.
		assert.Equal(t, problems.StateSnoozed, say(reads[:1], "binding"))
		assert.Equal(t, problems.StateOpen, say(reads, "binding", "shared"))
	})
}

// Why a type that only another plugin's checks target is not checked is said in words, not by the code of the reason.
func TestWhatIsNotCheckedForWantOfALoanIsSaidInWords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		reads := readers(t, r)
		for _, one := range []struct {
			reason resource.CheckCoverageReason
			words  string
		}{
			{reason: resource.CheckCoverageNotLent, words: "not shared with the plugin of the check"},
			{reason: resource.CheckCoverageNotFollowed, words: "nothing else reads what the check needs"},
		} {
			r.host.set(func() {
				r.host.coverage = resource.CheckConnectionCoverage{Types: []resource.CheckTypeCoverage{{Type: "binding", Reason: one.reason}}, Reads: reads}
			})
			r.changed()

			row := r.rows()["types:"+string(one.reason)]
			require.NotNil(t, row)
			assert.Equal(t, "Not checked: 1 type ("+one.words+"): binding. Checks: Anybody has rights.", row.Title)
		}
	})
}
