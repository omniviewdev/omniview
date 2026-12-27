//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

const (
	allowedWindowID    = 7
	allowedWindowStamp = "7"
	testArguments      = `{"number":9007199254740993}`
	validAnswer        = `{"challenge":"private-nonce","approved":true}`
	// A page that has no height to report still sends the object.
	noSize = `{}`
)

// newWarmTestDialog is a dialog as a warm child has it before any prompt.
func newWarmTestDialog(ctx context.Context) *dialog {
	assets := fstest.MapFS{
		"consent.html":            {Data: []byte("consent")},
		"assets/consent/entry.js": {Data: []byte("trusted entry")},
		"index.html":              {Data: []byte("host shell")},
		"wails/runtime.js":        {Data: []byte("public runtime")},
	}
	d := newDialog(ctx, assets)
	d.bindWindow(allowedWindowID)
	return d
}

func testFrame() promptFrame {
	return promptFrame{prompt: prompt{
		Request:   access.Confirmation{ID: "request", ArgumentsJSON: testArguments},
		Challenge: "private-nonce",
		Deadline:  time.Now().Add(time.Minute),
		Theme:     Theme{Fixed: "light", Dark: "", Light: ""},
	}, Anchor: nil}
}

func newTestDialog(ctx context.Context) *dialog {
	d := newWarmTestDialog(ctx)
	d.arm(testFrame())
	return d
}

func call(d *dialog, method, route, stamp, body string) *httptest.ResponseRecorder {
	return callContext(context.Background(), d, method, route, stamp, body)
}

func callContext(ctx context.Context, d *dialog, method, route, stamp, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(ctx, method, route, strings.NewReader(body))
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
	synctest.Test(t, func(t *testing.T) {
		input, parent := io.Pipe()
		d := newWarmTestDialog(t.Context())
		go d.receive(input)
		body, err := encodePayload(testFrame(), maxPromptBytes)
		require.NoError(t, err)
		require.NoError(t, writePacket(parent, body))
		synctest.Wait()
		require.True(t, d.isArmed())
		require.NoError(t, d.ctx.Err())

		require.NoError(t, parent.Close())
		synctest.Wait()
		require.Error(t, d.ctx.Err(), "losing the request pipe did not revoke consent")
		require.Equal(t, http.StatusGone, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
	})
}

func TestThePersonCanAskForTheWindowOfAnOpenQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		input, parent := io.Pipe()
		d := newWarmTestDialog(t.Context())
		raised := 0
		d.onRaise = func() { raised++ }
		go d.receive(input)
		body, err := encodePayload(testFrame(), maxPromptBytes)
		require.NoError(t, err)
		require.NoError(t, writePacket(parent, body))
		for _, question := range []string{testFrame().Request.ID, "another", testFrame().Request.ID} {
			_, err = parent.Write(raiseOf(question))
			require.NoError(t, err)
		}
		synctest.Wait()
		require.Equal(t, 2, raised, "for its own question alone")
		require.NoError(t, d.ctx.Err())
		require.Equal(t, pending, d.decision, "to be seen answers nothing")

		go func() { _ = writePacket(parent, body) }()
		synctest.Wait()
		require.Error(t, d.ctx.Err(), "another prompt revokes")
		require.NoError(t, input.Close())
		require.Equal(t, 2, raised)
	})
}

func TestExtraParentInputRevokesConsent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		input, parent := io.Pipe()
		d := newWarmTestDialog(t.Context())
		go d.receive(input)
		body, err := encodePayload(testFrame(), maxPromptBytes)
		require.NoError(t, err)
		require.NoError(t, writePacket(parent, body))
		synctest.Wait()
		require.NoError(t, d.ctx.Err())

		_, err = parent.Write([]byte{'x'})
		require.NoError(t, err)
		synctest.Wait()
		require.Error(t, d.ctx.Err(), "a second frame must never be read as another prompt")
	})
}

