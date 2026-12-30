package categories

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/settings"
)

func graphHistoryConnectionList(t *testing.T, count int) string {
	t.Helper()
	entries := make([]string, count)
	for i := range entries {
		entries[i] = fmt.Sprintf(`{"plugin":"kubernetes","connection":"cluster-%d"}`, i)
	}
	return "[" + strings.Join(entries, ",") + "]"
}

func newGraphHistoryProvider() settings.Provider {
	return settings.NewProvider(settings.ProviderOpts{PluginSettings: []settings.Category{GraphHistory}})
}

const (
	graphHistoryDevList  = `[{"plugin":"kubernetes","connection":"kind-dev"}]`
	graphHistoryProdList = `[{"plugin":"kubernetes","connection":"kind-prod"}]`
)

// A profile that has said nothing records every connection while it is connected: the only way a connection stays out is a person leaving it out.
func TestEveryConnectionIsRecordedWhileConnectedUntilAPersonLeavesOneOut(t *testing.T) {
	record := GraphHistory.Settings[settingGraphHistoryRecord]
	assert.Equal(t, settings.Text, record.Type)
	assert.Equal(t, "all", record.Default, "a fresh profile records every connection while it is connected")
	excluded := GraphHistory.Settings[settingGraphHistoryExcluded]
	assert.Equal(t, settings.Text, excluded.Type)
	assert.Equal(t, "[]", excluded.Default, "no connection is left out by default")
	chosen := GraphHistory.Settings[settingGraphHistoryConnections]
	assert.Equal(t, settings.Text, chosen.Type)
	assert.Equal(t, "[]", chosen.Default, "no connection is chosen by default")
	assert.Equal(t, any(false), GraphHistory.Settings[settingGraphHistoryNoticed].Default, "nobody has been told yet")
	for name, setting := range GraphHistory.Settings {
		assert.False(t, setting.RequiresRestart, name+": a switch is applied as it is turned")
		assert.False(t, setting.DevOnly, name)
		assert.False(t, setting.Sensitive, name)
	}

	provider := newGraphHistoryProvider()
	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "nothing was said: every connection is recorded")
	assert.True(t, GraphHistoryEnabled(provider, "aws", "default"), "whichever plugin it is of")

	require.NoError(t, provider.SetSetting(graphHistoryExcludedID, graphHistoryDevList))
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "a connection that was left out is not recorded")
	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-prod"), "another connection of the same plugin is still recorded")
	assert.True(t, GraphHistoryEnabled(provider, "aws", "kind-dev"), "the same connection ID under another plugin is another connection")

	require.NoError(t, provider.SetSetting(graphHistoryExcludedID, "[]"))
	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "left in again, it is recorded again")
}

// "Chosen" is what recording was before it had a mode: only the connections a person turned on.
func TestChosenRecordsOnlyTheConnectionsAPersonTurnedOn(t *testing.T) {
	provider := newGraphHistoryProvider()
	require.NoError(t, provider.SetSetting(graphHistoryRecordID, "chosen"))

	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "nothing is recorded before a person asks")
	require.NoError(t, provider.SetSetting(graphHistoryConnectionsID, graphHistoryDevList))
	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"))
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-prod"), "another connection of the same plugin is still off")
	assert.False(t, GraphHistoryEnabled(provider, "aws", "kind-dev"), "the same connection ID under another plugin is another connection")
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", ""))

	require.NoError(t, provider.SetSetting(graphHistoryExcludedID, graphHistoryDevList))
	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "the list of left-out connections says nothing in this mode")
}

// A person who changes the mode and changes it back finds each list as they left it.
func TestEachListIsKeptWhileTheModeUsesTheOther(t *testing.T) {
	provider := newGraphHistoryProvider()
	require.NoError(t, provider.SetSetting(graphHistoryConnectionsID, graphHistoryDevList))
	require.NoError(t, provider.SetSetting(graphHistoryExcludedID, graphHistoryProdList))

	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "all: only kind-prod is left out")
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-prod"))
	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-staging"))

	require.NoError(t, provider.SetSetting(graphHistoryRecordID, "chosen"))
	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "chosen: only kind-dev is chosen")
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-prod"))
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-staging"))

	require.NoError(t, provider.SetSetting(graphHistoryRecordID, "all"))
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-prod"), "the left-out list was kept")
	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-staging"))
}

