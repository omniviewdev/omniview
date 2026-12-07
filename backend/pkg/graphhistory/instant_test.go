package graphhistory_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func TestInstantKeepsTheMicrosecondAndNothingFiner(t *testing.T) {
	at := time.Date(2026, time.December, 7, 9, 18, 30, 123456789, time.FixedZone("offset", 6*60*60))

	instant := graphhistory.InstantOf(at)

	assert.Equal(t, graphhistory.Instant("1796613510123456"), instant, "the nanoseconds past the microsecond are cut, never rounded")
	back, err := instant.Time()
	require.NoError(t, err)
	assert.Equal(t, at.Truncate(time.Microsecond).UTC(), back)
	assert.Equal(t, time.UTC, back.Location())
}

func TestInstantUnsetIsTheEmptyInstant(t *testing.T) {
	for name, instant := range map[string]graphhistory.Instant{
		"the zero time":         graphhistory.InstantOf(time.Time{}),
		"a time before the era": graphhistory.InstantOf(time.Unix(-1, 0)),
		"zero microseconds":     graphhistory.InstantFromMicros(0),
		"negative microseconds": graphhistory.InstantFromMicros(-5),
	} {
		assert.True(t, instant.IsZero(), name)
		micros, err := instant.Micros()
		require.NoError(t, err, name)
		assert.Zero(t, micros, name)
		at, err := instant.Time()
		require.NoError(t, err, name)
		assert.True(t, at.IsZero(), name)
	}
}

func TestInstantOnlyReadsCanonicalDecimal(t *testing.T) {
	for _, valid := range []string{"1", "1796613510123456", "9223372036854775807"} {
		micros, err := graphhistory.Instant(valid).Micros()
		require.NoError(t, err, valid)
		assert.Equal(t, valid, string(graphhistory.InstantFromMicros(micros)), "an instant survives a round trip through its count")
	}
	for name, invalid := range map[string]string{
		"zero":                          "0",
		"a leading zero":                "01",
		"a sign":                        "-1",
		"a plus sign":                   "+1",
		"an exponent":                   "1e3",
		"a space":                       " 1",
		"a fraction":                    "1.5",
		"a date":                        "2026-12-07T09:18:30Z",
		"one more than the largest":     "9223372036854775808",
		"twenty digits":                 "12345678901234567890",
		"a digit that is not a numeral": "1\u0663",
	} {
		_, err := graphhistory.Instant(invalid).Micros()
		require.ErrorIs(t, err, graphhistory.ErrInvalid, name)
		_, err = graphhistory.Instant(invalid).Time()
		require.ErrorIs(t, err, graphhistory.ErrInvalid, name)
	}
}
