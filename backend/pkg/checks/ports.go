package checks

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Ports are the seams through which the engine meets the host: where the objects come from, what the person set, the
// time, who hears of a finding, what may be kept of the evidence and what a check reads through a binding. Every call of
// a port that does work takes a context. The engine passes the context it was given, and for background work the one it was created with, so an adapter can read from it who the
// work runs as. The engine never names that type.
type Ports struct {
	// Inputs gives the objects of the connections the engine watches.
	Inputs Inputs
	// Settings gives what the person set for the checks and the suppressions of each connection.
	Settings Settings
	// Clock is the one reading of time.
	Clock Clock
	// Sink hears of every transition of a finding and of every quarantine. It may be nil.
	Sink FindingSink
	// Redactor answers for what of an evidence value may be kept.
	Redactor Redactor
	// Bindings answers what a check reads through a binding (bind). It may be nil: the engine then refuses every check
	// that declares one.
	Bindings Bindings
}

// Bindings is the host's answer to what a check reads of a subject through a binding (bind). Engine.Reads says what the
// running checks ask for, so that an adapter can have it ready, and Engine.Rejudge judges them again when an answer
// changed: the engine does not ask on its own.
type Bindings interface {
	// Kinds are the kinds of binding it answers. They are the same for its whole life: the engine asks once, and refuses
	// to load a check that declares another kind.
	Kinds() []check.Kind
	// Binding answers one binding of one subject from what the adapter already holds. The engine holds the locks of the
	// evaluation while it asks, so it calls no plugin and no store of the host and waits for nothing. The subject is lent
	// for the call, as everywhere. A binding that cannot be answered is a value with a Reason, and the evaluation is then
	// unknown; an error is the reason unavailable. The value is not changed afterwards until the evaluation returns. The
	// turns of several workers ask at the same time.
	//
	// What is not known for certain is a Reason and never a value: a value that is too old, a read that was partial or cut,
	// an answer that could be of more than one thing. The Unit of a metric is the id of the unit that its signal declares,
	// empty for none. The text of an event is redacted and cut to its length before it is given here: a finding keeps it.
	// The reason over-budget counts as a breach of the check, three of which quarantine it, so it is only for a limit that
	// the check itself passed.
	Binding(ctx context.Context, subject *Subject, request eval.BindingRequest) (eval.BindingValue, error)
	// Changed says that what Engine.Reads gives for a connection may have changed: a check started, stopped, changed or
	// was quarantined or let go, a type was first seen or withdrawn, its facts changed or its objects turned out to be
	// sensitive, or the connection was forgotten. It returns at
	// once: it only notes it, because the engine may call it while it holds the lock of its settings.
	Changed(connection string)
}

// Connection is a connection that the engine watches.
type Connection struct {
	// ID is the id of the connection. It is the Connection of every Subject observed through it.
	ID string
	// Provider is the provider of the connection: the Provider of its subjects, which the Target of a check names.
	Provider string
}

// Want is one set of objects that the checks of a connection read.
type Want struct {
	// Type is an exact type, "<prefix>/*" or "*", the grammar of the Target of a check.
	Type string
	// Body says a check that runs on the types reads their bodies, so the adapter keeps them.
	Body bool
}

// Inputs is where the objects come from. The adapter holds the objects, their facts and their bodies, and lends them to
// the engine: the engine reads what it is lent while the call that lent it runs and keeps none of it. It keeps, for
// each object, a digest of its key, its Version and a digest of its BodyRevision, and nothing else.
type Inputs interface {
	// Observe starts feeding sink with the objects of the connection whose type matches one of wants, which are sorted
	// by Type and name no type twice, and returns the function that stops it. It is called again with another set when
	// the checks that are on change what they read, the types or whether they read bodies, and the engine stops the
	// earlier observation once the new one has started, so an adapter may keep what the two share. The adapter feeds
	// the sink first with a Snapshot of each type, then with what changes. After stop returns the adapter calls the
	// sink no more.
	Observe(ctx context.Context, connection Connection, wants []Want, sink InputSink) (stop func(), err error)
	// Subjects calls visit with the objects of one type of the connection as they are now, in batches that it picks, and
	// stops when visit returns false. A batch, and what its subjects refer to, is the adapter's and must not change
	// until visit returns. The engine asks when it judges the objects again for a reason that is not a change of the
	// objects: a check that turned on, a parameter that changed, the clock of a check, a revision of the schema.
	Subjects(ctx context.Context, connection Connection, typ string, visit func(batch []Subject) bool) error
	// Schema returns what the CEL declarations of a type of the connection are made of. Facts is nil for a type whose
	// declarations are not known, whose facts are read as dyn, and Body is nil for a type that has no schema, whose body
	// is read as dyn. It returns an error for a type whose schema is not available, whose bodies the checks that read
	// them judge as unknown (unavailable). The engine asks once for a type, and again after the sink says the schema
	// changed.
	Schema(ctx context.Context, connection Connection, typ string) (eval.Env, error)
}

