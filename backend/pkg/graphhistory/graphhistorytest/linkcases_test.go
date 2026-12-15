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
	for _, sentence := range KeySentences(KeyReads{Attach: nil, Linked: nil, Holders: nil, Changes: nil}) {
		names = append(names, sentence.Name)
	}
	return names
}

// TestLinkCases reports each case of the links plan: covered by a sentence of the kit, or pending the phase that turns it on. It fails for a case
// that has neither, and for a case that names a sentence that no kit has.
func TestLinkCases(t *testing.T) {
	known := kitSentenceNames()
	for _, linkCase := range LinkCases() {
		t.Run(linkCase.Name, func(t *testing.T) {
			if len(linkCase.Sentences) == 0 && linkCase.Phase == "" {
				t.Fatalf("the case has neither a sentence of the kit that covers it nor a phase that turns it on")
			}
			waitsForG3 := false
			for _, name := range linkCase.Sentences {
				switch {
				case slices.Contains(known, name):
				case slices.Contains(seamV2Sentences, name):
					waitsForG3 = true
				default:
					t.Fatalf("the case names the sentence %q, which no kit has", name)
				}
			}
			if linkCase.Phase != "" {
				t.Skip("pending: " + linkCase.Phase)
			}
			if waitsForG3 {
				t.Skip("pending: G3 PR 1")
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

// TestLinkCasesFollowTheSentencesOfG3 holds the list of sentences that only the seam v2 branch had to what that branch merges: once the kit has
// any of them it must have all of them, under the same names, and a rename of one of them changes the list.
func TestLinkCasesFollowTheSentencesOfG3(t *testing.T) {
	t.Parallel()
	known := kitSentenceNames()
	merged := slices.ContainsFunc(seamV2Sentences, func(name string) bool { return slices.Contains(known, name) })
	if !merged {
		t.Skip("pending: G3 PR 1 has not merged")
	}
	for _, name := range seamV2Sentences {
		assert.Contains(t, known, name, "G3 PR 1 renamed or dropped a sentence that a link case names")
	}
}
