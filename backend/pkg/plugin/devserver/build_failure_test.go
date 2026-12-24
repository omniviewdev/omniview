package devserver

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// A failure of the build outside the compiler (the build directory, the binary that could not be published) is an error of the host, whose text is JSON: the
// problem says it in words.
func TestAFailureOfTheBuildOutsideTheCompilerIsToldInWords(t *testing.T) {
	var told [][]Problem
	watcher := &goWatcherProcess{ctx: t.Context(), pluginID: "p", reportProblems: func(_ string, problems []Problem) { told = append(told, problems) }}

	watcher.reportBuildProblems(apperror.Internal(errors.New("disk full"), "Failed to publish built binary"))

	require.Len(t, told, 1)
	require.Len(t, told[0], 1)
	assert.Contains(t, told[0][0].Message, "Failed to publish built binary")
	assert.NotContains(t, told[0][0].Message, `"type"`, "the text of an error of the host is JSON, which no problem shows")

	watcher.reportBuildProblems(errors.New("exec: go: not found"))
	require.Len(t, told, 2)
	assert.Equal(t, "exec: go: not found", told[1][0].Message, "any other failure is told as it is")
}
