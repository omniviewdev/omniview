package toolcatalog

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func snapshotOf(entries ...*Entry) Snapshot {
	slices.SortFunc(entries, func(a, b *Entry) int { return strings.Compare(a.ID, b.ID) })
	return Snapshot{Entries: entries, ResourcesComplete: true, ResourcesHost: Proof{Complete: true}, Plugins: map[string]string{"fixture-plugin": "Fixture", "other": "Other"}}
}

// open is the access of a caller that sees everything.
func open() Access {
	return Access{Entry: func(*Entry) bool { return true }, Runs: func(*Entry, string) bool { return true }, Named: func(string, string, string) bool { return true }, Connection: func(string, string, string) bool { return true }}
}

// search is a search that must succeed, with a view that hides nothing.
func search(t *testing.T, s Snapshot, q Query) Result {
	t.Helper()
	result, err := Search(s, open(), q)
	require.NoError(t, err)
	return result
}

func rowIDs(result Result) []string {
	out := make([]string, len(result.Rows))
	for i := range result.Rows {
		out[i] = result.Rows[i].ID
	}
	return out
}

func widget(id, plugin string, effect sdkaction.Effect, connections ...string) *Entry {
	return made(&Entry{ID: id, Plugin: plugin, Lane: LaneOp, Name: "get", Title: "Widget get", Effect: effect, Connections: connections,
		Resource: &ResourceFacet{Type: "t:apps/widgets", Kind: "Widget", ShortNames: []string{"wd"}, Categories: []string{"all"}, ActionsIndexed: true}})
}

func TestSearchMeetsTheCorpus(t *testing.T) {
	corpus := loadRelevanceCorpus(t)
	snapshot := snapshotOf(corpusEntries(corpus)...)
	var judged, whole int
	for _, query := range corpus.Queries {
		result := search(t, snapshot, Query{Text: query.Query, Hint: Hint{Type: query.Context["type"]}, Limit: 0})
		got := rowIDs(result)
		if query.ExpectNone {
			assert.Empty(t, got, query.ID)
			assert.Zero(t, result.Total, query.ID)
			continue
		}
		require.NotEmpty(t, got, query.ID)
		assert.Equal(t, *query.Top1, got[0], "%s %q", query.ID, query.Query)
		judged++
		first := got[:min(3, len(got))]
		if !slices.ContainsFunc(query.Top3, func(id string) bool { return !slices.Contains(first, id) }) {
			whole++
		} else {
			t.Logf("%s: first three are %v, want %v", query.ID, first, query.Top3)
		}
		for _, id := range query.InResults {
			assert.Contains(t, got, id, query.ID)
		}
		for key, want := range query.RequireAll {
			for _, id := range got {
				at := slices.IndexFunc(corpus.Entries, func(c corpusEntry) bool { return c.ID == id })
				assert.True(t, entrySatisfies(corpus.Entries[at], key, want), "%s: %s does not satisfy %s=%s", query.ID, id, key, want)
			}
		}
	}
	assert.GreaterOrEqual(t, 100*whole, 95*judged, "queries with all of their first three: %d of %d", whole, judged)
}

// The keys of one name are any of their values, keys of two names and the arguments of the tool must all hold, and "-"
// takes away.
func TestFilters(t *testing.T) {
	read := widget("a", "fixture-plugin", sdkaction.EffectRead, "c1")
	write := widget("b", "fixture-plugin", sdkaction.EffectWrite, "c2")
	destructive := widget("c", "other", sdkaction.EffectDestructive, "c1", "c2")
	gadget := made(&Entry{ID: "d", Plugin: "other", Lane: LaneHost, Name: "d", Title: "Gadget", Effect: sdkaction.EffectRead})
	snapshot := snapshotOf(read, write, destructive, gadget)
	for name, one := range map[string]struct {
		query Query
		want  []string
	}{
		"plugin":                   {Query{Text: "plugin:fixture-plugin"}, []string{"a", "b"}},
		"two values of a key":      {Query{Text: "effect:read effect:write"}, []string{"a", "d", "b"}},
		"two keys":                 {Query{Text: "plugin:other effect:read"}, []string{"d"}},
		"a key and a word":         {Query{Text: "lane:host gadget"}, []string{"d"}},
		"a negated key":            {Query{Text: "-effect:read"}, []string{"b", "c"}},
		"a negated word":           {Query{Text: "-gadg"}, []string{"a", "b", "c"}},
		"a negated short name":     {Query{Text: "effect:read -wd"}, []string{"d"}},
		"a connection":             {Query{Text: "conn:c2"}, []string{"b", "c"}},
		"a connection spelled out": {Query{Text: "connection:c1"}, []string{"a", "c"}},
		"a kind by its short name": {Query{Text: "kind:WD effect:write"}, []string{"b"}},
		"a kind by its plural":     {Query{Text: "kind:widgets effect:write"}, []string{"b"}},
		"a kind by its type id":    {Query{Text: "kind:t:apps/widgets effect:write"}, []string{"b"}},
		"a category":               {Query{Text: "category:ALL effect:write"}, []string{"b"}},
		"the plugin argument":      {Query{Plugin: "other"}, []string{"d", "c"}},
		"arguments and text":       {Query{Text: "plugin:fixture-plugin", Plugin: "other"}, []string{}},
		"the connection argument":  {Query{Text: "conn:c1", Connection: "c2"}, []string{"c"}},
		"the kind argument":        {Query{Kind: "widget", Text: "effect:write"}, []string{"b"}},
		"the effects argument":     {Query{Effects: []sdkaction.Effect{sdkaction.EffectWrite, sdkaction.EffectDestructive}}, []string{"b", "c"}},
		"the lane argument":        {Query{Lane: LaneHost}, []string{"d"}},
		"a quoted value":           {Query{Text: `plugin:"other" effect:read`}, []string{"d"}},
	} {
		t.Run(name, func(t *testing.T) {
			result := search(t, snapshot, one.query)
			assert.Equal(t, one.want, rowIDs(result))
			assert.Equal(t, len(one.want), result.Total)
		})
	}
}