func TestChildOnlyArmsAFrameItMayShow(t *testing.T) {
	valid := testFrame()
	for name, frame := range map[string]func(*promptFrame){
		"no challenge": func(f *promptFrame) { f.Challenge = "" },
		"no request":   func(f *promptFrame) { f.Request.ID = "" },
		"expired":      func(f *promptFrame) { f.Deadline = time.Now().Add(-time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				input, parent := io.Pipe()
				d := newWarmTestDialog(t.Context())
				go d.receive(input)
				bad := valid
				frame(&bad)
				body, err := encodePayload(bad, maxPromptBytes)
				require.NoError(t, err)
				require.NoError(t, writePacket(parent, body))
				synctest.Wait()
				require.False(t, d.isArmed())
				require.Error(t, d.ctx.Err(), "a prompt that cannot be shown must end the child")
			})
		})
	}
	t.Run("unknown field", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			input, parent := io.Pipe()
			d := newWarmTestDialog(t.Context())
			go d.receive(input)
			require.NoError(t, writePacket(parent, []byte(`{"request":{"id":"request"},"challenge":"nonce","extra":true}`)))
			synctest.Wait()
			require.False(t, d.isArmed())
			require.Error(t, d.ctx.Err())
		})
	})
}

func TestWarmDialogEndsWhenTheParentGoesBeforeAPrompt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		input, parent := io.Pipe()
		d := newWarmTestDialog(t.Context())
		go d.receive(input)
		synctest.Wait()
		require.NoError(t, d.ctx.Err())
		require.NoError(t, parent.Close())
		synctest.Wait()
		require.Error(t, d.ctx.Err())
		require.False(t, d.isArmed())
	})
}

func TestWarmDialogHoldsTheRequestUntilItsPrompt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newWarmTestDialog(t.Context())
		// The window's document loads while the host still has no prompt.
		require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
		read := make(chan *httptest.ResponseRecorder, 1)
		go func() { read <- call(d, http.MethodGet, requestPath, allowedWindowStamp, "") }()
		synctest.Wait()
		require.Empty(t, read, "the page's read must wait for the prompt")
		select {
		case <-d.ready:
			t.Fatal("the window may not be shown before the page has its prompt")
		default:
		}

		d.arm(testFrame())
		answered := <-read
		require.Equal(t, http.StatusOK, answered.Code)
		var given prompt
		require.NoError(t, json.Unmarshal(answered.Body.Bytes(), &given))
		require.Equal(t, "private-nonce", given.Challenge)
		require.Equal(t, testArguments, given.Request.ArgumentsJSON)
		<-d.ready
		require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
	})
}

func TestWarmDialogNeverShowsThePromptToAFirstReaderOfAReplacedDocument(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newWarmTestDialog(t.Context())
		require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
		read := make(chan *httptest.ResponseRecorder, 1)
		go func() { read <- call(d, http.MethodGet, requestPath, allowedWindowStamp, "") }()
		synctest.Wait()

		// A second document revokes the first, and its waiting read with it.
		require.Equal(t, http.StatusGone, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
		waiting := <-read
		require.Equal(t, http.StatusGone, waiting.Code)
		require.Empty(t, waiting.Body.String())
		d.arm(testFrame())
		require.Equal(t, http.StatusGone, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
		require.False(t, *d.proof().Answer.Approved)
	})
}

func TestWarmDialogReadEndsWithItsChildOrItsPage(t *testing.T) {
	t.Run("child ends", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newWarmTestDialog(t.Context())
			require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
			read := make(chan *httptest.ResponseRecorder, 1)
			go func() { read <- call(d, http.MethodGet, requestPath, allowedWindowStamp, "") }()
			synctest.Wait()
			d.stop()
			waiting := <-read
			require.Equal(t, http.StatusGone, waiting.Code)
			require.Empty(t, waiting.Body.String())
		})
	})
	t.Run("page abandons the read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newWarmTestDialog(t.Context())
			require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
			ctx, abandon := context.WithCancel(t.Context())
			read := make(chan *httptest.ResponseRecorder, 1)
			go func() { read <- callContext(ctx, d, http.MethodGet, requestPath, allowedWindowStamp, "") }()
			synctest.Wait()
			abandon()
			require.Empty(t, (<-read).Body.String())
			// Nothing was issued to the page that went away.
			d.arm(testFrame())
			require.Equal(t, http.StatusOK, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
		})
	})
}

