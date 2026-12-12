//go:build server || ios || android || ((!darwin || !cgo) && !windows && !linux)

package keycustody

import "context"

// NewRegistryTokenStore refuses secrets on builds without a system keychain.
func NewRegistryTokenStore() RegistryTokenStore { return unavailableRegistryTokens{} }

type unavailableRegistryTokens struct{}

func (unavailableRegistryTokens) Available() bool                           { return false }
func (unavailableRegistryTokens) Get(context.Context, string) (string, error) { return "", ErrUnavailable }
func (unavailableRegistryTokens) Set(context.Context, string, string) error   { return ErrUnavailable }
func (unavailableRegistryTokens) Delete(context.Context, string) error        { return ErrUnavailable }
