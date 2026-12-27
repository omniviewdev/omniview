package desktop

import (
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// CatalogAnswer is what can be read for one subject.
type CatalogAnswer struct {
	Signals  []Signal  `json:"signals"`
	Failures []Failure `json:"failures"`
	// Fills are the kinds that a further source could answer for the connection ([hub.Catalog.Fills]); none for one subject.
	Fills []string `json:"fills"`
}

// Signal is one signal of a subject: the claim that reads of it use, and the other claims on its id.
type Signal struct {
	ID string `json:"id"`
	Claim

	Alternatives []Claim `json:"alternatives"`
	// AlternativesCut says that there are more claims than the alternatives list.
	AlternativesCut bool `json:"alternativesCut"`
}

// Claim is what one source says it can answer for a signal. It holds no recipe.
type Claim struct {
	Kind          string `json:"kind"`
	Unit          string `json:"unit"`
	Display       string `json:"display"`
	Stream        bool   `json:"stream"`
	MinIntervalMs int64  `json:"minIntervalMs"`
	Source        Source `json:"source"`
	Provider      Route  `json:"provider"`
	Status        string `json:"status"`
	Message       string `json:"message"`
	// Inputs are the names of the values that a person supplies for the source to read the signal.
	Inputs []string `json:"inputs"`
	// By is the plugin whose definition the claim is, where it is one that is lent the subject's type.
	By string `json:"by,omitempty"`
	// Dimensions and Options are what a logs signal can be grouped by and asked with.
	Dimensions []Dimension `json:"dimensions"`
	Options    []Option    `json:"options"`
}

// Dimension is a label of the sources of a logs signal that a view may group by.
type Dimension struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Option is something a read of a logs signal can be asked for.
type Option struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// Source is where the data of a signal comes from, with the member names of a frame's source.
type Source struct {
	PluginID       string `json:"pluginId"`
	ConnectionID   string `json:"connectionId"`
	ProviderID     string `json:"providerId"`
	DatasourceUID  string `json:"datasourceUid"`
	DatasourceKind string `json:"datasourceKind"`
	Native         bool   `json:"native"`
}

// Route is the plugin and connection of a provider.
type Route struct {
	PluginID     string `json:"pluginId"`
	ConnectionID string `json:"connectionId"`
}

// Failure is a source that could not describe itself.
type Failure struct {
	Provider Route  `json:"provider"`
	Class    string `json:"class"`
	Message  string `json:"message"`
}

// QueryAnswer holds frames as [signals.Frame.AppendJSON] writes them.
type QueryAnswer struct {
	Frames []json.RawMessage `json:"frames"`
	NoData []NoData          `json:"noData"`
}

// NoData names the subject and the signal of the request, by position, that a frame of no data answers.
type NoData struct {
	Frame   int `json:"frame"`
	Subject int `json:"subject"`
	Signal  int `json:"signal"`
}

// ReadAnswer is a [QueryAnswer] of a headless read, with its summaries, its next page and what was cut.
type ReadAnswer struct {
	QueryAnswer

	Summaries  []Summary  `json:"summaries"`
	NextCursor string     `json:"nextCursor"`
	Truncated  Truncation `json:"truncated"`
}

// Truncation says whether a bound cut what an answer holds, and which.
type Truncation struct {
	Truncated bool     `json:"truncated"`
	Causes    []string `json:"causes"`
}

// Summary describes one series. Header is a frame with no rows and no fields, whose meta is the series': its source,
// its subject, its window and its truncation.
type Summary struct {
	Header json.RawMessage `json:"header"`
	Signal string          `json:"signal"`
	Unit   string          `json:"unit"`
	Labels [][]string      `json:"labels"`
	Rows   int             `json:"rows"`
	Gaps   int             `json:"gaps"`
	Min    float64         `json:"min"`
	Max    float64         `json:"max"`
	Mean   float64         `json:"mean"`
	Last   float64         `json:"last"`
	LastAt int64           `json:"lastAt"`
}

func catalogAnswer(catalog hub.Catalog) *CatalogAnswer {
	out := &CatalogAnswer{
		Signals:  make([]Signal, 0, len(catalog.Descriptors)),
		Failures: make([]Failure, 0, len(catalog.Failures)),
		Fills:    make([]string, 0, len(catalog.Fills)),
	}
	for _, kind := range catalog.Fills {
		out.Fills = append(out.Fills, string(kind))
	}
	for _, choice := range catalog.Descriptors {
		signal := Signal{
			ID: choice.Selected.Descriptor.ID, Claim: claimOf(choice.Selected),
			Alternatives: make([]Claim, 0, len(choice.Alternatives)), AlternativesCut: choice.Cut,
		}
		for _, alternative := range choice.Alternatives {
			signal.Alternatives = append(signal.Alternatives, claimOf(alternative))
		}
		out.Signals = append(out.Signals, signal)
	}
	for _, failure := range catalog.Failures {
		out.Failures = append(out.Failures, Failure{
			Provider: routeOf(failure.Provider), Class: string(failure.Class), Message: failure.Message,
		})
	}
	return out
}

// claimOf copies the members that a window is told, and no other: a descriptor also holds the recipe of its owner.
func claimOf(claim hub.Claim) Claim {
	d := &claim.Descriptor
	dimensions := make([]Dimension, len(d.Dimensions))
	for i, dimension := range d.Dimensions {
		dimensions[i] = Dimension{Key: dimension.Key, Label: dimension.Label}
	}
	options := make([]Option, len(d.Options))
	for i, option := range d.Options {
		options[i] = Option{Kind: string(option.Kind), Label: option.Label}
	}
	return Claim{
		Inputs: append([]string{}, claim.Inputs...), By: claim.By, Dimensions: dimensions, Options: options,
		Kind: string(d.Kind), Unit: string(d.Unit), Display: d.Display, Stream: d.Stream,
		MinIntervalMs: d.MinInterval.Milliseconds(),
		Source: Source{
			PluginID: d.Source.PluginID, ConnectionID: d.Source.ConnectionID, ProviderID: d.Source.ProviderID,
			DatasourceUID: d.Source.DatasourceUID, DatasourceKind: d.Source.DatasourceKind, Native: d.Source.Native,
		},
		Provider: routeOf(claim.Provider), Status: string(claim.Status), Message: claim.Message,
	}
}

func routeOf(key access.Key) Route {
	return Route{PluginID: key.Plugin, ConnectionID: key.Connection}
}

func queryAnswer(answer hub.Answer) (QueryAnswer, error) {
	out := QueryAnswer{
		Frames: make([]json.RawMessage, 0, len(answer.Frames)),
		NoData: nil,
	}
	for i := range answer.Frames {
		encoded, err := encodeFrame(&answer.Frames[i])
		if err != nil {
			return QueryAnswer{}, err
		}
		out.Frames = append(out.Frames, encoded)
	}
	out.NoData = noDataOf(answer.NoData)
	return out, nil
}

// noDataOf names the frames of no data of an answer as a window is told them.
func noDataOf(missing []hub.NoData) []NoData {
	out := make([]NoData, 0, len(missing))
	for _, one := range missing {
		out = append(out, NoData(one))
	}
	return out
}

// encodeFrame writes a frame once. The hub admitted it, so a failure here is the host's and is told as failed.
func encodeFrame(frame *signals.Frame) (json.RawMessage, error) {
	encoded, err := frame.AppendJSON(nil)
	if err != nil {
		return nil, classError(hub.ClassFailed)
	}
	return encoded, nil
}

func readAnswer(answer hub.ReadAnswer) (*ReadAnswer, error) {
	frames, err := queryAnswer(answer.Answer)
	if err != nil {
		return nil, err
	}
	out := &ReadAnswer{
		QueryAnswer: frames,
		Summaries:   make([]Summary, 0, len(answer.Summaries)),
		NextCursor:  answer.NextCursor,
		Truncated:   Truncation{Truncated: answer.Truncated.Truncated, Causes: make([]string, 0, len(answer.Truncated.Causes))},
	}
	for _, cause := range answer.Truncated.Causes {
		out.Truncated.Causes = append(out.Truncated.Causes, string(cause))
	}
	for i := range answer.Summaries {
		summary := &answer.Summaries[i]
		header := signals.Frame{Meta: summary.Meta, Rows: 0, Fields: nil}
		encoded, encodeErr := encodeFrame(&header)
		if encodeErr != nil {
			return nil, encodeErr
		}
		labels := make([][]string, 0, len(summary.Labels))
		for _, label := range summary.Labels {
			labels = append(labels, []string{label.Key, label.Value})
		}
		out.Summaries = append(out.Summaries, Summary{
			Header: encoded, Signal: summary.Signal, Unit: summary.Unit, Labels: labels,
			Rows: summary.Rows, Gaps: summary.Gaps,
			Min: summary.Min, Max: summary.Max, Mean: summary.Mean, Last: summary.Last, LastAt: summary.LastAt,
		})
	}
	return out, nil
}