// Every error is a fixed text: nothing of the query is in it, and nothing of a refused query is ranked.
func TestRefusedQueries(t *testing.T) {
	snapshot := snapshotOf(widget("a", "fixture-plugin", sdkaction.EffectRead, "c1"))
	long := strings.Repeat("\u00e9", 257)
	for name, one := range map[string]struct {
		query Query
		want  error
	}{
		"too long":                {Query{Text: long}, ErrQueryTooLong},
		"ten thousand words":      {Query{Text: strings.Repeat("w ", 10_000)}, ErrQueryTooLong},
		"a long argument":         {Query{Kind: long}, ErrQueryTooLong},
		"an unclosed quote":       {Query{Text: `"secret`}, ErrQuerySyntax},
		"a quote followed":        {Query{Text: `"secret"x`}, ErrQuerySyntax},
		"a control character":     {Query{Text: "sec\x00ret"}, ErrQuerySyntax},
		"not UTF-8":               {Query{Text: "sec\xffret"}, ErrQuerySyntax},
		"a control in a filter":   {Query{Plugin: "a\x1bb"}, ErrQuerySyntax},
		"an unknown effect":       {Query{Text: "effect:secret"}, ErrQueryEffect},
		"an unknown lane":         {Query{Text: "lane:secret"}, ErrQueryLane},
		"an empty value":          {Query{Text: "kind:"}, ErrQueryValue},
		"an empty exclusion":      {Query{Text: `-""`}, ErrQueryValue},
		"an unknown effect given": {Query{Effects: []sdkaction.Effect{"secret"}}, ErrQueryEffect},
		"too many effects":        {Query{Effects: make([]sdkaction.Effect, 9)}, ErrQueryEffect},
		"an unknown lane given":   {Query{Lane: "secret"}, ErrQueryLane},
		"a huge lane":             {Query{Lane: Lane(strings.Repeat("A", 1_000_000))}, ErrQueryTooLong},
		"a huge effect":           {Query{Effects: []sdkaction.Effect{sdkaction.Effect(strings.Repeat("A", 1_000_000))}}, ErrQueryTooLong},
		"a plus before an offset": {Query{Text: "widget", Cursor: "+1.0123456789abcdef0123456789abcdef"}, ErrCursor},
		"a padded offset":         {Query{Text: "widget", Cursor: "01.0123456789abcdef0123456789abcdef"}, ErrCursor},
		"a mark that is not hex":  {Query{Text: "widget", Cursor: "1.0123456789abcdef0123456789abcdeZ"}, ErrCursor},
		"a cursor of no search":   {Query{Text: "widget", Cursor: "secret"}, ErrCursor},
		"a huge offset":           {Query{Text: "widget", Cursor: "999999999999.0123456789abcdef0123456789abcdef"}, ErrCursor},
		"a negative offset":       {Query{Text: "widget", Cursor: "-1.0123456789abcdef0123456789abcdef"}, ErrCursor},
		"a long cursor":           {Query{Text: "widget", Cursor: "1." + strings.Repeat("0", 10_000)}, ErrCursor},
		"a cursor with no query":  {Query{Cursor: "1.0123456789abcdef0123456789abcdef"}, ErrCursor},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := Search(snapshot, open(), one.query)
			require.ErrorIs(t, err, one.want)
			assert.Equal(t, one.want.Error(), err.Error())
			assert.Zero(t, result)
		})
	}
	for _, access := range []Access{{}, {Entry: open().Entry, Runs: open().Runs, Named: open().Named}, {Connection: open().Connection, Runs: open().Runs, Named: open().Named},
		{Entry: open().Entry, Connection: open().Connection, Named: open().Named}, {Entry: open().Entry, Runs: open().Runs, Connection: open().Connection}} {
		_, err := Search(snapshot, access, Query{Text: "widget"})
		require.ErrorIs(t, err, ErrNoView)
	}
}

