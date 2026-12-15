// Package signals is the one place the host reads signals through. A signal is a number, a series of numbers, a log or an event that a plugin's provider answers for a
// connection, as the frames of the SDK's signals package. The hub decides who may read which signal, finds the provider, and checks what the provider sends back; the
// windows, the agents and the checks of the host read through it and through nothing else.
//
// # Who may read
//
// Every call names the [invocation.Principal] it is made for. The hub asks the rules of package access whether that caller may read the connection of each subject
// ([access.Policy.Permits]), and it holds no rule of its own. The question is asked first and in a fixed order (see [Hub.Reach]): the rule of the caller's kind, then the rules for
// the connection, then whether a provider is there to answer, and only then a cache, a queue or a read. A connection that the caller may not read has one answer, whether it
// exists or not. Because the check is made for each call, before any cache is looked at, a cache and a coalesced read are shared between callers of different reach, and a
// result goes only to a caller that passed the check for the pair it asks for.
//
// # What a provider sends
//
// A provider is untrusted. [Admit] checks every frame of its response against the request: the frame is valid, of the kind of the descriptor of its signal, for a signal and
// subjects that were asked through the connection of the request, from the source that was asked, and within the caps on bytes, points and series. A time that is ahead of
// the host's clock by more than [signals.MaxClockSkew] is made the host's clock, and the frame says so in its truncation. A frame that fails is replaced by a frame of no data
// whose message is the host's own words, so that nothing a provider wrote reaches a caller as a sentence of the host's.
//
// # Errors
//
// [Table] is the one table of errors: eight classes, each with the status of the frame row that says it and the reason that a check gives for a value it could not read.
// A limit that is passed ([MaxInterests], [MaxRequestedPairs] and the rest in limits.go) is [ClassTooLarge] and never a cut that nobody is told of.
//
// # Time and diagnostics
//
// The hub uses the time package, and its tests run in testing/synctest bubbles with no sleeps. Its spans are started with [telemetryutil.StartOp] under the tracer
// "omniview.signals". The hub imports no window, no plugin and no internal package, so a test (boundary_test.go) holds it to a list of what it may import.
//
// # What is not here yet
//
// This is the core: the ports, the errors, the limits, the reach of a call and admission. The catalog, the query core with its cache and range reuse, the poller and the
// reader are added to the hub in the changes that follow, each behind the same check. The provider contract's wire, and the settings a datasource is configured with, are the
// provider contract's (S2 and S4), which extend the SDK's types and [Providers] in place.
package signals
