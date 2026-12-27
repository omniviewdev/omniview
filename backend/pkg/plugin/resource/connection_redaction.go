package resource

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/knownnames"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// connectionRedaction keeps, in each plugin's store, what a diagnostics bundle hides of its connections (knownnames).
type connectionRedaction struct {
	mu sync.Mutex
	// words is what each plugin has been seen to call its types.
	words map[string][]string
}

// keepKnownNames adds what a plugin's connections are known by, as it just listed them, to what is kept of them. A file
// that cannot be written leaves a bundle without the new names, and is logged.
func (c *controller) keepKnownNames(ctx context.Context, pluginID string, listed []types.Connection) {
	c.redaction.mu.Lock()
	defer c.redaction.mu.Unlock()
	c.keepKnown(ctx, pluginID, func(old knownnames.File) (knownnames.File, bool) {
		return knownnames.Merge(old, listed, time.Now())
	})
}

// keepKnownWords keeps what a catalog of the plugin calls its types: a connection that is named so is hidden only as the
// value of a connection. Only the type's own name counts, never its group, which can be a company's.
func (c *controller) keepKnownWords(ctx context.Context, pluginID string, catalog resourcev2.Catalog) {
	words := make([]string, 0, len(catalog.Types))
	for i := range catalog.Types {
		typ := catalog.Types[i].Type
		words = append(words, catalog.Types[i].DisplayName, typ[strings.LastIndexAny(typ, ":./")+1:])
	}

	c.redaction.mu.Lock()
	defer c.redaction.mu.Unlock()
	// Connections can list different types: the words of all of them are remembered, and the file is read for new ones.
	seen := c.redaction.words[pluginID]
	all := slices.Concat(seen, words)
	slices.Sort(all)
	all = slices.Compact(all)
	if len(all) == len(seen) {
		return
	}
	if c.redaction.words == nil {
		c.redaction.words = map[string][]string{}
	}
	c.redaction.words[pluginID] = all
	c.keepKnown(ctx, pluginID, func(old knownnames.File) (knownnames.File, bool) {
		return knownnames.MergeWords(old, words)
	})
}

// keepKnown changes the plugin's file by merge. redaction.mu is held.
func (c *controller) keepKnown(ctx context.Context, pluginID string, merge func(knownnames.File) (knownnames.File, bool)) {
	if err := c.writeKnown(pluginID, merge); err != nil {
		c.logger.Warnw(ctx, "connection names for redaction not kept", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
}

func (c *controller) writeKnown(pluginID string, merge func(knownnames.File) (knownnames.File, bool)) error {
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
	next, changed := merge(old)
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
