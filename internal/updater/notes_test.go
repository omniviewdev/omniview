package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func publicOf(t *testing.T, key ed25519.PrivateKey) ed25519.PublicKey {
	t.Helper()
	public, ok := key.Public().(ed25519.PublicKey)
	require.True(t, ok)
	return public
}

func sealed(t *testing.T, payload string, key ed25519.PrivateKey) []byte {
	t.Helper()
	sum := sha256.Sum256(publicOf(t, key))
	out, err := json.Marshal(envelope{Schema: "omniview-update-envelope/v1", Payload: base64.StdEncoding.EncodeToString([]byte(payload)), Signatures: []signature{{KeyID: hex.EncodeToString(sum[:8]), Algorithm: "ed25519", Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(payload)))}}})
	require.NoError(t, err)
	return out
}

func TestNotes(t *testing.T) {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	stranger := ed25519.NewKeyFromSeed([]byte(strings.Repeat("s", ed25519.SeedSize)))
	response, status, asked := []byte(nil), http.StatusOK, ""
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		w.WriteHeader(status)
		_, _ = w.Write(response)
	}))
	defer srv.Close()
	p := &Provider{channel: "stable", root: t.TempDir(), base: srv.URL, keys: []ed25519.PublicKey{publicOf(t, key)}, client: srv.Client(), logger: log.New(io.Discard, "", 0)}
	notes := func(schema, channel, releases string) string {
		return `{"schema":"` + schema + `","product":"omniview","channel":"` + channel + `","releases":` + releases + `}`
	}

	response = sealed(t, notes(notesSchema, "stable", `[{"version":"0.38.0","from":"tomorrow"}]`), key)
	got, err := p.Notes(t.Context())
	require.NoError(t, err)
	require.JSONEq(t, `[{"version":"0.38.0","from":"tomorrow"}]`, got)
	require.Equal(t, "/notes/stable.json", asked)

	for name, payload := range map[string]string{
		"an update manifest": notes("omniview-update-manifest/v1", "stable", `[]`),
		"another channel":    notes(notesSchema, "nightly", `[]`),
		"another product":    strings.Replace(notes(notesSchema, "stable", `[]`), `"omniview",`, `"another",`, 1),
		"no releases":        `{"schema":"` + notesSchema + `","product":"omniview","channel":"stable"}`,
		"no list":            notes(notesSchema, "stable", `{}`),
		"null":               notes(notesSchema, "stable", `null`),
		"no JSON":            `nothing`,
	} {
		response = sealed(t, payload, key)
		_, err = p.Notes(t.Context())
		require.Error(t, err, name)
	}

	response = sealed(t, notes(notesSchema, "stable", `[]`), stranger)
	_, err = p.Notes(t.Context())
	require.ErrorContains(t, err, "no trusted update signature")

	response, status = nil, http.StatusNotFound
	_, err = p.Notes(t.Context())
	require.ErrorContains(t, err, "404")
}

func picture(text string) ([]byte, string) {
	data := append([]byte("RIFF\x00\x00\x00\x00WEBP"), text...)
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func TestPictures(t *testing.T) {
	good, goodHash := picture("good")
	other, otherHash := picture("other")
	text := []byte("no picture at all")
	textSum := sha256.Sum256(text)
	textHash := hex.EncodeToString(textSum[:])
	bytesOf := map[string][]byte{goodHash: good, otherHash: good, textHash: text}
	asked := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		data, ok := bytesOf[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/media/"), ".webp")]
		if !ok {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "pictures")
	pictures := newPictures(dir, srv.URL, srv.Client(), always)
	handler := pictures.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	get := func(path string) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody))
		return out
	}

	first := get("/release-media/" + goodHash + ".webp")
	require.Equal(t, http.StatusOK, first.Code)
	require.Equal(t, good, first.Body.Bytes())
	require.Equal(t, "image/webp", first.Header().Get("Content-Type"))
	require.Equal(t, http.StatusOK, get("/release-media/"+goodHash+".webp").Code)
	require.Equal(t, 1, asked, "a picture is fetched once")

	require.Equal(t, http.StatusNotFound, get("/release-media/"+otherHash+".webp").Code, "bytes that are not the ones named")
	require.Equal(t, http.StatusNotFound, get("/release-media/"+textHash+".webp").Code, "no picture")
	require.Equal(t, http.StatusNotFound, get("/release-media/"+strings.Repeat("0", 64)+".webp").Code, "a redirect is not followed")
	require.Equal(t, 4, asked)
	require.Equal(t, http.StatusTeapot, get("/release-media/../"+goodHash+".webp").Code)
	require.Equal(t, http.StatusTeapot, get("/index.html").Code)

	require.NoError(t, os.WriteFile(filepath.Join(dir, goodHash+".webp"), other, 0o600))
	require.Equal(t, good, get("/release-media/"+goodHash+".webp").Body.Bytes(), "a changed file is fetched again")

	srv.Close()
	require.Equal(t, http.StatusOK, get("/release-media/"+goodHash+".webp").Code, "offline, from the cache")
	require.Equal(t, http.StatusNotFound, get("/release-media/"+otherHash+".webp").Code)
}

