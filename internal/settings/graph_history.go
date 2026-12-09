package categories

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/settings"
)

const (
	settingGraphHistoryEnabled     = "enabled"
	settingGraphHistoryConnections = "connections"
	settingGraphHistoryDepth       = "neighbourhoodDepth"
	settingGraphHistoryRetention   = "retentionDays"
	settingGraphHistorySize        = "maxSizeMiB"
	settingGraphHistoryPromptness  = "promptness"

	// graphHistoryEnabledID, graphHistoryConnectionsID, graphHistoryDepthID, graphHistoryRetentionID, graphHistorySizeID and
	// graphHistoryPromptnessID are the commit ids of the settings the host reads.
	graphHistoryEnabledID     = "graphHistory." + settingGraphHistoryEnabled
	graphHistoryConnectionsID = "graphHistory." + settingGraphHistoryConnections
	graphHistoryDepthID       = "graphHistory." + settingGraphHistoryDepth
	graphHistoryRetentionID   = "graphHistory." + settingGraphHistoryRetention
	graphHistorySizeID        = "graphHistory." + settingGraphHistorySize
	graphHistoryPromptnessID  = "graphHistory." + settingGraphHistoryPromptness

	// defaultGraphHistoryDepth is how many steps around a resource a graph view shows to begin with. The least is one
	// step, and the most is the deepest read the history answers.
	defaultGraphHistoryDepth = 2
	minGraphHistoryDepth     = 1
	maxGraphHistoryDepth     = 5

	// How long the history is kept, and how large it may grow. The size is the part of the file that holds data, which the
	// host keeps under the limit by deleting the oldest history first.
	defaultGraphHistoryRetentionDays = 365
	minGraphHistoryRetentionDays     = 1
	maxGraphHistoryRetentionDays     = 3650
	defaultGraphHistorySizeMiB       = 2048
	minGraphHistorySizeMiB           = 64
	maxGraphHistorySizeMiB           = 1 << 20
	mebibyteShift                    = 20

	// maxGraphHistoryConnections is how many connections the list can name.
	maxGraphHistoryConnections = 1024
	// maxGraphHistoryConnectionsBytes is the longest text the list is kept as.
	maxGraphHistoryConnectionsBytes = 64 << 10
	// maxGraphHistoryName is the longest plugin or connection ID: the limit of a connection ID in a plugin's settings.
	maxGraphHistoryName = settings.MaxConnectionIDBytes
)

