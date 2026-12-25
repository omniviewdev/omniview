//go:build !server && !android

package keycustody

import (
	"context"
	"errors"
	"os"
	"strings"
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
	custody, err := newKeystoreCustody(secretKeystore, newSecretService(replyLimit), marker, processGate)
	if err != nil {
		return Unavailable{}
	}
	return custody
}

type linuxRegistryTokens struct{ *registryTokens }

// NewRegistryTokenStore uses the user's Secret Service over the session bus.
func NewRegistryTokenStore() RegistryTokenStore {
	return linuxRegistryTokens{newRegistryTokens(secretKeystore, newSecretService(replyLimit))}
}

func (linuxRegistryTokens) Available() bool { return os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" }

// limiter bounds the wait for one reply under the caller's context.
type limiter func(context.Context) (context.Context, context.CancelFunc)

func replyLimit(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, secretReplyLimit)
}

func newSecretService(limit limiter) secretService {
	return secretService{dial: func(ctx context.Context) (secretSession, int32) { return dialSessionBus(ctx, limit) }}
}

// busSession is a secretSession over a connection of its own to the session bus.
type busSession struct {
	conn  *dbus.Conn
	limit limiter
}

// dialSessionBus connects to the session bus of the environment, or of /run/user. It never starts one: a bus that dbus-launch
// makes has no keyring in it that the user knows of.
func dialSessionBus(ctx context.Context, limit limiter) (secretSession, int32) {
	conn, err := dbus.SessionBusPrivateNoAutoStartup(dbus.WithContext(ctx))
	if err != nil {
		return nil, secretNoBus
	}
	bounded, cancel := limit(ctx)
	defer cancel()
	stop := context.AfterFunc(bounded, func() { _ = conn.Close() })
	defer stop()
	if err = conn.Auth(nil); err == nil {
		err = conn.Hello()
	}
	if err != nil {
		_ = conn.Close()
		if bounded.Err() != nil {
			return nil, secretNoAnswer
		}
		return nil, secretNoBus
	}
	return &busSession{conn: conn, limit: limit}, secretOK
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

// open starts a session of the "plain" algorithm: the secret crosses the session bus, which only the user's own processes reach,
// and each of those can ask the service for it.
func (s *busSession) open(ctx context.Context) (dbus.ObjectPath, int32) {
	var output dbus.Variant
	var session dbus.ObjectPath
	status := s.call(ctx, secretBusPath, secretServiceName+".OpenSession", []any{"plain", dbus.MakeVariant("")}, &output, &session)
	return session, status
}

func (s *busSession) secret(ctx context.Context, item string) ([]byte, int32) {
	session, status := s.open(ctx)
	if status != secretOK {
		return nil, status
	}
	var secret sessionSecret
	status = s.call(ctx, dbus.ObjectPath(item), secretItemName+".GetSecret", []any{session}, &secret)
	return secret.Value, status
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
	value := sessionSecret{Session: session, Parameters: nil, Value: secret, ContentType: "application/octet-stream"}
	var item, prompt dbus.ObjectPath
	status = s.call(ctx, dbus.ObjectPath(keyring), secretCollectionName+".CreateItem", []any{properties, value, replace}, &item, &prompt)
	if status != secretOK {
		return status
	}
	return s.prompt(ctx, prompt, interactive)
}

func (s *busSession) delete(ctx context.Context, item string, interactive bool) int32 {
	var prompt dbus.ObjectPath
	if status := s.call(ctx, dbus.ObjectPath(item), secretItemName+".Delete", nil, &prompt); status != secretOK {
		return status
	}
	return s.prompt(ctx, prompt, interactive)
}

// prompt raises the prompt that a call of the service answered with, and waits for the person for as long as the context lets it.
// The connection, which is closed after the call, takes the signal match and an unanswered prompt with it.
func (s *busSession) prompt(ctx context.Context, path dbus.ObjectPath, interactive bool) int32 {
	if path == noObject {
		return secretOK
	}
	if !interactive {
		return secretLocked
	}
	signals := make(chan *dbus.Signal, signalBuffer)
	s.conn.Signal(signals)
	defer s.conn.RemoveSignal(signals)
	bounded, cancel := s.limit(ctx)
	defer cancel()
	if err := s.conn.AddMatchSignalContext(bounded, dbus.WithMatchSender(secretBusName), dbus.WithMatchObjectPath(path),
		dbus.WithMatchInterface(secretPromptName), dbus.WithMatchMember("Completed")); err != nil {
		return statusOfReply(bounded, err)
	}
	if status := s.call(ctx, path, secretPromptName+".Prompt", []any{""}); status != secretOK {
		return status
	}
	for {
		select {
		case signal, ok := <-signals:
			if !ok {
				return secretFailed
			}
			// The bus sends signals of its own on every connection.
			if signal.Path != path || signal.Name != secretPromptCompleted || len(signal.Body) != 2 {
				continue
			}
			if dismissed, valid := signal.Body[0].(bool); !valid || dismissed {
				return secretDismissed
			}
			return secretOK
		case <-ctx.Done():
			return secretNoAnswer
		}
	}
}
