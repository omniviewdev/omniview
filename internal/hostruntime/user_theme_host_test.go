package hostruntime

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUserThemeBrowserAuthorization(t *testing.T) {
	const origin = "http://localhost:34115"
	for _, test := range []struct {
		name   string
		change func(*http.Request)
		allow  bool
	}{
		{name: "local document", allow: true},
		{name: "caller marker without origin", change: func(r *http.Request) { r.Header.Del("Origin") }},
		{name: "opaque plugin frame", change: func(r *http.Request) { r.Header.Set("Origin", "null") }},
		{name: "plugin document path", change: func(r *http.Request) { r.Header.Set("Referer", origin+"/_/plugins/other/assets/frame.html") }},
		{name: "other origin", change: func(r *http.Request) { r.Header.Set("Origin", "http://localhost:34116") }},
		{name: "ambiguous origin", change: func(r *http.Request) { r.Header.Add("Origin", origin) }},
		{name: "cross-site request", change: func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }},
		{name: "client outside loopback", change: func(r *http.Request) { r.RemoteAddr = "192.0.2.10:32120" }},
		{name: "nonlocal host", change: func(r *http.Request) { r.Host = "outside.test:34115" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, origin+"/wails/runtime", nil)
			r.RemoteAddr = "127.0.0.1:32120"
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 34115}))
			r.Header.Set("Origin", origin)
			r.Header.Set("Referer", origin+"/?screen=appearance")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("x-wails-client-id", "browser-client")
			if test.change != nil {
				test.change(r)
			}
			handler := UserThemeCallerMiddleware(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, admitted := r.Context().Value(userThemeCallerKey{}).(userThemeCaller)
				if admitted {
					w.WriteHeader(http.StatusNoContent)
				} else {
					w.WriteHeader(http.StatusForbidden)
				}
			}))
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if test.allow {
				require.Equal(t, http.StatusNoContent, w.Code)
			} else {
				require.Equal(t, http.StatusForbidden, w.Code)
			}
		})
	}
}

func TestLoopbackToolOnlyReceivesLocalInstallAccess(t *testing.T) {
	const origin = "http://localhost:34115"
	for _, tc := range []struct {
		name   string
		adjust func(*http.Request)
		allow  bool
	}{
		{"native HTTP tool", nil, true},
		{"Node fetch", func(r *http.Request) { r.Header.Set("Sec-Fetch-Mode", "cors") }, true},
		{"foreign peer", func(r *http.Request) { r.RemoteAddr = "192.0.2.1:3456" }, false},
		{"forwarded peer", func(r *http.Request) { r.Header.Set("Forwarded", "for=192.0.2.1") }, false},
		{"browser frame", func(r *http.Request) { r.Header.Set("Origin", "null") }, false},
		{"browser fetch", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }, false},
		{"public listener", func(r *http.Request) {
			*r = *r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 34115}))
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, origin+"/wails/runtime", nil)
			r.RemoteAddr = "127.0.0.1:3456"
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 34115}))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Wails-Client-Id", "cli")
			if tc.adjust != nil {
				tc.adjust(r)
			}
			var loopbackAccess bool
			var themeAccess any
			UserThemeCallerMiddleware(true)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				loopbackAccess = r.Context().Value(LoopbackToolCallerKey{}) == true
				themeAccess = r.Context().Value(userThemeCallerKey{})
			})).ServeHTTP(httptest.NewRecorder(), r)
			require.Equal(t, tc.allow, loopbackAccess)
			require.Nil(t, themeAccess)
		})
	}
}

func TestUserThemeNativeAuthorizationRejectsFrameOrigin(t *testing.T) {
	origin := "wails://localhost"
	if runtime.GOOS == "windows" {
		origin = "http://wails.localhost"
	}
	r := httptest.NewRequest(http.MethodPost, origin+"/wails/runtime", nil)
	r.Header.Set("x-wails-window-id", "1")
	r.Header.Set("Referer", origin+"/")
	caller, admitted := userThemeRequestCaller(r, false)
	require.True(t, admitted)
	require.Equal(t, uint(1), caller.nativeWindow)
	r.Header.Set("Origin", "null")
	_, admitted = userThemeRequestCaller(r, false)
	require.False(t, admitted, "a native window ID is also injected for its child frames")
}

func TestUserThemeDocumentsCannotGrantPrivilegeToPluginFrames(t *testing.T) {
	h := UserThemeCallerMiddleware(true)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for dest, policy := range map[string]string{
		"image": "", "script": "", "style": "", "font": "",
		"document": "sandbox allow-scripts", "iframe": "sandbox allow-scripts",
	} {
		request := httptest.NewRequest(http.MethodGet, "/_/plugins/other/assets/p.svg", nil)
		request.Header.Set("Sec-Fetch-Dest", dest)
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		require.Equal(t, policy, response.Header().Get("Content-Security-Policy"), dest)
	}
	for path, policy := range map[string]string{
		"/":                              "frame-ancestors 'none'",
		"/_/plugins/other/assets/p.html": "sandbox allow-scripts",
		"/_/plugins/other/assets/p.svg":  "sandbox allow-scripts",
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, policy, w.Header().Get("Content-Security-Policy"))
	}
}
