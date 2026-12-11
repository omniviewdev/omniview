package hostruntime

import (
	"net/http"
	"strconv"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// NativeWindowIdentityMiddleware carries Wails' native webview ID through to
// private bindings. Only the native asset transport stamps that header; never
// install this middleware on the browser server.
func NativeWindowIdentityMiddleware() application.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == "/wails/runtime" {
				if id, err := strconv.ParseUint(r.Header.Get("x-wails-window-id"), 10, 32); err == nil && id != 0 {
					r = r.WithContext(invocation.WithNativeWindowID(r.Context(), uint(id)))
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