// The words and the ids are long, so that the budgets of a row and of a page are what bounds a page.
func TestRowsAndPagesKeepTheirBudgets(t *testing.T) {
	connections := make([]string, 7)
	for i := range connections {
		connections[i] = strconv.Itoa(i) + strings.Repeat("c", 199)
	}
	var entries []*Entry
	for i := range 30 {
		id := strconv.Itoa(100+i) + strings.Repeat("i", 297)
		entry := made(&Entry{
			ID: id, Plugin: "fixture-plugin", Lane: LaneAction, Name: "widget", Title: strings.Repeat("\u00c9<&>", 32),
			Summary: strings.Repeat("\u00e9", 160), Effect: sdkaction.EffectRead, Connections: connections,
			Resource: &ResourceFacet{Type: "t", Kind: "Widget"},
		})
		// The builder's merge sets these after the entry is settled.
		entry.MoreConnections = 3
		entries = append(entries, entry)
	}
	snapshot := snapshotOf(entries...)
	snapshot.Gaps = map[Gap]Missing{
		{Plugin: "fixture-plugin", Connection: connections[0], Type: "t"}: MissingActions,
		{Plugin: "fixture-plugin", Connection: "cut", Type: "t"}:          MissingConnections,
	}
	for limit, budget := range map[int]int{0: 3072, 8: 3072, 9: 10_240, 20: 10_240, 1000: 10_240} {
		result := search(t, snapshot, Query{Text: "widget", Limit: limit})
		require.NotEmpty(t, result.Rows, "limit %d", limit)
		wanted := min(max(limit, 0), 20)
		if wanted == 0 {
			wanted = 8
		}
		assert.LessOrEqual(t, len(result.Rows), wanted)
		page := 0
		for _, row := range result.Rows {
			size := rowBytes(t, row)
			assert.LessOrEqual(t, size, 512, "a row")
			page += size + 1
			assert.Len(t, row.ID, 300, "an id is never cut")
			assert.Equal(t, 7, row.ConnectionCount, "the count stays where the ids go")
			assert.True(t, row.ConnectionCountAtLeast)
			assert.True(t, row.NeedsConnection)
			assert.True(t, row.ActionsUnlisted)
		}
		assert.LessOrEqual(t, page+1, budget, "a page of limit %d", limit)
		assert.Equal(t, 30, result.Total)
		assert.NotEmpty(t, result.Cursor)
	}
}

func rowBytes(t *testing.T, row Row) int {
	t.Helper()
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	require.NoError(t, encoder.Encode(row))
	return out.Len() - 1
}

func TestARowSaysOfItsEntry(t *testing.T) {
	entry := widget("a", "fixture-plugin", sdkaction.EffectWrite, "c1", "c2", "c3", "c4", "c5", "c6")
	entry.Summary = "Reads one."
	result := search(t, snapshotOf(entry), Query{Text: "widget"})
	assert.Equal(t, []Row{{
		ID: "a", Title: "Widget get", Summary: "Reads one.", Plugin: "fixture-plugin", Kind: "Widget", Effect: sdkaction.EffectWrite,
		Connections: []string{"c1", "c2", "c3", "c4", "c5"}, ConnectionCount: 6, NeedsConnection: true,
	}}, result.Rows)
	assert.Empty(t, result.Cursor)
	assert.True(t, result.Complete)
}

// paged walks every page of a query and returns the ids in the order they came.
func paged(t *testing.T, s Snapshot, q Query) []string {
	t.Helper()
	var out []string
	for range 1000 {
		result := search(t, s, q)
		out = append(out, rowIDs(result)...)
		if result.Cursor == "" {
			return out
		}
		require.NotEmpty(t, result.Rows)
		q.Cursor = result.Cursor
	}
	t.Fatal("the pages do not end")
	return nil
}

