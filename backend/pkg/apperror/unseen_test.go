package apperror

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The characters that nobody sees, which the host spells ([Spelled]) and the consent window marks, are one set. The file
// is read here and by consent-ui/unseen.test.ts: cases written by hand, and strings drawn from a seed, each with the
// places of its characters that are not seen. UPDATE_UNSEEN=1 writes the drawn strings again.
const unseenCases = "testdata/unseen.json"

type unseenCase struct {
	Name   string `json:"name,omitempty"`
	Runes  []rune `json:"runes"`
	Unseen []int  `json:"unseen"`
}

type unseenFile struct {
	Cases []unseenCase `json:"cases"`
	Drawn []unseenCase `json:"drawn"`
}

// unseenAt is the places of the characters of runes that are spelled wherever they stand.
func unseenAt(runes []rune) []int {
	at := []int{}
	for i, r := range runes {
		if between := "a" + string(r) + "a"; Spelled(between) != between {
			at = append(at, i)
		}
	}
	return at
}

// drawn is the strings of a fixed seed, from characters that are seen and ones that are not. White space is left out,
// which only the host spells and only where it would be folded.
func drawn() []unseenCase {
	pool := []rune{'a', 'Z', '7', '-', '/', 'é', '设', 'ド', '🚀', '❤', '👨', '🏽', '─', 0x0301, 0x20e3}
	for _, span := range [][2]rune{
		{0x00, 0x08}, {0x0e, 0x1b}, {0x7f, 0x84}, {0xad, 0xad}, {0x034f, 0x034f}, {0x061c, 0x061c}, {0x115f, 0x1160}, {0x17b4, 0x17b5},
		{0x180b, 0x180f}, {0x200b, 0x200f}, {0x2028, 0x202e}, {0x2060, 0x206f}, {0x2800, 0x2800}, {0x3164, 0x3164}, {0xfe00, 0xfe0f},
		{0xfeff, 0xfeff}, {0xffa0, 0xffa0}, {0x1d173, 0x1d17a}, {0xe0001, 0xe0001}, {0xe0020, 0xe007f}, {0xe0100, 0xe01ef},
	} {
		for r := span[0]; r <= span[1]; r++ {
			pool = append(pool, r)
		}
	}
	random := rand.New(rand.NewPCG(23, 67))
	out := make([]unseenCase, 100)
	for i := range out {
		runes := make([]rune, 12)
		for j := range runes {
			// Half of them are seen, so that what is not stands among what is.
			if random.IntN(2) == 0 {
				runes[j] = pool[random.IntN(15)]
			} else {
				runes[j] = pool[random.IntN(len(pool))]
			}
		}
		out[i] = unseenCase{Name: "", Runes: runes, Unseen: unseenAt(runes)}
	}
	return out
}

func TestTheHostSpellsWhatTheConsentWindowMarks(t *testing.T) {
	written, err := os.ReadFile(unseenCases)
	require.NoError(t, err)
	var file unseenFile
	require.NoError(t, json.Unmarshal(written, &file))
	if os.Getenv("UPDATE_UNSEEN") != "" {
		file.Drawn = drawn()
		written, err = json.Marshal(file)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(unseenCases, append(written, '\n'), 0o600))
	}
	require.NotEmpty(t, file.Cases)
	for _, c := range file.Cases {
		assert.Equal(t, c.Unseen, unseenAt(c.Runes), c.Name)
	}
	assert.True(t, slices.EqualFunc(file.Drawn, drawn(), func(one, other unseenCase) bool {
		return slices.Equal(one.Runes, other.Runes) && slices.Equal(one.Unseen, other.Unseen)
	}), "the drawn strings are not those of the seed and the rule: run with UPDATE_UNSEEN=1, and run consent-ui/unseen.test.ts")
}
