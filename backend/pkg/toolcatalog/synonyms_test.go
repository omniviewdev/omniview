package toolcatalog

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The words a person uses for a job find the entry that does it in the first page of a search.
func TestTheWordsAPersonUsesFindTheEntry(t *testing.T) {
	entries := corpusEntries(loadRelevanceCorpus(t))
	const pod = "kubernetes/op/k8s:/pods/"
	for query, want := range map[string]string{
		"remove a pod":                pod + "delete",
		"kill pod":                    pod + "delete",
		"why did the container crash": pod + "logs",
		"failing pods":                pod + "health",
		"cpu usage":                   pod + "metrics",
		"start a job from a cronjob":  "kubernetes/action/k8s:batch/cronjobs/trigger",
		"what is wrong":               "kubernetes/op/k8s:/nodes/health",
	} {
		got, _ := ranked(entries, all, addWords(nil, query, false), Hint{}, nil, 8)
		assert.True(t, slices.Contains(got, want), "%q: %v", query, got)
	}
}
