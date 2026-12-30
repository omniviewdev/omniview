// Package signals is the one place the host reads signals through. A signal is a number, a series of numbers, a log or an event that a plugin's provider answers for a
// connection, as the frames of the SDK's signals package. The hub decides who may read which signal, finds the provider, and checks what the provider sends back; the
// hub needs neither a window nor a plugin process. The host supplies its providers, access policy and optional source preferences to [New].
//
// # Who may read
//
// Every call names the [invocation.Principal] it is made for. The hub asks the rules of package access whether that caller may read the connection of each subject
// ([access.Policy.Permits]), and it holds no rule of its own. The question is asked first and in a fixed order: the rule of the caller's kind, then the rules for
// the connection, then whether a provider is there to answer, and only then a cache, a queue or a read. A connection that the caller may not read has one answer, whether it
// exists or not. An additional source configured by the host needs permission of its own. Both permissions are checked again on delivery, including a cache hit, a reused
// range and every poll. A caller sees only its own subjects and signals, even when it shares work with a caller of wider reach. The host may give one call that it has
// gated itself rules of its own in place of the policy ([QueryRequest.Rules]). A catalog under such rules asks no source that
// they refuse, and says where one would be chosen all the same ([Choice.Refused]).
//
// A current read that names no instant is of now, on the grid of [CurrentStep].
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
// # Discovery and reads
//
// [Hub.Catalog] resolves the applicable sources of each signal. [Hub.Query] joins reads of the same pairs. Discovery and samples take turns by principal in one queue.
// The hub batches only subjects asking for the same signals. It splits a batch at the provider's limits rather than asking for extra pairs or cutting an answer short.
// At a deadline the caller keeps the frames already available and gets a failed status for the rest. Canceling a reader stops only work no other reader needs.
//
// The cache counts pairs, not provider calls. Each key names both connections, the source, the catalog epoch, the subject, the signal and the requested window.
// A hit refreshes recency, not expiry. Agent sessions, automation grants and the host's background reads together can fill at most half the cache and take no
// ordinary entry for room in the pair cache; a hit of any other reader makes an entry of theirs ordinary.
// When the descriptor allows range reuse, the hub reads just the holes on the same grid, repeating their touching boundaries. A cached range can cover at most the
// part of the grid already reached when the host received it. A change of catalog epoch or [Hub.Retire] on either connection fences late replies.
//
// [Hub.Read] uses the same path for bounded pages and series summaries. A continuation belongs to the principal and request that opened it.
// [Hub.Observe] reads immediately and again no sooner than the largest of the caller's interval, the descriptors' minimum intervals and [PollFloor].
// An interest keeps its share between reads, not a worker. A busy sink misses ticks rather than accumulating answers; the next delivery says so.
//
// # Live sessions
//
// [Hub.Open] opens one logs or events signal of one origin for a caller of the host or of a window, from the source that a read would choose, when that source streams it.
// A session has one holder and one provider session, and is never reopened by the host. It lasts no longer than the context it was opened with. Its frames are admitted one
// by one against the session: their order, their kind and source, the numbers and the subjects of their new table entries, and the tables that the SDK bounds. A frame or a
// report that fails ends the session. Its sink is called one call at a time and keeps nothing waiting, and is told why the session ended in the host's words.
// [MaxLiveSessions] and [MaxPrincipalLiveSessions] bound them, counting a session until its provider has let go of it.
//
// # Datasource settings
//
// [Hub.Configure] brokers the settings of a connection's datasources ([signals.Configurer]) for a window, and keeps the provider to itself. Reading the form and the list
// needs the connection's permission alone. Everything that sends a credential or changes where one is sent is first put to a person ([ConfigApprover]) as a
// [ConfigQuestion], and only what was asked about is sent, once the caller, the rules and the provider are found as they were. A connection has one operation at a time.
// The host stores no datasource and no secret: the plugin holds the one, and a credential is bound to a slot that the datasource names.
//
// A service over [Hub.Configure] tells [ErrBusy], [ErrNotConfirmed] and [UncertainSaveError] with [errors.Is] and [errors.As] before it maps an error by its class. A
// dialog cleans control and bidirectional characters out of every text of a question and shows one question at a time. It shows a setting's Value AND its URLOrigins,
// and flags the characters that are not ASCII in the value of a setting that has no origin: nothing else says that a host is not the one it looks like. The audit gateway
// keeps these calls denied. A plugin page shares its window's realm: it can raise a question, and never answer one.
//
// [Hub.TrySource] and [Hub.SetUpSource] are for a source that is not saved. A sign-in reaches it only through the host's port ([SignIns]): no message holds a
// secret. [Hub.SetUpSource] is all or none: what it is about to make is written down, in a document beside the saved routes, before it makes it, and is taken off
// once the sharing is saved. What a set-up that did not finish left is removed, as far as that needs no plugin, by [Hub.SetSignIns] at the start, and the plugin's datasource
// before the next operation on its connection; until then it is not listed, offered or leased.
//
// # Health
//
// The hub keeps in memory, for each source (a provider's connection and a datasource of it), what it has heard of it ([SourceHealth]): when it last answered; since
// then, the first failure, the class of the last one, their count and the connections whose reads failed; and, apart from those, the answers that held only rows that
// say "failed". It is written by the answers of the reads that the hub makes anyway and by the test of a saved datasource; the hub reads no source to learn it, keeps
// no text of a plugin or a server, and saves none of it. docs/signals/decisions.md holds the table of what each answer is. A retirement drops the records of what it
// retires, so an answer that comes after it writes nothing, and the source is not read yet again; a save or a delete of a datasource, and [Hub.SignInChanged], drop
// that datasource's alone. At most [MaxSourceRecords] are kept. [Hub.SourceHealth] answers a window, and [Hub.OnHealthChanged] is told at most once each
// [HealthEventInterval].
//
// # Saved routes
//
// [Saved] holds what a person saved: bindings, which give a connection further sources, and preferences, which choose among them. It reads its two documents once, and
// its reads do no I/O. [Hub.AddBinding] asks a person first, as the settings do, and holds both connections while the question stands. A binding that is added or removed
// retires the connection that it is about; a preference retires nothing, and each read takes one snapshot of them. An uninstall ([Hub.EraseSaved]) and the removal of a
// connection ([Hub.EraseConnection]) take every record that names it. A document that cannot be read gives nothing and is not written over; an erasure that comes then,
// or that cannot be written, is owed, and is made before anything of the document is used.
//
// A binding is consulted only for a connection whose own plugin serves signals: the hub reaches that provider first and adds sources to it. Bindings for other
// connections are refused ([ErrNoSignals]); routing them across plugins is not built.
//
// # Lifetime and diagnostics
//
// Close an [Interest] when its answers are no longer needed, and a [Live] when its frames are not. [Hub.Close] cancels readers, provider calls and sinks, ends the live
// sessions and waits for their providers to let go of them. A provider ignoring cancellation keeps its slot until it returns but cannot publish. One timer serves the
// earliest wake; idle caches and live sessions need neither a timer nor a goroutine. [Hub.Diagnostics] samples live state on request. The host registers that sample
// with telemetry. Spans use [telemetryutil.StartOp] under the tracer "omniview.signals".
package signals
