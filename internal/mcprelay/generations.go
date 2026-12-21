package mcprelay

import (
	"context"
	"net/http"
	"slices"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCP fixes the instructions of a server when a session starts, so a text that changes needs a server of its own. The
// relay therefore keeps a few servers, the generations. A change of the composed text makes a new one; a new session is
// served by the newest, and a session that started before keeps the server, and so the text, that it started with. Every
// other change of what a server holds (tools, resources, prompts) is made to all the live generations, so a session never
// sees a list that another session does not, and every session is told that a list changed.
//
// What a generation holds that the relay's lock guards is its surface (what the server holds of the providers' lists).
// Everything else is guarded by the one lock of [generations]. That lock is a leaf: nothing is called while it is held but
// the generations' own bookkeeping, and the relay may hold its own lock when it takes it, never the other way. The relay
// takes it from the HTTP handler, from the middleware that counts the calls of a session and from the goroutine that
// waits for a session to end, none of which hold the relay's lock.
//
// Retention is bounded. At most [maxGenerations] are live. A generation that is not the newest is dropped as soon as no
// session and no request that may create one holds it. Making a generation beyond the bound retires the oldest: its idle
// sessions are closed at once, a session with a call in flight is closed when its last call returns, and the generation is
// dropped when its last session has ended. A retired generation is kept only by such a call (or a request that may still
// create a session), so what is kept beyond the bound is bounded by the calls in flight, each of which ends with the
// call's own deadline. No timer, no goroutine at rest: every step follows a change, a request or the end of a session.

const maxGenerations = 4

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

// genSession is what the relay keeps of a session of a generation. A session is busy while a call of it runs in the server
// (calls) and while a POST of it has not returned (requests): the SDK writes the answer of a call after the handler returns,
// and a session closed before that loses the answer. Only the POST returning says that the answer was written.
type genSession struct {
	gen           *generation
	session       *mcp.ServerSession
	calls         int  // requests of the session that the server is handling
	requests      int  // POSTs of the session that have not returned
	closeWhenIdle bool // the generation was retired: close the session when it is no longer busy
	closing       bool // the relay started to close it
}

func (s *genSession) idle() bool { return s.calls == 0 && s.requests == 0 }

type generations struct {
	mu       sync.Mutex
	newest   *generation
	live     []*generation // oldest first; the newest is last
	retiring map[*generation]struct{}
	byID     map[string]*genSession // the sessions of every generation that a client names with Mcp-Session-Id
	made     uint64
}

func newGenerations() *generations {
	return &generations{
		mu:       sync.Mutex{},
		newest:   nil,
		live:     nil,
		retiring: map[*generation]struct{}{},
		byID:     map[string]*genSession{},
		made:     0,
	}
}

// install makes g the newest. It answers the sessions that the relay is to close: those of the generations that this one
// retires and that are idle. A generation left with nothing that holds it is dropped.
func (gs *generations) install(g *generation) []*mcp.ServerSession {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	previous := gs.newest
	gs.made++
	g.serial = gs.made
	g.state = genLive
	gs.newest = g
	gs.live = append(gs.live, g)
	var toClose []*mcp.ServerSession
	for len(gs.live) > maxGenerations {
		toClose = append(toClose, gs.retireLocked(gs.live[0])...)
	}
	if previous != nil {
		gs.settleLocked(previous)
	}
	return toClose
}

// retireLocked takes g out of the live generations.
func (gs *generations) retireLocked(g *generation) []*mcp.ServerSession {
	gs.live = slices.DeleteFunc(gs.live, func(other *generation) bool { return other == g })
	g.state = genRetiring
	gs.retiring[g] = struct{}{}
	var toClose []*mcp.ServerSession
	for session, held := range g.sessions {
		switch {
		case held.closing:
		case held.idle():
			held.closing = true
			toClose = append(toClose, session)
		default:
			held.closeWhenIdle = true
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

type leasedGenerationKey struct{}

const sessionHeader = "Mcp-Session-Id"

// serving wraps the SDK's HTTP handler with the two things that a generation needs to know of a request.
//
// A POST that names no session may create one. It holds the newest generation until it returns, and the SDK is given that
// generation for it. Between the SDK's choice of a server and its first request to it nothing else says that a session is
// coming, so without the lease a swap could drop the generation just before the session reached it.
//
// A POST that names a session is a request of that session until it returns, which is after the answer is written. A
// retired generation closes a session only when no such request runs. Streams (GET) are not counted: they stay open for as
// long as the client wants them, and closing the session ends them.
func (gs *generations) serving(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost {
			if id := req.Header.Get(sessionHeader); id == "" {
				g := gs.lease()
				defer gs.release(g)
				req = req.WithContext(context.WithValue(req.Context(), leasedGenerationKey{}, g))
			} else if held := gs.beginRequest(id); held != nil {
				defer gs.endRequest(held)
			}
		}
		next.ServeHTTP(w, req)
	})
}

// beginRequest counts a POST of the session that id names. It answers nil for a session that is not held.
func (gs *generations) beginRequest(id string) *genSession {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	held := gs.byID[id]
	if held != nil {
		held.requests++
	}
	return held
}

// endRequest ends a POST of a session, and closes the session if its generation was retired and nothing else holds it busy.
func (gs *generations) endRequest(held *genSession) {
	gs.mu.Lock()
	held.requests--
	closeNow := gs.closeLocked(held)
	gs.mu.Unlock()
	if closeNow {
		go closeSession(held.session)
	}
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

func (gs *generations) lease() *generation {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	gs.newest.leases++
	return gs.newest
}

// release ends a lease. A session that a retired generation was to close, and that waited for the request that created it,
// is closed now.
func (gs *generations) release(g *generation) {
	gs.mu.Lock()
	g.leases--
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
	closeAll(toClose)
}

// serverFor is the server that the SDK gets for a request: the one leased, else the newest. A request that creates no
// session only asks it for the protocol versions, which every generation shares.
func (gs *generations) serverFor(req *http.Request) *mcp.Server {
	if g, ok := req.Context().Value(leasedGenerationKey{}).(*generation); ok {
		return g.server
	}
	return gs.newestServer()
}

// tracking is the receiving middleware of g that registers its sessions and counts the calls of each, so that a retired
// generation never closes a session that is in the middle of one. A request to listen holds a session open for as long as the
// client wants the stream, so it is not a call: closing the session ends it.
func (gs *generations) tracking(g *generation) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			session, ok := req.GetSession().(*mcp.ServerSession)
			if !ok || method == listenMethod {
				return next(ctx, method, req)
			}
			held := gs.enter(g, session)
			defer gs.leave(session, held)
			return next(ctx, method, req)
		}
	}
}

