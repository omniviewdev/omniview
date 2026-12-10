//go:build darwin && !ios && cgo && !server

package resource

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"html/template"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/window"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// NativeResourceChangeReviewAvailable reports whether the build can show a parent-bound OS confirmation.
const NativeResourceChangeReviewAvailable = true

// Bound the complete rendered review before opening a native webview.
const maxResourceReviewHTML = 900 << 10

//go:embed resource_change_review.html
var resourceReviewHTML string

var (
	resourceReviewTemplate = template.Must(template.New("resource-review").Parse(resourceReviewHTML))
	errResourceReviewLimit = resourcev2.NewError("RESOURCE_LIMIT", "The complete manifest review exceeds the native display limit.")
)

type resourceReviewPage struct {
	Provider, Connection, Type, Name, Scope string
	Kind, APIVersion, Representation        string
	Changes, DraftDifferences               []resourceReviewDifference
	Retained                                []string
	Draft, ReadyEvent, RequestEvent, Nonce   string
}

type resourceReviewDifference struct{ Path, Before, After string }

func (c *controller) showResourceChangeReview(ctx context.Context, prepared *preparedResourceChange, confirm func() error) error {
	review := prepared.review
	if err := resourceReviewContextError(ctx, review); err != nil {
		return err
	}
	if c.app == nil {
		return unavailableResourceChange()
	}
	page, err := buildResourceReviewPage(ctx, prepared)
	if err != nil {
		return err
	}
	page.ReadyEvent, page.RequestEvent, page.Nonce = uuid.NewString(), uuid.NewString(), uuid.NewString()
	content, err := renderResourceReviewPage(&page)
	if err != nil {
		return err
	}
	if err := resourceReviewContextError(ctx, review); err != nil {
		return err
	}

	// Do not start the application shell in this window. InitialHTML has no asset-server
	// origin, captures no plugin code and gets no ordinary HTTP bindings.
	name := "resource-review-" + uuid.NewString()
	ready, requested := make(chan struct{}, 1), make(chan struct{}, 1)
	listen := func(eventName string, signal chan<- struct{}) {
		c.app.Event.On(eventName, func(e *application.CustomEvent) {
			if e.Sender == name && e.Data == nil {
				select {
				case signal <- struct{}{}:
				default:
				}
			}
		})
	}
	listen(page.ReadyEvent, ready)
	listen(page.RequestEvent, requested)
	var win *application.WebviewWindow
	defer func() {
		// Unsubscribing one listener does not delete its unique key from Wails.
		c.app.Event.Off(page.ReadyEvent)
		c.app.Event.Off(page.RequestEvent)
		if win != nil {
			win.Close()
		}
	}()
	win = window.NewWebviewWindow(c.app, application.WebviewWindowOptions{
		Name: name, Title: "Review resource changes", URL: "about:blank", HTML: content,
		Width: 960, Height: 720, Hidden: true,
		AllowSimpleEventEmit: true, DevToolsEnabled: false, DefaultContextMenuDisabled: true,
	})
	stopClose := win.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		// Retire before Wails destroys the parent. Keep this hook through the
		// final Get, so closing after assent still aborts before dispatch.
		c.changes.finish(review.owner, review)
	})
	defer stopClose()
	if err := resourceReviewContextError(ctx, review); err != nil {
		return err
	}
	win.Show()
	win.Focus()
	if err := waitResourceReviewEvent(ctx, review, ready); err != nil {
		return err
	}
	win.ExecJS(`window.dispatchEvent(new Event("omniview-native-review-ready"))`)
	if err := waitResourceReviewEvent(ctx, review, requested); err != nil {
		return err
	}
	detail := page.Type + " " + page.Name + "\nConnection: " + page.Connection + "\nScope: " + page.Scope
	if err := askResourceChangeConsent(ctx, review, win, detail); err != nil {
		return err
	}
	return confirm()
}

