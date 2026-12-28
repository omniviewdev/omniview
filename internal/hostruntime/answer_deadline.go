package hostruntime

import (
	"net/http"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	runtimeCallPath = "/wails/runtime"
	// answerLimit is how long a client of the server build has to take a response.
	answerLimit = 30 * time.Second
)

// LimitServerAnswers is for the server build. A client has answerLimit to take a response, a call of the window from the first byte of its answer on.
func LimitServerAnswers(options *application.Options) {
	options.Server.WriteTimeout = answerLimit
	options.Assets.Middleware = application.ChainMiddleware(answerDeadline(answerLimit), options.Assets.Middleware)
}

// answerDeadline gives the answer to a call of the window as long as limit to be written, from its first byte on. A server's own write
// limit counts from the request, and a call may take long before it answers: the start of a connection waits for a person who logs in.
func answerDeadline(limit time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != runtimeCallPath {
				next.ServeHTTP(w, r)
				return
			}
			answer := &answerWriter{ResponseWriter: w, connection: http.NewResponseController(w), limit: limit, begun: false}
			_ = answer.connection.SetWriteDeadline(time.Time{})
			next.ServeHTTP(answer, r)
			answer.begin()
		})
	}
}

type answerWriter struct {
	http.ResponseWriter
	connection *http.ResponseController
	limit      time.Duration
	begun      bool
}

func (w *answerWriter) begin() {
	if !w.begun {
		w.begun = true
		_ = w.connection.SetWriteDeadline(time.Now().Add(w.limit))
	}
}

func (w *answerWriter) WriteHeader(status int) {
	w.begin()
	w.ResponseWriter.WriteHeader(status)
}

func (w *answerWriter) Write(data []byte) (int, error) {
	w.begin()
	return w.ResponseWriter.Write(data)
}

// Unwrap is for http.ResponseController.
func (w *answerWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
