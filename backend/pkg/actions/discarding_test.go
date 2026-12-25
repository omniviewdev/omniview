package actions

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWhatAYesCovers(t *testing.T) {
	drafts := func(keys ...string) []Draft {
		out := make([]Draft, len(keys))
		for i, key := range keys {
			out[i] = Draft{Key: key, Title: key}
		}
		return out
	}
	for name, test := range map[string]struct {
		yeses     [][]Draft
		now       []Draft
		free      bool
		wholesale bool
	}{
		"nothing is unsaved":                   {yeses: nil, now: nil, free: true, wholesale: false},
		"nothing was asked":                    {yeses: nil, now: drafts("web"), free: false, wholesale: false},
		"what was named, in another order":     {yeses: [][]Draft{drafts("web", "api")}, now: drafts("api", "web"), free: true, wholesale: false},
		"what is left of what was named":       {yeses: [][]Draft{drafts("web", "api")}, now: drafts("web"), free: true, wholesale: false},
		"one more than was named":              {yeses: [][]Draft{drafts("web")}, now: drafts("web", "api"), free: false, wholesale: false},
		"named over two questions":             {yeses: [][]Draft{drafts("web"), drafts("api")}, now: drafts("web", "api"), free: true, wholesale: true},
		"the third question is about it all":   {yeses: [][]Draft{drafts("a"), drafts("b")}, now: drafts("c"), free: false, wholesale: true},
		"a question about no draft names none": {yeses: [][]Draft{nil, nil}, now: drafts("web"), free: false, wholesale: false},
	} {
		t.Run(name, func(t *testing.T) {
			var attempt discarding
			for _, named := range test.yeses {
				attempt.yes(named, false)
			}
			require.Equal(t, test.free, attempt.free(test.now))
			require.Equal(t, test.wholesale, attempt.wholesale())
		})
	}
	var attempt discarding
	attempt.yes(nil, true)
	require.True(t, attempt.free(drafts("whatever")), "a yes about everything covers everything")
}