// A mode that records what is not left out must not record what cannot be a connection: an empty ID is not left out by any list.
func TestAConnectionThatCannotBeNamedIsRecordedInNeitherMode(t *testing.T) {
	provider := newGraphHistoryProvider()
	for _, mode := range []string{"all", "chosen"} {
		require.NoError(t, provider.SetSetting(graphHistoryRecordID, mode))
		assert.False(t, GraphHistoryEnabled(provider, "", "kind-dev"), mode+": no plugin")
		assert.False(t, GraphHistoryEnabled(provider, "kubernetes", ""), mode+": no connection")
		assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind\x00dev"), mode+": a NUL byte")
		assert.False(t, GraphHistoryEnabled(provider, "kubernetes", strings.Repeat("c", maxGraphHistoryName+1)), mode+": an ID over the limit")
	}
}

func TestTheModeIsAllOrChosenAndNothingElse(t *testing.T) {
	validate := GraphHistory.Settings[settingGraphHistoryRecord].Validator
	for _, accepted := range []any{"all", "chosen"} {
		assert.True(t, validate(accepted).Valid, "%v", accepted)
	}
	for _, refused := range []any{"", "All", "none", "some", 1, true, nil} {
		result := validate(refused)
		assert.False(t, result.Valid, "%v", refused)
		assert.Equal(t, "graph_history_record", result.Code, "%v", refused)
	}
	var values []string
	for _, option := range GraphHistory.Settings[settingGraphHistoryRecord].Options {
		values = append(values, fmt.Sprint(option.Value))
	}
	assert.Equal(t, []string{"all", "chosen"}, values, "the two values a person can choose, in the order they are drawn")

	provider := newGraphHistoryProvider()
	require.Error(t, provider.SetSetting(graphHistoryRecordID, "some"))
	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "a refused mode leaves the saved one as it was")
}

func TestTheListOfLeftOutConnectionsTakesWhatTheListOfRecordedOnesDoes(t *testing.T) {
	validate := GraphHistory.Settings[settingGraphHistoryExcluded].Validator
	assert.True(t, validate("[]").Valid)
	assert.True(t, validate(graphHistoryDevList).Valid)
	for name, value := range map[string]any{
		"the same connection twice": `[{"plugin":"p","connection":"x"},{"plugin":"p","connection":"x"}]`,
		"an empty connection":       `[{"plugin":"p","connection":""}]`,
		"one connection too many":   graphHistoryConnectionList(t, maxGraphHistoryConnections+1),
		"not a list":                `{"plugin":"p","connection":"x"}`,
		"a number":                  7,
	} {
		result := validate(value)
		assert.False(t, result.Valid, name)
		assert.Equal(t, "graph_history_connections", result.Code, name)
	}
}

// Without a mode to read there is no telling what to record, and a host that records without knowing is one a person cannot trust.
func TestAModeThatCannotBeReadRecordsNothing(t *testing.T) {
	stale := GraphHistory
	stale.Settings = map[string]settings.Setting{}
	for id, setting := range GraphHistory.Settings {
		if id != settingGraphHistoryRecord && id != settingGraphHistoryExcluded {
			stale.Settings[id] = setting
		}
	}
	provider := settings.NewProvider(settings.ProviderOpts{PluginSettings: []settings.Category{stale}})
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "a host that does not declare the mode records nothing")
	assert.False(t, NewGraphHistoryReader(provider).Enabled("kubernetes", "kind-dev"))
}

// What a profile did before recording had a mode is what it keeps: a person who chose connections is not recorded in more of them than they chose.
func TestAProfileThatChoseConnectionsKeepsRecordingOnlyThose(t *testing.T) {
	for name, test := range map[string]struct {
		stored  map[string]any
		mode    any
		changed bool
	}{
		"a fresh profile, which has stored nothing":    {stored: map[string]any{}, mode: nil, changed: false},
		"a list of connections":                        {stored: map[string]any{"connections": graphHistoryDevList}, mode: "chosen", changed: true},
		"a list a person emptied again":                {stored: map[string]any{"connections": "[]"}, mode: "chosen", changed: true},
		"limits chosen before any connection was":      {stored: map[string]any{"retentionDays": 30, "maxSizeMiB": 512}, mode: nil, changed: false},
		"the whole history turned off, nothing chosen": {stored: map[string]any{"enabled": false}, mode: nil, changed: false},
		"a mode that was stored with the list":         {stored: map[string]any{"connections": graphHistoryDevList, "record": "all"}, mode: "all", changed: false},
		"a mode that was stored, and a left-out list":  {stored: map[string]any{"record": "chosen", "excluded": graphHistoryProdList}, mode: "chosen", changed: false},
		"a list with other settings of the page":       {stored: map[string]any{"connections": graphHistoryDevList, "enabled": true, "promptness": "economy"}, mode: "chosen", changed: true},
	} {
		before := make(map[string]any, len(test.stored))
		for key, value := range test.stored {
			before[key] = value
		}

		migrated, changed := MigrateGraphHistoryValues(test.stored)
		assert.Equal(t, test.changed, changed, name)
		assert.Equal(t, before, test.stored, name+": the stored values are not edited in place")
		assert.Equal(t, test.mode, migrated["record"], name)
		for key, value := range before {
			if key != "record" {
				assert.Equal(t, value, migrated[key], name+": "+key+" is kept")
			}
		}

		again, changedAgain := MigrateGraphHistoryValues(migrated)
		assert.False(t, changedAgain, name+": it migrates once")
		assert.Equal(t, migrated, again, name)
	}
}

