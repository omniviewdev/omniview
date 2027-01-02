// Package desktop is the Wails service of signals: what a window asks the host's hub for, and what it is answered. The
// runtime that a page reads signals with is written from this comment and from the goldens in testdata.
//
// # Calls
//
// A request is one string of JSON, at most 4 MiB. It is decoded strictly: a member that is not listed below or that is
// spelled in another case, a member that comes twice and text after the request are refused. The bounds below are
// checked before anything is decoded. An answer is a value that Wails sends as JSON. Every list is a list and never
// null, and every member of an answer is present.
//
//	Catalog(request)    -> CatalogAnswer
//	Query(request)      -> QueryAnswer
//	Read(request)       -> ReadAnswer
//	Watch(request)      -> {key}
//	Open(request)       -> {key}
//	OpenLog(request)    -> {key}
//	SetShown(id, shown)
//	LinesBefore(id, number)      -> {lines}
//	ReadLine(id, number)         -> LineAnswer, or null: the log let go of the line
//	CountLines(id, request)      -> CountsAnswer
//	UpdateSelection(id, request) -> SelectionAnswer
//	ListSources(id, request)     -> SourcesAnswer
//	ListFacetValues(id, request) -> FacetValuesAnswer
//	Ack(id, seq)
//	Close(id)
//	ListSessions()      -> [{session}]
//
//	Settings(request)         -> SettingsAnswer (takesSources false: the plugin keeps no datasources, and the form is empty)
//	ListDatasources(request)  -> DatasourceListAnswer
//	SaveDatasource(request)   -> SaveAnswer
//	DeleteDatasource(request)
//	TestDatasource(request)   -> TestAnswer
//	Refusal(request)          -> TestAnswer, or null: what a built-in refuses of typed settings, with no question and nothing sent
//	TrySource(request)        -> TestAnswer
//	SetUpSource(request)      -> SaveAnswer
//	DiscoverLabels(request)   -> DiscoverAnswer
//	PreviewRecipe(request)    -> QueryAnswer
//
//	ListBindings(request)     -> BindingsAnswer
//	AddBinding(request)
//	RemoveBinding(request)
//	SetPreference(request)
//	ListSaved()               -> SavedAnswer
//
//	SourceHealth()            -> SourceHealthAnswer
//	FoundSources(request)     -> FoundAnswer (request: the connection; served false: the plugin looks for none; known false: it could not say yet)
//	HideFound(request)        -> nothing (request: the connection and found: [{type, where, id}], id where the source was said with one)
//	ShowFound(request)        -> nothing (request: the connection): brings back what was hidden
//
// The calls after ListSessions are the settings of a connection's datasources (see "Datasources" below), what a person saved about a connection's signals (see
// "Saved routes") and what was last heard of each source (see "Health"). They are the host's own screens': the runtime does not export them to plugins.
//
// Every time and step is in microseconds since the Unix epoch, as in a frame.
//
// # Who is answered
//
// A call is made by the window the host's transport authenticated, and by nothing else: no member of a request and no
// string of a page names a caller. The window is admitted first, and nothing of the request of any other caller is read.
// A plugin's page shares the window it runs in, so its calls are that window's: these methods do not separate a page from
// its window. The access rules of the host are asked for that window before the hub reads and again before it answers.
//
// # Subjects
//
// A subject is written as a frame's subject table writes it, without its number and address key:
//
//	{"pluginId": "…", "route": {"connection": "…"}, "reference": <ResourceReference>, "part": {"kind": "…", "name": "…"}}
//
// reference and part are left out for the connection itself. A reference has an address (provider, authority, type,
// scope, which is a list of {dimension, value}, and id) and may have an incarnation. A scope has at most 16 entries, and
// the texts of one subject's route, address, incarnation and part are together at most 16 KiB. Before the hub is asked,
// every reference of a call is admitted against the resource catalog of its route. One refusal refuses the whole call.
// A plugin that starts again, or a source that is retired, between an admission and the read ends the call as
// UNAVAILABLE, and the source that replaced it is told nothing of the subjects: the call may be made again.
//
// # Requests
//
// Catalog:
//
//	{"subject": <subject>}
//
// Query, with at most 256 subjects and 32 signal ids, each once, and exactly one window:
//
//	{"subjects": [<subject>], "signals": ["…"], "window": <window>}
//
// A window is one of
//
//	{"current": {"at": 0, "maxSampleAge": 0}}
//	{"range": {"from": 0, "to": 0, "step": 0}}
//	{"rows": {"since": 0, "until": 0, "limit": 500, "order": "newestFirst"}}
//
// A step of 0 asks for the source's own points, and a maxSampleAge of 0 for the source's own freshness rule. order is
// newestFirst or oldestFirst. A rows window of Query takes one subject and one signal and reads the first page.
//
// Read takes the members of Query and these, each of which may be left out:
//
//	{"maxRows": 0, "cursor": "", "mode": ""}
//
// maxRows bounds the newest rows that are kept of a rows window and is 5,000 when it is 0, as is a rows limit of 0 here.
// cursor is the nextCursor of an earlier Read of the same request by the same window, and is good for five minutes. mode
// "summary", for a range window, answers one summary for each series in place of its frame. maxRows and cursor belong
// to a rows window only.
//
// Watch takes the members of Query and these:
//
//	{"session": "00000000-0000-4000-8000-000000000001", "intervalMs": 0}
//
// session is a UUID that the window chooses. intervalMs, at most a day, is how often the signals are read: the longest
// of it, the signals' own shortest interval and 15 seconds is used.
//
// Open, which starts a live session of one events signal of a subject, and OpenLog, which starts one of a logs signal:
//
//	{"session": "…", "subject": <subject>, "signal": "…", "selection": <selection>, "since": 0, "tail": 0,
//	 "follow": true, "previous": false}
//
// since (microseconds) asks for what is since an instant and tail for the last lines of the whole view; 0 sets neither.
// follow keeps the streams open, and previous asks for the previous instance of each source. A selection is
//
//	{"rules": [{"defaultsOnly": false, "text": "", "where": [{"key": "", "values": [""], "not": false}]}],
//	 "include": [""], "exclude": [""], "limit": 0}
//
// OpenLog takes in place of all but session, and transport,
//
//	{"resume": {"session": "…", "from": 0}}
//
// to read on, from the line of that number, the log that another session of the window reads (see "Logs").
//
// An Open or OpenLog with no selection asks for the default sources; a selection with no rule and nothing included selects none.
// A source is selected when it is not excluded and is included or kept by a rule; limit is how many stream at once.
// UpdateSelection takes {"selection": <selection>} and is refused without one. ListSources takes
// {"text": "", "where": [], "states": [], "cursor": "", "limit": 0} and ListFacetValues {"key": "", "text": "", "cursor": "", "limit": 0}; a limit of 0 is a page of 50, and
// a page holds at most 200. A request and its lists and texts have the caps of the SDK's selection (pkg/signals).
//
// # Sessions
//
// A session is read for a window until the window closes it. The window subscribes to the topic "signals/<session>" and
// then calls Watch: the first answer can come before Watch returns. The data of each event is one payload, a string of
// JSON (testdata/payloads.json), numbered by seq from 1. id and session here are the same: the one that Watch was given.
// Wails sends every event to every window and socket, so a
// session's payloads reach every window, and a window reads only the topics of its own
// sessions.
//
// A watch is sent answers. An answer holds the whole of one poll, and one is out at a time: the next is sent when the
// window has acknowledged the last with Ack(id, seq), and a newer poll replaces an answer that has not been sent.
// A watch ends with the payload {"seq":n,"type":"event","event":{"kind":"ended","cause":"…"}}, after which there is
// nothing:
//
//	completed     the watch ran to its end
//	failed        the host could not read or send it
//	closed        the hub closed it
//	denied        the window may no longer read a subject
//	restarted     the plugin stopped or started again, or a connection changed and a poll met the change first; watch
//	              again
//	reconfigured  a connection changed; watch again
//
// A session is the window's that called Watch. To every other window it does not exist: Ack and Close of its id are
// answered NOT_FOUND with the same words as for an id that nobody holds. An id is one session's at a time, whichever
// window holds it, and a taken id is refused as INVALID_REQUEST. A window holds at most 64 sessions, and one more is
// RESOURCE_LIMIT. A session that ended is listed and counted until it is closed: to read again after an end, Close the
// session and then call Watch. Close returns when the session sends nothing more and its id is free. Each live watch
// also holds its subjects times its signals of the 16,384 pairs that the hub keeps for a window.
//
// A Watch that the page cancelled is answered CANCELLED and leaves no session, but the cancellation can come too late
// for that: a page that cancelled a Watch calls Close with its id, and takes NOT_FOUND to say that there was none.
//
// A window that is retired loses its sessions; a page that was loaded again is the same window, which lists its
// sessions and closes them.
//
// # Live sessions
//
// A live session is opened for a window and for no other caller. One of events is sent payloads of rows, whose frames describe a
// subject before the first row that names it, and the reports of the session: the state of a
// source, the counts (summary), a retirement, that it is ready, and its end. One of a log is sent what "Logs" says. A summary leaves out a count that the
// provider does not know, dropped among them, and is never zero for it. The end says a cause of the list above and
// nothing of what the provider said; restarted is also a stream of the plugin that broke. Nothing of the host opens a
// session again. Lines, labels, the kind of a source, failureCode, failureMessage, endedMessage and the values of a
// facet are the source's own text: they are not redacted, are untrusted, and are never markup.
//
// UpdateSelection answers when the provider has applied the selection. Lines that were sent before it did can follow
// the answer on the topic. So a page shows lines by their source, which it filters by what it has selected, and never
// by where they stand on the topic. It keeps the highest revision that it has seen, takes the answer of the last of
// overlapping calls, and does not wait for a summary, which may have arrived before the answer.
//
// A call of a session that is a watch is UNSUPPORTED, and of one that has ended NOT_FOUND. A cancelled Open or OpenLog is
// answered and left as a cancelled Watch is, and both have 64 sessions of a window between them. The hub gives a
// provider 90 seconds to open a session and 15 to close one.
//
// # Logs
//
// The lines of a log are kept in the host (backend/pkg/logengine), which orders them, finds the level of each and the places in it to color, and numbers them from 1. Sessions of
// one window that ask for the same subject, signal, selection and options read one log, for which the plugin is asked for one stream. It ends with the last of them. A session
// whose UpdateSelection chooses what the others do not reads a log of its own from then on, from the start.
//
// A session is sent payloads of the type log (testdata/log_payloads.json; log_reader.go and log_lines.go say what each member is): the lines of its log in their order, and how
// the log stands, each time that changes. A window that does not keep up is sent less often and then more at a time, and misses nothing but what the host no longer holds or what
// is more than 100,000 lines behind. Lines that are missing are those whose numbers are.
//
// The end of the stream is the status ended, which is said after the last line. The session lives on, and its log can be read, until the window closes it. Only a window that may
// no longer read the log is sent the payload of an end, with the cause denied, at once: it lets go of the lines that it has.
//
// SetShown(id, false) says that no view looks: the log goes on in the host and the session is sent no line, only how the log stands. SetShown(id, true) has it go on where it
// was. A page that was loaded again calls OpenLog with resume: the new session reads the log on from the number, and the one before it is closed. So does a page that missed a
// payload. NOT_FOUND says that no such session is there.
//
// ReadLine reads the fields of one line, which no payload has. CountLines counts the lines that the host holds by their time and level, for a picture of the whole log:
//
//	{"from": 1201, "exclude": ["pod-a/app"]}
//
// counts from the line of that number on, and without the lines of those sources. Its steps are the shortest of a round length, 100 ms and up, of which 120 are enough. Neither
// changes what the session is sent, and a session is not told when the counts are others: lines that came say so.
//
// # Transports
//
// Watch, Open and OpenLog take "transport": "inline", which is what is used when it is left out, or "fetch", and answer {"key"}.
// An inline session sends every payload in its event, and its key is empty. A fetch session sends a payload of more than
// 8 KiB as {"seq":n,"type":"fetch","bytes":k} and holds it until it is acknowledged: the window reads it from the host's
// assets,
//
//	GET /_/signals/<session>/<seq>
//	X-Omniview-Signals-Key: <key>
//
// and acknowledges it as any other. The answer is the payload as it would have been sent, of the content type
// application/json and never to be cached. key is 32 random bytes that Watch, Open or OpenLog returns to its caller: it is in no
// event, address or log of the host, and a page that lost it closes the session. Wails' Debug log writes what a bound
// call answers, and so would hold the key of Watch's answer; a release build discards that log. Every other request under /_/signals gets the same
// 404, whatever is wrong with it: another method, a path written in any other way, a query, a wrong or missing key, a
// session or a number that holds nothing, or one that was acknowledged, closed or retired. There is no range, condition
// or cross-origin access. A held payload counts in what is sent and not acknowledged, as an emitted one does. The key
// keeps other windows and the audit gateway from a payload; a plugin page shares its window's realm and can make the
// calls that the window can.
//
// # Answers
//
// CatalogAnswer (testdata/catalog.json):
//
//	signals:  [{id, kind, unit, display, stream, minIntervalMs, source, provider, status, message, inputs, dimensions,
//	           options, alternatives, alternativesCut}]
//	failures: [{provider, class, message}]
//
// kind is series, numeric, logs or events. source has the member names of a frame's source; provider is {pluginId,
// connectionId}. A claim whose status is not ok describes a signal that cannot be read now. alternatives are the other
// sources that claim the id, each with the members of the signal but its id and alternatives; alternativesCut says that
// there are more of them than are listed. inputs are the names of the
// values that a person supplies for a recipe's source; dimensions is [{key, label}] and options [{kind, label}], both of a
// logs signal alone. No answer holds a recipe.
// failures names each source that the window may read and that could not describe itself.
//
// QueryAnswer (testdata/query.json):
//
//	frames: [<frame>]
//	noData: [{frame, subject, signal}]
//
// A frame is the window JSON of the SDK's pkg/signals (Frame.AppendJSON, FromJSON). A frame of no data has no field to
// say which pair it answers, so noData names it: frame is an index into frames, and subject and signal into the request.
//
// ReadAnswer (testdata/read_page.json, testdata/read_summary.json): the members of QueryAnswer and
//
//	summaries:  [{header, signal, unit, labels, rows, gaps, min, max, mean, last, lastAt}]
//	nextCursor: ""
//	truncated:  {truncated, causes}
//
// header is a frame with no rows and no fields whose meta is the series': source, subject, window and truncation. labels
// are [key, value] pairs. rows counts gaps, and when rows equals gaps the five numbers are zero. nextCursor is empty
// when the source has no further page. truncated says what the host or a source cut; its causes are those of a frame.
//
// # Errors
//
// An error is the host's AppError. Its code and its detail come from the class of the hub's error, and its detail is the
// sentence of the host's table (signals.Table): no text of a plugin and nothing of the request.
//
//	class        code
//	unsupported  UNSUPPORTED
//	denied       FORBIDDEN
//	not found    NOT_FOUND
//	invalid      INVALID_REQUEST
//	unavailable  UNAVAILABLE
//	deadline     TIMEOUT
//	too large    RESOURCE_LIMIT
//	failed       INTERNAL
//
// A call that the page cancels is CANCELLED. A source that fails a read is not an error: its pairs are answered by
// frames of no data whose status and message say so, and a catalog lists it in failures.
//
// # Datasources
//
// Every request starts with the connection, {"pluginId": "…", "connection": "…"}, and has these members besides (ListSaved takes no request: it answers for every connection):
//
//	Settings, ListDatasources   none
//	SaveDatasource              "datasource": {"id": "", "name": "…", "credentialSlot": "", "settings": [{"name": "…", "value": "…"}]}
//	TestDatasource              "datasource": the same; an id alone tests the saved one, and anything more tests the settings given, with no credential
//	DeleteDatasource            "id": "…"
//	TrySource                   "datasource": with no "id", and with "type" when the form has types,
//	                            "signIn": null, {"credential": "…"} of a saved one, or {"type": "…", "name": "…", "material": {…}} of a typed one
//	SetUpSource                 the same, and "share": [{"about": {"pluginId": "…", "connection": "…"}, "values": [{"name": "…", "value": "…"}]}]
//	DiscoverLabels              "datasource": "", "metric": "…", "label": "…", "matchers": [{"key": "…", "value": "…"}], "from": 0, "to": 0, "limit": 0
//	PreviewRecipe               "datasource": "", "recipe": {"id": "…", "evaluator": "…", "expression": "…", "params": [{"name": "…", "value": "…"}]},
//	                            "subject": <subject>, "window": <window>
//
// TrySource tests a source that is not saved. A sign-in is lent for that one test, to a plugin whose type says that it tries one; its credential slot is named in
// the datasource. With a saved sign-in the person is asked to send it, and a yes holds ten minutes for the same window and values; a test with a typed one or
// none asks each time, except as the press of the host's own form (below). SetUpSource asks at most one question and then saves the datasource, binds the sign-in (a typed one is kept as a credential) and shares it with
// the connections of "share": all of it or none. A set-up that failed after its yes is refused with a sentence that says so.
//
// The host makes the id of a new datasource. An empty datasource of DiscoverLabels and PreviewRecipe is the connection's own source.
//
// The subject of PreviewRecipe may be of another plugin than pluginId's only where a binding already lets that datasource be told of the subject's connection (the
// empty datasource needs a binding of every datasource), and the window may read both connections. The recipe's params with no value take the binding's, the question
// names the subject's plugin and connection, and the frames come back on the subject's own route.
//
// Settings and ListDatasources are answered at once. Each other call puts one question to the person, in a dialog that the host draws and no page can press, and sends
// only what the person allowed. TrySource, SetUpSource, TestDatasource, SaveDatasource and AddBinding take "front": true, which says that the call is the press of a
// button of the host's own form. Where the calling window is the focused one and the rails of an unasked change hold, that press is the yes and no question is put,
// unless the call would send a sign-in somewhere it was not allowed to: a sign-in is asked once for an address, for ten minutes, and a save that may move one is
// asked. Every other call, and every Delete, Discover and Preview, is asked as above. A call that is asked is refused with "The change was not confirmed." when the
// person says no and also when the host did not ask: a dialog was standing, the same question was refused within the last minute or two of the plugin's were, the
// build has no native window, or nobody answered in two minutes. A window learns no more than that, except that a test says "Test cancelled." in place of the
// sentence of a change, and that a question too long to show whole has a sentence of its own, as RESOURCE_LIMIT. A connection has one of these calls at a time: a
// second is refused as UNAVAILABLE. A save of a new datasource whose outcome the plugin did not say is UNAVAILABLE with its id in the sentence: List says whether it
// is there.
//
// # Saved routes
//
// A binding lets another plugin's connection answer for a connection's resources, and so be told their names, kinds and scopes. A preference names the source of a signal
// that two claim. Every request names the connection whose resources they are, "about": {"pluginId": "…", "connection": "…"}, and has these members besides:
//
//	ListBindings                     none
//	AddBinding, RemoveBinding        "provider": {"pluginId": "…", "connection": "…"}, "datasource": "" or an id of the provider's list
//	AddBinding                       "values": [{"name": "…", "value": "…"}], at most 16, for the inputs of the recipes that the
//	                                 provider evaluates. Other values of a saved binding ask the person again and take their place.
//	SetPreference                    "signal": "…", "source": {"pluginId": "…", "connection": "…"} or null to remove the choice, "datasource": "…"
//
// Of these, AddBinding alone asks the person, and not as the press of the host's own form. A window needs its rules' permission for every connection that it names, except that RemoveBinding needs the "about" connection's
// alone; a list holds only the records whose other connection the window may read. Adding or removing a binding ends the watches and sessions of the "about"
// connection, which a window then opens again; a preference takes effect at the next read or watch and ends nothing. A source of a preference is a whole connection,
// and only null removes the choice. Removing what is not there succeeds. A change that could not be saved fails, and so does every change until the store has caught
// up; what it removed has stopped all the same.
//
// Both sides are named by connection ids: a renamed connection keeps its records. Removing a connection, and uninstalling its plugin, remove every record that names it
// on either side, so that one made again under the id starts with none.
//
// Limits. A binding is consulted only for a connection whose own plugin serves signals, and one for any other connection is refused without a question. A source file
// that is edited so that an id it holds points somewhere else is not noticed: the connection keeps its records. So does a removal that the host did not live to erase,
// between the controller's commit of it and the write here.
//
// # Health
//
// SourceHealth answers what the host has heard of each source, from the reads that anyone made of it and from the tests of a saved datasource. The host reads no
// source to learn its health, saves none of this, and holds no text of a plugin or a server in it. A source is one datasource of a provider's connection (datasource),
// or, for a source that has none, one provider of the connection (providerId, which is empty for a datasource).
//
//	SourceHealthAnswer: {sources: [{pluginId, connection, providerId, datasource, lastGood, since, class, failures,
//	                     stopped: [{pluginId, connection}], stoppedCut, unansweredSince, unanswered}]}
//
// A source that is not listed is not read yet, which says nothing of whether it works; so is every source after a start, after its datasource is saved or deleted or
// its sign-in changes, after a change of its connection, and after its plugin started, stopped or was uninstalled. lastGood is when it last answered, 0 when it has
// not. since is the first failure after that, and is 0 while there is none. class is that of the last failure:
//
//	unavailable  it was not reached
//	deadline     it did not answer in time
//	denied       it refused the sign-in
//	incomplete   it was not asked: its stored sign-in cannot be read, or a required setting is empty
//	invalid      a test found that it does not take a setting
//	failed       it answered, and not as a source does, or its plugin failed
//
// failures counts them. stopped are the connections whose reads of the source failed since since, at most 16; stoppedCut says that there were more. A failure that
// is the caller's is not counted: a read that was given up, one that the rules refuse, and a query that the source refuses or does not serve.
//
// unansweredSince is the first answer after lastGood that held only rows that say "failed", and 0 while there is none; unanswered counts them. It is not a failure,
// and not a sign that the source works: a page can say that reads give no answer, and offer a test. A source works as far as the host knows when lastGood is set and
// since and unansweredSince are 0.
//
// A window is told only of a source whose connection its rules let it read, and only of the stopped connections that they do. The event "signals/health" is sent, at
// most once a second, when a source appears or goes, or starts or stops failing or giving no answer; a count, a time or a class alone sends none. Its data is {} and
// says nothing: ask again.
//
// # A session and its queue
//
// What a session of a watch or of events sends a window goes through a [Queue], and what one of a log sends through a logReader (payload.go says what is sent). A session that stands on the hub
// is made and ended in this order:
//
//  1. Make the queue and register the session, so that the window's acks and its close find it.
//  2. Call hub.Observe with a sink that calls [Queue.Answer], or hub.Open with a sink that calls [Queue.Frame],
//     [Queue.Report] and [Queue.End]. A false return of the first three means: close the interest or the live session.
//  3. Keep the interest or the live session. When a stop was already asked for, close it now.
//  4. For a watch: after <-interest.Done(), call queue.End(string(interest.Cause())).
//  5. When the window closes the session or is retired: unregister it, call queue.Close, then close the interest or the
//     live session, then queue.Wait where the goroutine must be gone.
//
// Nothing in the types holds a caller to these:
//
//   - The sink can be called before Observe or Open returns, so there may be nothing to close yet when it gets false.
//   - Closing the interest before the queue lets step 4 send "ended: closed" to a window that closed the session itself.
//   - After false, close only the side of the hub. queue.Close there can throw away what was taken and "ended: failed".
//   - Nothing says when the end was delivered. Keep the session until the window closes it.
//   - [Queue.End] takes any string, and [Queue.Report] of the SDK's ended report does nothing and returns true.
package desktop
