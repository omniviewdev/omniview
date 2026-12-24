//go:build latencycapture

package telemetry

import (
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// NewLatencyCapture retains fast roots and remote children alike. Otherwise
// head sampling and slow promotion bias the control and delayed runs differently.
func NewLatencyCapture(dir, logs string) *Service {
	s := New(Config{UserLevel: privacy.LevelLocal}, "capture", "", "", true, logs)
	s.SetHubDir(dir)
	s.hubs.storeRate = 1000
	s.hubs.keep.Slow = time.Nanosecond
	return s
}
