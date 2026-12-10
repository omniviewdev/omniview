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
	remaining                               int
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
	page, err := buildResourceReviewPage(prepared)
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

func buildResourceReviewPage(prepared *preparedResourceChange) (resourceReviewPage, error) {
	plan := prepared.review.plan
	req := plan.request
	address := req.Reference.Address
	page := resourceReviewPage{
		Provider: safeReviewText(address.Provider), Connection: safeReviewText(req.Route.Connection),
		Type: safeReviewText(address.Type), Name: safeReviewText(address.ID), Scope: "Cluster-scoped",
		Representation: safeReviewText(req.Representation.ID + " (" + req.Representation.Revision + ")"),
		Kind: safeReviewText(prepared.before.Map["kind"].String), APIVersion: safeReviewText(prepared.before.Map["apiVersion"].String),
		remaining: maxResourceReviewHTML,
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
	page.Draft = resourceReviewJSON(req.Input, true)
	page.remaining -= len(page.Draft)
	if page.remaining < 0 || !page.diff("", &prepared.before, &prepared.preview) || !page.compareRequested("", prepared.before, req.Input, prepared.preview) {
		return resourceReviewPage{}, errResourceReviewLimit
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

func reviewPath(parent, key string) string {
	return parent + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

func (p *resourceReviewPage) diff(path string, before, after *resourcev2.Value) bool {
	if before != nil && after != nil && before.Kind == after.Kind {
		switch before.Kind {
		case "map":
			for _, key := range slices.Sorted(maps.Keys(before.Map)) {
				old := before.Map[key]
				next, exists := after.Map[key]
				if !p.diff(reviewPath(path, key), &old, reviewValueIf(next, exists)) {
					return false
				}
			}
			for _, key := range slices.Sorted(maps.Keys(after.Map)) {
				if _, existed := before.Map[key]; !existed {
					next := after.Map[key]
					if !p.diff(reviewPath(path, key), nil, &next) {
						return false
					}
				}
			}
			return true
		case "list":
			for i := range max(len(before.List), len(after.List)) {
				if !p.diff(reviewPath(path, strconv.Itoa(i)), reviewValueAt(before.List, i), reviewValueAt(after.List, i)) {
					return false
				}
			}
			return true
		default:
			if sameReviewScalar(*before, *after) {
				return true
			}
		}
	}
	return p.addDifference(&p.Changes, path, before, after)
}

func (p *resourceReviewPage) addDifference(rows *[]resourceReviewDifference, path string, before, after *resourcev2.Value) bool {
	difference := resourceReviewDifference{Path: safeReviewText(path), Before: "(absent)", After: "(absent)"}
	if before != nil {
		difference.Before = resourceReviewJSON(*before, true)
	}
	if after != nil {
		difference.After = resourceReviewJSON(*after, true)
	}
	if before != nil && after != nil && before.Kind != after.Kind && difference.Before == difference.After {
		difference.Before += " (" + before.Kind + ")"
		difference.After += " (" + after.Kind + ")"
	}
	p.remaining -= len(difference.Path) + len(difference.Before) + len(difference.After) + 64
	if p.remaining < 0 {
		return false
	}
	*rows = append(*rows, difference)
	return true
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

func (p *resourceReviewPage) compareRequested(path string, before, draft, preview resourcev2.Value) bool {
	if draft.Kind != "map" || preview.Kind != "map" {
		// Without SSA topology the host cannot pair list members by index.
		// Show the exact differing values, including whole lists.
		return sameReviewValue(draft, preview) || p.addDifference(&p.DraftDifferences, path, &draft, &preview)
	}
	for _, key := range slices.Sorted(maps.Keys(preview.Map)) {
		if path == "" && key == "status" || path == "/metadata" && resourceReviewServerMetadata(key) {
			continue
		}
		predicted := preview.Map[key]
		child := reviewPath(path, key)
		requested, present := draft.Map[key]
		if present {
			if !p.compareRequested(child, before.Map[key], requested, predicted) {
				return false
			}
			continue
		}
		if _, existed := before.Map[key]; !existed {
			continue
		}
		child = safeReviewText(child)
		p.remaining -= len(child) + 16
		if p.remaining < 0 {
			return false
		}
		p.Retained = append(p.Retained, child)
	}
	for _, key := range slices.Sorted(maps.Keys(draft.Map)) {
		if path == "" && key == "status" || path == "/metadata" && resourceReviewServerMetadata(key) {
			continue
		}
		if _, exists := preview.Map[key]; !exists {
			requested := draft.Map[key]
			if !p.addDifference(&p.DraftDifferences, reviewPath(path, key), &requested, nil) {
				return false
			}
		}
	}
	return true
}

func sameReviewValue(a, b resourcev2.Value) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case "map":
		if len(a.Map) != len(b.Map) {
			return false
		}
		for key, x := range a.Map {
			y, present := b.Map[key]
			if !present || !sameReviewValue(x, y) {
				return false
			}
		}
	case "list":
		if len(a.List) != len(b.List) {
			return false
		}
		for i, x := range a.List {
			if !sameReviewValue(x, b.List[i]) {
				return false
			}
		}
	default:
		return sameReviewScalar(a, b)
	}
	return true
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
func resourceReviewJSON(value resourcev2.Value, indent bool) string {
	compact := appendResourceReviewJSON(nil, value)
	if indent {
		var formatted bytes.Buffer
		if json.Indent(&formatted, compact, "", "  ") == nil {
			return safeReviewText(formatted.String())
		}
	}
	return safeReviewText(string(compact))
}

func appendResourceReviewJSON(out []byte, v resourcev2.Value) []byte {
	quote := func(text string) { encoded, _ := json.Marshal(text); out = append(out, encoded...) }
	switch v.Kind {
	case "map":
		out = append(out, '{')
		for i, key := range slices.Sorted(maps.Keys(v.Map)) {
			if i != 0 {
				out = append(out, ',')
			}
			quote(key)
			out = appendResourceReviewJSON(append(out, ':'), v.Map[key])
		}
		return append(out, '}')
	case "list":
		out = append(out, '[')
		for i, item := range v.List {
			if i != 0 {
				out = append(out, ',')
			}
			out = appendResourceReviewJSON(out, item)
		}
		return append(out, ']')
	case "null":
		return append(out, "null"...)
	case "bool":
		return strconv.AppendBool(out, v.Bool)
	case "int64":
		return append(out, v.Int...)
	case "uint64":
		return append(out, v.Uint...)
	case "double":
		return strconv.AppendFloat(out, v.Double, 'g', -1, 64)
	case "timestamp":
		quote(v.Timestamp)
	default: // string, the only remaining validated value kind
		quote(v.String)
	}
	return out
}

// Explicitly show bidi controls instead of letting manifest data reorder review labels.
var reviewTextReplacer = strings.NewReplacer(
	"\u061c", `\u061c`, "\u200e", `\u200e`, "\u200f", `\u200f`,
	"\u202a", `\u202a`, "\u202b", `\u202b`, "\u202c", `\u202c`, "\u202d", `\u202d`, "\u202e", `\u202e`,
	"\u2066", `\u2066`, "\u2067", `\u2067`, "\u2068", `\u2068`, "\u2069", `\u2069`,
)

func safeReviewText(text string) string { return reviewTextReplacer.Replace(text) }
