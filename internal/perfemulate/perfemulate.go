// Package perfemulate is the host side of low-end emulation (plans/06 section 2.8). `task run:lowend`
// limits the host's CPUs and memory and sets OMNIVIEW_PERF_EMULATE; this package makes the host report the emulated
// machine class, and makes the host and its plugins use the emulated number of processors.
//
// Only a development build honours the variable. A release build ignores it, so a stray value in a user's environment
// can never change the machine class a release reports.
package perfemulate

import (
	"os"
	"runtime"
	"strconv"
	"sync"

	"github.com/omniviewdev/omniview/internal/version"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/machineclass"
)

// EnvVar selects the profile: "low" or "mid".
const EnvVar = "OMNIVIEW_PERF_EMULATE"

// GOMAXPROCSEnvVar is the Go runtime's processor limit, set on every plugin the host starts.
const GOMAXPROCSEnvVar = "GOMAXPROCS"

const (
	gib = 1 << 30

	lowCPUs       = 2
	lowMemGiB     = 6
	lowGOMAXPROCS = 2
	midCPUs       = 8
	midMemGiB     = 14
	midGOMAXPROCS = 6
)

// Profile is one emulated machine.
type Profile struct {
	// Name is the value of EnvVar.
	Name string
	// CPUs and MemBytes are the machine class the host reports. They score to the tier of the same name.
	CPUs     int
	MemBytes uint64
	// GOMAXPROCS is the processor limit of the host and its plugins; it matches the CPU quota that `task run:lowend` sets.
	GOMAXPROCS int
}

// Profiles by name. low scores 0 (c1-2, m4), mid scores 4 (c5-8, m16).
//
//nolint:gochecknoglobals // constant table
var profiles = map[string]Profile{
	"low": {Name: "low", CPUs: lowCPUs, MemBytes: lowMemGiB * gib, GOMAXPROCS: lowGOMAXPROCS},
	"mid": {Name: "mid", CPUs: midCPUs, MemBytes: midMemGiB * gib, GOMAXPROCS: midGOMAXPROCS},
}

// Parse returns the profile a value selects. A value that names no profile, and every value in a release build, select none.
func Parse(value string, development bool) (Profile, bool) {
	if !development {
		return Profile{Name: "", CPUs: 0, MemBytes: 0, GOMAXPROCS: 0}, false
	}
	p, ok := profiles[value]
	return p, ok
}

// Active is the profile this process was started with, read once.
//
//nolint:gochecknoglobals // one read per process, like telemetry.Machine
var Active = sync.OnceValues(func() (Profile, bool) {
	return Parse(os.Getenv(EnvVar), version.IsDevelopment())
})

// Apply replaces the detected CPUs and memory with the profile's. Power state stays as detected.
func (p Profile) Apply(info machineclass.Info) machineclass.Info {
	info.LogicalCPUs = p.CPUs
	info.TotalMemBytes = p.MemBytes
	return info
}

// Detect is machineclass.Detect with the active profile applied. emulated is true when a profile is active.
func Detect() (machineclass.Info, bool) {
	info := machineclass.Detect()
	if p, ok := Active(); ok {
		return p.Apply(info), true
	}
	return info, false
}

// EnvEntry is the GOMAXPROCS environment entry for a child process.
func (p Profile) EnvEntry() string {
	return GOMAXPROCSEnvVar + "=" + strconv.Itoa(p.GOMAXPROCS)
}

// WithPluginEnvironment returns env with the active profile's GOMAXPROCS entry, replacing any other. It returns env itself
// when no profile is active.
func WithPluginEnvironment(env []string) []string {
	p, ok := Active()
	if !ok {
		return env
	}
	clean := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if len(entry) >= len(GOMAXPROCSEnvVar)+1 && entry[:len(GOMAXPROCSEnvVar)+1] == GOMAXPROCSEnvVar+"=" {
			continue
		}
		clean = append(clean, entry)
	}
	return append(clean, p.EnvEntry())
}

// LimitHost sets this process's processor limit to the active profile's. The runtime read GOMAXPROCS before main, so a
// host started without it in its environment needs this call. It reports whether a profile is active.
func LimitHost() (Profile, bool) {
	p, ok := Active()
	if ok {
		runtime.GOMAXPROCS(p.GOMAXPROCS)
	}
	return p, ok
}
