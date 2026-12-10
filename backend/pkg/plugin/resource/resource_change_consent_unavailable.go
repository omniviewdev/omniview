//go:build !darwin || ios || !cgo || server

package resource

import "context"

// NativeResourceChangeReviewAvailable is false without verified native attachment
// and dismissal. In particular, a Wails server request never proves native origin.
const NativeResourceChangeReviewAvailable = false

func (*controller) showResourceChangeReview(context.Context, *preparedResourceChange, func() error) error {
	return unavailableResourceChange()
}
