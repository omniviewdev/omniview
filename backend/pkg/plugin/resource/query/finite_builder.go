package query

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/celprofile"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type finiteLiteral struct {
	name  string
	typ   BindingType
	value resourcev2.Value
}

type builderRoot struct {
	name string
	node resourcecatalog.NodeID
}

type builderLowerer struct {
	document *resourcecatalog.Document
	root     resourcecatalog.NodeID
	decls    map[string]BindingType
	scope    map[string]builderRoot
	source   strings.Builder
	literals []finiteLiteral
	nextName int
	err      error
}

func lowerFiniteBuilder(builder *BuilderDocument, schema *resourcecatalog.Schema, decls map[string]BindingType) (string, []finiteLiteral, error) {
	var lower builderLowerer
	lower.document, lower.root, lower.decls = schema.Document, schema.Root, decls
	if err := lower.node(builder.Root); err != nil {
		return "", nil, err
	}
	return lower.source.String(), lower.literals, lower.err
}

func (b *builderLowerer) emit(parts ...string) {
	if b.err != nil {
		return
	}
	for _, part := range parts {
		if len(part) > celprofile.MaxSourceBytes-b.source.Len() {
			b.err = limit("lowered Builder predicate exceeds source limit")
			return
		}
		b.source.WriteString(part)
	}
}

func (b *builderLowerer) freshName() string {
	for {
		name := "__finite" + strconv.Itoa(b.nextName)
		b.nextName++
		if _, exists := b.decls[name]; !exists {
			return name
		}
	}
}

func (b *builderLowerer) literal(typ BindingType, value resourcev2.Value) string {
	name := b.freshName()
	b.literals = append(b.literals, finiteLiteral{name, typ, value})
	return name
}

func (b *builderLowerer) node(raw json.RawMessage) error {
	if b.err != nil {
		return b.err
	}
	var n builderNode
	if err := json.Unmarshal(raw, &n); err != nil {
		return invalid("invalid Builder node")
	}
	if len(n.When) != 0 {
		return unsupported("finite Builder does not prove discriminator branches")
	}
	switch n.Kind {
	case builderAll, builderAny:
		op := " && "
		if n.Kind == builderAny {
			op = " || "
		}
		b.emit("(")
		for i, child := range n.Children {
			if i != 0 {
				b.emit(op)
			}
			if err := b.node(child); err != nil {
				return err
			}
		}
		b.emit(")")
	case builderNot:
		b.emit("!(")
		if err := b.node(n.Child); err != nil {
			return err
		}
		b.emit(")")
	default: // state, value or exists
		return b.clause(n)
	}
	return b.err
}

func (b *builderLowerer) clause(n builderNode) error {
	if n.State == stateAbsent {
		b.emit("!")
	}
	b.emit("(")
	path, shape, err := b.guardPath(*n.Path)
	if err != nil {
		return err
	}
	// Properties-only declarations have a shape but admit any type, including
	// null. Only a nonzero type set can prove null is excluded.
	nullable := shape.Types == 0 || shape.Types&resourcecatalog.TypeNull != 0
	switch n.Kind {
	case builderState:
		b.emitState(path, n.State, nullable)
	case valueToken:
		b.emitComparison(path, n, shape.Types, nullable)
	case builderExists:
		if listErr := b.emitExists(path, n, shape, nullable); listErr != nil {
			return listErr
		}
	}
	b.emit(")")
	return b.err
}

func (b *builderLowerer) emitState(path, state string, nullable bool) {
	switch state {
	case "present", stateAbsent:
		b.emit("true")
	case kindNull:
		if nullable {
			b.emit(path, " == null")
		} else {
			b.emit("false")
		}
	case "nonNull":
		if nullable {
			b.emit(path, " != null")
		} else {
			b.emit("true")
		}
	}
}

func (b *builderLowerer) emitComparison(path string, n builderNode, kind resourcecatalog.TypeSet, nullable bool) {
	if kind == resourcecatalog.TypeNull {
		b.emit("false")
		return
	}
	if nullable {
		b.emit(path, " != null && ")
	}
	operand := n.Operand.Name
	if n.Operand.Kind == builderLiteral {
		operand = b.literal(*n.Operand.Type, *n.Operand.Value)
	}
	op := " == "
	if n.Op == "notEqualPresent" {
		op = " != "
	}
	b.emit(path, op, operand)
}

func (b *builderLowerer) emitExists(path string, n builderNode, shape *resourcecatalog.Node, nullable bool) error {
	if shape.Types&^resourcecatalog.TypeNull != resourcecatalog.TypeArray || shape.Items == 0 {
		return unsupported("finite Builder exists requires a schema-declared list item")
	}
	if nullable {
		b.emit(path, " != null && ")
	}
	if b.scope == nil {
		b.scope = make(map[string]builderRoot)
	}
	element := b.freshName()
	b.scope[n.Element] = builderRoot{element, shape.Items}
	b.emit(path, ".exists(", element, ", ")
	childErr := b.node(n.Child)
	delete(b.scope, n.Element)
	if childErr != nil {
		return childErr
	}
	b.emit(")")
	return b.err
}

// guardPath emits reachability checks before each access. CEL boolean guards
// keep absent and null ancestors distinct from a reachable null terminal.
func (b *builderLowerer) guardPath(p builderPath) (string, *resourcecatalog.Node, error) {
	root := builderRoot{resourceRoot, b.root}
	var element builderElementRoot
	if json.Unmarshal(p.Root, &element) == nil {
		root = b.scope[element.Element]
	}
	id, path := root.node, root.name
	for _, step := range compileFinitePath(p.Segments) {
		if b.err != nil {
			return "", nil, b.err
		}
		shape, err := finiteShape(b.document, id)
		if err != nil {
			return "", nil, err
		}
		id, err = step.descend(shape)
		if err != nil {
			return "", nil, err
		}
		if shape.Types&resourcecatalog.TypeNull != 0 {
			b.emit(path, " != null && ")
		}
		switch {
		case step.indexed:
			index := strconv.FormatUint(uint64(step.index), 10)
			b.emit("size(", path, ") > ", index, " && ")
			path += "[" + index + "]"
		case builderSelectName(step.member):
			if len(step.member)+1 > celprofile.MaxSourceBytes-len(path) {
				return "", nil, limit("lowered Builder field path exceeds source limit")
			}
			path += "." + step.member
			b.emit("has(", path, ") && ")
		default:
			// A typed CEL struct can be selected from, but not indexed.
			// Do not erase its checking type to accommodate an escaped name.
			if shape.Types == resourcecatalog.TypeObject && (len(shape.Properties) != 0 || shape.Additional == resourcecatalog.AdditionalForbidden) {
				return "", nil, unsupported("finite Builder cannot index a quoted member of a typed object")
			}
			var typ BindingType
			typ.Kind = kindString
			var value resourcev2.Value
			value.Kind, value.String = kindString, step.member
			key := b.literal(typ, value)
			b.emit(key, " in ", path, " && ")
			path += "[" + key + "]"
		}
	}
	shape, err := finiteShape(b.document, id)
	return path, shape, err
}

func builderSelectName(name string) bool {
	switch name {
	case "true", "false", kindNull, "in":
		return false
	default:
		return parameterName.MatchString(name)
	}
}
