package resourcecatalog

import "context"

// PointerPrivacy says, one record pointer at a time from the root down, whether a value there may be shown. It is the scope that hint privacy reads
// (navigate.go): every schema that applies to the pointer, each token tried as a name and as an index, closed over references and composition. A
// document that carries a keyword the scope does not model is sensitive at every pointer, and so is every pointer asked after the scope budget of
// policy is spent: one instance spends one budget on all the pointers it is asked about, so a caller walking a record is bounded as a whole.
type PointerPrivacy struct {
	n navigator
	// closed says the scope does not model the document: no pointer of it is known to be safe.
	closed bool
	root   NodeID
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
	return PrivacyScope{s: p.n.rootScope(p.root)}
}

// Child is the privacy of the member or item that token names below parent. Below a sensitive pointer every pointer is sensitive.
func (p *PointerPrivacy) Child(parent PrivacyScope, token string) PrivacyScope {
	if parent.s.sensitive {
		return sensitiveScope()
	}
	return PrivacyScope{s: p.n.childScope(parent.s, scopeKey{token: token, any: ""})}
}

// Sensitive says that the value at the pointer, and everything beneath it, is never shown.
func (s PrivacyScope) Sensitive() bool { return s.s.sensitive }

// Within says that an object or array at the pointer may hold a value that is never shown.
func (s PrivacyScope) Within() bool { return s.s.sensitive || s.s.within }
