// Package writegate is the one check that everything passes which the host sends to a plugin and which can change a
// system, or open a session in which a person can. It is asked by the plugin whose connection it is and by the
// connection, never by a resource, and before anything is noted as sent. TestEveryCallToAPluginIsInTheTable of this
// package finds each such call.
package writegate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// Effect is what a send can do to the system behind a connection.
type Effect string

const (
	// Read is an action that says of itself that it changes nothing. The port is not asked about it.
	Read Effect = "read"
	// Write changes the system, or may.
	Write Effect = "write"
	// Session opens a shell or a port forward, in which anything can be done.
	Session Effect = "session"
)

// Ask is what is about to be sent.
type Ask struct {
	// Owner is the plugin whose connection it is, and not the one that borrows it.
	Owner string
	// Connection is empty for an action of the plugin itself, which is on no connection.
	Connection string
	Effect     Effect
}

// Port knows which connections are protected. Its answer is [Refuse] where the send may not be made. People and agents read the
// reason in it, and nothing that is wrapped around it. A reason may not name a connection that an agent cannot read.
type Port interface {
	Check(ctx context.Context, ask Ask) error
}

// PortFunc is a function as a [Port].
type PortFunc func(ctx context.Context, ask Ask) error

// Check calls the function.
func (f PortFunc) Check(ctx context.Context, ask Ask) error { return f(ctx, ask) }

const (
	// nothingChanged ends every refusal. It is as true of a second send, whose first one the plugin proved it did not make.
	nothingChanged = " Nothing was changed."
	unread         = "Omniview could not check whether this connection may be changed."
	givenUp        = "Cancelled before it was sent."
	unchecked      = "Omniview did not check first whether this connection may be changed."
	reconfigured   = "Connection configuration changed."
)

// answersWithin is how long a port may take. It compares what it holds and asks nobody.
const answersWithin = 5 * time.Second

// Refuse is a port's refusal. reason is one sentence for a person.
func Refuse(reason string) error { return apperror.NotSent(reason + nothingChanged) }

// Reach says what a connection reaches now: configured changes when the connection is configured anew, and moved says
// why nothing may be sent to it, or is empty. It compares what the host holds and asks nobody.
type Reach func(owner, connection string) (configured any, moved string)

// Gate asks its port before each send. The nil gate refuses: a lane that was given none sends nothing.
type Gate struct {
	port  Port
	reach Reach
}

// New is a gate that is open for every connection until [Gate.Use]: nothing in this build protects one.
func New() *Gate {
	return &Gate{port: PortFunc(func(context.Context, Ask) error { return nil }), reach: nil}
}

// Use sets who is asked. It is called before the host serves its first request.
func (g *Gate) Use(port Port) { g.port = port }

// Follow sets who says what a connection reaches. It is called before the host serves its first request.
func (g *Gate) Follow(reach Reach) { g.reach = reach }

// Ask is the pass for one send, or why it may not be made. ctx is the one that the send is made on: where it ended by the
// time of the answer there is no pass, whatever the port says. Nor is there one for a connection that moved, or was
// configured anew, while the port was asked: every lane asks right before it notes a send, so none looks again itself. A port that fails, panics or does not answer in time lets
// nothing through; the log says which, and a person that it could not be checked.
func (g *Gate) Ask(ctx context.Context, owner, connection string, effect Effect) (Pass, error) {
	if g == nil || g.port == nil {
		return Pass{ticket: nil}, Refuse(unread)
	}
	var err error
	if effect != Read {
		var before any
		if g.reach != nil {
			before, _ = g.reach(owner, connection)
		}
		err = g.answer(ctx, Ask{Owner: owner, Connection: connection, Effect: effect})
		// Before what became of ctx: what ends the runs of a moved connection cancels them, and the move is why.
		if g.reach != nil {
			switch now, moved := g.reach(owner, connection); {
			case moved != "":
				return Pass{ticket: nil}, apperror.ChangedUnsent(moved + nothingChanged)
			case now != before:
				return Pass{ticket: nil}, apperror.ChangedUnsent(reconfigured + nothingChanged)
			}
		}
	}
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return Pass{ticket: nil}, apperror.CancelledUnsent(givenUp + nothingChanged)
	case ctx.Err() != nil:
		return Pass{ticket: nil}, Refuse(unread)
	case apperror.IsNotSent(err):
		return Pass{ticket: nil}, apperror.OnlyNotSent(err)
	case err != nil:
		slog.WarnContext(ctx, "The write gate could not be asked", "effect", string(effect),
			telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
		return Pass{ticket: nil}, Refuse(unread)
	}
	return Pass{ticket: &ticket{owner: owner, connection: connection, used: atomic.Bool{}}}, nil
}

// answer is the port's, or why there is none. A port that ignores its context goes on alone, and its late answer is dropped.
func (g *Gate) answer(ctx context.Context, ask Ask) error {
	ctx, cancel := context.WithTimeout(ctx, answersWithin)
	defer cancel()
	answered := make(chan error, 1)
	go func() {
		defer func() {
			if reason := recover(); reason != nil {
				answered <- panickedError{kind: fmt.Sprintf("%T", reason)}
			}
		}()
		answered <- g.port.Check(ctx, ask)
	}()
	select {
	case err := <-answered:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// panickedError is a port that panicked. It holds the type of what it panicked with, whose text can be private.
type panickedError struct{ kind string }

func (e panickedError) Error() string { return "the port panicked with a " + e.kind }

// Pass is good for one send on one connection. Its zero value is good for none.
type Pass struct{ ticket *ticket }

type ticket struct {
	owner, connection string
	used              atomic.Bool
}

// Take uses the pass up. What makes the call to the plugin takes it right before, and makes no call where it fails: for
// the zero value, for a second send, of a copy too, and for another connection.
func (p Pass) Take(owner, connection string) error {
	if p.ticket == nil || p.ticket.owner != owner || p.ticket.connection != connection || !p.ticket.used.CompareAndSwap(false, true) {
		return Refuse(unchecked)
	}
	return nil
}
