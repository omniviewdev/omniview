package updater

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	wails "github.com/wailsapp/wails/v3/pkg/updater"
)

func sha(c string) string { return strings.Repeat(c, 40) }

// detailsProvider serves whatever response holds; a nil response is a 404.
func detailsProvider(t *testing.T, channel string, response *[]byte) (*Provider, ed25519.PrivateKey) {
	t.Helper()
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if *response == nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(*response)
	}))
	t.Cleanup(srv.Close)
	public, ok := key.Public().(ed25519.PublicKey)
	if !ok {
		t.Fatal("ed25519 private key returned a non-ed25519 public key")
	}
	return &Provider{channel: channel, root: t.TempDir(), base: srv.URL, keys: []ed25519.PublicKey{public}, client: srv.Client(), logger: log.New(io.Discard, "", 0)}, key
}

func TestReleaseChanges(t *testing.T) {
	var response []byte
	p, key := detailsProvider(t, "stable", &response)
	good := Change{SHA: sha("a"), Subject: strings.Repeat("é", 200)}
	many := make([]Change, 120)
	for i := range many {
		many[i] = Change{SHA: fmt.Sprintf("%040x", i), Subject: "change"}
	}
	encode := func(v any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	tests := []struct {
		name, changes string
		want          []Change
	}{
		{"absent", "", nil},
		{"not a list", `"oops"`, nil},
		{"invalid entries dropped", encode([]any{
			1, "text", nil,
			map[string]any{"sha": 7, "subject": "x"},
			Change{SHA: sha("A"), Subject: "uppercase hash"},
			Change{SHA: "abc", Subject: "short hash"},
			Change{SHA: sha("b")},
			Change{SHA: sha("b"), Subject: "two\nlines"},
			Change{SHA: sha("b"), Subject: strings.Repeat("x", 201)},
			good,
		}), []Change{good}},
		{"capped", encode(many), many[:100]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := "Omniview_2.0.0_linux_amd64"
			response = signed(t, manifest{
				Schema: "omniview-update-manifest/v1", Product: "omniview", Channel: "stable", Version: "2.0.0",
				GitSHA: sha("c"), Changes: json.RawMessage(tt.changes),
				Artifacts: []artifact{{Platform: "linux", Arch: "amd64", Kind: "update", Filename: name, URL: p.base + "/releases/stable/2.0.0/" + name, Size: 1, SHA256: strings.Repeat("a", 64)}},
			}, key)
			release, err := p.Check(context.Background(), wails.CheckRequest{CurrentVersion: "1.0.0", Platform: "linux", Arch: "amd64"})
			if err != nil || release == nil {
				t.Fatalf("check: %v, %v", release, err)
			}
			if got := Details(release); got.GitSHA != sha("c") || !slices.Equal(got.Changes, tt.want) {
				t.Fatalf("details: %+v", got)
			}
		})
	}
}

func TestInstallerURL(t *testing.T) {
	var response []byte
	p, key := detailsProvider(t, "stable", &response)
	base := p.base + "/releases/stable/2.0.0/"
	for _, platform := range []struct{ name, arch, update, installer string }{
		{"darwin", "universal", "Omniview_2.0.0_darwin_universal.zip", "Omniview_2.0.0_darwin_universal.dmg"},
		{"windows", "amd64", "Omniview_2.0.0_windows_amd64.exe", "Omniview_2.0.0_windows_amd64_setup.exe"},
	} {
		for _, tt := range []struct {
			name, filename, url, kind string
			accepted                  bool
		}{
			{"valid", platform.installer, base + platform.installer, "installer", true},
			{"other origin", platform.installer, "https://evil.example/releases/stable/2.0.0/" + platform.installer, "installer", false},
			{"other path", platform.installer, p.base + "/releases/nightly/2.0.0/" + platform.installer, "installer", false},
			{"other filename", "evil.dmg", base + "evil.dmg", "installer", false},
			{"other kind", platform.installer, base + platform.installer, "archive", false},
		} {
			t.Run(platform.name+" "+tt.name, func(t *testing.T) {
				response = signed(t, manifest{
					Schema: "omniview-update-manifest/v1", Product: "omniview", Channel: "stable", Version: "2.0.0",
					Artifacts: []artifact{
						{Platform: platform.name, Arch: platform.arch, Kind: "update", Filename: platform.update, URL: base + platform.update, Size: 1, SHA256: strings.Repeat("a", 64)},
						{Platform: platform.name, Arch: platform.arch, Kind: tt.kind, Filename: tt.filename, URL: tt.url, Size: 1, SHA256: strings.Repeat("a", 64)},
					},
				}, key)
				release, err := p.Check(context.Background(), wails.CheckRequest{CurrentVersion: "1.0.0", Platform: platform.name, Arch: "amd64"})
				if err != nil || release == nil {
					t.Fatalf("check: %v, %v", release, err)
				}
				want := ""
				if tt.accepted {
					want = tt.url
				}
				if got := Details(release).InstallerURL; got != want {
					t.Fatalf("installer URL %q, want %q", got, want)
				}
			})
		}
	}
}

func TestMissingFeed(t *testing.T) {
	var response []byte
	p, _ := detailsProvider(t, "stable", &response)
	_, err := p.Check(context.Background(), wails.CheckRequest{CurrentVersion: "1.0.0", Platform: "linux", Arch: "amd64"})
	if !errors.Is(err, ErrNoRelease) || err.Error() != "No release has been published on the stable channel yet." {
		t.Fatalf("missing feed: %v", err)
	}
}

func TestChangesSince(t *testing.T) {
	changes := []Change{{SHA: sha("c")}, {SHA: sha("b")}, {SHA: sha("a")}}
	for _, tt := range []struct {
		name, commit string
		want         []Change
		complete     bool
	}{
		{"found", sha("a"), changes[:2], true},
		{"newest", sha("c"), changes[:0], true},
		{"missing", sha("d"), changes, false},
		{"empty commit", "", changes, false},
	} {
		got, complete := ChangesSince(changes, tt.commit)
		if !slices.Equal(got, tt.want) || complete != tt.complete {
			t.Errorf("%s: %v, %v", tt.name, got, complete)
		}
	}
}

func TestCompareURL(t *testing.T) {
	if got, want := CompareURL(sha("a"), sha("b")), "https://github.com/omniviewdev/omniview/compare/"+sha("a")+"..."+sha("b"); got != want {
		t.Fatalf("compare URL %q", got)
	}
	for _, pair := range [][2]string{{"", sha("b")}, {sha("a"), ""}, {sha("a"), sha("a")}, {sha("A"), sha("b")}, {sha("a"), "main"}, {sha("a"), sha("g")}} {
		if got := CompareURL(pair[0], pair[1]); got != "" {
			t.Errorf("%v: %q", pair, got)
		}
	}
}
