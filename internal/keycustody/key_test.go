package keycustody

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// canaryMaterial is a key whose bytes show in any rendering of it.
func canaryMaterial() []byte {
	return bytes.Repeat([]byte("K3Y-canary!"), 3)[:KeySize]
}

// numbers renders the start of a byte slice as fmt shows one: a list of decimal numbers.
func numbers(b []byte) string {
	parts := make([]string, len(b))
	for i, c := range b {
		parts[i] = strconv.Itoa(int(c))
	}
	return "[" + strings.Join(parts, " ") // No closing bracket: a longer list starts the same way.
}

// leaks reports whether text shows any form of the key bytes: as text, in hexadecimal,
// in base64 or as a list of numbers. It is what a test reports, in place of the text.
func leaks(text string, material []byte) bool {
	forms := []string{
		string(material[:10]),
		hex.EncodeToString(material[:8]),
		base64.StdEncoding.EncodeToString(material[:9]),
		base64.URLEncoding.EncodeToString(material[:9]),
		base64.RawStdEncoding.EncodeToString(material[:10])[:12],
		numbers(material[:4]),
	}
	for _, form := range forms {
		if strings.Contains(text, form) {
			return true
		}
	}
	return false
}

func requireNoLeak(t *testing.T, what, text string) {
	t.Helper()
	require.False(t, leaks(text, canaryMaterial()), "%s shows the key", what)
}

func newCanaryKey(t *testing.T) Key {
	t.Helper()
	key, err := NewKey(canaryMaterial())
	require.NoError(t, err)
	t.Cleanup(key.Destroy)
	return key
}

// copyOf returns the key's bytes, for a test that compares them. It names no bytes in a failure.
func copyOf(t *testing.T, key Key) []byte {
	t.Helper()
	var material []byte
	require.NoError(t, key.With(func(m []byte) error {
		material = bytes.Clone(m)
		return nil
	}))
	return material
}

func TestNewKeyTakesItsInputOverAndWipesIt(t *testing.T) {
	input := canaryMaterial()
	key, err := NewKey(input)
	require.NoError(t, err)
	require.True(t, bytes.Equal(make([]byte, KeySize), input), "the input slice is wiped")
	require.True(t, bytes.Equal(canaryMaterial(), copyOf(t, key)), "the key holds what it was given")

	for _, size := range []int{0, KeySize - 1, KeySize + 1} {
		short := bytes.Repeat([]byte{7}, size)
		_, err = NewKey(short)
		require.ErrorIs(t, err, ErrInvalidKey)
		require.True(t, bytes.Equal(make([]byte, size), short), "a refused input is wiped as well")
	}
}

func TestKeyWithLendsACopyThatIsWipedWhenTheCallbackReturns(t *testing.T) {
	key := newCanaryKey(t)
	var lent []byte

	err := key.With(func(material []byte) error {
		lent = material
		require.True(t, bytes.Equal(canaryMaterial(), material))
		material[0] ^= 0xff // The copy is the callback's: it cannot change the key.
		return nil
	})

	require.NoError(t, err)
	require.True(t, bytes.Equal(make([]byte, KeySize), lent), "the lent copy is wiped on return")
	require.True(t, bytes.Equal(canaryMaterial(), copyOf(t, key)), "the key itself did not change")
}

func TestKeyWithWipesTheCopyWhenTheCallbackPanicsOrFails(t *testing.T) {
	key := newCanaryKey(t)
	var lent []byte
	errBoom := assert.AnError

	err := key.With(func(material []byte) error {
		lent = material
		return errBoom
	})
	require.ErrorIs(t, err, errBoom, "the callback's error comes back")
	require.True(t, bytes.Equal(make([]byte, KeySize), lent))

	require.Panics(t, func() {
		_ = key.With(func(material []byte) error {
			lent = material
			panic("boom")
		})
	})
	require.True(t, bytes.Equal(make([]byte, KeySize), lent), "wiped on a panic too")
}

func TestDestroyWipesTheKeyAndEveryLaterUseFailsClosed(t *testing.T) {
	key := newCanaryKey(t)
	alias := key // A copy of a Key is the same key.

	key.Destroy()

	called := false
	for name, k := range map[string]Key{"the destroyed key": key, "a copy of it": alias, "the zero key": {}} {
		err := k.With(func([]byte) error {
			called = true
			return nil
		})
		require.ErrorIs(t, err, ErrDestroyed, name)
	}
	require.False(t, called, "no callback runs with a destroyed key")
	require.True(t, bytes.Equal(make([]byte, KeySize), alias.state.material[:]), "the stored bytes are zero")
	key.Destroy() // Again, and on the zero key: harmless.
	Key{}.Destroy()
}