func TestTheCursorWalksEveryHitOnce(t *testing.T) {
	var entries []*Entry
	for i := range 53 {
		entries = append(entries, widget("w"+strconv.Itoa(100+i), "fixture-plugin", sdkaction.EffectRead, "c1"))
	}
	snapshot := snapshotOf(entries...)
	want := make([]string, len(entries))
	for i := range entries {
		want[i] = "w" + strconv.Itoa(100+i)
	}
	for _, limit := range []int{1, 8, 20} {
		assert.Equal(t, want, paged(t, snapshot, Query{Text: "widget", Limit: limit}), "limit %d", limit)
	}
	assert.Equal(t, want, paged(t, snapshot, Query{Text: "effect:read"}))
}

// A cursor holds while what stands before it does: a change after it or of a hidden entry keeps it, and one before it,
// another query or another view ends it.
func TestTheCursorEndsWhereWhatItPassedMoved(t *testing.T) {
	var entries []*Entry
	for i := range 20 {
		entries = append(entries, widget("w"+strconv.Itoa(100+i), "fixture-plugin", sdkaction.EffectRead, "c1"))
	}
	hidden := widget("w000", "other", sdkaction.EffectRead, "c1")
	access := open()
	access.Entry = func(e *Entry) bool { return e.Plugin != "other" }
	query := Query{Text: "widget"}
	first, err := Search(snapshotOf(slices.Clone(entries)...), access, query)
	require.NoError(t, err)
	query.Cursor = first.Cursor
	next := func(changed []*Entry, q Query) error {
		_, refused := Search(snapshotOf(changed...), access, q)
		return refused
	}
	require.NoError(t, next(slices.Clone(entries), query))
	require.NoError(t, next(append(slices.Clone(entries), widget("w999", "fixture-plugin", sdkaction.EffectRead, "c1")), query))
	require.NoError(t, next(append(slices.Clone(entries), hidden), query))
	require.ErrorIs(t, next(append(slices.Clone(entries), widget("w001", "fixture-plugin", sdkaction.EffectRead, "c1")), query), ErrCatalogChanged)
	require.ErrorIs(t, next(slices.Clone(entries[:4]), query), ErrCatalogChanged)
	require.ErrorIs(t, next(slices.Clone(entries), Query{Text: "widgets", Cursor: query.Cursor}), ErrCatalogChanged)
	require.ErrorIs(t, next(slices.Clone(entries), Query{Text: "widget", Kind: "widget", Cursor: query.Cursor}), ErrCatalogChanged)
	require.ErrorIs(t, next(slices.Clone(entries), Query{Text: "widget", Recent: []string{"w119"}, Cursor: query.Cursor}), ErrCatalogChanged)
}

