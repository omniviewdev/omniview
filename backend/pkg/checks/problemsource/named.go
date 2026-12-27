package problemsource

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

// What a check names in its evidence links its findings with no read of the graph: a thing that the subject names and
// that is not there (causeType, causeName, causeState), and what owns the subject (ownerKind, ownerName), where that
// has a problem too. The list draws a thing as a head where two rows or more name it.

// namedWindow tells these links of a connection from those of other producers of checks.
const namedWindow = "named"

// maxCauseName is the most bytes of the name of a thing: the longest name that an object can have.
const maxCauseName = 253

// The states of a thing that a check may name.
const (
	stateMissing    = "missing"
	stateIncomplete = "incomplete"
)

// cause is the thing that one finding's evidence names, with no name where it names none. What owns the subject is in
// the labels of its record.
type cause struct {
	// typ is a type of the plugin, and key tells the thing from every other of the connection.
	typ, name, state, key string
}

func causeOf(f *checks.Finding) cause {
	name := evidenceText(f.Evidence, "causeName")
	state := evidenceText(f.Evidence, "causeState")
	// A name that was cleaned or cut is another object's.
	if name == "" || len(name) > maxCauseName || state != stateMissing && state != stateIncomplete {
		return cause{typ: "", name: "", state: "", key: ""}
	}
	typ := evidenceText(f.Evidence, "causeType")
	// A list of texts always encodes.
	encoded, _ := json.Marshal([]any{f.Reference.Address.Scope, typ, name}) //nolint:errchkjson // See above.
	sum := sha256.Sum256(encoded)
	return cause{typ: typ, name: name, state: state, key: hex.EncodeToString(sum[:16])}
}

// object is one object of a connection, as evidence can name it: by its type and name, within a scope.
type object struct{ typ, name string }

// naming is the work of the links of one connection.
type naming struct {
	s      *Source
	of     connection
	source problems.Source
	// types are the display names that were asked for, by type, and typed the one type of a display name.
	types, typed map[string]string
	// owners are, for each object that a record names as its owner, the records of the objects of that type and name.
	owners map[object][]string
	links  []problems.Link
}

// link says to the list what the findings that were just published name, and takes back what they name no longer.
func (s *Source) link(of connection, source problems.Source, next map[string]held) {
	n := naming{
		s: s, of: of, source: source, types: map[string]string{}, typed: map[string]string{}, owners: map[object][]string{},
		links: nil,
	}
	for key, one := range next {
		if one.cause.name != "" {
			n.thing(key, one)
		}
		if typ := n.typeOf(one.record.Labels["ownerKind"]); typ != "" {
			n.owners[object{typ, one.record.Labels["owner"]}] = nil
		}
	}
	n.owned(next)
	if len(n.links) == 0 && !s.linked[of] {
		return
	}
	if s.linked == nil {
		s.linked = map[connection]bool{}
	}
	s.linked[of] = len(n.links) != 0
	source.Window = namedWindow
	s.config.Registry.Link(source, n.links, nil)
}

// thing links a finding to the thing it names, in the scope of its subject.
func (n *naming) thing(key string, one held) {
	typeName, ok := n.types[one.cause.typ]
	if !ok {
		typeName = n.s.config.Host.TypeNames(n.of.plugin, n.of.id, one.cause.typ)[0]
		n.types[one.cause.typ] = typeName
	}
	if typeName == "" {
		return
	}
	n.links = append(n.links, problems.Link{
		To: problems.Ref{Source: n.source, Key: key}, From: problems.Ref{}, //nolint:exhaustruct // A thing is no record.
		Thing: &problems.Thing{
			Key: one.cause.key, TypeName: typeName, Name: one.cause.name, State: one.cause.state,
			Plugin: n.of.plugin, Connection: n.of.id,
		},
		Kind: problems.LinkCauses, Weak: false, Reason: "",
	})
}

// typeOf is the one type of the connection that has a display name, or "" where none or several have it.
func (n *naming) typeOf(name string) string {
	if name == "" {
		return ""
	}
	typ, ok := n.typed[name]
	if !ok {
		typ = n.s.config.Host.TypeNamed(n.of.plugin, n.of.id, name)
		n.typed[name] = typ
	}
	return typ
}

// owned links every finding that names an owner to the findings of that owner.
func (n *naming) owned(next map[string]held) {
	if len(n.owners) == 0 {
		return
	}
	for key, one := range next {
		if one.finding == nil {
			continue
		}
		of := object{one.finding.Type, one.finding.Reference.Address.ID}
		if found, wanted := n.owners[of]; wanted {
			n.owners[of] = append(found, key)
		}
	}
	for key, one := range next {
		owners := n.owners[object{n.typeOf(one.record.Labels["ownerKind"]), one.record.Labels["owner"]}]
		for _, owner := range owners {
			if owner != key && slices.Equal(next[owner].finding.Reference.Address.Scope, one.finding.Reference.Address.Scope) {
				n.links = append(n.links, problems.Link{
					To: problems.Ref{Source: n.source, Key: key}, From: problems.Ref{Source: n.source, Key: owner},
					Thing: nil, Kind: problems.LinkPartOf, Weak: false, Reason: "",
				})
			}
		}
	}
}
