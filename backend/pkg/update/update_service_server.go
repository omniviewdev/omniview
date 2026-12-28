//go:build server

package update

// A server build is updated by the server that hosts it, never by itself.
const updatesSupportedByBuild = false
