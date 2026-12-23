package desktop

import (
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// payloadRoot is the path of the payload route, and keyHeader the request header that carries the key of the session.
const (
	payloadRoot = "/_/signals"
	keyHeader   = "X-Omniview-Signals-Key"
)

// nothing is the body of every request of the route that is not answered with a payload.
const nothing = "not found\n"

// PayloadMiddleware serves GET /_/signals/<session>/<seq>: the payload that the session holds under the number, to a request that carries the session's key. It is middleware of
// the host's assets and no route of a Wails service. Every other request of the path, whatever is wrong with it, gets one answer, which says nothing of what is held. It takes
// every path under /_/signals, however it is written, and passes on every other.
func PayloadMiddleware(s *Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Cleaned, so that no spelling of the route is left to a handler that answers otherwise.
			cleaned := path.Clean("/" + r.URL.Path)
			if cleaned != payloadRoot && !strings.HasPrefix(cleaned, payloadRoot+"/") {
				next.ServeHTTP(w, r)
				return
			}
			s.servePayload(w, r)
		})
	}
}

// servePayload writes the answer under no lock: what it writes are bytes that nothing changes, whatever becomes of its session meanwhile. They are written as they are
// held, as Wails' writer has no WriteString and a string would be copied for each request.
func (s *Service) servePayload(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	status, contentType := http.StatusOK, "application/json"
	body, held := s.payload(r)
	if !held {
		status, contentType, body = http.StatusNotFound, "text/plain; charset=utf-8", []byte(nothing)
	}
	header.Set("Content-Type", contentType)
	header.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	// A reader that went away is told nothing further.
	_, _ = w.Write(body) //nolint:gosec // The body is the host's JSON or a fixed text, typed as such and never sniffed.
}

// payload is what the request asks for, when it may have it.
func (s *Service) payload(r *http.Request) ([]byte, bool) {
	keys := r.Header.Values(keyHeader)
	if r.Method != http.MethodGet || len(keys) != 1 {
		return nil, false
	}
	id, seq, ok := payloadPath(r)
	if !ok {
		return nil, false
	}
	// A session that is not there is compared with a key of the same length, as one that is there is.
	key, queue := strings.Repeat("\x00", base64.RawURLEncoding.EncodedLen(sessionKeyBytes)), (*Queue)(nil)
	s.mu.Lock()
	if found := s.sessions[id]; found != nil && !found.gone && found.key != "" {
		key, queue = found.key, found.queue
	}
	s.mu.Unlock()
	if subtle.ConstantTimeCompare([]byte(keys[0]), []byte(key)) != 1 || queue == nil {
		return nil, false
	}
	return queue.Held(seq)
}

// payloadPath reads the session and the number of a request, written in the one way that they are written: nothing encoded, nothing before or after, no query, and a number with
// no sign and no leading zero.
func payloadPath(r *http.Request) (string, uint64, bool) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return "", 0, false
	}
	rest, under := strings.CutPrefix(r.URL.EscapedPath(), payloadRoot+"/")
	id, number, two := strings.Cut(rest, "/")
	if !under || !two || !sessionID(id) || number == "" || number[0] < '1' || number[0] > '9' {
		return "", 0, false
	}
	seq, err := strconv.ParseUint(number, decimal, 64)
	return id, seq, err == nil
}
