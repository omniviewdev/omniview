package mcprelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCP fixes the instructions of a server when a session starts, so a text that changes needs a server of its own. The
// relay therefore keeps a few servers, the generations. A change of the composed text makes a new one; a new session is
// served by the newest, and a session that started before keeps the server, and so the text, that it started with. Every
// other change of what a server holds (tools, resources, prompts) is made to all the live generations, so a session never
// sees a list that another session does not, and every live session is told that a list changed.
//
// What a generation holds that the relay's lock guards is its surface (what the server holds of the providers' lists).
// Everything else is guarded by the one lock of [generations]. That lock is a leaf: nothing is called while it is held but
// the generations' own bookkeeping, and the relay may hold its own lock when it takes it, never the other way. The relay
// takes it from the HTTP handler, from the middleware that registers a session and from the goroutine that waits for a
// session to end, none of which hold the relay's lock.
//
// What a session is doing is decided by one record for each HTTP request that names it, made when the request enters the
// relay and ended, once, when it returns ([requestKind]). A session is busy while it has a request that asks for something
// and has not returned (a call): the SDK writes the answer of a call before the POST returns, and a session closed before
// that loses the answer. Nothing else says that a session is busy: not what runs in the server, not a stream, not a
// notification.
//
// Retention is bounded. At most [maxGenerations] are live. A generation that is not the newest is dropped as soon as no
// session and no request that may create one holds it. Making a generation beyond the bound retires the oldest. A retired
// generation is told of nothing, so its sessions are never kept: each is closed as soon as it is idle (no call that has not
// returned, no request that is creating a session of it), a request that would start new work on it is answered 404 as one
// of a closed session, and what is already running finishes. A generation is therefore retained after it is retired only by
// requests that entered before: at most one retired generation for each session that had a call when its generation was
// retired, and for each request that was creating a session then, and each of those ends when those requests return: when
// their calls end (each bounded by the time of a question and the call timeout) and the writes of their answers end (each write is bounded by
// [writeStallTimeout]), whatever the client does. A notification, an answer to the server and a stream hold nothing. A text
// that a live generation has already is that generation again, and an unused newest generation is dropped before the bound is
// counted, so a text that flaps between a few values makes no new generation and closes no session.
// No timer, no goroutine at rest: every step follows a change, a request or the end of a session.

const maxGenerations = 4

// writeStallTimeout bounds each write of a response to the client. It is a deadline on the socket, set before every write and
// cleared after it: a client that stopped reading ends its own response after this long, so a retiring session that is
// waiting for the answer to be written is not held by it forever. A stream that is only idle is never timed out, as nothing
// is written.
const writeStallTimeout = toolCallTimeout

type genState uint8

const (
	genLive     genState = iota // listed in generations.live: served new sessions or old ones, and told of every change
	genRetiring                 // made room for a newer one: its sessions are closed as they go idle; told of nothing
	genDropped                  // forgotten: nothing refers to it but the sessions that already ended
)

// generation is one server with the text that it was started with.
type generation struct {
	serial  uint64
	server  *mcp.Server
	surface *surface // what the server holds of the providers' lists; only the relay's lock reaches it
	text    string

	// The fields below are guarded by the lock of generations.
	state    genState
	sessions map[*mcp.ServerSession]*genSession
	leases   int // requests that may create a session here, and have not returned
}

// genSession is what the relay keeps of a session of a generation.
type genSession struct {
	gen           *generation
	session       *mcp.ServerSession
	gate          *listenerGate // the listener whose request created the session; nil when no HTTP request did
	calls         int           // the session's requests of kind requestCall that have not returned
	closeWhenIdle bool          // the generation was retired: take no new work, and close the session when it is idle
	closing       bool          // the relay started to close it
	open          int           // the requests of the session that the relay is serving, a stream that it listens to among them
	quietSince    time.Time     // when the last of them returned
	expiry        *time.Timer   // ends the session once nothing has been open for idleFor; nil where no HTTP request made it
}

func (s *genSession) idle() bool { return s.calls == 0 }

// refusing says that the session takes no new work: the relay decided to close it.
func (s *genSession) refusing() bool { return s.closing || s.closeWhenIdle }

// listenerGate is what one listener's handler knows of the shutdown of its relay: once fenced it takes no request, and it
// says when the requests that may be creating a session have returned.
type listenerGate struct {
	fenced  bool // guarded by the lock of generations
	leases  int  // guarded by the lock of generations
	drained chan struct{}
	closed  bool // drained is closed; guarded by the lock of generations
}

