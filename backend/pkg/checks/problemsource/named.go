package problemsource

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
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
	// A name that a row would not draw as it was written is another object's.
	if evidenceRaw(f.Evidence, "causeName") != name {
		return cause{typ: "", name: "", state: "", key: ""}
	}
	state := evidenceText(f.Evidence, "causeState")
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

type scoped struct {
	object
	scope string
}

// naming is the work of the links of one connection.
type naming struct {
	s      *Source
	of     connection
	source problems.Source
	// types are the display names that were asked for, by type, and typed the one type of a display name.
	types, typed map[string]string
	// owners are, for each object that a record names as its owner, the records of its findings, and wanted the types and
	// names among them, so that only what may be an owner has its scope written.
	owners map[scoped][]string
	wanted map[object]bool
	links  []problems.Link
}

// link says to the list what the findings that were just published name, and takes back what they name no longer.
func (s *Source) link(of connection, source problems.Source, next map[string]held) {
	n := naming{
		s: s, of: of, source: source, types: map[string]string{}, typed: map[string]string{}, owners: map[scoped][]string{}, wanted: map[object]bool{},
		links: nil,
	}
	for key, one := range next {
		if one.cause.name != "" {
			n.thing(key, one)
		}
		if typ := n.typeOf(one.record.Labels["ownerKind"]); typ != "" {
			of := object{typ, one.record.Labels["owner"]}
			n.wanted[of], n.owners[scoped{of, scopeOf(one.finding)}] = true, nil
		}
	}
	n.owned(next)
	n.stated()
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
			Plugin: n.of.plugin, Connection: n.of.id, Type: one.cause.typ,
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

// stated gives every link to a thing one state: missing where any finding says so.
func (n *naming) stated() {
	missing := map[string]bool{}
	for _, link := range n.links {
		if link.Thing != nil && link.Thing.State == stateMissing {
			missing[link.Thing.Key] = true
		}
	}
	for _, link := range n.links {
		if link.Thing != nil && missing[link.Thing.Key] {
			link.Thing.State = stateMissing
		}
	}
}

// scopeOf is the scope of the subject of a finding as one text.
func scopeOf(f *checks.Finding) string {
	// A list of texts always encodes.
	encoded, _ := json.Marshal(f.Reference.Address.Scope) //nolint:errchkjson // See above.
	return string(encoded)
}

// owned links every finding that names an owner to the findings of that owner. A note is no problem of the owner for
// what is wrong with what it owns to go under.
func (n *naming) owned(next map[string]held) {
	if len(n.owners) == 0 {
		return
	}
	for key, one := range next {
		if one.finding == nil || one.finding.Severity == severity.Info {
			continue
		}
		of := object{one.finding.Type, one.finding.Reference.Address.ID}
		if !n.wanted[of] {
			continue
		}
		at := scoped{of, scopeOf(one.finding)}
		if found, named := n.owners[at]; named {
			n.owners[at] = append(found, key)
		}
	}
	for key, one := range next {
		typ := n.typeOf(one.record.Labels["ownerKind"])
		if typ == "" {
			continue
		}
		for _, owner := range n.owners[scoped{object{typ, one.record.Labels["owner"]}, scopeOf(one.finding)}] {
			if owner != key {
				n.links = append(n.links, problems.Link{
					To: problems.Ref{Source: n.source, Key: key}, From: problems.Ref{Source: n.source, Key: owner},
					Thing: nil, Kind: problems.LinkPartOf, Weak: false, Reason: "",
				})
			}
		}
	}
}
