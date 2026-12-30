package telemetry

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/pprof/profile"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// ProfilesDirName is the directory of plugin profiles under the hub directory, where the
// janitor expects it.
const ProfilesDirName = "profiles"

const (
	pluginProfileLimit = 4 << 20
	// pluginProfileExpanded caps a profile after gzip, which pprof.Parse would not.
	pluginProfileExpanded = 32 << 20
	// pluginProfileMinGap is the least time between two stored profiles of one type from one
	// plugin; pyroscope-go pushes every 10 s.
	pluginProfileMinGap = 5 * time.Second
	pluginProfileApp    = "omniview.plugin."
)

// pluginProfileLabels is the allow-list of pprof sample labels a plugin profile keeps.
// Every other label, and every numeric label, is removed before the profile is stored: sample
// labels are not filtered anywhere downstream. omniview.profile.phase is the closed phase
// enum of plan 03 §3.12; span_name is the label otelpyroscope sets.
var pluginProfileLabels = map[string]bool{ //nolint:gochecknoglobals // a constant set, never written
	"span_name":              true,
	"omniview.profile.phase": true,
}

// pluginProfileTypes are the profile types pyroscope-go pushes under the app name.
var pluginProfileTypes = map[string]bool{ //nolint:gochecknoglobals // a constant set, never written
	"cpu": true, "alloc_space": true, "alloc_objects": true, "inuse_space": true, "inuse_objects": true,
	"goroutines": true, "mutex_count": true, "mutex_duration": true, "block_count": true, "block_duration": true,
}

// pluginProfileHandler takes pyroscope-go pushes (POST /ingest) from one plugin. It checks
// the capability and the app name, rewrites the profile's sample labels to the allow-list and
// stores the result under <hub dir>/profiles. Profiles are never uploaded.
func (s *Service) pluginProfileHandler(pluginID, token string) http.Handler {
	var mu sync.Mutex
	last := map[string]time.Time{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !authorized(r, token) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		kind, ok := pluginProfileType(r.URL.Query().Get("name"), pluginID)
		if !ok {
			http.Error(w, "invalid profile name", http.StatusBadRequest)
			return
		}
		raw, status, err := readPluginProfile(w, r)
		if err != nil {
			http.Error(w, "invalid body", status)
			return
		}
		prof, err := profile.ParseData(raw)
		if err != nil {
			http.Error(w, "invalid profile", http.StatusBadRequest)
			return
		}
		s.mu.RLock()
		h, dir := s.hubs.hub, s.hubs.dir
		s.mu.RUnlock()
		if h == nil || dir == "" || !profilesStored(h) {
			w.WriteHeader(http.StatusOK)
			return
		}
		mu.Lock()
		now := time.Now()
		tooSoon := now.Sub(last[kind]) < pluginProfileMinGap
		if !tooSoon {
			last[kind] = now
		}
		mu.Unlock()
		if tooSoon {
			http.Error(w, "too many profiles", http.StatusTooManyRequests)
			return
		}
		rewritePluginProfile(prof)
		if storeErr := storePluginProfile(filepath.Join(dir, ProfilesDirName), pluginID, kind, now, prof); storeErr != nil {
			s.hubError(storeErr)
			http.Error(w, "store failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
}

// profilesStored says whether the hub keeps local data now: the level is above off and the
// disk is not critically low.
func profilesStored(h *hub.Hub) bool {
	return h.Level() != privacy.LevelOff && h.Status().StoreWrites
}

// pluginProfileType returns the profile type of an ingest name, which is the plugin's app
// name, a type suffix, and optional {tags}. It fails for another app.
func pluginProfileType(name, pluginID string) (string, bool) {
	name, _, _ = strings.Cut(name, "{")
	rest, ok := strings.CutPrefix(name, pluginProfileApp+pluginID+".")
	return rest, ok && pluginProfileTypes[rest]
}

// readPluginProfile returns the pprof bytes of the multipart "profile" part, decompressed
// once if it is gzip, with a cap on the expanded size.
func readPluginProfile(w http.ResponseWriter, r *http.Request) ([]byte, int, error) {
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || params["boundary"] == "" {
		return nil, http.StatusUnsupportedMediaType, errors.New("not multipart")
	}
	mr := multipart.NewReader(http.MaxBytesReader(w, r.Body, pluginProfileLimit), params["boundary"])
	for {
		part, partErr := mr.NextPart()
		if partErr != nil {
			return nil, http.StatusBadRequest, errors.New("no profile part")
		}
		if part.FormName() != "profile" {
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(part, pluginProfileLimit+1))
		if readErr != nil || len(data) > pluginProfileLimit {
			return nil, http.StatusBadRequest, errors.New("profile too large")
		}
		data, readErr = gunzipBounded(data, pluginProfileExpanded)
		if readErr != nil {
			return nil, http.StatusBadRequest, readErr
		}
		return data, 0, nil
	}
}

// rewritePluginProfile removes every sample label outside the allow-list and everything
// else that can carry free text.
func rewritePluginProfile(p *profile.Profile) {
	for _, sample := range p.Sample {
		for key := range sample.Label {
			if !pluginProfileLabels[key] {
				delete(sample.Label, key)
			}
		}
		if len(sample.Label) == 0 {
			sample.Label = nil
		}
		sample.NumLabel, sample.NumUnit = nil, nil
	}
	p.Comments = nil
}

func storePluginProfile(dir, pluginID, kind string, at time.Time, p *profile.Profile) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := p.WriteUncompressed(zw); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	safe := strings.Map(func(r rune) rune {
		if r == '.' || r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '_'
	}, pluginID)
	name := fmt.Sprintf("%s-%s-%d.pb.gz", safe, kind, at.UnixNano())
	tmp := filepath.Join(dir, name+".tmp")
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil { //nolint:gosec // the name is built from a sanitized plugin id and a fixed profile type
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name)) //nolint:gosec // same name as above
}

// gunzipBounded returns data as is unless it is gzip, in which case it returns at most limit
// bytes of its content.
func gunzipBounded(data []byte, limit int64) ([]byte, error) {
	if len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
		return data, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(out)) > limit {
		return nil, errors.New("profile too large")
	}
	return out, nil
}
