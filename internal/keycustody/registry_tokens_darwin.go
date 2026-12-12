//go:build darwin && !ios && cgo && !server

package keycustody

import "context"

type macRegistryTokens struct {
	keychain
	adapter systemKeychain
}

// NewRegistryTokenStore uses the user's login keychain, not application state.
func NewRegistryTokenStore() RegistryTokenStore {
	var adapter systemKeychain
	return &macRegistryTokens{
		keychain: keychain{api: adapter, gate: processGate, service: registryService, label: registryLabel},
		adapter:  adapter,
	}
}

func (*macRegistryTokens) Available() bool { return true }

func (k *macRegistryTokens) Get(ctx context.Context, account string) (string, error) {
	item := keychainItem{service: k.service, account: account, label: k.label}
	result, err := k.call(ctx, func() outcome {
		buffer := make([]byte, MaxRegistryTokenSize)
		length, status := k.api.read(item, buffer, PromptsAllowed(ctx))
		return outcome{status: status, data: buffer, length: length}
	})
	if err != nil {
		return "", err
	}
	defer result.wipe()
	if statusErr := classify(operationOpen, result.status); statusErr != nil {
		return "", statusErr
	}
	if result.length <= 0 || result.length > len(result.data) {
		return "", ErrDamaged
	}
	return string(result.data[:result.length]), nil
}

func (k *macRegistryTokens) Set(ctx context.Context, account, token string) error {
	item := keychainItem{service: k.service, account: account, label: k.label}
	result, err := k.call(ctx, func() outcome {
		secret := []byte(token)
		defer clear(secret)
		return outcome{status: k.adapter.write(item, secret, PromptsAllowed(ctx), true), data: nil, length: 0}
	})
	if err != nil {
		return err
	}
	return classify(operationCreate, result.status)
}

func (k *macRegistryTokens) Delete(ctx context.Context, account string) error {
	item := keychainItem{service: k.service, account: account, label: k.label}
	result, err := k.call(ctx, func() outcome {
		return outcome{status: k.api.remove(item, PromptsAllowed(ctx)), data: nil, length: 0}
	})
	if err != nil {
		return err
	}
	return classify(operationDelete, result.status)
}
