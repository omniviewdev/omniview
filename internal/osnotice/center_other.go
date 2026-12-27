//go:build !darwin || !cgo || ios || server || purego

package osnotice

// NewCenter is nil: this build has no notifications of the system.
func NewCenter(func(id string)) Center { return nil }