func TestRenderedSignalCountsOnceAndOnlyAfterThePromptWasServed(t *testing.T) {
	d := newTestDialog(t.Context())
	require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
	// The document's own first mount can say it before the prompt is served.
	require.Equal(t, http.StatusGone, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
	select {
	case <-d.rendered:
		t.Fatal("a signal from before the prompt was served must not count")
	default:
	}

	require.Equal(t, http.StatusOK, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
	<-d.rendered
	require.Equal(t, http.StatusGone, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
	// Drawing the prompt decides nothing.
	require.Equal(t, pending, d.decision)
}

func sizeBody(height float64) string {
	return fmt.Sprintf(`{"height":%v}`, height)
}

func TestRenderedSignalCarriesTheContentHeight(t *testing.T) {
	for name, test := range map[string]struct {
		body   string
		height int
	}{
		"a height":              {sizeBody(412.2), 413},
		"a whole height":        {sizeBody(300), 300},
		"no height":             {noSize, 0},
		"zero":                  {sizeBody(0), 0},
		"negative":              {sizeBody(-40), 0},
		"far beyond any window": {sizeBody(1e12), maxReportedHeight},
	} {
		t.Run(name, func(t *testing.T) {
			d := newTestDialog(t.Context())
			resizes := 0
			d.onResize = func() { resizes++ }
			issueTestPrompt(t, d)
			require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, test.body).Code)
			require.Equal(t, test.height, d.contentHeight())
			// A window shown before its page said how tall it is has to hear it afterwards.
			require.Equal(t, test.height > 0, resizes == 1)
		})
	}
}

func TestRenderedSignalNeedsAnObjectBody(t *testing.T) {
	for name, body := range map[string]string{
		"empty": "", "not json": "tall", "an array": "[300]", "a string height": `{"height":"300"}`,
		"unknown field": `{"height":300,"width":500}`, "two objects": noSize + noSize,
	} {
		t.Run(name, func(t *testing.T) {
			d := newTestDialog(t.Context())
			issueTestPrompt(t, d)
			require.Equal(t, http.StatusBadRequest, call(d, http.MethodPost, renderedPath, allowedWindowStamp, body).Code)
			// A refused signal neither counts nor uses up the one that will.
			require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
		})
	}
}

func TestResizeIsTakenAsOftenAsThePageSendsItButOnlyForAServedPrompt(t *testing.T) {
	d := newTestDialog(t.Context())
	resizes := 0
	d.onResize = func() { resizes++ }
	require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
	// Before the prompt was served there is nothing to size.
	require.Equal(t, http.StatusGone, call(d, http.MethodPost, resizePath, allowedWindowStamp, sizeBody(400)).Code)
	require.Zero(t, d.contentHeight())
	require.Zero(t, resizes)

	require.Equal(t, http.StatusOK, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, resizePath, allowedWindowStamp, sizeBody(400)).Code)
	require.Equal(t, 400, d.contentHeight())
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, resizePath, allowedWindowStamp, sizeBody(250.5)).Code)
	require.Equal(t, 251, d.contentHeight(), "the latest height is the one that counts")
	require.Equal(t, 2, resizes)

	// A resize after the first signal does not undo it, and the signal still counts.
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
	require.Equal(t, 251, d.contentHeight(), "a page that names no height keeps the last one")
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, resizePath, allowedWindowStamp, sizeBody(300)).Code)

	// Once answered, nothing may move the window the host is closing.
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
	require.Equal(t, http.StatusGone, call(d, http.MethodPost, resizePath, allowedWindowStamp, sizeBody(500)).Code)
	require.Equal(t, 300, d.contentHeight())
	require.Equal(t, 3, resizes)
}