// What the view hides is in no row, total, count or overview, and a connection it keeps back is in none either, also
// where the query names it.
func TestSearchShowsOnlyWhatTheViewAllows(t *testing.T) {
	shown := widget("a", "fixture-plugin", sdkaction.EffectRead, "open", "blocked")
	hidden := widget("b", "other", sdkaction.EffectDestructive, "blocked")
	snapshot := snapshotOf(shown, hidden)
	snapshot.Gaps = map[Gap]Missing{{Plugin: "other"}: MissingEntries}
	access := Access{
		Entry:      func(e *Entry) bool { return e != hidden },
		Runs:       func(_ *Entry, connection string) bool { return connection != "blocked" },
		Named:      open().Named,
		Connection: func(_, _, connection string) bool { return connection != "blocked" },
	}
	result, err := Search(snapshot, access, Query{Text: "widget", Hint: Hint{Connection: "blocked"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, rowIDs(result))
	assert.Equal(t, 1, result.Total)
	assert.Equal(t, []string{"open"}, result.Rows[0].Connections)
	assert.Equal(t, 1, result.Rows[0].ConnectionCount)
	assert.False(t, result.Rows[0].NeedsConnection)
	assert.True(t, result.Complete, "what a hidden plugin left out says nothing")
	result, err = Search(snapshot, access, Query{Text: "conn:blocked"})
	require.NoError(t, err)
	assert.Zero(t, result.Total)
	overview, err := Search(snapshot, access, Query{})
	require.NoError(t, err)
	require.NotNil(t, overview.Overview)
	assert.Equal(t, []OverviewPlugin{{ID: "fixture-plugin", Name: "Fixture"}}, overview.Overview.Plugins)
	assert.Equal(t, 1, overview.Overview.Effects[sdkaction.EffectRead])
	assert.Len(t, overview.Overview.Effects, 1)
	assert.True(t, overview.Complete)
}

func TestComplete(t *testing.T) {
	entry := widget("a", "fixture-plugin", sdkaction.EffectRead, "c1")
	gap := func(plugin, connection string, missing Missing) func(s *Snapshot) {
		return func(s *Snapshot) {
			s.Gaps = map[Gap]Missing{{Plugin: plugin, Connection: connection, Type: "t:apps/widgets"}: missing}
		}
	}
	for name, one := range map[string]struct {
		arrange func(s *Snapshot)
		query   Query
		want    bool
	}{
		"all read":                          {func(*Snapshot) {}, Query{Text: "widget"}, true},
		"still reading":                     {func(s *Snapshot) { s.ResourcesHost = Proof{Reading: true} }, Query{Text: "widget"}, false},
		"a shown connection left out":       {gap("fixture-plugin", "c1", MissingEntries), Query{Text: "nothing"}, false},
		"a shown plugin left out":           {gap("fixture-plugin", "", MissingEntries), Query{Text: "widget"}, false},
		"another plugin left out":           {gap("other", "", MissingEntries), Query{Text: "widget"}, true},
		"a connection cut from an entry":    {gap("fixture-plugin", "c2", MissingConnections), Query{Text: "widget"}, false},
		"a hidden connection cut":           {gap("fixture-plugin", "hidden", MissingConnections), Query{Text: "conn:c1"}, true},
		"the overview is complete":          {func(*Snapshot) {}, Query{}, true},
		"the overview is not":               {func(s *Snapshot) { s.ResourcesHost = Proof{Reading: true} }, Query{}, false},
		"the overview of a connection left": {gap("fixture-plugin", "c2", MissingEntries), Query{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := snapshotOf(entry)
			one.arrange(&snapshot)
			access := open()
			access.Connection = func(plugin, _, connection string) bool { return plugin != "other" && connection != "hidden" }
			result, err := Search(snapshot, access, one.query)
			require.NoError(t, err)
			assert.Equal(t, one.want, result.Complete)
			if result.Overview != nil {
				assert.Equal(t, one.want, result.Overview.Complete)
			}
		})
	}
}

// With no words and no filter the result says what there is.
func TestTheOverview(t *testing.T) {
	var entries []*Entry
	for i := range 40 {
		kind := "Kind" + strconv.Itoa(100+i)
		for j := range 1 + i%3 {
			entries = append(entries, made(&Entry{
				ID: kind + strconv.Itoa(j), Plugin: "fixture-plugin", Lane: LaneOp, Connections: []string{"c1"}, Effect: sdkaction.EffectRead,
				Resource: &ResourceFacet{Type: kind, Kind: kind},
			}))
		}
	}
	entries = append(entries, made(&Entry{ID: "tool", Plugin: "omniview", Lane: LaneHost, Effect: sdkaction.EffectWrite}))
	for _, text := range []string{"", "  ", "the of a"} {
		result := search(t, snapshotOf(entries...), Query{Text: text})
		assert.Empty(t, result.Rows)
		require.NotNil(t, result.Overview, "%q", text)
		overview := result.Overview
		assert.Equal(t, []OverviewPlugin{{ID: "fixture-plugin", Name: "Fixture"}, {ID: "omniview", Name: "omniview"}}, overview.Plugins)
		assert.Equal(t, 79, overview.Lanes[LaneOp])
		assert.Equal(t, 1, overview.Lanes[LaneHost])
		assert.Len(t, overview.Lanes, 2)
		assert.Equal(t, 79, overview.Effects[sdkaction.EffectRead])
		assert.Equal(t, 1, overview.Effects[sdkaction.EffectWrite])
		assert.Len(t, overview.Effects, 2)
		require.Len(t, overview.Kinds, 20)
		assert.Equal(t, OverviewKind{Kind: "Kind102", Entries: 3}, overview.Kinds[0])
		assert.Equal(t, OverviewKind{Kind: "Kind105", Entries: 3}, overview.Kinds[1])
	}
}

func TestTheOverviewKeepsItsBudget(t *testing.T) {
	var entries []*Entry
	snapshot := Snapshot{Plugins: map[string]string{}, ResourcesComplete: true}
	for i := range 30 {
		plugin := "plugin-" + strconv.Itoa(100+i)
		snapshot.Plugins[plugin] = strings.Repeat("\u00c9", 40)
		entries = append(entries, made(&Entry{ID: plugin, Plugin: plugin, Lane: LaneOp, Connections: []string{"c1"}, Effect: sdkaction.EffectRead,
			Resource: &ResourceFacet{Type: "t", Kind: strings.Repeat("\u00e9", 62) + strconv.Itoa(10+i)}}))
	}
	snapshot.Entries = entries
	result := search(t, snapshot, Query{})
	require.NotNil(t, result.Overview)
	encoded, err := json.Marshal(result.Overview)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(encoded), 4096)
	assert.Len(t, result.Overview.Plugins, 30, "the kinds go first")
	assert.NotEmpty(t, result.Overview.Kinds)
	assert.Less(t, len(result.Overview.Kinds), 20)
}

func TestSearchAsksNoSource(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	held(t, b)
	source.mu.Lock()
	reads := source.inventoryReads
	source.mu.Unlock()
	result := search(t, b.Snapshot(), Query{Text: "widgets"})
	assert.NotZero(t, result.Total)
	search(t, b.Snapshot(), Query{})
	source.mu.Lock()
	defer source.mu.Unlock()
	assert.Equal(t, reads, source.inventoryReads)
}

// What is not read of a connection the caller may not see says nothing: not that the answer is incomplete, nor that
// asking again would help.
func TestCompletenessIsOfTheConnectionsTheCallerSees(t *testing.T) {
	shown := widget("a", "fixture-plugin", sdkaction.EffectRead, "c1", "c2")
	access := Access{
		Entry:      func(e *Entry) bool { return e.Plugin == "fixture-plugin" },
		Runs:       func(e *Entry, connection string) bool { return e.Plugin == "fixture-plugin" && connection != "c2" },
		Named:      open().Named,
		Connection: func(plugin, _, connection string) bool { return plugin == "fixture-plugin" && connection != "c2" },
	}
	hidden, other, mine, ours := ConnectionRef{"fixture-plugin", "c2"}, ConnectionRef{"other", "c1"},
		ConnectionRef{"fixture-plugin", "c1"}, ConnectionRef{"fixture-plugin", ""}
	for name, one := range map[string]struct {
		host              Proof
		connections       map[ConnectionRef]Proof
		omitted           ConnectionRef
		complete, reading bool
	}{
		"all read":                       {host: Proof{Complete: true}, complete: true},
		"the host is reading":            {host: Proof{Reading: true}, reading: true},
		"a hidden connection is reading": {host: Proof{Complete: true}, connections: map[ConnectionRef]Proof{hidden: {Reading: true}}, complete: true},
		"a hidden plugin was refused":    {host: Proof{Complete: true}, connections: map[ConnectionRef]Proof{other: {}}, complete: true},
		"a shown connection is reading":  {host: Proof{Complete: true}, connections: map[ConnectionRef]Proof{mine: {Reading: true}}, reading: true},
		"a shown connection was refused": {host: Proof{Complete: true}, connections: map[ConnectionRef]Proof{mine: {}}},
		"a hidden connection left out":   {host: Proof{Complete: true}, omitted: hidden, complete: true},
		"a shown connection left out":    {host: Proof{Complete: true}, omitted: mine},
		"a shown plugin left out":        {host: Proof{Complete: true}, omitted: ours},
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := snapshotOf(shown)
			snapshot.ResourcesHost, snapshot.ResourcesByConnection = one.host, one.connections
			if one.omitted != (ConnectionRef{}) {
				snapshot.Gaps = map[Gap]Missing{{Plugin: one.omitted.Plugin, Connection: one.omitted.Connection}: MissingEntries}
			}
			for _, query := range []Query{{Text: "widget"}, {}} {
				result, err := Search(snapshot, access, query)
				require.NoError(t, err)
				assert.Equal(t, one.complete, result.Complete, "complete")
				assert.Equal(t, one.reading, result.Reading, "reading")
				if result.Overview != nil {
					assert.Equal(t, one.complete, result.Overview.Complete)
					assert.Equal(t, one.reading, result.Overview.Reading)
				}
			}
		})
	}
}

