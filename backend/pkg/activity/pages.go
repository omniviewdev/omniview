package activity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

const (
	// pagesFile is beside the history and not in it, as runsFile is.
	pagesFile         = "activity-notices.json"
	pagesFileVersion  = 1
	maxPagesFileBytes = 1 << 20

	// ViaHost is the way of what the host itself told.
	ViaHost    = "host"
	viaProcess = "process"
	viaPage    = "page"
)

type savedPages struct {
	Version uint32            `json:"version"`
	Pages   map[string]string `json:"pages"`
}

// viaOf is which way a record came. Only the host's own way makes it the host's: a page names no plugin that is proven.
func viaOf(v *storedRecord) string {
	switch {
	case uiOwned(v.Owner):
		return viaPage
	case strings.HasPrefix(v.Owner, "plugin:"):
		return viaProcess
	default:
		return ViaHost
	}
}

// pageOf takes the plugin that a page says it is of out of what it tells: the source of a record is proven, and this is not.
func pageOf(owner string, spec sdk.Spec) (string, sdk.Spec, error) {
	if !uiOwned(owner) || spec.Source == nil || spec.Source.PluginID == "" {
		return "", spec, nil
	}
	page := spec.Source.PluginID
	if !persistedOwnerToken(page) {
		return "", spec, errors.New("invalid plugin of a page")
	}
	bare := *spec.Source
	bare.PluginID = ""
	spec.Source = &bare
	return page, spec, nil
}

func (s *Service) holdPageLocked(id, page string) {
	if page != "" {
		s.pages[id] = page
		s.newPages = true
		s.armRunsLocked()
	}
}

func (s *Service) dropPageLocked(id string) {
	if _, ok := s.pages[id]; ok {
		delete(s.pages, id)
		s.newPages = true
	}
}

// writePages writes what changed, in the one order that runsWrite keeps.
func (s *Service) writePages() {
	s.mu.Lock()
	changed, root := s.newPages, s.root
	saved := savedPages{Version: pagesFileVersion, Pages: maps.Clone(s.pages)}
	s.newPages = false
	s.mu.Unlock()
	if !changed {
		return
	}
	data, err := json.Marshal(saved)
	if err == nil {
		err = replaceFile(root, pagesFile, data)
	}
	if err != nil {
		slog.Warn("The plugins of messages could not be written; they will be tried again", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
		s.mu.Lock()
		s.newPages = true
		s.armRunsLocked()
		s.mu.Unlock()
	}
}

// loadPages reads the plugins of the messages there are. A file that cannot be read costs them and nothing else.
func (s *Service) loadPages() {
	saved, err := readPagesFile(s.root)
	if err != nil {
		slog.Warn("The plugins of messages could not be read", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
	}
	for id, page := range saved.Pages {
		if v, ok := s.state.Records[id]; ok && v.Record.Kind == kindMessage && viaOf(&v) == viaPage && persistedOwnerToken(page) {
			s.pages[id] = page
		}
	}
	if err != nil || len(s.pages) != len(saved.Pages) {
		s.newPages = true
		s.armRunsLocked()
	}
}

func readPagesFile(root activityStore) (savedPages, error) {
	none := savedPages{Version: pagesFileVersion, Pages: nil}
	file, err := root.OpenFile(pagesFile, os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return none, nil
	}
	if err != nil {
		return none, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxPagesFileBytes))
	if err != nil {
		return none, err
	}
	saved := none
	if err = json.Unmarshal(data, &saved); err != nil {
		return none, err
	}
	if saved.Version != pagesFileVersion {
		return none, fmt.Errorf("unsupported version %d of the plugins of messages", saved.Version)
	}
	return saved, nil
}
