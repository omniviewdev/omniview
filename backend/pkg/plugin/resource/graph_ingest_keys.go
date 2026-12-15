package resource

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the ingest sends of the keys of a connection's resources is decided here, from the catalog its plugin declares and from nothing else, as the rest of the plan is: the functions of this file take
// values and return values.
//
// A type declares keys with [link.KeyField]: where in the body of a member a value is, the kind of the value and, for a reference, the relationship. The host reads them for the types the ingest follows
// (the types it records, and the types that bear keys and are not recorded, which are followed for their keys alone), writes them with each member to the history, and tells them to the feed of the host's
// live key index. The plain value of a key of a sensitive kind is in none of them: the host stores the keyed hash of it (internal/keyhash), and sends no key of that kind when it has no key to hash with.

// ingestKeys is what a type declares of its keys, as data. The plan holds it and the source of the type makes the reader of it, once, when it starts: a reader holds the functions of the kinds, and a
// plan is compared with the one before it to decide whether a source goes on, so that no plan holds a reader.
type ingestKeys struct {
	// owner is the plugin, whose name the kinds it adds are under.
	owner string
	// kinds are the kinds the fields name that the plugin adds, sorted by name.
	kinds []link.KindSpec
	// fields are the keys of the type, in the order the plugin declares them: the order that a member that holds more keys than the history takes is cut in.
	fields []link.KeyField
	// sensitive are the kinds of the fields that the host stores as a keyed hash, sorted.
	sensitive []string
}

// declared says whether the type declares a key.
func (k ingestKeys) declared() bool { return len(k.fields) > 0 }

// reader makes the reader of the keys of the type. hasher makes the hash of a value of a sensitive kind, and may be nil.
func (k ingestKeys) reader(hasher graphextract.KeyHasher) (*graphextract.KeyReader, error) {
	table, err := link.Declarations{Owner: k.owner, Kinds: k.kinds, Types: nil, Connection: nil}.Table()
	if err != nil {
		return nil, err
	}
	return graphextract.NewKeyReader(table, k.fields, k.sensitive, hasher)
}

// keyKind is what a kind is to the rules that join keys: whether one thing holds a value of it, and how sure a link of it is.
type keyKind struct {
	name        string
	cardinality link.Cardinality
	strength    link.Strength
}

// keyReference is a kind that some type of a plugin refers to, under a relationship.
type keyReference struct {
	kind         string
	relationship string
}

// keyHolder is a type of a plugin whose members hold keys of the kinds, or the connections of a plugin, which hold the keys that identify what they reach.
type keyHolder struct {
	// name is the plugin and the type, or the plugin alone for its connections.
	name       string
	connection bool
	// kinds are the kinds it holds, sorted.
	kinds []string
}

// keyContribution is what the catalog of one connection adds to the rules that join keys (see [keyRulesOf]): the references its types make, and the kinds its types and its connection hold. It
// holds no value and no path, so that it can be compared with the one before it and kept for as long as the connection is.
type keyContribution struct {
	plugin     string
	kinds      []keyKind
	references []keyReference
	holders    []keyHolder
}

// empty says that the catalog declared no key.
func (c keyContribution) empty() bool { return len(c.references) == 0 && len(c.holders) == 0 }

// GraphKeyHasher is what the ingest asks to store the values of keys of sensitive kinds: the hash of a value, and whether it can make one now. The key it hashes with is the host's, per installation, and
// never leaves it (see internal/keyhash).
type GraphKeyHasher interface {
	graphextract.KeyHasher
	// Prepare makes ready the key that Hash uses, and says whether it can hash now. It never waits for a person.
	Prepare(ctx context.Context) bool
}

// keyHasherBox lets an interface be held by an atomic pointer.
type keyHasherBox struct{ hasher GraphKeyHasher }

// keyFeedBox lets an interface be held by an atomic pointer.
type keyFeedBox struct{ feed graphextract.KeyFeed }

// ingestKeyState is what the ingest holds of the keys it sends, beside the plans of its connections.
type ingestKeyState struct {
	hasher atomic.Pointer[keyHasherBox]
	feed   atomic.Pointer[keyFeedBox]
	// sensitive says which kinds the host stores as a keyed hash beyond the ones the SDK says are sensitive: the table of kinds that the host declares. It is read when a plan is made and
	// changed by no one while the ingest runs.
	sensitive func(kind string) bool
}

// setHasher gives what hashes the values of keys of sensitive kinds, or takes it back.
func (s *ingestKeyState) setHasher(hasher GraphKeyHasher) {
	if hasher == nil {
		s.hasher.Store(nil)
		return
	}
	s.hasher.Store(&keyHasherBox{hasher: hasher})
}

