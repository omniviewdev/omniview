package resource

import (
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"gopkg.in/yaml.v3"
)

var errEditorDraft = resourcev2.NewError("INVALID_INPUT", "Enter one valid YAML resource with unique string keys and no aliases.")

// Mirror the provider's write-time protected annotation gate before displaying
// any source or preview. Do not partially edit a record with omitted fields.
var editorProtectedAnnotation = regexp.MustCompile(`(?i)^kubectl\.kubernetes\.io/last-applied-configuration$|secret|token|pass(word|wd|phrase)|(^|[-_./])(pass|pwd)($|[-_./])|credential|(api|private|access|encryption|signing|jwt|ssh|master)[-_.]?key|(^|[-_./])auth[-_.]?config$`)

func resourceEditorProjection(ctx context.Context, v resourcev2.Value) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch v.Kind {
	case "map":
		blocked := v.Map["apiVersion"].String == "v1" && v.Map["kind"].String == "Secret"
		for key := range v.Map["metadata"].Map["annotations"].Map {
			blocked = blocked || editorProtectedAnnotation.MatchString(key)
		}
		if blocked {
			return resourcev2.NewError("UNSUPPORTED", "The manifest contains protected data.")
		}
		for _, child := range v.Map {
			if err := resourceEditorProjection(ctx, child); err != nil {
				return err
			}
		}
	case "list":
		for _, child := range v.List {
			if err := resourceEditorProjection(ctx, child); err != nil {
				return err
			}
		}
	}
	return nil
}

func formatEditorYAML(ctx context.Context, v resourcev2.Value) (string, error) {
	var out editorYAMLBuffer
	remaining := maxResourceEditorDisplay
	node, err := editorYAMLNode(ctx, v, 0, &remaining)
	if err != nil {
		return "", err
	}
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(node); err != nil {
		return "", errResourceReviewLimit
	}
	if err := encoder.Close(); err != nil {
		return "", errResourceReviewLimit
	}
	return out.String(), ctx.Err()
}

type editorYAMLBuffer struct{ strings.Builder }

func (b *editorYAMLBuffer) Write(p []byte) (int, error) {
	if len(p) > maxResourceEditorDisplay-b.Len() {
		return 0, errResourceReviewLimit
	}
	return b.Builder.Write(p)
}

func editorYAMLNode(ctx context.Context, v resourcev2.Value, depth int, remaining *int) (*yaml.Node, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	*remaining -= 4 + 2*depth
	if *remaining < 0 {
		return nil, errResourceReviewLimit
	}
	node := &yaml.Node{Kind: yaml.ScalarNode}
	switch v.Kind {
	case "map":
		if len(v.Map) > *remaining/4 {
			return nil, errResourceReviewLimit
		}
		node.Kind, node.Tag = yaml.MappingNode, "!!map"
		node.Content = make([]*yaml.Node, 0, 2*len(v.Map))
		for _, key := range slices.Sorted(maps.Keys(v.Map)) {
			*remaining -= len(key)
			child, err := editorYAMLNode(ctx, v.Map[key], depth+1, remaining)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, child)
		}
	case "list":
		if len(v.List) > *remaining/4 {
			return nil, errResourceReviewLimit
		}
		node.Kind, node.Tag = yaml.SequenceNode, "!!seq"
		node.Content = make([]*yaml.Node, 0, len(v.List))
		for _, item := range v.List {
			child, err := editorYAMLNode(ctx, item, depth+1, remaining)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, child)
		}
	case "null":
		node.Tag, node.Value = "!!null", "null"
	case "bool":
		node.Tag, node.Value = "!!bool", strconv.FormatBool(v.Bool)
	case "int64":
		node.Tag, node.Value = "!!int", v.Int
	case "uint64":
		node.Tag, node.Value = "!!int", v.Uint
	case "double":
		node.Tag, node.Value = "!!float", editorFloat(v.Double)
	case "timestamp":
		node.Tag, node.Value, node.Style = "!!timestamp", v.Timestamp, yaml.TaggedStyle
	case "string":
		node.Tag, node.Value = "!!str", v.String
	default:
		return nil, errEditorDraft
	}
	*remaining -= len(node.Value)
	if *remaining < 0 {
		return nil, errResourceReviewLimit
	}
	return node, nil
}

