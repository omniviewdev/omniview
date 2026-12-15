package graphhistory

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"unicode"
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
	// ActorKind is person, agent or automation. Only agents and automations have a SessionLabel:
	// the first eight characters of the session or grant ID, respectively.
	ActorKind    string        `json:"actorKind"`
	SessionLabel string        `json:"sessionLabel"`
	Origin       *ActionOrigin `json:"origin,omitempty"`
	// Outcome is succeeded, failed, cancelled, denied, unknown, or skipped.
	Outcome  string  `json:"outcome"`
	RetryOf  string  `json:"retryOf"`
	ParentID string  `json:"parentId"`
	Started  Instant `json:"started"`
	Finished Instant `json:"finished"`
	// Admitted is the history clock stamp the host took when it admitted the attempt. It fences writes
	// across a clear, independently of the wall-clock Started and Finished. Empty means Started.
	Admitted Instant `json:"admitted,omitempty"`
	// Recorded is the instant at which the sink committed the run, in the clock of the history ([Sink.Clock]), and not the host's: the sink stamps it, and a
	// run that the host gives with one is recorded with the sink's own. It is later than the Recorded of every run committed before it, so that the order of the
	// instants is the order of the commits, and no later than the clock when the call that recorded it returns. A run that the sink repeats keeps the first. Every run
	// that a read returns carries it. It is what a read by populations windows and orders by ([PopulationActionRunsQuery]), and not Finished, which the host reads
	// from its own clock before a worker records the run: a run that finished before a window ended and is recorded after it belongs to the window that follows.
	//
	// A history that kept runs from before the sink stamped them, in a journal of an older layout, holds some that have no stamp, and every run that a read returns
	// carries one. So when the history is opened, a run without one takes Recorded := Finished, kept below the first stamp that the sink gives after the opening:
	// its Finished, or the clock of the history at the moment it is opened when that is earlier, which is before every stamp given afterwards. The order of the
	// instants is then still the order of the commits, and a read by populations holds the runs that were kept in the order they finished.
	Recorded Instant `json:"recorded,omitempty"`
	// Incomplete means the run does not have complete affected-resource evidence.
	Incomplete bool         `json:"incomplete"`
	Links      []ActionLink `json:"links"`
}

// ActionOrigin identifies the check, finding and fix that prompted a run. OfRun names the run
// being undone and is present only for a rollback. No raw evidence is recorded.
type ActionOrigin struct {
	Kind         string `json:"kind"`
	CheckID      string `json:"checkId"`
	CheckVersion string `json:"checkVersion"`
	FindingID    string `json:"findingId"`
	FixID        string `json:"fixId"`
	EvidenceHash string `json:"evidenceHash"`
	OfRun        string `json:"ofRun,omitempty"`
}

// Validate checks the complete origin, including the evidence digest.
func (o ActionOrigin) Validate() error {
	const (
		idBytes      = 128
		versionBytes = 32
		runBytes     = 64
	)
	switch o.Kind {
	case "fix":
		if o.OfRun != "" {
			return invalidActionRun("a fix cannot name a run to undo")
		}
	case "rollback":
		if !validOriginText(o.OfRun, runBytes) {
			return invalidActionRun("a rollback needs a run to undo")
		}
	default:
		return invalidActionRun("invalid action origin kind")
	}
	if !validOriginText(o.CheckID, idBytes) || !validOriginText(o.CheckVersion, versionBytes) ||
		!validOriginText(o.FindingID, idBytes) || !validOriginText(o.FixID, idBytes) {
		return invalidActionRun("invalid action origin identity")
	}
	if len(o.EvidenceHash) != actionDigestHexBytes || strings.IndexFunc(o.EvidenceHash, func(r rune) bool {
		return !unicode.Is(unicode.ASCII_Hex_Digit, r)
	}) >= 0 {
		return invalidActionRun("invalid action origin evidence hash")
	}
	return nil
}

