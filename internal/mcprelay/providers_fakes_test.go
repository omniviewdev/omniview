package mcprelay

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

const (
	fixturePlugin = "fixture-plugin"
	otherPlugin   = "other-plugin"

	fixtureInstructions = "omniview://plugins/fixture-plugin/instructions"
	fixtureContext      = "omniview://context/current"
	fixturePrompt       = "fixture-plugin_explain"
)

// lockProbe says, from inside a provider's method, whether the relay's lock is free. A method that the relay called with
// its lock held would wait for the lock the relay holds: the probe waits for it from another goroutine, and a lock that
// stays held is counted. The wait ends only when the lock is free, except in the failing case.
type lockProbe struct {
	relay atomic.Pointer[Relay]
	held  atomic.Int32
}

const lockProbeTimeout = 5 * time.Second

func (p *lockProbe) check() {
	r := p.relay.Load()
	if r == nil {
		return
	}
	free := make(chan struct{})
	go func() {
		r.mu.Lock()
		close(free)
		r.mu.Unlock()
	}()
	select {
	case <-free:
	case <-time.After(lockProbeTimeout):
		p.held.Add(1)
	}
}

// fakeResources is a resource provider over a list that a test changes.
type fakeResources struct {
	lockProbe
	mu       sync.Mutex
	specs    []ResourceSpec
	watchers map[int]func()
	nextID   int
	calls    atomic.Int32 // every method the relay called
	asked    atomic.Int32 // calls of Resources
	reads    atomic.Int32
	stopped  atomic.Int32 // functions that stop a Changed
	// read answers a read; nil: the text "content of <uri>".
	read func(ctx context.Context, call BoundRead, uri string) (agentout.Result, error)
	// listPanic, when set, is what Resources panics with.
	listPanic any
	// gate, when set, holds every call of Resources until it is closed; entered says that one is held.
	gate    chan struct{}
	entered chan struct{}
}

func newFakeResources(specs ...ResourceSpec) *fakeResources {
	return &fakeResources{specs: specs, watchers: map[int]func(){}, entered: make(chan struct{}, 64)}
}

func (f *fakeResources) Resources() []ResourceSpec {
	f.calls.Add(1)
	f.asked.Add(1)
	f.check()
	f.mu.Lock()
	panicWith := f.listPanic
	f.mu.Unlock()
	if panicWith != nil {
		panic(panicWith)
	}
	if f.gate != nil {
		f.entered <- struct{}{}
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.specs)
}

func (f *fakeResources) Read(ctx context.Context, call BoundRead, uri string) (agentout.Result, error) {
	f.calls.Add(1)
	f.reads.Add(1)
	f.check()
	if f.read != nil {
		return f.read(ctx, call, uri)
	}
	return agentout.Result{Text: "content of " + uri, Structured: nil}, nil
}

func (f *fakeResources) Changed(changed func()) func() {
	f.calls.Add(1)
	f.check()
	f.mu.Lock()
	id := f.nextID
	f.nextID++
	f.watchers[id] = changed
	f.mu.Unlock()
	return func() {
		f.check()
		f.stopped.Add(1)
		f.mu.Lock()
		delete(f.watchers, id)
		f.mu.Unlock()
	}
}

// fire says that the list changed.
func (f *fakeResources) fire() {
	f.mu.Lock()
	callbacks := slices.Collect(maps.Values(f.watchers))
	f.mu.Unlock()
	for _, changed := range callbacks {
		changed()
	}
}

// set replaces the list and says that it changed.
func (f *fakeResources) set(specs ...ResourceSpec) {
	f.mu.Lock()
	f.specs = specs
	f.mu.Unlock()
	f.fire()
}

