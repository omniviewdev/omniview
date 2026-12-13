package graphhistory

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// MaxActionLinks bounds the number of links in one action run.
	MaxActionLinks = 4097
	// MaxActionRunBytes bounds an action run encoded as compact JSON.
	MaxActionRunBytes = 2 << 20
	// MaxActionRunsPageBytes bounds the compact projected page, including Next. A page can exceed it
	// only when a single valid run needs the full row budget plus the bounded envelope and cursor.
	MaxActionRunsPageBytes = 2 << 20
	// DefaultActionRuns is the page size when a query leaves Limit at zero.
	DefaultActionRuns = 50
	// MaxActionRuns is the largest page size.
	MaxActionRuns = 200
)

const (
	ActionRoleTarget           = "target"
	ActionRoleAffected         = "affected"
	ActionDispositionAccepted  = "accepted"
	ActionDispositionUncertain = "uncertain"
)

// ActionRun is the terminal record of one action attempt. It carries no raw parameters, result data,
// or session ID. A run may have no links when no resource identity was established.
type ActionRun struct {
	// Environment is an ensured environment, including for runs with no links.
	Environment Environment `json:"environment"`
	RunID       string      `json:"runId"`
	PluginID    string      `json:"pluginId"`
	// ActionID is the SDK descriptor ID. It is bounded by the encoded run, not by MaxNameBytes.
	ActionID string `json:"actionId"`
	// DescriptorDigest is the lowercase hexadecimal SHA-256 of the canonical SDK descriptor.
	DescriptorDigest string `json:"descriptorDigest"`
	// ParamsHash is a keyed digest of canonical, safe parameters, in lowercase hexadecimal.
	ParamsHash string `json:"paramsHash"`
	// ActorKind is person or agent. Only agent has a SessionLabel, an eight-character short label.
	ActorKind    string `json:"actorKind"`
	SessionLabel string `json:"sessionLabel"`
	// Outcome is succeeded, failed, cancelled, denied, unknown, or skipped.
	Outcome  string  `json:"outcome"`
	RetryOf  string  `json:"retryOf"`
	ParentID string  `json:"parentId"`
	Started  Instant `json:"started"`
	Finished Instant `json:"finished"`
	// Admitted is the history clock stamp the host took when it admitted the attempt. It fences writes
	// across a clear, independently of the wall-clock Started and Finished. Empty means Started.
	Admitted Instant `json:"admitted,omitempty"`
	// Incomplete means the run does not have complete affected-resource evidence.
	Incomplete bool         `json:"incomplete"`
	Links      []ActionLink `json:"links"`
}

// ActionLink relates an attempt to one exact resource identity. An empty incarnation names an
// identity with no known incarnation; it does not match any nonempty incarnation.
type ActionLink struct {
	Node        Ref    `json:"node"`
	Incarnation string `json:"incarnation"`
	// Role is target (the intended resource) or affected (evidence of a mutation).
	Role string `json:"role"`
	// Disposition is accepted or uncertain for an affected resource and empty for a target.
	Disposition string `json:"disposition"`
}

// ActionRunsQuery selects terminal attempts by one exact resource identity and finish time.
type ActionRunsQuery struct {
	Node        Ref    `json:"node"`
	Incarnation string `json:"incarnation"`
	// From is inclusive, and empty means no lower bound. An explicit To is exclusive; empty reads through now.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Limit is DefaultActionRuns when zero and at most MaxActionRuns.
	Limit int `json:"limit"`
	// Cursor is the opaque continuation of the same identity and time window.
	Cursor string       `json:"cursor"`
	Allow  []Population `json:"allow"`
}

// ActionRunsResult is a page ordered by decreasing finish time, then by decreasing run ID
// (bytewise). Each run includes only the links to the exact queried identity. A page stops at the
// run limit or [MaxActionRunsPageBytes]. Next is empty only on the last page, even if the byte
// limit stopped a page before its run limit. An identity with no matching runs has an empty page.
type ActionRunsResult struct {
	Runs []ActionRun `json:"runs"`
	Next string      `json:"next"`
}

