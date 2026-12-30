package viewdata

import "time"

// The counts arm answers the bindings of the source counts: how many resources a connection has of each of some types. The host already holds the rows of most of them, so a count is
// the size of a source session, and it is told again when that size changes.

// KindCounts is the kind of the event that tells a window the answer of a counts binding.
const KindCounts = "counts"

// CountsPayload is what the counts arm tells a window: one row for each type that the binding names, in the order of the binding.
type CountsPayload struct {
	Rows []TypeCount `json:"rows"`
}

// TypeCount is how many resources of one type the connection has in the scope of the binding, or why nobody can say.
type TypeCount struct {
	Type string `json:"type"`
	// Count is the number. A type with none has a zero, and a type that was not counted has no number and a reason.
	Count *int64 `json:"count,omitempty"`
	// Approximate says that the number is the plugin's estimate, or the size of a listing that is not known to be whole.
	Approximate bool `json:"approximate,omitempty"`
	// Reason says why there is no number.
	Reason CountReason `json:"reason,omitempty"`
}

// CountReason says why a type has no number.
type CountReason string

// The reasons. They are declared together, in one block of one file.
const (
	// CountLoading means that the resources are being read, or are about to be: the number follows by itself.
	CountLoading CountReason = "loading"
	// CountNoAccess means that the reader may not list the type.
	CountNoAccess CountReason = "noAccess"
	// CountUnavailable means that the connection does not serve the type, or could not count it.
	CountUnavailable CountReason = "unavailable"
)

type (
	// CountsOwner is the owner of the counts that the counts arm shares.
	CountsOwner = AnswerOwner[CountsBinding, CountsPayload]
	// CountsReader reads one counts binding for one audience.
	CountsReader = AnswerReader[CountsPayload]
	// CountsArm is the arm of the data plane that counts.
	CountsArm = AnswerArm[CountsBinding, CountsPayload]
)

var _ Arm = (*CountsArm)(nil)

// countsMissing is the bound that a finding names when some of its rows have no number.
const countsMissing = "missing"

// NewCountsArm makes the arm over an owner of counts.
func NewCountsArm(owner CountsOwner, delivery *Delivery, options ...AnswerOption) *CountsArm {
	return newAnswerArm(answerKind[CountsBinding, CountsPayload]{
		source: SourceCounts, event: KindCounts,
		put:     func(event *Event, answer *CountsPayload) { event.Counts = answer },
		finding: findingOfCounts, state: StateOfCounts, oversized: nil,
	}, owner, delivery, options)
}

func findingOfCounts(answer CountsPayload) AnswerFinding {
	finding := AnswerFinding{Pending: false, Status: SchemaAvailable, Code: "", Truncation: ""}
	for i := range answer.Rows {
		if answer.Rows[i].Count == nil {
			finding.Truncation = countsMissing
		}
	}
	return finding
}

// StateOfCounts maps what the owner of the counts says onto the state of a reader. It is the table of [StateOfSchema] with the sessions as the owner. An answer whose every type has a
// number is complete, and one that lacks a number is partial: its row says why.
func StateOfCounts(key Key, finding AnswerFinding, asOf time.Time, degraded bool) DataState {
	missing := finding.Truncation == countsMissing
	finding.Truncation = ""
	s := StateOfSchema(key, finding, asOf, degraded)
	s.Source.Owner = OwnerSessions
	if missing {
		s.Coverage = CoveragePartial
	}
	return s
}