func TestResizeIsRefusedFromAnotherWindowOrOriginOrWithoutAHeight(t *testing.T) {
	d := newTestDialog(t.Context())
	resized := false
	d.onResize = func() { resized = true }
	issueTestPrompt(t, d)
	for _, stamp := range []string{"", "100"} {
		require.Equal(t, http.StatusForbidden, call(d, http.MethodPost, resizePath, stamp, sizeBody(400)).Code)
	}
	foreign := httptest.NewRequest(http.MethodPost, resizePath, strings.NewReader(sizeBody(400)))
	foreign.Header.Set(nativeWindowID, allowedWindowStamp)
	foreign.Header.Set("Content-Type", jsonContentType)
	foreign.Header.Set("Origin", "https://foreign.example")
	w := httptest.NewRecorder()
	d.ServeHTTP(w, foreign)
	require.Equal(t, http.StatusForbidden, w.Code)

	for name, body := range map[string]string{
		"no height": noSize, "zero": sizeBody(0), "negative": sizeBody(-1), "not json": "tall", "unknown field": `{"height":400,"top":0}`,
	} {
		require.Equal(t, http.StatusBadRequest, call(d, http.MethodPost, resizePath, allowedWindowStamp, body).Code, name)
	}
	require.Zero(t, d.contentHeight())
	require.False(t, resized, "a refused resize must not move the window")
}

func TestResizeAfterTheDeadlineIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newWarmTestDialog(t.Context())
		require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
		d.arm(testFrame())
		require.Equal(t, http.StatusOK, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, http.StatusGone, call(d, http.MethodPost, resizePath, allowedWindowStamp, sizeBody(400)).Code)
	})
}

func TestRenderedSignalIsRefusedFromAnotherWindowOrOrigin(t *testing.T) {
	d := newTestDialog(t.Context())
	issueTestPrompt(t, d)
	for _, stamp := range []string{"", "100"} {
		require.Equal(t, http.StatusForbidden, call(d, http.MethodPost, renderedPath, stamp, noSize).Code)
	}
	foreign := httptest.NewRequest(http.MethodPost, renderedPath, nil)
	foreign.Header.Set(nativeWindowID, allowedWindowStamp)
	foreign.Header.Set("Origin", "https://foreign.example")
	w := httptest.NewRecorder()
	d.ServeHTTP(w, foreign)
	require.Equal(t, http.StatusForbidden, w.Code)
	select {
	case <-d.rendered:
		t.Fatal("a refused signal must not show the window")
	default:
	}
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
}

func TestWindowWaitsForTheRenderedSignalOnlyBriefly(t *testing.T) {
	serve := func(t *testing.T, d *dialog) {
		t.Helper()
		require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)
		d.arm(testFrame())
		require.Equal(t, http.StatusOK, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
	}
	waiting := func(d *dialog) <-chan bool {
		shown := make(chan bool, 1)
		go func() { shown <- d.awaitRendered() }()
		return shown
	}
	t.Run("page says it drew the prompt", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newWarmTestDialog(t.Context())
			started := time.Now()
			shown := waiting(d)
			serve(t, d)
			synctest.Wait()
			require.Empty(t, shown, "the window must wait for the page")
			require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
			require.True(t, <-shown)
			require.Equal(t, started, time.Now(), "a page that says so must not wait out the grace")
		})
	})
	// A busy machine draws late, within half a second: a window shown ahead of it stands empty and then changes its size.
	t.Run("page draws late", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newWarmTestDialog(t.Context())
			shown := waiting(d)
			serve(t, d)
			time.Sleep(500 * time.Millisecond)
			synctest.Wait()
			require.Empty(t, shown, "the window waits for the first content")
			require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
			require.True(t, <-shown)
		})
	})
	t.Run("page never says so", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newWarmTestDialog(t.Context())
			shown := waiting(d)
			// The grace does not run while there is no prompt to draw.
			time.Sleep(time.Hour)
			synctest.Wait()
			require.Empty(t, shown)

			serve(t, d)
			served := time.Now()
			time.Sleep(renderGrace - time.Nanosecond)
			synctest.Wait()
			require.Empty(t, shown, "the window must hold until the grace ends")
			time.Sleep(time.Nanosecond)
			require.True(t, <-shown)
			require.Equal(t, served.Add(renderGrace), time.Now())
		})
	})
	t.Run("dialog ends first", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newWarmTestDialog(t.Context())
			serve(t, d)
			shown := waiting(d)
			synctest.Wait()
			require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
			require.False(t, <-shown, "an answered dialog must not be shown")
		})
	})
	t.Run("child ends first", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newWarmTestDialog(t.Context())
			shown := waiting(d)
			synctest.Wait()
			d.stop()
			require.False(t, <-shown)
		})
	})
}