// Validate checks record shape, link identity and bounds. The sink checks whether the environment
// was ensured and whether the run ID is already in use.
func (r ActionRun) Validate() error {
	_, err := r.validate()
	return err
}

type actionRunFootprint struct {
	finished int64
	bytes    int
}

func (r *ActionRun) validate() (actionRunFootprint, error) {
	if err := r.validateMetadata(); err != nil {
		return actionRunFootprint{}, err
	}
	finished, err := r.validateTimes()
	if err != nil {
		return actionRunFootprint{}, err
	}
	size, err := r.validateLinks()
	if err != nil {
		return actionRunFootprint{}, err
	}
	return actionRunFootprint{finished: finished, bytes: size}, nil
}

func (r *ActionRun) validateMetadata() error {
	if r.Environment == "" || !ValidText(string(r.Environment)) {
		return invalidActionRun("an action run needs an environment")
	}
	if len(r.ActionID) > MaxActionRunBytes {
		return errActionRunSize
	}
	if r.RunID == "" || r.PluginID == "" || r.ActionID == "" ||
		!ValidLabelValue(r.RunID) || !ValidLabelValue(r.PluginID) || !utf8.ValidString(r.ActionID) ||
		!ValidLabelValue(r.RetryOf) || !ValidLabelValue(r.ParentID) {
		return invalidActionRun("invalid action run identity")
	}
	if !validActionDigest(r.DescriptorDigest) || !validActionDigest(r.ParamsHash) {
		return invalidActionRun("invalid action run digest")
	}
	switch r.ActorKind {
	case "person":
		if r.SessionLabel != "" {
			return invalidActionRun("a person has no session label")
		}
	case "agent":
		if !validSessionLabel(r.SessionLabel) {
			return invalidActionRun("an agent needs a short session label")
		}
	default:
		return invalidActionRun("invalid action run actor")
	}
	switch r.Outcome {
	case "succeeded", "failed", "cancelled", "denied", "unknown", "skipped":
		return nil
	default:
		return invalidActionRun("invalid action run outcome")
	}
}

func (r *ActionRun) validateTimes() (int64, error) {
	started, err := r.Started.Micros()
	if err != nil {
		return 0, err
	}
	finished, err := r.Finished.Micros()
	if err != nil {
		return 0, err
	}
	if started == 0 || finished < started {
		return 0, invalidActionRun("an action run needs a start and an ordered finish")
	}
	if _, admissionErr := r.Admitted.Micros(); admissionErr != nil {
		return 0, admissionErr
	}
	return finished, nil
}

func (r *ActionRun) validateLinks() (int, error) {
	if len(r.Links) > MaxActionLinks {
		return 0, invalidActionRun("too many action run links")
	}
	size := r.jsonBaseBytes()
	if size > MaxActionRunBytes {
		return 0, errActionRunSize
	}
	type linkKey struct {
		node        Ref
		incarnation string
		role        string
	}
	var seen map[linkKey]struct{}
	if len(r.Links) > 1 {
		seen = make(map[linkKey]struct{}, len(r.Links))
	}
	for _, link := range r.Links {
		if err := link.validate(r.Environment); err != nil {
			return 0, err
		}
		size += link.EncodedBytes()
		if size > MaxActionRunBytes {
			return 0, errActionRunSize
		}
		if seen != nil {
			key := linkKey{node: link.Node, incarnation: link.Incarnation, role: link.Role}
			if _, duplicate := seen[key]; duplicate {
				return 0, invalidActionRun("duplicate action link identity and role")
			}
			seen[key] = struct{}{}
		}
	}
	return size, nil
}

func (link ActionLink) validate(environment Environment) error {
	if err := link.Node.Validate(); err != nil {
		return err
	}
	if link.Node.Environment != environment || !ValidText(link.Incarnation) {
		return invalidActionRun("invalid action link identity")
	}
	switch link.Role {
	case ActionRoleTarget:
		if link.Disposition != "" {
			return invalidActionRun("an action target has no disposition")
		}
	case ActionRoleAffected:
		if link.Disposition != ActionDispositionAccepted && link.Disposition != ActionDispositionUncertain {
			return invalidActionRun("invalid affected action link disposition")
		}
	default:
		return invalidActionRun("invalid action link role")
	}
	return nil
}

