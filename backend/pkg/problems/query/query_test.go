package query

import (
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

//nolint:gochecknoglobals // The one time that the queries are read at.
var now = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

func fixture(t testing.TB) *problems.Registry {
	t.Helper()
	r := problems.New(nil)
	t.Cleanup(r.Close)
	checks := problems.Source{Name: "checks", Plugin: "fixture-plugin", Connection: "c1"}
	r.Publish(checks, []problems.Record{
		{
			Key: "crash", Severity: severity.Error, Category: "Availability", Class: "fixture.widget.crash", Label: "Restarting",
			Title: "Widget a-1 restarts again and again.", SourceName: "Fixture", TargetName: "north",
			Subject:   problems.Subject{Kind: problems.SubjectResource, Plugin: "fixture-plugin", Connection: "c1", AddressKey: "w/a-1"},
			Labels:    map[string]string{"check": "restarts", "type": "widgets", "scope.zone": "a", "team": "Core"},
			FirstSeen: now.Add(-48 * time.Hour), LastSeen: now.Add(-time.Minute), Count: 5,
		},
		{
			Key: "disk", Severity: severity.Warning, Category: "capacity", Class: "fixture.gadget.disk", Label: "Disk filling",
			Title: "Gadget b has little room left.", SourceName: "Fixture", TargetName: "south", Stale: true,
			Labels:    map[string]string{"check": "disk", "type": "gadgets", "scope.zone": "b"},
			FirstSeen: now.Add(-2 * time.Hour), LastSeen: now.Add(-2 * time.Hour), Count: 1,
		},
		{
			Key: "unread", Severity: severity.Info, Category: "coverage", Class: "fixture.unread", Label: "Not checked",
			Title: "Some types could not be read.", SourceName: "Fixture", Unknown: true,
			FirstSeen: now.Add(-time.Hour), LastSeen: now.Add(-time.Hour),
		},
	}, nil)
	r.Publish(problems.Source{Name: "alerts"}, []problems.Record{
		{
			Key: "alert", Severity: severity.Fatal, Label: "Stra\u00dfe", Title: "The plugin stopped.", SourceName: "Other",
			Subject: problems.Subject{Kind: problems.SubjectPlugin, Plugin: "other-plugin"}, State: problems.StateSuppressed,
			FirstSeen: now, LastSeen: now,
		},
	}, nil)
	return r
}

// all is the access of a caller that sees everything.
func all() Access {
	return Access{Record: func(*problems.Record) bool { return true }, Source: func(problems.Source) bool { return true }}
}

func found(t *testing.T, r *problems.Registry, text string) []string {
	t.Helper()
	q, err := Parse(text, now, time.UTC)
	require.NoError(t, err, text)
	answer, err := Search(r.Snapshot(), all(), q, "", 0)
	require.NoError(t, err, text)
	out := []string{}
	for _, record := range answer.Rows {
		out = append(out, record.Key)
	}
	slices.Sort(out)
	return out
}

func TestEveryKey(t *testing.T) {
	r := fixture(t)
	for text, want := range map[string]string{
		"": "alert crash disk unread", "is:open": "crash disk unread", "is:suppressed": "alert", "is:stale": "disk",
		"is:unknown": "unread", "is:snoozed": "", "is:resolving": "", "is:flapping": "", "-is:open": "alert",
		"is:suppressed is:stale": "", "is:open is:stale": "disk", "is:open is:suppressed": "alert crash disk unread",
		"is:open is:unknown": "unread", "is:open is:snoozed": "crash disk unread",
		"severity:error": "crash", "severity:>=warning": "alert crash disk", "severity:>warning": "alert crash",
		"severity:<warning": "unread", "severity:<=warning": "disk unread", "severity:=Fatal": "alert",
		"severity:error severity:info": "crash unread", "severity:>=warning severity:<fatal": "crash disk",
		"category:availability": "crash", "-category:availability": "alert disk unread",
		"class:fixture.widget.crash": "crash", "class:fixture.*": "crash disk unread", "class:*.disk": "disk",
		"class:fixture.?adget.*": "disk",
		"check:disk":             "disk", "source:checks": "crash disk unread", "source:alerts": "alert", "source:other": "alert",
		"plugin:fixture-plugin": "crash disk unread", "plugin:other-plugin": "alert", "connection:c1": "crash disk unread",
		"kind:widgets": "crash", "name:ort": "crash", "name:SOUTH": "disk", "scope.zone:a": "crash", "scope.zone:b": "disk",
		"-scope.zone:a": "alert disk unread", "label.team:core": "crash",
		"since:30m": "alert crash", "since:2026-03-10": "alert crash disk unread", "until:1d": "crash",
		"until:2026-03-09T00:00:00Z": "crash", "since:3h until:30m": "crash disk unread",
		"count:5": "crash", "count:>1": "crash", "count:<=1": "alert disk unread",
		"widget": "crash", "RESTARTS widget": "crash", `"little room"`: "disk", "-widget": "alert disk unread",
		`-"little room"`: "alert crash unread", "strasse": "alert", "filling disk": "disk", "nothing": "",
		"severity:>=warning is:open restarting": "crash",
	} {
		assert.Equal(t, strings.Fields(want), found(t, r, text), "%q", text)
	}
}

func TestRefusedQueries(t *testing.T) {
	for text, want := range map[string]string{
		"caused-by:": "caused-by takes a value", "group:secret": "there is no search key group; text with a colon needs quotes",
		"has:secret": "there is no search key has; text with a colon needs quotes", "causes:secret": "there is no search key causes; text with a colon needs quotes",
		"ns:secret": "there is no search key ns; text with a colon needs quotes", "scope.:secret": "there is no search key scope.; text with a colon needs quotes",
		"is:secret":       "is takes open, suppressed, resolving, snoozed, stale, unknown, flapping, root, symptom or note",
		"severity:secret": "severity takes trace, debug, info, warning, error or fatal, after >=, >, <=, < or nothing",
		"severity:>":      "severity takes trace, debug, info, warning, error or fatal, after >=, >, <=, < or nothing",
		"count:secret":    "count takes a number, after >=, >, <=, < or nothing",
		"since:secret":    "since takes a time, a date or how long ago as 30m, 3h, 2d or 1w",
		"since:20000w":    "since takes a time, a date or how long ago as 30m, 3h, 2d or 1w",
		"category:":       "category takes a value",
		`"secret`:         ErrSyntax.Error(), "secret\x00": ErrSyntax.Error(), "secret \xff": ErrSyntax.Error(),
		strings.Repeat("s", 2049): ErrTooLong.Error(), strings.Repeat("s ", 33): ErrTerms.Error(),
	} {
		_, refused := Parse(text, now, time.UTC)
		require.Error(t, refused, "%.40q", text)
		assert.Equal(t, want, refused.Error(), "%.40q", text)
	}
	_, err := Parse(strings.Repeat("s ", 32), now, time.UTC)
	require.NoError(t, err)
	// A key too long to be one is a word.
	_, err = Parse(strings.Repeat("k", 65)+":v", now, time.UTC)
	require.NoError(t, err)
}

func TestPagesAreWholeWhileRecordsLeave(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	source := problems.Source{Name: "alerts"}
	records := make([]problems.Record, 10_000)
	for i := range records {
		records[i] = problems.Record{
			Key: "k" + strconv.Itoa(i), Severity: severity.All()[i%6], SourceName: "s" + strconv.Itoa(i%7),
			TargetName: []string{"", "t", "T " + strconv.Itoa(i%11)}[i%3], Title: "one",
		}
	}
	r.Publish(source, records, nil)
	q, err := Parse("one", now, time.UTC)
	require.NoError(t, err)

	seen := map[string]bool{}
	gone := map[string]bool{}
	cursor := ""
	for page := 0; ; page++ {
		answer, failed := Search(r.Snapshot(), all(), q, cursor, 500)
		require.NoError(t, failed)
		for _, record := range answer.Rows {
			require.False(t, seen[record.Key], "%s twice", record.Key)
			seen[record.Key] = true
		}
		if answer.Cursor == "" {
			break
		}
		require.Len(t, answer.Rows, 500)
		cursor = answer.Cursor
		// What was given already, the row of the cursor among it, and some of what was not leave.
		left := []string{answer.Rows[0].Key, answer.Rows[499].Key}
		ahead := "k" + strconv.Itoa(page*131%10_000)
		left = append(left, ahead)
		if !seen[ahead] {
			gone[ahead] = true
		}
		rest := make([]problems.Record, 0, len(records))
		records = slices.DeleteFunc(records, func(record problems.Record) bool { return slices.Contains(left, record.Key) })
		r.Publish(source, append(rest, records...), left)
	}
	for i := range 10_000 {
		key := "k" + strconv.Itoa(i)
		assert.Equal(t, !gone[key], seen[key], key)
	}
}

func TestThePageAndItsBounds(t *testing.T) {
	r := fixture(t)
	q, err := Parse("", now, time.UTC)
	require.NoError(t, err)
	for limit, want := range map[int]int{0: 4, -1: 4, 1: 1, 2: 2, 10_000: 4} {
		answer, failed := Search(r.Snapshot(), all(), q, "", limit)
		require.NoError(t, failed)
		assert.Len(t, answer.Rows, want)
		assert.Equal(t, 4, answer.Total)
	}
	for _, cursor := range []string{"not base64 !", strings.Repeat("A", 20_000), base64.RawURLEncoding.EncodeToString(nil) + "="} {
		_, refused := Search(r.Snapshot(), all(), q, cursor, 0)
		require.ErrorIs(t, refused, ErrCursor)
	}
}

// A chip counts what its click lists: the matches that were evaluated, on every page. What could not be evaluated is counted apart, in Unsure.
func TestFacetsCountTheEvaluatedMatches(t *testing.T) {
	r := fixture(t)
	q, err := Parse("severity:>=info", now, time.UTC)
	require.NoError(t, err)
	answer, err := Search(r.Snapshot(), all(), q, "", 1)
	require.NoError(t, err)
	assert.Equal(t, 4, answer.Total)
	assert.Equal(t, 2, answer.Unsure)
	assert.Equal(t, []Count{{"fatal", 1}, {"error", 1}}, answer.Facets.Severity)
	assert.Equal(t, []Count{{"Availability", 1}}, answer.Facets.Category)
	assert.Equal(t, []Count{{"c1", 1}}, answer.Facets.Connection)
	assert.Equal(t, []Count{{"fixture.widget.crash", 1}}, answer.Facets.Class)
	assert.Equal(t, []Count{{"scope.zone:a", 1}}, answer.Facets.Scope)
	// The alert is a fatal that is suppressed, and two could not be confirmed: only the error counts.
	assert.Equal(t, 1, answer.Open)
	assert.Equal(t, severity.Error, answer.Worst)
	// And the warning, whatever the query asks for.
	r.Publish(problems.Source{Name: "devtools"}, []problems.Record{{Key: "w", Severity: severity.Warning, Title: "A warning."}}, nil)
	narrow, err := Parse("severity:fatal", now, time.UTC)
	require.NoError(t, err)
	answer, err = Search(r.Snapshot(), all(), narrow, "", 1)
	require.NoError(t, err)
	assert.Equal(t, 2, answer.Open)
	assert.Equal(t, severity.Error, answer.Worst)
}

// One number for the tab and the foot of the tool: what the unsearched list has, whatever is asked for beside it.
func TestTheOpenOnesAreThoseThatTheUnsearchedListHas(t *testing.T) {
	r := fixture(t)
	r.Publish(problems.Source{Name: "devtools"}, []problems.Record{
		{Key: "w", Severity: severity.Warning, Title: "A warning."}, {Key: "i", Severity: severity.Info, Title: "A note."},
		{Key: "c", Severity: severity.Warning, Title: "It clears.", State: problems.StateResolving},
	}, nil)
	const unsearched = "-is:snoozed -is:suppressed -is:note"
	for _, text := range []string{unsearched, "severity:info", "is:suppressed", "nothing-has-this"} {
		q, err := Parse(text, now, time.UTC)
		require.NoError(t, err)
		answer, err := Search(r.Snapshot(), all(), q, "", 0)
		require.NoError(t, err)
		assert.Equal(t, 3, answer.Open, text)
		assert.Equal(t, 1, answer.Notes, text)
		if text == unsearched {
			assert.Equal(t, answer.Total-answer.Unsure, answer.Open)
		}
		assert.Equal(t, text == "is:suppressed", answer.PutAway == 1, text)
	}
}

// What was evaluated is listed before what was not, whatever its severity, so that a page full of the latter never hides
// a problem that counts.
func TestWhatIsConfirmedIsListedFirst(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	r.Publish(problems.Source{Name: "checks", Connection: "c1"}, []problems.Record{
		{Key: "s1", Severity: severity.Fatal, Title: "Stale.", Stale: true},
		{Key: "s2", Severity: severity.Error, Title: "Stale.", Stale: true},
		{Key: "u1", Severity: severity.Error, Title: "Unread.", Unknown: true},
		{Key: "w1", Severity: severity.Warning, Title: "Open."},
		{Key: "e1", Severity: severity.Error, Title: "Open."},
		{Key: "i1", Severity: severity.Info, Title: "Open."},
	}, nil)
	q, err := Parse("", now, time.UTC)
	require.NoError(t, err)

	var keys []string
	cursor := ""
	for {
		answer, failed := Search(r.Snapshot(), all(), q, cursor, 2)
		require.NoError(t, failed)
		assert.Equal(t, 6, answer.Total)
		assert.Equal(t, 3, answer.Unsure)
		for _, record := range answer.Rows {
			keys = append(keys, record.Key)
		}
		if cursor = answer.Cursor; cursor == "" {
			break
		}
	}

	assert.Equal(t, []string{"e1", "w1", "i1", "s1", "s2", "u1"}, keys)
}

func FuzzParse(f *testing.F) {
	for _, seed := range []string{"is:open", `severity:>=error "a b" -x`, "scope.zone:a since:2h", "a:b:c", `-"`, "count:<", "::"} {
		f.Add(seed)
	}
	r := fixture(f)
	snapshot := r.Snapshot()
	f.Fuzz(func(t *testing.T, text string) {
		q, err := Parse(text, now, time.UTC)
		if err != nil {
			assert.LessOrEqual(t, len(err.Error()), 128)
			return
		}
		_, err = Search(snapshot, all(), q, "", 1)
		assert.NoError(t, err)
	})
}

func TestNamesAreSearched(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	long := strings.Repeat("l", 100)
	r.Publish(problems.Source{Name: "connections", Plugin: "p"}, []problems.Record{{
		Key: "down", Severity: severity.Error, Label: "Failed", Title: "It did not start.", SourceName: "Fixture Cloud",
		TargetName: "Northern", ConnectionName: "Production east",
		Labels:  map[string]string{"type": "k8s:/pods", strings.Repeat("n", 128): "v", "team." + long: "v"},
		Subject: problems.Subject{Kind: problems.SubjectConnection, Plugin: "p", Connection: "id-1"},
	}}, nil)
	for text, want := range map[string]int{
		"cloud": 1, "northern": 1, `"production east"`: 1, `connection:"production east"`: 1, "connection:id-1": 1,
		"connection:east": 0, "kind:pods": 1, "kind:pod": 1, "kind:k8s:/pods": 1, "kind:od": 0,
		"label." + strings.Repeat("n", 128) + ":v": 1,
	} {
		q, err := Parse(text, now, time.UTC)
		require.NoError(t, err, text)
		answer, err := Search(r.Snapshot(), all(), q, "", 0)
		require.NoError(t, err)
		assert.Equal(t, want, answer.Total, text)
	}
}

func TestADateIsTheDayWhereThePersonIs(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	zone := time.FixedZone("east", 10*60*60)
	// Half past six in the morning of the tenth, there; the evening of the ninth in UTC.
	at := time.Date(2026, 3, 9, 20, 30, 0, 0, time.UTC)
	r.Publish(problems.Source{Name: "alerts"}, []problems.Record{{Key: "a", FirstSeen: at, LastSeen: at}}, nil)
	for text, want := range map[string]int{
		"since:2026-03-10": 1, "until:2026-03-10": 1, "since:2026-03-11": 0, "until:2026-03-09": 0,
	} {
		q, err := Parse(text, now, zone)
		require.NoError(t, err)
		answer, err := Search(r.Snapshot(), all(), q, "", 0)
		require.NoError(t, err)
		assert.Equal(t, want, answer.Total, text)
	}
}

// What the caller may not see is in no row, count, facet, badge or loss.
func TestSearchAnswersOnlyWhatTheCallerSees(t *testing.T) {
	r := fixture(t)
	r.Publish(problems.Source{Name: "devtools"}, []problems.Record{{Key: ""}}, nil)
	q, err := Parse("", now, time.UTC)
	require.NoError(t, err)
	access := Access{
		Record: func(record *problems.Record) bool { return record.Source.Name == "alerts" },
		Source: func(source problems.Source) bool { return source.Name == "alerts" },
	}
	answer, err := Search(r.Snapshot(), access, q, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 1, answer.Total)
	assert.Len(t, answer.Rows, 1)
	assert.Zero(t, answer.Open)
	assert.Empty(t, answer.Worst)
	assert.Zero(t, answer.LeftOut)
	assert.Equal(t, []Count{{"fatal", 1}}, answer.Facets.Severity)
	assert.Empty(t, answer.Facets.Connection)
	for _, access := range []Access{{}, {Record: all().Record}, {Source: all().Source}} {
		_, refused := Search(r.Snapshot(), access, q, "", 0)
		require.ErrorIs(t, refused, ErrNoAccess)
	}
}

// A cursor that is given is taken back, however long the names are; a page holds 500 rows and a facet 50 values.
func TestTheCapsOfAPage(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	source := problems.Source{Name: strings.Repeat("s", 64), Plugin: strings.Repeat("p", 63), Connection: strings.Repeat("c", 3000)}
	records := make([]problems.Record, 600)
	for i := range records {
		records[i] = problems.Record{
			Key: strings.Repeat("\x00", 700) + strconv.Itoa(1000+i), Severity: severity.Error,
			SourceName: strings.Repeat("\u0587", 64), TargetName: strings.Repeat("\ufdfa", 42), Category: "c" + strconv.Itoa(i),
		}
	}
	r.Publish(source, records, nil)
	q, err := Parse("", now, time.UTC)
	require.NoError(t, err)
	answer, err := Search(r.Snapshot(), all(), q, "", 10_000)
	require.NoError(t, err)
	assert.Len(t, answer.Rows, 500)
	assert.Len(t, answer.Facets.Category, 50)
	require.NotEmpty(t, answer.Cursor)
	next, err := Search(r.Snapshot(), all(), q, answer.Cursor, 500)
	require.NoError(t, err)
	assert.Len(t, next.Rows, 100)
}

// A type is found by its own names; one that a record gives by its id only, by the last part of the id, singular or plural.
func TestKindFindsATypeByItsNames(t *testing.T) {
	r := problems.New(nil)
	t.Cleanup(r.Close)
	typed := func(key, typ string, names ...string) problems.Record {
		out := problems.Record{Key: key, Labels: map[string]string{"type": typ}}
		copy(out.TypeNames[:], names)
		return out
	}
	r.Publish(problems.Source{Name: "checks"}, []problems.Record{
		typed("policy", "k8s:networking.k8s.io/networkpolicies"), typed("pod", "core::v1::Pod"), typed("instance", "ec2::Instance"),
		typed("service", "k8s:/services"), typed("ingress", "k8s:networking.k8s.io/ingresses"),
		typed("gadget", "x:y/gdgts", "Gadget", "gadget", "gadgets"),
		// A type that gives its display name alone.
		typed("display", "x:y/one", "Pod"), typed("displayed", "x:y/two", "NetworkPolicy"),
	}, nil)
	for text, want := range map[string]string{
		"kind:networkpolicy": "displayed policy", "kind:NetworkPolicies": "displayed policy", "kind:pods": "display pod", "kind:pod": "display pod",
		"kind:instances": "instance", "kind:service": "service", "kind:servic": "", "kind:ingress": "ingress",
		"kind:gadgets": "gadget", "kind:x:y/gdgts": "gadget", "kind:gdgt": "",
	} {
		assert.Equal(t, strings.Fields(want), found(t, r, text), "%q", text)
	}
}

// A day whose midnight the zone skips is still a day of the calendar.
func TestADateWhoseMidnightDoesNotExist(t *testing.T) {
	zone, missing := time.LoadLocation("America/Santiago")
	require.NoError(t, missing)
	r := problems.New(nil)
	t.Cleanup(r.Close)
	// Half past eleven at night of the fifth there, on the night the clocks skip the midnight of the sixth.
	at := time.Date(2026, 9, 5, 23, 30, 0, 0, zone)
	r.Publish(problems.Source{Name: "alerts"}, []problems.Record{{Key: "a", FirstSeen: at, LastSeen: at}}, nil)
	for text, want := range map[string]int{
		"since:2026-09-05": 1, "since:2026-09-06": 0, "until:2026-09-05": 1, "until:2026-09-04": 0,
	} {
		q, err := Parse(text, now, zone)
		require.NoError(t, err)
		answer, err := Search(r.Snapshot(), all(), q, "", 0)
		require.NoError(t, err)
		assert.Equal(t, want, answer.Total, text)
	}
}
