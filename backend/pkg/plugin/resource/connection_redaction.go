package resource

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/knownnames"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// connectionRedaction keeps, in each plugin's store, what a diagnostics bundle hides of its connections (knownnames).
type connectionRedaction struct{ mu sync.Mutex }

// keepKnownNames adds what a plugin's connections are known by, as it just listed them, to what is kept of them. A file
// that cannot be written leaves a bundle without the new names, and is logged.
func (c *controller) keepKnownNames(ctx context.Context, pluginID string, listed []types.Connection) {
	c.redaction.mu.Lock()
	defer c.redaction.mu.Unlock()
	if err := c.writeKnownNames(pluginID, listed); err != nil {
		c.logger.Warnw(ctx, "connection names for redaction not kept", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
}

func (c *controller) writeKnownNames(pluginID string, listed []types.Connection) error {
	root, err := c.pluginStoreFn(pluginID)
	if err != nil {
		return err
	}
	var old knownnames.File
	file, err := root.OpenFile(knownnames.FileName, os.O_RDONLY, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		data, readErr := io.ReadAll(io.LimitReader(file, knownnames.MaxBytes))
		if err = errors.Join(readErr, file.Close()); err != nil {
			return err
		}
		// A file that cannot be read is written anew.
		if json.Unmarshal(data, &old) != nil {
			logging.Default().Debugw(context.Background(), "connection names for redaction were damaged", "pluginID", pluginID)
		}
	}
	next, changed := knownnames.Merge(old, listed, time.Now())
	if !changed {
		return nil
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	_, err = writeStoreFile(root, knownnames.FileName, data)
	return err
}
