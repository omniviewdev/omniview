//go:build !server && !android

package keycustody

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	secretBusName         = "org.freedesktop.secrets"
	secretBusPath         = dbus.ObjectPath("/org/freedesktop/secrets")
	secretServiceName     = "org.freedesktop.Secret.Service"
	secretCollectionName  = "org.freedesktop.Secret.Collection"
	secretItemName        = "org.freedesktop.Secret.Item"
	secretPromptName      = "org.freedesktop.Secret.Prompt"
	secretPromptCompleted = secretPromptName + ".Completed"
	// busName is the bus itself, and ownerChanged the signal by which it says that a name has passed to another connection.
	busName      = "org.freedesktop.DBus"
	ownerChanged = busName + ".NameOwnerChanged"
	// noObject is the path by which the service says "none".
	noObject = dbus.ObjectPath("/")
)

// secretReplyLimit is how long a reply of the service is waited for, when the caller's context sets no earlier end. It is the reply
// timeout that D-Bus clients have by default. A prompt that waits for a person has no limit but the context.
const secretReplyLimit = 25 * time.Second

// signalBuffer holds the signals of a connection while a prompt is waited for: the prompt's one, and those the bus sends of its own.
const signalBuffer = 8

// ForProduction returns the key custody of a production instance on this platform: the Secret Service of the user's session, when
// the marker is a production instance's. It does not touch the bus: the first call that asks for a key does.
func ForProduction(marker ProductionMarker) Custody {
	custody, err := newKeystoreCustody(secretKeystore, newSecretService(processBus, replyLimit), marker, processGate)
	if err != nil {
		return Unavailable{}
	}
	return custody
}

// NewRegistryTokenStore uses the user's Secret Service over the session bus.
func NewRegistryTokenStore() RegistryTokenStore {
	return secretRegistryTokens{newRegistryTokens(secretKeystore, newSecretService(processBus, replyLimit))}
}

func (secretRegistryTokens) Available() bool { return os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" }

// limiter bounds the wait for one reply under the caller's context.
type limiter func(context.Context) (context.Context, context.CancelFunc)

func replyLimit(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, secretReplyLimit)
}

func newSecretService(link *busLink, limit limiter) secretService {
	return secretService{dial: func(ctx context.Context) (secretSession, int32) { return link.dial(ctx, limit) }}
}

// busLink keeps one connection to the session bus from call to call. A keyring application may remember what a person allowed by
// the connection that asked (KeePassXC does).
type busLink struct {
	connect busConnect
	mu      sync.Mutex
	kept    *busSession
	// frozen is closed once a service that left a call unanswered has answered again, and is nil until one has.
	frozen chan struct{}
}

// processBus is the connection of the process, which its custodies and its registry tokens share.
var processBus = &busLink{connect: connectSessionBus, mu: sync.Mutex{}, kept: nil, frozen: nil} //nolint:gochecknoglobals // One connection for the process is the point of it.

// dial is the kept connection while it can be used, and another once it cannot.
func (l *busLink) dial(ctx context.Context, limit limiter) (secretSession, int32) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.silent() {
		return nil, secretNoAnswer
	}
	if l.kept != nil && !l.kept.serves(ctx, limit) {
		l.kept.close()
		l.kept = nil
	}
	if l.kept == nil {
		session, status := dialSessionBus(ctx, limit, l.connect)
		if status != secretOK {
			return nil, status
		}
		session.unanswered = func() { l.watch(session.conn) }
		l.kept = session
	}
	l.kept.limit = limit
	return keptSession{l.kept}, secretOK
}

// silent says that a service is known not to answer. l.mu is held.
func (l *busLink) silent() bool {
	if l.frozen == nil {
		return false
	}
	select {
	case <-l.frozen:
		return false
	default:
		return true
	}
}

// watch asks a service that left a call unanswered for one thing more, with no end to the wait, and until that is answered every
// call is told at once that the service does not answer: a service that is frozen is waited for once. The reply of a service that
// is thawed, or the bus's word that it is gone, ends it, and so does the end of the connection.
func (l *busLink) watch(conn *dbus.Conn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.silent() {
		return
	}
	answered := make(chan struct{})
	l.frozen = answered
	call := conn.Object(secretBusName, secretBusPath).Go(secretServiceName+".ReadAlias", 0, make(chan *dbus.Call, 1), "default")
	go func() {
		<-call.Done
		close(answered)
	}()
}

// keptSession is a busSession that outlives the call.
type keptSession struct{ *busSession }

func (keptSession) close() {}

// busSession is a secretSession over a connection to the session bus.
type busSession struct {
	conn  *dbus.Conn
	limit limiter
	// unanswered is told that a reply of the service did not come within its limit.
	unanswered func()
}

// busConnect opens a connection to the bus, which is not authenticated yet.
type busConnect func(context.Context) (*dbus.Conn, error)

