package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/version"
	regclient "github.com/omniviewdev/registry"
	"golang.org/x/mod/semver"
)

func TestRegistryBaseURLChange(t *testing.T) {
	serve := func(prefix string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != prefix+"/v1/plugins" {
				t.Errorf("wrong API target: %s", r.URL)
			}
			if _, err := w.Write([]byte(`{"success":true,"data":[]}`)); err != nil {
				t.Errorf("writing plugin list: %v", err)
			}
		}))
	}
	first, second := serve(""), serve("/registry")
	defer first.Close()
	defer second.Close()
	client := NewClient(first.URL)
	if _, err := client.ListPlugins(context.Background()); err != nil {
		t.Fatal(err)
	}
	client.SetBaseURL(second.URL + "/registry")
	if _, err := client.ListPlugins(context.Background()); err != nil {
		t.Fatal(err)
	}
	client.SetBaseURL(second.URL + "/registry")
	if _, err := client.ListPlugins(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestConnectionMetadataPluginRemainsDiscoverable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("summary") != "true" {
			t.Error("the host loaded catalog bodies it does not use")
		}
		plugins := []map[string]string{}
		if semver.Compare("v"+r.URL.Query().Get("ide_version"), "v0.13.0") >= 0 {
			plugins = append(plugins, map[string]string{
				"id": "kubernetes", "latest_version": "0.10.0", "latest_release_at": "2026-11-13T12:00:00Z", "updated_at": "2026-12-01T13:00:00Z",
			})
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"success": true, "data": plugins}); err != nil {
			t.Errorf("writing compatible plugin list: %v", err)
		}
	}))
	defer server.Close()

	plugins, err := NewClient(server.URL).ListPlugins(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 1 || plugins[0].ID != "kubernetes" || plugins[0].LatestVer != "0.10.0" ||
		plugins[0].LatestReleaseAt != "2026-11-13T12:00:00Z" {
		t.Fatalf("connection-metadata plugin hidden by advertised host compatibility: %v", plugins)
	}
}

