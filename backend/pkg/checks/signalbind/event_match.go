package signalbind

import (
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// anyAuthority stands for the authority of an address that is matched: a session of a whole connection cannot know what
// the host gives its objects, so it is no part of what matches an event to an object.
const anyAuthority = "any"

// eventSubject is what an event is about, as it is matched to an object.
type eventSubject struct {
	// key is the matchKey of the subject.
	key, provider, typ string
	incarnation        *string
}

// matchKey is what matches an event to an object: the provider, the type, the scope and the id of an address.
func matchKey(address resourcev2.ResourceAddress) (string, bool) {
	address.Authority = anyAuthority
	key, err := resourcev2.AddressKey(address)
	return key, err == nil
}

// ofObject says that an event whose key matches an object is about it: not where both name an incarnation and the two
// differ. A source that names none is taken by the address alone.
func ofObject(object, event *string) bool { return object == nil || event == nil || *event == *object }

// passes says that a binding asks for the event.
func passes(declared *check.Events, event *check.EventValue) bool {
	return (len(declared.Reasons) == 0 || slices.Contains(declared.Reasons, event.Reason)) &&
		(len(declared.Severities) == 0 || slices.Contains(declared.Severities, event.Severity))
}