// GraphHistory is the person's choice of what the host records of how connections change over time. The first row is the
// switch of the whole history: on, which changes nothing by itself, because nothing is recorded until a person turns a
// connection on (the connection's own entry in the list, and no connection has one); off, nothing is recorded or read
// and the history files are left as they are, whatever else is set. A build that has no history provider, or whose
// shell does not draw this page, never reads any of it. The page has no line under its title and a label of a few words
// for each setting: what a setting means is its description, which the window shows in a tip and not on the page.
//
//nolint:gochecknoglobals // host setting declaration
var GraphHistory = settings.Category{
	ID:          "graphHistory",
	Label:       "Resource history",
	Description: "",
	Icon:        "LuHistory",
	Settings: map[string]settings.Setting{
		settingGraphHistoryEnabled: {
			ID:          settingGraphHistoryEnabled,
			Label:       "Enabled",
			Description: "Turns resource history on or off as a whole. Off, nothing is recorded or read and the history files are left as they are. On, the connections chosen below are recorded, and Omniview keeps the watched kinds of each in memory for as long as the connection is open.",
			Type:        settings.Toggle,
			Default:     true,
		},
		settingGraphHistoryConnections: {
			ID:          settingGraphHistoryConnections,
			Label:       "Recorded connections",
			Description: "The connections whose history is recorded, none until turned on. Managed with the list on this page.",
			Type:        settings.Text,
			Default:     "[]",
			Validator:   validateGraphHistoryConnections,
		},
		settingGraphHistoryDepth: {
			ID:          settingGraphHistoryDepth,
			Label:       "Graph depth",
			Description: "Steps around a resource shown when a graph opens, from 1 to 5. A view can go further or stay closer.",
			Type:        settings.Integer,
			Default:     defaultGraphHistoryDepth,
			Validator: terminalWholeNumber("graph_history_depth", "Enter a whole number of steps from 1 to 5.",
				minGraphHistoryDepth, maxGraphHistoryDepth),
		},
		settingGraphHistoryRetention: {
			ID:          settingGraphHistoryRetention,
			Label:       "Retention (days)",
			Description: "Days of history kept, from 1 to 3650. Older history is deleted a little at a time.",
			Type:        settings.Integer,
			Default:     defaultGraphHistoryRetentionDays,
			Validator: terminalWholeNumber("graph_history_retention", "Enter a whole number of days from 1 to 3650.",
				minGraphHistoryRetentionDays, maxGraphHistoryRetentionDays),
		},
		settingGraphHistorySize: {
			ID:          settingGraphHistorySize,
			Label:       "Size limit (MiB)",
			Description: "The most disk the history may use, from 64 to 1048576. Over it, the oldest history is deleted first, even if it is newer than the days it is kept for.",
			Type:        settings.Integer,
			Default:     defaultGraphHistorySizeMiB,
			Validator: terminalWholeNumber("graph_history_size", "Enter a whole number of mebibytes from 64 to 1048576.",
				minGraphHistorySizeMiB, maxGraphHistorySizeMiB),
		},
		settingGraphHistoryPromptness: {
			ID:          settingGraphHistoryPromptness,
			Label:       "Updates",
			Description: "How a change is recorded, and so how soon a graph can show it. Live records each change as it happens. Economy records the latest state at intervals: the history is smaller, and updates arrive later.",
			Type:        settings.Text,
			Default:     string(graphhistory.PromptnessLive),
			Options: []settings.SettingOption{
				{Value: string(graphhistory.PromptnessLive), Label: "Live", Description: "Records each change as it happens."},
				{Value: string(graphhistory.PromptnessEconomy), Label: "Economy", Description: "Records the latest state at intervals. Smaller history; updates arrive later."},
			},
			Validator: validateGraphHistoryPromptness,
		},
	},
}

// GraphHistoryConnection names one connection of one plugin.
type GraphHistoryConnection struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