func TestWarmDialogServesAndAcceptsNothingBeforeItsPrompt(t *testing.T) {
	d := newWarmTestDialog(t.Context())
	// Without the document first, a read is refused at once, not held.
	require.Equal(t, http.StatusGone, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
	require.Equal(t, http.StatusGone, call(d, http.MethodPost, answerPath, allowedWindowStamp, `{"challenge":"","approved":true}`).Code)
	require.False(t, d.isArmed())
	d.mu.Lock()
	require.False(t, d.issued)
	require.Equal(t, pending, d.decision)
	d.mu.Unlock()
}

func TestPromptDeadlineStartsAtItsArrivalNotTheChildsStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newWarmTestDialog(t.Context())
		// A warm child may wait for hours; that is not the prompt's time.
		time.Sleep(3 * time.Hour)
		require.NoError(t, d.ctx.Err())
		require.Equal(t, http.StatusOK, call(d, http.MethodGet, documentPath, allowedWindowStamp, "").Code)

		d.arm(testFrame())
		require.Equal(t, http.StatusOK, call(d, http.MethodGet, requestPath, allowedWindowStamp, "").Code)
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Error(t, d.ctx.Err(), "the prompt's deadline must end the dialog")
		require.Equal(t, http.StatusGone, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
		require.False(t, *d.proof().Answer.Approved)
	})
}

func TestConsentWindowCentersOverTheHostAndStaysOnScreen(t *testing.T) {
	screen := application.Rect{X: 0, Y: 0, Width: 1920, Height: 1080}
	const width, height = 460, 300
	for name, test := range map[string]struct {
		host application.Rect
		area application.Rect
		x, y int
	}{
		"centered":             {application.Rect{X: 100, Y: 100, Width: 800, Height: 600}, screen, 270, 250},
		"host smaller":         {application.Rect{X: 500, Y: 500, Width: 200, Height: 100}, screen, 370, 400},
		"host off the left":    {application.Rect{X: -300, Y: 100, Width: 800, Height: 600}, screen, 0, 250},
		"host off the bottom":  {application.Rect{X: 100, Y: 900, Width: 800, Height: 600}, screen, 270, 780},
		"host off the right":   {application.Rect{X: 1700, Y: 100, Width: 800, Height: 600}, screen, 1460, 250},
		"screen above primary": {application.Rect{X: 0, Y: -900, Width: 1000, Height: 800}, application.Rect{X: 0, Y: -1080, Width: 1920, Height: 1080}, 270, -650},
		"area smaller":         {application.Rect{X: 0, Y: 0, Width: 800, Height: 600}, application.Rect{X: 10, Y: 20, Width: 300, Height: 200}, 10, 20},
	} {
		t.Run(name, func(t *testing.T) {
			x, y := centered(test.host, test.area, width, height)
			require.Equal(t, test.x, x)
			require.Equal(t, test.y, y)
		})
	}
}

func TestConsentWindowFitsItsContentWithinTheRangeAndTheScreen(t *testing.T) {
	screen := application.Rect{X: 0, Y: 25, Width: 1920, Height: 1055}
	for name, test := range map[string]struct {
		top, content int
		area         application.Rect
		wantTop      int
		wantHeight   int
	}{
		"as tall as the content":         {200, 380, screen, 200, 380},
		"content shorter than a window":  {200, 90, screen, 200, windowMinHeight},
		"content taller than a window":   {200, 2000, screen, 200, windowMaxHeight},
		"room below is short":            {800, 560, screen, 800, 280},
		"room below is shorter than min": {980, 560, screen, 860, windowMinHeight},
		"top above the area":             {0, 400, screen, 0, 400},
		"area shorter than the minimum":  {30, 400, application.Rect{X: 0, Y: 25, Width: 800, Height: 200}, 25, 200},
		"screen above the primary":       {-900, 400, application.Rect{X: 0, Y: -1080, Width: 1920, Height: 1055}, -900, 400},
	} {
		t.Run(name, func(t *testing.T) {
			top, height := fitted(test.top, test.content, test.area)
			require.Equal(t, test.wantHeight, height)
			require.Equal(t, test.wantTop, top)
		})
	}
}

