package signals

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// admitPreview holds the frames of a preview, which have passed the SDK's checks, to what was asked, as [Admit] holds a read's: the kind of the window, the plugin and the
// datasource that were asked, the window's span and rows, the host's clock, and the host's words for a frame of no data. A preview has a recipe and no descriptor, so no
// signal and no unit is checked. A frame that fails is replaced by one of no data.
func admitPreview(key access.Key, request *signals.PreviewRequest, response *signals.QueryResponse, now time.Time) *signals.QueryResponse {
	out := &signals.QueryResponse{Frames: make([]signals.Frame, 0, len(response.Frames)), NextCursor: ""}
	points, rows := 0, 0
	for i := range response.Frames {
		frame := &response.Frames[i]
		kind := frame.Meta.Kind
		var message string
		switch {
		case !previewKind(request.Window, kind):
			message = refusedKind
			kind = previewFallback(request.Window)
		case !previewSource(key, request.Datasource, frame):
			message = refusedSource
		case kind == signals.KindSeries && frame.Meta.Status == signals.StatusOK && !inRange(frame, request.Window.Range):
			message = refusedWindow
		case kind == signals.KindSeries:
			if points += frame.Rows; points > signals.MaxPoints {
				message = refusedPoints
			}
		case kind == signals.KindLogs || kind == signals.KindEvents:
			if rows += frame.Rows; rows > request.Window.Rows.Limit {
				message = refusedResponseRows
			}
		}
		admitted, clamped := clampClock(frame, now.UnixMicro())
		switch {
		case message != "":
		case admitted.Meta.Status != signals.StatusOK:
			admitted.Meta.Message = frameSentence(admitted.Meta.Status)
		case kind == signals.KindNumeric:
			markStale(&admitted, request.Window.Current, clamped)
		}
		if message == "" && clamped && admitted.Validate(nil) != nil {
			message = refusedClock
		}
		if message != "" {
			admitted = signals.NoData(kind, signals.StatusFailed, message)
		}
		out.Frames = append(out.Frames, admitted)
	}
	return out
}

func previewKind(window signals.ReadWindow, kind signals.Kind) bool {
	switch {
	case window.Current != nil:
		return kind == signals.KindNumeric
	case window.Range != nil:
		return kind == signals.KindSeries
	}
	return kind == signals.KindLogs || kind == signals.KindEvents
}

func previewFallback(window signals.ReadWindow) signals.Kind {
	switch {
	case window.Current != nil:
		return signals.KindNumeric
	case window.Range != nil:
		return signals.KindSeries
	}
	return signals.KindLogs
}

// previewSource reports whether a frame says it is of the provider and the datasource that were asked. A frame of no data may say no source.
func previewSource(key access.Key, datasource string, frame *signals.Frame) bool {
	source := frame.Meta.Source
	var none signals.Source
	if frame.Meta.Status != signals.StatusOK && source == none {
		return true
	}
	return source.PluginID == key.Plugin && source.ConnectionID == key.Connection && source.DatasourceUID == datasource
}