func waitResourceReviewEvent(ctx context.Context, review *resourceChangeReview, event <-chan struct{}) error {
	select {
	case <-review.lifetime.Done():
		return review.lifetime.Err()
	case <-ctx.Done():
		return ctx.Err()
	case <-event:
		return resourceReviewContextError(ctx, review)
	}
}

func resourceReviewContextError(ctx context.Context, review *resourceChangeReview) error {
	if err := review.lifetime.Err(); err != nil {
		return err
	}
	return ctx.Err()
}

func buildResourceReviewPage(ctx context.Context, prepared *preparedResourceChange) (resourceReviewPage, error) {
	plan := prepared.review.plan
	req := plan.request
	address := req.Reference.Address
	page := resourceReviewPage{
		Provider: safeReviewText(address.Provider), Connection: safeReviewText(req.Route.Connection),
		Type: safeReviewText(address.Type), Name: safeReviewText(address.ID), Scope: "Cluster-scoped",
		Representation: safeReviewText(req.Representation.ID + " (" + req.Representation.Revision + ")"),
		Kind: safeReviewText(prepared.before.Map["kind"].String), APIVersion: safeReviewText(prepared.before.Map["apiVersion"].String),
	}
	if len(address.Scope) != 0 {
		var scope strings.Builder
		for _, entry := range address.Scope {
			if scope.Len() != 0 {
				scope.WriteString(", ")
			}
			scope.WriteString(safeReviewText(entry.Dimension))
			scope.WriteString(" = ")
			scope.WriteString(safeReviewText(entry.Value))
		}
		page.Scope = scope.String()
	}
	walk := resourceReviewWalk{ctx: ctx, review: prepared.review, page: &page, remaining: maxResourceReviewHTML}
	draft, err := walk.formatValue(req.Input)
	if err != nil {
		return resourceReviewPage{}, err
	}
	if err := walk.charge(len(draft)); err != nil {
		return resourceReviewPage{}, err
	}
	page.Draft = draft
	// Validated values fit this stack. Traversal reuses its slots across
	// siblings and only escapes ancestors when emitting a displayed path.
	var path [resourcev2.MaxValueDepth + 1]reviewPathPart
	if err := walk.diff(path[:0], &prepared.before, &prepared.preview); err != nil {
		return resourceReviewPage{}, err
	}
	if err := walk.compareRequested(path[:0], prepared.before, req.Input, prepared.preview); err != nil {
		return resourceReviewPage{}, err
	}
	return page, nil
}

func renderResourceReviewPage(page *resourceReviewPage) (string, error) {
	var out resourceReviewHTMLBuffer
	if err := resourceReviewTemplate.Execute(&out, page); err != nil {
		if out.overflow {
			return "", errResourceReviewLimit
		}
		return "", resourcev2.NewError("INTERNAL", "The resource review could not be displayed.")
	}
	return out.String(), nil
}

type resourceReviewHTMLBuffer struct {
	strings.Builder
	overflow bool
}

func (b *resourceReviewHTMLBuffer) Write(p []byte) (int, error) {
	if len(p) > maxResourceReviewHTML-b.Len() {
		b.overflow = true
		return 0, errResourceReviewLimit
	}
	return b.Builder.Write(p)
}

func (b *resourceReviewHTMLBuffer) WriteString(s string) (int, error) {
	if len(s) > maxResourceReviewHTML-b.Len() {
		b.overflow = true
		return 0, errResourceReviewLimit
	}
	return b.Builder.WriteString(s)
}

type resourceReviewWalk struct {
	ctx       context.Context
	review    *resourceChangeReview
	page      *resourceReviewPage
	remaining int
}

func (w *resourceReviewWalk) check() error {
	return resourceReviewContextError(w.ctx, w.review)
}

func (w *resourceReviewWalk) charge(bytes int) error {
	w.remaining -= bytes
	if w.remaining < 0 {
		return errResourceReviewLimit
	}
	return nil
}

