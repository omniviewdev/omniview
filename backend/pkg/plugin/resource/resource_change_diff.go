package resource

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const maxResourceEditorDisplay = 900 << 10

var errResourceReviewLimit = resourcev2.NewError("RESOURCE_LIMIT", "The complete manifest exceeds the protected editor limit.")

type resourceReviewDifference struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type resourceEditorDiff struct {
	Changes     []resourceReviewDifference `json:"changes"`
	Differences []resourceReviewDifference `json:"differences"`
	Retained    []string                   `json:"retained"`
}

func buildResourceEditorDiff(ctx context.Context, before, draft, preview resourcev2.Value) (resourceEditorDiff, error) {
	walk := resourceReviewWalk{ctx: ctx, remaining: maxResourceEditorDisplay}
	var path [resourcev2.MaxValueDepth + 1]reviewPathPart
	if err := walk.compareRequested(path[:0], &before, &draft, &preview); err != nil {
		return resourceEditorDiff{}, err
	}
	if err := walk.diff(path[:0], &before, &preview); err != nil {
		return resourceEditorDiff{}, err
	}
	return walk.page, nil
}

var errMaterialPreview = errors.New("dry run differs from the draft")

func resourcePreviewMaterial(ctx context.Context, before, draft, preview resourcev2.Value) (bool, error) {
	walk := resourceReviewWalk{ctx: ctx, checkOnly: true}
	var path [resourcev2.MaxValueDepth + 1]reviewPathPart
	err := walk.compareRequested(path[:0], &before, &draft, &preview)
	if err == errMaterialPreview {
		return true, nil
	}
	return false, err
}

type resourceReviewWalk struct {
	ctx       context.Context
	remaining int
	checkOnly bool
	page      resourceEditorDiff
}

func (w *resourceReviewWalk) charge(n int) error {
	if n > w.remaining {
		return errResourceReviewLimit
	}
	w.remaining -= n
	return nil
}

type reviewPathPart struct {
	key   string
	index int // -1 identifies a map field.
}

func reviewField(key string) reviewPathPart { return reviewPathPart{key: key, index: -1} }

var reviewPointerEscapes = strings.NewReplacer("~", "~0", "/", "~1")

func quoteReviewPath(path []reviewPathPart) string {
	var pointer strings.Builder
	var number [20]byte
	for _, part := range path {
		pointer.WriteByte('/')
		if part.index >= 0 {
			pointer.Write(strconv.AppendInt(number[:0], int64(part.index), 10))
		} else {
			reviewPointerEscapes.WriteString(&pointer, part.key)
		}
	}
	return strconv.Quote(pointer.String())
}

func reviewMapValue(v *resourcev2.Value, key string) *resourcev2.Value {
	if v == nil {
		return nil
	}
	if child, ok := v.Map[key]; ok {
		return &child
	}
	return nil
}

func reviewListValue(v []resourcev2.Value, i int) *resourcev2.Value {
	if i >= len(v) {
		return nil
	}
	return &v[i]
}

func volatileReviewField(path []reviewPathPart, key string) bool {
	if len(path) != 1 || path[0] != reviewField("metadata") {
		return false
	}
	switch key {
	case "creationTimestamp", "deletionTimestamp", "deletionGracePeriodSeconds", "generation", "managedFields", "resourceVersion", "selfLink", "uid":
		return true
	}
	return false
}

func (w *resourceReviewWalk) diff(path []reviewPathPart, before, after *resourcev2.Value) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if before != nil && after != nil && before.Kind == after.Kind {
		switch before.Kind {
		case "map":
			for _, key := range slices.Sorted(maps.Keys(before.Map)) {
				if volatileReviewField(path, key) {
					continue
				}
				old := before.Map[key]
				if err := w.diff(append(path, reviewField(key)), &old, reviewMapValue(after, key)); err != nil {
					return err
				}
			}
			for _, key := range slices.Sorted(maps.Keys(after.Map)) {
				if _, ok := before.Map[key]; !ok && !volatileReviewField(path, key) {
					next := after.Map[key]
					if err := w.diff(append(path, reviewField(key)), nil, &next); err != nil {
						return err
					}
				}
			}
			return nil
		case "list":
			for i := range max(len(before.List), len(after.List)) {
				if err := w.diff(append(path, reviewPathPart{index: i}), reviewListValue(before.List, i), reviewListValue(after.List, i)); err != nil {
					return err
				}
			}
			return nil
		default:
			if sameReviewScalar(*before, *after) {
				return nil
			}
		}
	}
	return w.add(&w.page.Changes, path, before, after)
}

// Compare the union, including injected fields absent from both the old object
// and the draft. Omitted fields retained unchanged are reported separately.
func (w *resourceReviewWalk) compareRequested(path []reviewPathPart, before, draft, preview *resourcev2.Value) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if draft != nil && preview != nil && draft.Kind == "map" && preview.Kind == "map" {
		for _, key := range slices.Sorted(maps.Keys(preview.Map)) {
			if volatileReviewField(path, key) {
				continue
			}
			next := preview.Map[key]
			old, requested := reviewMapValue(before, key), reviewMapValue(draft, key)
			// Status belongs to the server, but an attempted edit must never
			// be mistaken for an accepted change.
			if len(path) == 0 && key == "status" && requested == nil {
				continue
			}
			if err := w.compareRequested(append(path, reviewField(key)), old, requested, &next); err != nil {
				return err
			}
		}
		for _, key := range slices.Sorted(maps.Keys(draft.Map)) {
			if _, ok := preview.Map[key]; !ok && !volatileReviewField(path, key) {
				requested := draft.Map[key]
				if err := w.add(&w.page.Differences, append(path, reviewField(key)), &requested, nil); err != nil {
					return err
				}
			}
		}
		return nil
	}
	// Without SSA list topology, show both complete list values.
	if draft != nil && preview != nil {
		if same, err := w.sameValue(*draft, *preview); same || err != nil {
			return err
		}
	}
	if draft == nil && before != nil && preview != nil {
		if same, err := w.sameValue(*before, *preview); err != nil {
			return err
		} else if same {
			if w.checkOnly {
				return errMaterialPreview
			}
			label := quoteReviewPath(path)
			if err := w.charge(len(label) + 16); err != nil {
				return err
			}
			w.page.Retained = append(w.page.Retained, label)
			return nil
		}
	}
	return w.add(&w.page.Differences, path, draft, preview)
}

