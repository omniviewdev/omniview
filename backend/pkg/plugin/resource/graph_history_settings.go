package resource

import "github.com/omniviewdev/omniview/backend/pkg/graphhistory"

// GraphHistorySettings is what the host reads of the graph history settings. The host's settings provider holds them;
// a test answers from memory.
type GraphHistorySettings interface {
	// Active says whether the history is on as a whole: the person's first switch. Off, nothing is recorded, nothing is read and the
	// history files are left alone, whatever else is set.
	Active() bool
	// Enabled says whether recording is on for a connection of a plugin.
	Enabled(pluginID, connection string) bool
	// NeighbourhoodDepth is how many steps around a resource a graph view shows to begin with.
	NeighbourhoodDepth() int
	// RetentionDays is how many days of history are kept.
	RetentionDays() int
	// MaxSizeBytes is the most the history may use, in bytes.
	MaxSizeBytes() int64
	// Promptness is how soon the history commits what the host reports: the person's choice between a history that follows its
	// resources as they change and a smaller one.
	Promptness() graphhistory.Promptness
}
