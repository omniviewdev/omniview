package signals

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// A table number is never used again, so a session that has used them all takes no new entry. No test sends four thousand million: it starts near the end.
func TestASessionsTableNumbersDoNotWrap(t *testing.T) {
	for name, at := range map[string]signals.Stream{
		"subjects": {Seq: 1, FirstSubject: math.MaxUint32, FirstSource: 0},
		"sources":  {Seq: 1, FirstSubject: 0, FirstSource: math.MaxUint32},
	} {
		t.Run(name, func(t *testing.T) {
			origin := key(hubtest.Alpha, "c1")
			desc := signals.Descriptor{ID: "app.logs", Kind: signals.KindLogs, Source: hubtest.Source(hubtest.Alpha)}
			admission := newStreamAdmission(&desc, hubtest.Alpha, origin, origin)
			admission.subjects, admission.sources = at.FirstSubject, at.FirstSource
			subject := hubtest.Subject(hubtest.Alpha, "c1", "things", "a")
			frame := hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), at, subject, "s", "line")

			_, ok := admission.admit(&frame, time.Now())

			require.False(t, ok)
		})
	}
}