// Count the compact JSON encoding without allocating it again in the sink and in the reader.
const (
	actionRunJSONBase  = len(`{"environment":"","runId":"","pluginId":"","actionId":"","descriptorDigest":"","paramsHash":"","actorKind":"","sessionLabel":"","outcome":"","retryOf":"","parentId":"","started":"","finished":"","incomplete":false,"links":[]}`)
	actionLinkJSONBase = len(`{"node":{"environment":"","type":"","scope":"","name":""},"incarnation":"","role":"","disposition":""}`)
)

func (r *ActionRun) jsonBaseBytes() int {
	size := actionRunJSONBase + max(0, len(r.Links)-1) + jsonStringBytes(string(r.Environment)) + jsonStringBytes(r.RunID) +
		jsonStringBytes(r.PluginID) + jsonStringBytes(r.ActionID) + jsonStringBytes(r.RetryOf) + jsonStringBytes(r.ParentID) +
		len(r.DescriptorDigest) + len(r.ParamsHash) + len(r.ActorKind) + len(r.SessionLabel) + len(r.Outcome) +
		len(r.Started) + len(r.Finished)
	if !r.Admitted.IsZero() {
		size += len(`,"admitted":""`) + len(r.Admitted)
	}
	if r.Incomplete {
		size-- // true is one byte shorter than false.
	}
	if r.Links == nil {
		size += 2 // null instead of [].
	}
	return size
}

// EncodedBytes is the compact JSON length of a valid run, excluding any page separator.
func (r ActionRun) EncodedBytes() int {
	size := r.jsonBaseBytes()
	for _, link := range r.Links {
		size += link.EncodedBytes()
	}
	return size
}

// ActionRunsPageBytes is the compact JSON length of a projected page. Count and runsBytes are
// the number and total encoded bytes of its runs; an empty page uses an empty array.
func ActionRunsPageBytes(count, runsBytes int, next string) int {
	return len(`{"runs":[],"next":""}`) + runsBytes + max(0, count-1) + jsonStringBytes(next)
}

// EncodedBytes is the compact JSON length of a valid link, excluding any list separator.
func (link ActionLink) EncodedBytes() int {
	return actionLinkJSONBase + jsonStringBytes(string(link.Node.Environment)) + jsonStringBytes(link.Node.Type) +
		jsonStringBytes(link.Node.Scope) + jsonStringBytes(link.Node.Name) + jsonStringBytes(link.Incarnation) +
		len(link.Role) + len(link.Disposition)
}

// jsonStringBytes counts the encoded content of valid UTF-8 text (without quotes), with the
// same escaping as json.Marshal.
func jsonStringBytes(text string) int {
	size := len(text)
	for _, char := range text {
		switch char {
		case '"', '\\', '\b', '\f', '\n', '\r', '\t':
			size++
		case '<', '>', '&':
			size += 5
		case '\u2028', '\u2029':
			size += 3
		default:
			if char < ' ' {
				size += 5
			}
		}
	}
	return size
}

const (
	actionDigestHexBytes    = 2 * sha256.Size
	actionSessionLabelBytes = 8
)

func validActionDigest(digest string) bool {
	if len(digest) != actionDigestHexBytes {
		return false
	}
	for i := range len(digest) {
		b := digest[i]
		switch {
		case b >= '0' && b <= '9', b >= 'a' && b <= 'f':
		default:
			return false
		}
	}
	return true
}

func validSessionLabel(label string) bool {
	if len(label) != actionSessionLabelBytes {
		return false
	}
	for i := range len(label) {
		b := label[i]
		switch {
		case b >= '0' && b <= '9', b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b == '-', b == '_':
		default:
			return false
		}
	}
	return true
}

var errActionRunSize = invalidActionRun("action run encoding exceeds the size bound")

func invalidActionRun(message string) error {
	return fmt.Errorf("%w: %s", ErrInvalid, message)
}

