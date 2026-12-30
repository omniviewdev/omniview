//go:build !darwin && !linux

package devdisk

import "context"

// processBusy answers busy for every path: this platform has no process reader.
func processBusy(context.Context) func(string) bool {
	return alwaysBusy
}
