package mcprelay

import (
	"regexp"
	"slices"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// providerLists are the lists of every provider that the relay can serve, as they were when it last asked them. They hold
// every entry that can be served, those of a plugin that is switched off included: the policy decides what a server is
// given and what a read may touch, and the lists do not change with it.
type providerLists struct {
	resources []listedResource
	templates []listedResource
	prompts   []listedPrompt
	// exact is the plugin of each fixed URI in resources, for the gate of a read.
	exact map[string]string
}

// listedResource is a resource or a template, the provider, by its place in Options.Resources, that serves it, and what a
// client is told of it, which the relay made once from the spec.
type listedResource struct {
	provider int
	spec     ResourceSpec
	// pattern is the URI or the template as [matchesPattern] reads it.
	pattern  string
	resource *mcp.Resource         // set for a resource
	template *mcp.ResourceTemplate // set for a template
	// route is the template as the SDK reads it when it routes a read (see [sdkRoute]); set for a template.
	route *regexp.Regexp
}

// listedPrompt is a prompt, the provider, by its place in Options.Prompts, that serves it, the name a client sees and what a
// client is told of it.
type listedPrompt struct {
	provider int
	spec     PromptSpec
	name     string
	prompt   *mcp.Prompt
}

func sameResource(a, b listedResource) bool { return a.provider == b.provider && a.spec == b.spec }

func (p listedPrompt) same(q listedPrompt) bool {
	return p.provider == q.provider && slices.Equal(p.spec.Arguments, q.spec.Arguments) &&
		p.spec.Plugin == q.spec.Plugin && p.spec.Name == q.spec.Name && p.spec.Title == q.spec.Title && p.spec.Description == q.spec.Description
}

// pluginsOf are the plugins whose content a read of uri touches: the plugin of every entry of the lists that can match it,
// those switched off included. Only the relay's lock reaches the lists.
func (l *providerLists) pluginsOf(uri string) []string {
	var plugins []string
	if plugin, listed := l.exact[uri]; listed {
		plugins = append(plugins, plugin)
	}
	for _, item := range l.templates {
		if matchesPattern(item.pattern, uri) {
			plugins = append(plugins, item.spec.Plugin)
		}
	}
	return plugins
}

// repeat is a key that more than one entry of a list has.
type repeat struct {
	key string
	// hostOwn says that more than one of them is the host's own, which is a fault in the host's code.
	hostOwn bool
}

// duplicates says which of the entries, each with a key and a plugin, are left out because another entry has their key. An
// entry of the host's own, whose plugin is [ident.HostPlugin], stays over those of plugins, which cannot knock it out; entries that are all
// of one kind leave each other out, so that none of them wins by coming first.
func duplicates(keys, plugins []string) ([]bool, []repeat) {
	dropped := make([]bool, len(keys))
	first := make(map[string]int, len(keys))
	groups := make(map[string][]int)
	for i, key := range keys {
		if earlier, seen := first[key]; !seen {
			first[key] = i
		} else if group, grouped := groups[key]; grouped {
			groups[key] = append(group, i)
		} else {
			groups[key] = []int{earlier, i}
		}
	}
	var repeated []repeat
	for key, group := range groups {
		hosts := 0
		for _, i := range group {
			if hostOwned(plugins[i]) {
				hosts++
			}
		}
		for _, i := range group {
			dropped[i] = hosts != 1 || !hostOwned(plugins[i])
		}
		repeated = append(repeated, repeat{key: key, hostOwn: hosts > 1})
	}
	slices.SortFunc(repeated, func(a, b repeat) int { return compareStrings(a.key, b.key) })
	return dropped, repeated
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// askProviders reads the list of every provider and keeps the entries that can be served, in the order of the providers
// and of their lists. Each entry that cannot be is a problem: it is left out. A provider that panics fails the whole read, and
// the caller keeps what it has. It holds no lock, and the caller holds none: the providers are asked from here and nowhere else.
func askProviders(resources []ResourceProvider, prompts []PromptProvider) (providerLists, []*specError, error) {
	var lists providerLists
	problems, err := askResources(&lists, resources)
	if err != nil {
		return lists, nil, err
	}
	more, err := askPrompts(&lists, prompts)
	if err != nil {
		return lists, nil, err
	}
	return lists, append(problems, more...), nil
}

func askResources(lists *providerLists, providers []ResourceProvider) ([]*specError, error) {
	var found []listedResource
	var problems []*specError
	owners := make(map[Area]int)
	for i, provider := range providers {
		specs, err := guarded(provider.Resources)
		if err != nil {
			return nil, err
		}
		for _, spec := range specs {
			problem := spec.check()
			if owner, claimed := owners[spec.Area]; problem == nil && claimed && owner != i {
				problem = specProblem("area claimed by two providers", string(spec.Area), true)
			}
			if problem != nil {
				problems = append(problems, problem)
				continue
			}
			owners[spec.Area] = i
			found = append(found, listedResource{provider: i, spec: spec, pattern: uriPattern(spec.URI + spec.URITemplate), resource: nil, template: nil, route: nil})
		}
	}
	keys, plugins := make([]string, len(found)), make([]string, len(found))
	for i, item := range found {
		keys[i], plugins[i] = item.spec.URI+item.spec.URITemplate, item.spec.Plugin
	}
	dropped, repeated := duplicates(keys, plugins)
	for _, again := range repeated {
		problems = append(problems, specProblem("duplicate URI", again.key, again.hostOwn))
	}
	refused, overlapping := overlaps(found, dropped)
	problems = append(problems, overlapping...)
	lists.exact = make(map[string]string, len(found))
	for i, item := range found {
		switch {
		case dropped[i] || refused[i]:
		case item.spec.URI != "":
			item.resource = mcpResource(item.spec)
			lists.resources = append(lists.resources, item)
			lists.exact[item.spec.URI] = item.spec.Plugin
		default:
			item.template = mcpResourceTemplate(item.spec)
			item.route = sdkRoute(item.spec.URITemplate)
			lists.templates = append(lists.templates, item)
		}
	}
	return problems, nil
}

// overlaps says which templates of the entries are refused because they can stand for a URI that an entry of another plugin
// stands for, whether that entry is a URI or a template: such a URI would be served by the template, whatever the person
// switched off for the plugin of the other entry. Both templates of a pair of templates are refused. An entry that is already
// dropped is not looked at.
func overlaps(found []listedResource, dropped []bool) ([]bool, []*specError) {
	refused := make([]bool, len(found))
	var problems []*specError
	for i, item := range found {
		if dropped[i] || item.spec.URITemplate == "" {
			continue
		}
		for j, other := range found {
			if i != j && !dropped[j] && other.spec.Plugin != item.spec.Plugin && patternsOverlap(item.pattern, other.pattern) {
				refused[i] = true
				problems = append(problems, specProblem("URI template overlaps an entry of another plugin", item.spec.URITemplate, false))
				break
			}
		}
	}
	return refused, problems
}

func askPrompts(lists *providerLists, providers []PromptProvider) ([]*specError, error) {
	var found []listedPrompt
	var problems []*specError
	for i, provider := range providers {
		specs, err := guarded(provider.Prompts)
		if err != nil {
			return nil, err
		}
		for _, spec := range specs {
			if problem := spec.check(); problem != nil {
				problems = append(problems, problem)
				continue
			}
			spec.Arguments = slices.Clone(spec.Arguments) // The provider's own array can change; the list the relay serves cannot.
			found = append(found, listedPrompt{provider: i, spec: spec, name: ident.MCPName(spec.Plugin, spec.Name), prompt: nil})
		}
	}
	keys, plugins := make([]string, len(found)), make([]string, len(found))
	for i, item := range found {
		keys[i], plugins[i] = item.name, item.spec.Plugin
	}
	dropped, repeated := duplicates(keys, plugins)
	for _, again := range repeated {
		problems = append(problems, specProblem("duplicate prompt name", again.key, again.hostOwn))
	}
	for i, item := range found {
		if !dropped[i] {
			item.prompt = mcpPrompt(item)
			lists.prompts = append(lists.prompts, item)
		}
	}
	return problems, nil
}

// heldEntry is an entry that a server holds, and the projection that last found it listed.
type heldEntry[E any] struct {
	entry E
	pass  uint64
}

// surface is what one MCP server holds of the providers' lists. Only the relay's lock reaches it. The relay has a server
// for each live generation (generations.go) and calls [Relay.projectProviders] for the surface of each.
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

// hasProviders says whether the host registered a provider of resources or of prompts.
func (r *Relay) hasProviders() bool {
	return len(r.resourceProviders) > 0 || len(r.promptProviders) > 0
}

// projectProvidersLocked projects the lists and the policy of the relay on the server of every live generation, and ends the
// subscriptions that a read of their URI would no longer be admitted for.
func (r *Relay) projectProvidersLocked() {
	if r.hasProviders() {
		for _, g := range r.gens.liveGenerations() {
			r.projectProviders(g.surface, &r.lists, &r.cfg)
		}
		r.subs.revalidate(r.servedSource, &r.lists, &r.cfg, r.authority.policyRevision())
	}
}

// advertise sets the capabilities of the options of a server from the registered providers. They follow the providers and
// not the entries that are listed now: a session caches what it is told when it connects, and must be told of a
// capability whose first entry does not exist yet. The handlers of a subscription are set together, as the SDK requires, and
// only when a provider can watch its resources. With no provider the options are not changed.
func (r *Relay) advertise(options *mcp.ServerOptions) {
	if !r.hasProviders() {
		return
	}
	capabilities := new(mcp.ServerCapabilities)
	//nolint:staticcheck // The relay keeps advertising logging, as the SDK's default capabilities do.
	capabilities.Logging = new(mcp.LoggingCapabilities)
	if len(r.resourceProviders) > 0 {
		watching := r.watching()
		capabilities.Resources = &mcp.ResourceCapabilities{ListChanged: true, Subscribe: watching}
		if watching {
			options.SubscribeHandler, options.UnsubscribeHandler = r.subscribeResource, r.unsubscribeResource
		}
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
	if !r.hasProviders() {
		return
	}
	r.refresh.begin()
	for _, provider := range r.resourceProviders {
		r.unsubscribeProviders = append(r.unsubscribeProviders, provider.Changed(r.providersChanged))
	}
	for _, provider := range r.promptProviders {
		r.unsubscribeProviders = append(r.unsubscribeProviders, provider.Changed(r.providersChanged))
	}
	wiring := true
	r.refresh.drain(func() {
		r.refreshProviders(wiring)
		wiring = false
	})
}

// providersChanged is the function the providers call when a list changed.
func (r *Relay) providersChanged() { r.refresh.request(func() { r.refreshProviders(false) }) }

// refreshProviders reads the lists of the providers and projects them. While New wires the providers, an entry that is a
// fault of the host's own code panics, so that it is found at startup; the entry of a plugin never does. Every other entry that
// cannot be served is logged with its reason and left out. A provider that panics is logged and the relay keeps what it serves.
// The providers are asked with no lock held.
func (r *Relay) refreshProviders(wiring bool) {
	lists, problems, failure := askProviders(r.resourceProviders, r.promptProviders)
	if failure != nil {
		r.log.Errorw(r.lifecycleCtx, "mcp relay: a provider could not be asked for its list", providerFailureFields(failure)...)
		return
	}
	for _, problem := range problems {
		if wiring && problem.fatal {
			panic(problem.Error())
		}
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
