// Package lanes has the shapes in which a new lane could reach a plugin past the gate. The lane test holds that it reports each, and neither Good nor what is behind it.
package lanes

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/exec"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	execsdk "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

type (
	hostWriter interface {
		Mutate(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error)
	}
	wider interface{ resourcev2.Mutator }
	// hostSaver writes under the name of a method that another type only reads by.
	hostSaver interface {
		Update(ctx context.Context, request resourcev2.MutationRequest) error
	}
	patchWriter struct{ to resourcev2.Mutator }
)

func (w patchWriter) Mutate(ctx context.Context, r resourcev2.MutationRequest) (resourcev2.Record, error) {
	return w.to.Mutate(ctx, r)
}

func Interface(ctx context.Context, m resourcev2.Mutator, r resourcev2.MutationRequest) {
	_, _ = m.Mutate(ctx, r)
}

func Value(ctx context.Context, m resourcev2.Mutator, r resourcev2.MutationRequest) {
	send := m.Mutate
	_, _ = send(ctx, r)
}

func Embedded(ctx context.Context, m wider, r resourcev2.MutationRequest) { _, _ = m.Mutate(ctx, r) }

func HostInterface(ctx context.Context, m hostWriter, r resourcev2.MutationRequest) {
	_, _ = m.Mutate(ctx, r)
}

func Expression(ctx context.Context, m resourcev2.Mutator, r resourcev2.MutationRequest) {
	_, _ = resourcev2.Mutator.Mutate(m, ctx, r)
}

func NamedLikeARead(ctx context.Context, s hostSaver, r resourcev2.MutationRequest) {
	_ = s.Update(ctx, r)
}

func Wrapper(ctx context.Context, m resourcev2.Mutator, r resourcev2.MutationRequest) {
	_, _ = patchWriter{m}.Mutate(ctx, r)
}

func Adapter(c *sdktypes.PluginContext, p execsdk.Provider, o execsdk.SessionOptions) {
	_, _ = exec.NewAdapterV1(p).CreateSession(c, o)
}

func Twice(ctx context.Context, pass writegate.Pass, m resourcev2.Mutator, r resourcev2.MutationRequest) error {
	if err := pass.Take("owner", "connection"); err != nil {
		return err
	}
	_, _ = m.Mutate(ctx, r)
	_, err := m.Mutate(ctx, r)
	return err
}

func Loop(ctx context.Context, pass writegate.Pass, m resourcev2.Mutator, r resourcev2.MutationRequest) error {
	if err := pass.Take("owner", "connection"); err != nil {
		return err
	}
	for range 2 {
		_, _ = m.Mutate(ctx, r)
	}
	return nil
}

func Jump(ctx context.Context, pass writegate.Pass, m resourcev2.Mutator, r resourcev2.MutationRequest) error {
	if err := pass.Take("owner", "connection"); err != nil {
		return err
	}
again:
	if _, err := m.Mutate(ctx, r); err != nil {
		goto again
	}
	return nil
}

// Break leaves the loop on one of its ways, and sends once more after it.
func Break(ctx context.Context, pass writegate.Pass, m resourcev2.Mutator, r resourcev2.MutationRequest) error {
	if err := pass.Take("owner", "connection"); err != nil {
		return err
	}
	switch {
	case r.DryRun:
		if _, err := m.Mutate(ctx, r); err != nil {
			break
		}
		return nil
	}
	_, err := m.Mutate(ctx, r)
	return err
}

func Literal(ctx context.Context, pass writegate.Pass, m resourcev2.Mutator, r resourcev2.MutationRequest) (func(), error) {
	if err := pass.Take("owner", "connection"); err != nil {
		return nil, err
	}
	return func() { _, _ = m.Mutate(ctx, r) }, nil
}

func ValueAfterPass(ctx context.Context, pass writegate.Pass, m resourcev2.Mutator, r resourcev2.MutationRequest) error {
	if err := pass.Take("owner", "connection"); err != nil {
		return err
	}
	send := m.Mutate
	_, _ = send(ctx, r)
	_, err := send(ctx, r)
	return err
}

func NoTake(ctx context.Context, _ writegate.Pass, m resourcev2.Mutator, r resourcev2.MutationRequest) {
	_, _ = m.Mutate(ctx, r)
}

func Good(ctx context.Context, pass writegate.Pass, m resourcev2.Mutator, r resourcev2.MutationRequest) error {
	if err := pass.Take("owner", "connection"); err != nil {
		return err
	}
	_, err := m.Mutate(ctx, r)
	return err
}

// BehindTwice hands two writes on for the one that it was asked for.
func BehindTwice(ctx context.Context, m resourcev2.Mutator, r resourcev2.MutationRequest) (resourcev2.Record, error) {
	if _, err := m.Mutate(ctx, r); err != nil {
		return resourcev2.Record{}, err
	}
	return m.Mutate(ctx, r)
}

func BehindLoop(ctx context.Context, m resourcev2.Mutator, r resourcev2.MutationRequest) {
	for range 2 {
		_, _ = m.Mutate(ctx, r)
	}
}

// BehindBranches hands one write on, whichever way it takes.
func BehindBranches(ctx context.Context, m resourcev2.Mutator, r resourcev2.MutationRequest) (resourcev2.Record, error) {
	if r.DryRun {
		return patchWriter{m}.Mutate(ctx, r)
	}
	switch r.Operation {
	case "update":
		return m.Mutate(ctx, r)
	default:
		_, err := m.Mutate(ctx, r)
		return resourcev2.Record{}, err
	}
}