// fakePrompts is a prompt provider over a list that a test changes.
type fakePrompts struct {
	lockProbe
	mu       sync.Mutex
	specs    []PromptSpec
	watchers map[int]func()
	nextID   int
	calls    atomic.Int32
	gets     atomic.Int32
	asked    atomic.Int32
	stopped  atomic.Int32
	// get answers a prompt; nil: "prompt <name> <sorted arguments>", with the name a client sees.
	get func(ctx context.Context, call BoundRead, ref PromptRef, args map[string]string) (agentout.Result, error)
	// listPanic, when set, is what Prompts panics with.
	listPanic any
	// complete answers a completion; nil: no values.
	complete func(ctx context.Context, call BoundRead, ref CompletionRef, argument, prefix string) ([]string, error)
	// completed holds what the provider was asked to complete.
	completed []string
}

func newFakePrompts(specs ...PromptSpec) *fakePrompts {
	return &fakePrompts{specs: specs, watchers: map[int]func(){}}
}

func (f *fakePrompts) Prompts() []PromptSpec {
	f.calls.Add(1)
	f.asked.Add(1)
	f.check()
	f.mu.Lock()
	panicWith := f.listPanic
	f.mu.Unlock()
	if panicWith != nil {
		panic(panicWith)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.specs)
}

func (f *fakePrompts) Get(ctx context.Context, call BoundRead, ref PromptRef, args map[string]string) (agentout.Result, error) {
	f.calls.Add(1)
	f.gets.Add(1)
	f.check()
	if f.get != nil {
		return f.get(ctx, call, ref, args)
	}
	keys := slices.Sorted(maps.Keys(args))
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+args[key])
	}
	return agentout.Result{Text: "prompt " + ident.MCPName(ref.Plugin, ref.Name) + " " + strings.Join(parts, ","), Structured: nil}, nil
}

func (f *fakePrompts) Complete(ctx context.Context, call BoundRead, ref CompletionRef, argument, prefix string) ([]string, error) {
	f.calls.Add(1)
	f.check()
	f.mu.Lock()
	f.completed = append(f.completed, ident.MCPName(ref.Prompt.Plugin, ref.Prompt.Name)+"/"+argument+"/"+prefix)
	f.mu.Unlock()
	if f.complete != nil {
		return f.complete(ctx, call, ref, argument, prefix)
	}
	return nil, nil
}

func (f *fakePrompts) Changed(changed func()) func() {
	f.calls.Add(1)
	f.check()
	f.mu.Lock()
	id := f.nextID
	f.nextID++
	f.watchers[id] = changed
	f.mu.Unlock()
	return func() {
		f.check()
		f.stopped.Add(1)
		f.mu.Lock()
		delete(f.watchers, id)
		f.mu.Unlock()
	}
}

func (f *fakePrompts) set(specs ...PromptSpec) {
	f.mu.Lock()
	f.specs = specs
	callbacks := slices.Collect(maps.Values(f.watchers))
	f.mu.Unlock()
	for _, changed := range callbacks {
		changed()
	}
}

func (f *fakePrompts) completions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.completed)
}

// fixtureResources are a resource of the host, a resource of a plugin and a template of the plugin's.
func fixtureResources() []ResourceSpec {
	return []ResourceSpec{
		{Area: AreaContext, Plugin: ident.HostPlugin, URI: fixtureContext, Name: "current", Title: "Current context", Description: "What the person has open.", MIMEType: "application/json"},
		{Area: AreaPlugins, Plugin: fixturePlugin, URI: fixtureInstructions, Name: "fixture-plugin instructions", MIMEType: "text/markdown"},
		{Area: AreaSkills, Plugin: fixturePlugin, URITemplate: "omniview://skills/fixture-plugin/{name}", Name: "fixture-plugin skill", MIMEType: "text/markdown"},
	}
}