// A row says that actions are unlisted only for a connection that the view returned.
func TestActionsUnlistedIsOfTheConnectionsOfTheRow(t *testing.T) {
	entry := widget("a", "fixture-plugin", sdkaction.EffectRead, "c1", "c2")
	snapshot := snapshotOf(entry)
	snapshot.Gaps = map[Gap]Missing{{Plugin: "fixture-plugin", Connection: "c2", Type: "t:apps/widgets"}: MissingActions}
	for connection, want := range map[string]bool{"c1": false, "c2": true} {
		access := open()
		access.Runs = func(_ *Entry, of string) bool { return of == connection }
		result, err := Search(snapshot, access, Query{Text: "widget"})
		require.NoError(t, err)
		require.Len(t, result.Rows, 1)
		assert.Equal(t, want, result.Rows[0].ActionsUnlisted, connection)
	}
}

// Connection ids are dropped before any word of the entry is, one of them staying: the one the query asks for or the
// caller looks at.
func TestConnectionIDsGoBeforeTheWords(t *testing.T) {
	connections := make([]string, 8)
	for i := range connections {
		connections[i] = "arn:fixture:clusters:region:000000000000:cluster/number-" + strconv.Itoa(i)
	}
	entry := widget("a", "fixture-plugin", sdkaction.EffectRead, connections...)
	entry.Summary = "Reads one widget of a cluster."
	snapshot := snapshotOf(entry)
	row := search(t, snapshot, Query{Text: "widget"}).Rows[0]
	assert.Equal(t, "Widget get", row.Title)
	assert.Equal(t, entry.Summary, row.Summary)
	assert.NotEmpty(t, row.Connections)
	assert.Equal(t, 8, row.ConnectionCount)
	for _, query := range []Query{
		{Text: "conn:" + connections[7]}, {Text: "widget", Connection: connections[7]}, {Text: "widget", Hint: Hint{Connection: connections[7]}},
	} {
		row = search(t, snapshot, query).Rows[0]
		require.NotEmpty(t, row.Connections)
		assert.Equal(t, connections[7], row.Connections[0])
	}
}

