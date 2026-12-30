package resource

import (
	"crypto/sha256"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// readerProjectionReason is why a record that the provider gave whole is partial. The SDK requires a reason for partial coverage.
const readerProjectionReason = "Reader projection."

// toldName is the display name of a record as a reader is told it. Sizing and delivery both ask it, so a name that is withheld is not counted either.
func (h *sourceMemberHeader) toldName(projection viewdata.Projection, named bool) string {
	if h.displayName == nil || !named || !projection.TakesDisplayName() {
		return ""
	}
	return *h.displayName
}

// headerOutput bounds what a view tells of a record besides its body, representation, display name, facts and visuals. What a cut adds is counted for every reader. A row's key is a digest
// of a fixed length.
func (h *sourceMemberHeader) headerOutput() (int, bool) {
	record := viewdata.ViewRecord{
		Key: "row:" + strings.Repeat("00", sha256.Size), AddressKey: h.key, Visuals: nil, DisplayName: "", Facts: nil, ProjectedFrom: h.coverage.Kind + readerProjectionReason,
		Record: viewdata.PlainRecord{
			Reference: h.reference, Body: nil, BodyKinds: nil, Representation: resourcev2.Representation{ID: "", Revision: ""}, Coverage: h.coverage, SourceRevision: h.sourceRevision,
		},
	}
	return sourceViewSize(record, maxSourceTransientBytes)
}

// viewRecord is the record that a view tells its window for one member of its session: the key of the row the view holds and the address key, the record as the reader's projection
// takes it (the caller has pruned its body), the display name the plugin gave the object when the projection takes it and its type is not sensitive, and the facts the projection names.
// The route and the label of the target are the view's, and the record carries neither (viewdata.ViewRecord).
//
// A display name is the plugin's presentation of an object, and the host does not give one to a record of a sensitive type: the host's search names such a record by its id
// (observedSearchName), and a page names it the same way. The facts of a sensitive type are told as the type declares them (factsOf).
//
// The member is the session's own and is only read: what a reader takes is cut from a copy of its body, so no projection reaches the rows that the session holds, that another reader is
// told, or that the host reads back from the session.
func (item *queuedSourceViewEvent) viewRecord(owner, targetID string, member sourceMember, record resourcev2.Record) (viewdata.ViewRecord, error) {
	key, addressKey, err := item.member.rowIdentity(item.generation, owner, targetID, item.target, record.Reference)
	if err != nil {
		return viewdata.ViewRecord{}, err
	}
	plain, err := viewdata.NewPlainRecord(record)
	if err != nil {
		return viewdata.ViewRecord{}, err
	}
	row := viewdata.ViewRecord{Key: key, AddressKey: addressKey, Record: plain, Visuals: nil, DisplayName: member.header.toldName(item.projection, item.named), Facts: factsOf(member.facts, item.projection.Facts), ProjectedFrom: ""}
	if item.projection.CutsBody() {
		row.ProjectedFrom = row.Record.Coverage.Kind
		if row.ProjectedFrom == readCoverageComplete {
			// A cut never replaces the provider's reason or limited paths.
			row.Record.Coverage.Reason = readerProjectionReason
		}
		row.Record.Coverage.Kind = readCoveragePartial
	}
	return row, nil
}

// factsOf is the facts of a record that a projection names, as the session holds them, and nil when it names none or the record has none of them.
//
// A session keeps the facts of a record only when they match the declaration of its type (sourceSession.memberFacts drops a set that does not, with the record kept), so a name that the
// type does not declare is never found and nothing is told for it. The declaration is what lets a fact leave the host, whatever the type is: a type that the history records no fact of is
// still read by the reader that its facts are shown to, and what it declares is what its plugin chose to show.
func factsOf(facts *derived.FactSet, names []string) map[string]derived.Value {
	var told map[string]derived.Value
	for _, name := range names {
		value, ok := facts.Lookup(name)
		if !ok {
			continue
		}
		if told == nil {
			told = make(map[string]derived.Value, len(names))
		}
		told[name] = value
	}
	return told
}

// factBytes is what the facts that a projection names add to the encoding of a record: each name with its quotes, colon and comma, and the value as it is written. A record that has none
// of them adds nothing. The delivery counts it before the record is built, so that it never counts less than it sends.
func factBytes(facts *derived.FactSet, names []string) int {
	size := 0
	for _, name := range names {
		value, ok := facts.Lookup(name)
		if !ok {
			continue
		}
		// A value that cannot be written is not told, and adds nothing.
		if encoded, err := sourceJSONSize(value); err == nil {
			size += len(name) + encoded + len(`"":,`)
		}
	}
	if size > 0 {
		size += len(`,"facts":{}`)
	}
	return size
}