type reviewPathPart struct {
	key   string
	index int // -1 if this component names a field rather than a list item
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

func (w *resourceReviewWalk) diff(path []reviewPathPart, before, after *resourcev2.Value) error {
	if err := w.check(); err != nil {
		return err
	}
	if before != nil && after != nil && before.Kind == after.Kind {
		switch before.Kind {
		case "map":
			for _, key := range slices.Sorted(maps.Keys(before.Map)) {
				old := before.Map[key]
				next, exists := after.Map[key]
				if err := w.diff(append(path, reviewField(key)), &old, reviewValueIf(next, exists)); err != nil {
					return err
				}
			}
			for _, key := range slices.Sorted(maps.Keys(after.Map)) {
				if err := w.check(); err != nil {
					return err
				}
				if _, existed := before.Map[key]; !existed {
					next := after.Map[key]
					if err := w.diff(append(path, reviewField(key)), nil, &next); err != nil {
						return err
					}
				}
			}
			return nil
		case "list":
			for i := range max(len(before.List), len(after.List)) {
				if err := w.diff(append(path, reviewPathPart{index: i}), reviewValueAt(before.List, i), reviewValueAt(after.List, i)); err != nil {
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
	return w.addDifference(&w.page.Changes, path, before, after)
}

func (w *resourceReviewWalk) addDifference(rows *[]resourceReviewDifference, path []reviewPathPart, before, after *resourcev2.Value) error {
	difference := resourceReviewDifference{Path: quoteReviewPath(path), Before: "(absent)", After: "(absent)"}
	if err := w.charge(len(difference.Path) + 64); err != nil {
		return err
	}
	var err error
	if before != nil {
		difference.Before, err = w.formatValue(*before)
		if err != nil {
			return err
		}
	}
	if after != nil {
		difference.After, err = w.formatValue(*after)
		if err != nil {
			return err
		}
	}
	if before != nil && after != nil && before.Kind != after.Kind && difference.Before == difference.After {
		difference.Before += " (" + before.Kind + ")"
		difference.After += " (" + after.Kind + ")"
	}
	if err := w.charge(len(difference.Before) + len(difference.After)); err != nil {
		return err
	}
	*rows = append(*rows, difference)
	return nil
}

func reviewValueIf(v resourcev2.Value, present bool) *resourcev2.Value {
	if !present {
		return nil
	}
	return &v
}

func reviewValueAt(list []resourcev2.Value, i int) *resourcev2.Value {
	if i >= len(list) {
		return nil
	}
	return &list[i]
}

func (w *resourceReviewWalk) compareRequested(path []reviewPathPart, before, draft, preview resourcev2.Value) error {
	if err := w.check(); err != nil {
		return err
	}
	if draft.Kind != "map" || preview.Kind != "map" {
		// Without SSA topology the host cannot pair list members by index.
		// Show the exact differing values, including whole lists.
		equal, err := w.sameValue(draft, preview)
		if err != nil || equal {
			return err
		}
		return w.addDifference(&w.page.DraftDifferences, path, &draft, &preview)
	}
	for _, key := range slices.Sorted(maps.Keys(preview.Map)) {
		if err := w.check(); err != nil {
			return err
		}
		if skipReviewRequestedField(path, key) {
			continue
		}
		if requested, present := draft.Map[key]; present {
			if err := w.compareRequested(append(path, reviewField(key)), before.Map[key], requested, preview.Map[key]); err != nil {
				return err
			}
		} else if _, existed := before.Map[key]; existed {
			label := quoteReviewPath(append(path, reviewField(key)))
			if err := w.charge(len(label) + 16); err != nil {
				return err
			}
			w.page.Retained = append(w.page.Retained, label)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(draft.Map)) {
		if err := w.check(); err != nil {
			return err
		}
		if skipReviewRequestedField(path, key) {
			continue
		}
		if _, exists := preview.Map[key]; !exists {
			requested := draft.Map[key]
			if err := w.addDifference(&w.page.DraftDifferences, append(path, reviewField(key)), &requested, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func skipReviewRequestedField(path []reviewPathPart, key string) bool {
	return len(path) == 0 && key == "status" ||
		len(path) == 1 && path[0].key == "metadata" && resourceReviewServerMetadata(key)
}

func (w *resourceReviewWalk) sameValue(a, b resourcev2.Value) (bool, error) {
	if err := w.check(); err != nil {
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
			y, present := b.Map[key]
			if !present {
				return false, nil
			}
			if equal, err := w.sameValue(x, y); err != nil || !equal {
				return false, err
			}
		}
	case "list":
		if len(a.List) != len(b.List) {
			return false, nil
		}
		for i, x := range a.List {
			if equal, err := w.sameValue(x, b.List[i]); err != nil || !equal {
				return false, err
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

func resourceReviewServerMetadata(key string) bool {
	switch key {
	case "creationTimestamp", "deletionTimestamp", "deletionGracePeriodSeconds", "generation", "managedFields", "resourceVersion", "selfLink", "uid":
		return true
	default:
		return false
	}
}

// The values were already validated. Write exact numbers rather than passing them through JavaScript.
func (w *resourceReviewWalk) formatValue(value resourcev2.Value) (string, error) {
	compact, err := w.appendJSON(nil, value)
	if err != nil {
		return "", err
	}
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, compact, "", "  "); err != nil {
		return "", err
	}
	return safeReviewText(formatted.String()), nil
}

func (w *resourceReviewWalk) appendJSON(out []byte, v resourcev2.Value) ([]byte, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	quote := func(text string) { encoded, _ := json.Marshal(text); out = append(out, encoded...) }
	var err error
	switch v.Kind {
	case "map":
		out = append(out, '{')
		for i, key := range slices.Sorted(maps.Keys(v.Map)) {
			if i != 0 {
				out = append(out, ',')
			}
			quote(key)
			out, err = w.appendJSON(append(out, ':'), v.Map[key])
			if err != nil {
				return nil, err
			}
		}
		return append(out, '}'), nil
	case "list":
		out = append(out, '[')
		for i, item := range v.List {
			if i != 0 {
				out = append(out, ',')
			}
			out, err = w.appendJSON(out, item)
			if err != nil {
				return nil, err
			}
		}
		return append(out, ']'), nil
	case "null":
		return append(out, "null"...), nil
	case "bool":
		return strconv.AppendBool(out, v.Bool), nil
	case "int64":
		return append(out, v.Int...), nil
	case "uint64":
		return append(out, v.Uint...), nil
	case "double":
		if math.Abs(v.Double) >= 1<<53 {
			// Every finite double this wide is integral. Shortest round-trip
			// notation may denote a nearby integer instead of this exact one.
			return append(strconv.AppendFloat(out, v.Double, 'f', 0, 64), '.', '0'), nil
		}
		return strconv.AppendFloat(out, v.Double, 'g', -1, 64), nil
	case "timestamp":
		quote(v.Timestamp)
	default: // string, the only remaining validated value kind
		quote(v.String)
	}
	return out, nil
}

// Explicitly show bidi controls instead of letting manifest data reorder review labels.
var reviewTextReplacer = strings.NewReplacer(
	"\u061c", `\u061c`, "\u200e", `\u200e`, "\u200f", `\u200f`,
	"\u202a", `\u202a`, "\u202b", `\u202b`, "\u202c", `\u202c`, "\u202d", `\u202d`, "\u202e", `\u202e`,
	"\u2066", `\u2066`, "\u2067", `\u2067`, "\u2068", `\u2068`, "\u2069", `\u2069`,
)

func safeReviewText(text string) string { return reviewTextReplacer.Replace(text) }
