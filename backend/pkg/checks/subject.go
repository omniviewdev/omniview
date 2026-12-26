package checks

import (
	"context"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// FactReader gives the facts of one subject by name: the host facts (name, type,
// labels and one fact for each scope dimension) and then the plugin's own facts.
// It reports false for a fact the subject does not have. A reader is called by
// one evaluation at a time and only while the evaluation runs.
type FactReader interface {
	Lookup(name string) (resourcev2.FactValue, bool)
}

// Subject is one observed object, as the adapter that feeds the engine gives it.
//
// The facts and the body belong to the adapter, and the engine only reads them.
// It never changes one and never keeps one after the call that was given the
// subject returns.
type Subject struct {
	// Connection is the id of the connection the object was observed through.
	Connection string
	// Provider and Type say what kind of object it is.
	Provider string
	Type     string
	// Key is the identity key of the object, the text that a finding's
	// fingerprint hashes. It is check.DurableSubjectKey for a type that has a
	// durable identity and resourcev2.AddressKey for one that does not.
	Key string
	// Durable says that Key is a durable key, so a finding on the subject keeps
	// its fingerprint across restarts.
	Durable bool
	// Reference points at the object for later reads and for fixes. It is never
	// identity here.
	Reference resourcev2.ResourceReference
	// Version changes if and only if the facts the engine can read changed.
	Version uint64
	// Revision is the provider's version of the object, opaque; for a provider that has none it is a mark of the facts,
	// which differs where they do. Empty where neither is known. Read is when the
	// object was taken in at that version.
	Revision string
	Read     time.Time
	// BodyRevision is opaque and changes when the body did.
	BodyRevision string
	// Sensitive says that the type of the object may hold secrets, such as
	// credentials. A check can read neither the body of such a subject nor keep
	// the evidence of it, whatever the check asks for: self.body is forbidden.
	Sensitive bool
	// Created is when the object was made, and zero where its source does not say.
	Created time.Time
	// Facts reads the facts of the object. A nil Facts is a subject without any.
	Facts FactReader
	// Body reads the body of the object. It is called only by a check that needs
	// the body, and at most once for each evaluation of the subject. A nil Body
	// is a subject whose body is not there.
	Body func(context.Context) (resourcev2.Value, error)
}