// connectSessionBus connects to the session bus of the environment, or of /run/user. It never starts one: a bus that dbus-launch
// makes has no keyring in it that the user knows of.
func connectSessionBus(ctx context.Context) (*dbus.Conn, error) {
	// The connection outlives the call that makes it.
	return dbus.SessionBusPrivateNoAutoStartup(dbus.WithContext(context.WithoutCancel(ctx)))
}

// dialSessionBus connects and says who it is, within the limit of a reply. The connect of the library takes no time limit, so it
// runs on a goroutine of its own, which closes what nobody waited for.
func dialSessionBus(ctx context.Context, limit limiter, connect busConnect) (*busSession, int32) {
	bounded, cancel := limit(ctx)
	defer cancel()
	type greeting struct {
		session *busSession
		status  int32
	}
	greeted := make(chan greeting)
	go func() {
		session, status := greet(ctx, bounded, connect)
		if session != nil {
			session.limit = limit
		}
		select {
		case greeted <- greeting{session: session, status: status}:
		case <-bounded.Done():
			if session != nil {
				session.close()
			}
		}
	}()
	select {
	case g := <-greeted:
		return g.session, g.status
	case <-bounded.Done():
		return nil, secretNoAnswer
	}
}

// greet makes the connection and authenticates it while bounded lasts.
func greet(ctx, bounded context.Context, connect busConnect) (*busSession, int32) {
	conn, err := connect(ctx)
	if err != nil {
		return nil, secretNoBus
	}
	stop := context.AfterFunc(bounded, func() { _ = conn.Close() })
	if err = conn.Auth(nil); err == nil {
		err = conn.Hello()
	}
	if !stop() {
		return nil, secretNoAnswer
	}
	if err != nil {
		_ = conn.Close()
		return nil, secretNoBus
	}
	return &busSession{conn: conn, limit: nil, unanswered: nil}, secretOK
}

// serves says whether the connection can be used for another call.
func (s *busSession) serves(ctx context.Context, limit limiter) bool {
	// A caller that gives up here does not cost the connection: the bus, which answers, answers at once.
	bounded, cancel := limit(context.WithoutCancel(ctx))
	defer cancel()
	var id string
	return s.conn.BusObject().CallWithContext(bounded, busName+".GetId", 0).Store(&id) == nil
}

func (s *busSession) close() { _ = s.conn.Close() }

// call makes one method call of the service and stores its reply in out.
func (s *busSession) call(ctx context.Context, path dbus.ObjectPath, method string, args []any, out ...any) int32 {
	bounded, cancel := s.limit(ctx)
	defer cancel()
	status := statusOfReply(bounded, s.conn.Object(secretBusName, path).CallWithContext(bounded, method, 0, args...).Store(out...))
	// A caller whose own context ended says nothing of the service.
	if status == secretNoAnswer && ctx.Err() == nil && s.unanswered != nil {
		s.unanswered()
	}
	return status
}

func statusOfReply(ctx context.Context, err error) int32 {
	if err == nil {
		return secretOK
	}
	if ctx.Err() != nil {
		return secretNoAnswer
	}
	var reply dbus.Error
	if !errors.As(err, &reply) {
		return secretFailed
	}
	switch {
	case reply.Name == "org.freedesktop.Secret.Error.IsLocked":
		return secretLocked
	case reply.Name == "org.freedesktop.DBus.Error.ServiceUnknown", reply.Name == "org.freedesktop.DBus.Error.NameHasNoOwner",
		strings.HasPrefix(reply.Name, "org.freedesktop.DBus.Error.Spawn."):
		return secretNoService
	case reply.Name == "org.freedesktop.DBus.Error.NoReply", reply.Name == "org.freedesktop.DBus.Error.TimedOut":
		return secretNoAnswer
	default:
		return secretFailed
	}
}

func (s *busSession) property(ctx context.Context, path dbus.ObjectPath, iface, name string, out any) int32 {
	var value dbus.Variant
	if status := s.call(ctx, path, "org.freedesktop.DBus.Properties.Get", []any{iface, name}, &value); status != secretOK {
		return status
	}
	if value.Store(out) != nil {
		return secretFailed
	}
	return secretOK
}

func (s *busSession) defaultKeyring(ctx context.Context) (string, int32) {
	var keyring dbus.ObjectPath
	status := s.call(ctx, secretBusPath, secretServiceName+".ReadAlias", []any{"default"}, &keyring)
	if status != secretOK || keyring == noObject {
		return "", status
	}
	return string(keyring), secretOK
}

