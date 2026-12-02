package logsv2

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/utils/timeutil"
	sdklogsv1 "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
	"github.com/omniviewdev/plugin-sdk/pkg/v2/logs/logtest"
)

// The same read against the plugin an author makes with the SDK: its own manager, with the resolver and the source kind of logtest, scheduling the sources, writing its lifecycle lines and ending a session that does not
// follow when every source has finished. What the host assumes of the frames of a session (a source that failed writes a line and tells its state, and the end of the session follows) is what this manager really sends.

// sdkPlugin is a plugin of contract v2 made of the SDK's manager. The connection of a read is the plugin's registry's: the host's admission has been done, and what the SDK checks of a reference and a route against
// that registry is the plugin's affair and not these tests', so the bindings the host gave the origin are taken off as the registry would have consumed them.
type sdkPlugin struct {
	*sdklogs.Manager
	kind *logtest.Kind
}

func (p *sdkPlugin) CreateSession(pc *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
	bare := *pc
	bare.Connection = nil
	opts.Origins = slices.Clone(opts.Origins)
	for i := range opts.Origins {
		opts.Origins[i].Reference, opts.Origins[i].Route = nil, nil
	}
	return p.Manager.CreateSession(&bare, opts)
}

// newSDKHost starts a host whose plugin is the SDK's manager over a resource "workload" with the sources, with the dimensions pod, container and node.
func newSDKHost(t *testing.T, sources ...sdklogs.LogSource) (*host, *sdkPlugin) {
	t.Helper()
	h := newHost(t)
	resolver, kind := logtest.NewResolver(t, sources...), logtest.NewKind()
	manager, err := sdklogs.NewManager(sdklogs.ManagerConfig{
		Logger: logging.NewNop(),
		Resources: map[string]sdklogs.LogResource{logtest.WorkloadResource: {
			Resolve: resolver.Resolve,
			Dimensions: []sdklogs.SourceDimension{
				{Key: "pod", Label: "Pod"}, {Key: "container", Label: "Container"}, {Key: "node", Label: "Node"},
			},
			Options: []sdklogs.LogOption{{Kind: sdklogs.OptionTail, Label: "Tail"}},
		}},
		Kinds: map[string]sdklogs.SourceKind{logtest.ContainerKind: kind.SourceKind()},
		Clock: timeutil.NewFakeClock(),
	})
	require.NoError(t, err)
	t.Cleanup(manager.Close)
	plugin := &sdkPlugin{Manager: manager, kind: kind}
	require.NoError(t, h.ctrl.OnPluginStart(testPlugin, config.PluginMeta{ID: testPlugin}, backendOf(plugin)))
	h.admitting()
	return h, plugin
}

// says gives the source its lines, and has it end after them.
func (p *sdkPlugin) says(source string, lines ...string) {
	script := p.kind.Script(source)
	script.Write(lines...)
	script.End()
}

// inContainer puts a source in another container than the one logtest gives them.
func inContainer(name string) func(*sdklogs.LogSource) {
	return func(s *sdklogs.LogSource) { s.Labels["container"] = name }
}

// bySource is the text of the lines of a read by the source they came from, in the order the source wrote them: the order across the sources is the scheduler's.
func bySource(result *hostlogs.HeadlessResult) map[string][]string {
	texts := map[string][]string{}
	for _, l := range result.Lines {
		texts[l.SourceID] = append(texts[l.SourceID], l.Content)
	}
	return texts
}

// lineOf is the line of a read with the text.
func lineOf(result *hostlogs.HeadlessResult, text string) sdklogsv1.LogLine {
	for _, l := range result.Lines {
		if l.Content == text {
			return l
		}
	}
	return sdklogsv1.LogLine{}
}

func TestAReadOfTheSDKsManagerGivesTheLinesOfTheDefaultSourcesAndNothingOfTheOthers(t *testing.T) {
	h, plugin := newSDKHost(t, logtest.Container("api-1", 1), logtest.Container("api-2", 2),
		logtest.Container("init-db", 3, logtest.NotDefault, inContainer("init")))
	plugin.says("api-1", "2030-01-01T00:00:00Z one", "two")
	plugin.says("api-2", "three")
	plugin.says("init-db", "never read")

	result, err := h.reads(aHeadlessRequest())

	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"api-1": {"one", "two"}, "api-2": {"three"}}, bySource(result))
	assert.False(t, result.Truncated)
	assert.True(t, result.SourceMayBeTruncated)
	for _, l := range result.Lines {
		assert.Equal(t, map[string]string{"pod": l.SourceID, "container": "c", "node": "n1"}, l.Labels, "the labels of the source, from its table")
		assert.False(t, l.Replay, "a headless read asks for no replay markers")
	}
	assert.Equal(t, time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC), lineOf(result, "one").Timestamp, "the time a source wrote at the head of its line")
	assert.True(t, lineOf(result, "two").Timestamp.IsZero(), "a line that has none has the zero time")
	assert.Empty(t, plugin.kind.Script("init-db").Opens(), "a source outside the default rule is not opened")
	opens := plugin.kind.Script("api-1").Opens()
	require.Len(t, opens, 1)
	assert.False(t, opens[0].Follow, "a read does not follow")
	sessions, listErr := plugin.ListSessions(nil)
	require.NoError(t, listErr)
	assert.Empty(t, sessions, "the host closed the session at the plugin")
	assert.Zero(t, h.clock.pending())
}