// What can never fit a row, its ids being what they are, is not listed, and the answer says that more may be.
func TestAnEntryThatNoRowHoldsIsNotListed(t *testing.T) {
	long := made(&Entry{ID: strings.Repeat("i", 273), Plugin: strings.Repeat("p", 63), Lane: LaneOp, Connections: []string{"c1"}, Title: "Widget",
		Effect: sdkaction.EffectDestructive})
	quoted := made(&Entry{ID: strings.Repeat(`"`, 256), Plugin: "p", Lane: LaneOp, Connections: []string{"c1"}, Title: "Widget", Effect: sdkaction.EffectRead})
	fits := made(&Entry{ID: strings.Repeat("i", 200), Plugin: "fixture-plugin", Lane: LaneOp, Connections: []string{"c1"}, Title: "Widget", Effect: sdkaction.EffectRead,
		Summary: strings.Repeat("s", 160)})
	for _, query := range []Query{{Text: "widget"}, {}} {
		result := search(t, snapshotOf(long, quoted, fits), query)
		assert.False(t, result.Complete)
		if result.Overview != nil {
			assert.Equal(t, 1, result.Overview.Lanes[LaneOp])
			continue
		}
		assert.Equal(t, []string{fits.ID}, rowIDs(result))
		assert.Equal(t, 1, result.Total)
		for _, row := range result.Rows {
			assert.LessOrEqual(t, rowBytes(t, row), 512)
		}
	}
	// One that the view hides says nothing.
	access := open()
	access.Entry = func(e *Entry) bool { return e != long && e != quoted }
	result, err := Search(snapshotOf(long, quoted, fits), access, Query{Text: "widget"})
	require.NoError(t, err)
	assert.True(t, result.Complete)
	assert.Equal(t, []string{fits.ID}, rowIDs(result))
}

// Stored and asked are folded alike.
func TestFiltersFoldBothSides(t *testing.T) {
	entry := made(&Entry{ID: "a", Plugin: "Stra\u00dfe-plugin", Lane: LaneOp, Connections: []string{"c1"}, Title: "Stra\u00dfe", Effect: sdkaction.EffectRead,
		Resource: &ResourceFacet{Type: "x:Stra\u00dfe", Kind: "Gizmo", Categories: []string{"Ma\u00dfe"}}})
	snapshot := snapshotOf(entry)
	for text, want := range map[string]int{
		"type gizmo": 1, "kind:x:Stra\u00dfe": 1, "kind:x:STRASSE": 1, "plugin:Stra\u00dfe-plugin": 1, "category:Ma\u00dfe": 1,
		"category:MASSE": 1, "gizmo -kind:x:Stra\u00dfe": 0, "gizmo -Stra\u00dfe": 0, "gizmo -category:ma\u00dfe": 0,
	} {
		assert.Equal(t, want, search(t, snapshot, Query{Text: text}).Total, text)
	}
}

func TestAWordLosesThePunctuationThatEndsIt(t *testing.T) {
	entry := widget("a", "fixture-plugin", sdkaction.EffectRead, "c1")
	snapshot := snapshotOf(entry)
	for _, text := range []string{"wd.", "widget?", "widget!", "widget,", "kind:widget -gadget."} {
		assert.Equal(t, 1, search(t, snapshot, Query{Text: text}).Total, text)
	}
	assert.Zero(t, search(t, snapshot, Query{Text: "kind:widget -widget."}).Total)
}