func TestCatalogCarriesCompatibleReleaseCapabilities(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/registry/v1/plugins" || r.URL.Query().Get("summary") != "true" ||
			r.URL.Query().Get("ide_version") != version.CompatibilityVersion() {
			t.Errorf("expected the configured compatibility-aware catalog, got %s", r.URL)
		}
		_, err := w.Write([]byte(`{"success":true,"data":[
			{"id":"mixed","latest_version":"2.0.0","version":{"version":"2.0.0","capabilities":["exec","themes"]}},
			{"id":"tagged","tags":["themes"],"latest_version":"2.0.0","version":{"version":"2.0.0","capabilities":[]}},
			{"id":"unknown","tags":["themes"],"latest_version":"2.0.0"},
			{"id":"stale","latest_version":"2.0.0","version":{"version":"1.0.0","capabilities":["themes"]}},
			{"id":"future","latest_version":"2.0.0","version":{"version":"2.0.0","min_ide_version":"999.0.0","capabilities":["themes"]}}
		]}`))
		if err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	plugins, err := NewClient(server.URL + "/registry").ListPlugins(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(plugins)
	if err != nil {
		t.Fatal(err)
	}
	var catalog []struct {
		ID           string   `json:"id"`
		Capabilities []string `json:"capabilities"`
	}
	if err = json.Unmarshal(body, &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog) != 5 || strings.Join(catalog[0].Capabilities, ",") != "exec,themes" ||
		catalog[1].Capabilities == nil || len(catalog[1].Capabilities) != 0 {
		t.Fatalf("catalog lost recorded capabilities: %+v", catalog)
	}
	for _, plugin := range catalog[2:] {
		if plugin.Capabilities != nil {
			t.Errorf("%s: wanted unknown capabilities, got %v", plugin.ID, plugin.Capabilities)
		}
	}
}

func TestCompatibilityTransportPreservesRequestAndNonAPIURLs(t *testing.T) {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RawQuery
		if r.Header.Get("Authorization") != "Bearer unchanged" {
			t.Error("lost auth")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	base, _ := url.Parse(server.URL + "/registry")
	transport := &compatibilityTransport{base: base, next: http.DefaultTransport}
	for _, path := range []string{"/registry/v1/plugins?search=a%20b&tag=one&tag=two", "/registry/artifacts/archive?sig=a%2Fb%20c", "/registry-other/v1/plugins?sig=keep", "/v1/plugins?sig=keep"} {
		req, _ := http.NewRequest(http.MethodGet, server.URL+path, nil)
		req.Header.Set("Authorization", "Bearer unchanged")
		before := req.URL.String()
		resp, err := transport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if req.URL.String() != before {
			t.Fatalf("mutated caller URL: %s", req.URL)
		}
		if strings.HasPrefix(path, "/registry/v1/") {
			q, _ := url.ParseQuery(got)
			if q.Get("search") != "a b" || len(q["tag"]) != 2 {
				t.Fatalf("lost API query: %s", got)
			}
		} else if got != req.URL.RawQuery {
			t.Fatalf("changed signed query: %s", got)
		}
	}
	// Same API path on a different origin must not receive the version either.
	foreign, _ := url.Parse("https://different.example")
	transport.base = foreign
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/plugins?sig=keep", nil)
	req.Header.Set("Authorization", "Bearer unchanged")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got != "sig=keep" {
		t.Fatalf("decorated foreign origin: %s", got)
	}
}

func TestDownloadLeavesSignedArtifactURLUnchanged(t *testing.T) {
	var server *httptest.Server
	artifactSeen := false
	// Deliberately put the signed artifact inside the API namespace.
	const artifactPath = "/v1/artifacts/plugin?sig=a%2Fb%20c&token=x"
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/artifacts/plugin" {
			artifactSeen = true
			if r.URL.RequestURI() != artifactPath {
				t.Errorf("changed signed URL: %s", r.URL)
			}
			http.ServeContent(w, r, "plugin", time.Time{}, strings.NewReader("artifact bytes"))
			return
		}
		if strings.Contains(r.URL.Path, "/download/") {
			http.Redirect(w, r, server.URL+artifactPath, http.StatusFound)
			return
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"version": "0.9.0", "artifacts": map[string]any{regclient.CurrentPlatform(): map[string]string{"checksum": strings.Repeat("0", 64)}}}}); err != nil {
			t.Errorf("writing version metadata: %v", err)
		}
	}))
	defer server.Close()
	_, _, err := NewClient(server.URL).DownloadPlugin(context.Background(), "plugin", "0.9.0")
	if !artifactSeen || !errors.Is(err, regclient.ErrChecksumMismatch) {
		t.Fatalf("artifactSeen=%v err=%v", artifactSeen, err)
	}
}

func TestTrailingSlashRegistryBaseURL(t *testing.T) {
	for _, changeBase := range []bool{false, true} {
		name := "new-client"
		if changeBase {
			name = "set-base-url"
		}
		t.Run(name, func(t *testing.T) {
			var server *httptest.Server
			const signedPath = "/registry/v1/artifacts/plugin?sig=a%2Fb%20c"
			artifactSeen := false
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/registry/v1/artifacts/plugin" {
					artifactSeen = true
					if r.URL.RequestURI() != signedPath {
						t.Errorf("changed signed URL: %s", r.URL)
					}
					http.ServeContent(w, r, "plugin", time.Time{}, strings.NewReader("artifact bytes"))
					return
				}
				if strings.Contains(r.URL.Path, "/download/") {
					http.Redirect(w, r, server.URL+signedPath, http.StatusFound)
					return
				}
				if strings.HasSuffix(r.URL.Path, "/versions/0.9.0") {
					if err := json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"version": "0.9.0", "artifacts": map[string]any{regclient.CurrentPlatform(): map[string]string{"checksum": strings.Repeat("0", 64)}}}}); err != nil {
						t.Errorf("writing version metadata: %v", err)
					}
					return
				}
				if _, err := w.Write([]byte(`{"success":true,"data":[{"id":"plugin","latest_version":"0.9.0"}]}`)); err != nil {
					t.Errorf("writing plugin list: %v", err)
				}
			}))
			defer server.Close()
			client := NewClient(server.URL + "/registry/")
			if changeBase {
				client = NewClient("https://unused.example")
				client.SetBaseURL(server.URL + "/registry/")
			}
			plugins, err := client.ListPlugins(context.Background())
			if err != nil || len(plugins) != 1 || plugins[0].LatestVer != "0.9.0" {
				t.Fatalf("list: plugins=%v err=%v", plugins, err)
			}
			_, _, err = client.DownloadPlugin(context.Background(), "plugin", "0.9.0")
			if !artifactSeen || !errors.Is(err, regclient.ErrChecksumMismatch) {
				t.Fatalf("artifactSeen=%v err=%v", artifactSeen, err)
			}
		})
	}
}