func TestPicturesForgetTheOldest(t *testing.T) {
	served := map[string][]byte{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(served[strings.TrimSuffix(filepath.Base(r.URL.Path), ".webp")])
	}))
	defer srv.Close()
	dir := t.TempDir()
	pictures := newPictures(dir, srv.URL, srv.Client(), always)
	var hashes []string
	for i, name := range []string{"a", "b", "c"} {
		data, hash := picture(name)
		served[hash], hashes = data, append(hashes, hash)
		pictures.limit = int64(2 * len(data))
		_, err := pictures.read(t.Context(), hash)
		require.NoError(t, err)
		if i < 2 {
			at := time.Now().Add(time.Duration(i-10) * time.Hour)
			require.NoError(t, os.Chtimes(filepath.Join(dir, hash+".webp"), at, at))
		}
	}
	require.NoFileExists(t, filepath.Join(dir, hashes[0]+".webp"))
	require.FileExists(t, filepath.Join(dir, hashes[1]+".webp"))
	require.FileExists(t, filepath.Join(dir, hashes[2]+".webp"))
}

func TestPicturesAnswer(t *testing.T) {
	good, hash := picture("good")
	large, largeHash := picture(strings.Repeat("x", maxPicture))
	status := http.StatusOK
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		if strings.Contains(r.URL.Path, largeHash) {
			_, _ = w.Write(large)
			return
		}
		_, _ = w.Write(good)
	}))
	defer srv.Close()
	dir := t.TempDir()
	handler := newPictures(dir, srv.URL, srv.Client(), always).Middleware(http.NotFoundHandler())
	ask := func(method, hash string) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequestWithContext(t.Context(), method, "/release-media/"+hash+".webp", http.NoBody))
		return out
	}

	require.Equal(t, http.StatusMethodNotAllowed, ask(http.MethodPost, hash).Code)
	require.Equal(t, http.StatusNotFound, ask(http.MethodGet, largeHash).Code, "larger than a picture may be")
	status = http.StatusTeapot
	missing := ask(http.MethodGet, hash)
	require.Equal(t, http.StatusNotFound, missing.Code, "the right bytes with an answer that is none")
	require.Equal(t, "no-store", missing.Header().Get("Cache-Control"))
	status = http.StatusOK
	got := ask(http.MethodGet, hash)
	require.Equal(t, http.StatusOK, got.Code)
	require.Equal(t, "nosniff", got.Header().Get("X-Content-Type-Options"))
	require.Contains(t, got.Header().Get("Cache-Control"), "immutable")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "nothing that is half written stays")
}

func TestPicturesOneFetchForAll(t *testing.T) {
	data, hash := picture("one")
	var asked atomic.Int32
	reached, release := make(chan struct{}, 8), make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		reached <- struct{}{}
		<-release
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	pictures := newPictures(t.TempDir(), srv.URL, srv.Client(), always)
	first, leave := context.WithCancel(t.Context())
	gone := make(chan error, 1)
	go func() {
		_, err := pictures.read(first, hash)
		gone <- err
	}()
	<-reached
	second := make(chan []byte, 1)
	go func() {
		got, _ := pictures.read(t.Context(), hash)
		second <- got
	}()
	require.Eventually(t, func() bool {
		pictures.mu.Lock()
		defer pictures.mu.Unlock()
		return pictures.flights[hash].waiting == 2
	}, time.Second, time.Millisecond)
	leave()
	require.ErrorIs(t, <-gone, context.Canceled)
	close(release)
	require.Equal(t, data, <-second, "whoever stays gets it")
	require.Equal(t, int32(1), asked.Load())
}

func TestPicturesWaitForTheirTurn(t *testing.T) {
	var now, most atomic.Int32
	reached, release := make(chan struct{}, 2*picturesAtOnce), make(chan struct{})
	served := map[string][]byte{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		most.Store(max(most.Load(), now.Add(1)))
		defer now.Add(-1)
		reached <- struct{}{}
		<-release
		_, _ = w.Write(served[strings.TrimSuffix(filepath.Base(r.URL.Path), ".webp")])
	}))
	defer srv.Close()
	pictures := newPictures(t.TempDir(), srv.URL, srv.Client(), always)
	// Longer than the first ones take, shorter than the last ones wait.
	pictures.stall = 200 * time.Millisecond
	hashes := make([]string, 0, 2*picturesAtOnce)
	for i := range cap(hashes) {
		data, hash := picture(strings.Repeat("p", i+1))
		served[hash], hashes = data, append(hashes, hash)
	}
	done := make(chan error, len(hashes))
	for _, hash := range hashes {
		go func() {
			_, err := pictures.read(t.Context(), hash)
			done <- err
		}()
	}
	for range picturesAtOnce {
		<-reached
	}
	require.Equal(t, int32(picturesAtOnce), now.Load())
	close(release)
	for range hashes {
		require.NoError(t, <-done)
	}
	require.LessOrEqual(t, most.Load(), int32(picturesAtOnce))
}

