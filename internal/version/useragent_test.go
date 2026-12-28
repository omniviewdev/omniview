package version

import (
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
)

func TestUserAgent(t *testing.T) {
	old := Version
	defer func() { Version = old }()
	Version = "0.0.0-nightly.20261224.1.1"
	want := "Omniview/0.0.0-nightly.20261224.1.1 (" + runtime.GOOS + "; " + runtime.GOARCH + ")"
	if got := UserAgent(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// The name goes to the service that was configured and to no other host, also over redirects away from it and back.
func TestTransportNamesTheBuildOnlyToItsService(t *testing.T) {
	var seen []string
	var service, other *httptest.Server
	record := func(where string, r *http.Request) {
		seen = append(seen, where+r.URL.Path+" "+r.Header.Get("User-Agent"))
	}
	service = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("service", r)
		if r.URL.Path == "/away" {
			http.Redirect(w, r, other.URL+"/there", http.StatusFound)
		}
	}))
	defer service.Close()
	other = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("other", r)
		if r.URL.Path == "/there" {
			http.Redirect(w, r, service.URL+"/back", http.StatusFound)
		}
	}))
	defer other.Close()

	client := &http.Client{Transport: Transport(service.URL+"/base", nil)}
	for _, address := range []string{service.URL + "/away", other.URL + "/direct"} {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if got := request.Header.Get("User-Agent"); got != "" {
			t.Errorf("%s: the caller's request was changed: %q", address, got)
		}
	}
	const unnamed = "Go-http-client/1.1"
	want := []string{
		"service/away " + UserAgent(),
		"other/there " + unnamed,
		"service/back " + UserAgent(),
		"other/direct " + unnamed,
	}
	if len(seen) != len(want) {
		t.Fatalf("requests: %q", seen)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Errorf("request %d: %q, want %q", i, seen[i], want[i])
		}
	}
}
