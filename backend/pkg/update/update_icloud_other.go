//go:build !darwin

package update

// syncedByFileProvider is about macOS bundles only.
func syncedByFileProvider(string) bool { return false }
