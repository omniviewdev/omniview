package graphhistorytest

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

// kitSentenceNames are the sentences that the seam kit of this tree has.
func kitSentenceNames() []string {
	var names []string
	for _, sentence := range Sentences() {
		names = append(names, sentence.Name)
	}
	return names
}

// TestLinkCases reports each case of the links plan: covered by a sentence of the kit, or pending the phase that turns it on. It fails for a case
// that has neither, and for a case that names a sentence that the kit does not have.
func TestLinkCases(t *testing.T) {
	known := kitSentenceNames()
	for _, linkCase := range LinkCases() {
		t.Run(linkCase.Name, func(t *testing.T) {
			if len(linkCase.Sentences) == 0 && linkCase.Phase == "" {
				t.Fatalf("the case has neither a sentence of the kit that covers it nor a phase that turns it on")
			}
			for _, name := range linkCase.Sentences {
				if !slices.Contains(known, name) {
					t.Fatalf("the case names the sentence %q, which the kit does not have", name)
				}
			}
			if linkCase.Phase != "" {
				t.Skip("pending: " + linkCase.Phase)
			}
			t.Logf("covered by %q", linkCase.Sentences)
		})
	}
}

func TestLinkCasesListEachCaseOnceWithAJoinThatExists(t *testing.T) {
	t.Parallel()
	seen := make(map[string]bool)
	for _, linkCase := range LinkCases() {
		assert.False(t, seen[linkCase.Name], linkCase.Name)
		seen[linkCase.Name] = true
		assert.Contains(t, []LinkJoin{JoinHub, JoinStore, JoinBoth}, linkCase.Join, linkCase.Name)
	}
	assert.Len(t, seen, 16, "the plan lists these cases for the conformance of links")
}
