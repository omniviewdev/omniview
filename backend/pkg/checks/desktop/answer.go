package desktop

import (
	"encoding/json"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Finding is one finding as a window lists it: what it is and where it stands, without its evidence. Its connection is
// named as a window names it, by plugin and connection.
type Finding struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	// ID is the fingerprint. Two connections can hold the same one.
	ID    string `json:"id"`
	Check string `json:"check"`
	// By is the plugin of the check, where it is not the connection's: one that the type is lent to.
	By string `json:"by,omitempty"`
	// CheckVersion is the version of the check at the last firing.
	CheckVersion string           `json:"checkVersion"`
	Type         string           `json:"type"`
	SubjectKey   string           `json:"subjectKey"`
	Part         *resourcev2.Part `json:"part,omitempty"`
	Severity     string           `json:"severity"`
	// DeclaredSeverity is the severity the check declares, when a person set another.
	DeclaredSeverity string `json:"declaredSeverity,omitempty"`
	// Message and the values of the evidence are text of the subject: draw them as text.
	Message string `json:"message"`
	State   string `json:"state"`
	// Fixes are the ids of the fixes that the check declares, and FixState where the last run of one stands.
	Fixes    []string `json:"fixes,omitempty"`
	FixState string   `json:"fixState,omitempty"`
	// StaleCause says why a live finding is not confirmed.
	StaleCause   string     `json:"staleCause,omitempty"`
	StaleAt      *time.Time `json:"staleAt,omitempty"`
	SuppressedBy string     `json:"suppressedBy,omitempty"`
	FirstSeen    time.Time  `json:"firstSeen"`
	LastSeen     time.Time  `json:"lastSeen"`
	ResolvedAt   *time.Time `json:"resolvedAt,omitempty"`
	Count        int        `json:"count"`
	// Resolution says why a resolved finding is: cleared, subject-gone or withdrawn. Only cleared says it was fixed.
	Resolution string `json:"resolution,omitempty"`
}

// ListAnswer is one page of findings.
type ListAnswer struct {
	Findings []Finding `json:"findings"`
	// Next is the cursor of the next page, and empty on the last.
	Next string `json:"next"`
}

// Subject is the object a finding is on.
type Subject struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Part      *resourcev2.Part             `json:"part,omitempty"`
}

// Transition is one step of a finding.
type Transition struct {
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
}

// Evidence is one named value of a finding, or why there is none.
type Evidence struct {
	Name   string          `json:"name"`
	Value  json.RawMessage `json:"value,omitempty"`
	Reason string          `json:"reason,omitempty"`
}

// Detail is one finding with everything that is held of it.
type Detail struct {
	Finding     Finding      `json:"finding"`
	Subject     Subject      `json:"subject"`
	Transitions []Transition `json:"transitions"`
	Evidence    []Evidence   `json:"evidence"`
}

// Check is one loaded check as a connection runs it.
type Check struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category"`
	Class       string `json:"class,omitempty"`
	Maturity    string `json:"maturity"`
	Enabled     bool   `json:"enabled"`
	// By is the plugin of the check, where it is not the connection's: it runs where the types are lent to that plugin.
	By string `json:"by,omitempty"`
	// Type is the types the check judges, as it writes them: one, a prefix or every one.
	Type string `json:"type"`
	// Needs is what the check reads beyond the facts of its object: the body and the kinds of its bindings.
	Needs []string `json:"needs,omitempty"`
	// Clock is the step of a check that compares ages.
	Clock string `json:"clock,omitempty"`
	// ParamsSchema types the parameters of the check, as one closed object. Absent for a check with none.
	ParamsSchema json.RawMessage `json:"paramsSchema,omitempty"`
	// Severity is the severity on this connection, and DeclaredSeverity the one of the check.
	Severity         string `json:"severity"`
	DeclaredSeverity string `json:"declaredSeverity"`
	// Params are the values the check runs with: its defaults, and what a person set over them. A browser page is told
	// none.
	Params map[string]json.RawMessage `json:"params,omitempty"`
	// Defaults are the values the check declares: a value that is its default is not one a person has to set.
	Defaults map[string]json.RawMessage `json:"defaults,omitempty"`
	// Refusals say why a check does not run on the connection though it may be on.
	Refusals []string `json:"refusals,omitempty"`
	// Docs is the Markdown of the plugin that explains the check, on ListChecks and Explain: draw it as inert text.
	Docs string `json:"docs,omitempty"`
}

