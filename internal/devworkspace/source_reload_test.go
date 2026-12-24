package devworkspace

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/iotest"
)

func TestProbeCannotRepairStaleImportWithFreshControl(t *testing.T) {
	t.Parallel()
	const path = "/@fs/a%2Fb.ts?import&v=1+2"
	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.RequestURI
		if r.URL.Query().Has("omniview_source_probe") {
			_, _ = io.WriteString(w, "fresh-marker")
		} else {
			_, _ = io.WriteString(w, "old-marker")
		}
	}))
	defer server.Close()
	endpoint, err := url.Parse(server.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = sampleViteModule(t.Context(), *endpoint, "fresh-marker")
	if err == nil || !strings.Contains(err.Error(), "unchanged URL matched=false, cache-busted control matched=true") {
		t.Fatalf("stale import passed or lost control result: %v", err)
	}
	if len(requests) != 2 || <-requests != path || !strings.HasPrefix(<-requests, path+"&omniview_source_probe=") {
		t.Fatal("probe changed the actual import or sampled the control first")
	}
}

func TestSourceReloadStreamingBoundaries(t *testing.T) {
	t.Parallel()
	marker := []byte("kit-123")
	for _, tc := range []struct {
		body string
		want bool
	}{
		{"kit-123", true},
		{"x 'kit-123' y", true},
		{"'kit-123-new'", false},
		{"'old-kit-123'", false},
		{"'old-kit-123' kit-123", true},
		{"kit-1234 'kit-123' tail", true},
	} {
		for _, size := range []int{len(marker) + 2, 16, 32} {
			for _, input := range []io.Reader{strings.NewReader(tc.body), iotest.OneByteReader(strings.NewReader(tc.body))} {
				digest, found, err := scanViteModule(input, marker, make([]byte, size), len(tc.body))
				want := sha256.Sum256([]byte(tc.body))
				if err != nil || found != tc.want || digest != hex.EncodeToString(want[:]) {
					t.Fatalf("%q buffer=%d: found=%t digest=%s err=%v", tc.body, size, found, digest, err)
				}
			}
		}
	}
	for _, r := range []io.Reader{
		strings.NewReader("kit-123 extra"),
		io.MultiReader(strings.NewReader("kit-123 "), iotest.ErrReader(io.ErrUnexpectedEOF)),
	} {
		if _, _, err := scanViteModule(r, marker, make([]byte, 16), 8); err == nil {
			t.Fatal("accepted oversize or truncated module after a matching marker")
		}
	}
}

func TestProbeRequiresStandaloneMarkerOnBothResponses(t *testing.T) {
	t.Parallel()
	const exact = `export const label = "reload-123-new", marker = 'reload-123'`
	for _, tc := range []struct {
		module, control string
		want            string
	}{
		{`"reload-123-new"`, exact, "unchanged URL matched=false, cache-busted control matched=true"},
		{exact, "`old-reload-123`", "unchanged URL matched=true, cache-busted control matched=false"},
		{`"reload-1234"`, `"reload-1234"`, "unchanged URL matched=false, cache-busted control matched=false"},
		{exact, "`reload-123`", ""},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Has("omniview_source_probe") {
				_, _ = io.WriteString(w, tc.control)
			} else {
				_, _ = io.WriteString(w, tc.module)
			}
		}))
		endpoint, err := url.Parse(server.URL)
		if err != nil {
			server.Close()
			t.Fatal(err)
		}
		_, _, err = sampleViteModule(t.Context(), *endpoint, "reload-123")
		server.Close()
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("module=%q control=%q: got %v, want %q", tc.module, tc.control, err, tc.want)
		}
	}
}

func TestProbeDoesNotFollowRedirectToMarker(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/marker" {
			_, _ = io.WriteString(w, "fresh-marker")
			return
		}
		http.Redirect(w, r, "/marker", http.StatusFound)
	}))
	defer server.Close()
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = sampleViteModule(t.Context(), *endpoint, "fresh-marker"); err == nil || !strings.Contains(err.Error(), "redirects are not allowed") {
		t.Fatalf("redirect yielded delivery evidence: %v", err)
	}
}
