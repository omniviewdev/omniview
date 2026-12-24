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
	// ReasonNotInBuild means this build of the host does not include a graph history.
	ReasonNotInBuild Reason = "notInBuild"
)

// Promptness says how soon the sink commits what the host reports: the person's one choice between a history that follows
// its resources as they change and a smaller one. It states an intent and no duration, so that each implementation chooses
// the spans that keep it, and it is about when changes are committed and never about what is recorded: every change the
// host reports is recorded either way, and a level that holds changes back may record the last state of a resource that
// changed several times meanwhile and not each of them. It applies to every population of every environment, so that how
// finely a resource was recorded never depends on who was looking at it.
//
// The level is set with [Sink.SetPromptness], at any time, and reported in [Info.Promptness]. The members are declared
// together, in one block of one file, for the reason the reasons above are.
type Promptness string

// The levels of promptness.
const (
	// PromptnessLive commits a change as soon as the implementation can, so that a read a moment after the host reported it
	// sees it, and keeps each state that lasts long enough to be read: a resource that changes several times in a burst may
	// have a version for each of them. It is what a sink runs with until it is told another level.
	PromptnessLive Promptness = "live"
	// PromptnessEconomy holds the changes of a population back and records what it holds when it writes, so that the history
	// is smaller and a read sees a change later, by as long as the implementation holds it.
	PromptnessEconomy Promptness = "economy"
)

// Valid reports whether the text is a level of promptness.
func (p Promptness) Valid() bool { return p == PromptnessLive || p == PromptnessEconomy }

// Info is what a host learns of the history before it asks for any of it. It is about the history as a whole and carries no allow
// list: the host decides what of it a caller is told. The size and the settings are the whole history's and are for the person; the
// horizon of an environment and what it holds against its cap are told to a connection only while that connection reaches a population of the
// environment, because the environment is shared by every connection to the same system and a connection that reads none of it is told nothing of it.
// The history lists neither for an environment that a pass of [Maintenance.Clear] is clearing, which reads as one that the history does not hold until
// the pass ends or is abandoned.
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
	// Horizons says, for each environment, how far back the history reaches. An environment that a pass of [Maintenance.Clear] is clearing has none.
	Horizons []Horizon `json:"horizons"`
	// Environments says, for each environment that holds history or has a cap, how much it holds against its cap, in order of environment. The figure
	// is what the history says of itself at the call, from what it keeps as it writes and expires, and never from the disk. An environment that a pass of
	// [Maintenance.Clear] is clearing is not listed, as it has no horizon, and the host tells a connection the entry of an environment only while the connection reaches
	// a population of it, as it tells the horizon. See [Maintenance.SetCap].
	Environments []EnvironmentUsage `json:"environments"`
	// Settings lists what the implementation runs with, as pairs of a name and a value, for a person to read.
	Settings []Setting `json:"settings"`
	// Promptness is the level the sink commits with now: [PromptnessLive] until the host sets another. It is set whenever
	// Available is true. An implementation built against a seam that had no level leaves it empty, which the host takes for
	// a history that does not say.
	Promptness Promptness `json:"promptness,omitempty"`
	// EdgeAttributes is true when the implementation holds the attributes of an edge as the seam describes them: part of what an edge is, returned by the reads that return links, slim in the reads that tell changes,
	// closed in the shape of what they hold, counted against the cap of an environment, and details of the holder that [Maintenance.Redact] removes (see [Edge.Attributes]). It is set whenever Available is true and the
	// implementation holds them. An implementation built against a seam that had no attributes of an edge leaves it false, which the host takes for a history that does not say: it sends none to it and tells none of what
	// it returns, because a history that does not hold them would take two edges that differ in them for one and return none of them.
	EdgeAttributes bool `json:"edgeAttributes,omitempty"`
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
