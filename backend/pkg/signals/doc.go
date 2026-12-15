// Package signals is the one place the host reads signals through. A signal is a number, a series of numbers, a log or an event that a plugin's provider answers for a
// connection, as the frames of the SDK's signals package. The hub decides who may read which signal, finds the provider, and checks what the provider sends back; the
// windows, the agents and the checks of the host read through it and through nothing else.
//
// # Who may read
//
// Every call names the [invocation.Principal] it is made for. The hub asks the rules of package access whether that caller may read the connection of each subject
// ([access.Policy.Permits]), and it holds no rule of its own. The question is asked first and in a fixed order: the rule of the caller's kind, then the rules for
// the connection, then whether a provider is there to answer, and only then a cache, a queue or a read. A connection that the caller may not read has one answer, whether it
// exists or not. Because the check is made for each call, before any cache is looked at, a cache and a coalesced read are shared between callers of different reach, and a
// result goes only to a caller that passed the check for the pair it asks for.
//
// # What a provider sends
//
// A provider is untrusted. [Admit] checks every frame of its response against the request: the frame is valid, of the kind of the descriptor of its signal, for a signal and
// subjects that were asked through the connection of the request, from the source that was asked, and within the caps on bytes, points, rows and series. Values must match the
// requested unit and time window. A source time ahead of the host's clock by more than [signals.MaxClockSkew] is made the host's clock, and the frame says so in its truncation.
// A refused frame is replaced by a frame of no data. The message of every frame of no data, including one from a provider, is in the host's own words.
//
// # Errors
//
// [Table] holds each of the eight classes with its frame status, check reason, gRPC code and host sentence. [ProviderClassOf] classifies untrusted provider errors.
// A limit that is passed ([MaxInterests], [MaxRequestedPairs] and the rest in limits.go) is [ClassTooLarge] and never a cut that nobody is told of.
//
// # Time and diagnostics
//
// The hub uses the time package, and its tests run in testing/synctest bubbles with no sleeps. Its spans are started with [telemetryutil.StartOp] under the tracer
// "omniview.signals". A test (boundary_test.go) holds every package here to a list of permitted direct imports.
//
// # Discovery and reads
//
// [Hub.Catalog] resolves the applicable sources of each signal. [Hub.Query] shares the same discovery,
// scheduler and completed pairs across principals. A caller receives only the requested pairs it may
// still read. [Hub.Retire] fences work on either the subject's connection or a configured source's.
// Range reuse, polling and the bounded reader build on this path. S2 adds the provider wire and S4
// supplies the host's configured sources and preferences.
package signals