// fixturePrompts are a prompt of a plugin with two arguments, a prompt of the host and a prompt of another plugin.
func fixturePrompts() []PromptSpec {
	return []PromptSpec{
		{Plugin: fixturePlugin, Name: "explain", Title: "Explain", Description: "Explain a resource.",
			Arguments: []PromptArgument{{Name: "connection", Description: "Which connection.", Required: true}, {Name: "kind", Description: "", Required: false}}},
		{Plugin: ident.HostPlugin, Name: "triage", Title: "", Description: "Triage the problems.", Arguments: nil},
		{Plugin: otherPlugin, Name: "check", Title: "", Description: "", Arguments: nil},
	}
}

// providersFixture is a relay that serves the fixture providers, and records what it logs.
type providersFixture struct {
	*harness
	resources *fakeResources
	prompts   *fakePrompts
	logs      *logtest.RecordingSink
	events    chan AuditEvent
}

func newProvidersFixture(t *testing.T, mutate ...func(*Options)) *providersFixture {
	t.Helper()
	f := &providersFixture{
		resources: newFakeResources(fixtureResources()...),
		prompts:   newFakePrompts(fixturePrompts()...),
		logs:      &logtest.RecordingSink{},
		events:    make(chan AuditEvent, 256),
	}
	f.harness = newHarnessWith(t, func(o *Options) {
		o.Log = logging.New(logging.Config{Backend: logging.NewSinkBackend(f.logs), Level: logging.NewLevelController(logging.LevelDebug)})
		o.Resources = []ResourceProvider{f.resources}
		o.Prompts = []PromptProvider{f.prompts}
		for _, change := range mutate {
			change(o)
		}
	})
	f.resources.relay.Store(f.relay)
	f.prompts.relay.Store(f.relay)
	f.relay.authority.SetAudit(func(event AuditEvent) { f.events <- event })
	t.Cleanup(func() {
		require.Zero(t, f.resources.held.Load(), "the relay called a resource provider with its lock held")
		require.Zero(t, f.prompts.held.Load(), "the relay called a prompt provider with its lock held")
	})
	return f
}

// audited returns the events recorded so far, oldest first.
func (f *providersFixture) audited() []AuditEvent {
	var events []AuditEvent
	for {
		select {
		case event := <-f.events:
			events = append(events, event)
		default:
			return events
		}
	}
}

func outcomesOf(events []AuditEvent) []string {
	outcomes := make([]string, len(events))
	for i, event := range events {
		outcomes[i] = event.Outcome
	}
	return outcomes
}

// uris lists the URIs of a page of resources, sorted.
func uris(resources []*mcp.Resource) []string {
	out := make([]string, len(resources))
	for i, resource := range resources {
		out[i] = resource.URI
	}
	sort.Strings(out)
	return out
}

func promptNames(prompts []*mcp.Prompt) []string {
	out := make([]string, len(prompts))
	for i, prompt := range prompts {
		out[i] = prompt.Name
	}
	sort.Strings(out)
	return out
}

// manyResources is count resources of each of plugins, in the area of a plugin's instructions.
func manyResources(plugins, count int) []ResourceSpec {
	specs := make([]ResourceSpec, 0, plugins*count)
	for p := range plugins {
		plugin := fmt.Sprintf("fixture-plugin-%02d", p)
		for i := range count {
			specs = append(specs, ResourceSpec{Area: AreaPlugins, Plugin: plugin, URI: fmt.Sprintf("omniview://plugins/%s/doc-%04d", plugin, i),
				Name: fmt.Sprintf("doc-%04d", i), Title: "", Description: "A document.", MIMEType: "text/markdown", URITemplate: ""})
		}
	}
	return specs
}

func manyPrompts(plugins, count int) []PromptSpec {
	specs := make([]PromptSpec, 0, plugins*count)
	for p := range plugins {
		plugin := fmt.Sprintf("fixture-plugin-%02d", p)
		for i := range count {
			specs = append(specs, PromptSpec{Plugin: plugin, Name: fmt.Sprintf("prompt_%04d", i), Title: "", Description: "A prompt.",
				Arguments: []PromptArgument{{Name: "connection", Description: "", Required: false}}})
		}
	}
	return specs
}
