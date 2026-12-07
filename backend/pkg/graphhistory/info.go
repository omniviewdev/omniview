package graphhistory

// Reason says why graph history cannot be served. It is a closed set of words that the user interface chooses its
// sentence from: a reason never carries a path, a count or a person's data.
type Reason string

// The reasons that belong to a running host. One more reason exists only while the history is not built into every
// host; it is declared with the registry that needs it.
const (
	// ReasonOff means recording is off for the connection a call is about: the person has not turned it on.
	ReasonOff Reason = "off"
	// ReasonFile means the history file cannot be used: it could not be opened, it is damaged, it has a layout this host
	// does not read, or the disk is unusable. The detail goes to the host's log, as a class and never as text.
	ReasonFile Reason = "file"
)

// Info is what a host learns of the history before it asks for any of it.
type Info struct {
	// Available is true when reads and writes can be served. When it is false, Reason says why, and no other field
	// is set.
	Available bool `json:"available"`
	// Reason is set when Available is false.
	Reason Reason `json:"reason,omitempty"`
	// Version names the implementation and the layout of what it keeps, for diagnostics and for a person who reports
	// a problem. It is free text of at most MaxNameBytes bytes.
	Version string `json:"version,omitempty"`
	// Usage says how large the history is.
	Usage Usage `json:"usage"`
	// Horizons says, for each environment, how far back the history reaches.
	Horizons []Horizon `json:"horizons"`
	// Settings lists what the implementation runs with, as pairs of a name and a value, for a person to read.
	Settings []Setting `json:"settings"`
}

// Horizon is the history start of one environment: the earliest instant the history answers for it. Nothing before it
// is held, and a read that reaches before it says so (see [Coverage]).
type Horizon struct {
	Environment  Environment `json:"environment"`
	HistoryStart Instant     `json:"historyStart"`
}

// Setting is one setting an implementation runs with.
type Setting struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}
