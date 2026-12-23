package plugin

import (
	"strings"
	"testing"

	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheNoticeOfAnEarlierManifestSaysOnlyWhatWasRead(t *testing.T) {
	pm := newTestManager(t)
	sink := &logtest.RecordingSink{}
	pm.logger = logging.New(logging.Config{Name: "notice", Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug)})
	require.NoError(t, pm.pluginsRoot.MkdirAll("acme", 0o755))
	require.NoError(t, pm.pluginsRoot.WriteFile("acme/plugin.yaml", []byte("id: acme\nversion: 1.0.0\ncapabilities: [ui]\ntheme:\n  colors:\n    primary: \"#336699\"\n"), 0o644))

	_, err := pm.installedMetadataForLoad("acme")

	require.NoError(t, err)
	var warnings []string
	for _, record := range sink.Records() {
		if record.Level == logging.LevelWarn {
			warnings = append(warnings, record.Message)
		}
	}
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "`theme` read as `accent`")
	assert.False(t, strings.Contains(warnings[0], "tools"), warnings[0])
}