func TestVersionDiscoveryExplainsCompatibilityOnEachPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include_incompatible") != "true" {
			t.Errorf("missing truthful discovery context: %s", r.URL)
		}
		w.Header().Set("X-Omniview-Incompatible-Versions", "true")
		body := `{"success":true,"data":[{"version":"0.9.0","min_ide_version":"0.20.0"}],"pagination":{"page":1,"total_pages":2}}`
		if r.URL.Query().Get("page") == "2" {
			body = `{"success":true,"data":[{"version":"0.15.0","min_ide_version":"999.0.0","artifacts":{}},{"version":"0.14.0","min_ide_version":"0.24.0","capabilities":["ui"],"artifacts":{"` +
				regclient.CurrentPlatform() + `":{"size":2048}}}],"pagination":{"page":2,"total_pages":2}}`
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client := NewClient(server.URL)
	first, more, err := client.GetPluginVersionsPage(context.Background(), "kubernetes", "stable", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || !more || first[0].PlatformAvailable != nil {
		t.Fatalf("first page: %#v, more = %v", first, more)
	}
	versions, more, err := client.GetPluginVersionsPage(context.Background(), "kubernetes", "stable", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 2 || more || versions[0].Version != "0.15.0" || versions[1].Version != "0.14.0" {
		t.Fatalf("last page: %#v, more = %v", versions, more)
	}
	if versions[0].Compatible || !versions[1].Compatible || !versions[1].DiscoverySupported {
		t.Fatalf("incorrect compatibility evidence: %#v", versions)
	}
	if versions[0].PlatformAvailable == nil || *versions[0].PlatformAvailable ||
		versions[1].PlatformAvailable == nil || !*versions[1].PlatformAvailable || versions[1].ArtifactSize != 2048 {
		t.Fatalf("incorrect platform evidence: %#v", versions)
	}
}

func TestRegistrySelectionCannotCrossRegistry(t *testing.T) {
	t.Parallel()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write([]byte(`{"success":true,"data":[{"version":"1.0.0"}]}`)); err != nil {
			t.Error(err)
		}
	}))
	defer first.Close()
	var requests atomic.Int32
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, "the selected registry was different", http.StatusInternalServerError)
	}))
	defer second.Close()
	client := NewClient(first.URL)
	versions, _, err := client.GetPluginVersionsPage(t.Context(), "sample", "stable", 1)
	if err != nil || len(versions) != 1 {
		t.Fatalf("reading selected release: %v, %v", versions, err)
	}
	client.SetBaseURL(second.URL)
	if _, _, err = client.DownloadPluginFromSource(t.Context(), "sample", versions[0].Version, versions[0].RegistrySource); !errors.Is(err, ErrRegistryChanged) {
		t.Fatalf("expected stale registry selection, got %v", err)
	}
	if calls := requests.Load(); calls != 0 {
		t.Fatalf("the other registry received %d requests for a stale selection", calls)
	}
}