// Validate checks the exact identity, window, allow list, and page bounds. A nonempty allow list
// that excludes the queried node returns ErrNotFound, independent of what has been recorded.
func (q ActionRunsQuery) Validate() error {
	_, _, err := q.validate()
	return err
}

func (q ActionRunsQuery) validate() (int64, int64, error) {
	if err := q.Node.Validate(); err != nil {
		return 0, 0, err
	}
	if !ValidText(q.Incarnation) {
		return 0, 0, invalidActionRun("invalid action query incarnation")
	}
	from, err := q.From.Micros()
	if err != nil {
		return 0, 0, err
	}
	to, err := q.To.Micros()
	if err != nil {
		return 0, 0, err
	}
	if to != 0 && from >= to {
		return 0, 0, invalidActionRun("invalid action query window")
	}
	if q.Limit < 0 || q.Limit > MaxActionRuns || !validActionCursor(q.Cursor) {
		return 0, 0, invalidActionRun("invalid action query page")
	}
	if allowErr := ValidateAllow(q.Allow); allowErr != nil {
		return 0, 0, allowErr
	}
	if !slices.ContainsFunc(q.Allow, func(p Population) bool { return p.Covers(q.Node) }) {
		return 0, 0, ErrNotFound
	}
	return from, to, nil
}

func validActionCursor(cursor string) bool {
	return len(cursor) <= MaxCursorBytes && utf8.ValidString(cursor) && !strings.ContainsRune(cursor, 0)
}

// Validate checks a full page before any of it is forwarded. It cannot interpret opaque cursors
// or check a default end time against the provider's clock.
func (r ActionRunsResult) Validate(query ActionRunsQuery) error {
	from, to, err := query.validate()
	if err != nil {
		return err
	}
	limit := query.Limit
	if limit == 0 {
		limit = DefaultActionRuns
	}
	if len(r.Runs) > limit || !validActionCursor(r.Next) || (r.Next != "" && (len(r.Runs) == 0 || r.Next == query.Cursor)) {
		return invalidActionRun("invalid action result page")
	}
	return r.validateRuns(&query, from, to)
}

func (r ActionRunsResult) validateRuns(query *ActionRunsQuery, from, to int64) error {
	size := ActionRunsPageBytes(len(r.Runs), 0, r.Next)
	seen := make(map[string]struct{}, len(r.Runs))
	var priorFinished int64
	var priorID string
	for i := range r.Runs {
		run := &r.Runs[i]
		checked, err := run.validateProjection(query, from, to)
		if err != nil {
			return err
		}
		size += checked.bytes
		if len(r.Runs) > 1 && size > MaxActionRunsPageBytes {
			return invalidActionRun("action result page exceeds the size bound")
		}
		finished := checked.finished
		if i != 0 && (finished > priorFinished || (finished == priorFinished && run.RunID >= priorID)) {
			return invalidActionRun("action result is out of order")
		}
		if _, duplicate := seen[run.RunID]; duplicate {
			return invalidActionRun("duplicate action result run")
		}
		seen[run.RunID] = struct{}{}
		priorFinished, priorID = finished, run.RunID
	}
	return nil
}

func (r *ActionRun) validateProjection(query *ActionRunsQuery, from, to int64) (actionRunFootprint, error) {
	const maxProjectedActionLinks = 2 // One link for each role on the requested identity.
	if r.Environment != query.Node.Environment || len(r.Links) == 0 || len(r.Links) > maxProjectedActionLinks {
		return actionRunFootprint{}, invalidActionRun("invalid action result identity")
	}
	for _, link := range r.Links {
		if link.Node != query.Node || link.Incarnation != query.Incarnation {
			return actionRunFootprint{}, invalidActionRun("action result links a different identity")
		}
	}
	checked, err := r.validate()
	if err != nil {
		return actionRunFootprint{}, err
	}
	if checked.finished < from || (to != 0 && checked.finished >= to) {
		return actionRunFootprint{}, invalidActionRun("action result is outside its time window")
	}
	return checked, nil
}
