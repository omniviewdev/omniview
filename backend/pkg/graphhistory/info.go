package graphhistory

// Reason says why graph history cannot be served. It is a closed set of words that the user interface chooses its
// sentence from: a reason never carries a path, a count or a person's data.
type Reason string

// The reasons. They are declared together, in one block of one file: the binding generator orders the members of an enum by
// where they are declared, and it reads the files of a package in no fixed order, so members spread over several files
// come out in a different order from one run to the next.
const (
	// ReasonOff means recording is off for the connection a call is about: the person has not turned it on.
	ReasonOff Reason = "off"
	// ReasonFile means the history file cannot be used: it could not be opened, it is damaged, it has a layout this host
	// does not read, or the disk is unusable. The detail goes to the host's log, as a class and never as text.
	ReasonFile Reason = "file"
	// graph-history: remove at publication
	// ReasonNotInBuild means this build of the host does not include a graph history.
	ReasonNotInBuild Reason = "notInBuild"
)

// Info is what a host learns of the history before it asks for any of it. It is about the history as a whole and carries no allow
// list: the host decides what of it a caller is told. The size and the settings are the whole history's and are for the person; the
// horizon of an environment is told to a connection only while that connection reaches a population of the environment, because
// the environment is shared by every connection to the same system and a connection that reads none of it is told nothing of it.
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
// is held, and a read that reaches before it says so (see [Coverage]). It is never before the first write of the
// environment: see [Usage.HistoryStart].
type Horizon struct {
	Environment  Environment `json:"environment"`
	HistoryStart Instant     `json:"historyStart"`
}

// Setting is one setting an implementation runs with.
type Setting struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}