func TestAWindowThatAPersonSizedKeepsItsSize(t *testing.T) {
	given := givenSize{width: windowWidth, height: 340, before: 300}
	for name, test := range map[string]struct {
		width, height int
		byHand        bool
	}{
		"as the host gave it":           {windowWidth, 340, false},
		"rounded on a scaled screen":    {windowWidth - 1, 341, false},
		"the platform has not grown it": {windowWidth, 300, false},
		"taller":                        {windowWidth, 500, true},
		"wider":                         {600, 340, true},
		"taller by less than one line":  {windowWidth, 345, true},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, test.byHand, given.byHand(application.Rect{X: 0, Y: 0, Width: test.width, Height: test.height}))
		})
	}
}

func TestFirstShowIsAtTheHeightTheContentNeeds(t *testing.T) {
	screen := application.Rect{X: 0, Y: 0, Width: 1920, Height: 1080}
	for content, want := range map[int]int{100: windowMinHeight, 340: 340, 9999: windowMaxHeight} {
		require.Equal(t, want, heightFor(content, screen))
	}
	// No screen gives the window more than it has to show in.
	require.Equal(t, 150, heightFor(400, application.Rect{X: 0, Y: 0, Width: 800, Height: 150}))
}

func TestAFollowedPageSaysThatItLivesAndHearsWhatChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newWarmTestDialog(t.Context())
		beats := 0
		d.beat = func() { beats++ }
		alive := func() *httptest.ResponseRecorder { return call(d, http.MethodPost, alivePath, allowedWindowStamp, "") }
		frame := testFrame()
		frame.Followed = true
		d.arm(frame)
		issueTestPrompt(t, d)
		require.Equal(t, http.StatusGone, alive().Code, "a page that drew nothing shows nothing")
		require.Zero(t, beats)
		require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
		begun := time.Now()
		require.Equal(t, http.StatusNoContent, alive().Code)
		require.Equal(t, aliveInterval, time.Since(begun))
		require.Equal(t, 1, beats)

		d.follow(access.EndChange{Raise: false, Title: "Quit and stop 2 running activities?", Operations: []access.EndedOperation{{Title: "a", State: "Running", Plugin: "p", Where: ""}}})
		answer := alive()
		require.Equal(t, http.StatusOK, answer.Code)
		require.JSONEq(t, `{"title":"Quit and stop 2 running activities?","operations":[{"title":"a","state":"Running","plugin":"p"}]}`, answer.Body.String())

		d.follow(access.EndChange{Raise: false, Title: "Quit and stop 3 running activities?", Operations: nil})
		require.Equal(t, http.StatusTooEarly, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code, "a yes to a list that the page has not heard is another one")
		gone, leave := context.WithCancel(t.Context())
		leave()
		callContext(gone, d, http.MethodPost, alivePath, allowedWindowStamp, "")
		require.Contains(t, alive().Body.String(), "3 running", "a request that the page gave up takes no change with it")
		d.invalidate()
		var output bytes.Buffer
		d.report(&output)
		require.Empty(t, output.Bytes(), "a page that is gone is no answer of the person")
	})
}

func TestAPageThatIsNotFollowedHasNoSignsOfLife(t *testing.T) {
	d := newTestDialog(t.Context())
	issueTestPrompt(t, d)
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
	require.Equal(t, http.StatusGone, call(d, http.MethodPost, alivePath, allowedWindowStamp, "").Code)
}