// ParseGraphHistoryConnections reads the list of recorded connections: a JSON list of distinct entries with a plugin and
// a connection each, at most 1024 of them in at most 64 KiB, and nothing else.
func ParseGraphHistoryConnections(text string) ([]GraphHistoryConnection, error) {
	if len(text) > maxGraphHistoryConnectionsBytes {
		return nil, errGraphHistoryConnections
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	var entries []GraphHistoryConnection
	// A JSON null is no list: it leaves entries nil, and an empty list does not.
	if err := decoder.Decode(&entries); err != nil || entries == nil || len(entries) > maxGraphHistoryConnections {
		return nil, errGraphHistoryConnections
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errGraphHistoryConnections
	}
	seen := make(map[GraphHistoryConnection]struct{}, len(entries))
	for _, entry := range entries {
		if !validGraphHistoryName(entry.Plugin) || !validGraphHistoryName(entry.Connection) {
			return nil, errGraphHistoryConnections
		}
		if _, repeated := seen[entry]; repeated {
			return nil, errGraphHistoryConnections
		}
		seen[entry] = struct{}{}
	}
	return entries, nil
}

var errGraphHistoryConnections = errors.New("not a list of recorded connections")

func validGraphHistoryName(name string) bool {
	return name != "" && len(name) <= maxGraphHistoryName && utf8.ValidString(name) && !strings.ContainsRune(name, 0)
}

// validateGraphHistoryConnections accepts a list ParseGraphHistoryConnections reads.
func validateGraphHistoryConnections(value any) settings.ValidationResult {
	text, ok := value.(string)
	if ok {
		_, err := ParseGraphHistoryConnections(text)
		ok = err == nil
	}
	if !ok {
		return settings.ValidationResult{
			Valid:   false,
			Code:    "graph_history_connections",
			Message: "Enter a JSON list of up to 1024 different connections, each with a plugin and a connection.",
		}
	}
	return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
}

// GraphHistoryActive reports whether the history is on as a whole: the person's first switch, which is on until it is
// turned off. A host that does not declare the category has no such switch, and the history is as on as that host lets it
// be: with no list of recorded connections it records nothing, and the build that has no history says so itself.
func GraphHistoryActive(provider settings.Provider) bool {
	on, err := provider.GetBool(graphHistoryEnabledID)
	return err != nil || on
}

// GraphHistoryEnabled reports whether recording is on for a connection of a plugin: it is when the history is on and the
// person has put the connection in the list. A list that cannot be read turns nothing on.
func GraphHistoryEnabled(provider settings.Provider, plugin, connection string) bool {
	if !GraphHistoryActive(provider) {
		return false
	}
	text, err := provider.GetString(graphHistoryConnectionsID)
	if err != nil {
		return false
	}
	entries, err := ParseGraphHistoryConnections(text)
	if err != nil {
		return false
	}
	return slices.Contains(entries, GraphHistoryConnection{Plugin: plugin, Connection: connection})
}

// GraphHistoryReader reads the graph history settings the host acts on, from the provider that holds them.
type GraphHistoryReader struct {
	provider settings.Provider
}

// NewGraphHistoryReader returns the reader of the settings of a provider.
func NewGraphHistoryReader(provider settings.Provider) GraphHistoryReader {
	return GraphHistoryReader{provider: provider}
}

// Active reports whether the history is on as a whole.
func (r GraphHistoryReader) Active() bool {
	return GraphHistoryActive(r.provider)
}

// Enabled reports whether recording is on for a connection of a plugin.
func (r GraphHistoryReader) Enabled(plugin, connection string) bool {
	return GraphHistoryEnabled(r.provider, plugin, connection)
}

// NeighbourhoodDepth is how many steps around a resource a graph view shows to begin with. A value that cannot be read,
// or is out of its bounds, is the default: a host without the category has no say.
func (r GraphHistoryReader) NeighbourhoodDepth() int {
	depth, err := r.provider.GetInt(graphHistoryDepthID)
	if err != nil || depth < minGraphHistoryDepth || depth > maxGraphHistoryDepth {
		return defaultGraphHistoryDepth
	}
	return depth
}

// RetentionDays is how many days of history the host keeps: what ended longer ago than that expires. A value that cannot be
// read, or is out of its bounds, is the default.
func (r GraphHistoryReader) RetentionDays() int {
	days, err := r.provider.GetInt(graphHistoryRetentionID)
	if err != nil || days < minGraphHistoryRetentionDays || days > maxGraphHistoryRetentionDays {
		return defaultGraphHistoryRetentionDays
	}
	return days
}

// MaxSizeBytes is the size the recorded history may use, in bytes. A value that cannot be read, or is out of its bounds, is
// the default.
func (r GraphHistoryReader) MaxSizeBytes() int64 {
	mebibytes, err := r.provider.GetInt(graphHistorySizeID)
	if err != nil || mebibytes < minGraphHistorySizeMiB || mebibytes > maxGraphHistorySizeMiB {
		mebibytes = defaultGraphHistorySizeMiB
	}
	return int64(mebibytes) << mebibyteShift
}

// Promptness is how soon the history commits what the host reports: the level the person chose, and the live one when the value
// cannot be read or is not a level.
func (r GraphHistoryReader) Promptness() graphhistory.Promptness {
	text, err := r.provider.GetString(graphHistoryPromptnessID)
	if level := graphhistory.Promptness(text); err == nil && level.Valid() {
		return level
	}
	return graphhistory.PromptnessLive
}

// validateGraphHistoryPromptness accepts a level of promptness and nothing else.
func validateGraphHistoryPromptness(value any) settings.ValidationResult {
	if text, ok := value.(string); ok && graphhistory.Promptness(text).Valid() {
		return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
	}
	return settings.ValidationResult{Valid: false, Code: "graph_history_promptness", Message: "Choose Live or Economy."}
}
