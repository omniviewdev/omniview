package fieldgateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const maxProfileBody = 4 << 20

// profileDoer adapts Client to pyroscope.Config.HTTPClient.
type profileDoer struct {
	c        *Client
	lifetime context.Context
}

// ProfileClient returns an HTTP client for the Pyroscope SDK. Only the SDK's body,
// Content-Type and allow-listed query reach the fixed gateway profile endpoint. Nothing touches
// the ledger. Cancelling lifetime aborts waiting and in-flight uploads.
func (c *Client) ProfileClient(lifetime context.Context) interface {
	Do(*http.Request) (*http.Response, error)
} {
	return profileDoer{c: c, lifetime: lifetime}
}

func (d profileDoer) Do(req *http.Request) (*http.Response, error) {
	c := d.c
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	stop := context.AfterFunc(d.lifetime, cancel)
	defer stop()
	if req.Body == nil {
		return nil, errors.New("field gateway: empty profile")
	}
	if err := d.lifetime.Err(); err != nil {
		_ = req.Body.Close()
		return nil, err
	}
	for key := range req.URL.Query() {
		switch key {
		case "name", "from", "until", "format", "sampleRate", "spyName", "units", "aggregationType":
			continue
		default:
			_ = req.Body.Close()
			return nil, fmt.Errorf("field gateway: unsupported profile query %q", key)
		}
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, maxProfileBody+1))
	_ = req.Body.Close()
	if err != nil {
		return nil, err
	}
	if len(body) > maxProfileBody {
		return nil, errors.New("field gateway: profile too large")
	}
	query, contentType := req.URL.RawQuery, req.Header.Get("Content-Type")
	_, err = c.exclusive(ctx, func(id string) (time.Duration, error) {
		b := batch{client: c, id: id, renewed: false, post: func(ctx context.Context, token string, body []byte) (*http.Response, error) {
			out, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/profiles/ingest", bytes.NewReader(body))
			if reqErr != nil {
				return nil, reqErr
			}
			out.URL.RawQuery = query
			out.Header.Set("Authorization", "Bearer "+token)
			out.Header.Set("Content-Type", contentType)
			resp, sendErr := c.profile.Do(out)
			if sendErr == nil && resp.StatusCode > http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
				_ = resp.Body.Close()
				return nil, fmt.Errorf("field gateway: profile HTTP %d", resp.StatusCode)
			}
			return resp, sendErr
		}}
		return b.send(ctx, body)
	})
	if err != nil {
		return nil, err
	}
	return &http.Response{
		Status: "200 OK", StatusCode: http.StatusOK, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: make(http.Header), Body: http.NoBody, Request: req,
	}, nil
}
