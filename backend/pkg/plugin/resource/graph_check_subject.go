package resource

import (
	"maps"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The native receipt identifies the exact row in a session. A new receipt can
// leave the checks' inputs unchanged (for example, a body-only update). The
// verdict then keeps its version, but the address points at the new receipt.
type graphCheckPosition struct {
	key     string
	version uint64
	receipt string
}

// The native address includes authority, unlike the durable finding key. It is
// also the only identity the session reports when it removes a member.
func graphCheckKey(plugin string, environment []resourcev2.EnvironmentIdentity, h *sourceMemberHeader) (string, bool, error) {
	a := h.reference.Address
	key, durable, err := check.DurableSubjectKey(plugin, environment, resourcev2.DurableAddress{
		Provider: a.Provider, Type: a.Type, Scope: a.Scope, ID: a.ID,
	})
	if !durable && err == nil {
		key = h.key
	}
	return key, durable, err
}

// memberFacts reuses the retained set when a provider repeats the same facts.
// Compare the host fields too: a display name, label or incarnation can change
// without replacing that set. The canonical address includes all dimensions.
func sameGraphCheckFacts(before, after derived.CheckFacts) bool {
	return before.Key == after.Key && sameIncarnation(before.Reference.Incarnation, after.Reference.Incarnation) &&
		before.Facts == after.Facts && before.Name == after.Name && before.HasLabels == after.HasLabels && maps.Equal(before.Labels, after.Labels)
}

// add takes only the admitted immutable reference and the inputs of the derived
// store. In particular it neither decodes a document nor reads history's projection:
// a fact that history does not version may still change a check's verdict.
func (f *graphCheckFrame) add(row sourceReadMember) {
	if f.invalid {
		return
	}
	m := row.member
	h := m.header
	if row.stale || h == nil || m.admission == nil || m.admission.generation != f.attempt || h.memberRevision == "" ||
		h.reference.Address.Provider != f.lease.Provider || h.reference.Address.Type != f.source.typ.typ || h.reference.Address.Authority != f.authority {
		f.invalid = true
		return
	}
	old, held := f.source.checked.positions[h.key]
	if !f.whole && held && old.receipt == h.memberRevision {
		return
	}
	facts := derived.CheckFacts(observedOf(h.key, m))
	if f.whole || !held {
		key, durable, err := graphCheckKey(f.source.conn.key.pluginID, f.source.typ.environment, h)
		if err != nil {
			f.invalid = true
			return
		}
		f.stageSubject(h, facts, key, durable)
		return
	}
	before, found := f.source.conn.ingest.checks.feed.lookup(*f.lease, f.source.typ.typ, old.key)
	if !found || before.Version != old.version {
		f.invalid = true
		return
	}
	if prior, ok := before.Facts.(derived.CheckFacts); ok && sameGraphCheckFacts(prior, facts) {
		old.receipt = h.memberRevision
		f.remember(h.key, old)
		return
	}
	f.stageSubject(h, facts, before.Key, before.Durable)
}

func (f *graphCheckFrame) stageSubject(h *sourceMemberHeader, facts derived.CheckFacts, key string, durable bool) {
	version := f.source.conn.ingest.checks.versions.Add(1)
	f.remember(h.key, graphCheckPosition{key: key, version: version, receipt: h.memberRevision})
	f.subjects = append(f.subjects, checks.Subject{
		Connection: f.lease.ID, Provider: f.lease.Provider, Type: f.source.typ.typ, Key: key, Durable: durable,
		Reference: h.reference, Version: version, Facts: facts, Sensitive: false, Body: nil, BodyRevision: "",
	})
}

// A delta containing only selector revisits has no changed receipts to stage.
func (f *graphCheckFrame) remember(address string, pos graphCheckPosition) {
	if f.positions == nil {
		f.positions = make(map[string]graphCheckPosition)
	}
	f.positions[address] = pos
}