// A raise puts the window under whatever the person was pressing: what they press then was not meant for it.
func TestARaiseHoldsBackEveryAnswerForTheGuard(t *testing.T) {
	const guard = 700 * time.Millisecond
	for _, answer := range []string{validAnswer, `{"challenge":"private-nonce","approved":false}`} {
		synctest.Test(t, func(t *testing.T) {
			input, parent := io.Pipe()
			defer func() { _ = input.Close() }()
			d := newWarmTestDialog(t.Context())
			d.onRaise = func() {}
			go d.receive(input)
			body, err := encodePayload(testFrame(), maxPromptBytes)
			require.NoError(t, err)
			require.NoError(t, writePacket(parent, body))
			synctest.Wait()
			issueTestPrompt(t, d)
			time.Sleep(time.Second)
			_, err = parent.Write(raiseOf(testFrame().Request.ID))
			require.NoError(t, err)
			synctest.Wait()

			time.Sleep(guard - time.Millisecond)
			require.NotEqual(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp, answer).Code)
			time.Sleep(time.Millisecond)
			require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp, answer).Code, "the question still stands")
		})
	}
}

// A key that was typed for another window reaches the page as the question appears, before the page is told that it has the focus: the host takes no answer then.
func TestNoAnswerCountsAsTheWindowAppears(t *testing.T) {
	for _, answer := range []string{validAnswer, `{"challenge":"private-nonce","approved":false}`} {
		synctest.Test(t, func(t *testing.T) {
			d := newTestDialog(t.Context())
			issueTestPrompt(t, d)
			time.Sleep(time.Second)
			shown := false

			d.show(func() { shown = true })

			require.True(t, shown)
			time.Sleep(raiseGuard - time.Millisecond)
			require.Equal(t, http.StatusTooEarly, call(d, http.MethodPost, answerPath, allowedWindowStamp, answer).Code)
			time.Sleep(time.Millisecond)
			require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp, answer).Code, "the question still stands")
		})
	}
}

// A page that is frozen before it drew leaves an empty window: the host offers its own way to say no until the page says it drew.
func TestTheHostHearsWhenThePageDraws(t *testing.T) {
	d := newTestDialog(t.Context())
	heard := 0
	d.onDrawn = func() { heard++ }
	issueTestPrompt(t, d)
	require.False(t, d.isDrawn())

	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)

	require.True(t, d.isDrawn())
	require.Equal(t, 1, heard)
}

// On macOS the window is on the screen unseen from the moment the question arrives, so that WebKit draws its page, and is uncovered when the page says it painted
// or after the limit: it is never longer over the person's work unseen.
func TestTheWindowIsCoveredUntilThePageHasPainted(t *testing.T) {
	run := func(d *dialog) (*[]time.Duration, <-chan time.Duration) {
		var covers []time.Duration
		started, shown := time.Now(), make(chan time.Duration, 1)
		go func() {
			if d.awaitShowable(func() { covers = append(covers, time.Since(started)) }) {
				shown <- time.Since(started)
			}
		}()
		return &covers, shown
	}
	t.Run("the page paints", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newWarmTestDialog(t.Context())
			covers, shown := run(d)
			synctest.Wait()
			require.Empty(t, *covers, "no question, no window")
			d.arm(testFrame())
			synctest.Wait()
			require.Equal(t, []time.Duration{0}, *covers, "covered before the page asks, which it may do late in a window off the screen")
			issueTestPrompt(t, d)
			require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
			synctest.Wait()
			require.Empty(t, shown, "drawn is not painted")
			require.Equal(t, http.StatusTooEarly, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code, "nobody sees the question")

			require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, paintedPath, allowedWindowStamp, noSize).Code)

			require.Zero(t, <-shown)
			d.show(func() {})
			time.Sleep(raiseGuard - time.Millisecond)
			require.Equal(t, http.StatusTooEarly, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code, "the guard runs from the uncovering")
			time.Sleep(time.Millisecond)
			require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, answerPath, allowedWindowStamp, validAnswer).Code)
		})
	})
	t.Run("the page never says so", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newWarmTestDialog(t.Context())
			covers, shown := run(d)
			d.arm(testFrame())
			synctest.Wait()
			issueTestPrompt(t, d)

			require.Equal(t, renderGrace, <-shown)
			require.Equal(t, []time.Duration{0}, *covers)
		})
	})
	t.Run("the page asks late", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newWarmTestDialog(t.Context())
			covers, shown := run(d)
			d.arm(testFrame())
			time.Sleep(2 * time.Second)
			synctest.Wait()
			require.Equal(t, []time.Duration{0}, *covers, "covered once, and never taken off the screen, which would end the child")
			require.Empty(t, shown)

			issueTestPrompt(t, d)

			require.Equal(t, 2*time.Second+renderGrace, <-shown)
			require.Equal(t, []time.Duration{0}, *covers)
		})
	})
}

