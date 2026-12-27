package resourcecatalog

import (
	"context"
	"slices"
)

// PointerPrivacy says, one record pointer at a time from the root down, whether a value there may be shown. It is the scope that hint privacy reads
// (navigate.go): every schema that applies to the pointer, each token tried as a name and as an index, closed over references and composition. A
// document that carries a keyword the scope does not model is sensitive at every pointer, and so is every pointer asked after the scope budget of
// policy is spent: one instance spends one budget on all the pointers it is asked about, so a caller walking a record is bounded as a whole.
type PointerPrivacy struct {
	n navigator
	// closed says the scope does not model the document, or the budget is spent: no pointer is known to be safe, and none asked after it is.
	closed bool
	root   NodeID
}

// NewDeclaredNames reads which names the schema declares for the parts of a record, for saying them: it decides nothing of
// what may be shown. A keyword the privacy does not model, as one object that keeps unknown fields anywhere in the
// document, leaves a part free and takes no declared name away. Ask it [PointerPrivacy.Declares] alone.
func NewDeclaredNames(ctx context.Context, schema *Schema, policy Policy) *PointerPrivacy {
	names := NewPointerPrivacy(ctx, schema, policy)
	names.closed = false
	return names
}

// PrivacyScope is the privacy of one pointer.
type PrivacyScope struct{ s scope }

// NewPointerPrivacy reads the privacy of the pointers of a record that schema describes.
func NewPointerPrivacy(ctx context.Context, schema *Schema, policy Policy) *PointerPrivacy {
	return &PointerPrivacy{
		n:      navigator{ctx: ctx, doc: schema.Document, policy: policy, visits: 0, exhausted: false, scopeVisits: 0, scopeSeen: nil},
		closed: schema.Document.scopeUnmodelled, root: schema.Root,
	}
}

func sensitiveScope() PrivacyScope {
	return PrivacyScope{s: scope{nodes: nil, sensitive: true, within: true}}
}

// Root is the privacy of the record itself.
func (p *PointerPrivacy) Root() PrivacyScope {
	if p.closed {
		return sensitiveScope()
	}
	return p.answer(p.n.rootScope(p.root))
}

// answer latches a spent budget: a walk that ran out is not the only one it cuts short, since a later pointer can be answered from a scope that was
// itself cut, so every answer from then on withholds.
func (p *PointerPrivacy) answer(s scope) PrivacyScope {
	if p.n.scopeVisits >= p.n.policy.MaxNavigationVisits {
		p.closed = true
		return sensitiveScope()
	}
	return PrivacyScope{s: s}
}

// Child is the privacy of the member or item that token names below parent. Below a sensitive pointer every pointer is sensitive.
func (p *PointerPrivacy) Child(parent PrivacyScope, token string) PrivacyScope {
	if p.closed || parent.s.sensitive {
		return sensitiveScope()
	}
	return p.answer(p.n.childScope(parent.s, scopeKey{token: token, any: ""}))
}

// Declares says that a schema of parent declares a member of this name: the name is the type's own, and no key of a value.
func (p *PointerPrivacy) Declares(parent PrivacyScope, name string) bool {
	return !p.closed && slices.ContainsFunc(parent.s.nodes, func(id NodeID) bool {
		_, declared := propertyNode(&p.n.doc.Nodes[id], name)
		return declared
	})
}

// Sensitive says that the value at the pointer, and everything beneath it, is never shown.
func (s PrivacyScope) Sensitive() bool { return s.s.sensitive }

// Within says that an object or array at the pointer may hold a value that is never shown.
func (s PrivacyScope) Within() bool { return s.s.sensitive || s.s.within }
