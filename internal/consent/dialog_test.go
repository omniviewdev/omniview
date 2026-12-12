//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

const (
	allowedWindowID    = 7
	allowedWindowStamp = "7"
	testArguments      = `{"number":9007199254740993}`
	validAnswer        = `{"challenge":"private-nonce","approved":true}`
)

func newTestDialog(ctx context.Context) *dialog {
	assets := fstest.MapFS{
		"consent.html":            {Data: []byte("consent")},
		"assets/consent/entry.js": {Data: []byte("trusted entry")},
		"index.html":              {Data: []byte("host shell")},
		"wails/runtime.js":        {Data: []byte("public runtime")},
	}
	d := newDialog(ctx, assets, prompt{
		Request:   actions.Confirmation{ID: "request", ArgumentsJSON: testArguments},
		Challenge: "private-nonce",
		Deadline:  time.Now().Add(time.Minute),
	})
	d.bindWindow(allowedWindowID)
	return d
}

func call(d *dialog, method, route, stamp, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, route, strings.NewReader(body))
	r.Header.Set(nativeWindowID, stamp)
	r.Header.Set("X-Wails-Window-Name", "action-consent")
	r.Header.Set("Content-Type", jsonContentType)
	r.Header.Set("Origin", consentOrigin)
	w := httptest.NewRecorder()
	d.ServeHTTP(w, r)
	return w
}

func issueTestPrompt(t *testing.T, d *dialog) {
	t.Helper()
	require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
	require.Equal(t, http.StatusOK, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
}

func TestForeignConsentWindowCannotReadOrAnswer(t *testing.T) {
	d := newTestDialog(t.Context())
	require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
	for _, stamp := range []string{"", "100"} {
		read := call(d, http.MethodGet, requestPath, stamp, "")
		require.Equal(t, http.StatusForbidden, read.Code)
		require.Empty(t, read.Body.String())
		require.Equal(t, http.StatusForbidden, call(d, http.MethodPost, answerPath, stamp, validAnswer).Code)
	}
	read := call(d, http.MethodGet, requestPath, allowedWindowStamp, "")
	require.Equal(t, http.StatusOK, read.Code)
	require.Equal(t, "no-store", read.Header().Get("Cache-Control"))
	var req prompt
	require.NoError(t, json.Unmarshal(read.Body.Bytes(), &req))
	require.Equal(t, testArguments, req.Request.ArgumentsJSON)
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
	require.True(t, *d.proof().Answer.Approved)
}

func TestConsentDecisionRequiresChallengeAndCannotReplay(t *testing.T) {
	d := newTestDialog(t.Context())
	issueTestPrompt(t, d)
	require.Equal(t, http.StatusForbidden, call(d, http.MethodPost, answerPath, allowedWindowStamp,
		`{"challenge":"foreign-nonce","approved":true}`).Code)
	require.Equal(t, http.StatusForbidden, call(d, http.MethodPost, answerPath, allowedWindowStamp,
		`{"challenge":"private-nonce"}`).Code)
	require.Equal(t, http.StatusBadRequest, call(d, http.MethodPost, answerPath, allowedWindowStamp,
		validAnswer+validAnswer).Code)
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp,
		`{"challenge":"private-nonce","approved":false}`).Code)
	require.Equal(t, http.StatusGone, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
	require.Equal(t, http.StatusGone, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
	require.False(t, *d.proof().Answer.Approved)
}

func TestConsentCloseAndExpiryRevoke(t *testing.T) {
	t.Run("close", func(t *testing.T) {
		d := newTestDialog(t.Context())
		d.revoke()
		require.Equal(t, http.StatusGone, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
		require.False(t, *d.proof().Answer.Approved)
	})
	t.Run("expired before timer fires", func(t *testing.T) {
		d := newTestDialog(t.Context())
		d.prompt.Deadline = time.Now().Add(-time.Second)
		require.Equal(t, http.StatusGone, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
	})
	t.Run("cancelled after answer", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		d := newTestDialog(ctx)
		issueTestPrompt(t, d)
		require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
		cancel()
		require.False(t, *d.proof().Answer.Approved)
	})
}

func TestConsentCannotIssuePromptToReplacementDocument(t *testing.T) {
	d := newTestDialog(t.Context())
	require.Equal(t, http.StatusGone, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
	require.Equal(t, http.StatusGone, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
	issueTestPrompt(t, d)

	second := call(d, http.MethodGet, requestPath, allowedWindowStamp, "")
	require.Equal(t, http.StatusGone, second.Code)
	require.Empty(t, second.Body.String())
	require.Equal(t, http.StatusGone, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
	require.Equal(t, http.StatusGone, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
	require.False(t, *d.proof().Answer.Approved)
}

func TestConsentRejectsForeignOriginInExactWindow(t *testing.T) {
	d := newTestDialog(t.Context())
	issueTestPrompt(t, d)
	r := httptest.NewRequest(http.MethodPost, answerPath, strings.NewReader(validAnswer))
	r.Header.Set(nativeWindowID, allowedWindowStamp)
	r.Header.Set("Content-Type", jsonContentType)
	r.Header.Set("Origin", "https://foreign.example")
	w := httptest.NewRecorder()
	d.ServeHTTP(w, r)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
}

func TestConsentPageCannotReachHostAssets(t *testing.T) {
	d := newTestDialog(t.Context())
	for _, url := range []string{"/", "/index.html", "/wails/runtime.js", "/assets/consent/../../index.html", "/consent.html?proxy=1"} {
		require.Equal(t, http.StatusNotFound, call(d, http.MethodGet, url, allowedWindowStamp, "").Code, url)
	}
	page := call(d, http.MethodGet, documentPath, allowedWindowStamp, "")
	require.Equal(t, http.StatusOK, page.Code)
	require.Equal(t, "consent", page.Body.String())
	require.Contains(t, page.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'")
	script := call(d, http.MethodGet, "/assets/consent/entry.js", allowedWindowStamp, "")
	require.Equal(t, http.StatusOK, script.Code)
	require.Equal(t, "trusted entry", script.Body.String())
}

func TestLossOfParentRevokesConsent(t *testing.T) {
	input, parent := io.Pipe()
	defer func() { _ = input.Close() }()
	d := newTestDialog(t.Context())
	ctx, cancel := promptContext(d.prompt, input)
	defer cancel()
	d.ctx = ctx
	require.NoError(t, parent.Close())
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("losing the request pipe did not revoke consent")
	}
	require.Equal(t, http.StatusGone, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
}