// enter counts a call of session, and registers the session the first time it is seen.
func (gs *generations) enter(g *generation, session *mcp.ServerSession) *genSession {
	gs.mu.Lock()
	held, known := g.sessions[session]
	if !known {
		held = &genSession{gen: g, session: session, calls: 0, requests: 0, closeWhenIdle: false, closing: false}
		g.sessions[session] = held
		if id := session.ID(); id != "" {
			gs.byID[id] = held
		}
		if g.state != genLive {
			// A session reached a generation that was retired before it did: it will not be kept.
			held.closeWhenIdle = true
			if g.state == genDropped {
				g.state = genRetiring
				gs.retiring[g] = struct{}{}
			}
		}
	}
	held.calls++
	gs.mu.Unlock()
	if !known {
		go gs.await(g, session)
	}
	return held
}

// leave ends a call of session. Over HTTP a POST of the session is still running (it writes the answer), so the session is
// closed when that returns; a transport with no POST has nothing more to write.
func (gs *generations) leave(session *mcp.ServerSession, held *genSession) {
	gs.mu.Lock()
	held.calls--
	closeNow := gs.closeLocked(held)
	gs.mu.Unlock()
	if closeNow {
		go closeSession(session)
	}
}

// await forgets session when it ends, and drops its generation if that was all that held it. It is the goroutine that the
// session itself needs to be waited for; it ends with the session.
func (gs *generations) await(g *generation, session *mcp.ServerSession) {
	_ = session.Wait()
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if held := g.sessions[session]; held != nil && gs.byID[session.ID()] == held {
		delete(gs.byID, session.ID())
	}
	delete(g.sessions, session)
	gs.settleLocked(g)
}

func closeSession(session *mcp.ServerSession) { _ = session.Close() }

func closeAll(sessions []*mcp.ServerSession) {
	for _, session := range sessions {
		go closeSession(session)
	}
}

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
		KeepAlive:          keepAliveInterval,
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

// advanceGenerationLocked makes a generation when, and only when, the composed text is not the newest generation's. The
// caller holds the relay's lock, and publishes what changed with the tools after it.
func (r *Relay) advanceGenerationLocked() {
	if r.instructionsText == r.gens.newestText() {
		return
	}
	g := r.newGeneration(r.instructionsText)
	r.populateLocked(g)
	closeAll(r.gens.install(g))
	live, retiring := r.gens.counts()
	r.log.Infow(r.lifecycleCtx, "mcp relay: instructions generation made", "generation", g.serial, "live", live, "retiring", retiring)
}
