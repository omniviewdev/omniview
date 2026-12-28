package problemsource

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

// Snoozed says whether a person has put a finding away at now, by itself or with its cause.
func Snoozed(registry *problems.Registry, pluginID, connection, finding string, now time.Time) bool {
	source := problems.Source{Name: Name, Plugin: pluginID, Connection: connection, Window: ""}
	until, held := registry.SnoozeOf(source, FindingKey+finding)
	// The zero time is a snooze that ends when the record says something else.
	return held && (until.IsZero() || until.After(now))
}