func newListenerGate() *listenerGate {
	return &listenerGate{fenced: false, leases: 0, drained: make(chan struct{}), closed: false}
}

type generations struct {
	mu       sync.Mutex
	newest   *generation
	live     []*generation // oldest first; the newest is last
	retiring map[*generation]struct{}
	byID     map[string]*genSession // the sessions of every generation that a client names with Mcp-Session-Id
	made     uint64
	closer   func(*mcp.ServerSession) // closes a session; a field so that a test can look at what is closed
	idleFor  time.Duration            // sessionIdle, which a test shortens
	most     int                      // maxSessions, which a test lowers
	// connections are the contexts of the requests that are being answered, by the id that connectionHeader carries (caller.go).
	connections sync.Map
}

func newGenerations() *generations {
	return &generations{
		mu:          sync.Mutex{},
		newest:      nil,
		live:        nil,
		retiring:    map[*generation]struct{}{},
		byID:        map[string]*genSession{},
		made:        0,
		closer:      closeSession,
		idleFor:     sessionIdle,
		most:        maxSessions,
		connections: sync.Map{},
	}
}

// install makes g the newest. It answers the sessions that the relay is to close: those of the generations that this one
// retires and that are idle. The generation that was the newest is dropped first if nothing holds it, so that an empty
// generation never costs an occupied one its place.
func (gs *generations) install(g *generation) []*mcp.ServerSession {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	previous := gs.newest
	gs.made++
	g.serial = gs.made
	g.state = genLive
	gs.newest = g
	gs.live = append(gs.live, g)
	if previous != nil {
		gs.settleLocked(previous)
	}
	var toClose []*mcp.ServerSession
	for len(gs.live) > maxGenerations {
		toClose = append(toClose, gs.retireLocked(gs.live[0])...)
	}
	return toClose
}

// reuse makes the live generation that has text the newest, and says whether there was one. A live generation is told of every
// change, so it holds what a new one would.
func (gs *generations) reuse(text string) bool {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	i := slices.IndexFunc(gs.live, func(g *generation) bool { return g.text == text })
	if i < 0 {
		return false
	}
	g := gs.live[i]
	if g == gs.newest {
		return true
	}
	previous := gs.newest
	gs.live = append(slices.Delete(gs.live, i, i+1), g)
	gs.newest = g
	gs.settleLocked(previous)
	return true
}

// retireLocked takes g out of the live generations. Its sessions take no new work from now on; those that are idle are
// answered to the client's next request with the close, and the others are closed when they are.
func (gs *generations) retireLocked(g *generation) []*mcp.ServerSession {
	gs.live = slices.DeleteFunc(gs.live, func(other *generation) bool { return other == g })
	g.state = genRetiring
	gs.retiring[g] = struct{}{}
	var toClose []*mcp.ServerSession
	for session, held := range g.sessions {
		held.closeWhenIdle = true
		if gs.closeLocked(held) {
			toClose = append(toClose, session)
		}
	}
	gs.settleLocked(g)
	return toClose
}

// settleLocked drops g when it is not the newest and nothing holds it.
func (gs *generations) settleLocked(g *generation) {
	if g == gs.newest || g.state == genDropped || len(g.sessions) > 0 || g.leases > 0 {
		return
	}
	if g.state == genLive {
		gs.live = slices.DeleteFunc(gs.live, func(other *generation) bool { return other == g })
	}
	delete(gs.retiring, g)
	g.state = genDropped
}

// liveGenerations is the generations that are told of every change, oldest first. The slice is the caller's.
func (gs *generations) liveGenerations() []*generation {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	return slices.Clone(gs.live)
}

// counts says how many generations are live, and how many retiring ones are still held by a call or a request.
func (gs *generations) counts() (int, int) {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	return len(gs.live), len(gs.retiring)
}

func (gs *generations) newestGeneration() *generation {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	return gs.newest
}

func (gs *generations) newestServer() *mcp.Server { return gs.newestGeneration().server }

func (gs *generations) newestSurface() *surface { return gs.newestGeneration().surface }

func (gs *generations) newestText() string { return gs.newestGeneration().text }

