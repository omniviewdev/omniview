package signals

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The recipes of another plugin than the subject's. A plugin that is lent a type of a connection says what may be read
// of its objects: the recipes of its catalog, evaluated by what the connection's own recipes are evaluated by. The plugin
// is asked for its definitions and for nothing else: it is told no connection, no subject and no value. Its other
// descriptors and its evaluators are not read.

const (
	// LentConnection is the connection that a plugin is asked to describe the signals of that it defines for the types
	// lent to it. It names no connection of anyone.
	LentConnection = "*"
	// maxLenders is the most plugins whose recipes one read joins.
	maxLenders = 8
	// lenderWait is how long a catalog that a person or an agent asks for waits for the plugins that lend definitions,
	// once the connection's own sources have answered: well under what an agent's whole read has.
	lenderWait = 500 * time.Millisecond
	// lentOperation is what a recipe reads of a lent type: one object.
	lentOperation = "get"
)

// Lending says which plugins define signals for the types of another's connections, by the one rule of what a plugin may
// read of another's connection ([access.Judge]). It is asked with no lock held.
type Lending interface {
	// Borrowers are the plugins, other than plugin, that may be lent types of its connections, in order.
	Borrowers(plugin string) []string
	// MayRead says whether contributor may read objects of a type of owner's connection ([access.Policy.MayRead]).
	MayRead(ctx context.Context, contributor invocation.Principal, owner access.Key, typ, operation string) access.Lending
}

type lentType struct{ plugin, typ string }

// lentKey is what the catalog of a lender is held by.
func lentKey(plugin string) access.Key {
	return access.Key{Plugin: plugin, Connection: LentConnection}
}

// lentPrefix begins the id of every signal that a plugin defines for another's types: its own id, in the grammar of a
// signal id, so that no two plugins define one signal and none takes a signal of the connection's plugin for its own.
func lentPrefix(plugin string) string { return strings.ReplaceAll(plugin, "-", "_") + "." }

// lendable says whether a recipe of plugin may be read for the subjects of another's connection: it is named as the
// plugin's, names no connection and no datasource, and takes no value that a person supplies.
func lendable(plugin string, desc *signals.Descriptor) bool {
	// One word after the plugin's: the last dot of an id always parts the plugin from its signal, so that "acme" defines
	// none of "acme.widgets".
	name, named := strings.CutPrefix(desc.ID, lentPrefix(plugin))
	if desc.RecipeDropped || !desc.RecipeUsable() || !named || strings.Contains(name, ".") ||
		desc.Source.DatasourceUID != "" || desc.Source.ConnectionID != "" && desc.Source.ConnectionID != LentConnection {
		return false
	}
	return !slices.ContainsFunc(desc.Recipe.Params, func(param signals.RecipeParam) bool {
		// A param with no value is an input, and an address of a source is not the recipe's to say.
		return param.Value == "" || strings.Contains(param.Value, "://")
	})
}

// joinLenders adds the plugins whose recipes a read of an owner's connection may take: those that are lent one of the
// types that the read is about, or all that borrow from the plugin where the read is of the whole connection.
func (h *Hub) joinLenders(r *reader, owner access.Key, route routes) error {
	if h.lending == nil || r.alone || !r.every && len(route.types) == 0 {
		return nil
	}
	for _, plugin := range h.lending.Borrowers(owner.Plugin) {
		if len(route.lenders) == maxLenders {
			break
		}
		// A read of signals waits for a lender only where it asks for one of the lender's.
		if !r.whole && !r.every && !slices.ContainsFunc(r.ids, func(id string) bool { return strings.HasPrefix(id, lentPrefix(plugin)) }) {
			continue
		}
		if plugin == owner.Plugin || !r.every && !slices.ContainsFunc(route.types, func(typ string) bool { return r.mayRead(&route, plugin, owner, typ) }) {
			continue
		}
		joined, err := h.reserveLender(r, plugin)
		if err != nil {
			return err
		}
		if joined {
			route.lenders = append(route.lenders, plugin)
		}
	}
	r.routes[owner] = route
	return nil
}

