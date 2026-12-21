package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

// credentialScope is the part of a signed request that names the region and the service it was signed for.
var credentialScope = regexp.MustCompile(`Credential=[^/,\s]+/[0-9]{8}/([^/]+)/([^/]+)/aws4_request`)

// scopeOf reads the service and the region that a request was signed for.
func scopeOf(r *http.Request) (string, string) {
	if match := credentialScope.FindStringSubmatch(r.Header.Get("Authorization")); match != nil {
		return match[2], match[1]
	}
	return "", ""
}

// replay answers the plugin with the recorded exchanges, and keeps what it could not answer.
type replay struct {
	exact map[string]*exchange
	loose map[string][]*exchange
	// refuse names a service whose every request is answered as a refusal of the caller's identity, and none when it is empty.
	refuse string

	mu        sync.Mutex
	unmatched []string
	// answered holds the recorded response to each call that the replay answered, by "<service> <operation>", and refused counts the requests that it refused.
	answered map[string]string
	refused  int
}

func newReplay(all []exchange) *replay {
	p := &replay{
		exact: make(map[string]*exchange), loose: make(map[string][]*exchange), refuse: "", mu: sync.Mutex{}, unmatched: nil, answered: make(map[string]string), refused: 0,
	}
	for i := range all {
		exact, loose := all[i].keys()
		p.exact[exact] = &all[i]
		p.loose[loose] = append(p.loose[loose], &all[i])
	}
	return p
}

func (p *replay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	service, region := scopeOf(r)
	if p.refuse != "" && service == p.refuse {
		p.mu.Lock()
		p.refused++
		p.mu.Unlock()
		w.Header().Set("Content-Type", "text/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<ErrorResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><Error><Type>Sender</Type><Code>InvalidClientTokenId</Code>` +
			`<Message>The security token included in the request is invalid.</Message></Error><RequestId>replay</RequestId></ErrorResponse>`))
		return
	}
	exact, loose := requestKeys(service, region, r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Content-Type"), r.Header.Get("X-Amz-Target"), body)
	found := p.exact[exact]
	if found == nil {
		if candidates := p.loose[loose]; len(candidates) == 1 {
			found = candidates[0]
		}
	}
	if found == nil {
		p.mu.Lock()
		p.unmatched = append(p.unmatched, exact)
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"__type":"ReplayNoRecording","message":"no recorded exchange answers this request"}`))
		return
	}
	if found.Response.ContentType != "" {
		w.Header().Set("Content-Type", found.Response.ContentType)
	}
	answer := joinBody(found.Response.ContentType, found.Response.Body)
	p.mu.Lock()
	p.answered[found.Service+" "+found.Operation] = answer
	p.mu.Unlock()
	w.Header().Set("X-Amzn-Requestid", "replay")
	w.WriteHeader(found.Response.Status)
	_, _ = w.Write([]byte(answer))
}

// answeredWith returns what the replay answered to a call, and whether it answered it at all.
func (p *replay) answeredWith(service, operation string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	answer, ok := p.answered[service+" "+operation]
	return answer, ok
}

// recorder forwards every request of the plugin to the emulator and keeps the exchanges, as they are before they are scrubbed.
type recorder struct {
	upstream *url.URL
	client   *http.Client

	mu       sync.Mutex
	captured []exchange
	failures []string
}

func newRecorder(upstream *url.URL) *recorder {
	transport := &http.Transport{}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}
	transport.DisableCompression = true
	return &recorder{upstream: upstream, client: &http.Client{Transport: transport}, mu: sync.Mutex{}, captured: nil, failures: nil}
}

func (p *recorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	target := *p.upstream
	target.Path, target.RawQuery = r.URL.Path, r.URL.RawQuery
	forward, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	for name, values := range r.Header {
		switch strings.ToLower(name) {
		case "accept-encoding", "content-length", "connection":
			continue
		}
		forward.Header[name] = values
	}
	response, err := p.client.Do(forward) //nolint:gosec // G704: forwarding to the emulator is what recording is, and localURL has refused any host that is not on this machine.
	if err != nil {
		p.fail(fmt.Sprintf("%s %s: %v", r.Method, r.URL.Path, err))
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		p.fail(fmt.Sprintf("%s %s: %v", r.Method, r.URL.Path, err))
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	for name, values := range response.Header {
		if strings.EqualFold(name, "content-length") {
			continue
		}
		w.Header()[name] = values
	}
	w.WriteHeader(response.StatusCode)
	_, _ = w.Write(answer)

	service, region := scopeOf(r)
	contentType := r.Header.Get("Content-Type")
	target2 := r.Header.Get("X-Amz-Target")
	_, operation := canonicalBody(contentType, target2, body)
	captured := exchange{
		Service: service, Region: region, Operation: operation, Origin: originFloci, Note: "",
		Request: exchangeRequest{
			Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, ContentType: contentType, Target: target2,
			Body: splitBody(contentType, body),
		},
		Response: exchangeResponse{
			Status: response.StatusCode, ContentType: response.Header.Get("Content-Type"),
			Body: splitBody(response.Header.Get("Content-Type"), answer),
		},
	}
	p.mu.Lock()
	p.captured = append(p.captured, captured)
	p.mu.Unlock()
}

func (p *recorder) fail(message string) {
	p.mu.Lock()
	p.failures = append(p.failures, message)
	p.mu.Unlock()
}