// servers is every server that may hold a session: the live generations and the retiring ones.
func (gs *generations) servers() []*mcp.Server {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	servers := make([]*mcp.Server, 0, len(gs.live)+len(gs.retiring))
	for _, g := range gs.live {
		servers = append(servers, g.server)
	}
	for g := range gs.retiring {
		servers = append(servers, g.server)
	}
	return servers
}

// allSessions is the sessions that every server holds, as the SDK counts them.
func (gs *generations) allSessions() []*mcp.ServerSession {
	var sessions []*mcp.ServerSession
	for _, server := range gs.servers() {
		for session := range server.Sessions() {
			sessions = append(sessions, session)
		}
	}
	return sessions
}

// requestKind is what an HTTP request is to the session that it names. It is decided once, when the request enters the relay,
// from its messages, and holds until the request returns.
type requestKind uint8

const (
	// requestPassive is a POST of notifications (the cancellation of a call, the end of initialization) and answers to
	// requests of the server. It passes to a session that takes no new work, and is never work.
	requestPassive requestKind = iota
	// requestCall is a POST that asks for something (other than to listen): the session is busy until it returns, which is
	// after the answer is written.
	requestCall
	// requestListen is a POST that asks to listen, or a GET: a stream that stays open for as long as the client wants. It is
	// not work; the close of the session ends it.
	requestListen
)

// lease is what a request that names no session holds: the generation that the SDK is given for it, and the listener that
// it came through. The SDK keeps the request's context for the session that it creates, so a session knows its listener.
type lease struct {
	gen  *generation
	gate *listenerGate
}

type leaseKey struct{}

const sessionHeader = "Mcp-Session-Id"

// listenAloneSentence answers a request to listen that is batched with other messages or names no session.
const listenAloneSentence = "a request to listen must be sent alone, by a session that is initialized"

// unreadableSentence answers a POST whose body is not one JSON-RPC message or one batch of them, each naming its method and its
// id at most once.
const unreadableSentence = "the body must be one JSON-RPC message or one batch of them, each with at most one method and one id"

// rpcHead is what the relay reads of one message of a POST, as the SDK reads it: a member "method" makes the message a
// request, and an "id" that is not null makes that request a call. Member names are matched in their exact case, as the SDK
// matches them.
type rpcHead struct {
	method    string
	hasMethod bool
	hasID     bool // an id that is not null
}

func (h rpcHead) isCall() bool { return h.hasMethod && h.hasID }

func (h rpcHead) isListen() bool { return h.hasMethod && h.method == listenMethod }

// readHead reads one message: an object in which "method" and "id" are each at most once, the method a string and the id a
// string, a number or null. It answers false for anything else.
func readHead(dec *json.Decoder) (rpcHead, bool) {
	var head rpcHead
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return head, false
	}
	seenID := false
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return head, false
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return head, false
		}
		switch key {
		case "method":
			if head.hasMethod || json.Unmarshal(value, &head.method) != nil {
				return head, false
			}
			head.hasMethod = true
		case "id":
			if seenID || !validID(value) {
				return head, false
			}
			seenID = true
			head.hasID = value[0] != 'n'
		}
	}
	_, err := dec.Token() // the end of the object
	return head, err == nil
}

// validID says that value is an id that the SDK takes: a string, a number or null.
func validID(value json.RawMessage) bool {
	c := value[0]
	return c == '"' || c == '-' || (c >= '0' && c <= '9') || c == 'n'
}

// postKind reads the messages of a POST as the SDK will dispatch them, puts the body back for the SDK, and decides what the
// POST is, or answers the sentence that refuses it. The body is read within the size that the relay allows. A body that is
// not one message or one batch of them, with nothing after it, is refused: the relay would otherwise decide on what the SDK
// does not dispatch. A batch that asks to listen is refused: a batch is answered on one response, which the listen would
// hold open for as long as the client wants, and with it what the other messages hold.
func postKind(w http.ResponseWriter, req *http.Request) (requestKind, string) {
	if req.Body == nil {
		return requestPassive, unreadableSentence
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxRequestBytes))
	_ = req.Body.Close()
	req.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return requestPassive, unreadableSentence
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	kind, refusal := requestPassive, ""
	if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 && trimmed[0] == '[' {
		kind, refusal = readBatch(dec)
	} else {
		head, ok := readHead(dec)
		switch {
		case !ok:
			refusal = unreadableSentence
		case head.isCall() && head.isListen():
			kind = requestListen
		case head.isCall():
			kind = requestCall
		}
	}
	if _, err = dec.Token(); refusal == "" && !errors.Is(err, io.EOF) {
		refusal = unreadableSentence // something follows the message
	}
	return kind, refusal
}

