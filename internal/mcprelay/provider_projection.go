package mcprelay

import (
	"slices"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// providerLists are the lists of every provider that the relay can serve, as they were when it last asked them.
type providerLists struct {
	resources []listedResource
	templates []listedResource
	prompts   []listedPrompt
}

// listedResource is a resource or a template and the provider, by its place in Options.Resources, that serves it.
type listedResource struct {
	provider int
	spec     ResourceSpec
}

// listedPrompt is a prompt and the provider, by its place in Options.Prompts, that serves it.
type listedPrompt struct {
	provider int
	spec     PromptSpec
}

func (p listedPrompt) same(q listedPrompt) bool {
	return p.provider == q.provider && slices.Equal(p.spec.Arguments, q.spec.Arguments) &&
		p.spec.Plugin == q.spec.Plugin && p.spec.Name == q.spec.Name && p.spec.Title == q.spec.Title && p.spec.Description == q.spec.Description
}

// askProviders reads the list of every provider and keeps the entries that can be served, in the order of the providers
// and of their lists. Each entry that cannot be is a problem: it is left out. It holds no lock, and the caller holds none:
// the providers are asked from here and nowhere else.
func askProviders(resources []ResourceProvider, prompts []PromptProvider) (providerLists, []*specError) {
	var lists providerLists
	problems := askResources(&lists, resources)
	return lists, append(problems, askPrompts(&lists, prompts)...)
}

func askResources(lists *providerLists, providers []ResourceProvider) []*specError {
	var problems []*specError
	owners := make(map[Area]int)
	uris := make(map[string]struct{})
	for i, provider := range providers {
		for _, spec := range provider.Resources() {
			problem := spec.check()
			if owner, claimed := owners[spec.Area]; problem == nil && claimed && owner != i {
				problem = specProblem("area claimed by two providers", string(spec.Area))
			}
			key := spec.URI + spec.URITemplate
			if _, repeated := uris[key]; problem == nil && repeated {
				problem = specProblem("duplicate URI", key)
			}
			if problem != nil {
				problems = append(problems, problem)
				continue
			}
			owners[spec.Area] = i
			uris[key] = struct{}{}
			if spec.URI != "" {
				lists.resources = append(lists.resources, listedResource{provider: i, spec: spec})
			} else {
				lists.templates = append(lists.templates, listedResource{provider: i, spec: spec})
			}
		}
	}
	return problems
}

func askPrompts(lists *providerLists, providers []PromptProvider) []*specError {
	var problems []*specError
	names := make(map[string]struct{})
	for i, provider := range providers {
		for _, spec := range provider.Prompts() {
			problem := spec.check()
			if _, repeated := names[spec.Name]; problem == nil && repeated {
				problem = specProblem("duplicate prompt name", spec.Name)
			}
			if problem != nil {
				problems = append(problems, problem)
				continue
			}
			names[spec.Name] = struct{}{}
			spec.Arguments = slices.Clone(spec.Arguments) // The provider's own array can change; the list the relay serves cannot.
			lists.prompts = append(lists.prompts, listedPrompt{provider: i, spec: spec})
		}
	}
	return problems
}

// heldEntry is an entry that a server holds, and the projection that last found it listed.
type heldEntry[E any] struct {
	entry E
	pass  uint64
}

// surface is what one MCP server holds of the providers' lists. Only the relay's lock reaches it. The relay has one
// server; a relay with several calls [Relay.projectProviders] for the surface of each.
type surface struct {
	server    *mcp.Server
	pass      uint64
	resources map[string]*heldEntry[listedResource]
	templates map[string]*heldEntry[listedResource]
	prompts   map[string]*heldEntry[listedPrompt]
}

func newSurface(server *mcp.Server) *surface {
	return &surface{
		server:    server,
		pass:      0,
		resources: map[string]*heldEntry[listedResource]{},
		templates: map[string]*heldEntry[listedResource]{},
		prompts:   map[string]*heldEntry[listedPrompt]{},
	}
}

// keep marks the entry held under key as listed in pass and says whether the server has to be given it: it holds none, or
// another one.
func keep[E any](held map[string]*heldEntry[E], key string, entry E, pass uint64, same func(a, b E) bool) bool {
	if prior, ok := held[key]; ok {
		prior.pass = pass
		if same(prior.entry, entry) {
			return false
		}
		prior.entry = entry
		return true
	}
	held[key] = &heldEntry[E]{entry: entry, pass: pass}
	return true
}

// sweep forgets the entries that pass did not list, and answers their keys.
func sweep[E any](held map[string]*heldEntry[E], pass uint64) []string {
	var gone []string
	for key, entry := range held {
		if entry.pass != pass {
			gone = append(gone, key)
			delete(held, key)
		}
	}
	return gone
}

// projectProviders makes the server of a surface hold the entries of lists that cfg lets an agent be told of, and no
// others. It gives the server only what is new or changed and takes away what is gone, so a projection that changes
// nothing sends nothing: the SDK tells the sessions when the lists change. It calls no provider.
func (r *Relay) projectProviders(s *surface, lists *providerLists, cfg *Config) {
	s.pass++
	r.projectResources(s, lists, cfg)
	r.projectPrompts(s, lists.prompts, cfg)
}

// projectProvidersLocked projects the lists and the policy of the relay on its server.
func (r *Relay) projectProvidersLocked() {
	if len(r.resourceProviders) > 0 || len(r.promptProviders) > 0 {
		r.projectProviders(r.surface, &r.lists, &r.cfg)
	}
}

// advertise sets the capabilities of the options of a server from the registered providers. They follow the providers and
// not the entries that are listed now: a session caches what it is told when it connects, and must be told of a
// capability whose first entry does not exist yet. With no provider the options are not changed.
func (r *Relay) advertise(options *mcp.ServerOptions) {
	if len(r.resourceProviders) == 0 && len(r.promptProviders) == 0 {
		return
	}
	capabilities := new(mcp.ServerCapabilities)
	//nolint:staticcheck // The relay keeps advertising logging, as the SDK's default capabilities do.
	capabilities.Logging = new(mcp.LoggingCapabilities)
	if len(r.resourceProviders) > 0 {
		capabilities.Resources = &mcp.ResourceCapabilities{ListChanged: true, Subscribe: false}
	}
	if len(r.promptProviders) > 0 {
		capabilities.Prompts = &mcp.PromptCapabilities{ListChanged: true}
		options.CompletionHandler = r.completeArgument
	}
	options.Capabilities = capabilities
}

// listRefresh runs one pass at a time to read the lists of the providers again after one of them says it changed, and
// folds the changes that arrive while a pass runs into one more pass. It holds no timer, and no goroutine at rest. Its
// mutex is never held across a pass and is not the relay's: a provider can call it from where it changed.
type listRefresh struct {
	mu      sync.Mutex
	running bool // a pass runs or is about to
	dirty   bool // a change arrived while it ran: one more pass is owed
	closed  bool
	passes  sync.WaitGroup
}

// request starts a pass, or owes one more to the pass that runs.
func (p *listRefresh) request(pass func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.closed:
	case p.running:
		p.dirty = true
	default:
		p.running = true
		p.passes.Add(1)
		go p.drain(pass)
	}
}

