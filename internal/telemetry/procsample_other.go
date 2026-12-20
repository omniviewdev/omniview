//go:build !linux && !windows && !(darwin && cgo)

package telemetry

// readProcesses has no reader on this platform: the sampler records nothing here, never zero.
func readProcesses(_ int, _ map[int]struct{}, out []procSample) []procSample { return out }
