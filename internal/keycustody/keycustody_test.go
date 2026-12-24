package keycustody

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewKeyIDIsRandomLowercaseHexOfFixedLength(t *testing.T) {
	seen := make(map[KeyID]struct{})
	for range 200 {
		id := NewKeyID()
		require.True(t, id.Valid(), "a new id is valid")
		require.Len(t, id, KeyIDLength)
		require.Equal(t, strings.ToLower(string(id)), string(id))
		_, again := seen[id]
		require.False(t, again, "a new id differs from every earlier one")
		seen[id] = struct{}{}
	}
}

func TestParseKeyIDAcceptsAKeyIDAndRefusesWhatIsNotOne(t *testing.T) {
	valid := string(NewKeyID())
	parsed, err := ParseKeyID(valid)
	require.NoError(t, err)
	assert.Equal(t, valid, parsed.String())

	for name, text := range map[string]string{
		"empty":           "",
		"short":           valid[:KeyIDLength-1],
		"long":            valid + "0",
		"upper case":      strings.ToUpper(strings.Repeat("abcdef", 6))[:KeyIDLength],
		"not hex":         strings.Repeat("g", KeyIDLength),
		"path traversal":  strings.Repeat("../", 11)[:KeyIDLength],
		"a separator":     valid[:KeyIDLength-1] + "/",
		"a nul":           valid[:KeyIDLength-1] + "\x00",
		"padded by space": " " + valid[1:],
	} {
		t.Run(name, func(t *testing.T) {
			id, parseErr := ParseKeyID(text)
			require.ErrorIs(t, parseErr, ErrInvalidKeyID)
			assert.Empty(t, id)
			assert.False(t, KeyID(text).Valid())
		})
	}
}

func TestUnavailableAnswersErrUnavailableToEverything(t *testing.T) {
	var custody Custody = Unavailable{}
	ctx := context.Background()
	scope := NewKeyID()

	assert.Equal(t, KindUnavailable, custody.Kind())
	key, err := custody.Open(ctx, scope)
	require.ErrorIs(t, err, ErrUnavailable)
	require.ErrorIs(t, key.With(func([]byte) error { return nil }), ErrDestroyed, "no key comes with the error")
	key, err = custody.Create(ctx, scope)
	require.ErrorIs(t, err, ErrUnavailable)
	require.ErrorIs(t, key.With(func([]byte) error { return nil }), ErrDestroyed)
	require.ErrorIs(t, custody.Delete(ctx, scope), ErrUnavailable)
}
