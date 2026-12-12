//go:build !server && !android

package keycustody

import (
	"context"
	"os"

	"github.com/godbus/dbus/v5"
)

const (
	secretBus        = "org.freedesktop.secrets"
	secretService    = "org.freedesktop.Secret.Service"
	secretCollection = "org.freedesktop.Secret.Collection"
	secretItem       = "org.freedesktop.Secret.Item"
	secretPrompt     = "org.freedesktop.Secret.Prompt"
)

type linuxRegistryTokens struct{}

type registrySecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

// NewRegistryTokenStore uses the user's Secret Service over the session bus.
func NewRegistryTokenStore() RegistryTokenStore { return linuxRegistryTokens{} }

func (linuxRegistryTokens) Available() bool { return os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" }

func registrySecretService(conn *dbus.Conn) dbus.BusObject {
	return conn.Object(secretBus, "/org/freedesktop/secrets")
}

func registrySecretSession(ctx context.Context, conn *dbus.Conn) (dbus.ObjectPath, error) {
	var output dbus.Variant
	var session dbus.ObjectPath
	err := registrySecretService(conn).CallWithContext(ctx, secretService+".OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&output, &session)
	return session, linuxRegistryError(ctx, err)
}

func registrySecretAttrs(account string) map[string]string {
	return map[string]string{"application": registryTokenService, "account": account}
}

func registrySecretSearch(ctx context.Context, conn *dbus.Conn, account string) (unlocked, locked []dbus.ObjectPath, err error) {
	err = registrySecretService(conn).CallWithContext(ctx, secretService+".SearchItems", 0, registrySecretAttrs(account)).Store(&unlocked, &locked)
	return unlocked, locked, linuxRegistryError(ctx, err)
}

func (linuxRegistryTokens) Get(ctx context.Context, account string) (string, error) {
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return "", linuxRegistryError(ctx, err)
	}
	defer conn.Close()
	unlocked, locked, err := registrySecretSearch(ctx, conn, account)
	if err != nil {
		return "", err
	}
	if len(unlocked) == 0 {
		if len(locked) != 0 {
			return "", ErrLocked
		}
		return "", ErrNoKey
	}
	session, err := registrySecretSession(ctx, conn)
	if err != nil {
		return "", err
	}
	var secret registrySecret
	if err := conn.Object(secretBus, unlocked[0]).CallWithContext(ctx, secretItem+".GetSecret", 0, session).Store(&secret); err != nil {
		return "", linuxRegistryError(ctx, err)
	}
	defer clear(secret.Value)
	if len(secret.Value) == 0 || len(secret.Value) > MaxRegistryTokenSize {
		return "", ErrDamaged
	}
	return string(secret.Value), nil
}

func (linuxRegistryTokens) Set(ctx context.Context, account, token string) error {
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return linuxRegistryError(ctx, err)
	}
	defer conn.Close()
	var collection dbus.ObjectPath
	if err := registrySecretService(conn).CallWithContext(ctx, secretService+".ReadAlias", 0, "default").Store(&collection); err != nil || collection == "/" {
		return ErrUnavailable
	}
	if err := registrySecretUnlock(ctx, conn, []dbus.ObjectPath{collection}); err != nil {
		return err
	}
	session, err := registrySecretSession(ctx, conn)
	if err != nil {
		return err
	}
	secret := registrySecret{Session: session, Value: []byte(token), ContentType: "text/plain"}
	defer clear(secret.Value)
	properties := map[string]dbus.Variant{
		secretItem + ".Label":      dbus.MakeVariant(registryTokenLabel),
		secretItem + ".Attributes": dbus.MakeVariant(registrySecretAttrs(account)),
	}
	var item, prompt dbus.ObjectPath
	if err := conn.Object(secretBus, collection).CallWithContext(ctx, secretCollection+".CreateItem", 0, properties, secret, true).Store(&item, &prompt); err != nil {
		return linuxRegistryError(ctx, err)
	}
	return registrySecretPrompt(ctx, conn, prompt)
}

func (linuxRegistryTokens) Delete(ctx context.Context, account string) error {
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return linuxRegistryError(ctx, err)
	}
	defer conn.Close()
	unlocked, locked, err := registrySecretSearch(ctx, conn, account)
	if err != nil {
		return err
	}
	if len(locked) != 0 {
		if err := registrySecretUnlock(ctx, conn, locked); err != nil {
			return err
		}
	}
	for _, item := range append(unlocked, locked...) {
		var prompt dbus.ObjectPath
		if err := conn.Object(secretBus, item).CallWithContext(ctx, secretItem+".Delete", 0).Store(&prompt); err != nil {
			return linuxRegistryError(ctx, err)
		}
		if err := registrySecretPrompt(ctx, conn, prompt); err != nil {
			return err
		}
	}
	return nil
}

func registrySecretUnlock(ctx context.Context, conn *dbus.Conn, items []dbus.ObjectPath) error {
	var unlocked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := registrySecretService(conn).CallWithContext(ctx, secretService+".Unlock", 0, items).Store(&unlocked, &prompt); err != nil {
		return linuxRegistryError(ctx, err)
	}
	return registrySecretPrompt(ctx, conn, prompt)
}

func registrySecretPrompt(ctx context.Context, conn *dbus.Conn, prompt dbus.ObjectPath) error {
	if prompt == "/" {
		return nil
	}
	if !PromptsAllowed(ctx) {
		return ErrLocked
	}
	signals := make(chan *dbus.Signal, 1)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchSender(secretBus), dbus.WithMatchObjectPath(prompt),
		dbus.WithMatchInterface(secretPrompt), dbus.WithMatchMember("Completed")); err != nil {
		return linuxRegistryError(ctx, err)
	}
	// The private bus connection drops the signal match when it closes.
	if err := conn.Object(secretBus, prompt).CallWithContext(ctx, secretPrompt+".Prompt", 0, "").Err; err != nil {
		return linuxRegistryError(ctx, err)
	}
	select {
	case signal, ok := <-signals:
		if !ok || len(signal.Body) != 2 {
			return ErrUnavailable
		}
		if dismissed, valid := signal.Body[0].(bool); !valid || dismissed {
			return ErrLocked
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func linuxRegistryError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if busErr, ok := err.(dbus.Error); ok && busErr.Name == "org.freedesktop.Secret.Error.IsLocked" {
		return ErrLocked
	}
	return ErrUnavailable
}