func TestTheListOfRecordedConnectionsOnlyTakesWhatItCanName(t *testing.T) {
	validate := GraphHistory.Settings[settingGraphHistoryConnections].Validator
	for name, value := range map[string]string{
		"an empty list":                      "[]",
		"a connection":                       `[{"plugin":"kubernetes","connection":"kind-dev"}]`,
		"a connection ID with slashes":       `[{"plugin":"kubernetes","connection":"arn:aws:eks:eu-west-1:1:cluster/prod"}]`,
		"the same ID under two plugins":      `[{"plugin":"a","connection":"x"},{"plugin":"b","connection":"x"}]`,
		"the most it can name":               graphHistoryConnectionList(t, maxGraphHistoryConnections),
		"an ID exactly at the limit":         fmt.Sprintf(`[{"plugin":"p","connection":%q}]`, strings.Repeat("c", maxGraphHistoryName)),
		"spaces around the list":             "  [ ]  ",
		"an escaped character in an ID":      `[{"plugin":"p","connection":"caf\u00e9"}]`,
		"members in the other order":         `[{"connection":"x","plugin":"p"}]`,
		"unicode in a connection":            `[{"plugin":"p","connection":"\u4e2d\u6587"}]`,
		"the most bytes the list is kept as": "[" + strings.Repeat(" ", maxGraphHistoryConnectionsBytes-2) + "]",
	} {
		assert.True(t, validate(value).Valid, name)
	}

	for name, value := range map[string]any{
		"null":                           "null",
		"an object":                      `{"plugin":"p","connection":"x"}`,
		"a list of names":                `["p/x"]`,
		"an entry that is no object":     `[1]`,
		"an entry without a plugin":      `[{"connection":"x"}]`,
		"an entry without a connection":  `[{"plugin":"p"}]`,
		"an empty plugin":                `[{"plugin":"","connection":"x"}]`,
		"an empty connection":            `[{"plugin":"p","connection":""}]`,
		"a member nobody reads":          `[{"plugin":"p","connection":"x","enabled":true}]`,
		"the same connection twice":      `[{"plugin":"p","connection":"x"},{"plugin":"p","connection":"x"}]`,
		"one connection too many":        graphHistoryConnectionList(t, maxGraphHistoryConnections+1),
		"an ID over the limit":           fmt.Sprintf(`[{"plugin":"p","connection":%q}]`, strings.Repeat("c", maxGraphHistoryName+1)),
		"an ID with a NUL byte":          `[{"plugin":"p","connection":"x\u0000"}]`,
		"text after the list":            `[] []`,
		"text over the bytes it is kept": "[" + strings.Repeat(" ", maxGraphHistoryConnectionsBytes) + "]",
		"not JSON":                       `[{"plugin":`,
		"a number":                       42,
		"a list that is not text":        []any{},
	} {
		result := validate(value)
		assert.False(t, result.Valid, name)
		assert.Equal(t, "graph_history_connections", result.Code, name)
	}
}

func TestAListThatCannotBeReadTurnsNothingOn(t *testing.T) {
	provider := newGraphHistoryProvider()
	require.NoError(t, provider.SetSetting(graphHistoryRecordID, "chosen"))
	require.NoError(t, provider.SetSetting(graphHistoryConnectionsID, graphHistoryDevList))
	for _, refused := range []any{`[{"plugin":"p","connection":"x"},{"plugin":"p","connection":"x"}]`, "not a list", 3} {
		require.Error(t, provider.SetSetting(graphHistoryConnectionsID, refused), "%v", refused)
	}

	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "a refused list leaves the saved one as it was")
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-prod"))
	empty := settings.NewProvider(settings.ProviderOpts{PluginSettings: nil})
	assert.False(t, GraphHistoryEnabled(empty, "kubernetes", "kind-dev"), "a host that does not declare the category records nothing")
}