// readBatch reads a batch: a call among its messages makes it a call, and a message that asks to listen refuses it.
func readBatch(dec *json.Decoder) (requestKind, string) {
	if _, err := dec.Token(); err != nil {
		return requestPassive, unreadableSentence
	}
	kind, listen := requestPassive, false
	for dec.More() {
		head, ok := readHead(dec)
		if !ok {
			return requestPassive, unreadableSentence
		}
		listen = listen || head.isListen()
		if head.isCall() {
			kind = requestCall
		}
	}
	if _, err := dec.Token(); err != nil { // the end of the batch
		return requestPassive, unreadableSentence
	}
	if listen {
		return requestCall, listenAloneSentence
	}
	return kind, ""
}

// serving wraps the SDK's HTTP handler with what a generation needs to know of a request.
//
// A POST that names no session may create one. It holds the newest generation until it returns (a lease), and the SDK is
// given that generation for it. Between the SDK's choice of a server and its first request to it nothing else says that a
// session is coming, so without the lease a swap could drop the generation just before the session reached it, and a close
// could reach the session before the SDK has set it up. Every such POST is leased. A request to listen with no session is
// refused: on this transport a session must be initialized first, so it cannot succeed, and it would hold the lease for as
// long as the client wants. A batch that asks to listen is refused for the same reason.
//
// A request that names a session gets one record of its kind ([requestKind]) until it returns, which is after the answer is
// written. A session that the relay decided to close takes no call and no stream: they are answered as the SDK answers a
// session that is closed (404), and are not dispatched. What runs finishes, and notifications and answers still pass. A
// session that the relay does not hold is answered 404 too: the SDK may still be removing it, and would answer nothing.
//
// Once the gate is fenced no request is taken at all, which is how a relay that stops closes its sessions with none being made.
//
// Each write of the response is bounded by [writeStallTimeout].
func (gs *generations) serving(gate *listenerGate, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		bounded := boundWriteStalls(w, writeStallTimeout)
		defer bounded.arm() // the end of the response is written by the server after the handler returns
		id := req.Header.Get(sessionHeader)
		kind, refusal := kindOf(bounded, req, id)
		if refusal != "" {
			http.Error(bounded, refusal, http.StatusBadRequest)
			return
		}
		if req.Method == http.MethodPost {
			defer gs.connected(req)()
		}
		switch {
		case req.Method == http.MethodPost && id == "":
			g, status := gs.admitNew(gate)
			if status != 0 {
				refuse(bounded, status)
				return
			}
			defer gs.release(gate, g)
			req = req.WithContext(context.WithValue(req.Context(), leaseKey{}, lease{gen: g, gate: gate}))
		case id != "" && (req.Method == http.MethodPost || req.Method == http.MethodGet):
			held, status := gs.admitExisting(gate, id, kind)
			if status != 0 {
				refuse(bounded, status)
				return
			}
			defer gs.leave(held, kind)
		}
		next.ServeHTTP(bounded, req)
	})
}

// kindOf decides what a request that names the session id is, or answers the sentence that refuses it: a POST that the relay
// cannot read as the SDK does, and a request to listen that is batched or names no session. A GET is a stream; another
// method is not admitted here, so its kind is never read.
func kindOf(w http.ResponseWriter, req *http.Request, id string) (requestKind, string) {
	if req.Method != http.MethodPost {
		return requestListen, ""
	}
	kind, refusal := postKind(w, req)
	if refusal == "" && id == "" && kind == requestListen {
		refusal = listenAloneSentence
	}
	return kind, refusal
}

func refuse(w http.ResponseWriter, status int) {
	switch status {
	case http.StatusNotFound:
		http.Error(w, "session not found", status)
		return
	case http.StatusTooManyRequests:
		http.Error(w, "the relay holds as many sessions as it may, and all are in use", status)
		return
	}
	http.Error(w, "the relay is stopping", status)
}

// admitNew takes a request that names no session: it holds the newest generation until release.
func (gs *generations) admitNew(gate *listenerGate) (*generation, int) {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if gate.fenced {
		return nil, http.StatusServiceUnavailable
	}
	if len(gs.byID) >= gs.most && gs.idlestLocked(nil) == "" {
		return nil, http.StatusTooManyRequests
	}
	gs.newest.leases++
	gate.leases++
	return gs.newest, 0
}

