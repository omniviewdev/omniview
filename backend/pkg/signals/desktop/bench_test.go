package desktop_test

import (
	"context"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// BenchmarkCachedQuery is the host's side of a window's round trip for a query that the hub answers from what it kept:
// decode, admit, read and encode. It leaves out the transport of Wails.
func BenchmarkCachedQuery(b *testing.B) {
	provider := hubtest.NewFake()
	provider.SetCatalog(fixtureCatalog())
	provider.OnQuery(answerQuery)
	h, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: provider}, Policy: hubtest.Policy(nil)})
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()
	windows := accesstest.NewWindows()
	service, err := desktop.New(desktop.Config{
		Hub: h, Windows: windows,
		Admit: func(
			ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference,
		) (context.Context, error) {
			return ctx, nil
		},
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
		Current: func(context.Context) error { return nil },
		Emit:    func(string, string) {},
		Retired: func(func(*invocation.Scope)) {},
	})
	if err != nil {
		b.Fatal(err)
	}
	ctx := windows.Authenticate(b.Context())
	request := queryOf(subjectOne, `"load"`, currentWindow)
	if _, err = service.Query(ctx, request); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		answer, queryErr := service.Query(ctx, request)
		if queryErr != nil || len(answer.Frames) != 1 {
			b.Fatal("no answer")
		}
	}
}
