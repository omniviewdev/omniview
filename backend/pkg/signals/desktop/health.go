package desktop

import (
	"context"
	"time"
)

// healthTopic says that SourceHealth answers something else now. Every window and socket is sent every event, so it
// carries nothing: a window that hears it asks SourceHealth, which decides what that window may be told.
const healthTopic = "signals/health"

// SourceHealthAnswer is what the host has heard of the sources.
type SourceHealthAnswer struct {
	Sources []SourceHealth `json:"sources"`
}

// SourceHealth is what the host has heard of one source.
type SourceHealth struct {
	PluginID   string `json:"pluginId"`
	Connection string `json:"connection"`
	// ProviderID tells apart the sources of a connection that have no datasource, and is empty for a datasource.
	ProviderID string `json:"providerId"`
	Datasource string `json:"datasource"`
	// LastGood and Since are in microseconds since the Unix epoch, and 0 for never and for no failure.
	LastGood   int64             `json:"lastGood"`
	Since      int64             `json:"since"`
	Class      string            `json:"class"`
	Failures   int               `json:"failures"`
	Stopped    []SavedConnection `json:"stopped"`
	StoppedCut bool              `json:"stoppedCut"`
	// UnansweredSince is in microseconds, and 0 while the source has not given answers of failed rows alone.
	UnansweredSince int64 `json:"unansweredSince"`
	Unanswered      int   `json:"unanswered"`
}

// SourceHealth answers what was last heard of each source that the window may read. It reads no source.
func (s *Service) SourceHealth(ctx context.Context) (*SourceHealthAnswer, error) {
	caller, err := s.window(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.config.Hub.SourceHealth(caller)
	if err != nil {
		return nil, appError(err)
	}
	out := &SourceHealthAnswer{Sources: make([]SourceHealth, 0, len(all))}
	for _, one := range all {
		stopped := make([]SavedConnection, 0, len(one.Stopped))
		for _, key := range one.Stopped {
			stopped = append(stopped, SavedConnection{PluginID: key.Plugin, Connection: key.Connection})
		}
		out.Sources = append(out.Sources, SourceHealth{
			PluginID: one.Source.Provider.Plugin, Connection: one.Source.Provider.Connection,
			ProviderID: one.Source.ProviderID, Datasource: one.Source.Datasource,
			LastGood: microseconds(one.LastGood), Since: microseconds(one.Since), Class: string(one.Class), Failures: one.Failures,
			Stopped: stopped, StoppedCut: one.StoppedCut, UnansweredSince: microseconds(one.UnansweredSince), Unanswered: one.Unanswered,
		})
	}
	return out, nil
}

// microseconds is an instant as a window is told it, and 0 for none.
func microseconds(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixMicro()
}
