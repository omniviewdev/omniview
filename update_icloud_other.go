//go:build !darwin

package main

// syncedByFileProvider is about macOS bundles only.
func syncedByFileProvider(string) bool { return false }
