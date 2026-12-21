package resourcecatalog

import (
	"context"
	"strconv"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// PathOfPointer follows the schema edges for an RFC 6901 record pointer. A bounded listing of siblings is not a list of all possible keys.
// The returned path can be passed to Navigate. The root and an absent schema have no field to describe.
func PathOfPointer(ctx context.Context, schema *Schema, pointer string, policy Policy) ([]PathSegment, *FieldInfo, error) {
	if schema == nil {
		return nil, nil, nil
	}
	tokens, ok := pointerTokens(pointer)
	if !ok {
		return nil, nil, invalidf("schema pointer is not an RFC 6901 pointer")
	}
	if len(tokens) == 0 {
		return nil, nil, nil
	}
	n := navigator{ctx: ctx, doc: schema.Document, policy: policy, visits: 0, exhausted: false}
	positions := []position{{node: schema.Root, conditions: nil, dynamic: celChecking(schema.Document, schema.Root) == CELCheckingDynamic}}
	path := make([]PathSegment, 0, len(tokens))
	var group fieldGroup
	for i, token := range tokens {
		if ctx.Err() != nil {
			return nil, nil, contextError(ctx)
		}
		group = n.pointerGroup(positions, token, "")
		if n.exhausted {
			return nil, nil, &documentLimitError{resourcev2.NewError(codeResourceLimit, "The walk of the schema was cut short before the pointer was resolved.")}
		}
		if len(group.decls) == 0 {
			return nil, nil, invalidf("schema pointer does not resolve at step %d", i)
		}
		path = append(path, group.segment)
		if i+1 < len(tokens) {
			positions = n.positionsOf(&group)
		}
	}
	described := n.fieldInfo(&group)
	return path, &described, nil
}

// pointerTokens splits a pointer into its reference tokens, unescaped. It says false for text that is not a pointer.
func pointerTokens(pointer string) ([]string, bool) {
	if pointer == "" {
		return nil, true
	}
	if pointer[0] != '/' {
		return nil, false
	}
	tokens := strings.Split(pointer[1:], "/")
	for i, token := range tokens {
		for j := 0; j < len(token); j++ {
			if token[j] == '~' {
				j++
				if j == len(token) || token[j] != '0' && token[j] != '1' {
					return nil, false
				}
			}
		}
		token = strings.ReplaceAll(token, "~1", "/")
		tokens[i] = strings.ReplaceAll(token, "~0", "~")
	}
	return tokens, true
}

// pointerGroup selects literal and matching pattern declarations before a generic map value. An array consumes only canonical indices.
// Named segments retain the token where a pattern or a tuple position must be selected again by Navigate.
// The selected group carries the privacy of every match, selected or not (see fieldGroup.sensitive).
func (n *navigator) pointerGroup(positions []position, token, kind string) fieldGroup {
	var matches pointerMatches
	matches.field.segment = PathSegment{Kind: SegmentField, Name: token}
	matches.extra.segment.Kind = SegmentMapValue
	if kind != SegmentField && isIndex(token) {
		matches.item.segment.Kind = SegmentItem
	}
	for _, p := range positions {
		exp := n.expand(p)
		if kind != SegmentItem {
			matches.field.decls = append(matches.field.decls, n.fieldDeclarations(p, exp, token)...)
		}
		for _, id := range exp.plain {
			d := declaration{node: id, conditions: p.conditions, plain: true, dynamic: p.dynamic, required: false, sensitive: exp.sensitive}
			n.matchEdges(&matches, d, kind)
		}
		for _, use := range exp.views {
			for _, member := range use.view.members {
				d := declaration{node: member.node, conditions: joinConditions(use.prefix, member.conditions), plain: false, dynamic: true, required: false, sensitive: exp.sensitive}
				n.matchEdges(&matches, d, kind)
			}
		}
	}
	selected := &matches.extra
	switch {
	case len(matches.field.decls) != 0:
		selected = &matches.field
	case len(matches.item.decls) != 0:
		selected = &matches.item
	}
	for _, group := range []*fieldGroup{&matches.field, &matches.item, &matches.extra} {
		sensitive, within := n.privacy(group)
		selected.sensitive = selected.sensitive || sensitive || matches.privacy.sensitive
		selected.sensitiveWithin = selected.sensitiveWithin || within || matches.privacy.sensitiveWithin
	}
	return *selected
}

// pointerMatches are the entries a token can select. privacy holds the privacy of the additional-properties schemas that check the token
// at a node which neither declares nor patterns it, whichever entry is selected.
type pointerMatches struct{ field, item, extra, privacy fieldGroup }

func (n *navigator) matchEdges(matches *pointerMatches, d declaration, kind string) {
	node := &n.doc.Nodes[d.node]
	edges, token := node.pointerEdges, matches.field.segment.Name
	if matches.item.segment.Kind != "" {
		n.matchItem(&matches.item, node, d, token)
	}
	if kind == SegmentItem {
		return
	}
	_, matched := propertyNode(node, token)
	if edges != nil {
		for _, edge := range edges.patterns {
			if !n.visit() {
				return
			}
			if edge.pattern.MatchString(token) {
				matched = true
				d.node, d.dynamic = edge.node, true
				matches.field.decls = append(matches.field.decls, d)
			}
		}
	}
	if node.Additional == AdditionalSchema && !matched {
		matches.privacy.merge(n.doc, node.AdditionalOf)
	}
	if node.Additional == AdditionalSchema && len(matches.field.decls) == 0 {
		d.node = node.AdditionalOf
		matches.extra.decls = append(matches.extra.decls, d)
	}
}

func (n *navigator) matchItem(group *fieldGroup, node *Node, item declaration, token string) {
	item.node = node.Items
	if edges := node.pointerEdges; edges != nil && edges.prefix != nil {
		group.segment.Name = token
		item.node, item.dynamic = edges.tail, true
		if i, err := strconv.Atoi(token); err == nil && i < len(edges.prefix) {
			item.node = edges.prefix[i]
		}
	}
	if item.node == 0 {
		return
	}
	// A boolean false schema represents a prohibited position, not an unconstrained item.
	constraints := n.doc.Nodes[item.node].Unvalidated
	if len(constraints) == 1 && constraints[0].Keyword == "false" {
		return
	}
	group.decls = append(group.decls, item)
}

// isIndex says that a token is the index of an array: "-" for the member after the last, or a decimal number with no sign and no leading zero.
func isIndex(token string) bool {
	if token == "-" {
		return true
	}
	n, err := strconv.Atoi(token)
	return err == nil && n >= 0 && strconv.Itoa(n) == token
}