// hasherNow returns what hashes the values of keys of sensitive kinds, or none.
func (s *ingestKeyState) hasherNow() GraphKeyHasher {
	if box := s.hasher.Load(); box != nil {
		return box.hasher
	}
	return nil
}

// isSensitive says whether the host stores the values of a kind as a keyed hash because its own table says so, which is a kind that the SDK does not mark sensitive.
func (s *ingestKeyState) isSensitive(kind string) bool {
	return s.sensitive != nil && s.sensitive(kind)
}

// SetKeyHasher gives the ingest what hashes the values of keys of sensitive kinds. It is set once, when the host is wired, before a connection is ready: with none, a sensitive kind produces no key.
func (g *GraphIngest) SetKeyHasher(hasher GraphKeyHasher) { g.keys.setHasher(hasher) }

// SetKeyFeed gives the ingest the second place the keys of what it follows go, beside the history: the host's live key index. It is set once, when the host is wired, before a connection is ready. With a
// feed the ingest follows the types that bear keys whether or not their connection is recorded, and a source writes the same frames to both; with none it follows only what it records.
func (g *GraphIngest) SetKeyFeed(feed graphextract.KeyFeed) {
	if feed == nil {
		g.keys.feed.Store(nil)
		return
	}
	g.keys.feed.Store(&keyFeedBox{feed: feed})
}

// keyHasher returns what hashes the values of sensitive kinds, or none.
func (g *GraphIngest) keyHasher() GraphKeyHasher { return g.keys.hasherNow() }

// preparedKeyHasher returns what hashes the values of sensitive kinds, once its key is made ready, and none when the ingest has none. It asks the custody for the key and never waits for a person: a
// hasher that has no key says so when it hashes, and its values are left out.
func (g *GraphIngest) preparedKeyHasher(ctx context.Context) graphextract.KeyHasher {
	hasher := g.keyHasher()
	if hasher == nil {
		return nil
	}
	hasher.Prepare(ctx)
	return hasher
}

// keyFeed returns the feed of keys, or none.
func (g *GraphIngest) keyFeed() graphextract.KeyFeed {
	if box := g.keys.feed.Load(); box != nil {
		return box.feed
	}
	return nil
}

// sensitiveKind says whether the host stores the values of a kind as a keyed hash because its own table says so, which is a kind that the SDK does not mark sensitive.
func (g *GraphIngest) sensitiveKind(kind string) bool { return g.keys.isSensitive(kind) }

// ingestKeysOf reads what each type of a catalog declares of its keys, and what the catalog adds to the rules that join keys. sensitive says which kinds the host stores as a keyed hash besides the ones
// the SDK marks. It reads nothing from a catalog that declares no keys. The catalog was admitted ([graphextract.AdmitKeys] and the SDK's own checks), so its declarations are valid; an error is the
// SDK refusing what it accepted when the catalog was admitted.
func ingestKeysOf(pluginID string, catalog resourcev2.Catalog, sensitive func(kind string) bool) (map[string]ingestKeys, keyContribution, error) {
	var none keyContribution
	if len(catalog.ConnectionKeys) == 0 && !slices.ContainsFunc(catalog.Types, func(t resourcev2.ResourceType) bool { return len(t.Keys) > 0 }) {
		return nil, none, nil
	}
	table, err := link.Declarations{Owner: pluginID, Kinds: catalog.KeyKinds, Types: nil, Connection: nil}.Table()
	if err != nil {
		return nil, none, err
	}
	read := keyDeclarations{plugin: pluginID, table: table, specs: make(map[string]link.KindSpec, len(catalog.KeyKinds)), sensitive: sensitive, named: make(map[string]struct{})}
	for _, spec := range catalog.KeyKinds {
		read.specs[spec.Name] = spec
	}
	contribution := keyContribution{plugin: pluginID, kinds: nil, references: nil, holders: nil}
	keys := make(map[string]ingestKeys)
	for i := range catalog.Types {
		if len(catalog.Types[i].Keys) == 0 {
			continue
		}
		typeKeys, holder, references := read.typeKeys(catalog.Types[i])
		keys[catalog.Types[i].Type] = typeKeys
		contribution.references = append(contribution.references, references...)
		if len(holder.kinds) > 0 {
			contribution.holders = append(contribution.holders, holder)
		}
	}
	if connection, holds := read.connectionKeys(catalog.ConnectionKeys); holds {
		contribution.holders = append(contribution.holders, connection)
	}
	read.settle(&contribution)
	return keys, contribution, nil
}