func validOriginText(text string, limit int) bool {
	return text != "" && len(text) <= limit && utf8.ValidString(text) && strings.IndexFunc(text, unicode.IsControl) < 0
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
	recorded int64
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
	recorded, _ := r.Recorded.Micros()
	return actionRunFootprint{finished: finished, recorded: recorded, bytes: size}, nil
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
	case "automation":
		if !validSessionLabel(r.SessionLabel) {
			return invalidActionRun("an automation needs a short grant label")
		}
	default:
		return invalidActionRun("invalid action run actor")
	}
	if r.Origin != nil {
		if err := r.Origin.Validate(); err != nil {
			return err
		}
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
	if _, recordedErr := r.Recorded.Micros(); recordedErr != nil {
		return 0, recordedErr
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
	actionRunJSONBase    = len(`{"environment":"","runId":"","pluginId":"","actionId":"","descriptorDigest":"","paramsHash":"","actorKind":"","sessionLabel":"","outcome":"","retryOf":"","parentId":"","started":"","finished":"","incomplete":false,"links":[]}`)
	actionOriginJSONBase = len(`,"origin":{"kind":"","checkId":"","checkVersion":"","findingId":"","fixId":"","evidenceHash":""}`)
	actionLinkJSONBase   = len(`{"node":{"environment":"","type":"","scope":"","name":""},"incarnation":"","role":"","disposition":""}`)
)

func (r *ActionRun) jsonBaseBytes() int {
	size := actionRunJSONBase + max(0, len(r.Links)-1) + jsonStringBytes(string(r.Environment)) + jsonStringBytes(r.RunID) +
		jsonStringBytes(r.PluginID) + jsonStringBytes(r.ActionID) + jsonStringBytes(r.RetryOf) + jsonStringBytes(r.ParentID) +
		len(r.DescriptorDigest) + len(r.ParamsHash) + len(r.ActorKind) + len(r.SessionLabel) + len(r.Outcome) +
		len(r.Started) + len(r.Finished)
	if o := r.Origin; o != nil {
		size += actionOriginJSONBase + len(o.Kind) + jsonStringBytes(o.CheckID) + jsonStringBytes(o.CheckVersion) +
			jsonStringBytes(o.FindingID) + jsonStringBytes(o.FixID) + len(o.EvidenceHash)
		if o.OfRun != "" {
			size += len(`,"ofRun":""`) + jsonStringBytes(o.OfRun)
		}
	}
	if !r.Admitted.IsZero() {
		size += len(`,"admitted":""`) + len(r.Admitted)
	}
	if !r.Recorded.IsZero() {
		size += len(`,"recorded":""`) + len(r.Recorded)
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

// PopulationActionRunsQuery selects the terminal attempts that link resources of populations, as a feed over a window, with a cursor of its own: the
// read that the hub merges with the changes of the same populations by instant, so that a restart shows beside the change that follows it.
//
// A run is in the feed when it has a link to a resource of one of Populations that Allow admits, and the window holds the instant it was recorded
// ([ActionRun.Recorded]), and not the one it finished: after From, which is exclusive, and no later than To, which is inclusive; an empty From is the start of the
// history. This is the window of [ChangesQuery], in the same clock, so that the two feeds of one window tile. Finished is the host's own time, taken before a worker
// records the run, so a window that went by it would miss a run that finished before the window ended and was recorded after it: a run is in the window that holds the
// commit of it. Runs come in order of time, oldest first: by the instant they were recorded, and bytewise by run ID for runs recorded at one instant.
//
// A window that has no end of its own is fixed by its first page, as that of every feed is (see [PopulationChangesQuery]): an empty To is the Settled of the first page,
// when it says one, and the cursor that the page gives carries that instant, so that every page that follows ends the window at the same instant. A cursor holds no other
// state of the history: it names where the order was left, so that following Next to the last page returns every run of the window once. A run that is recorded while the
// pages are read is recorded after the end that the first page fixed, and belongs to the window that follows, which begins at that end: reading the clock again on every
// page would tell it in this window and in that one.
//
// The answer says how far it can be trusted as every read does ([PopulationActionRunsResult.Settled]), and for runs the rule is that of frames: every run
// that links a resource of a population of Allow and was recorded at or before the Settled of an answer is committed before the answer is read, so a window that
// ends at it holds every run of it, and the window that begins there holds the rest. A run that is being recorded when the read begins is recorded after its
// Settled, which is never before the Recorded of the last run that was recorded for the list. A watch that is told of the commit of a run by [EventCommitted]
// reads a window that ends at the [Event.At] of the event, which is not before the Recorded of the run.
//
// Each run is returned with the links to the resources of those populations and no other, as [ActionRunsQuery] returns the links to one resource: a run
// that touched a resource outside the populations, or outside the allow list, does not say so. A page stops at the run limit or at
// [MaxActionRunsPageBytes], counted by [ActionRunsPageBytes], and Next is empty only on the last page.
type PopulationActionRunsQuery struct {
	// Populations are the populations whose resources the runs link, at least one and at most MaxAllow, each within Allow: one that the list does not
	// hold, or that is of an environment being cleared and the list holds no other, is [ErrNotFound], as a root outside it is.
	Populations []Population `json:"populations"`
	// From is the start of the window, exclusive, and To its end, inclusive. An empty To is the Settled of the first page, which the cursor carries to the pages that follow.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Limit is DefaultActionRuns when zero and at most MaxActionRuns.
	Limit int `json:"limit"`
	// Cursor continues a result: the Next of the page before it, for the same populations and window. It carries the end that the first page fixed.
	Cursor string `json:"cursor"`
	// Allow is what the caller may read.
	Allow []Population `json:"allow"`
}

// outsideWindow reports whether an instant is not after the start of a window, which is exclusive, or is after its end, which is inclusive and zero for none.
func outsideWindow(at, from, to int64) bool {
	return at <= from || (to != 0 && at > to)
}

// notAfter reports whether a run, by the instant it was recorded and its identifier, does not come after the one before it in order of time and then identifier.
func notAfter(recorded int64, id string, priorRecorded int64, priorID string) bool {
	return recorded < priorRecorded || (recorded == priorRecorded && id <= priorID)
}

// PopulationActionRunsResult is a page of runs in order of time, oldest first, as they were recorded.
type PopulationActionRunsResult struct {
	Runs []ActionRun `json:"runs"`
	// Next is the cursor of the next page, empty only on the last page.
	Next string `json:"next"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}

// Validate checks the populations, the window, the page and the allow list. A population outside the allow list is for the implementation to refuse as
// [ErrNotFound].
func (q PopulationActionRunsQuery) Validate() error {
	if len(q.Populations) == 0 || len(q.Populations) > MaxAllow {
		return fmt.Errorf("%w: a read of action runs names from one to %d populations", ErrInvalid, MaxAllow)
	}
	for _, population := range q.Populations {
		if err := population.Validate(); err != nil {
			return err
		}
	}
	return validFeed(q.From, q.To, q.Limit, MaxActionRuns, q.Cursor, q.Allow)
}

// Validate checks a full page before any of it is forwarded, as [ActionRunsResult.Validate] does: it holds at most the limit of runs recorded within the
// window, oldest first by the instant they were recorded with no run twice, each a valid run that says when it was recorded and whose links are all to
// resources of the populations the query names and the allow list holds, and the encoding of the page within [MaxActionRunsPageBytes]. It cannot interpret an
// opaque cursor, so it cannot check that a page ends its window where the first page fixed it.
func (r PopulationActionRunsResult) Validate(query PopulationActionRunsQuery) error {
	if err := query.Validate(); err != nil {
		return err
	}
	from, _ := query.From.Micros()
	to, _ := query.To.Micros()
	limit := query.Limit
	if limit == 0 {
		limit = DefaultActionRuns
	}
	if len(r.Runs) > limit || !validActionCursor(r.Next) || (r.Next != "" && (len(r.Runs) == 0 || r.Next == query.Cursor)) {
		return invalidActionRun("invalid action result page")
	}
	size := ActionRunsPageBytes(len(r.Runs), 0, r.Next)
	seen := make(map[string]struct{}, len(r.Runs))
	var priorRecorded int64
	var priorID string
	for i := range r.Runs {
		run := &r.Runs[i]
		footprint, err := run.validatePopulations(&query)
		if err != nil {
			return err
		}
		size += footprint.bytes
		if len(r.Runs) > 1 && size > MaxActionRunsPageBytes {
			return invalidActionRun("action result page exceeds the size bound")
		}
		if outsideWindow(footprint.recorded, from, to) {
			return invalidActionRun("action result is outside its time window")
		}
		if i != 0 && notAfter(footprint.recorded, run.RunID, priorRecorded, priorID) {
			return invalidActionRun("action result is out of order")
		}
		if _, duplicate := seen[run.RunID]; duplicate {
			return invalidActionRun("duplicate action result run")
		}
		seen[run.RunID] = struct{}{}
		priorRecorded, priorID = footprint.recorded, run.RunID
	}
	return nil
}

// validatePopulations checks a run of a page of a read by populations: it is valid, says when it was recorded, has at least one link, and every link is to a
// resource of a population that the query names and the allow list holds.
func (r *ActionRun) validatePopulations(query *PopulationActionRunsQuery) (actionRunFootprint, error) {
	if len(r.Links) == 0 || r.Recorded.IsZero() {
		return actionRunFootprint{}, invalidActionRun("invalid action result identity")
	}
	for _, link := range r.Links {
		named := slices.ContainsFunc(query.Populations, func(p Population) bool { return p.Covers(link.Node) })
		allowed := slices.ContainsFunc(query.Allow, func(p Population) bool { return p.Covers(link.Node) })
		if !named || !allowed {
			return actionRunFootprint{}, invalidActionRun("action result links a resource that the read does not name")
		}
	}
	return r.validate()
}
