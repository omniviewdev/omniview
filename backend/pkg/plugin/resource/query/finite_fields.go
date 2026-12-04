package query

import (
	"slices"
	"sort"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
		if s.Kind == segmentIndex {
			steps[i].index, steps[i].indexed = *s.Index, true
		} else {
			steps[i].member = *s.Name
		}
	}
	return steps
}

// lookup uses only paths whose traversals have been proved by the schema.
// A null ancestor cannot be traversed, but a null leaf is present.
func (p finitePath) lookup(body resourcev2.Value) (resourcev2.Value, bool) {
	var missing resourcev2.Value
	for _, step := range p {
		if step.indexed {
			if uint64(step.index) >= uint64(len(body.List)) {
				return missing, false
			}
			body = body.List[step.index]
		} else {
			child, present := body.Map[step.member]
			if !present {
				return missing, false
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
		if v, present := path.lookup(body); present && v.Kind == kindString && strings.Contains(v.String, t.term) {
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
		if err := p.text.compile(spec.Text, schema); err != nil {
			return err
		}
	}
	for _, field := range spec.Projection {
		selection, err := compileProjection(field, schema)
		if err != nil {
			return err
		}
		p.projection = append(p.projection, selection)
	}
	for _, term := range spec.Order {
		order, err := compileOrder(term, schema)
		if err != nil {
			return err
		}
		p.order = append(p.order, order)
	}
	return nil
}

func (t *finiteText) compile(text *TextConstraint, schema *resourcecatalog.Schema) error {
	t.term = text.Term
	for _, field := range text.Fields {
		path := compileFinitePath(field)
		if slices.ContainsFunc(t.paths, func(other finitePath) bool { return slices.Equal(path, other) }) {
			continue
		}
		n, err := path.shape(schema)
		if err != nil {
			return err
		}
		if n.Types == 0 || n.Types&^(resourcecatalog.TypeNull|resourcecatalog.TypeString) != 0 || n.Format == "date-time" {
			return unsupported("finite text requires schema-proven string fields")
		}
		t.paths = append(t.paths, path)
	}
	return nil
}

const scalarNumbers = resourcecatalog.TypeInteger | resourcecatalog.TypeNumber

func compileProjection(field Projection, schema *resourcecatalog.Schema) (finiteProjection, error) {
	var selection finiteProjection
	path := compileFinitePath(field.Path)
	if len(path) == 0 {
		return selection, unsupported("finite projection does not disclose whole resource bodies")
	}
	n, err := path.shape(schema)
	if err != nil {
		return selection, err
	}
	const scalar = resourcecatalog.TypeNull | resourcecatalog.TypeBoolean | resourcecatalog.TypeString | scalarNumbers
	if n.Types == 0 || n.Types&^scalar != 0 {
		return selection, unsupported("finite projection requires schema-proven scalar fields")
	}
	return finiteProjection{id: field.ID, path: path}, nil
}

const (
	nullRank = iota + 1
	missingRank
)

func compileOrder(term OrderTerm, schema *resourcecatalog.Schema) (finiteOrder, error) {
	var order finiteOrder
	path := compileFinitePath(term.Path)
	n, err := path.shape(schema)
	if err != nil {
		return order, err
	}
	kind := n.Types &^ resourcecatalog.TypeNull
	if n.Types == 0 || kind != resourcecatalog.TypeString && kind&^scalarNumbers != 0 {
		return order, unsupported("finite ordering requires a string, timestamp or numeric domain")
	}
	order = finiteOrder{path: path, desc: term.Direction == "desc", missingRank: missingRank, nullRank: nullRank}
	if term.Missing == orderFirst {
		order.missingRank = -missingRank
	}
	if term.Null == orderFirst {
		order.nullRank = -nullRank
	}
	return order, nil
}
