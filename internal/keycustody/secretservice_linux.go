//go:build !server && !android

package keycustody

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"math/big"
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
// the connection that asked (KeePassXC does), and the session that values cross in belongs to the connection that opened it.
type busLink struct {
	connect busConnect
	mu      sync.Mutex
	kept    *busSession
}

// processBus is the connection of the process, which its custodies and its registry tokens share.
var processBus = &busLink{connect: connectSessionBus, mu: sync.Mutex{}, kept: nil} //nolint:gochecknoglobals // One connection for the process is the point of it.

// dial is the kept connection while it can be used, and another once it cannot.
func (l *busLink) dial(ctx context.Context, limit limiter) (secretSession, int32) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.kept != nil && !l.kept.serves(ctx, limit) {
		l.kept.close()
		l.kept = nil
	}
	if l.kept == nil {
		session, status := dialSessionBus(ctx, limit, l.connect)
		if status != secretOK {
			return nil, status
		}
		l.kept = session
	}
	l.kept.limit = limit
	return keptSession{l.kept}, secretOK
}

// keptSession is a busSession that outlives the call.
type keptSession struct{ *busSession }

func (keptSession) close() {}

// busSession is a secretSession over a connection to the session bus.
type busSession struct {
	conn  *dbus.Conn
	limit limiter
	// opened is the session that values cross in, once one is opened, and owner the connection of the service that it is with.
	opened *transfer
	owner  string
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
	return &busSession{conn: conn, limit: nil, opened: nil, owner: ""}, secretOK
}

// serves says whether the connection can be used for another call: it is up, and the application that its session was opened
// with, if one was, still has the service's name.
func (s *busSession) serves(ctx context.Context, limit limiter) bool {
	// A caller that gives up here does not cost the connection: the bus answers at once.
	bounded, cancel := limit(context.WithoutCancel(ctx))
	defer cancel()
	owner, err := s.serviceOwner(bounded)
	var reply dbus.Error
	if err != nil && (!errors.As(err, &reply) || reply.Name != busName+".Error.NameHasNoOwner") {
		return false
	}
	return s.opened == nil || s.owner == owner
}

// serviceOwner is the connection that has the service's name. The bus answers it, so that a service that is frozen does not
// hold it up.
func (s *busSession) serviceOwner(ctx context.Context) (string, error) {
	var owner string
	err := s.conn.BusObject().CallWithContext(ctx, busName+".GetNameOwner", 0, secretBusName).Store(&owner)
	return owner, err
}

func (s *busSession) close() { _ = s.conn.Close() }

