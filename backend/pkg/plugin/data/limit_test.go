package data

import (
	"errors"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

func TestCompareAndSwapRefusesAValueOverTheLimitAndSetDoesNot(t *testing.T) {
	// The runtime's pluginData refuses a value at the same 512 KiB before it asks (src/ui/pluginData.ts, LIMIT): the two limits are one.
	if maxValueBytes != 512*1024 {
		t.Fatalf("maxValueBytes is %d, and the limit of the runtime's pluginData is 512 KiB", maxValueBytes)
	}

	var told heard
	c := NewController(logging.NewNop(), appstate.NewTestService(t), told.tell)
	// A string's text is its characters between two quotes, so this one is exactly at the limit.
	exact := strings.Repeat("x", maxValueBytes-2)
	swapped, err := c.CompareAndSwap("test", "big", "", exact)
	if err != nil || !swapped {
		t.Fatalf("a value at the limit: %v, %v", swapped, err)
	}
	held, err := c.GetSnapshot("test", "big")
	if err != nil {
		t.Fatal(err)
	}
	told.take()

	// One byte over, and a string that is over in bytes and under it in characters.
	for _, over := range []any{exact + "x", strings.Repeat("é", maxValueBytes/2)} {
		swapped, err = c.CompareAndSwap("test", "big", held.Revision, over)
		if swapped || !errors.Is(err, ErrValueTooLarge) {
			t.Fatalf("a value over the limit: %v, %v", swapped, err)
		}
	}
	after, err := c.GetSnapshot("test", "big")
	if err != nil || after.Revision != held.Revision {
		t.Fatalf("a refused value changed the key: %q, %v", after.Revision, err)
	}
	if got := told.take(); len(got) != 0 {
		t.Fatalf("a refused value told %v", got)
	}

	// The page counts the text as JSON.stringify does, which does not escape HTML: `<` is one byte.
	if swapped, err = c.CompareAndSwap("test", "html", "", strings.Repeat("<", maxValueBytes-2)); err != nil || !swapped {
		t.Fatalf("a value at the limit whose characters Go would escape: %v, %v", swapped, err)
	}
	// Set is not bounded: the previous UI writes through it.
	if err = c.Set("test", "legacy", strings.Repeat("x", 2*maxValueBytes)); err != nil {
		t.Fatalf("Set of a value over the limit: %v", err)
	}
}