func TestKeyWithAndDestroyAreSafeTogether(t *testing.T) {
	key := newCanaryKey(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = key.With(func(material []byte) error {
				// Either the whole key or nothing: never a half-wiped one.
				if !bytes.Equal(material, canaryMaterial()) {
					t.Error("With lent bytes that are not the key")
				}
				return nil
			})
		}()
		go func() {
			defer wg.Done()
			key.Destroy()
		}()
	}
	wg.Wait()
}

func TestKeyNeverRendersItsBytes(t *testing.T) {
	key := newCanaryKey(t)
	pointer := &key
	type holder struct {
		Key  Key
		Many []Key
		ByID map[string]Key
	}
	nested := holder{Key: key, Many: []Key{key}, ByID: map[string]Key{"a": key}}

	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%p", "%T %v", "%10.3v", "%-8s|"} {
		for name, value := range map[string]any{"key": key, "pointer": pointer, "nested": nested, "nested pointer": &nested} {
			requireNoLeak(t, verb+" of "+name, fmt.Sprintf(verb, value))
		}
	}
	requireNoLeak(t, "Sprint", fmt.Sprint(key, pointer, nested))
	requireNoLeak(t, "Sprintln", fmt.Sprintln(key, nested))
	assert.Equal(t, redacted, key.String())
	assert.Equal(t, redacted, key.GoString())
}

func TestKeyNeverSerializesItsBytes(t *testing.T) {
	key := newCanaryKey(t)
	type holder struct {
		Key  Key
		Many []Key
		ByID map[string]Key
	}
	nested := holder{Key: key, Many: []Key{key}, ByID: map[string]Key{"a": key}}

	for name, value := range map[string]any{"key": key, "pointer": &key, "nested": nested, "map": map[string]any{"k": key}} {
		encoded, err := json.Marshal(value)
		require.NoError(t, err, name)
		requireNoLeak(t, "JSON of "+name, string(encoded))
		indented, err := json.MarshalIndent(value, "", " ")
		require.NoError(t, err, name)
		requireNoLeak(t, "indented JSON of "+name, string(indented))
	}
	text, err := key.MarshalText()
	require.NoError(t, err)
	requireNoLeak(t, "text", string(text))

	_, err = key.MarshalBinary()
	require.ErrorIs(t, err, errNotSerializable)
	var out bytes.Buffer
	for name, value := range map[string]any{"key": key, "pointer": &key, "nested": nested} {
		require.Error(t, gob.NewEncoder(&out).Encode(value), "gob refuses %s", name)
	}
	requireNoLeak(t, "gob output", out.String())

	var logged bytes.Buffer
	for _, handler := range []slog.Handler{slog.NewJSONHandler(&logged, nil), slog.NewTextHandler(&logged, nil)} {
		slog.New(handler).Info("a key", slog.Any("key", key), slog.Any("pointer", &key), slog.Any("nested", nested),
			slog.Group("g", slog.Any("key", key)))
	}
	requireNoLeak(t, "slog output", logged.String())
	assert.Contains(t, logged.String(), redacted)

	_, err = fmt.Fprintf(io.Discard, "%v", key)
	require.NoError(t, err)
}

func TestKeyErrorsCarryNoKeyAndNoPath(t *testing.T) {
	for _, err := range []error{
		ErrNoKey, ErrKeyExists, ErrUnavailable, ErrLocked, ErrDamaged, ErrInvalidKeyID, ErrInvalidKey, ErrDestroyed,
		ErrNotDevelopment, errNotSerializable, errNotKeyFile,
	} {
		requireNoLeak(t, err.Error(), err.Error())
		assert.NotContains(t, err.Error(), "/")
	}
	_, err := Unavailable{}.Open(context.Background(), NewKeyID())
	require.ErrorIs(t, err, ErrUnavailable)
}

func TestAKeyInAnUnexportedFieldOfAnotherStructShowsNoKey(t *testing.T) {
	// fmt does not call the methods of a value in an unexported field. A Key is a pointer to state of
	// its own, which fmt prints as an address and never follows.
	key := newCanaryKey(t)
	type outer struct {
		byValue   Key
		byPointer *Key
		inSlice   []Key
		inMap     map[string]Key
	}
	nested := outer{byValue: key, byPointer: &key, inSlice: []Key{key}, inMap: map[string]Key{"a": key}}

	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		for name, value := range map[string]any{"outer": nested, "outer pointer": &nested} {
			requireNoLeak(t, verb+" of "+name, fmt.Sprintf(verb, value))
		}
	}
	asJSON, err := json.Marshal(nested) //nolint:staticcheck // SA9005: that JSON skips an unexported field is what this checks
	require.NoError(t, err)
	requireNoLeak(t, "JSON", string(asJSON))
	var encoded bytes.Buffer
	require.Error(t, gob.NewEncoder(&encoded).Encode(nested), "gob has no exported field to encode")
	requireNoLeak(t, "gob", encoded.String())
}
