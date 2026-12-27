package viewdata

import (
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The problems arm answers the bindings of the source problems: the first rows of a search of the list of problems. The host already holds the list, so an answer is a
// search of it, and it is told again when the list changes.

// KindProblems is the kind of the event that tells a window the answer of a problems binding.
const KindProblems = "problems"

// ProblemsPayload is what the problems arm tells a window.
type ProblemsPayload struct {
	// Rows are the problems that the search answers first, in the order of the list: those that are confirmed, then those that are not.
	Rows []ProblemRow `json:"rows"`
	// Total is how many confirmed problems the search matches, and Unsure how many that are not confirmed, listed or not.
	Total  int `json:"total"`
	Unsure int `json:"unsure"`
	// LeftOut is how many problems the list had no room for, Unread how many connections are not read (not connected, their checks off, or not seen since a
	// time), whatever the filter narrows to, and Checking says that the list may lack what the checks first find of a connection. None of them reads as healthy.
	LeftOut  int  `json:"leftOut,omitempty"`
	Unread   int  `json:"unread,omitempty"`
	Checking bool `json:"checking,omitempty"`
}

// ProblemRow is one problem. Every text of it is drawn as text. It holds no evidence.
type ProblemRow struct {
	ID         string            `json:"id"`
	Source     string            `json:"source"`
	Severity   severity.Severity `json:"severity"`
	Category   string            `json:"category,omitempty"`
	Class      string            `json:"class,omitempty"`
	Label      string            `json:"label,omitempty"`
	Title      string            `json:"title"`
	SourceName string            `json:"sourceName,omitempty"`
	// TargetName and ConnectionName are what a person reads of what the row is about.
	TargetName     string         `json:"targetName,omitempty"`
	ConnectionName string         `json:"connectionName,omitempty"`
	Subject        ProblemSubject `json:"subject"`
	// State is open, suppressed, snoozed or resolving. Stale says that it is not confirmed, and Unknown that it could not be evaluated.
	State     string    `json:"state"`
	Stale     bool      `json:"stale,omitempty"`
	Unknown   bool      `json:"unknown,omitempty"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
	Count     int       `json:"count"`
}

// ProblemSubject is what a problem is about: a plugin, a connection, a page of the host or a resource.
type ProblemSubject struct {
	Kind       string                        `json:"kind,omitempty"`
	Plugin     string                        `json:"plugin,omitempty"`
	Connection string                        `json:"connection,omitempty"`
	Page       string                        `json:"page,omitempty"`
	Reference  *resourcev2.ResourceReference `json:"reference,omitempty"`
	AddressKey string                        `json:"addressKey,omitempty"`
	Part       *resourcev2.Part              `json:"part,omitempty"`
}

type (
	// ProblemsOwner is the owner of the answers that the problems arm shares.
	ProblemsOwner = AnswerOwner[ProblemsBinding, ProblemsPayload]
	// ProblemsReader reads one problems binding for one audience.
	ProblemsReader = AnswerReader[ProblemsPayload]
	// ProblemsArm is the arm of the data plane that reads problems.
	ProblemsArm = AnswerArm[ProblemsBinding, ProblemsPayload]
)

var _ Arm = (*ProblemsArm)(nil)

// The bounds that a finding of problems names.
const (
	// problemsMore says that the search matches more than the rows of the answer.
	problemsMore = "more"
	// problemsUnsure says that some of what there is to know is not known.
	problemsUnsure = "unsure"
)

// NewProblemsArm makes the arm over an owner of problems.
func NewProblemsArm(owner ProblemsOwner, delivery *Delivery, options ...AnswerOption) *ProblemsArm {
	return newAnswerArm(answerKind[ProblemsBinding, ProblemsPayload]{
		source: SourceProblems, event: KindProblems,
		put:     func(event *Event, answer *ProblemsPayload) { event.Problems = answer },
		finding: findingOfProblems, state: StateOfProblems, oversized: nil,
	}, owner, delivery, options)
}

func findingOfProblems(answer ProblemsPayload) AnswerFinding {
	finding := AnswerFinding{Pending: false, Status: SchemaAvailable, Code: "", Truncation: ""}
	switch {
	case answer.Total+answer.Unsure > len(answer.Rows):
		finding.Truncation = problemsMore
	case answer.Unsure > 0 || answer.LeftOut > 0 || answer.Unread > 0 || answer.Checking:
		finding.Truncation = problemsUnsure
	}
	return finding
}

// StateOfProblems maps what the owner of the problems says onto the state of a reader. It is the table of [StateOfSchema] with the list as the owner. An answer with
// every problem that matches, all confirmed, is complete; one that the limit cut short is partial and truncated by it; and one that lacks what was not checked is partial.
func StateOfProblems(key Key, finding AnswerFinding, asOf time.Time, degraded bool) DataState {
	bound := finding.Truncation
	finding.Truncation = ""
	s := StateOfSchema(key, finding, asOf, degraded)
	s.Source.Owner = OwnerProblems
	switch bound {
	case problemsMore:
		s.Coverage, s.Truncated = CoveragePartial, TruncationLimit
	case problemsUnsure:
		s.Coverage = CoveragePartial
	}
	return s
}