func TestTheTailOfAReadIsSharedByTheSourcesTheSDKSelects(t *testing.T) {
	// Each of two sources gets half of the tail, and no source gets fewer than 50 lines.
	for asked, want := range map[int64]int64{0: 100, 10: 50, 5000: 2500} {
		t.Run(strconv.FormatInt(asked, 10), func(t *testing.T) {
			h, plugin := newSDKHost(t, logtest.Container("api-1", 1), logtest.Container("api-2", 2))
			plugin.says("api-1")
			plugin.says("api-2")
			request := aHeadlessRequest()
			request.TailLines = asked

			_, err := h.reads(request)

			require.NoError(t, err)
			for _, source := range []string{"api-1", "api-2"} {
				opens := plugin.kind.Script(source).Opens()
				require.Len(t, opens, 1, source)
				assert.Equal(t, want, opens[0].TailLines, source)
			}
		})
	}
}

func TestATargetReadsTheSourcesItNamesThroughTheSDKsManager(t *testing.T) {
	sources := []sdklogs.LogSource{
		logtest.Container("api-1", 1), logtest.Container("api-2", 2, inContainer("sidecar")),
		logtest.Container("init-db", 3, logtest.NotDefault, inContainer("init")),
	}
	for name, c := range map[string]struct {
		target string
		want   map[string][]string
	}{
		"a container": {"sidecar", map[string][]string{"api-2": {"two"}}},
		"a pod":       {"api-1", map[string][]string{"api-1": {"one"}}},
		"a container the default rule leaves out": {"init", map[string][]string{"init-db": {"three"}}},
		"a value no source has":                   {"nobody", map[string][]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			h, plugin := newSDKHost(t, sources...)
			plugin.says("api-1", "one")
			plugin.says("api-2", "two")
			plugin.says("init-db", "three")
			request := aHeadlessRequest()
			request.Target = c.target

			result, err := h.reads(request)

			require.NoError(t, err, "a target that selects nothing is a read with no lines")
			assert.Equal(t, c.want, bySource(result))
			opened := 0
			for _, source := range []string{"api-1", "api-2", "init-db"} {
				opened += len(plugin.kind.Script(source).Opens())
			}
			assert.Len(t, c.want, opened, "only the sources the target names are opened")
		})
	}
}

func TestASourceThatFailsInTheSDKsManagerGivesItsClassOrLeavesTheOutputOfTheOthers(t *testing.T) {
	t.Run("no source gave output", func(t *testing.T) {
		h, plugin := newSDKHost(t, logtest.Container("api-1", 1))
		plugin.kind.Script("api-1").Fail("FORBIDDEN", "PLUGIN-TEXT secret token=hunter2")

		result, err := h.reads(aHeadlessRequest())

		assert.Nil(t, result)
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), "the SDK writes a line for a source that failed, and the read is the class of the failure all the same")
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "hunter2")
	})
	t.Run("another source did", func(t *testing.T) {
		h, plugin := newSDKHost(t, logtest.Container("api-1", 1), logtest.Container("api-2", 2))
		plugin.kind.Script("api-1").Fail("FORBIDDEN", "No access.")
		plugin.says("api-2", "output")

		result, err := h.reads(aHeadlessRequest())

		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"api-1": {"failed: FORBIDDEN: No access."}, "api-2": {"output"}}, bySource(result),
			"the output of the sources that did not fail is the read, with the line that says one failed")
	})
}

func TestAReadOfSeveralSourcesKeepsTheNewestLinesAndLeavesTheOldestOut(t *testing.T) {
	// Five sources of fifty lines and a tail of 200: each source sends all its lines (a source is read for at least 50), 250 in all, and the read keeps the 200 newest. Which come first is up to the scheduler, and
	// the newest are the ones that were written last: the times of the lines are chosen so that the ten oldest lines of every source are the 50 oldest of all.
	names := []string{"p1", "p2", "p3", "p4", "p5"}
	sources := make([]sdklogs.LogSource, len(names))
	for i, name := range names {
		sources[i] = logtest.Container(name, int64(i+1))
	}
	h, plugin := newSDKHost(t, sources...)
	start := time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC)
	want := map[string][]string{}
	for i, name := range names {
		lines := make([]string, 50)
		for j := range lines {
			text := fmt.Sprintf("%s-%02d", name, j)
			lines[j] = start.Add(time.Duration(j*len(names)+i)*time.Second).Format(time.RFC3339) + " " + text
			if j >= 10 {
				want[name] = append(want[name], text)
			}
		}
		plugin.says(name, lines...)
	}
	request := aHeadlessRequest()
	request.TailLines = 200

	result, err := h.reads(request)

	require.NoError(t, err)
	assert.Equal(t, want, bySource(result), "the lines that were left out are the oldest, of every source, and not the lines of the sources that came last")
	assert.Len(t, result.Lines, 200)
	assert.True(t, result.Truncated)
}