// begin takes the pass of the caller, which is to call drain: a change that arrives before it ends is owed one more.
func (p *listRefresh) begin() {
	p.mu.Lock()
	p.running = true
	p.passes.Add(1)
	p.mu.Unlock()
}

// drain runs the pass that begin or request took, and the passes owed to it.
func (p *listRefresh) drain(pass func()) {
	defer p.passes.Done()
	for {
		pass()
		p.mu.Lock()
		if !p.dirty {
			p.running = false
			p.mu.Unlock()
			return
		}
		p.dirty = false
		p.mu.Unlock()
	}
}

// close stops the passes that a later change would start, and waits for the one that runs. A pass asks the providers
// and takes the relay's lock, so the caller holds neither.
func (p *listRefresh) close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.passes.Wait()
}

// wireProviders reads the lists of the providers for the first time and subscribes to their changes. It is the pass that
// runs while New returns: a change that arrives meanwhile is owed one more.
func (r *Relay) wireProviders() {
	if len(r.resourceProviders) == 0 && len(r.promptProviders) == 0 {
		return
	}
	r.refresh.begin()
	for _, provider := range r.resourceProviders {
		r.unsubscribeProviders = append(r.unsubscribeProviders, provider.Changed(r.providersChanged))
	}
	for _, provider := range r.promptProviders {
		r.unsubscribeProviders = append(r.unsubscribeProviders, provider.Changed(r.providersChanged))
	}
	r.refresh.drain(r.refreshProviders)
}

// providersChanged is the function the providers call when a list changed.
func (r *Relay) providersChanged() { r.refresh.request(r.refreshProviders) }

// refreshProviders reads the lists of the providers and projects them. The first pass is the wiring of the providers by
// New: an entry that cannot be served is a programming error, which panics. Later it is logged with its reason and
// left out. The providers are asked with no lock held.
func (r *Relay) refreshProviders() {
	lists, problems := askProviders(r.resourceProviders, r.promptProviders)
	if !r.listsRead {
		if len(problems) > 0 {
			panic(problems[0].Error())
		}
		r.listsRead = true
	}
	for _, problem := range problems {
		r.log.Warnw(r.lifecycleCtx, "mcp relay: a provider's entry cannot be served", "reason", problem.reason)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}
	r.lists = lists
	if r.loaded {
		r.projectProvidersLocked()
	}
}