func TestRegistryTrustChangeInvalidatesSelectionsAndClearRestoresDefaults(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"data":[{"version":"1.0.0"}]}`))
	}))
	defer server.Close()
	client := NewClient(server.URL)
	before, _, err := client.GetPluginVersionsPage(t.Context(), "sample", "stable", 1)
	if err != nil || len(before) != 1 {
		t.Fatalf("listing before the key change: %v, %v", before, err)
	}
	client.Configure(server.URL, "not a valid key")
	if _, _, downloadErr := client.DownloadPluginFromSource(t.Context(), "sample", "1.0.0", before[0].RegistrySource); !errors.Is(downloadErr, ErrRegistryChanged) {
		t.Fatalf("old selection after a same-URL trust change: %v", downloadErr)
	}
	if _, _, downloadErr := client.DownloadPlugin(t.Context(), "sample", "1.0.0"); !errors.Is(downloadErr, ErrInvalidRegistryKey) {
		t.Fatalf("bad key must fail closed before loading an artifact: %v", downloadErr)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("rejected changes issued requests: %d", got)
	}
	client.Configure(server.URL, "")
	inner, restored, invalid := client.registrySnapshot()
	if invalid || restored == before[0].RegistrySource || strings.Join(inner.TrustedPublicKeys(), ",") != strings.Join(regclient.NewClient().TrustedPublicKeys(), ",") {
		t.Fatal("clearing the key must restore compiled defaults with a fresh source")
	}
}

func TestRegistryHeaderReadsOnePageEvenWithLongHistory(t *testing.T) {
	t.Parallel()
	const total = 2000
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		if page < 1 || (size != 8 && size != 20) || (r.URL.Query().Get("summary") == "true") != (size == 8) ||
			(r.URL.Query().Get("release") == "true") != (size == 20) {
			t.Errorf("unexpected version page: %s", r.URL)
			http.Error(w, "bad page", http.StatusBadRequest)
			return
		}
		items := make([]map[string]any, size)
		for index := range items {
			items[index] = map[string]any{"version": fmt.Sprintf("1.0.%d", total-(page-1)*size-index),
				"changelog": "Published release notes", "release": map[string]string{"schema": "omniview.release/v1"}}
			if index == 0 {
				items[index]["created_at"] = "2024-01-01T00:00:00Z"
				items[index]["published_at"] = "2026-01-01T00:00:00Z"
			}
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"success": true, "data": items,
			"pagination": map[string]int{"total_pages": total / size}}); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	client := NewClient(srv.URL)
	started := time.Now()
	header, more, err := client.GetPluginVersionsPage(t.Context(), "sample", "stable", 0)
	if err != nil || !more || len(header) != 8 || header[0].Changelog != "" || header[0].Release != "" || calls.Load() != 1 {
		t.Fatalf("header got %d versions, more=%v, HTTP requests=%d: %v", len(header), more, calls.Load(), err)
	}
	if header[0].PublishedAt != "2026-01-01T00:00:00Z" || header[0].CreatedAt == header[0].PublishedAt || header[1].PublishedAt != "" {
		t.Fatal("publication time must stay distinct from record creation and unknown dates")
	}
	t.Logf("header for %d published versions: %d HTTP request, %d rows, %s", total, calls.Load(), len(header), time.Since(started))
	page, more, err := client.GetPluginVersionsPage(t.Context(), "sample", "stable", 99)
	if err != nil || !more || len(page) != 20 || page[0].Changelog == "" || page[0].Release != `{"schema":"omniview.release/v1"}` || calls.Load() != 2 {
		t.Fatalf("penultimate page got %d versions, more=%v, HTTP requests=%d: %v", len(page), more, calls.Load(), err)
	}
	page, more, err = client.GetPluginVersionsPage(t.Context(), "sample", "stable", 100)
	if err != nil || more || len(page) != 20 || calls.Load() != 3 {
		t.Fatalf("last page got %d versions, more=%v, HTTP requests=%d: %v", len(page), more, calls.Load(), err)
	}
}

func TestRegistryHistoryContinuesWithoutPaginationMetadata(t *testing.T) {
	t.Parallel()
	const total = 21
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		items := make([]map[string]string, 0)
		for index := (page - 1) * size; index < min(page*size, total); index++ {
			items = append(items, map[string]string{"version": fmt.Sprintf("1.0.%d", total-index)})
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"success": true, "data": items}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client := NewClient(server.URL)
	first, more, err := client.GetPluginVersionsPage(t.Context(), "sample", "stable", 1)
	if err != nil || !more || len(first) != 20 {
		t.Fatalf("first page: %d versions, more=%v, error=%v", len(first), more, err)
	}
	last, more, err := client.GetPluginVersionsPage(t.Context(), "sample", "stable", 2)
	if err != nil || more || len(last) != 1 || last[0].Version != "1.0.1" {
		t.Fatalf("last page: %v, more=%v, error=%v", last, more, err)
	}
	empty, more, err := client.GetPluginVersionsPage(t.Context(), "sample", "stable", 3)
	if err != nil || more || len(empty) != 0 {
		t.Fatalf("empty page: %v, more=%v, error=%v", empty, more, err)
	}
}

func TestRegistryVersionPageCancelsInflightRequest(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, left := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(left)
	}))
	defer server.Close()
	result := make(chan error, 1)
	go func() {
		_, _, err := NewClient(server.URL).GetPluginVersionsPage(ctx, "sample", "stable", 1)
		result <- err
	}()
	select {
	case <-entered:
	case err := <-result:
		t.Fatalf("did not start the request: %v", err)
	case <-time.After(time.Second):
		cancel()
		t.Fatal("did not start the request")
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("returned %v after cancellation", err)
	}
	select {
	case <-left:
	case <-time.After(time.Second):
		t.Fatal("server was not told the request ended")
	}
}

func TestVersionDiscoveryDoesNotClaimOlderAPISupport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write([]byte(`{"success":true,"data":[{"version":"0.14.0","min_ide_version":"0.24.0","capabilities":["ui"]}]}`)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	versions, _, err := NewClient(server.URL).GetPluginVersionsPage(context.Background(), "kubernetes", "stable", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || !versions[0].Compatible || versions[0].DiscoverySupported {
		t.Fatalf("older API claimed full discovery: %#v", versions)
	}
}

func TestCompatibilityBoundsFailClosed(t *testing.T) {
	for _, bounds := range [][2]string{{"bad", ""}, {"0.25.0", "0.24.0"}, {"", "0.0.1"}, {"999.0.0", ""}} {
		if compatibilityReason(bounds[0], bounds[1]) == "" {
			t.Fatalf("accepted incompatible bounds: %v", bounds)
		}
	}
	if reason := compatibilityReason(version.CompatibilityVersion(), version.CompatibilityVersion()); reason != "" {
		t.Fatalf("rejected inclusive boundary: %s", reason)
	}
}

func TestRegistryReplacementKeepsPaginationOnOneOrigin(t *testing.T) {
	var client *Client
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("in-flight listing changed registry origin")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer second.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client.SetBaseURL(second.URL)
		body := `{"success":true,"data":[{"id":"first"}],"pagination":{"page":1,"total_pages":2}}`
		if r.URL.Query().Get("page") == "2" {
			body = `{"success":true,"data":[{"id":"second"}],"pagination":{"page":2,"total_pages":2}}`
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Error(err)
		}
	}))
	defer first.Close()
	client = NewClient(first.URL)
	plugins, err := client.ListPlugins(context.Background())
	if err != nil || len(plugins) != 2 || client.BaseURL() != second.URL {
		t.Fatalf("registry replacement lost request snapshot: %v, %#v", err, plugins)
	}
}

func TestNightlyBypassesCompatibility(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ignore_ide_compatibility") != "true" || r.URL.Query().Has("ide_version") {
			t.Errorf("nightly request lacks compatibility override: %s", r.URL)
		}
		if strings.HasSuffix(r.URL.Path, "/versions") {
			w.Header().Set("X-Omniview-Incompatible-Versions", "true")
			_, _ = w.Write([]byte(`{"success":true,"data":[{"version":"1.0.0","min_ide_version":"999.0.0"}]}`))
			return
		}
		http.Error(w, "lookup reached", http.StatusNotFound)
	}))
	defer server.Close()
	client := NewClient(server.URL).WithHostReleaseChannel("nightly")
	versions, _, err := client.GetPluginVersionsPage(context.Background(), "plugin", "stable", 1)
	if err != nil || len(versions) != 1 || !versions[0].Compatible || versions[0].CompatibilityReason != "" {
		t.Fatalf("nightly version discovery: %#v, %v", versions, err)
	}
	if _, _, err = client.DownloadPlugin(context.Background(), "plugin", "1.0.0"); err == nil {
		t.Fatal("expected lookup error")
	}
}

func TestDiscoveryDoesNotRelaxExactInstallLookup(t *testing.T) {
	exactRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/versions") {
			w.Header().Set("X-Omniview-Incompatible-Versions", "true")
			if _, err := w.Write([]byte(`{"success":true,"data":[{"version":"0.15.0","min_ide_version":"999.0.0"}]}`)); err != nil {
				t.Error(err)
			}
			return
		}
		exactRequests++
		if r.URL.Query().Has("include_incompatible") {
			t.Errorf("install lookup bypassed compatibility: %s", r.URL)
		}
		http.Error(w, "incompatible version", http.StatusNotFound)
	}))
	defer server.Close()
	client := NewClient(server.URL)
	if _, _, err := client.GetPluginVersionsPage(context.Background(), "kubernetes", "stable", 1); err != nil {
		t.Fatal(err)
	}
	if path, _, err := client.DownloadPlugin(context.Background(), "kubernetes", "0.15.0"); err == nil || path != "" {
		t.Fatalf("incompatible install succeeded: %q, %v", path, err)
	}
	if exactRequests != 1 {
		t.Fatalf("unexpected install requests: %d", exactRequests)
	}
}

func TestReleaseChannels(t *testing.T) {
	expectedChannel := "feature-abc"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/plugins/kubernetes/versions":
			if got := r.URL.Query().Get("channel"); got != expectedChannel {
				t.Errorf("channel query = %q, want %q", got, expectedChannel)
			}
			if _, err := w.Write([]byte(`{"success":true,"data":[{"version":"1.0.1-feature-abc.1.1","channel":"feature-abc"}]}`)); err != nil {
				t.Error(err)
			}
		case "/v1/plugins/kubernetes/channels":
			if _, err := w.Write([]byte(`{"success":true,"data":[{"channel":"feature-abc","branch":"feature/abc","status":"active","created_at":"2026-01-01T00:00:00Z"}]}`)); err != nil {
				t.Error(err)
			}
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	if got := client.HostReleaseChannel(); got != "feature-abc" {
		t.Fatalf("host channel = %q", got)
	}
	versions, _, err := client.GetPluginVersionsPage(context.Background(), "kubernetes", "feature-abc", 1)
	if err != nil || len(versions) != 1 || versions[0].Channel != "feature-abc" {
		t.Fatalf("versions = %#v, err = %v", versions, err)
	}
	expectedChannel = ""
	if _, _, err = client.GetPluginVersionsPage(context.Background(), "kubernetes", "stable", 1); err != nil {
		t.Fatal(err)
	}
	channels, err := client.ListChannels(context.Background(), "kubernetes")
	if err != nil || len(channels) != 1 || channels[0].Channel != "feature-abc" || channels[0].Branch != "feature/abc" {
		t.Fatalf("channels = %#v, err = %v", channels, err)
	}
}

func TestUpdateCheckBodyStaysWithItsHost(t *testing.T) {
	var received atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Add(1) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Query().Get("ide_version") == "" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	_, _, err := NewClient(server.URL).CheckUpdates(context.Background(), []regclient.InstalledPlugin{{ID: "one", Version: "1.0.0"}})
	if !errors.Is(err, regclient.ErrUpdateCheckUnsupported) {
		t.Fatalf("a refused redirect must fall back to the per-plugin reads: %v", err)
	}
	if received.Load() != 0 {
		t.Fatal("the request body reached another host")
	}
}

func TestUpdateCheckFollowsAMoveToHTTPS(t *testing.T) {
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || !strings.Contains(string(body), `"id":"one"`) {
			t.Errorf("the request did not arrive whole: %s %s", r.Method, body)
		}
		_, _ = io.WriteString(w, `{"success":true,"data":[{"id":"one","status":"current"}]}`)
	}))
	defer secure.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, secure.URL+r.URL.RequestURI(), http.StatusPermanentRedirect)
	}))
	defer server.Close()
	client := NewClient(server.URL)
	transport, ok := client.httpClient.Transport.(*compatibilityTransport)
	if !ok {
		t.Fatal("unexpected transport")
	}
	transport.next = secure.Client().Transport // Trusts the test certificate.
	updates, _, err := client.CheckUpdates(context.Background(), []regclient.InstalledPlugin{{ID: "one", Version: "1.0.0"}})
	if err != nil || len(updates) != 1 {
		t.Fatalf("updates=%v err=%v", updates, err)
	}
}

// Every kind of registry request names the build. A download that the registry puts on another host, and a redirect to
// one, do not.
func TestRegistryRequestsCarryUserAgent(t *testing.T) {
	want := version.UserAgent()
	agents := map[string]string{}
	record := func(where string, r *http.Request) { agents[where+" "+r.URL.Path] = r.Header.Get("User-Agent") }
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("cdn", r)
		http.ServeContent(w, r, "plugin", time.Time{}, strings.NewReader("artifact bytes"))
	}))
	defer cdn.Close()
	var server *httptest.Server
	location := ""
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("registry", r)
		switch {
		case r.URL.Path == "/v1/artifacts/plugin":
			http.ServeContent(w, r, "plugin", time.Time{}, strings.NewReader("artifact bytes"))
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, location, http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/theme"):
			http.NotFound(w, r)
		case r.URL.Path == "/v1/me":
			http.Redirect(w, r, cdn.URL+"/moved", http.StatusFound)
		case r.URL.Path == "/v1/plugins":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []any{}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"version": "0.9.0", "artifacts": map[string]any{regclient.CurrentPlatform(): map[string]string{"checksum": strings.Repeat("0", 64)}}}})
		}
	}))
	defer server.Close()
	client := NewClient(server.URL)
	ctx := context.Background()
	if _, err := client.ListPlugins(ctx); err != nil {
		t.Fatal(err)
	}
	source, _ := client.SourceSnapshot()
	if _, err := client.GetThemePresentation(ctx, "plugin", "0.9.0", source, strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	// The artifacts have no valid checksum: only the requests matter here.
	for _, location = range []string{server.URL + "/v1/artifacts/plugin", cdn.URL + "/signed"} {
		_, _, _ = client.DownloadPlugin(ctx, "plugin", "0.9.0")
	}
	_, _ = client.Username(ctx)

	for _, request := range []string{
		"registry /v1/plugins",
		"registry /v1/plugins/plugin/versions/0.9.0",
		"registry /v1/plugins/plugin/versions/0.9.0/theme",
		"registry /v1/plugins/plugin/download/0.9.0/" + regclient.CurrentPlatform(),
		"registry /v1/artifacts/plugin",
		"registry /v1/me",
	} {
		if got := agents[request]; got != want {
			t.Errorf("%s: User-Agent %q, want %q", request, got, want)
		}
	}
	for _, request := range []string{"cdn /signed", "cdn /moved"} {
		if got, seen := agents[request]; !seen || strings.Contains(got, "Omniview") {
			t.Errorf("%s: seen=%v, User-Agent %q", request, seen, got)
		}
	}
}