// Explanation is a finding and the check it came from.
type Explanation struct {
	Detail Detail `json:"detail"`
	// Check is absent when the check is no longer loaded.
	Check *Check `json:"check,omitempty"`
}

// ChecksAnswer are the checks of the plugin of a connection.
type ChecksAnswer struct {
	Checks []Check `json:"checks"`
	// NotLoaded are the checks and packs of the plugin that were refused.
	NotLoaded []NotLoaded `json:"notLoaded"`
	// Unreadable says the settings of the connection cannot be read: it is off until they are reset.
	Unreadable bool `json:"unreadable"`
}

// NotLoaded is a check of the plugin, or a whole pack, that was not loaded.
type NotLoaded struct {
	Check   string `json:"check"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// TypeCoverage is a type that checks read and that is not fully read.
type TypeCoverage struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

// SkippedType is a sensitive type that some checks do not judge.
type SkippedType struct {
	Type   string   `json:"type"`
	Checks []string `json:"checks"`
}

// CoverageRow is what one check did on one type since its last pass began.
type CoverageRow struct {
	Type  string `json:"type"`
	Check string `json:"check"`
	// Evaluated and Fired are not told to a browser page.
	Evaluated      uint64            `json:"evaluated,omitempty"`
	Fired          uint64            `json:"fired,omitempty"`
	Cleared        uint64            `json:"cleared"`
	Unknown        map[string]uint64 `json:"unknown"`
	Skipped        uint64            `json:"skipped"`
	EvidenceErrors uint64            `json:"evidenceErrors"`
	Quarantined    bool              `json:"quarantined"`
	Refused        []string          `json:"refused"`
	// First says no pass of the check over the type has ended: no finding of it does not yet say anything.
	First bool `json:"first,omitempty"`
}

// Quarantine is a check that does not run on the connection.
type Quarantine struct {
	Check string    `json:"check"`
	Cause string    `json:"cause"`
	At    time.Time `json:"at"`
}

// SourceCoverage is a source of signals that keeps something from the checks of a connection.
type SourceCoverage struct {
	// Check and Binding are the binding that reads nothing. A saved source that is not connected has neither.
	Check   string `json:"check,omitempty"`
	Binding string `json:"binding,omitempty"`
	Kind    string `json:"kind"`
	Reason  string `json:"reason"`
	// Subjects is how many objects the reason keeps a value from. A browser page is told none, nor Plugin and Connection.
	Subjects int       `json:"subjects,omitempty"`
	Since    time.Time `json:"since"`
	// Plugin and Connection name the saved source that is not connected.
	Plugin     string `json:"plugin,omitempty"`
	Connection string `json:"connection,omitempty"`
}

// TypeDimensions is how the objects of a type are scoped.
type TypeDimensions struct {
	Type  string   `json:"type"`
	Names []string `json:"names"`
}

// CoverageAnswer is what the checks of a connection covered.
type CoverageAnswer struct {
	// Off says no check runs on the connection.
	Off bool `json:"off"`
	// Unread says why which types the checks want is not known, or none of them is read.
	Unread  string         `json:"unread,omitempty"`
	Types   []TypeCoverage `json:"types"`
	Skipped []SkippedType  `json:"skipped"`
	// TurnedOff are the types that checks target and every one of those checks is off, one of them by a person's choice.
	TurnedOff []string `json:"turnedOff"`
	// Absent are the types that checks name and the connection does not have. Types names them too, as unsupported.
	Absent []string `json:"absent"`
	// Dimensions say how the objects of each type that is read are scoped.
	Dimensions  []TypeDimensions `json:"dimensions"`
	Passes      uint64           `json:"passes"`
	Stale       bool             `json:"stale"`
	Rows        []CoverageRow    `json:"rows"`
	Quarantines []Quarantine     `json:"quarantines"`
	// Sources are the sources of signals that keep something from the checks.
	Sources []SourceCoverage `json:"sources"`
	// NotRun are the checks of other plugins that do not run on a type. Only the Checks page lists them.
	NotRun []NotRun `json:"notRun"`
}

// NotRun is a check of another plugin than the connection's that did not run on a type.
type NotRun struct {
	Type   string `json:"type"`
	Check  string `json:"check"`
	Plugin string `json:"plugin"`
	// Reason is why it does not: not-lent, not-asked, not-running or not-read, in the words of the lending, or
	// not-followed, reads-signals or reads-facts.
	Reason string `json:"reason"`
}