// A page that hangs before it asks for the question would leave it unseen until its time ends, and nobody could say no: the window is shown, empty, and closing it
// denies.
func TestAWindowWhosePageNeverAsksIsShownToBeRefused(t *testing.T) {
	for name, cover := range map[string]func(){"covered": func() {}, "off the screen": nil} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newWarmTestDialog(t.Context())
				started, shown := time.Now(), make(chan time.Duration, 1)
				go func() {
					if d.awaitShowable(cover) {
						shown <- time.Since(started)
					}
				}()
				d.arm(testFrame())

				require.Equal(t, unaskedGrace, <-shown)
				require.True(t, d.canShow())
				require.False(t, d.isDrawn(), "so that the window has its close button")
			})
		})
	}
}

// The window of an end that shows no question in time is given up for the system's dialog: an empty one must not flash up just before it.
func TestAFollowedQuestionIsNotShownEmpty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newWarmTestDialog(t.Context())
		shown := make(chan bool, 1)
		go func() { shown <- d.awaitShowable(func() {}) }()
		frame := testFrame()
		frame.Followed, frame.Deadline = true, time.Now().Add(time.Hour)
		d.arm(frame)

		time.Sleep(time.Minute)
		synctest.Wait()

		require.Empty(t, shown)
		d.stop()
		require.False(t, <-shown)
	})
}

// A window whose page drew nothing showed no question: closing it is no refusal by a person, and the parent hears nothing, which it takes as a question that could
// not be shown. A question that was drawn is refused by closing it.
func TestClosingAWindowRefusesOnlyAQuestionThatWasDrawn(t *testing.T) {
	for name, drawn := range map[string]bool{"drawn nothing": false, "drawn": true} {
		t.Run(name, func(t *testing.T) {
			d := newTestDialog(t.Context())
			issueTestPrompt(t, d)
			if drawn {
				require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
			}
			var output bytes.Buffer

			d.revoke()
			d.report(&output)

			require.Equal(t, drawn, output.Len() > 0)
		})
	}
}

// A covered window is listed to assistive technologies: it has no name there until the person sees it.
func TestACoveredWindowHasNoTitle(t *testing.T) {
	d := newTestDialog(t.Context())
	d.setCovered(true)
	require.Empty(t, d.title())

	d.show(func() { require.Equal(t, windowTitle, d.title()) })
}

// The question of an end is another matter: an end that nobody could be asked about is not one that somebody refused, and closing its window, or the system's
// dialog, which draws no page, is a refusal.
func TestClosingTheQuestionOfAnEndKeepsItRunning(t *testing.T) {
	d := newWarmTestDialog(t.Context())
	frame := testFrame()
	frame.Followed = true
	d.arm(frame)
	issueTestPrompt(t, d)
	var output bytes.Buffer

	d.revoke()
	d.report(&output)

	require.Positive(t, output.Len(), "the parent hears the answer")
	require.False(t, *d.proof().Answer.Approved)
}

// A raise begins the moment anew for the host's own Escape too, which a window whose page drew nothing has beside its button: an Escape meant for the window
// before must not close it.
func TestBringingForwardAWindowThatDrewNothingOffersItsCloseAnew(t *testing.T) {
	d := newTestDialog(t.Context())
	issueTestPrompt(t, d)
	var did []string
	raise := func() {
		d.bringForward(func() { did = append(did, "offer close") }, func() { did = append(did, "focus") })
	}

	d.setCovered(true)
	raise()
	require.Empty(t, did, "a covered window is not brought forward")
	d.setCovered(false)
	raise()
	require.Equal(t, []string{"offer close", "focus"}, did)
	did = nil
	require.Equal(t, http.StatusNoContent, call(d, http.MethodPost, renderedPath, allowedWindowStamp, noSize).Code)
	raise()
	require.Equal(t, []string{"focus"}, did, "a page that drew has its own Cancel and Escape")
}
