package devworkspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// SourceReloadEvidence records explicit source-marker delivery, not merely HMR connectivity.
type SourceReloadEvidence struct {
	WorkspaceID    string                    `json:"workspaceID"`
	Generation     string                    `json:"generation"`
	ModulePath     string                    `json:"modulePath"`
	SourceMarker   string                    `json:"sourceMarker"`
	VerifiedAt     time.Time                 `json:"verifiedAt"`
	Verification   string                    `json:"verification"`
	ResponseDigest string                    `json:"responseDigest"`
	ControlDigest  string                    `json:"cacheBustedControlDigest"`
	Publication    uint64                    `json:"publication"`
	UI             string                    `json:"ui"`
	Documents      []DocumentObservation     `json:"documents,omitempty"`
	Checkouts      map[string]CheckoutStatus `json:"checkouts"`
}

// VerifySourceReload accepts a caller's unique marker from a deliberate source edit.
// It authenticates the host and supervisor, then reads the transformed source from
// their exact owned Vite endpoint. It does not claim browser execution evidence.
func (m *Manager) VerifySourceReload(ctx context.Context, name, modulePath, marker string) (SourceReloadEvidence, error) {
	var evidence SourceReloadEvidence
	parsed, err := url.Parse(modulePath)
	if err != nil || !strings.HasPrefix(modulePath, "/") || strings.HasPrefix(modulePath, "//") || parsed.IsAbs() || parsed.Host != "" || parsed.Fragment != "" || marker == "" || len(marker) > 512 {
		return evidence, devcontract.Fail(2, "invalid_source_probe", "supply a relative Vite module path and a unique source-edit marker (1–512 bytes)")
	}
	status, err := m.Status(ctx, name)
	if err != nil {
		return evidence, err
	}
	client, descriptor, err := ConnectWorkspaceControl(ctx, status.Workspace, m.options.Home, status.Generation)
	if err != nil {
		return evidence, err
	}
	client.Close()
	if err = sourceReloadHostReady(descriptor, status.Instance); err != nil {
		return evidence, err
	}
	service, ok := status.Services["vite"]
	if !ok || !service.Ready || service.HMR == "" {
		return evidence, devcontract.Fail(sourceUnavailableExit, "vite_not_ready", "source reload verification requires the selected live frontend")
	}
	if descriptor.Endpoints.Vite == nil || strings.TrimSuffix(*descriptor.Endpoints.Vite, "/") != strings.TrimSuffix(service.URL, "/") {
		return evidence, devcontract.Fail(sourceUpdateConflictExitCode, "stale_target", "authenticated host frontend differs from the supervisor-owned frontend")
	}
	endpoint, err := url.Parse(service.URL)
	if err != nil || endpoint.Scheme != "http" || endpoint.Hostname() != "127.0.0.1" {
		return evidence, devcontract.Fail(sourceUpdateConflictExitCode, "stale_target", "selected frontend endpoint is not owned loopback HTTP")
	}
	if status.Health.PublicationHeld {
		return evidence, devcontract.Fail(sourceUnavailableExit, "vite_not_ready", "managed frontend publication is held")
	}
	endpoint.Path, endpoint.RawPath = parsed.Path, parsed.RawPath
	endpoint.RawQuery, endpoint.ForceQuery = parsed.RawQuery, parsed.ForceQuery
	exact, control, sampleErr := sampleViteModule(ctx, *endpoint, marker)
	if sampleErr == nil {
		m.observeUI(ctx, &status, marker)
	}
	current, err := m.Status(ctx, name)
	if err != nil {
		return evidence, err
	}
	if !sameDocumentTarget(status, current) ||
		sourceReloadHostReady(descriptor, current.Instance) != nil {
		return evidence, devcontract.Fail(sourceUpdateConflictExitCode, "stale_target", "workspace frontend changed during source verification; retry against the current generation")
	}
	if sampleErr != nil {
		return evidence, sampleErr
	}
	return SourceReloadEvidence{
		WorkspaceID: status.Manifest.WorkspaceID, Generation: status.Generation, Publication: status.Health.Publication,
		ModulePath: modulePath, SourceMarker: marker, VerifiedAt: time.Now().UTC(),
		Verification:   "standalone source marker served on unchanged URL and cache-busted control (browser execution and checkout provenance not asserted)",
		ResponseDigest: exact, ControlDigest: control, Checkouts: current.Checkouts,
		UI: status.Health.UI, Documents: status.Health.Documents,
	}, nil
}

