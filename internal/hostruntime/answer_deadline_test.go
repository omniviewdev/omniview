package hostruntime

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAnAnswerIsLimitedFromItsFirstByteOn(t *testing.T) {
	const limit = 200 * time.Millisecond
	ended := make(chan error, 1)
	server := httptest.NewUnstartedServer(answerDeadline(limit)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("flood") != "" {
			_, err := w.Write(make([]byte, 64<<20))
			ended <- err
			return
		}
		time.Sleep(3 * limit)
		_, _ = io.WriteString(w, "answer")
	})))
	server.Config.WriteTimeout = limit
	server.Start()
	defer server.Close()

	for _, path := range []string{runtimeCallPath, "/other"} {
		answer := ""
		response, err := http.Post(server.URL+path, "application/json", http.NoBody)
		if err == nil {
			body, _ := io.ReadAll(response.Body)
			require.NoError(t, response.Body.Close())
			answer = string(body)
		}
		if path == runtimeCallPath {
			require.Equal(t, "answer", answer, "a call may take longer than the limit")
		} else {
			require.Empty(t, answer, "what is no call keeps the limit of the server")
		}
	}

	client, err := net.Dial("tcp", server.Listener.Addr().String())
	require.NoError(t, err)
	defer func() { _ = client.Close() }()
	_, err = io.WriteString(client, "POST "+runtimeCallPath+" HTTP/1.1\r\nHost: localhost\r\nFlood: yes\r\nContent-Length: 0\r\n\r\n")
	require.NoError(t, err)
	select {
	case err = <-ended:
		require.Error(t, err, "a client that does not read is let go")
	case <-time.After(5 * time.Second):
		t.Fatal("a client that does not read holds the call")
	}
}
