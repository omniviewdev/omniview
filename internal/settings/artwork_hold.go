package categories

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"sync/atomic"
)

// ArtworkHold keeps chart icons from being downloaded while nobody knows what the person chose: the settings, or this one,
// could not be read. The icons that are on this computer are shown. It holds across restarts, by a file, because the next
// start finds good settings that say nothing. It ends when the person chooses.
type ArtworkHold struct {
	file   string
	chosen func() bool
	held   atomic.Bool
}

// SavedValues are the values of a category as they are saved, and nothing that is a default.
type SavedValues interface {
	LoadCategory(id string) (map[string]any, error)
	Replaced() bool
}

// HoldArtwork reads the hold at file and begins one when saved cannot be read; have says whether there is a store at all,
// and rejected names the settings whose saved value is not one.
func HoldArtwork(file string, have bool, saved SavedValues, rejected []string) (*ArtworkHold, error) {
	hold := &ArtworkHold{file: file, held: atomic.Bool{}, chosen: func() bool {
		if !have {
			return false
		}
		values, err := saved.LoadCategory(ResourceVisuals.ID)
		_, set := values[settingRemoteArtwork].(bool)
		return err == nil && set
	}}
	if !have || slices.Contains(rejected, ResourceVisualsRemoteArtwork) || (saved.Replaced() && !hold.chosen()) {
		hold.held.Store(true)
		return hold, os.WriteFile(file, nil, 0o600)
	}
	if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
		return hold, nil
	}
	hold.held.Store(true)
	hold.Release()
	return hold, nil
}

// Held reports whether nothing may be downloaded.
func (h *ArtworkHold) Held() bool { return h != nil && h.held.Load() }

// Release ends the hold when a choice of the person is saved, and reports whether it did.
func (h *ArtworkHold) Release() bool {
	if !h.Held() || !h.chosen() {
		return false
	}
	_ = os.Remove(h.file) // the saved choice counts at the next start in any case
	h.held.Store(false)
	return true
}
