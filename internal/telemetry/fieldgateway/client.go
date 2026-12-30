// Package fieldgateway sends OTLP batches through the install-authenticated ingest gateway.
package fieldgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/buildcredential"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
)

const (
	drop           time.Duration = -1
	maxResponse                  = 64 << 10
	requestTimeout               = 10 * time.Second
)

type registration struct {
	InstallID    string    `json:"install_id"`
	Token        string    `json:"token"`
	ExpiresAt    time.Time `json:"expires_at"`
	RefreshAfter time.Time `json:"refresh_after"`
}

// Client shares one registration and one in-flight request across all signals.
type Client struct {
	base        string
	ids         *identity.Store
	register    *http.Client
	upload      map[string]*http.Client
	profile     *http.Client
	gate        chan struct{}
	last        registration
	revoked     string
	bundleRetry time.Time
}

// New performs no disk or network I/O. Registration never passes through the sent ledger.
func New(base string, ids *identity.Store, target *sent.Target) *Client {
	if target == nil {
		target = new(sent.Target)
	}
	c := &Client{
		base:        strings.TrimRight(base, "/"),
		ids:         ids,
		register:    &http.Client{Timeout: requestTimeout, CheckRedirect: stopRedirect},
		upload:      make(map[string]*http.Client),
		profile:     &http.Client{Timeout: requestTimeout, CheckRedirect: stopRedirect},
		gate:        make(chan struct{}, 1),
		last:        registration{InstallID: "", Token: "", ExpiresAt: time.Time{}, RefreshAfter: time.Time{}},
		revoked:     "",
		bundleRetry: time.Time{},
	}
	for _, signal := range []string{sent.SignalTraces, sent.SignalMetrics, sent.SignalLogs} {
		client := sent.NewClient(target, signal)
		client.CheckRedirect = stopRedirect
		c.upload[signal] = client
	}
	return c
}

func stopRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Send posts one gzip-compressed OTLP protobuf. On failure a negative delay drops the batch,
// zero uses normal backoff and a positive delay is the gateway's minimum retry interval.
func (c *Client) Send(ctx context.Context, signal string, body []byte) (time.Duration, error) {
	if c.upload[signal] == nil {
		return drop, errors.New("field gateway: unsupported signal")
	}
	return c.exclusive(ctx, func(id string) (time.Duration, error) {
		b := batch{client: c, id: id, renewed: false, post: func(ctx context.Context, token string, body []byte) (*http.Response, error) {
			return c.post(ctx, signal, token, body)
		}}
		delay, err := b.send(ctx, body)
		if !errors.Is(err, errTooLarge) {
			return delay, err
		}
		left, right, ok := split(signal, body)
		if !ok {
			return drop, err
		}
		// Split only once. The spool retries the original batch on transient failure,
		// so delivery remains at least once if the second half fails.
		delay, err = b.send(ctx, left)
		if err != nil && !errors.Is(err, errTooLarge) {
			return delay, err
		}
		if wait, second := b.send(ctx, right); second != nil {
			return wait, second
		}
		return delay, err
	})
}

// exclusive serialises uploads across all signals and checks the install before fn runs.
func (c *Client) exclusive(ctx context.Context, fn func(id string) (time.Duration, error)) (time.Duration, error) {
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	id, err := c.ids.InstallID()
	if err != nil {
		return 0, err
	}
	if id == c.revoked {
		return drop, errors.New("field gateway: install revoked")
	}
	return fn(id)
}

// batch authenticates one upload; post sends it with the given bearer token.
type batch struct {
	client  *Client
	id      string
	renewed bool
	post    func(ctx context.Context, token string, body []byte) (*http.Response, error)
}

var errTooLarge = errors.New("field gateway: batch too large")

func (b *batch) send(ctx context.Context, body []byte) (time.Duration, error) {
	c := b.client
	token, expiry, current := c.ids.TokenFor(b.id)
	if !current {
		return drop, errors.New("field gateway: install changed")
	}
	now := time.Now()
	refresh := c.last.Token == token && !c.last.RefreshAfter.IsZero() && !now.Before(c.last.RefreshAfter)
	if token == "" || !expiry.After(now) || refresh {
		if delay, err := c.renew(ctx, b.id); err != nil {
			return delay, err
		}
		token = c.last.Token
	}
	for {
		resp, err := b.post(ctx, token, body)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusRequestEntityTooLarge:
			return drop, errTooLarge
		case http.StatusUnauthorized:
			if b.renewed {
				return c.result(b.id, resp)
			}
			b.renewed = true
			if delay, renewErr := c.renew(ctx, b.id); renewErr != nil {
				return delay, renewErr
			}
			token = c.last.Token
		default:
			return c.result(b.id, resp)
		}
	}
}

func (c *Client) renew(ctx context.Context, id string) (time.Duration, error) {
	body, err := json.Marshal(map[string]string{"install_id": id})
	if err != nil {
		return drop, err
	}
	resp, err := c.post(ctx, "", "", body)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if delay, failure := c.result(id, resp); failure != nil {
		return delay, failure
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return 0, err
	}
	var reg registration
	if len(data) > maxResponse || json.Unmarshal(data, &reg) != nil || reg.InstallID != id || reg.Token == "" || !reg.ExpiresAt.After(time.Now()) {
		return 0, errors.New("field gateway: invalid registration")
	}
	if err = ctx.Err(); err != nil {
		return 0, err
	}
	if err = c.ids.SetTokenFor(id, reg.Token, reg.ExpiresAt); err != nil {
		return 0, err
	}
	c.last = reg
	return 0, nil
}

func (c *Client) post(ctx context.Context, signal, token string, body []byte) (*http.Response, error) {
	client, path := c.register, "/v1/register"
	if signal != "" {
		client, path = c.upload[signal], "/v1/otlp/"+signal
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if signal == "" {
		req.Header.Set("Content-Type", "application/json")
		buildcredential.AddTo(req.Header)
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/x-protobuf")
		req.Header.Set("Content-Encoding", "gzip")
	}
	return client.Do(req)
}

func (c *Client) result(id string, resp *http.Response) (time.Duration, error) {
	status := resp.StatusCode
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		return 0, nil
	}
	err := fmt.Errorf("field gateway: HTTP %d", status)
	switch {
	case status == http.StatusForbidden:
		var empty registration
		c.revoked, c.last = id, empty
		return drop, errors.Join(err, c.ids.SetTokenFor(id, "", time.Time{}))
	case status == http.StatusTooManyRequests || status == http.StatusRequestTimeout || status >= http.StatusInternalServerError:
		const decimal, bits = 10, 32
		seconds, parseErr := strconv.ParseUint(resp.Header.Get("Retry-After"), decimal, bits)
		if parseErr == nil {
			return time.Duration(seconds) * time.Second, err
		}
		return 0, err
	default:
		return drop, err
	}
}
