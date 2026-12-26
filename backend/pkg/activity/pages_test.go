package activity

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

func tellFromPage(t *testing.T, f *FrontendService, plugin, title string) (sdk.Record, error) {
	t.Helper()
	ctx := frontendCaller(1)
	session, err := f.Subscribe(ctx)
	require.NoError(t, err)
	spec := taskSpec(title)
	if plugin != "" {
		spec.Source = &sdk.Source{PluginID: plugin}
	}
	encoded, err := json.Marshal(spec)
	require.NoError(t, err)
	return f.PublishMessage(ctx, session.ID, string(encoded))
}

func TestAMessageSaysWhoToldIt(t *testing.T) {
	f := newFeedFrontend(t)
	s := f.Service
	_, err := tellFromPage(t, f, "alpha", "from a page")
	require.NoError(t, err)
	_, err = tellFromPage(t, f, "", "from nobody")
	require.NoError(t, err)
	_, err = s.publishMessage(hostOwner, taskSpec("from the host"))
	require.NoError(t, err)
	publish(t, s.Reporter("alpha", "1"), "from its process", "info")

	all := titles(s.Snapshot())
	require.Equal(t, [2]string{"page", "alpha"}, [2]string{all["from a page"].Via, all["from a page"].Page})
	require.Empty(t, all["from a page"].Source.PluginID, "what a page says of itself is no proof")
	require.Equal(t, [2]string{"page", ""}, [2]string{all["from nobody"].Via, all["from nobody"].Page})
	require.Equal(t, "host", all["from the host"].Via)
	require.Equal(t, "process", all["from its process"].Via)
	require.Equal(t, "alpha", all["from its process"].Source.PluginID)

	for _, plugin := range []string{"../x", "a b", strings.Repeat("a", 300)} {
		_, err = tellFromPage(t, f, plugin, "bad")
		require.Error(t, err)
	}
}

func TestTheSameTextOfTwoPluginsPagesIsTwo(t *testing.T) {
	f := newFeedFrontend(t)
	one, err := tellFromPage(t, f, "alpha", "Failed to load")
	require.NoError(t, err)
	two, err := tellFromPage(t, f, "beta", "Failed to load")
	require.NoError(t, err)
	require.NotEqual(t, one.ID, two.ID)
}

func TestTheNameOfAPageIsKeptBesideTheHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		require.NoError(t, s.ActivateProducer("ui"))
		spec := taskSpec("kept")
		spec.Source = &sdk.Source{PluginID: "alpha"}
		told, err := s.publishMessage("ui", spec)
		require.NoError(t, err)
		time.Sleep(checkpointInterval)
		synctest.Wait()
		history, err := root.ReadFile(historyFile)
		require.NoError(t, err)
		require.NotContains(t, string(history), "alpha", "an earlier host puts a history aside that has more in it")
		require.Equal(t, "alpha", titles(reopen(t, root).Snapshot())["kept"].Page)

		require.NoError(t, s.ClearHistory())
		require.NotContains(t, readIf(t, root, pagesFile), told.ID)

		require.NoError(t, root.WriteFile(pagesFile, []byte("{"), 0o600))
		require.Nil(t, reopen(t, root).LoadFailure())
	})
}

func readIf(t *testing.T, root *appstate.ScopedRoot, name string) string {
	t.Helper()
	data, err := root.ReadFile(name)
	if err != nil {
		return ""
	}
	return string(data)
}

func TestARepeatedMessageSaysWhenItCameLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newActionBaselineService(t)
		reporter := s.Reporter("alpha", "1")
		first := publish(t, reporter, "again", "error")
		require.Empty(t, titles(s.Snapshot())["again"].RepeatedAt)
		time.Sleep(30 * time.Second)
		at := now()
		publish(t, reporter, "again", "error")
		require.NoError(t, s.markRead([]string{first.ID}))
		got := titles(s.Snapshot())["again"]
		require.Equal(t, 2, got.Count)
		require.Equal(t, at, got.RepeatedAt, "to be read is no repeat")
	})
}

// Whose a run is, is the host's to say too: one that a page began is not the host's because it names no plugin.
func TestEveryRecordSaysWhichWayItCame(t *testing.T) {
	f := newFeedFrontend(t)
	_, page := newFeedWindow(1)
	sub, err := f.SubscribeWithText(page)
	require.NoError(t, err)
	_, err = f.BeginTask(page, sub.ID, `{"presentation":{"title":"of a page"}}`)
	require.NoError(t, err)
	_, err = f.Service.Reporter("acme", "1").BeginTask(t.Context(), sdk.BeginTaskRequest{Spec: messageSpec("of a process", "")})
	require.NoError(t, err)
	beginWork(t, f.Service, "of the host")
	got := map[string]string{}
	for title, record := range titles(f.Service.Snapshot()) {
		got[title] = record.Via
	}
	require.Equal(t, map[string]string{"of a page": viaPage, "of a process": viaProcess, "of the host": ViaHost}, got)
}