// admitExisting takes a request of kind that names a session, or answers the status that refuses it. The request is open on
// the session until [generations.leave].
func (gs *generations) admitExisting(gate *listenerGate, id string, kind requestKind) (*genSession, int) {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if gate.fenced {
		return nil, http.StatusServiceUnavailable
	}
	held := gs.byID[id]
	if held == nil || (kind != requestPassive && held.refusing()) {
		return nil, http.StatusNotFound
	}
	held.open++
	if held.expiry != nil {
		held.expiry.Stop()
	}
	if kind == requestCall {
		held.calls++
	}
	return held, 0
}

// leave ends a request of kind that [generations.admitExisting] took. It starts the idle time of a session that has nothing
// else open, and closes the session if the relay decided to and no call holds it busy.
func (gs *generations) leave(held *genSession, kind requestKind) {
	gs.mu.Lock()
	held.open--
	if held.open == 0 && held.expiry != nil {
		held.quietSince = time.Now()
		held.expiry.Reset(gs.idleFor)
	}
	closeNow := false
	if kind == requestCall {
		held.calls--
		closeNow = gs.closeLocked(held)
	}
	gs.mu.Unlock()
	if closeNow {
		go gs.closer(held.session)
	}
}

// expire closes a session that nothing was open of for idleFor. A client that only asks, and listens to no stream, is there
// as long as it asks; one that listens is there as long as its stream is open, which ends with its connection.
func (gs *generations) expire(held *genSession) {
	gs.mu.Lock()
	// A timer that fired as a request arrived finds the session in use, or used since.
	if held.expiry == nil || held.open > 0 || held.closing || time.Since(held.quietSince) < gs.idleFor {
		gs.mu.Unlock()
		return
	}
	held.closing = true
	gs.mu.Unlock()
	gs.closer(held.session)
}

// idlestLocked is the id of the session, other than kept, that has been idle longest, and "" when a request or a stream of
// every one is open.
func (gs *generations) idlestLocked(kept *genSession) string {
	idlest, since := "", time.Time{}
	for id, held := range gs.byID {
		if held == kept || held.expiry == nil || held.open > 0 || held.closing {
			continue
		}
		if idlest == "" || held.quietSince.Before(since) {
			idlest, since = id, held.quietSince
		}
	}
	return idlest
}

// evictLocked takes away the sessions that are one too many for kept, which is new: the ones that have been idle longest, and
// none that is in use. The caller closes them.
func (gs *generations) evictLocked(kept *genSession) []*mcp.ServerSession {
	var evicted []*mcp.ServerSession
	for len(gs.byID) > gs.most {
		id := gs.idlestLocked(kept)
		if id == "" {
			break
		}
		gs.byID[id].closing = true
		evicted = append(evicted, gs.byID[id].session)
		delete(gs.byID, id)
	}
	return evicted
}

// closeLocked says whether the relay is to close the session now, and records that it does. A POST that named no session
// and created this one is still running while its generation holds a lease, and it has not written the answer to initialize.
func (gs *generations) closeLocked(held *genSession) bool {
	if !held.idle() || !held.closeWhenIdle || held.closing || held.gen.leases > 0 {
		return false
	}
	held.closing = true
	return true
}

// release ends a lease. A session that a retired generation was to close, and that waited for the request that created it,
// is closed now.
func (gs *generations) release(gate *listenerGate, g *generation) {
	gs.mu.Lock()
	g.leases--
	gate.leases--
	if gate.fenced && gate.leases == 0 && !gate.closed {
		gate.closed = true
		close(gate.drained)
	}
	var toClose []*mcp.ServerSession
	if g.state != genLive {
		for session, held := range g.sessions {
			if gs.closeLocked(held) {
				toClose = append(toClose, session)
			}
		}
	}
	gs.settleLocked(g)
	gs.mu.Unlock()
	gs.closeAll(toClose)
}

// fence makes the gate take no request, and says through gate.drained when the requests that may be creating a session have
// returned. The relay that stops closes its sessions after that, so that a close never meets a session that is being set up.
func (gs *generations) fence(gate *listenerGate) {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	gate.fenced = true
	if gate.leases == 0 && !gate.closed {
		gate.closed = true
		close(gate.drained)
	}
}