// keyrings reads the collections of the service, without the one that the alias "session" names.
func (s *busSession) keyrings(ctx context.Context) ([]string, int32) {
	var all []dbus.ObjectPath
	if status := s.property(ctx, secretBusPath, secretServiceName, "Collections", &all); status != secretOK {
		return nil, status
	}
	var session dbus.ObjectPath
	if status := s.call(ctx, secretBusPath, secretServiceName+".ReadAlias", []any{"session"}, &session); status != secretOK {
		return nil, status
	}
	return pathNames(slices.DeleteFunc(all, func(keyring dbus.ObjectPath) bool { return keyring == session })), secretOK
}

// createKeyring asks the service for a collection, which it makes once the person has answered its prompt, and then names it the
// default one. The creation is asked for without the alias: KWallet writes the alias of a creation before the person has answered,
// and keeps it when they cancel.
func (s *busSession) createKeyring(ctx context.Context) int32 {
	properties := map[string]dbus.Variant{secretCollectionName + ".Label": dbus.MakeVariant("Default keyring")}
	var keyring, prompt dbus.ObjectPath
	status := s.call(ctx, secretBusPath, secretServiceName+".CreateCollection", []any{properties, ""}, &keyring, &prompt)
	if status != secretOK {
		return status
	}
	if prompt != noObject {
		made, answer := s.prompt(ctx, prompt, true)
		if answer != secretOK {
			return answer
		}
		if made.Store(&keyring) != nil {
			return secretFailed
		}
	}
	return s.call(ctx, secretBusPath, secretServiceName+".SetAlias", []any{"default", keyring})
}

func (s *busSession) lockedKeyrings(ctx context.Context) ([]string, int32) {
	var keyrings []dbus.ObjectPath
	if status := s.property(ctx, secretBusPath, secretServiceName, "Collections", &keyrings); status != secretOK {
		return nil, status
	}
	var shut []string
	for _, keyring := range keyrings {
		var locked bool
		if status := s.property(ctx, keyring, secretCollectionName, "Locked", &locked); status != secretOK {
			return nil, status
		}
		if locked {
			shut = append(shut, string(keyring))
		}
	}
	return shut, secretOK
}

func (s *busSession) search(ctx context.Context, attributes map[string]string) ([]string, []string, int32) {
	var unlocked, locked []dbus.ObjectPath
	status := s.call(ctx, secretBusPath, secretServiceName+".SearchItems", []any{attributes}, &unlocked, &locked)
	return pathNames(unlocked), pathNames(locked), status
}

func pathNames(paths []dbus.ObjectPath) []string {
	names := make([]string, len(paths))
	for i, path := range paths {
		names[i] = string(path)
	}
	return names
}

func (s *busSession) unlock(ctx context.Context, objects []string, interactive bool) int32 {
	paths := make([]dbus.ObjectPath, len(objects))
	for i, object := range objects {
		paths[i] = dbus.ObjectPath(object)
	}
	var unlocked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if status := s.call(ctx, secretBusPath, secretServiceName+".Unlock", []any{paths}, &unlocked, &prompt); status != secretOK {
		return status
	}
	_, status := s.prompt(ctx, prompt, interactive)
	return status
}

// sessionSecret is the Secret struct of the specification.
type sessionSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

// open opens a session of the "plain" algorithm, over which one value crosses the bus, and returns it with what closes it. The
// session bus is reached only by the user's own processes, and each of those can ask the service for the value. The encrypted
// algorithm is not used: KWallet derives another key than the specification's for one exchange in some hundreds, and refuses it
// altogether without an optional package.
func (s *busSession) open(ctx context.Context) (dbus.ObjectPath, func(), int32) {
	var output dbus.Variant
	var session dbus.ObjectPath
	status := s.call(ctx, secretBusPath, secretServiceName+".OpenSession", []any{"plain", dbus.MakeVariant("")}, &output, &session)
	// The close is sent and not waited for, so that it costs nothing when the service does not answer.
	return session, func() {
		if status == secretOK {
			s.conn.Object(secretBusName, session).Call("org.freedesktop.Secret.Session.Close", dbus.FlagNoReplyExpected)
		}
	}, status
}

func (s *busSession) secret(ctx context.Context, item string) ([]byte, int32) {
	session, done, status := s.open(ctx)
	if status != secretOK {
		return nil, status
	}
	defer done()
	var secret sessionSecret
	status = s.call(ctx, dbus.ObjectPath(item), secretItemName+".GetSecret", []any{session}, &secret)
	return secret.Value, status
}

func (s *busSession) create(
	ctx context.Context, keyring, label string, attributes map[string]string, secret []byte, replace, interactive bool,
) int32 {
	session, done, status := s.open(ctx)
	if status != secretOK {
		return status
	}
	defer done()
	properties := map[string]dbus.Variant{
		secretItemName + ".Label":      dbus.MakeVariant(label),
		secretItemName + ".Attributes": dbus.MakeVariant(attributes),
	}
	var item, prompt dbus.ObjectPath
	status = s.call(ctx, dbus.ObjectPath(keyring), secretCollectionName+".CreateItem",
		[]any{properties, valueIn(session, secret), replace}, &item, &prompt)
	if status != secretOK {
		return status
	}
	_, status = s.prompt(ctx, prompt, interactive)
	return status
}

