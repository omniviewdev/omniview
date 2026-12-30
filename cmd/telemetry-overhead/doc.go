// Command telemetry-overhead measures what the host's telemetry hub costs at each consent
// level (collection architecture plan 02 §2.8, experiment E10).
//
// It drives the real hub ([hub.New], with its store, sampling processors and upload policy)
// with a fixed span mix at a fixed rate, and reports process CPU (user+system) and RSS for
// each level. Upload goes to a local HTTP server in the sweep process; nothing leaves the
// machine. It is a command, not a test, so `go test ./...` never runs it.
//
// Two modes:
//
//	run    one measurement in this process, printed as one JSON line (also useful with
//	       -cpuprofile to find the top cost)
//	sweep  repetitions of every level and rate, each in a fresh child process, levels shuffled
//	       within each repetition, with paired deltas against off printed as a table
//
// Run it through scripts/perf/telemetry-overhead.sh, which pins the CPUs and sets GOMAXPROCS.
package main
