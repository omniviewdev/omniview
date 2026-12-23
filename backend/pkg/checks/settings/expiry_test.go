package settings_test

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
)

func TestASuppressionThatEndedTakesNoRoomAndGoesWithTheNextWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := settings.Open(new(database))
		for i := range settings.MaxSuppressions {
			one := suppression("s" + strconv.Itoa(i))
			one.Expires = time.Now().Add(time.Hour)
			if err := store.PutSuppression("p", "c", one); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(2 * time.Hour)

		if err := store.PutSuppression("p", "c", suppression("new")); err != nil {
			t.Fatal(err)
		}

		if held := store.For("p", "c").Suppressions; len(held) != 1 || held[0].ID != "new" {
			t.Errorf("%d suppressions held", len(held))
		}
	})
}
