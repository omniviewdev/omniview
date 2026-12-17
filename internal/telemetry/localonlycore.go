package telemetry

import (
	"go.uber.org/zap/zapcore"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// localOnlyCore drops the fields whose key is local (telemetryutil.LocalOnlyLogKey):
// a raw connection id, the text of an error, a crashed plugin's last lines. It wraps
// the core that ships logs, so those fields stay in the local log file at every level,
// the shipping level "debug" included. Only top-level field keys are read: a value
// nested in an object keeps its key.
type localOnlyCore struct {
	zapcore.Core
}

func newLocalOnlyCore(core zapcore.Core) zapcore.Core {
	return &localOnlyCore{Core: core}
}

func (c *localOnlyCore) With(fields []zapcore.Field) zapcore.Core {
	return &localOnlyCore{Core: c.Core.With(dropLocalOnly(fields))}
}

// Check registers this core, so that Write can drop the fields first. It is meant to wrap
// a leaf core (the OTel bridge), whose Check decides on the level alone.
func (c *localOnlyCore) Check(ent zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if c.Enabled(ent.Level) {
		return ce.AddCore(ent, c)
	}
	return ce
}

func (c *localOnlyCore) Write(ent zapcore.Entry, fields []zapcore.Field) error {
	return c.Core.Write(ent, dropLocalOnly(fields))
}

// dropLocalOnly returns fields without the local ones. The caller's slice is never
// modified: zap hands the same one to every core of a tee.
func dropLocalOnly(fields []zapcore.Field) []zapcore.Field {
	for i := range fields {
		if !telemetryutil.LocalOnlyLogKey(fields[i].Key) {
			continue
		}
		kept := make([]zapcore.Field, 0, len(fields)-1)
		kept = append(kept, fields[:i]...)
		for _, f := range fields[i+1:] {
			if !telemetryutil.LocalOnlyLogKey(f.Key) {
				kept = append(kept, f)
			}
		}
		return kept
	}
	return fields
}
