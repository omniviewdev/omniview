package resource

import (
	"context"
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The derived store sees every admitted source member: sessions hand it each
// committed membership change under their own lock, in the same order views
// see it. The store does bounded work per member (an unchanged observation
// keeps its facts by pointer and costs nothing) and propagates to the entities
// a change controls on its own worker.

// SetDerived installs the derived-metadata store. Native composition only.
func (c *controller) SetDerived(engine *derived.Engine) {
	c.visuals = engine
	if engine != nil {
		c.visualDemand = newVisualDemand(c)
	}
}

func (c *controller) newVisualHolder(pluginID, connectionID string) *derived.Holder {
	if c.visuals == nil {
		return nil
	}
	return c.visuals.NewHolder().On(pluginID, connectionID)
}

// linkAuthorities binds a source session's derived links to the authorities
// the host gave their target types on the session's route. A plugin stamps a
// link with the authority it read the linking resource under; every type of a
// route has its own authority unless the plugin hints they share one, so
// without this a controller or member link names no entity.
type linkAuthorities struct {
	resolver   *AuthorityResolver
	plugin     string
	connection string
}

func (l *linkAuthorities) LinkAuthority(provider, typ string) (string, bool) {
	return l.resolver.Bound(l.plugin, l.connection, provider, typ)
}

// linkAuthoritiesFor binds links observed on one plugin route.
func (c *controller) linkAuthoritiesFor(pluginID, connectionID string) linkAuthorities {
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	return linkAuthorities{resolver: c.finite.authorities[pluginID], plugin: pluginID, connection: connectionID}
}

// memberFacts retains an observation's derived facts, keeping prior when they
// did not change. A Derived that fails the type's declaration is dropped with a
// log line; the observation itself is kept.
func (s *sourceSession) memberFacts(o resourcev2.SourceObservation, prior *derived.FactSet, frame sourceFrameContext) *derived.FactSet {
	if s.visuals == nil {
		return prior
	}
	if prior.Same(o.Derived, &s.links) {
		return prior
	}
	if o.Derived == nil || frame.descriptor == nil {
		return nil
	}
	err := resourcev2.ValidateDerivedFacts(*frame.descriptor, *o.Derived)
	var facts *derived.FactSet
	if err == nil {
		facts, err = derived.NewFactSet(o.Derived, &s.links)
	}
	if err != nil {
		if logger := s.coordinator.ctrl.logger; logger != nil {
			logger.Warnw(context.Background(), "dropped derived facts that do not match the type's declaration",
				"pluginID", s.pluginID, "resourceType", s.target.Type, "errorClass", telemetryutil.ErrorClass(err))
		}
		return nil
	}
	return facts
}

// priorFacts is the facts of the member this observation replaces, current or
// stale.
func (s *sourceSession) priorFacts(key string, touched map[string]*sourceMember) *derived.FactSet {
	if next, ok := touched[key]; ok {
		if next == nil {
			return nil
		}
		return next.facts
	}
	if staged, ok := s.staging[key]; ok {
		return staged.facts
	}
	if member, ok := s.members[key]; ok {
		return member.facts
	}
	return s.stale[key].facts
}

// observedOf is a member as the derived store and the checks are given it, by the name the plugin chose only where it may be told.
func observedOf(key string, member sourceMember, named bool) derived.Observed {
	h := member.header
	name := h.reference.Address.ID
	if named && h.displayName != nil {
		name = *h.displayName
	}
	var labels map[string]string
	hasLabels := member.metadata != nil
	if hasLabels {
		labels = member.metadata.Labels
	}
	return derived.Observed{Key: key, Reference: &h.reference, Name: name, Labels: labels, HasLabels: hasLabels, Facts: member.facts, Version: h.representation.ID}
}

// visualReplaceLocked counts the controller links a snapshot replacement
// changes while the replaced membership is still whole: an incomplete
// replacement may keep the replaced table as its stale table and delete the
// members it saw from it. It returns the replaced membership for
// visualSnapshotLocked.
func (s *sourceSession) visualReplaceLocked() map[string]sourceMember {
	if s.visuals == nil {
		return nil
	}
	for key, member := range s.staging {
		s.visualFactsDeltaLocked(s.members[key].facts, member.facts)
	}
	for key, old := range s.members {
		if _, seen := s.staging[key]; !seen {
			s.visualFactsDeltaLocked(old.facts, nil)
		}
	}
	return s.members
}

// visualSnapshotLocked commits a replaced membership. A member a complete
// snapshot no longer has is gone. One an incomplete snapshot did not see is
// stale: not current and not known to be gone, so the session stops holding it
// without retracting anything, as its views stop showing it. Every current
// member is observed.
func (s *sourceSession) visualSnapshotLocked(replaced map[string]sourceMember, exhausted bool) {
	if s.visuals == nil {
		return
	}
	batch := newVisualBatch(s.visuals)
	for key := range replaced {
		if _, kept := s.members[key]; kept {
			continue
		}
		if exhausted {
			batch.tx().Remove(key)
		} else {
			batch.tx().Detach(key)
		}
	}
	for key, member := range s.members {
		if member.header != nil {
			batch.tx().Upsert(observedOf(key, member, s.searchNamed))
		}
	}
	batch.commit()
	if exhausted && s.object == nil {
		s.visuals.Read(s.target.Provider, s.target.Type)
	}
	s.coordinator.ctrl.visualDemand.observe(s)
}

// visualBatchSize bounds the members one store transaction applies: a
// snapshot of tens of thousands commits in slices, each resolving only its own
// entities, so other sessions and readers take the store between them. The
// slice's own entities still resolve in its commit, so the records the session
// then emits carry their visuals.
const visualBatchSize = 256

// visualBatch spreads a session's membership changes over bounded transactions.
type visualBatch struct {
	holder *derived.Holder
	open   derived.Tx
	count  int
}

func newVisualBatch(holder *derived.Holder) visualBatch {
	return visualBatch{holder: holder, open: derived.Tx{}, count: 0}
}

// tx is the transaction the next change goes to.
func (b *visualBatch) tx() derived.Tx {
	if b.count == visualBatchSize {
		b.commit()
	}
	if b.count == 0 {
		b.open = b.holder.Begin()
	}
	b.count++
	return b.open
}

func (b *visualBatch) commit() {
	if b.count != 0 {
		b.open.Commit()
		b.count = 0
	}
}

// visualChangesLocked commits one change batch: the keys it removed and the
// members it installed.
func (s *sourceSession) visualChangesLocked(touched map[string]*sourceMember, gone []string) {
	if s.visuals == nil {
		return
	}
	batch := newVisualBatch(s.visuals)
	for _, key := range gone {
		batch.tx().Remove(key)
	}
	for key, next := range touched {
		if next != nil && next.header != nil {
			batch.tx().Upsert(observedOf(key, *next, s.searchNamed))
		}
	}
	batch.commit()
	s.coordinator.ctrl.visualDemand.observe(s)
}

// visualRenameLocked gives the derived store the members it holds again, after what they may be named by changed.
func (s *sourceSession) visualRenameLocked() {
	if s.visuals == nil || len(s.members) == 0 {
		return
	}
	batch := newVisualBatch(s.visuals)
	for key, member := range s.members {
		if member.header != nil {
			batch.tx().Upsert(observedOf(key, member, s.searchNamed))
		}
	}
	batch.commit()
}

// visualDetachLocked releases the session's membership without saying any
// member is gone: a retired membership (closed, rebound, failed or no longer
// accessible) retracts nothing.
func (s *sourceSession) visualDetachLocked() {
	if s.visuals == nil {
		return
	}
	batch := newVisualBatch(s.visuals)
	for key := range s.members {
		batch.tx().Detach(key)
	}
	batch.commit()
	s.visuals.Unread()
	s.coordinator.ctrl.visualDemand.forget(s)
}

// visualDetachKeysLocked is visualDetachLocked for some of the members, which the session may not hold any more.
func (s *sourceSession) visualDetachKeysLocked(keys []string) {
	if s.visuals == nil || len(keys) == 0 {
		return
	}
	batch := newVisualBatch(s.visuals)
	for _, key := range keys {
		batch.tx().Detach(key)
	}
	batch.commit()
	s.coordinator.ctrl.visualDemand.observe(s)
}

// visualViewsLocked routes the session's changes to the windows that have a view open on it: every window of the audience that reads the session through a view,
// and none while no view reads it.
func (s *sourceSession) visualViewsLocked() {
	if s.visuals != nil {
		s.visuals.SetOwners(s.viewOwnersLocked())
	}
}

// visualsOf is a record's bindings when it is emitted.
func (c *controller) visualsOf(addressKey string) *derived.Visuals {
	if c == nil || c.visuals == nil {
		return nil
	}
	return c.visuals.VisualsOf(addressKey)
}

// A record's visuals JSON is bounded before the record is queued: its own
// style plus one per part, each with its key.
const (
	// The longest icon name, asset URL, mode, tone and identity of a style.
	visualStyleTextBytes = 64 + 78 + 5 + 7 + 256
	visualStyleJSONBound = 32 + 6*visualStyleTextBytes + 96
	visualPartJSONBound  = visualStyleJSONBound + 6*(resourcev2.MaxFactNameBytes+1+resourcev2.MaxFactTextBytes) + 8
)

func visualsJSONBound(member sourceMember) int {
	return visualStyleJSONBound + len(member.facts.Parts())*visualPartJSONBound
}

// visualConnections is what connection rules read of a plugin's displayed
// connections: the name a window shows, and the labels that are scalars.
func visualConnections(connections []types.Connection) []derived.NamedInput {
	out := make([]derived.NamedInput, 0, len(connections))
	for _, connection := range connections {
		input := derived.NamedInput{ID: connection.ID, Name: connection.Name, Labels: nil}
		for key, value := range connection.Labels {
			var text string
			switch typed := value.(type) {
			case string:
				text = typed
			case bool, float64, float32, int, int64, int32, uint64, uint32:
				text = fmt.Sprint(typed)
			default:
				continue
			}
			if input.Labels == nil {
				input.Labels = make(map[string]string, len(connection.Labels))
			}
			input.Labels[key] = text
		}
		out = append(out, input)
	}
	return out
}