// Twenty rows is the most a page has, also where the bytes would hold more, and only 32 recent ids are looked at.
func TestTheBoundsOfRowsAndRecentIDs(t *testing.T) {
	var entries []*Entry
	for i := range 60 {
		entries = append(entries, made(&Entry{ID: "w" + strconv.Itoa(100+i), Plugin: "p", Lane: LaneOp, Connections: []string{"c1"}, Title: "W", Name: "w",
			Effect: sdkaction.EffectRead}))
	}
	snapshot := snapshotOf(entries...)
	assert.Len(t, search(t, snapshot, Query{Text: "w", Limit: 100}).Rows, 20)
	recent := make([]string, 33)
	for i := range recent {
		recent[i] = "none"
	}
	recent[31], recent[32] = "w158", "w159"
	assert.Equal(t, "w158", search(t, snapshot, Query{Text: "w", Recent: recent}).Rows[0].ID)
	recent[31] = "none"
	assert.Equal(t, "w100", search(t, snapshot, Query{Text: "w", Recent: recent}).Rows[0].ID)
}

// Lists are empty and not absent.
func TestNothingFoundIsAnEmptyList(t *testing.T) {
	snapshot := snapshotOf(widget("a", "fixture-plugin", sdkaction.EffectRead))
	result := search(t, snapshot, Query{Text: "nothing"})
	encoded, err := json.Marshal(result.Rows)
	require.NoError(t, err)
	assert.Equal(t, "[]", string(encoded))
	empty := search(t, Snapshot{}, Query{})
	encoded, err = json.Marshal(empty.Overview)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "null")
}

// An overview that leaves plugins out says so, and does not claim to be complete.
func TestAnOverviewThatIsCutSaysSo(t *testing.T) {
	snapshot := Snapshot{Plugins: map[string]string{}, ResourcesComplete: true, ResourcesHost: Proof{Complete: true}}
	for i := range 512 {
		plugin := "plugin-" + strconv.Itoa(1000+i)
		snapshot.Plugins[plugin] = "Name"
		snapshot.Entries = append(snapshot.Entries, made(&Entry{ID: plugin, Plugin: plugin, Lane: LaneOp, Connections: []string{"c1"}, Effect: sdkaction.EffectRead}))
	}
	result := search(t, snapshot, Query{})
	require.NotNil(t, result.Overview)
	assert.Less(t, len(result.Overview.Plugins), 512)
	assert.True(t, result.Overview.Cut)
	assert.False(t, result.Complete)
	encoded, err := json.Marshal(result.Overview)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(encoded), 4096)
}

// A hit holds no more of its connections than a row can list, however many the entry has and however far the page is.
func TestAHitKeepsFiveConnectionsAndTheirCount(t *testing.T) {
	connections := make([]string, 100)
	for i := range connections {
		connections[i] = "c" + strconv.Itoa(i)
	}
	entry := kindEntry("a", "Widget", "Widget")
	entry.Connections = connections
	hits, _ := rank([]*Entry{entry}, all, ranking{words: []string{"widget"}, keep: 8})
	require.Len(t, hits, 1)
	assert.Len(t, hits[0].connections, 5)
	assert.Equal(t, 100, hits[0].count)
}

// Whether an entry is listed does not depend on how many connections it has, hidden ones among them.
func TestWhetherAnEntryFitsDoesNotDependOnItsConnections(t *testing.T) {
	many := make([]string, 1000)
	for i := range many {
		many[i] = "c" + strconv.Itoa(1000+i)
	}
	plugin := strings.Repeat("p", 63)
	for length := 200; length < 300; length++ {
		entry := Entry{ID: strings.Repeat("i", length), Plugin: plugin, Effect: sdkaction.EffectRead}
		one, all := entry, entry
		one.Connections, all.Connections = many[:1], many
		require.Equal(t, neverFits(&all), neverFits(&one), "an id of %d bytes", length)
	}
}

// Search filters the connections of an entry itself, by the plugin that lends them too: an entry none of whose connections
// is seen is not listed.
func TestAccessFiltersTheConnectionsOfAnEntry(t *testing.T) {
	entry := widget("a", "fixture-plugin", sdkaction.EffectRead, "c1", "c2")
	entry.Owner = "lender"
	for seen, want := range map[string][]string{"lender/c2": {"c2"}, "/c2": nil} {
		access := open()
		access.Runs = func(e *Entry, connection string) bool {
			return e.Plugin == "fixture-plugin" && e.Owner+"/"+connection == seen
		}
		result, err := Search(snapshotOf(entry), access, Query{Text: "widget"})
		require.NoError(t, err)
		if want == nil {
			assert.Empty(t, result.Rows)
			continue
		}
		require.Len(t, result.Rows, 1)
		assert.Equal(t, want, result.Rows[0].Connections)
		assert.Equal(t, 1, result.Rows[0].ConnectionCount)
	}
}
