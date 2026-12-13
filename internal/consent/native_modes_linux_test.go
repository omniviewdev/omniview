//go:build !server && !mcp && linux && !android && cgo && !purego

package consent

// registerNativeModes adds nothing: the native proofs do not run on Linux.
func registerNativeModes(map[string]func(rest string) int) {}