// ErrPartial is what Inputs.Subjects returns for a type that its source could list only in part: what is held of it is
// not the objects of the type.
var ErrPartial = errors.New("the type is listed only in part")

// PartInputs is what an Inputs that feeds InputSink.Partial also is. The engine's own scan reads what is held of such a
// type this way: a scan judges objects that the engine holds again and takes nothing to be gone.
type PartInputs interface {
	// PartSubjects is Subjects over what is held of a type that is listed only in part.
	PartSubjects(ctx context.Context, connection Connection, typ string, visit func(batch []Subject) bool) error
}

// InputSink is what an adapter feeds the engine with, for one observation of one connection.
//
// Every method that is given objects blocks until the engine has judged them and recorded what it found. The objects, and
// what they refer to, are the adapter's and stay valid until the method returns, so the engine never keeps one. The
// engine reads their facts and bodies while a method runs, so a caller must not hold a lock that a read of an object
// takes. The methods apply in the order they return: an adapter delivers the events of one type of one connection one
// after another, and the engine does not reorder them. Methods for different types may run at the same time.
type InputSink interface {
	// Upsert reports objects of a type that are new or whose facts or body changed. An object that is not changed is
	// not judged again.
	Upsert(typ string, subjects []Subject)
	// Remove reports that the objects of a type with these keys are gone, which resolves their findings.
	Remove(typ string, keys []string)
	// Snapshot reports every object of a type there is, as one list. Whatever the engine had of the type and the list
	// does not name is gone, and its findings resolve. A Snapshot is the only way the engine learns that a population is
	// complete: never call it with a part of one.
	Snapshot(typ string, subjects []Subject)
	// Reset reports that the source of a type lost its place and will list the type again: until the next Snapshot or
	// Partial the findings of the type are not confirmed, and are marked stale.
	Reset(typ string)
	// Partial reports the objects of a type that its source could list, when it could not list them all. They are judged,
	// and a clear evaluation resolves as ever. A live finding on an object that is not named is marked stale if it is not
	// already, and nothing resolves because an object is not named. Inputs.Subjects returns ErrPartial for such a type.
	Partial(typ string, subjects []Subject)
	// Schema reports that the schema of a type changed. The engine asks Inputs.Schema again.
	Schema(typ string)
}

// CheckInfo is what the settings need to know of a check to answer for it.
type CheckInfo struct {
	// ID is the id of the check.
	ID string
	// Maturity is its maturity: stable checks are on by default, incubating ones off, sandbox ones only in developer mode.
	Maturity check.Maturity
}

// CheckSettings is what the settings say of one check on one connection.
type CheckSettings struct {
	// Enabled says the check runs on the connection.
	Enabled bool
	// Params are the values a person gave the parameters of the check, as JSON by name. The ones not named keep their
	// defaults.
	Params map[string]json.RawMessage
	// Severity is the severity a person gave the check on this connection. It is empty to keep the one the check
	// declares.
	Severity severity.Severity
}

// Settings gives what a person set. The engine reads it when a connection starts, when a pack loads, and when the
// settings say they changed. It never writes it.
type Settings interface {
	// Check returns the settings of a check on a connection. The answer holds the defaults of the host for a check that
	// no person has set. An error leaves the engine with what it had, and with no run of the check if it had none.
	Check(ctx context.Context, connection string, info CheckInfo) (CheckSettings, error)
	// Suppressions returns the suppressions of a connection. An error leaves the engine with the ones it had.
	Suppressions(ctx context.Context, connection string) ([]Suppression, error)
	// Watch calls changed with the id of a connection whose settings changed, or with the empty text when the settings of
	// every connection did, and returns the function that stops it. changed returns at once: it does not read the
	// settings, and an adapter may call it while it holds a lock.
	Watch(ctx context.Context, changed func(connection string)) (stop func(), err error)
}

// ErrWithheld is what a Redactor returns for a value that the engine may not
// keep at all.
var ErrWithheld = errors.New("the value may not be kept")

// Redactor is the host's answer about what of an evidence value may be stored and
// shown. The engine cannot compute it: the plugin's history policy says which
// types and fields are sensitive, and the host applies it.
//
// Every evidence value, and every value that the message of a finding quotes from
// the subject, passes through Redact before it is kept.
type Redactor interface {
	// Redact returns the value to keep: value itself, or a copy of it with what
	// must not be kept taken out. name is the name of the evidence value, or the
	// placeholder that a message quotes. The result must be one JSON value that is
	// no larger than the cap on an evidence item. Redact returns ErrWithheld for a
	// value that must not be kept at all, and any other error when it cannot
	// answer. The caller owns value, and copies the result, so that a Redactor may
	// return a slice of its own buffer.
	Redact(ctx context.Context, subject *Subject, name string, value json.RawMessage) (json.RawMessage, error)
}