// call makes one method call of the service and stores its reply in out.
func (s *busSession) call(ctx context.Context, path dbus.ObjectPath, method string, args []any, out ...any) int32 {
	bounded, cancel := s.limit(ctx)
	defer cancel()
	return statusOfReply(bounded, s.conn.Object(secretBusName, path).CallWithContext(bounded, method, 0, args...).Store(out...))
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
	case reply.Name == "org.freedesktop.DBus.Error.NotSupported":
		return secretNotSupported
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

// createKeyring asks the service for a collection that the alias "default" names, which it makes once the person has answered
// its prompt. The path of the new collection is read from the alias afterwards.
func (s *busSession) createKeyring(ctx context.Context) int32 {
	properties := map[string]dbus.Variant{secretCollectionName + ".Label": dbus.MakeVariant("Default keyring")}
	var keyring, prompt dbus.ObjectPath
	status := s.call(ctx, secretBusPath, secretServiceName+".CreateCollection", []any{properties, "default"}, &keyring, &prompt)
	if status != secretOK {
		return status
	}
	return s.prompt(ctx, prompt, true)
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
	return s.prompt(ctx, prompt, interactive)
}

// sessionSecret is the Secret struct of the specification.
type sessionSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

// dhAlgorithm is the session in which a value crosses the bus encrypted: a Diffie-Hellman exchange over the second Oakley group
// (RFC 2409), a key of AES-128 by HKDF-SHA256 of the shared secret, and CBC with PKCS #7 padding.
const dhAlgorithm = "dh-ietf1024-sha256-aes128-cbc-pkcs7"

// oakleyGroup2 is the prime of that group, whose generator is 2.
const oakleyGroup2 = "FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74020BBEA63B139B22514A08798E3404DD" +
	"EF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7ED" +
	"EE386BFB5A899FA5AE9F24117C4B1FE649286651ECE65381FFFFFFFFFFFFFFFF"

const (
	hexadecimal = 16
	generator   = 2
	bitsPerByte = 8
)

// transfer is a session of the service, over which values cross the bus: encrypted with block, or plain when the service has no
// other algorithm, which only the user's own processes reach, and each of those can ask the service for the value.
type transfer struct {
	session dbus.ObjectPath
	block   cipher.Block
}

// open is the session of the connection, which is made for the first value.
func (s *busSession) open(ctx context.Context) (transfer, int32) {
	if s.opened != nil {
		return *s.opened, secretOK
	}
	opened, status := s.negotiate(ctx)
	if status != secretOK {
		return opened, status
	}
	bounded, cancel := s.limit(ctx)
	defer cancel()
	owner, err := s.serviceOwner(bounded)
	if status = statusOfReply(bounded, err); status != secretOK {
		return opened, status
	}
	s.opened, s.owner = &opened, owner
	return opened, secretOK
}

func (s *busSession) negotiate(ctx context.Context) (transfer, int32) {
	prime, ok := new(big.Int).SetString(oakleyGroup2, hexadecimal)
	private, err := rand.Int(rand.Reader, prime)
	if !ok || err != nil {
		return transfer{session: "", block: nil}, secretFailed
	}
	public := new(big.Int).Exp(big.NewInt(generator), private, prime)
	var output dbus.Variant
	var session dbus.ObjectPath
	status := s.call(ctx, secretBusPath, secretServiceName+".OpenSession",
		[]any{dhAlgorithm, dbus.MakeVariant(public.Bytes())}, &output, &session)
	if status == secretNotSupported {
		status = s.call(ctx, secretBusPath, secretServiceName+".OpenSession", []any{"plain", dbus.MakeVariant("")}, &output, &session)
		return transfer{session: session, block: nil}, status
	}
	if status != secretOK {
		return transfer{session: "", block: nil}, status
	}
	theirs, ok := output.Value().([]byte)
	server := new(big.Int).SetBytes(theirs)
	if !ok || server.Cmp(big.NewInt(1)) <= 0 || server.Cmp(prime) >= 0 {
		return transfer{session: "", block: nil}, secretFailed
	}
	// The shared secret has the length of the prime, with the zeros that lead it.
	shared := new(big.Int).Exp(server, private, prime).FillBytes(make([]byte, (prime.BitLen()+bitsPerByte-1)/bitsPerByte))
	defer clear(shared)
	key, err := hkdf.Key(sha256.New, shared, nil, "", aes.BlockSize)
	if err != nil {
		return transfer{session: "", block: nil}, secretFailed
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return transfer{session: "", block: nil}, secretFailed
	}
	return transfer{session: session, block: block}, secretOK
}

// seal is the value as the session carries it.
func (t transfer) seal(value []byte) sessionSecret {
	secret := sessionSecret{Session: t.session, Parameters: nil, Value: value, ContentType: "application/octet-stream"}
	if t.block == nil {
		return secret
	}
	padding := aes.BlockSize - len(value)%aes.BlockSize
	secret.Value = make([]byte, len(value)+padding)
	copy(secret.Value, value)
	for i := len(value); i < len(secret.Value); i++ {
		secret.Value[i] = byte(padding)
	}
	secret.Parameters = make([]byte, aes.BlockSize)
	_, _ = rand.Read(secret.Parameters) // Read never fails.
	cipher.NewCBCEncrypter(t.block, secret.Parameters).CryptBlocks(secret.Value, secret.Value)
	return secret
}

// unseal is the value that the session carried. It is decrypted where it is.
func (t transfer) unseal(secret sessionSecret) ([]byte, int32) {
	if t.block == nil {
		return secret.Value, secretOK
	}
	value := secret.Value
	if len(secret.Parameters) != aes.BlockSize || len(value) == 0 || len(value)%aes.BlockSize != 0 {
		return nil, secretFailed
	}
	cipher.NewCBCDecrypter(t.block, secret.Parameters).CryptBlocks(value, value)
	padding := int(value[len(value)-1])
	if padding == 0 || padding > aes.BlockSize ||
		!bytes.Equal(value[len(value)-padding:], bytes.Repeat(value[len(value)-1:], padding)) {
		clear(value)
		return nil, secretFailed
	}
	return value[:len(value)-padding], secretOK
}

func (s *busSession) secret(ctx context.Context, item string) ([]byte, int32) {
	session, status := s.open(ctx)
	if status != secretOK {
		return nil, status
	}
	var secret sessionSecret
	if status = s.call(ctx, dbus.ObjectPath(item), secretItemName+".GetSecret", []any{session.session}, &secret); status != secretOK {
		return nil, s.renew(status)
	}
	value, status := session.unseal(secret)
	// A value that cannot be decrypted says that the two sides do not have one session.
	return value, s.renew(status)
}

// renew drops the session after a call that used it failed with an error that says nothing more: a service may have closed it,
// and the next call opens another.
func (s *busSession) renew(status int32) int32 {
	if status == secretFailed {
		s.opened = nil
	}
	return status
}

func (s *busSession) create(
	ctx context.Context, keyring, label string, attributes map[string]string, secret []byte, replace, interactive bool,
) int32 {
	session, status := s.open(ctx)
	if status != secretOK {
		return status
	}
	properties := map[string]dbus.Variant{
		secretItemName + ".Label":      dbus.MakeVariant(label),
		secretItemName + ".Attributes": dbus.MakeVariant(attributes),
	}
	var item, prompt dbus.ObjectPath
	status = s.call(ctx, dbus.ObjectPath(keyring), secretCollectionName+".CreateItem",
		[]any{properties, session.seal(secret), replace}, &item, &prompt)
	if status != secretOK {
		return s.renew(status)
	}
	return s.prompt(ctx, prompt, interactive)
}

func (s *busSession) set(ctx context.Context, item string, secret []byte) int32 {
	session, status := s.open(ctx)
	if status != secretOK {
		return status
	}
	return s.renew(s.call(ctx, dbus.ObjectPath(item), secretItemName+".SetSecret", []any{session.seal(secret)}))
}

func (s *busSession) delete(ctx context.Context, item string, interactive bool) int32 {
	var prompt dbus.ObjectPath
	if status := s.call(ctx, dbus.ObjectPath(item), secretItemName+".Delete", nil, &prompt); status != secretOK {
		return status
	}
	return s.prompt(ctx, prompt, interactive)
}

// prompt raises the prompt that a call of the service answered with, and waits for the person for as long as the context lets it,
// and no longer than the application that raised it keeps the service's name. Its answer is taken from that application alone.
// A prompt that is given up on is dismissed, so that the next call does not put a second one beside it.
func (s *busSession) prompt(ctx context.Context, path dbus.ObjectPath, interactive bool) int32 {
	if path == noObject {
		return secretOK
	}
	if !interactive {
		return secretLocked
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
		return status
	}
	defer s.unmatch(ctx, changes)
	owner, err := s.serviceOwner(bounded)
	if status := statusOfReply(bounded, err); status != secretOK {
		return status
	}
	completed := []dbus.MatchOption{
		dbus.WithMatchSender(owner), dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(secretPromptName),
		dbus.WithMatchMember("Completed"),
	}
	if status := statusOfReply(bounded, s.conn.AddMatchSignalContext(bounded, completed...)); status != secretOK {
		return status
	}
	defer s.unmatch(ctx, completed)
	status := s.call(ctx, path, secretPromptName+".Prompt", []any{""})
	for status == secretOK {
		select {
		case signal, ok := <-signals:
			if !ok {
				return secretFailed
			}
			if answer, ended := endOfPrompt(signal, owner, path); ended {
				return answer
			}
		case <-ctx.Done():
			status = secretNoAnswer
		}
	}
	s.dismiss(ctx, owner, path)
	return status
}

// unmatch takes a signal match back from the connection, which outlives the call that asked for it.
func (s *busSession) unmatch(ctx context.Context, match []dbus.MatchOption) {
	bounded, cancel := s.limit(context.WithoutCancel(ctx))
	defer cancel()
	_ = s.conn.RemoveMatchSignalContext(bounded, match...)
}

// dismiss takes a prompt back. It is sent to the application that raised it, so that no other is started for it.
func (s *busSession) dismiss(ctx context.Context, owner string, path dbus.ObjectPath) {
	bounded, cancel := s.limit(context.WithoutCancel(ctx))
	defer cancel()
	s.conn.Object(owner, path).CallWithContext(bounded, secretPromptName+".Dismiss", 0)
}

// endOfPrompt says whether the signal ends the wait for the prompt, and how. The bus sends signals of its own on every
// connection, and any process may send one to this one: the sender, which the bus sets, is what tells them.
func endOfPrompt(signal *dbus.Signal, owner string, path dbus.ObjectPath) (int32, bool) {
	switch {
	case signal.Sender == busName && signal.Name == ownerChanged:
		gone := len(signal.Body) == 3 && signal.Body[0] == secretBusName && signal.Body[1] == owner
		return secretNoAnswer, gone
	case signal.Sender == owner && signal.Path == path && signal.Name == secretPromptCompleted && len(signal.Body) == 2:
		if dismissed, valid := signal.Body[0].(bool); !valid || dismissed {
			return secretDismissed, true
		}
		return secretOK, true
	default:
		return secretOK, false
	}
}