// Match a standalone edit, not the previous revision's prefix in marker-new.
// This is a byte probe of transformed output, not a JavaScript parser.
func containsSourceMarker(body, marker []byte, first, last bool) bool {
	delimiter := func(b byte) bool {
		switch b {
		case ' ', '\t', '\r', '\n', '"', '\'', '`':
			return true
		}
		return false
	}
	for offset := 0; offset < len(body); {
		at := bytes.Index(body[offset:], marker)
		if at < 0 {
			return false
		}
		at += offset
		end := at + len(marker)
		left := first
		if before := body[:at]; len(before) > 0 {
			left = delimiter(before[len(before)-1])
		}
		right := last
		if end < len(body) {
			right = delimiter(body[end])
		}
		if left && right {
			return true
		}
		offset = at + 1
	}
	return false
}

const viteModuleTimeout = 10 * time.Second
const viteModuleBufferSize = 32 << 10
const maxViteModule = 64 << 20

// Transformed kit modules include inline source maps. Hash the entire response
// but retain only a possible split marker and its left delimiter between reads.
func scanViteModule(r io.Reader, marker, buf []byte, limit int) (string, bool, error) {
	digest := sha256.New()
	found, first := false, true
	carry := 0
	for {
		n, err := r.Read(buf[carry : carry+min(len(buf)-carry, limit+1)])
		eof := err == io.EOF
		if err != nil && !eof {
			return "", false, err
		}
		if n > limit {
			return "", false, devcontract.Fail(sourceUnavailableExit, "source_reload_unverified", "transformed Vite module exceeds the 64 MiB verification limit")
		}
		limit -= n
		chunk := buf[:carry+n]
		digest.Write(chunk[carry:])
		if !found {
			found = containsSourceMarker(chunk, marker, first, eof)
		}
		if eof {
			return hex.EncodeToString(digest.Sum(nil)), found, nil
		}
		if found {
			carry = 0
		} else {
			carry = min(len(chunk), len(marker)+1)
			if carry < len(chunk) {
				first = false
				copy(buf, chunk[len(chunk)-carry:])
			}
		}
	}
}

// Read the actual import first. A fresh request must never make an earlier
// stale response pass, or rewrite Vite's query flags by re-encoding them.
func sampleViteModule(ctx context.Context, endpoint url.URL, marker string) (string, string, error) {
	client := &http.Client{Timeout: viteModuleTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("source probe redirects are not allowed")
	}}
	buf := make([]byte, viteModuleBufferSize)
	read := func() (string, bool, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
		if err != nil {
			return "", false, err
		}
		response, err := client.Do(request)
		if err != nil {
			return "", false, err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return "", false, devcontract.Fail(sourceUnavailableExit, "source_reload_unverified", fmt.Sprintf("owned Vite returned HTTP %d instead of 200", response.StatusCode))
		}
		return scanViteModule(response.Body, []byte(marker), buf, maxViteModule)
	}
	exact, found, err := read()
	if err != nil {
		return "", "", err
	}
	if endpoint.RawQuery != "" {
		endpoint.RawQuery += "&"
	}
	endpoint.RawQuery += fmt.Sprintf("omniview_source_probe=%d", time.Now().UnixNano())
	control, fresh, err := read()
	if err != nil {
		return "", "", err
	}
	if !found || !fresh {
		return "", "", devcontract.Fail(sourceUnavailableExit, "source_reload_unverified", fmt.Sprintf("standalone source marker missing: unchanged URL matched=%t, cache-busted control matched=%t; use a unique quoted string and check the selected Vite consumer", found, fresh))
	}
	return exact, control, nil
}

func sourceReloadHostReady(connected devcontract.InstanceDescriptor, reported *devcontract.InstanceDescriptor) error {
	if reported == nil || connected.Process != reported.Process {
		return devcontract.Fail(sourceUpdateConflictExitCode, "stale_target", "connected host differs from the supervisor-reported host")
	}
	if err := frontendDescriptorReady(connected, *reported); err != nil {
		return err
	}
	if connected.Endpoints.Vite == nil {
		return devcontract.Fail(sourceUnavailableExit, "vite_not_ready", "source reload verification requires the selected live frontend")
	}
	if reported.Endpoints.Vite == nil || *connected.Endpoints.Vite != *reported.Endpoints.Vite {
		return devcontract.Fail(sourceUpdateConflictExitCode, "stale_target", "host frontend changed during source verification")
	}
	return nil
}

// frontendDescriptorReady checks authenticated browser capability, not native
// application startup. Source reload separately requires an owned Vite endpoint.
func frontendDescriptorReady(actual, target devcontract.InstanceDescriptor) error {
	if actual.Readiness != "backend-ready" {
		return hostDescriptorReady(actual, target)
	}
	if actual.WorkspaceID != target.WorkspaceID || actual.InstanceID != target.InstanceID || actual.Generation != target.Generation || actual.StateRoot != target.StateRoot {
		return devcontract.Fail(sourceUpdateConflictExitCode, "stale_target", "host identity differs from the selected workspace generation")
	}
	if actual.Endpoints.Browser == nil {
		return devcontract.Fail(sourceUnavailableExit, "frontend_not_ready", "selected host has not published browser capability")
	}
	return nil
}
