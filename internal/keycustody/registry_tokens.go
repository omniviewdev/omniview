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
	result, err := k.call(ctx, func() outcome {
		buffer := make([]byte, MaxRegistryTokenSize)
		length, status := k.api.read(ctx, item, buffer, PromptsAllowed(ctx))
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
	result, err := k.call(ctx, func() outcome {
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
	result, err := k.call(ctx, func() outcome {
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