func TestPicturesComeSlowlyOrNotAtAll(t *testing.T) {
	slow, slowHash := picture(strings.Repeat("s", 60))
	stop := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, slowHash) {
			_, _ = w.Write(slow[:10])
			w.(http.Flusher).Flush() //nolint:errcheck // The test server can.
			<-stop
			return
		}
		for from := 0; from < len(slow); from += 12 {
			_, _ = w.Write(slow[from:min(from+12, len(slow))])
			w.(http.Flusher).Flush() //nolint:errcheck // As above.
			time.Sleep(60 * time.Millisecond)
		}
	}))
	defer srv.Close()
	defer close(stop)
	pictures := newPictures(t.TempDir(), srv.URL, srv.Client(), always)
	pictures.stall = 200 * time.Millisecond
	got, err := pictures.read(t.Context(), slowHash)
	require.NoError(t, err, "longer in all than nothing may come, and always coming")
	require.Equal(t, slow, got)
	_, err = pictures.read(t.Context(), strings.Repeat("0", 64))
	require.ErrorIs(t, err, context.Canceled)
}

// What stands in the place of a kept picture and is none is not read, however large it is, and the picture comes again.
func TestPicturesReplaceWhatIsNone(t *testing.T) {
	data, hash := picture("a")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }))
	defer srv.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, hash+".webp")
	require.NoError(t, os.WriteFile(file, data, 0o600))
	if err := os.Truncate(file, 1<<40); err != nil {
		t.Skip("no sparse files here")
	}
	got, err := newPictures(dir, srv.URL, srv.Client(), always).read(t.Context(), hash)
	require.NoError(t, err)
	require.Equal(t, data, got)
	info, err := os.Stat(file)
	require.NoError(t, err)
	require.Equal(t, int64(len(data)), info.Size())
}

func always() bool { return true }

func TestPicturesAreNotFetchedUnasked(t *testing.T) {
	data, hash := picture("a")
	asked, may := 0, false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	handler := newPictures(t.TempDir(), srv.URL, srv.Client(), func() bool { return may }).Middleware(http.NotFoundHandler())
	ask := func() int {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/release-media/"+hash+".webp", http.NoBody))
		return out.Code
	}

	require.Equal(t, http.StatusNotFound, ask())
	require.Zero(t, asked, "nothing leaves the computer")
	may = true
	require.Equal(t, http.StatusOK, ask(), "and it is asked for again")
	may = false
	require.Equal(t, http.StatusOK, ask(), "a picture that is here is shown")
	require.Equal(t, 1, asked)
}

func TestPicturesPruneGoesPastOneThatStays(t *testing.T) {
	dir := t.TempDir()
	pictures := newPictures(dir, "https://updates.example", http.DefaultClient, always)
	for i, name := range []string{"held", "old", "new"} {
		file := filepath.Join(dir, name+".webp")
		require.NoError(t, os.WriteFile(file, make([]byte, 100), 0o600))
		at := time.Now().Add(time.Duration(i-10) * time.Hour)
		require.NoError(t, os.Chtimes(file, at, at))
	}
	held := errors.New("held open")
	pictures.remove = func(file string) error {
		if filepath.Base(file) == "held.webp" {
			return held
		}
		return os.Remove(file)
	}
	pictures.limit = 200

	require.ErrorIs(t, pictures.prune(), held)
	require.FileExists(t, filepath.Join(dir, "held.webp"))
	require.NoFileExists(t, filepath.Join(dir, "old.webp"), "the next oldest goes in its place")
	require.FileExists(t, filepath.Join(dir, "new.webp"))
}

func TestPicturesAbandonedWhileWaitingAreNotFetched(t *testing.T) {
	data, hash := picture("a")
	var asked atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	pictures := newPictures(t.TempDir(), srv.URL, srv.Client(), always)
	for range picturesAtOnce {
		pictures.turns <- struct{}{} // Every turn is taken by another picture.
	}
	ctx, leave := context.WithCancel(t.Context())
	left := make(chan error)
	go func() {
		_, err := pictures.read(ctx, hash)
		left <- err
	}()
	time.Sleep(20 * time.Millisecond) // It waits for its turn.
	leave()
	require.ErrorIs(t, <-left, context.Canceled)
	for range picturesAtOnce {
		<-pictures.turns
	}
	require.Never(t, func() bool { return asked.Load() > 0 }, 100*time.Millisecond, 10*time.Millisecond, "nobody waits for it")

	got, err := pictures.read(t.Context(), hash)
	require.NoError(t, err, "and who asks later gets it")
	require.Equal(t, data, got)
}
