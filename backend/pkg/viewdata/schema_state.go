package viewdata

import "time"

// SchemaStatus says what the catalog found when it read the schema that a binding names. The words are the ones the editor's schema has always told: they say what a page
// may draw, and the one [DataState] of the binding says how far to trust it.
type SchemaStatus string

// The statuses of a schema. They are declared together, in one block of one file.
const (
	// SchemaAvailable means the plugin gave a schema, and the host read it.
	SchemaAvailable SchemaStatus = "available"
	// SchemaAbsent means the plugin says the type has no schema. It is an answer, and a complete one.
	SchemaAbsent SchemaStatus = "absent"
	// SchemaUnavailable means the plugin could not give the schema now, and may later.
	SchemaUnavailable SchemaStatus = "unavailable"
	// SchemaUnsupported means the plugin gave the schema in a form the host does not read.
	SchemaUnsupported SchemaStatus = "unsupported"
	// SchemaInvalid means the plugin gave a schema that is not valid, or the binding names a path that the schema does not have.
	SchemaInvalid SchemaStatus = "invalid"
	// SchemaLimit means the schema is over a limit of the host's.
	SchemaLimit SchemaStatus = "limit"
)

// The bounds that a navigation of a schema reports, in the words of the catalog's own report.
const (
	// SchemaTruncatedFields means the catalog listed some of the fields below a path, and not all.
	SchemaTruncatedFields = "fields"
	// SchemaTruncatedVisits means the catalog ended its walk of the schema before it was done.
	SchemaTruncatedVisits = "visits"
)

// AnswerFinding is what the owner of an answer said of one read, in the words of the schemas: the input of the row of a mapping table. An owner that made its answer says available.
type AnswerFinding struct {
	// Pending says that the first read of the binding has not ended: there is nothing to say yet.
	Pending bool
	// Status is what the catalog found. It is empty when the read ended with no answer, and Code then says why.
	Status SchemaStatus
	// Code is the machine code of an answer that is not available, or of a read that gave none. It is one of the host's reviewed codes, and what a plugin wrote of it is never read.
	Code string
	// Truncation is the bound that a navigation of a path reported, or empty when it reported none.
	Truncation string
}

// StateOfSchema maps what the catalog says of a read of a schema onto a [DataState], for the reader of the binding whose upstream key is key. asOf is when the catalog last
// confirmed the data, and the zero time when it has not. degraded says that the reader's window is over its budget of bytes, as it does for a source session.
//
// The table, by what the catalog said:
//
//	pending                           loading      stale  coverage unknown
//	available, absent                 ready        live   coverage complete; stale while the window is over its budget
//	available, a path cut short       ready        live   coverage partial, truncated by limit (fields) or by budget (visits)
//	unavailable                       unavailable  stale  coverage unknown; the code, or UNAVAILABLE
//	unsupported                       failed       stale  coverage unknown; UNSUPPORTED
//	invalid                           failed       stale  coverage unknown; INVALID_REQUEST
//	limit                             failed       stale  coverage unknown; RESOURCE_LIMIT
//	no answer                         denied, unavailable or failed, by the code; stale; coverage unknown; the error
//	any other status                  failed       stale  coverage unknown; INTERNAL
//
// An absent schema is an answer: the plugin says there is none, and the whole of what it says is read. A schema is followed: the arm reads it again when the plugin's
// catalog changes revision, so what it has read is live. Every row that holds no answer is unknown in coverage and stale, whatever an earlier read held. A bound that the
// table does not know is never a complete answer. The error of every row is in the host's own words.
func StateOfSchema(key Key, finding AnswerFinding, asOf time.Time, degraded bool) DataState {
	s := DataState{
		Phase: PhaseFailed, Freshness: FreshnessStale, Coverage: CoverageUnknown, Truncated: TruncationNone, AsOf: asOf,
		Source: StateSource{Owner: OwnerCatalog, Key: key.String()}, Error: nil,
	}
	if finding.Pending {
		s.Phase = PhaseLoading
		return s
	}
	switch finding.Status {
	case SchemaAvailable, SchemaAbsent:
		s.Phase, s.Coverage = PhaseReady, CoverageComplete
		if !degraded {
			s.Freshness = FreshnessLive
		}
		switch finding.Truncation {
		case "":
		case SchemaTruncatedFields:
			s.Coverage, s.Truncated = CoveragePartial, TruncationLimit
		case SchemaTruncatedVisits:
			s.Coverage, s.Truncated = CoveragePartial, TruncationBudget
		default:
			s.Coverage = CoverageUnknown
		}
	case SchemaUnavailable:
		s.Phase = PhaseUnavailable
		s.Error = &StateError{Code: schemaOrCode(finding.Code, schemaCodeUnavailable), Message: "This data cannot be reached right now.", Reason: ""}
	case SchemaUnsupported:
		s.Error = &StateError{Code: codeUnsupported, Message: "The plugin describes this data in a form the host does not read.", Reason: ""}
	case SchemaInvalid:
		s.Error = &StateError{Code: codeInvalid, Message: "The plugin's description of this data is not valid.", Reason: ""}
	case SchemaLimit:
		s.Error = &StateError{Code: schemaCodeLimit, Message: "The description of this data is over a limit of the host's.", Reason: ""}
	case "":
		s.Phase, s.Error = failureOfCode(schemaOrCode(finding.Code, codeInternal))
	default:
		s.Error = &StateError{Code: codeInternal, Message: "The owner of this data reported a state that the host does not know.", Reason: ""}
	}
	return s
}

// The codes that the schema rows say that the other tables of the package have no word for.
const (
	schemaCodeLimit       = "RESOURCE_LIMIT"
	schemaCodeUnavailable = "UNAVAILABLE"
)

func schemaOrCode(code, otherwise string) string {
	if code == "" {
		return otherwise
	}
	return code
}
