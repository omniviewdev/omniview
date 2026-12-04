package query

import (
	"slices"
	"sort"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
)

// Compiled paths own their segments and never retain caller-editable pointers.
type finiteStep struct {
	member  string
	index   uint32
	indexed bool
}

type finitePath []finiteStep

func compileFinitePath(p DocumentFieldPath) finitePath {
	steps := make(finitePath, len(p))
	for i, s := range p {
		if s.Kind == "index" {
			steps[i] = finiteStep{index: *s.Index, indexed: true}
		} else {
			steps[i] = finiteStep{member: *s.Name}
		}
	}
	return steps
}

// lookup uses only paths whose traversals have been proved by the schema.
// A null ancestor cannot be traversed, but a null leaf is present.
func (p finitePath) lookup(body resourcev2.Value) (resourcev2.Value, bool) {
	for _, step := range p {
		if step.indexed {
			if uint64(step.index) >= uint64(len(body.List)) {
				return resourcev2.Value{}, false
			}
			body = body.List[step.index]
		} else {
			child, present := body.Map[step.member]
			if !present {
				return resourcev2.Value{}, false
			}
			body = child
		}
	}
	return body, true
}

func finiteShape(doc *resourcecatalog.Document, id resourcecatalog.NodeID) (*resourcecatalog.Node, error) {
	shape, ok := resourcecatalog.CELShape(doc, id)
	if !ok {
		return nil, unsupported("finite field path requires a single schema shape")
	}
	return &doc.Nodes[shape], nil
}

func (s finiteStep) descend(n *resourcecatalog.Node) (resourcecatalog.NodeID, error) {
	kind := n.Types &^ resourcecatalog.TypeNull
	if s.indexed {
		if kind == resourcecatalog.TypeArray && n.Items != 0 {
			return n.Items, nil
		}
		return 0, unsupported("finite index requires a schema-declared list item")
	}
	if kind != resourcecatalog.TypeObject {
		return 0, unsupported("finite member requires a schema-declared object")
	}
	i := sort.Search(len(n.Properties), func(i int) bool { return n.Properties[i].Name >= s.member })
	if i < len(n.Properties) && n.Properties[i].Name == s.member {
		return n.Properties[i].Node, nil
	}
	if n.Additional == resourcecatalog.AdditionalSchema {
		return n.AdditionalOf, nil
	}
	return 0, unsupported("finite member does not resolve to a declared schema field")
}

func (p finitePath) shape(schema *resourcecatalog.Schema) (*resourcecatalog.Node, error) {
	id := schema.Root
	for _, s := range p {
		n, err := finiteShape(schema.Document, id)
		if err != nil {
			return nil, err
		}
		id, err = s.descend(n)
		if err != nil {
			return nil, err
		}
	}
	return finiteShape(schema.Document, id)
}

type finiteProjection struct {
	id   string
	path finitePath
}

type finiteOrder struct {
	path        finitePath
	desc        bool
	missingRank int8
	nullRank    int8
}

type finiteText struct {
	term  string
	paths []finitePath
}

func (t finiteText) matches(body resourcev2.Value) bool {
	if t.term == "" {
		return true
	}
	for _, path := range t.paths {
		if v, present := path.lookup(body); present && v.Kind == "string" && strings.Contains(v.String, t.term) {
			return true
		}
	}
	return false
}

func (p *FinitePlan) compileFields(spec QuerySpec, schema *resourcecatalog.Schema) error {
	if len(spec.Projection) > maxFiniteFields || len(spec.Order) > maxFiniteOrderTerms ||
		spec.Text != nil && len(spec.Text.Fields) > maxFiniteFields {
		return limit("finite query exceeds field count limit")
	}
	if spec.Text != nil {
		p.text.term = spec.Text.Term
		for _, field := range spec.Text.Fields {
			path := compileFinitePath(field)
			if slices.ContainsFunc(p.text.paths, func(other finitePath) bool { return slices.Equal(path, other) }) {
				continue
			}
			n, err := path.shape(schema)
			if err != nil {
				return err
			}
			if n.Types == 0 || n.Types &^ (resourcecatalog.TypeNull|resourcecatalog.TypeString) != 0 || n.Format == "date-time" {
				return unsupported("finite text requires schema-proven string fields")
			}
			p.text.paths = append(p.text.paths, path)
		}
	}
	const number = resourcecatalog.TypeInteger | resourcecatalog.TypeNumber
	const scalar = resourcecatalog.TypeNull | resourcecatalog.TypeBoolean | resourcecatalog.TypeString | number
	for _, field := range spec.Projection {
		path := compileFinitePath(field.Path)
		if len(path) == 0 {
			return unsupported("finite projection does not disclose whole resource bodies")
		}
		n, err := path.shape(schema)
		if err != nil {
			return err
		}
		if n.Types == 0 || n.Types &^ scalar != 0 {
			return unsupported("finite projection requires schema-proven scalar fields")
		}
		p.projection = append(p.projection, finiteProjection{id: field.ID, path: path})
	}
	for _, term := range spec.Order {
		path := compileFinitePath(term.Path)
		n, err := path.shape(schema)
		if err != nil {
			return err
		}
		kind := n.Types &^ resourcecatalog.TypeNull
		if n.Types == 0 || kind != resourcecatalog.TypeString && kind &^ number != 0 {
			return unsupported("finite ordering requires a string, timestamp or numeric domain")
		}
		o := finiteOrder{path: path, desc: term.Direction == "desc", missingRank: 2, nullRank: 1}
		if term.Missing == "first" {
			o.missingRank = -2
		}
		if term.Null == "first" {
			o.nullRank = -1
		}
		p.order = append(p.order, o)
	}
	return nil
}
