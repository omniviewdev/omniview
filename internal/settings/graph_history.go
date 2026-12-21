package categories

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/plugin-sdk/settings"
)

const (
	settingGraphHistoryEnabled     = "enabled"
	settingGraphHistoryRecord      = "record"
	settingGraphHistoryExcluded    = "excluded"
	settingGraphHistoryConnections = "connections"
	settingGraphHistoryNoticed     = "noticed"
	settingGraphHistoryDepth       = "neighbourhoodDepth"
	settingGraphHistoryRetention   = "retentionDays"
	settingGraphHistorySize        = "maxSizeMiB"
	settingGraphHistoryPromptness  = "promptness"
	settingGraphHistoryWeakLinks   = "weakLinks"

	// graphHistoryEnabledID, graphHistoryRecordID, graphHistoryExcludedID, graphHistoryConnectionsID, graphHistoryDepthID, graphHistoryRetentionID,
	// graphHistorySizeID, graphHistoryPromptnessID and graphHistoryWeakLinksID are the commit ids of the settings the host reads.
	graphHistoryEnabledID     = "graphHistory." + settingGraphHistoryEnabled
	graphHistoryRecordID      = "graphHistory." + settingGraphHistoryRecord
	graphHistoryExcludedID    = "graphHistory." + settingGraphHistoryExcluded
	graphHistoryConnectionsID = "graphHistory." + settingGraphHistoryConnections
	graphHistoryDepthID       = "graphHistory." + settingGraphHistoryDepth
	graphHistoryRetentionID   = "graphHistory." + settingGraphHistoryRetention
	graphHistorySizeID        = "graphHistory." + settingGraphHistorySize
	graphHistoryPromptnessID  = "graphHistory." + settingGraphHistoryPromptness
	graphHistoryWeakLinksID   = "graphHistory." + settingGraphHistoryWeakLinks

	// defaultGraphHistoryDepth is how many steps around a resource a graph view shows to begin with. The least is one
	// step, and the most is the deepest read the history answers.
	defaultGraphHistoryDepth = 2
	minGraphHistoryDepth     = 1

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

// GraphHistoryRecord says which connections the host records while they are connected.
type GraphHistoryRecord string

const (
	// GraphHistoryRecordAll records every connection while it is connected, except the ones a person left out: the list of the
	// "excluded" setting.
	GraphHistoryRecordAll GraphHistoryRecord = "all"
	// GraphHistoryRecordChosen records only the connections a person turned on: the list of the "connections" setting. It is what
	// recording was before it had a mode.
	GraphHistoryRecordChosen GraphHistoryRecord = "chosen"
)

// valid reports whether the text is one of the two modes.
func (r GraphHistoryRecord) valid() bool {
	return r == GraphHistoryRecordAll || r == GraphHistoryRecordChosen
}

// GraphHistory is the person's choice of what the host records of how connections change over time. The first row is the
// switch of the whole history: on, which records the connections the mode below it says; off, nothing is recorded or read
// and the history files are left as they are, whatever else is set. The mode is "all" until a person says otherwise: every
// connection is recorded while it is connected, except the ones left out (a person's own choice, one switch for each
// connection); in "chosen" only the connections a person turned on are. Each mode has the list of its own, and the other
// list is kept while the mode does not use it. A build that has no history provider, or whose shell does not draw this
// page, never reads any of it. The page has no line under its title and a label of a few words for each setting: what a
// setting means is its description, which the window shows in a tip and not on the page.
//
//nolint:gochecknoglobals // host setting declaration
var GraphHistory = settings.Category{
	ID:          "graphHistory",
	Label:       "Resource History",
	Description: "",
	Icon:        "LuHistory",
	Order:       orderGraphHistory,
	Groups:      graphHistoryGroups(),
	Settings: arrange(map[string]settings.Setting{
		settingGraphHistoryEnabled: {
			ID:          settingGraphHistoryEnabled,
			Label:       "Record resource history",
			Description: "Turns resource history on or off as a whole. Off, nothing is recorded or read and the history files are left as they are. On, connections are recorded as Record says, and Omniview keeps the watched kinds of each in memory for as long as the connection is open.",
			Type:        settings.Toggle,
			Default:     true,
		},
		settingGraphHistoryRecord: {
			ID:          settingGraphHistoryRecord,
			Label:       "Record which connections",
			Description: "Which connections are recorded while they are connected: all of them, or only the ones chosen in the list. Managed with the control on this page.",
			Type:        settings.Text,
			Default:     string(GraphHistoryRecordAll),
			Options: []settings.SettingOption{
				{Value: string(GraphHistoryRecordAll), Label: "All", Description: "Records every connection while it is connected, except the ones left out."},
				{Value: string(GraphHistoryRecordChosen), Label: "Chosen", Description: "Records only the connections turned on in the list."},
			},
			Validator: validateGraphHistoryRecord,
		},
		settingGraphHistoryExcluded: {
			ID:          settingGraphHistoryExcluded,
			Label:       "Left-out connections",
			Description: "The connections that are not recorded while Record is All. Managed with the list on this page. Omniview still reads a left-out connection's link keys into memory while it is connected; nothing is written.",
			Type:        settings.Text,
			Default:     "[]",
			Validator:   validateGraphHistoryConnections,
		},
		settingGraphHistoryConnections: {
			ID:          settingGraphHistoryConnections,
			Label:       "Recorded connections",
			Description: "The connections that are recorded while Record is Chosen, none until turned on. Managed with the list on this page.",
			Type:        settings.Text,
			Default:     "[]",
			Validator:   validateGraphHistoryConnections,
		},
		settingGraphHistoryNoticed: {
			ID:          settingGraphHistoryNoticed,
			Label:       "Recording notice",
			Description: "Whether the notice that recording began was shown. Kept by the window, and not drawn on this page.",
			Type:        settings.Toggle,
			Default:     false,
		},
		settingGraphHistoryDepth: {
			ID:          settingGraphHistoryDepth,
			Label:       "Graph depth",
			Description: "Steps around a resource shown when a graph opens, from 1 to 5. A view can go further or stay closer.",
			Type:        settings.Integer,
			Default:     defaultGraphHistoryDepth,
			Validator: terminalWholeNumber("graph_history_depth", "Enter a whole number of steps from 1 to 5.",
				minGraphHistoryDepth, graphquery.MaxNeighbourhoodDepth),
		},
		settingGraphHistoryRetention: {
			ID:          settingGraphHistoryRetention,
			Label:       "Keep history for",
			Description: "Days of history kept, from 1 to 3650. Older history is deleted a little at a time.",
			Type:        settings.Integer,
			Default:     defaultGraphHistoryRetentionDays,
			Validator: terminalWholeNumber("graph_history_retention", "Enter a whole number of days from 1 to 3650.",
				minGraphHistoryRetentionDays, maxGraphHistoryRetentionDays),
		},
		settingGraphHistorySize: {
			ID:          settingGraphHistorySize,
			Label:       "Size limit per connection",
			Description: "The most disk the history of one connection may use, from 64 to 1048576. Over it, the oldest history of that connection is deleted first, even if it is newer than the days it is kept for. Connections that read the same cluster or account share one history and one limit.",
			Type:        settings.Integer,
			Default:     defaultGraphHistorySizeMiB,
			Validator: terminalWholeNumber("graph_history_size", "Enter a whole number of mebibytes from 64 to 1048576.",
				minGraphHistorySizeMiB, maxGraphHistorySizeMiB),
		},
		settingGraphHistoryPromptness: {
			ID:          settingGraphHistoryPromptness,
			Label:       "Update frequency",
			Description: "How a change is recorded, and so how soon a graph can show it. Live records each change as it happens. Economy records the latest state at intervals: the history is smaller, and updates arrive later.",
			Type:        settings.Text,
			Default:     string(graphhistory.PromptnessLive),
			Options: []settings.SettingOption{
				{Value: string(graphhistory.PromptnessLive), Label: "Live", Description: "Records each change as it happens."},
				{Value: string(graphhistory.PromptnessEconomy), Label: "Economy", Description: "Records the latest state at intervals. Smaller history; updates arrive later."},
			},
			Validator: validateGraphHistoryPromptness,
		},
		settingGraphHistoryWeakLinks: {
			ID:          settingGraphHistoryWeakLinks,
			Label:       "Probable links on resource pages",
			Description: "Whether the Relationships section of a resource page also lists resources that only a shared value ties to it, each marked probable. Off, it lists the sure links, which an identity both ends hold proves. A change that only probable links make is not told: the page's Refresh reads them again. The Graph page has its own Links choice for each tab, which this does not set.",
			Type:        settings.Toggle,
			Default:     false,
		},
	}, graphHistoryRows()...),
}

// GraphHistoryConnection names one connection of one plugin.
type GraphHistoryConnection struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

// ParseGraphHistoryConnections reads a list of connections, the chosen ones or the ones left out: a JSON list of distinct entries
// with a plugin and a connection each, at most 1024 of them in at most 64 KiB, and nothing else.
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

var errGraphHistoryConnections = errors.New("not a list of connections")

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

// validateGraphHistoryRecord accepts the two modes and nothing else.
func validateGraphHistoryRecord(value any) settings.ValidationResult {
	if text, ok := value.(string); ok && GraphHistoryRecord(text).valid() {
		return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
	}
	return settings.ValidationResult{Valid: false, Code: "graph_history_record", Message: "Choose All or Chosen."}
}

// MigrateGraphHistoryValues gives a profile that chose connections before recording had a mode the mode it had: it records only
// those. A profile that stored no list of them has not chosen anything, and records as every fresh profile does. Nothing is edited
// in place, a mode that was stored is left as it is, and so it migrates once.
func MigrateGraphHistoryValues(values map[string]any) (map[string]any, bool) {
	if _, stored := values[settingGraphHistoryRecord]; stored {
		return values, false
	}
	if _, chose := values[settingGraphHistoryConnections]; !chose {
		return values, false
	}
	migrated := make(map[string]any, len(values)+1)
	maps.Copy(migrated, values)
	migrated[settingGraphHistoryRecord] = string(GraphHistoryRecordChosen)
	return migrated, true
}

// GraphHistoryActive reports whether the history is on as a whole: the person's first switch, which is on until it is
// turned off. A host that does not declare the category has no such switch, and the history is as on as that host lets it
// be: with no mode to read it records nothing, and the build that has no history says so itself.
func GraphHistoryActive(provider settings.Provider) bool {
	on, err := provider.GetBool(graphHistoryEnabledID)
	return err != nil || on
}

// GraphHistoryEnabled reports whether recording is on for a connection of a plugin: it is when the history is on and the mode
// records the connection. Every connection is recorded in "all" except the ones in the list of left-out connections, and only
// the ones in the list of chosen connections in "chosen". A mode or a list that cannot be read, and a connection that no
// plugin can have, turn nothing on.
func GraphHistoryEnabled(provider settings.Provider, plugin, connection string) bool {
	return ReadGraphHistorySwitches(provider).Enabled(plugin, connection)
}

// GraphHistorySwitches are the person's switches of recording as they were when [ReadGraphHistorySwitches] read them: whether the history is on, the mode, and the connections
// that the list of the mode names, indexed. They answer for any number of connections without reading the settings again, are as old as the reading, and are never kept: a
// caller that needs the switches as they are then reads them again.
type GraphHistorySwitches struct {
	on     bool
	chosen bool
	listed map[GraphHistoryConnection]struct{}
}

// ReadGraphHistorySwitches reads the switches of recording once: the first switch, the mode and the list that the mode uses, which is at most the size of a setting. A mode or
// a list that cannot be read turns nothing on.
func ReadGraphHistorySwitches(provider settings.Provider) GraphHistorySwitches {
	var off GraphHistorySwitches
	if !GraphHistoryActive(provider) {
		return off
	}
	mode, err := provider.GetString(graphHistoryRecordID)
	if err != nil || !GraphHistoryRecord(mode).valid() {
		return off
	}
	chosen := GraphHistoryRecord(mode) == GraphHistoryRecordChosen
	listID := graphHistoryExcludedID
	if chosen {
		listID = graphHistoryConnectionsID
	}
	text, err := provider.GetString(listID)
	if err != nil {
		return off
	}
	entries, err := ParseGraphHistoryConnections(text)
	if err != nil {
		return off
	}
	listed := make(map[GraphHistoryConnection]struct{}, len(entries))
	for _, entry := range entries {
		listed[entry] = struct{}{}
	}
	return GraphHistorySwitches{on: true, chosen: chosen, listed: listed}
}

// Enabled reports whether recording is on for a connection of a plugin by the switches as they were read: see [GraphHistoryEnabled].
func (s GraphHistorySwitches) Enabled(plugin, connection string) bool {
	if !s.on || !validGraphHistoryName(plugin) || !validGraphHistoryName(connection) {
		return false
	}
	_, listed := s.listed[GraphHistoryConnection{Plugin: plugin, Connection: connection}]
	return listed == s.chosen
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

// Recording reads the switches of recording once, and returns what answers for any number of connections from that reading, so that a caller that asks about many reads the
// settings once and not for each of them.
func (r GraphHistoryReader) Recording() func(plugin, connection string) bool {
	return ReadGraphHistorySwitches(r.provider).Enabled
}

// NeighbourhoodDepth is how many steps around a resource a graph view shows to begin with. A value that cannot be read,
// or is out of its bounds, is the default: a host without the category has no say.
func (r GraphHistoryReader) NeighbourhoodDepth() int {
	depth, err := r.provider.GetInt(graphHistoryDepthID)
	if err != nil || depth < minGraphHistoryDepth || depth > graphquery.MaxNeighbourhoodDepth {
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

// MaxSizeBytes is the size that the history of one environment may hold, in bytes: the host gives it to the history as the cap of each environment, and the
// history keeps to it. A value that cannot be read, or is out of its bounds, is the default.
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