// keyDeclarations is what the reading of the declarations of one catalog shares: the table of the kinds the plugin may name, the kinds it adds, which kinds the host stores as a hash besides the ones the SDK
// marks, and the kinds that were named.
type keyDeclarations struct {
	plugin    string
	table     *link.Table
	specs     map[string]link.KindSpec
	sensitive func(kind string) bool
	named     map[string]struct{}
}

// typeKeys reads the keys of a type: what the host reads of its members, the references it makes, and the kinds it holds, sorted.
func (d *keyDeclarations) typeKeys(descriptor resourcev2.ResourceType) (ingestKeys, keyHolder, []keyReference) {
	typeKeys := ingestKeys{owner: d.plugin, kinds: nil, fields: slices.Clone(descriptor.Keys), sensitive: nil}
	holder := keyHolder{name: d.plugin + "/" + descriptor.Type, connection: false, kinds: nil}
	var references []keyReference
	for _, field := range descriptor.Keys {
		d.named[field.Kind] = struct{}{}
		d.note(&typeKeys, field.Kind)
		if field.Relationship == "" {
			holder.kinds = append(holder.kinds, field.Kind)
		} else {
			references = append(references, keyReference{kind: field.Kind, relationship: field.Relationship})
		}
	}
	slices.SortFunc(typeKeys.kinds, func(a, b link.KindSpec) int { return cmp.Compare(a.Name, b.Name) })
	slices.Sort(typeKeys.sensitive)
	slices.Sort(holder.kinds)
	holder.kinds = slices.Compact(holder.kinds)
	return typeKeys, holder, references
}

// note adds to the keys of a type the kind that a field names, when the plugin adds it and when the host stores it as a hash.
func (d *keyDeclarations) note(keys *ingestKeys, name string) {
	if spec, adds := d.specs[name]; adds && !slices.ContainsFunc(keys.kinds, func(held link.KindSpec) bool { return held.Name == spec.Name }) {
		keys.kinds = append(keys.kinds, spec)
	}
	if kind, known := d.table.Lookup(name); known && (kind.Sensitive || (d.sensitive != nil && d.sensitive(kind.Name))) && !slices.Contains(keys.sensitive, kind.Name) {
		keys.sensitive = append(keys.sensitive, kind.Name)
	}
}

// connectionKeys reads the kinds that the connections of the plugin hold: one holder, for all of them. It says whether there is one.
func (d *keyDeclarations) connectionKeys(declared []link.ConnectionKey) (keyHolder, bool) {
	connection := keyHolder{name: d.plugin + "/", connection: true, kinds: nil}
	for _, key := range declared {
		d.named[key.Kind] = struct{}{}
		connection.kinds = append(connection.kinds, key.Kind)
	}
	slices.Sort(connection.kinds)
	connection.kinds = slices.Compact(connection.kinds)
	return connection, len(declared) > 0
}

// settle gives a contribution the kinds that were named, and puts what it holds in the order that makes the same declarations the same contribution.
func (d *keyDeclarations) settle(contribution *keyContribution) {
	for name := range d.named {
		if kind, known := d.table.Lookup(name); known {
			contribution.kinds = append(contribution.kinds, keyKind{name: kind.Name, cardinality: kind.Cardinality, strength: kind.Strength})
		}
	}
	slices.SortFunc(contribution.kinds, func(a, b keyKind) int { return cmp.Compare(a.name, b.name) })
	slices.SortFunc(contribution.references, func(a, b keyReference) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.relationship, b.relationship))
	})
	contribution.references = slices.Compact(contribution.references)
	slices.SortFunc(contribution.holders, func(a, b keyHolder) int { return cmp.Compare(a.name, b.name) })
}

