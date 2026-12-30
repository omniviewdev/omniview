package visualassets

import (
	"bytes"
	"net/http"
	"strings"
	"time"
)

// Middleware serves URLPrefix requests from the store and passes every other request to next.
func (d *Disk) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, URLPrefix) {
			d.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ServeHTTP serves one stored PNG. The URL names the content, so a response never changes.
func (d *Disk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name, _ := strings.CutPrefix(r.URL.Path, URLPrefix)
	id, side, sized := sizedName(name)
	ok := sized
	if !sized {
		id, ok = strings.CutSuffix(name, ".png")
	}
	if !ok || !ValidID(id) {
		http.NotFound(w, r)
		return
	}
	if _, stored := d.Lookup(id); !stored {
		http.NotFound(w, r)
		return
	}
	var data []byte
	var whole bool
	if sized {
		data, whole = d.readSized(id, side)
	} else {
		data, whole = d.read(id)
	}
	if !whole {
		http.NotFound(w, r)
		return
	}
	header := w.Header()
	header.Set("Content-Type", "image/png")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", "public, max-age=31536000, immutable")
	header.Set("ETag", `"`+strings.TrimSuffix(name, ".png")+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}
