package desktop_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	checksdesktop "github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
)

func TestAChangeOfFindingsWakesTheBadgesAndTellsTheWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var badges, told []string
		events := checksdesktop.NewEvents(func(topic, _ string) { told = append(told, topic) })

		checksdesktop.Wake(func(pluginID, connection string) { badges = append(badges, pluginID+"/"+connection) }, events)("p", "c")
		time.Sleep(time.Second)
		synctest.Wait()

		require.Equal(t, []string{"p/c"}, badges)
		require.Equal(t, []string{checksdesktop.Topic}, told)
	})
}
