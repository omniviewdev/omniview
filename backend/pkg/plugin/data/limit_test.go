package data

import (
	"errors"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

func TestCompareAndSwapRefusesAValueOverTheLimitAndSetDoesNot(t *testing.T) {
	// The host's limit is its own safety limit, far above the 512 KiB that the runtime's pluginData refuses at (src/ui/pluginData.ts, LIMIT): the previous UI's functional updates write through
	// CompareAndSwap and store more than that.
	if maxValueBytes != 8*1024*1024 {
		t.Fatalf("maxValueBytes is %d, and the host's limit is 8 MiB", maxValueBytes)
	}

	var told heard
	c := NewController(logging.NewNop(), appstate.NewTestService(t), told.tell)
	// A string's text is its characters between two quotes, so this one is exactly at the limit.
	exact := strings.Repeat("x", maxValueBytes-2)

	// One byte over, and a string that is over in bytes and under it in characters.
	for _, over := range []any{exact + "x", strings.Repeat("é", maxValueBytes/2)} {
		swapped, err := c.CompareAndSwap("test", "big", "", over)
		if swapped || !errors.Is(err, ErrValueTooLarge) {
			t.Fatalf("a value over the limit: %v, %v", swapped, err)
		}
	}
	held, err := c.GetSnapshot("test", "big")
	if err != nil || held.Revision != "" {
		t.Fatalf("a refused value was written: %q, %v", held.Revision, err)
	}
	if got := told.take(); len(got) != 0 {
		t.Fatalf("a refused value told %v", got)
	}

	// The count is exact: the limit itself is accepted, and HTML is not counted escaped, as the page's JSON.stringify counts it (`<` is one byte).
	if err = checkSize(exact); err != nil {
		t.Fatalf("a value at the limit: %v", err)
	}
	if err = checkSize(strings.Repeat("<", maxValueBytes/5)); err != nil {
		t.Fatalf("a value under the limit whose characters Go would escape: %v", err)
	}

	// What the previous UI writes through CompareAndSwap, over the runtime's own limit, is accepted.
	swapped, err := c.CompareAndSwap("test", "icons", "", strings.Repeat("x", 600*1024))
	if err != nil || !swapped {
		t.Fatalf("a value of 600 KiB: %v, %v", swapped, err)
	}
	if got := told.take(); len(got) != 1 {
		t.Fatalf("a value of 600 KiB told %v", got)
	}

	// Set is not bounded.
	if err = c.Set("test", "plain", strings.Repeat("x", maxValueBytes+1024)); err != nil {
		t.Fatalf("Set of a value over the limit: %v", err)
	}
}