// reserveLender registers the catalog of a plugin that lends definitions to the read, once, and says whether the read
// has it.
func (h *Hub) reserveLender(r *reader, plugin string) (bool, error) {
	key := lentKey(plugin)
	if r.lent[key] {
		return true, nil
	}
	// Held before the lookup, as for a source (providerFor), so that a retirement in between is seen.
	if err := h.reserveLent(r, key); err != nil {
		// Room for the connection's own sources is never given up for another plugin's definitions.
		if ClassOf(err) == ClassTooLarge || ClassOf(err) == ClassInvalid {
			return false, nil
		}
		return false, err
	}
	provider, found := h.providers.Provider(plugin)
	if !found || provider == nil {
		h.mu.Lock()
		delete(r.catalogs, key)
		delete(r.lent, key)
		h.mu.Unlock()
		return false, nil
	}
	r.serving[key] = provider
	return true, nil
}

// reserveLent is reserve for a lender's key, which is marked as one before a retirement can see it.
func (h *Hub) reserveLent(r *reader, key access.Key) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.reserveLocked(r, key); err != nil {
		return err
	}
	if r.lent == nil {
		r.lent = make(map[access.Key]bool)
	}
	r.lent[key] = true
	return nil
}

// outlivesLocked says whether a reader goes on although the description that it holds under key is retired or replaced:
// a watch does where that is a lender's, so that what it shows of the connection's own signals stands. A cycle under way
// is put down and made again at once, and its answer is not delivered unless the sink has it already.
func (h *Hub) outlivesLocked(r *reader, key access.Key) bool {
	p := h.pollers[r]
	if p == nil || !r.lent[key] {
		return false
	}
	switch p.stage {
	case pollCatalog, pollSamples:
		h.quietPollLocked(r)
		p.stage = pollDue
		p.discarded++
	case pollBusy, pollDelivering:
		p.restart = true
	case pollDue:
	}
	return true
}

// mayRead says whether plugin is lent the objects of a type of owner's connection, asked once for a read.
func (r *reader) mayRead(route *routes, plugin string, owner access.Key, typ string) bool {
	asked := lentType{plugin: plugin, typ: typ}
	if answer, known := route.lent[asked]; known {
		return answer
	}
	answer := r.lending.MayRead(r.ctx, invocation.ForPlugin(plugin).Principal(), owner, typ, lentOperation).State == access.Lent
	if route.lent == nil {
		route.lent = make(map[lentType]bool)
	}
	route.lent[asked] = answer
	return answer
}

// lends is mayRead for the type of a subject, which a connection as a whole has none of.
func (r *reader) lends(owner access.Key, plugin string, subject signals.QuerySubject) bool {
	reference := subject.Subject.Reference
	if reference == nil {
		return false
	}
	route := r.routes[owner]
	answer := r.mayRead(&route, plugin, owner, reference.Address.Type)
	r.routes[owner] = route
	return answer
}

// reserved says that a source of the connection publishes the signal, which another plugin's definition then takes no
// part in.
func (r *reader) reserved(route routes, signal string) bool {
	return slices.ContainsFunc(route.sources, func(key access.Key) bool {
		d := r.catalogs[key]
		return d != nil && slices.ContainsFunc(d.catalog.Descriptors, func(desc signals.Descriptor) bool { return desc.ID == signal })
	})
}

// definitions are the recipes of one signal, and whose they are.
type definitions struct {
	recipes []*signals.Descriptor
	failure Class
	// by is the plugin that lends them, and empty for the recipes of the subject's plugin.
	by string
}