func TestTheGraphDepthIsOneToFiveStepsAndTheDefaultWhenItCannotBeRead(t *testing.T) {
	depth := GraphHistory.Settings[settingGraphHistoryDepth]
	assert.Equal(t, settings.Integer, depth.Type)
	assert.Equal(t, 2, depth.Default, "two steps, as the owner decided")
	for _, accepted := range []int{1, 2, 5} {
		assert.True(t, depth.Validator(accepted).Valid, "%d steps", accepted)
	}
	for _, refused := range []any{0, -1, 6, 1.5, "2", nil} {
		assert.False(t, depth.Validator(refused).Valid, "%v steps", refused)
	}

	provider := settings.NewProvider(settings.ProviderOpts{PluginSettings: []settings.Category{GraphHistory}})
	reader := NewGraphHistoryReader(provider)
	assert.Equal(t, 2, reader.NeighbourhoodDepth(), "nothing saved reads the default")
	require.NoError(t, provider.SetSetting(graphHistoryDepthID, 4))
	assert.Equal(t, 4, reader.NeighbourhoodDepth())
	assert.Equal(t, 2, NewGraphHistoryReader(settings.NewProvider(settings.ProviderOpts{PluginSettings: nil})).NeighbourhoodDepth(),
		"a host that does not declare the category has no say")

	require.NoError(t, provider.SetSetting(graphHistoryRecordID, "chosen"))
	require.NoError(t, provider.SetSetting(graphHistoryConnectionsID, graphHistoryDevList))
	assert.True(t, reader.Enabled("kubernetes", "kind-dev"))
	assert.False(t, reader.Enabled("kubernetes", "kind-prod"))
}

func TestThePromptnessIsLiveOrEconomyAndLiveWhenItCannotBeRead(t *testing.T) {
	pace := GraphHistory.Settings[settingGraphHistoryPromptness]
	assert.Equal(t, settings.Text, pace.Type)
	assert.Equal(t, "live", pace.Default, "every connection is recorded as it changes unless the person chose the slower mode")
	for _, accepted := range []any{"live", "economy"} {
		assert.True(t, pace.Validator(accepted).Valid, "%v", accepted)
	}
	for _, refused := range []any{"", "fast", "Live", 1, nil} {
		assert.False(t, pace.Validator(refused).Valid, "%v", refused)
	}

	provider := settings.NewProvider(settings.ProviderOpts{PluginSettings: []settings.Category{GraphHistory}})
	reader := NewGraphHistoryReader(provider)
	assert.Equal(t, "live", string(reader.Promptness()), "nothing saved reads the default")
	require.NoError(t, provider.SetSetting(graphHistoryPromptnessID, "economy"))
	assert.Equal(t, "economy", string(reader.Promptness()))
	assert.Equal(t, "live", string(NewGraphHistoryReader(settings.NewProvider(settings.ProviderOpts{PluginSettings: nil})).Promptness()),
		"a host that does not declare the category has no say")
}

// The choices name no duration of an implementation. How long the implementation holds the latest state before it records it is the implementation's to
// choose, so a figure here is false for every build whose span is another one.
func TestThePromptnessChoicesNameNoDurationOfAnImplementation(t *testing.T) {
	pace := GraphHistory.Settings[settingGraphHistoryPromptness]
	texts := []string{pace.Description}
	for _, option := range pace.Options {
		texts = append(texts, option.Description)
	}
	for _, text := range texts {
		assert.False(t, strings.ContainsAny(text, "0123456789"), "a figure in %q", text)
		for _, unit := range []string{"second", "minute", "hour"} {
			assert.NotContains(t, strings.ToLower(text), unit, "a duration in %q", text)
		}
	}
}

func TestTheProbableLinksAreOffUntilAPersonTurnsThemOn(t *testing.T) {
	weak := GraphHistory.Settings[settingGraphHistoryWeakLinks]
	assert.Equal(t, settings.Toggle, weak.Type)
	assert.Equal(t, any(false), weak.Default, "a link that only evidence makes is never listed until a person asks for it")
	assert.Equal(t, "Probable links on resource pages", weak.Label)
	assert.Contains(t, weak.Description, "Graph page", "it says that the Graph page has a choice of its own")

	provider := settings.NewProvider(settings.ProviderOpts{PluginSettings: []settings.Category{GraphHistory}})
	on, err := provider.GetBool(graphHistoryWeakLinksID)
	require.NoError(t, err)
	assert.False(t, on, "nothing saved reads the default")
	require.NoError(t, provider.SetSetting(graphHistoryWeakLinksID, true))
	on, err = provider.GetBool(graphHistoryWeakLinksID)
	require.NoError(t, err)
	assert.True(t, on)
}

