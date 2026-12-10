package keycustody

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
)

const applyPolicyService = "dev.omniview.apply-policy.v1"

// MaxApplyPolicyItemBytes bounds data read from or stored in any Apply policy item.
const MaxApplyPolicyItemBytes = 16 << 10

// ApplyPolicyItems addresses only the host's dedicated Apply policy namespace.
// It cannot reach credential keys, accept a keychain path, or use file custody.
// The zero value is unavailable. All calls are noninteractive.
type ApplyPolicyItems struct{ keys *keychain }

func newApplyPolicyItems(api keychainAPI, shared gate) ApplyPolicyItems {
	return ApplyPolicyItems{keys: &keychain{
		api: api, gate: shared, service: applyPolicyService, label: "Omniview Apply policy",
	}}
}

func (p ApplyPolicyItems) item(account [sha256.Size]byte) keychainItem {
	return keychainItem{service: p.keys.service, account: hex.EncodeToString(account[:]), label: p.keys.label}
}

// Read returns one item's data, rejecting values larger than limit.
func (p ApplyPolicyItems) Read(ctx context.Context, account [sha256.Size]byte, limit int) ([]byte, error) {
	if p.keys == nil {
		return nil, ErrUnavailable
	}
	if limit <= 0 || limit > MaxApplyPolicyItemBytes {
		return nil, ErrDamaged
	}
	result, err := p.keys.call(ctx, func() outcome {
		data := make([]byte, limit)
		length, status := p.keys.api.read(p.item(account), data, false)
		return outcome{status: status, data: data, length: length}
	})
	if err != nil {
		return nil, err
	}
	if err := classify(operationOpen, result.status); err != nil {
		return nil, err
	}
	if result.length <= 0 || result.length > limit {
		return nil, ErrDamaged
	}
	return result.data[:result.length:result.length], nil
}

// Add publishes one item without overwriting an existing item. Once admitted to
// the native gate, finish the call before returning so cancellation cannot report
// failure while an enrollment is still being published.
func (p ApplyPolicyItems) Add(ctx context.Context, account [sha256.Size]byte, data []byte) error {
	if p.keys == nil {
		return ErrUnavailable
	}
	if len(data) == 0 || len(data) > MaxApplyPolicyItemBytes {
		return ErrDamaged
	}
	if err := p.keys.gate.enter(ctx); err != nil {
		return err
	}
	defer p.keys.gate.leave()
	return classify(operationCreate, p.keys.api.add(p.item(account), data, false))
}

// Remove deletes only the addressed policy item. An absent item is not an error.
func (p ApplyPolicyItems) Remove(ctx context.Context, account [sha256.Size]byte) error {
	if p.keys == nil {
		return ErrUnavailable
	}
	if err := p.keys.gate.enter(ctx); err != nil {
		return err
	}
	defer p.keys.gate.leave()
	return classify(operationDelete, p.keys.api.remove(p.item(account), false))
}