func (w *resourceReviewWalk) add(rows *[]resourceReviewDifference, path []reviewPathPart, before, after *resourcev2.Value) error {
	if w.checkOnly {
		return errMaterialPreview
	}
	difference := resourceReviewDifference{Path: quoteReviewPath(path), Before: "(absent)", After: "(absent)"}
	if err := w.charge(len(difference.Path) + 64); err != nil {
		return err
	}
	for _, side := range [...]struct {
		value *resourcev2.Value
		text  *string
	}{{before, &difference.Before}, {after, &difference.After}} {
		if side.value == nil {
			continue
		}
		// Value's typed wire representation is not useful to someone reading
		// a diff. Render numbers as exact text, never JavaScript numbers.
		var out strings.Builder
		if err := w.writeValue(&out, *side.value); err != nil {
			return err
		}
		*side.text = out.String()
	}
	if before != nil && after != nil && before.Kind != after.Kind && difference.Before == difference.After {
		difference.Before += " (" + before.Kind + ")"
		difference.After += " (" + after.Kind + ")"
	}
	*rows = append(*rows, difference)
	return nil
}

func (w *resourceReviewWalk) sameValue(a, b resourcev2.Value) (bool, error) {
	if err := w.ctx.Err(); err != nil {
		return false, err
	}
	if a.Kind != b.Kind {
		return false, nil
	}
	switch a.Kind {
	case "map":
		if len(a.Map) != len(b.Map) {
			return false, nil
		}
		for key, x := range a.Map {
			y, ok := b.Map[key]
			if !ok {
				return false, nil
			}
			if equal, err := w.sameValue(x, y); !equal || err != nil {
				return equal, err
			}
		}
	case "list":
		if len(a.List) != len(b.List) {
			return false, nil
		}
		for i, x := range a.List {
			if equal, err := w.sameValue(x, b.List[i]); !equal || err != nil {
				return equal, err
			}
		}
	default:
		return sameReviewScalar(a, b), nil
	}
	return true, nil
}

func sameReviewScalar(a, b resourcev2.Value) bool {
	return a.Bool == b.Bool && a.String == b.String && a.Int == b.Int && a.Uint == b.Uint &&
		a.Timestamp == b.Timestamp && math.Float64bits(a.Double) == math.Float64bits(b.Double)
}

func editorFloat(number float64) string {
	if math.Abs(number) >= 1<<53 {
		return strconv.FormatFloat(number, 'f', 0, 64) + ".0"
	}
	text := strconv.FormatFloat(number, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eE") {
		text += ".0"
	}
	return text
}

func (w *resourceReviewWalk) writeValue(out *strings.Builder, v resourcev2.Value) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	write := func(text string) error {
		if err := w.charge(len(text)); err != nil {
			return err
		}
		out.WriteString(text)
		return nil
	}
	quote := func(text string) error {
		if len(text) > w.remaining {
			return errResourceReviewLimit
		}
		encoded, _ := json.Marshal(text)
		return write(safeReviewText(string(encoded)))
	}
	switch v.Kind {
	case "map":
		if err := write("{"); err != nil {
			return err
		}
		for i, key := range slices.Sorted(maps.Keys(v.Map)) {
			if i > 0 {
				if err := write(", "); err != nil {
					return err
				}
			}
			if err := quote(key); err != nil {
				return err
			}
			if err := write(": "); err != nil {
				return err
			}
			if err := w.writeValue(out, v.Map[key]); err != nil {
				return err
			}
		}
		return write("}")
	case "list":
		if err := write("["); err != nil {
			return err
		}
		for i, child := range v.List {
			if i > 0 {
				if err := write(", "); err != nil {
					return err
				}
			}
			if err := w.writeValue(out, child); err != nil {
				return err
			}
		}
		return write("]")
	case "null":
		return write("null")
	case "bool":
		return write(strconv.FormatBool(v.Bool))
	case "int64":
		return write(v.Int)
	case "uint64":
		return write(v.Uint)
	case "double":
		return write(editorFloat(v.Double))
	case "timestamp":
		return quote(v.Timestamp)
	default:
		return quote(v.String)
	}
}

// Render bidi controls visibly in trusted labels, without changing the draft.
var reviewTextReplacer = strings.NewReplacer(
	"\u061c", `\u061c`, "\u200e", `\u200e`, "\u200f", `\u200f`,
	"\u202a", `\u202a`, "\u202b", `\u202b`, "\u202c", `\u202c`, "\u202d", `\u202d`, "\u202e", `\u202e`,
	"\u2066", `\u2066`, "\u2067", `\u2067`, "\u2068", `\u2068`, "\u2069", `\u2069`,
)

func safeReviewText(text string) string { return reviewTextReplacer.Replace(text) }
