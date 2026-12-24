package logsv2

import (
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// The values the service answers (see the package comment for what each is) and the requests it decodes. The answers are values with JSON tags so that Wails binds them as types; the requests are strings of JSON
// decoded strictly into the structs below, which are not bound.

// Dimension is a label key the window may group and filter by.
type Dimension struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Option is an option of the logs of a resource kind: its kind is "since", "previous", "tail" or "unknown".
type Option struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// Resource is what a plugin supports for one resource kind.
type Resource struct {
	Resource     string      `json:"resource"`
	Dimensions   []Dimension `json:"dimensions"`
	LimitCeiling int32       `json:"limit_ceiling"`
	Options      []Option    `json:"options"`
}

// OriginInfo names the resource a session shows logs for.
type OriginInfo struct {
	ResourceKey string `json:"resource_key"`
	ResourceID  string `json:"resource_id"`
}

// SessionOptions are the options of a session, which are fixed for its life.
type SessionOptions struct {
	Follow     bool       `json:"follow"`
	TailBudget int64      `json:"tail_budget"`
	SinceTime  *time.Time `json:"since_time,omitempty"`
	Previous   bool       `json:"previous"`
}

// Session is a snapshot of a session.
type Session struct {
	ID            string         `json:"id"`
	PluginID      string         `json:"plugin_id"`
	ConnectionID  string         `json:"connection_id"`
	Origins       []OriginInfo   `json:"origins"`
	Options       SessionOptions `json:"options"`
	Status        string         `json:"status"`
	EndCause      string         `json:"end_cause,omitempty"`
	EndMessage    string         `json:"end_message,omitempty"`
	Summary       Summary        `json:"summary"`
	Sources       []SourceInfo   `json:"sources"`
	ReplayMarkers bool           `json:"replay_markers"`
	CreatedAt     time.Time      `json:"created_at"`
}

// SelectionResult is what UpdateSelection applied.
type SelectionResult struct {
	Revision uint64 `json:"revision"`
	Limit    int32  `json:"limit"`
}

// FacetValue is one value of a dimension and how many sources have it, when the plugin knows.
type FacetValue struct {
	Value string `json:"value"`
	Count *int   `json:"count,omitempty"`
}

// Facet lists the values of one dimension among the sources that match every filter but its own.
type Facet struct {
	Key    string       `json:"key"`
	Values []FacetValue `json:"values"`
	More   bool         `json:"more"`
}

// SourcePage is a page of the catalog of a session.
type SourcePage struct {
	Sources  []SourceInfo `json:"sources"`
	Next     string       `json:"next"`
	Revision uint64       `json:"revision"`
	Total    *int         `json:"total,omitempty"`
	Matching *int         `json:"matching,omitempty"`
	Facets   []Facet      `json:"facets,omitempty"`
}

// FacetValuePage is a page of the values of one dimension.
type FacetValuePage struct {
	Values []FacetValue `json:"values"`
	Next   string       `json:"next"`
}

func resourcesOf(infos []sdklogs.ResourceInfo) []Resource {
	out := make([]Resource, 0, len(infos))
	for i := range infos {
		info := &infos[i]
		resource := Resource{
			Resource: info.Resource, Dimensions: make([]Dimension, 0, len(info.Dimensions)),
			LimitCeiling: info.LimitCeiling, Options: make([]Option, 0, len(info.Options)),
		}
		for _, d := range info.Dimensions {
			resource.Dimensions = append(resource.Dimensions, Dimension{Key: d.Key, Label: d.Label})
		}
		for _, o := range info.Options {
			resource.Options = append(resource.Options, Option{Kind: optionKindName(o.Kind), Label: o.Label})
		}
		out = append(out, resource)
	}
	return out
}

func optionKindName(k sdklogs.OptionKind) string {
	switch k {
	case sdklogs.OptionSince:
		return "since"
	case sdklogs.OptionPrevious:
		return "previous"
	case sdklogs.OptionTail:
		return "tail"
	}
	return nameUnknown
}

func sourcesOf(infos []sdklogs.SourceInfo) []SourceInfo {
	out := make([]SourceInfo, 0, len(infos))
	for i := range infos {
		out = append(out, sourceInfoOf(&infos[i]))
	}
	return out
}

func statusName(s sdklogs.SessionStatus) string {
	switch s {
	case sdklogs.SessionInitializing:
		return "initializing"
	case sdklogs.SessionActive:
		return "active"
	case sdklogs.SessionEnded:
		return nameEnded
	}
	return nameUnknown
}

// sessionOf is a snapshot as the window receives it, with the plugin and connection the controller knows it by.
func sessionOf(s *sdklogs.Session, pluginID, connectionID string) *Session {
	origins := make([]OriginInfo, 0, len(s.Origins))
	for _, o := range s.Origins {
		origins = append(origins, OriginInfo{ResourceKey: o.ResourceKey, ResourceID: o.ResourceID})
	}
	session := &Session{
		ID: s.ID, PluginID: pluginID, ConnectionID: connectionID, Origins: origins,
		Options: SessionOptions{
			Follow: s.Options.Follow, TailBudget: s.Options.TailBudget, SinceTime: s.Options.SinceTime, Previous: s.Options.Previous,
		},
		Status: statusName(s.Status), EndCause: "", EndMessage: s.EndMessage, Summary: summaryOf(&s.Summary),
		Sources: sourcesOf(s.Sources), ReplayMarkers: s.ReplayMarkers, CreatedAt: s.CreatedAt,
	}
	if s.EndCause != 0 {
		session.EndCause = causeName(s.EndCause)
	}
	return session
}

func facetValuesOf(values []sdklogs.FacetValue) []FacetValue {
	out := make([]FacetValue, 0, len(values))
	for _, v := range values {
		out = append(out, FacetValue{Value: v.Value, Count: v.Count})
	}
	return out
}

func sourcePageOf(p *sdklogs.SourcePage) *SourcePage {
	page := &SourcePage{
		Sources: sourcesOf(p.Sources), Next: p.Next, Revision: p.Revision, Total: p.Total, Matching: p.Matching, Facets: nil,
	}
	for _, f := range p.Facets {
		page.Facets = append(page.Facets, Facet{Key: f.Key, Values: facetValuesOf(f.Values), More: f.More})
	}
	return page
}

// The requests. Every member is optional unless the contract says otherwise; one that is absent is the zero of its type.

type filterRequest struct {
	Key    string   `json:"key"`
	Values []string `json:"values"`
	Not    bool     `json:"not"`
}

type ruleRequest struct {
	DefaultsOnly bool            `json:"defaults_only"`
	Text         string          `json:"text"`
	Where        []filterRequest `json:"where"`
}

type selectionRequest struct {
	Rules   []ruleRequest `json:"rules"`
	Include []SourceRef   `json:"include"`
	Exclude []SourceRef   `json:"exclude"`
}

type originRequest struct {
	ResourceKey  string                        `json:"resource_key"`
	ResourceID   string                        `json:"resource_id"`
	ResourceData *resourcev2.Value             `json:"resource_data"`
	Reference    *resourcev2.ResourceReference `json:"reference"`
	Route        *resourcev2.AccessRoute       `json:"route"`
}

type optionsRequest struct {
	Follow     bool       `json:"follow"`
	TailBudget int64      `json:"tail_budget"`
	SinceTime  *time.Time `json:"since_time"`
	Previous   bool       `json:"previous"`
}

type createRequest struct {
	SessionID string           `json:"session_id"`
	Origins   []originRequest  `json:"origins"`
	Selection selectionRequest `json:"selection"`
	Limit     int32            `json:"limit"`
	Options   optionsRequest   `json:"options"`
}

type updateSelectionRequest struct {
	Selection selectionRequest `json:"selection"`
	Limit     int32            `json:"limit"`
}

type listSourcesRequest struct {
	Text   string          `json:"text"`
	Where  []filterRequest `json:"where"`
	States []string        `json:"states"`
	Cursor string          `json:"cursor"`
	Limit  int             `json:"limit"`
}

type facetValuesRequest struct {
	Key    string `json:"key"`
	Text   string `json:"text"`
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
}

func filtersOf(filters []filterRequest) []sdklogs.DimensionFilter {
	if len(filters) == 0 {
		return nil
	}
	out := make([]sdklogs.DimensionFilter, len(filters))
	for i, f := range filters {
		out[i] = sdklogs.DimensionFilter{Key: f.Key, Values: f.Values, Not: f.Not}
	}
	return out
}

func refsOf(refs []SourceRef) []sdklogs.SourceRef {
	if len(refs) == 0 {
		return nil
	}
	out := make([]sdklogs.SourceRef, len(refs))
	for i, r := range refs {
		out[i] = sdklogs.SourceRef{Origin: r.Origin, ID: r.ID}
	}
	return out
}

func (s selectionRequest) selection() sdklogs.SourceSelection {
	selection := sdklogs.SourceSelection{Rules: nil, Include: refsOf(s.Include), Exclude: refsOf(s.Exclude)}
	for _, r := range s.Rules {
		selection.Rules = append(selection.Rules, sdklogs.SourceRule{DefaultsOnly: r.DefaultsOnly, Text: r.Text, Where: filtersOf(r.Where)})
	}
	return selection
}

// options is what the window asked for. The replay markers are not the window's to ask for: the controller asks for them.
func (r createRequest) options() sdklogs.CreateSessionOptions {
	var origins []sdklogs.SourceOrigin
	for _, o := range r.Origins {
		origins = append(origins, sdklogs.SourceOrigin{
			ResourceKey: o.ResourceKey, ResourceID: o.ResourceID, ResourceData: o.ResourceData, Reference: o.Reference, Route: o.Route,
		})
	}
	return sdklogs.CreateSessionOptions{
		SessionID: r.SessionID,
		Origins:   origins,
		Selection: r.Selection.selection(),
		Limit:     r.Limit,
		Options: sdklogs.LogSessionOptions{
			Follow: r.Options.Follow, TailBudget: r.Options.TailBudget, SinceTime: r.Options.SinceTime, Previous: r.Options.Previous,
			ReplayMarkers: false,
		},
	}
}

// sourceStateOf is the state a window names in a filter of the catalog, or false for a name that is none.
func sourceStateOf(name string) (sdklogs.SourceState, bool) {
	switch name {
	case "available":
		return sdklogs.StateAvailable, true
	case "waiting":
		return sdklogs.StateWaiting, true
	case "pending":
		return sdklogs.StatePending, true
	case "connecting":
		return sdklogs.StateConnecting, true
	case "streaming":
		return sdklogs.StateStreaming, true
	case "reconnecting":
		return sdklogs.StateReconnecting, true
	case nameEnded:
		return sdklogs.StateEnded, true
	case "failed":
		return sdklogs.StateFailed, true
	case "removed":
		return sdklogs.StateRemoved, true
	}
	return 0, false
}

// request is the request of a page of the catalog; it fails with INVALID_REQUEST for a state that is none.
func (r listSourcesRequest) request() (sdklogs.ListSourcesRequest, error) {
	req := sdklogs.ListSourcesRequest{Text: r.Text, Where: filtersOf(r.Where), States: nil, Cursor: r.Cursor, Limit: r.Limit}
	for _, name := range r.States {
		state, ok := sourceStateOf(name)
		if !ok {
			return sdklogs.ListSourcesRequest{}, resourcev2.NewError("INVALID_REQUEST", "Unknown source state.")
		}
		req.States = append(req.States, state)
	}
	return req, nil
}
