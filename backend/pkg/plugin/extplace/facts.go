package extplace

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
)

// A set of facts of types: what a plugin states of types of its own, and what an offer at a point of the host that is at a
// resource names to request and test. These are the rules the window's decoder holds one to (`factSetRefusal` in
// outletTests.ts), refused at the same place.

const (
	// maxFactSets is the most sets of facts a manifest publishes, as its shape says.
	maxFactSets = 64
	// resourceTabProtocol is a point of the host at a resource: its facts are those of every such point.
	resourceTabProtocol = "host/resource-tab@1"
)

var (
	// factName is a name that a catalog may declare a fact under.
	factName  = regexp.MustCompile(`^[a-z][a-zA-Z0-9.]{0,63}$`)
	factMajor = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
)

// hostFact reports whether name is a fact of the points of a resource, which the host reads itself, or the labels of one,
// which are never given: a set may not take it.
func hostFact(name string) bool {
	entry, ok := LookupProtocol(resourceTabProtocol)
	if !ok {
		return true
	}
	_, known := entry.Facts[name]
	return known || name == "labels"
}

// factSetRefusal says why a set of facts is refused, and nothing where it is taken. owner is the plugin that publishes it
// where it is the manifest's own, and empty where an offer names it.
func factSetRefusal(set *extmanifest.FactSet, owner string) string {
	named, major, versioned := strings.Cut(set.Protocol, "@")
	plugin, name, scoped := strings.Cut(named, "/")
	if !versioned || !scoped || !segment(plugin) || ReservedOwner(plugin) || !segment(name) || !factMajor.MatchString(major) ||
		owner != "" && plugin != owner {
		if owner != "" {
			return "protocol: owner/name@major of this plugin"
		}
		return "protocol: owner/name@major"
	}
	if why := selectorsRefusal(set.Types); why != "" {
		return "types: " + why
	}
	// An offer has the fields it requests, which may be none. What is published has one at least.
	bad := set.Fields == nil || owner != "" && len(set.Fields) == 0
	for field, tag := range set.Fields {
		// What is published may hold a kind that a later version knows: no offer of this one asks it.
		bad = bad || !factName.MatchString(field) || hostFact(field) || owner == "" && !factTag(tag)
	}
	if bad {
		return "fields named as catalog facts, none a fact of the point, each a string, a number or a list"
	}
	return ""
}

// checkOfferFacts holds the set of facts that an offer names to its rules. Only a point of the host whose facts say which
// resource it is at takes one.
func checkOfferFacts(name string, offer *extmanifest.Offer) error {
	if offer.Facts == nil {
		return nil
	}
	entry, published := LookupProtocol(offer.Protocol)
	if _, atResource := entry.Facts["id"]; !published || !atResource {
		return refuse("facts of "+name, "this member to be omitted: only an offer at a point of the host that is at a resource names facts")
	}
	if why := factSetRefusal(offer.Facts, ""); why != "" {
		return refuse("facts of "+name, why)
	}
	return nil
}

// facts reads the sets of facts that the plugin source publishes, where it publishes any.
func (r *reading) facts(manifest *extmanifest.Manifest) error {
	protocols := make(map[string]bool, len(r.written[memberFacts]))
	for i, held := range r.written[memberFacts] {
		set, misfit := extmanifest.Item[extmanifest.FactSet](held.raw)
		if misfit != nil {
			r.add(memberFacts, i, misfit.Path, misfit)
			continue
		}
		where := memberFacts + "[" + strconv.Itoa(i) + "]"
		if why := factSetRefusal(set, manifest.ID); why != "" {
			r.add(memberFacts, i, "", refuse(where, why))
			continue
		}
		if protocols[set.Protocol] {
			return refuse(where, "a unique protocol")
		}
		protocols[set.Protocol] = true
		manifest.Facts = append(manifest.Facts, *set)
	}
	return nil
}
