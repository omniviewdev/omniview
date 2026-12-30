package signals

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type refusing map[access.Key]bool

func (r refusing) Permits(_ invocation.Principal, key access.Key) bool { return !r[key] }

// A removal is saved before it retires what it takes away, so an answer that is asked for in between is held to the
// bindings and the rules themselves and not to the retirement alone.
func TestAPreviewOfAnotherPluginIsAskedAgainWhatLetItIn(t *testing.T) {
	saved, err := NewSaved(noDocuments{})
	require.NoError(t, err)
	subject, provider := access.Key{Plugin: "alpha", Connection: "c1"}, access.Key{Plugin: "beta", Connection: "b1"}
	binding := Binding{Subject: subject, Provider: provider, Datasource: "ds-1", Values: []BindingValue{{Name: "cluster", Value: "east"}}}
	bind := func(b Binding) {
		require.NoError(t, saved.add(saved.fence(), b, func() error { return nil }))
	}
	bind(binding)
	rules := refusing{}
	h := &Hub{bindings: saved, policy: rules}
	cross := &crossPreview{key: subject, datasource: "ds-1", values: binding.Values}
	ask := func() error { return h.stillShared(invocation.Principal{}, provider, cross) }
	require.NoError(t, ask())

	rules[subject] = true
	require.Equal(t, ClassDenied, ClassOf(ask()), "the subject's permission")
	delete(rules, subject)

	_, err = saved.remove(binding)
	require.NoError(t, err)
	require.Equal(t, ClassUnavailable, ClassOf(ask()), "the binding")

	other := binding
	other.Values = []BindingValue{{Name: "cluster", Value: "west"}}
	bind(other)
	require.Equal(t, ClassUnavailable, ClassOf(ask()), "the values that filled the recipe")
}