func TestHowLongAndHowMuchIsKeptAreBoundedAndReadWithDefaults(t *testing.T) {
	retention := GraphHistory.Settings[settingGraphHistoryRetention]
	size := GraphHistory.Settings[settingGraphHistorySize]
	assert.Equal(t, 365, retention.Default, "a year, until a person says otherwise")
	assert.Equal(t, 2048, size.Default, "two gibibytes of data")
	for _, accepted := range []int{1, 365, 3650} {
		assert.True(t, retention.Validator(accepted).Valid, "%d days", accepted)
	}
	for _, refused := range []any{0, -3, 3651, 1.5, "30", nil} {
		assert.False(t, retention.Validator(refused).Valid, "%v days", refused)
	}
	for _, accepted := range []int{64, 2048, 1 << 20} {
		assert.True(t, size.Validator(accepted).Valid, "%d MiB", accepted)
	}
	for _, refused := range []any{0, 63, 1<<20 + 1, 2.5, "64", nil} {
		assert.False(t, size.Validator(refused).Valid, "%v MiB", refused)
	}

	provider := settings.NewProvider(settings.ProviderOpts{PluginSettings: []settings.Category{GraphHistory}})
	reader := NewGraphHistoryReader(provider)
	assert.Equal(t, 365, reader.RetentionDays(), "nothing saved reads the default")
	assert.Equal(t, int64(2048)<<20, reader.MaxSizeBytes())
	require.NoError(t, provider.SetSetting(graphHistoryRetentionID, 30))
	require.NoError(t, provider.SetSetting(graphHistorySizeID, 512))
	assert.Equal(t, 30, reader.RetentionDays())
	assert.Equal(t, int64(512)<<20, reader.MaxSizeBytes(), "the size is read in bytes")
	empty := NewGraphHistoryReader(settings.NewProvider(settings.ProviderOpts{PluginSettings: nil}))
	assert.Equal(t, 365, empty.RetentionDays(), "a host that does not declare the category has no say")
	assert.Equal(t, int64(2048)<<20, empty.MaxSizeBytes())
}

func TestTheHistoryIsOnUntilAPersonTurnsItOffAndWhileItIsOffNothingIsRecorded(t *testing.T) {
	master := GraphHistory.Settings[settingGraphHistoryEnabled]
	assert.Equal(t, settings.Toggle, master.Type)
	assert.Equal(t, any(true), master.Default, "a person who chose connections before the switch existed keeps recording them")
	assert.False(t, master.RequiresRestart, "turned off, it applies as it is turned")

	provider := newGraphHistoryProvider()
	reader := NewGraphHistoryReader(provider)
	assert.True(t, reader.Active())
	assert.True(t, reader.Enabled("kubernetes", "kind-dev"), "every connection is recorded while the history is on")

	require.NoError(t, provider.SetSetting(graphHistoryEnabledID, false))
	assert.False(t, reader.Active())
	assert.False(t, reader.Enabled("kubernetes", "kind-dev"), "a connection that is recorded is not while the history is off")
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"))
	require.NoError(t, provider.SetSetting(graphHistoryRecordID, "chosen"))
	require.NoError(t, provider.SetSetting(graphHistoryConnectionsID, graphHistoryDevList))
	assert.False(t, reader.Enabled("kubernetes", "kind-dev"), "nor one that is chosen")

	require.NoError(t, provider.SetSetting(graphHistoryEnabledID, true))
	assert.True(t, reader.Enabled("kubernetes", "kind-dev"), "the list was kept while the history was off")

	undeclared := NewGraphHistoryReader(settings.NewProvider(settings.ProviderOpts{PluginSettings: nil}))
	assert.True(t, undeclared.Active(), "a host that does not declare the category has no switch to turn off")
	assert.False(t, undeclared.Enabled("kubernetes", "kind-dev"), "and records nothing, for want of a mode to read")
}

// Turning the history on holds the watched kinds of a recorded connection in memory while it is open: a person who reads what the switch does is told so, beside the switch (the Graph page does not carry the sentence).
func TestTheSwitchOfTheHistoryTellsThatRecordingKeepsWatchedKindsInMemory(t *testing.T) {
	enabled := GraphHistory.Settings[settingGraphHistoryEnabled]
	assert.Contains(t, enabled.Description, "keeps the watched kinds of each in memory for as long as the connection is open")
}