// serverFor is the server that the SDK gets for a request: the one leased, else the newest. A request that creates no
// session only asks it for the protocol versions, which every generation shares.
func (gs *generations) serverFor(req *http.Request) *mcp.Server {
	if held, ok := req.Context().Value(leaseKey{}).(lease); ok {
		return held.gen.server
	}
	return gs.newestServer()
}

// tracking is the receiving middleware of g that registers its sessions. What a session is doing is decided by its HTTP
// requests ([generations.serving]), not here.
//
// A listen that the HTTP handler admitted can reach the server after the relay decided to close its session, or after its
// listener was fenced, and so after the SDK's close listed the listens that it ends: it would then wait for ever, and the
// close with it. It is refused here, as new work on a closing session is. The relay records that it closes a session before
// it closes it, and the SDK lists a listen before this middleware runs, so a listen that passes here is one that the close
// ends.
func (gs *generations) tracking(g *generation) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if session, ok := req.GetSession().(*mcp.ServerSession); ok {
				if closing := gs.register(ctx, g, session); closing && method == listenMethod {
					return nil, wire(jsonrpc.CodeInvalidRequest, "session not found")
				}
			}
			return next(ctx, method, req)
		}
	}
}

// register records session the first time it is seen, with the listener of the request that created it, which ctx holds. It
// says whether the session takes no new work: the relay decided to close it, or its listener is fenced.
func (gs *generations) register(ctx context.Context, g *generation, session *mcp.ServerSession) bool {
	gs.mu.Lock()
	if held, known := g.sessions[session]; known {
		closing := held.refusing() || (held.gate != nil && held.gate.fenced)
		gs.mu.Unlock()
		return closing
	}
	held := &genSession{
		gen: g, session: session, gate: nil, calls: 0, closeWhenIdle: false, closing: false,
		open: 0, quietSince: time.Time{}, expiry: nil,
	}
	if created, ok := ctx.Value(leaseKey{}).(lease); ok {
		held.gate = created.gate
		held.quietSince = time.Now()
		held.expiry = time.AfterFunc(gs.idleFor, func() { gs.expire(held) })
	}
	g.sessions[session] = held
	var evicted []*mcp.ServerSession
	if id := session.ID(); id != "" {
		gs.byID[id] = held
		evicted = gs.evictLocked(held)
	}
	if g.state != genLive {
		// A session reached a generation that was retired before it did: it will not be kept. The request that creates it
		// holds the lease, which closes it when it returns.
		held.closeWhenIdle = true
		if g.state == genDropped {
			g.state = genRetiring
			gs.retiring[g] = struct{}{}
		}
	}
	gs.mu.Unlock()
	gs.closeAll(evicted)
	go gs.await(g, session)
	return false // its first request: the request that creates it, which a lease holds
}

// sessionsOf is the sessions that requests through gate created, and that have not ended.
func (gs *generations) sessionsOf(gate *listenerGate) []*mcp.ServerSession {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	var sessions []*mcp.ServerSession
	collect := func(g *generation) {
		for session, held := range g.sessions {
			if held.gate == gate {
				sessions = append(sessions, session)
			}
		}
	}
	for _, g := range gs.live {
		collect(g)
	}
	for g := range gs.retiring {
		collect(g)
	}
	return sessions
}

// await forgets session when it ends, and drops its generation if that was all that held it. It is the goroutine that the
// session itself needs to be waited for; it ends with the session.
func (gs *generations) await(g *generation, session *mcp.ServerSession) {
	_ = session.Wait()
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if held := g.sessions[session]; held != nil {
		if held.expiry != nil {
			held.expiry.Stop()
			held.expiry = nil
		}
		if gs.byID[session.ID()] == held {
			delete(gs.byID, session.ID())
		}
	}
	delete(g.sessions, session)
	gs.settleLocked(g)
}

func closeSession(session *mcp.ServerSession) { _ = session.Close() }

func (gs *generations) closeAll(sessions []*mcp.ServerSession) {
	for _, session := range sessions {
		go gs.closer(session)
	}
}

// stallBoundWriter sets a write deadline on the connection before every write and clears it after the write, so that a client
// that stopped reading ends its own response after the timeout and no longer than that, while a response that is only idle is
// never timed out and no write meets the expired deadline of an earlier one. The deadline is the socket's: nothing polls and
// no goroutine waits for it.
type stallBoundWriter struct {
	http.ResponseWriter
	controller *http.ResponseController
	timeout    time.Duration
}