func (s *busSession) set(ctx context.Context, item string, secret []byte) int32 {
	session, done, status := s.open(ctx)
	if status != secretOK {
		return status
	}
	defer done()
	return s.call(ctx, dbus.ObjectPath(item), secretItemName+".SetSecret", []any{valueIn(session, secret)})
}

// valueIn is the value as the session carries it.
func valueIn(session dbus.ObjectPath, value []byte) sessionSecret {
	return sessionSecret{Session: session, Parameters: nil, Value: value, ContentType: "application/octet-stream"}
}

func (s *busSession) delete(ctx context.Context, item string, interactive bool) int32 {
	var prompt dbus.ObjectPath
	if status := s.call(ctx, dbus.ObjectPath(item), secretItemName+".Delete", nil, &prompt); status != secretOK {
		return status
	}
	_, status := s.prompt(ctx, prompt, interactive)
	return status
}

// prompt raises the prompt that a call of the service answered with, and waits for the person for as long as the context lets it,
// and no longer than the application that raised it keeps the service's name. Its answer, with what the prompt made, is taken from
// that application alone. A prompt that is given up on is left on the screen: GNOME Keyring 46.1 aborts on a Dismiss of its unlock
// prompt, and the person can still answer it or close it.
func (s *busSession) prompt(ctx context.Context, path dbus.ObjectPath, interactive bool) (dbus.Variant, int32) {
	var none dbus.Variant
	if path == noObject {
		return none, secretOK
	}
	if !interactive {
		return none, secretLocked
	}
	defer asking(ctx)()
	signals := make(chan *dbus.Signal, signalBuffer)
	s.conn.Signal(signals)
	defer s.conn.RemoveSignal(signals)
	bounded, cancel := s.limit(ctx)
	defer cancel()
	// The change of the name is asked for before the name is, so that no change between the two is missed.
	changes := []dbus.MatchOption{
		dbus.WithMatchSender(busName), dbus.WithMatchInterface(busName), dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, secretBusName),
	}
	if status := statusOfReply(bounded, s.conn.AddMatchSignalContext(bounded, changes...)); status != secretOK {
		return none, status
	}
	defer s.unmatch(ctx, changes)
	var owner string
	err := s.conn.BusObject().CallWithContext(bounded, busName+".GetNameOwner", 0, secretBusName).Store(&owner)
	if status := statusOfReply(bounded, err); status != secretOK {
		return none, status
	}
	completed := []dbus.MatchOption{
		dbus.WithMatchSender(owner), dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(secretPromptName),
		dbus.WithMatchMember("Completed"),
	}
	if status := statusOfReply(bounded, s.conn.AddMatchSignalContext(bounded, completed...)); status != secretOK {
		return none, status
	}
	defer s.unmatch(ctx, completed)
	if status := s.call(ctx, path, secretPromptName+".Prompt", []any{""}); status != secretOK {
		return none, status
	}
	for {
		select {
		case signal, ok := <-signals:
			if !ok {
				return none, secretFailed
			}
			if made, answer, ended := endOfPrompt(signal, owner, path); ended {
				return made, answer
			}
		case <-ctx.Done():
			return none, secretNoAnswer
		}
	}
}

// unmatch takes a signal match back from the connection, which outlives the call that asked for it.
func (s *busSession) unmatch(ctx context.Context, match []dbus.MatchOption) {
	bounded, cancel := s.limit(context.WithoutCancel(ctx))
	defer cancel()
	_ = s.conn.RemoveMatchSignalContext(bounded, match...)
}

// endOfPrompt says whether the signal ends the wait for the prompt, and how, with what the prompt made. The bus sends signals of
// its own on every connection, and any process may send one to this one: the sender, which the bus sets, is what tells them.
func endOfPrompt(signal *dbus.Signal, owner string, path dbus.ObjectPath) (dbus.Variant, int32, bool) {
	var none dbus.Variant
	switch {
	case signal.Sender == busName && signal.Name == ownerChanged:
		gone := len(signal.Body) == 3 && signal.Body[0] == secretBusName && signal.Body[1] == owner
		return none, secretNoAnswer, gone
	case signal.Sender == owner && signal.Path == path && signal.Name == secretPromptCompleted && len(signal.Body) == 2:
		if dismissed, valid := signal.Body[0].(bool); !valid || dismissed {
			return none, secretDismissed, true
		}
		made, _ := signal.Body[1].(dbus.Variant)
		return made, secretOK, true
	default:
		return none, secretOK, false
	}
}
