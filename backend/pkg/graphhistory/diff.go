package graphhistory

import "fmt"

// DiffQuery asks what differs between the state of a resource and its neighbours at one instant and their state at a later one: the net of the
// changes between them.
//
// The scope is that of [ChangesQuery], with the window's two ends read as instants: the union of the neighbourhood of Root as it was at From and
// as it was at To, each followed as [NeighbourhoodQuery] follows it (with the links that keys make when Links says so). The result holds, for the
// resources of the union, the relationships between two of them and the keys they carry, what holds at one of the two instants and not at the other,
// and what holds at both in another form. It says nothing of what came and went between them: a resource that began and ended after From and before To is
// in no entry, and nor is one that changed and changed back. A diff of two instants and the changes of the window between them agree on that net: a
// resource is added when it exists at To and did not at From, removed when it existed at From and does not at To, and modified when it exists at both
// and its incarnation, labels, withheld label keys or attributes differ. A relationship or a key is added or removed by the same measure, and has no
// other form: one that was current at both instants is no difference, though it may have ended and begun again between them. On a link
// made by keys, the evidence (including With) and Conflict are part of its identity: different endpoint values remove one link and add another.
// If [Maintenance.Redact] left several intervals with the same visible identity, compare their multiplicities. Match intervals
// present at both instants first, then pair the remaining intervals oldest first. Only the unpaired additions or removals differ.
//
// An entry says when the difference came about, as an entry of changes does: for an addition or a modification the instant the state at To began, for a
// removal the instant the state at From ended, and the gap that qualifies it. A From that lies before the history starts is read as the start of the history,
// and the answer says so with [Coverage.BeforeHistoryStart]; a To at or before it holds nothing. A read of an instant is final at or before the Settled of the
// answer, as every other read is.
type DiffQuery struct {
	Root Ref `json:"root"`
	// Up and Down are followed as [NeighbourhoodQuery] follows them: at most MaxNeighbourhoodDepth each.
	Up   int `json:"up"`
	Down int `json:"down"`
	// Relationships limits the edges followed to these stored relationships. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// Links says whether the scope crosses the links that keys make, and whether the result holds the links that differ: see [ChangesQuery].
	Links bool `json:"links"`
	// Weak opts into weak links for both the scope and its differences, as [NeighbourhoodQuery.Weak] does.
	Weak bool `json:"weak"`
	// From is the earlier instant, and is required. To is the later, and now when empty. From must be before To.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Allow is what the caller may read. A resource outside it is not in the scope, and a relationship or a key is in it only when the resources it
	// concerns are.
	Allow []Population `json:"allow"`
}

// Validate refuses a query that no implementation can serve: a root that is not valid, a depth or relationships that break the bounds (see
// [ValidateWalk]), no From or one that is not canonical, a To that is not canonical or is not after From, or an allow list that is not valid.
func (q DiffQuery) Validate() error {
	if err := q.Root.Validate(); err != nil {
		return err
	}
	if err := ValidateWalk(q.Up, q.Down, q.Relationships); err != nil {
		return err
	}
	from, err := q.From.Micros()
	if err != nil {
		return err
	}
	to, err := q.To.Micros()
	if err != nil {
		return err
	}
	if from == 0 || (to != 0 && from >= to) {
		return fmt.Errorf("%w: a diff compares an instant with a later one", ErrInvalid)
	}
	return ValidateAllow(q.Allow)
}

// DiffResult is what differs between two instants.
type DiffResult struct {
	// Nodes, Links and Keys are the differences, each list in order of time: a resource, a relationship or a link that keys made, and a key, each
	// entry as the change that brought it about (see [NodeChange], [LinkChange] and [KeyChange]). A link that keys made is among the Links and
	// has its Via.
	Nodes []NodeChange `json:"nodes"`
	Links []LinkChange `json:"links"`
	Keys  []KeyChange  `json:"keys"`
	// Coverage tells how far to trust the answer, as that of a read of changes does.
	Coverage Coverage `json:"coverage"`
	// Truncation names the bounds that cut either neighbourhood, as that of [ChangesResult] does, and [CauseRows] when the differences are more
	// than MaxChangeEntries: the entries that are held are the first in order of time.
	Truncation Truncation `json:"truncation"`
	// LinkCuts counts distinct holders left out at either end of the window, by rule, as [LinkCut] describes. It is omitted when none was.
	LinkCuts []LinkCut `json:"linkCuts,omitempty"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}