// bearKeys gives the types of the plan the keys they declare, and selects the types that declare keys and are not recorded: the second of the two sets a connection follows. They come after the types that
// are recorded, in the order of their names, and the plan follows at most limit types in all: a type that is left out for want of room, or that the host cannot follow, is reported with the cuts
// of the plan, as a recorded type that does not fit is. The plan holds what the catalog adds to the rules that join keys.
func (p *ingestPlan) bearKeys(catalog resourcev2.Catalog, keys map[string]ingestKeys, contribution keyContribution, limit int) {
	if !contribution.empty() {
		p.contribution = &contribution
	}
	for i := range p.types {
		p.types[i].keys = keys[p.types[i].typ]
	}
	byType := make(map[string]resourcev2.ResourceType, len(catalog.Types))
	for _, descriptor := range catalog.Types {
		byType[descriptor.Type] = descriptor
	}
	var wanted []string
	for _, token := range slices.Sorted(maps.Keys(keys)) {
		if !slices.ContainsFunc(p.types, func(t ingestType) bool { return t.typ == token }) {
			wanted = append(wanted, token)
		}
	}
	for _, token := range wanted {
		typ, state := ingestFollowedOf(byType[token])
		switch {
		case state != "":
			p.skipped = append(p.skipped, ingestSkip{typ: token, state: state, keysOnly: true})
		case len(p.types)+len(p.keyOnly) >= limit:
			p.skipped = append(p.skipped, ingestSkip{typ: token, state: GraphHistoryTypeOverLimit, keysOnly: true})
		default:
			typ.keys = keys[token]
			p.keyOnly = append(p.keyOnly, typ.forKeys())
		}
	}
	slices.SortFunc(p.skipped, func(a, b ingestSkip) int { return cmp.Compare(a.typ, b.typ) })
}

// forKeys is the type as it is followed for its keys alone: nothing of it is recorded, so it reads no edge and holds no label and no fact.
func (t ingestType) forKeys() ingestType {
	t.keysOnly, t.facts, t.history = true, nil, nil
	t.reader = graphextract.Reader{Rules: nil, Links: graphextract.Links{Relations: nil, Targets: nil}}
	t.selector, t.candidate = false, false
	return t
}

// running is what a connection follows now, from what it could follow: the types it records when its recording is on, and the types that bear keys when something takes their keys besides the history
// (indexing). A type that is recorded and bears keys is followed for its keys alone while its recording is off, and a type that is not recorded is followed for its keys only while something takes them.
// The cuts of the plan for want of room, and for a type the host cannot follow, are those of the sets that run.
func (p ingestPlan) running(recording, indexing bool) ingestPlan {
	run := p
	run.types, run.keyOnly = nil, nil
	for _, t := range p.types {
		switch {
		case recording:
			run.types = append(run.types, t)
		case indexing && t.keys.declared():
			run.keyOnly = append(run.keyOnly, t.forKeys())
		}
	}
	if indexing {
		run.keyOnly = append(run.keyOnly, p.keyOnly...)
		slices.SortFunc(run.keyOnly, func(a, b ingestType) int { return cmp.Compare(a.typ, b.typ) })
	}
	run.skipped = slices.DeleteFunc(slices.Clone(p.skipped), func(skip ingestSkip) bool { return skip.keysOnly && !indexing })
	return run
}

// keyLeftOf names what a key mark says, for a window or a log: the kind and why values of it were left out, and nothing of a value.
func keyLeftOf(mark graphextract.KeyCount) GraphKeyLeft {
	return GraphKeyLeft{Kind: mark.Kind, Reason: string(mark.Reason), Count: mark.Count}
}

// GraphKeyLeft says that values of a kind were left out of the keys of a connection's resources, and why: the value did not normalize (unresolved), the path read something that is not text (notText), the value
// was too long (tooLong), the resource held more keys than the history takes (overCap), the kind is sensitive and the host has no key to hash with (withheld), or the body of the resource was not held whole
// (unread, of every kind). It carries no part of a value.
type GraphKeyLeft struct {
	Kind   string
	Reason string
	Count  int
}

// GraphKeyCoverage says what the ingest left out of the keys of the types of a connection since it last listed each type.
type GraphKeyCoverage struct {
	// Withheld is true when a kind of the connection is sensitive and the host cannot hash a value of it now: the key custody is not available. The coverage of the connection says so, and no key of the kind
	// is sent.
	Withheld bool
	// Left lists, sorted by kind and reason, the values that were left out and the reasons.
	Left []GraphKeyLeft
}

// KeyCoverage says what the connection left out of the keys of its resources since it last listed each of its types. It starts nothing, and is empty for a connection that is not connected.
func (g *GraphIngest) KeyCoverage(pluginID, connection string) GraphKeyCoverage {
	var none GraphKeyCoverage
	held := g.connection(pluginID, connection)
	if held == nil {
		return none
	}
	var total graphextract.KeyMarks
	for _, source := range held.running() {
		total.Merge(source.keyMarksNow())
	}
	coverage := GraphKeyCoverage{Withheld: false, Left: nil}
	for _, count := range total.Counts() {
		coverage.Withheld = coverage.Withheld || count.Reason == graphextract.KeyWithheld
		coverage.Left = append(coverage.Left, keyLeftOf(count))
	}
	return coverage
}
