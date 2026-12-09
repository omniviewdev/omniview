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

func TestRecordingIsOffForEveryConnectionUntilAPersonTurnsOneOn(t *testing.T) {
	list := GraphHistory.Settings[settingGraphHistoryConnections]
	assert.Equal(t, settings.Text, list.Type)
	assert.Equal(t, "[]", list.Default, "no connection is in the list by default")
	for name, setting := range GraphHistory.Settings {
		assert.False(t, setting.RequiresRestart, name+": a switch is applied as it is turned")
		assert.False(t, setting.DevOnly, name)
		assert.False(t, setting.Sensitive, name)
	}

	provider := settings.NewProvider(settings.ProviderOpts{PluginSettings: []settings.Category{GraphHistory}})

	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "nothing is recorded before a person asks")
	require.NoError(t, provider.SetSetting(graphHistoryConnectionsID, `[{"plugin":"kubernetes","connection":"kind-dev"}]`))
	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"))
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-prod"), "another connection of the same plugin is still off")
	assert.False(t, GraphHistoryEnabled(provider, "aws", "kind-dev"), "the same connection ID under another plugin is another connection")
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", ""))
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
	provider := settings.NewProvider(settings.ProviderOpts{PluginSettings: []settings.Category{GraphHistory}})
	require.NoError(t, provider.SetSetting(graphHistoryConnectionsID, `[{"plugin":"kubernetes","connection":"kind-dev"}]`))
	for _, refused := range []any{`[{"plugin":"p","connection":"x"},{"plugin":"p","connection":"x"}]`, "not a list", 3} {
		require.Error(t, provider.SetSetting(graphHistoryConnectionsID, refused), "%v", refused)
	}

	assert.True(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"), "a refused list leaves the saved one as it was")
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

	require.NoError(t, provider.SetSetting(graphHistoryConnectionsID, `[{"plugin":"kubernetes","connection":"kind-dev"}]`))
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

	provider := settings.NewProvider(settings.ProviderOpts{PluginSettings: []settings.Category{GraphHistory}})
	reader := NewGraphHistoryReader(provider)
	require.NoError(t, provider.SetSetting(graphHistoryConnectionsID, `[{"plugin":"kubernetes","connection":"kind-dev"}]`))
	assert.True(t, reader.Active())
	assert.True(t, reader.Enabled("kubernetes", "kind-dev"))

	require.NoError(t, provider.SetSetting(graphHistoryEnabledID, false))
	assert.False(t, reader.Active())
	assert.False(t, reader.Enabled("kubernetes", "kind-dev"), "a connection in the list is not recorded while the history is off")
	assert.False(t, GraphHistoryEnabled(provider, "kubernetes", "kind-dev"))

	require.NoError(t, provider.SetSetting(graphHistoryEnabledID, true))
	assert.True(t, reader.Enabled("kubernetes", "kind-dev"), "the list was kept while the history was off")

	undeclared := NewGraphHistoryReader(settings.NewProvider(settings.ProviderOpts{PluginSettings: nil}))
	assert.True(t, undeclared.Active(), "a host that does not declare the category has no switch to turn off")
	assert.False(t, undeclared.Enabled("kubernetes", "kind-dev"), "and records nothing, for want of a list of connections")
}

// Turning the history on holds the watched kinds of a recorded connection in memory while it is open: a person who reads what the switch does is told so, beside the switch (the Graph page does not carry the sentence).
func TestTheSwitchOfTheHistoryTellsThatRecordingKeepsWatchedKindsInMemory(t *testing.T) {
	enabled := GraphHistory.Settings[settingGraphHistoryEnabled]
	assert.Contains(t, enabled.Description, "keeps the watched kinds of each in memory for as long as the connection is open")
}
