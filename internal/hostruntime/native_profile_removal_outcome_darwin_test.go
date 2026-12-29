//go:build darwin && !server

package hostruntime

import (
	"context"
	"errors"
	"testing"
)

func TestOnlyACallbackWithoutAnErrorIsARemovalDone(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{{nil, 0}, {context.DeadlineExceeded, 7}, {errors.New("the store is in use"), 5}} {
		if code, _ := nativeRemovalOutcome(tc.err); code != tc.code {
			t.Errorf("%v: exit %d, want %d", tc.err, code, tc.code)
		}
	}
}
