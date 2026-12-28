package problemsource_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func TestASnoozedFindingIsToldByItsConnectionAndID(t *testing.T) {
	registry, now := problems.New(nil), time.Now()
	source := problems.Source{Name: problemsource.Name, Plugin: "p", Connection: "one", Window: ""}
	registry.Publish(source, []problems.Record{{Key: problemsource.FindingKey + "f1", Severity: severity.Error, Label: "Stopped", Title: "It stopped.", SourceName: "alpha", TargetName: "north"}}, nil)
	require.NoError(t, registry.Snooze(source, problemsource.FindingKey+"f1", now.Add(time.Hour)))

	assert.True(t, problemsource.Snoozed(registry, "p", "one", "f1", now))
	assert.False(t, problemsource.Snoozed(registry, "p", "one", "f2", now))
	assert.False(t, problemsource.Snoozed(registry, "p", "two", "f1", now))
	assert.False(t, problemsource.Snoozed(registry, "p", "one", "f1", now.Add(2*time.Hour)))
}