func boundWriteStalls(w http.ResponseWriter, timeout time.Duration) *stallBoundWriter {
	return &stallBoundWriter{ResponseWriter: w, controller: http.NewResponseController(w), timeout: timeout}
}

func (b *stallBoundWriter) arm() { _ = b.controller.SetWriteDeadline(time.Now().Add(b.timeout)) }

func (b *stallBoundWriter) clear() { _ = b.controller.SetWriteDeadline(time.Time{}) }

func (b *stallBoundWriter) Write(p []byte) (int, error) {
	b.arm()
	n, err := b.ResponseWriter.Write(p)
	if err == nil {
		b.clear()
	}
	return n, err
}

func (b *stallBoundWriter) Flush() {
	b.arm()
	if b.controller.Flush() == nil {
		b.clear()
	}
}

// Unwrap lets an [http.ResponseController] reach the writer under this one.
func (b *stallBoundWriter) Unwrap() http.ResponseWriter { return b.ResponseWriter }

// generationListing is the list that the relay's tools are given through: it applies each change to every live generation,
// so a session of an old one is told that its list changed.
type generationListing struct{ gens *generations }

var _ toolListing = generationListing{gens: nil}

func (l generationListing) AddTool(tool *mcp.Tool, handler mcp.ToolHandler) {
	for _, g := range l.gens.liveGenerations() {
		g.server.AddTool(tool, handler)
	}
}

func (l generationListing) RemoveTools(names ...string) {
	for _, g := range l.gens.liveGenerations() {
		g.server.RemoveTools(names...)
	}
}

// ---- the relay's use of generations ----

// newGeneration builds the server of a generation. Every generation is built here, so no two differ but in their text:
// the options, the capabilities and the middleware are the same, in the same order.
func (r *Relay) newGeneration(text string) *generation {
	//nolint:exhaustruct // Unset SDK options intentionally use their defaults.
	options := &mcp.ServerOptions{
		Instructions:       text,
		InitializedHandler: r.onInitialized,
	}
	r.advertise(options)
	//nolint:exhaustruct // Unset SDK fields of the implementation are optional.
	server := mcp.NewServer(&mcp.Implementation{Name: "omniview", Version: r.version}, options)
	g := &generation{
		serial:   0,
		server:   server,
		surface:  newSurface(server),
		text:     text,
		state:    genLive,
		sessions: map[*mcp.ServerSession]*genSession{},
		leases:   0,
	}
	r.addCatalogTools(server)
	server.AddReceivingMiddleware(r.gens.tracking(g))
	server.AddReceivingMiddleware(r.observeMiddleware())
	server.AddReceivingMiddleware(r.askWhenAged())
	if r.hasProviders() {
		server.AddReceivingMiddleware(r.auditUnservedReads())
	}
	if r.watching() {
		server.AddReceivingMiddleware(r.subscriptionRequests())
		server.AddSendingMiddleware(r.gateResourceUpdates())
	}
	return g
}

// populateLocked gives a server that no session holds yet every tool that is published and every entry of the providers
// that is projected now, so that it starts as the live generations are. It tells no one: the server has no session. The
// caller holds the relay's lock.
func (r *Relay) populateLocked(g *generation) {
	for name, tool := range r.published {
		g.server.AddTool(mcpTool(tool), r.listedHandler(name))
	}
	if r.hasProviders() {
		r.projectProviders(g.surface, &r.lists, &r.cfg)
	}
}

// advanceGenerationLocked makes a generation when, and only when, the composed text is not the newest generation's, and
// makes none when a live generation has the text already: that one is the newest again. The caller holds the relay's lock,
// and publishes what changed with the tools after it.
func (r *Relay) advanceGenerationLocked() {
	if r.instructionsText == r.gens.newestText() {
		return
	}
	if r.gens.reuse(r.instructionsText) {
		return
	}
	g := r.newGeneration(r.instructionsText)
	r.populateLocked(g)
	r.gens.closeAll(r.gens.install(g))
	live, retiring := r.gens.counts()
	r.log.Infow(r.lifecycleCtx, "mcp relay: instructions generation made", "generation", g.serial, "live", live, "retiring", retiring)
}