// definitionsOf are the recipes that may serve a signal of a subject: those of the subject's plugin, and otherwise those
// of the plugin that the signal is named for, where the subject's type is lent to it.
func (r *reader) definitionsOf(owner access.Key, subject signals.QuerySubject, signal string) definitions {
	var none definitions
	own := r.catalogs[owner]
	if own == nil {
		return none
	}
	if len(own.recipes[signal]) != 0 {
		return definitions{recipes: own.recipes[signal], failure: own.failure, by: ""}
	}
	route := r.routes[owner]
	for _, plugin := range route.lenders {
		d := r.catalogs[lentKey(plugin)]
		if d == nil || !strings.HasPrefix(signal, lentPrefix(plugin)) || len(d.recipes[signal]) == 0 ||
			!r.lends(owner, plugin, subject) || r.reserved(route, signal) {
			continue
		}
		var recipes []*signals.Descriptor
		for _, desc := range d.recipes[signal] {
			if lendable(plugin, desc) {
				recipes = append(recipes, desc)
			}
		}
		if len(recipes) != 0 {
			return definitions{recipes: recipes, failure: d.failure, by: plugin}
		}
	}
	return none
}

// publishLent adds the signals that other plugins define for the type of the subject, after those of the connection's own
// sources and as far as a catalog has room.
func (r *reader) publishLent(out *published, owner access.Key, subject signals.QuerySubject) {
	route := r.routes[owner]
	for _, plugin := range route.lenders {
		d := r.catalogs[lentKey(plugin)]
		if d == nil || !r.lends(owner, plugin, subject) {
			continue
		}
		for i := range d.catalog.Descriptors {
			desc := &d.catalog.Descriptors[i]
			if len(out.order) >= signals.MaxDescriptors {
				return
			}
			if _, seen := out.claims[desc.ID]; seen || !lendable(plugin, desc) || !desc.Applies.Covers(subject.Subject) || r.reserved(route, desc.ID) {
				continue
			}
			out.claims[desc.ID], out.order = nil, append(out.order, desc.ID)
			// Where nothing evaluates it, the connection is the one that needs a source.
			out.unserved[desc.ID] = candidate{provider: r.catalogs[owner], desc: desc, failed: d.failure, foreign: false, inputs: nil, why: "", by: plugin}
		}
	}
}

// lentTargets are the targets of the recipes that other plugins define for the connection.
func (r *reader) lentTargets(owner access.Key) []signals.Target {
	var out []signals.Target
	for _, plugin := range r.routes[owner].lenders {
		d := r.catalogs[lentKey(plugin)]
		if d == nil {
			continue
		}
		for i := range d.catalog.Descriptors {
			if desc := &d.catalog.Descriptors[i]; lendable(plugin, desc) {
				out = append(out, desc.Applies.Targets...)
			}
		}
	}
	return out
}

// dropLent takes what other plugins lend out of a read, and says whether there was anything to take. h.mu is held.
func (r *reader) dropLent() bool {
	if len(r.lent) == 0 {
		return false
	}
	for key := range r.lent {
		delete(r.catalogs, key)
		delete(r.serving, key)
	}
	clear(r.lent)
	for owner, route := range r.routes {
		route.lenders = nil
		r.routes[owner] = route
	}
	return true
}

// boundLenders takes out of a catalog read the lenders that have not answered soon after the connection's own sources
// did. Their description goes on, and is held for the next read.
func (h *Hub) boundLenders(r *reader) error {
	if len(r.lent) == 0 {
		return nil
	}
	for key, d := range r.catalogs {
		if r.lent[key] {
			continue
		}
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-r.aborted:
			return r.err
		case <-d.done:
		}
	}
	wait, cancel := context.WithTimeout(r.ctx, lenderWait)
	defer cancel()
	for key := range r.lent {
		d := r.catalogs[key]
		select {
		case <-d.done:
			continue
		case <-r.aborted:
			return r.err
		case <-wait.Done():
		}
		select {
		case <-d.done:
			continue
		default:
		}
		h.mu.Lock()
		// A read that was ended just now has given up all that it held.
		if h.readers[r] {
			h.leaveLocked(key, d)
			h.scheduleLocked()
		}
		delete(r.catalogs, key)
		delete(r.serving, key)
		delete(r.lent, key)
		h.mu.Unlock()
	}
	return r.ctx.Err()
}
