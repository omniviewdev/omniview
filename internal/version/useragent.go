package version

import (
	"net/http"
	"net/url"
	"runtime"
	"strings"
)

// UserAgent names this build: "Omniview/<version> (<os>; <arch>)".
func UserAgent() string {
	return "Omniview/" + Version + " (" + runtime.GOOS + "; " + runtime.GOARCH + ")"
}

// Transport names this build in the requests to the host of service, the address of the update feed or of a plugin
// registry. A request to any other host, such as a redirect or the download that a registry hands to a CDN, goes out as
// it came, and so does an http request to a service that was configured with https. next may be nil for
// http.DefaultTransport.
//
// Set the name here and never on a request: net/http copies a request's User-Agent onto its redirects, to any host.
func Transport(service string, next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	address, err := url.Parse(service)
	if err != nil || address.Host == "" {
		return next // Its requests fail when they are built.
	}
	return &namingTransport{host: address.Host, secure: address.Scheme == "https", agent: UserAgent(), next: next}
}

type namingTransport struct {
	host, agent string
	secure      bool
	next        http.RoundTripper
}

func (t *namingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.EqualFold(req.URL.Host, t.host) && (!t.secure || req.URL.Scheme == "https") {
		req = req.Clone(req.Context()) // A RoundTripper must not modify the caller's request.
		req.Header.Set("User-Agent", t.agent)
	}
	return t.next.RoundTrip(req)
}
