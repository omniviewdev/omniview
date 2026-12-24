package main

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The self-check is what proves, of a build that links a history provider, that the provider registered itself: it answers only when it
// is asked for, with what the host's own question (graphhistory.InBuild) says, and the answer is the one scripts/hostmod reads.
func TestTheSelfCheckAnswersOnlyWhenAskedAndSaysWhetherThisBuildHasAHistory(t *testing.T) {
	for name, test := range map[string]struct {
		value string
		asked bool
	}{
		"not asked":                 {value: "", asked: false},
		"set to something else":     {value: "yes", asked: false},
		"asked":                     {value: "1", asked: true},
		"asked with a space around": {value: " 1 ", asked: false},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer

			asked := historySelfCheck(func(key string) string {
				if key != historySelfCheckEnv {
					t.Fatalf("it asked for %s", key)
				}
				return test.value
			}, &out)

			if asked != test.asked {
				t.Fatalf("asked %v, want %v", asked, test.asked)
			}
			want := ""
			if test.asked {
				want = fmt.Sprintf("history-in-build=%t\n", graphhistory.InBuild())
			}
			if out.String() != want {
				t.Fatalf("it said %q, want %q", out.String(), want)
			}
		})
	}
}