func parseEditorYAML(ctx context.Context, draft string) (resourcev2.Value, error) {
	var empty resourcev2.Value
	if len(draft) > maxResourceEditorDisplay {
		return empty, errResourceReviewLimit
	}
	d := yaml.NewDecoder(strings.NewReader(draft))
	var doc, extra yaml.Node
	if err := d.Decode(&doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return empty, errEditorDraft
	}
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return empty, errEditorDraft
	}
	value, err := editorYAMLValue(ctx, doc.Content[0], 0)
	if err != nil {
		return empty, err
	}
	if err := resourcev2.ValidateValue(value); err != nil {
		return empty, err
	}
	return value, resourceEditorProjection(ctx, value)
}

func editorYAMLValue(ctx context.Context, n *yaml.Node, depth int) (resourcev2.Value, error) {
	var empty resourcev2.Value
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if depth > resourcev2.MaxValueDepth {
		return empty, errResourceReviewLimit
	}
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return empty, errEditorDraft
	}
	switch n.Kind {
	case yaml.MappingNode:
		if n.Tag != "!!map" {
			return empty, errEditorDraft
		}
		fields := make(map[string]resourcev2.Value, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Anchor != "" {
				return empty, errEditorDraft
			}
			if _, duplicate := fields[key.Value]; duplicate {
				return empty, errEditorDraft
			}
			child, err := editorYAMLValue(ctx, n.Content[i+1], depth+1)
			if err != nil {
				return empty, err
			}
			fields[key.Value] = child
		}
		return resourcev2.Value{Kind: "map", Map: fields}, nil
	case yaml.SequenceNode:
		if n.Tag != "!!seq" {
			return empty, errEditorDraft
		}
		items := make([]resourcev2.Value, len(n.Content))
		for i, child := range n.Content {
			v, err := editorYAMLValue(ctx, child, depth+1)
			if err != nil {
				return empty, err
			}
			items[i] = v
		}
		return resourcev2.Value{Kind: "list", List: items}, nil
	case yaml.ScalarNode:
		return editorYAMLScalar(n)
	default:
		return empty, errEditorDraft
	}
}

func editorYAMLScalar(n *yaml.Node) (resourcev2.Value, error) {
	if n.Tag == "!!str" || n.Tag == "!!timestamp" && n.Style&yaml.TaggedStyle == 0 {
		return resourcev2.Value{Kind: "string", String: n.Value}, nil
	}
	var decoded any
	if err := n.Decode(&decoded); err != nil {
		return resourcev2.Value{}, errEditorDraft
	}
	switch v := decoded.(type) {
	case nil:
		return resourcev2.Value{Kind: "null"}, nil
	case bool:
		return resourcev2.Value{Kind: "bool", Bool: v}, nil
	case int:
		return resourcev2.Value{Kind: "int64", Int: strconv.FormatInt(int64(v), 10)}, nil
	case int64:
		return resourcev2.Value{Kind: "int64", Int: strconv.FormatInt(v, 10)}, nil
	case uint64:
		return resourcev2.Value{Kind: "uint64", Uint: strconv.FormatUint(v, 10)}, nil
	case float64:
		if n.Tag == "!!float" && strings.ContainsAny(n.Value, ".eE") && !math.IsNaN(v) && !math.IsInf(v, 0) {
			return resourcev2.Value{Kind: "double", Double: v}, nil
		}
	case time.Time:
		return resourcev2.Value{Kind: "timestamp", Timestamp: v.UTC().Format(time.RFC3339Nano)}, nil
	}
	return resourcev2.Value{}, errEditorDraft
}
