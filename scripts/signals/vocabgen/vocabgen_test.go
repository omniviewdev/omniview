package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCommittedVocabularyIsWhatThePinnedSDKRenders(t *testing.T) {
	committed, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(outputPath)))
	if err != nil {
		t.Fatal(err)
	}
	if got := render(); string(committed) != got {
		t.Fatalf("%s is stale: run `go run ./scripts/signals/vocabgen` from the repository root", outputPath)
	}
}

// quote does not escape, so every word it wraps must be a plain identifier-like word.
func TestEveryWordIsPlain(t *testing.T) {
	word := regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
	for _, line := range strings.Split(render(), "\n") {
		if strings.HasPrefix(line, "//") || strings.HasPrefix(line, "/**") {
			continue
		}
		for _, quoted := range regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(line, -1) {
			if !word.MatchString(quoted[1]) {
				t.Errorf("%q is not a plain word", quoted[1])
			}
		}
	}
}
