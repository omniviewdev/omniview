package toolcatalog

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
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

// A word that only says the same as "delete" finds no deletion where the query asks for something else: no query with a
// word that the deletion does not match has a destructive entry first.
func TestAWordThatSaysTheSameFindsNoDeletionAlone(t *testing.T) {
	entries := corpusEntries(loadRelevanceCorpus(t))
	effects := map[string]sdkaction.Effect{}
	for _, entry := range entries {
		effects[entry.ID] = entry.Effect
	}
	for _, query := range []string{
		"remove a label from a deployment", "kill the process in a pod", "destroy the labels of a namespace",
		"stop a deployment", "clear the logs of a pod", "reset the deployment", "drop the database of a statefulset",
	} {
		got, _ := ranked(entries, all, addWords(nil, query, false), Hint{}, nil, 8)
		if len(got) > 0 {
			assert.NotEqual(t, sdkaction.EffectDestructive, effects[got[0]], "%q: %v", query, got)
		}
	}
}
