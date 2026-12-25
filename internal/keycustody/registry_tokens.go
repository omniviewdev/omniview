package keycustody

import (
	"context"
	"errors"
)

const (
	// MaxRegistryTokenSize fits the Windows Credential Manager's generic item.
	MaxRegistryTokenSize = 2048
	registryService      = "dev.omniview.registry-token.v1"
	registryLabel        = "Omniview plugin registry token"
)

// RegistryTokenStore keeps bearer tokens directly in the system keychain.
// Accounts are opaque and bound to a configured registry by the caller.
type RegistryTokenStore interface {
	Available() bool
	Get(context.Context, string) (string, error)
	Set(context.Context, string, string) error
	Delete(context.Context, string) error
}

// registryTokens is the RegistryTokenStore over the keystore of a platform, with the gate and the rules of the custody.
type registryTokens struct {
	keychain
	adapter replaceableKeychain
}

func newRegistryTokens(store keystore, adapter replaceableKeychain) *registryTokens {
	return &registryTokens{
		keychain: keychain{keystore: store, api: adapter, gate: processGate, service: registryService, label: registryLabel},
		adapter:  adapter,
	}
}

func (*registryTokens) Available() bool { return true }

func (k *registryTokens) item(account string) keychainItem {
	return keychainItem{service: k.service, account: account, label: k.label}
}

func (k *registryTokens) Get(ctx context.Context, account string) (string, error) {
	item := k.item(account)
	result, err := k.call(ctx, func(ctx context.Context) outcome {
		// Looked at once the call is let in: a prompt may have been dismissed while it waited.
		interactive := PromptsAllowed(ctx)
		if since, person := ctx.Value(personKey{}).(uint64); person && since != k.gate.dismissed.Load() {
			interactive = false
		}
		buffer := make([]byte, MaxRegistryTokenSize)
		length, status := k.api.read(ctx, item, buffer, interactive)
		return outcome{status: status, data: buffer, length: length}
	})
	if err != nil {
		return "", err
	}
	defer result.wipe()
	if statusErr := k.classify(operationOpen, result.status); statusErr != nil {
		return "", statusErr
	}
	if result.length <= 0 || result.length > len(result.data) {
		return "", ErrDamaged
	}
	return string(result.data[:result.length]), nil
}

func (k *registryTokens) Set(ctx context.Context, account, token string) error {
	item := k.item(account)
	result, err := k.call(ctx, func(ctx context.Context) outcome {
		secret := []byte(token)
		defer clear(secret)
		return outcome{status: k.adapter.replace(ctx, item, secret, PromptsAllowed(ctx)), data: nil, length: 0}
	})
	if err != nil {
		return err
	}
	return k.classify(operationCreate, result.status)
}

func (k *registryTokens) Delete(ctx context.Context, account string) error {
	item := k.item(account)
	result, err := k.call(ctx, func(ctx context.Context) outcome {
		return outcome{status: k.api.remove(ctx, item, PromptsAllowed(ctx)), data: nil, length: 0}
	})
	if err != nil {
		return err
	}
	err = k.classify(operationDelete, result.status)
	// Nothing was found, and what could still hold the token is not to be looked in: the registry can be removed all the same.
	if errors.Is(err, errKeyringOtherLocked) || errors.Is(err, errNoDefaultKeyring) {
		return nil
	}
	return err
}

// Person is an action that a person has just started, as far as the reads of registry tokens go: the keyring of a Secret Service
// may ask them for it while it lasts. The zero Person is no one, which is what every read that the host starts by itself has.
type Person struct {
	// since is the count of dismissed prompts when the action began: a prompt that is dismissed after it is not raised again by
	// what is left of it.
	since  uint64
	acting bool
}

// ByAPerson is the action that begins now.
func ByAPerson() Person { return Person{since: processGate.dismissed.Load(), acting: true} }

type personKey struct{}

// Context is ctx, of the action. It is ctx itself for no one.
func (p Person) Context(ctx context.Context) context.Context {
	if !p.acting {
		return ctx
	}
	return context.WithValue(ctx, personKey{}, p.since)
}

// personsPrompter is a RegistryTokenStore that asks a person when their own action reads a token. The Secret Service's is: a
// keyring is commonly locked, or has not allowed the application yet. The keychain of macOS and Credential Manager are not asked
// for a read.
type personsPrompter interface{ PromptsForAPerson() }

// RegistryReadContext is the context under which the token of a registry is read from store: one under which nobody is asked,
// unless the store asks a person for their own action and ctx is of one.
func RegistryReadContext(ctx context.Context, store RegistryTokenStore) context.Context {
	if _, asks := store.(personsPrompter); asks {
		if _, person := ctx.Value(personKey{}).(uint64); person {
			return ctx
		}
	}
	return WithoutPrompts(ctx)
}
