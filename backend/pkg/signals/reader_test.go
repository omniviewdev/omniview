package signals_test

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func readRows(kind signals.Kind) (hub.ReadRequest, signals.Catalog) {
	catalog := catalogOf(hubtest.Alpha, "rows")
	catalog.Descriptors[0].Kind = kind
	catalog.Descriptors[0].Unit = ""
	q := current("a", "rows")
	q.Window = rowsAsk(q.Subjects...).Request.Window
	return hub.ReadRequest{QueryRequest: q}, catalog
}

func mustRead(t *testing.T, h *hub.Hub, who invocation.Principal, request hub.ReadRequest) hub.ReadAnswer {
	t.Helper()
	out, err := h.Read(t.Context(), who, request)
	require.NoError(t, err)
	require.NoError(t, respond(out.Frames...).Validate())
	return out
}

func TestReadCursorBindsExactPrincipalAndRequestAndExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		request, catalog := readRows(signals.KindLogs)
		f := hubtest.NewFake()
		f.SetCatalog(catalog)
		owner := route(hubtest.Alpha, connection)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: f}, Policy: hubtest.Policy(nil, owner)})
		line := logsOf(t, request.Subjects[0], 10, []byte("visible"))
		const private = "provider continuation: not for display"
		f.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			response := respond(line)
			if q.Window.Rows.Cursor == "" {
				response.NextCursor = private
			}
			return response, nil
		})
		agent := invocation.ForAgent("session").Principal()
		first := mustRead(t, h, agent, request)
		expires := time.Now().Add(hub.CursorTTL)
		require.NotEmpty(t, first.NextCursor)
		require.NotContains(t, first.NextCursor, private)
		require.Equal(t, signals.Cut(signals.CauseRows), first.Frames[0].Meta.Truncated)
		require.NotEqual(t, first.NextCursor, mustRead(t, h, agent, request).NextCursor)
		request.Cursor = first.NextCursor
		refused := func(who invocation.Principal, q hub.ReadRequest) {
			t.Helper()
			out, err := h.Read(t.Context(), who, q)
			require.ErrorIs(t, err, hub.NewError(hub.ClassInvalid))
			require.Equal(t, hub.NewError(hub.ClassInvalid).Error(), err.Error())
			require.Empty(t, out)
		}
		refused(invocation.ForAgent(agent.Session()).Principal(), request)
		refused(host(), request)
		for _, change := range []func(*hub.ReadRequest){
			func(q *hub.ReadRequest) { q.Subjects = pods("b") },
			func(q *hub.ReadRequest) { q.Subjects[0].Subject.Reference.Incarnation = new("other") },
			func(q *hub.ReadRequest) { q.Signals = []string{"other"} },
			func(q *hub.ReadRequest) { q.Window.Rows.Order = signals.OrderOldestFirst },
			func(q *hub.ReadRequest) { q.Window.Rows.Since = 1 },
			func(q *hub.ReadRequest) { q.Window.Rows.Until = 20 },
			func(q *hub.ReadRequest) { q.Window.Rows.Limit++ },
			func(q *hub.ReadRequest) { q.MaxBytes = hub.ReadBytes },
			func(q *hub.ReadRequest) { q.MaxRows = hub.ReadRows },
			func(q *hub.ReadRequest) { q.Cursor = private },
			func(q *hub.ReadRequest) { q.Cursor += "\n" },
			func(q *hub.ReadRequest) { q.Cursor = q.Cursor[1:] },
			func(q *hub.ReadRequest) { q.Cursor = strings.Repeat("a", 2*signals.MaxCursorBytes) },
			func(q *hub.ReadRequest) { q.Window.Rows.Cursor = private },
		} {
			copyRequest, _ := readRows(signals.KindLogs)
			copyRequest.Cursor = first.NextCursor
			change(&copyRequest)
			refused(agent, copyRequest)
		}
		require.Len(t, f.Queries(), 2)
		advance(hub.CatalogTTL)
		second := mustRead(t, h, agent, request)
		require.Empty(t, second.NextCursor)
		require.Equal(t, private, f.Queries()[2].Window.Rows.Cursor)
		require.Empty(t, request.Window.Rows.Cursor)
		advance(time.Until(expires))
		refused(agent, request)
		require.Len(t, f.Queries(), 3)
	})
}

func TestReadCursorCannotCrossRetireOrEpoch(t *testing.T) {
	for _, change := range []string{"retire", "epoch", "source"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q, catalog := readRows(signals.KindLogs)
				h, fake := setup(t)
				fake.SetCatalog(catalog)
				line := logsOf(t, q.Subjects[0], 1, []byte("page"))
				fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
					return signals.QueryResponse{Frames: []signals.Frame{line}, NextCursor: "private"}, nil
				})
				who := host()
				q.Cursor = mustRead(t, h, who, q).NextCursor
				switch change {
				case "retire":
					h.Retire(hubtest.Alpha, connection)
				case "epoch":
					catalog.Epoch = "new"
				case "source":
					catalog.Descriptors[0].Source.ProviderID = "different"
				}
				fake.SetCatalog(catalog)
				advance(hub.CatalogTTL)
				_, err := h.Read(t.Context(), who, q)
				require.ErrorIs(t, err, hub.NewError(hub.ClassInvalid))
				require.Len(t, fake.Queries(), 1)
			})
		})
	}
}

// selecting is a read of the rows of a logs signal that selects them.
func selecting(selection *signals.Selection) (hub.ReadRequest, signals.Catalog) {
	request, catalog := readRows(signals.KindLogs)
	catalog.Descriptors[0].SelectsRows = true
	request.Window.Rows.Selection = selection
	return request, catalog
}

func TestASelectionOfRowsIsSharedAndKeptByItsContent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, catalog := selecting(&signals.Selection{Include: []string{"a"}})
		same, _ := selecting(&signals.Selection{Include: []string{"a"}})
		other, _ := selecting(&signals.Selection{Include: []string{"b"}})
		none, _ := selecting(&signals.Selection{})
		h, fake := setup(t)
		fake.SetCatalog(catalog)
		mustRead(t, h, host(), none) // The catalog is read, so that the reads below wait at their query.
		release := fake.Hold()
		var replies []<-chan error
		for _, request := range []hub.ReadRequest{first, same, other, none} {
			reply := make(chan error, 1)
			replies = append(replies, reply)
			go func() {
				_, err := h.Read(t.Context(), host(), request)
				reply <- err
			}()
		}
		synctest.Wait()
		first.Window.Rows.Selection.Include[0] = "changed by its caller"
		release()
		for _, reply := range replies {
			require.NoError(t, <-reply)
		}
		asked := make([]signals.Selection, 0, len(replies))
		for _, query := range fake.Queries()[1:] {
			asked = append(asked, *query.Window.Rows.Selection)
		}
		require.ElementsMatch(t, []signals.Selection{{Include: []string{"a"}}, {Include: []string{"b"}}, {}}, asked)
	})
}

func TestACursorIsOfTheSelectionItWasMadeWith(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		request, catalog := selecting(&signals.Selection{Include: []string{"a"}})
		h, fake := setup(t)
		fake.SetCatalog(catalog)
		line := logsOf(t, request.Subjects[0], 1, []byte("page"))
		fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return signals.QueryResponse{Frames: []signals.Frame{line}, NextCursor: "private"}, nil
		})
		who := host()
		request.Cursor = mustRead(t, h, who, request).NextCursor
		mustRead(t, h, who, request)
		for _, selection := range []*signals.Selection{nil, {}, {Include: []string{"b"}}} {
			request.Window.Rows.Selection = selection
			_, err := h.Read(t.Context(), who, request)
			require.ErrorIs(t, err, hub.NewError(hub.ClassInvalid))
		}
		require.Len(t, fake.Queries(), 2)
	})
}

func TestASelectionIsUnsupportedForASignalThatDoesNotSayItSelectsRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		request, catalog := selecting(&signals.Selection{Include: []string{"a"}})
		catalog.Descriptors[0].SelectsRows = false
		h, fake := setup(t)
		fake.SetCatalog(catalog)
		out, err := h.Read(t.Context(), host(), request)
		require.NoError(t, err)
		require.Len(t, out.NoData, 1)
		require.Equal(t, signals.StatusUnsupported, out.Frames[0].Meta.Status)
		require.Empty(t, fake.Queries())
	})
}

func TestReadDeniedBeforeCursorAndNeverReturnsProviderDiagnostics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, catalog := readRows(signals.KindLogs)
		h, fake := setup(t)
		fake.SetCatalog(catalog)
		q.Cursor = "private"
		_, err := h.Read(t.Context(), invocation.ForAgent("no-policy").Principal(), q)
		require.ErrorIs(t, err, hub.NewError(hub.ClassDenied))
		require.Empty(t, fake.Calls())
		q.Cursor = ""
		fake.FailQuery(errors.New("private"))
		answer := mustRead(t, h, host(), q)
		require.Equal(t, signals.StatusFailed, answer.Frames[0].Meta.Status)
		require.NotContains(t, answer.Frames[0].Meta.Message, "private")
		fake.FailQuery(nil)
		unasked := logsOf(t, pods("other")[0], 1, []byte("private"))
		fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return signals.QueryResponse{Frames: []signals.Frame{unasked}, NextCursor: "private"}, nil
		})
		refused := mustRead(t, h, host(), q)
		requireNoData(t, refused.Frames[0], signals.KindLogs)
		require.Empty(t, refused.NextCursor)
		require.NotContains(t, refused.Frames[0].Meta.Message, "private")
	})
}

func TestReadSummaryCountsNullsAndKeepsNoDataIndexes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := ranges(t, "cpu", "memory")
		request := hub.ReadRequest{QueryRequest: history(1, 4, "cpu", "unknown", "memory"), Mode: hub.ReadSummary}
		got := mustRead(t, h, host(), request)
		require.Len(t, got.Frames, 1)
		require.Equal(t, signals.StatusUnsupported, got.Frames[0].Meta.Status)
		require.Equal(t, []hub.NoData{{Subject: 0, Signal: 1, Frame: 0}}, got.NoData)
		require.Len(t, got.Summaries, 2)
		for i, s := range got.Summaries {
			require.Equal(t, []string{"cpu", "memory"}[i], s.Signal)
			require.Equal(t, 4, s.Rows)
			require.Equal(t, 1, s.Gaps)
			require.InDelta(t, 1, s.Min, 0)
			require.InDelta(t, 9, s.Max, 0)
			require.InDelta(t, 14.0/3.0, s.Mean, 1e-10)
			require.InDelta(t, 9, s.Last, 0)
			require.Equal(t, 3*tick, s.LastAt)
		}
		request.MaxBytes = got.Frames[0].Size() + got.Summaries[0].Size()
		limited := mustRead(t, h, host(), request)
		require.Len(t, limited.Summaries, 1)
		require.Equal(t, signals.Cut(signals.CauseBytes), limited.Summaries[0].Meta.Truncated)
		require.Equal(t, limited.Truncated, limited.Frames[0].Meta.Truncated)
		allGaps := mustRead(t, h, host(), hub.ReadRequest{QueryRequest: history(4, 4), Mode: hub.ReadSummary})
		require.Equal(t, 1, allGaps.Summaries[0].Gaps)
		require.Zero(t, allGaps.Summaries[0].LastAt)
	})
}

func TestReadByteCapRemovesUnreturnedSubjectsFromPackedValues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := setup(t, "cpu")
		q := current("a", "cpu")
		one := mustQuery(t, h, q).Frames[0]
		q.Subjects = pods("a", "b")
		page := mustRead(t, h, host(), hub.ReadRequest{QueryRequest: q, MaxBytes: one.Size()})
		require.Len(t, page.Frames, 1)
		require.Equal(t, one.Size(), page.Frames[0].Size())
		require.Equal(t, one.Meta.Subjects, page.Frames[0].Meta.Subjects)
		require.Equal(t, signals.Cut(signals.CauseBytes), page.Frames[0].Meta.Truncated)
	})
}

func TestReadRechecksPermissionBeforeHandingOutAPageAndCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, catalog := readRows(signals.KindLogs)
		policy, fake := new(countPolicy), hubtest.NewFake()
		policy.left.Store(1)
		fake.SetCatalog(catalog)
		line := logsOf(t, q.Subjects[0], 10, []byte("sensitive"))
		fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return signals.QueryResponse{Frames: []signals.Frame{line}, NextCursor: "private"}, nil
		})
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}, Policy: policy})
		answer, err := h.Read(t.Context(), host(), q)
		require.ErrorIs(t, err, hub.NewError(hub.ClassDenied))
		require.Empty(t, answer)
		require.Len(t, fake.Queries(), 1)
	})
}

func TestReadByteLimitUsesExactFrameSizeAndKeepsTheCacheWhole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, "cpu")
		request := hub.ReadRequest{QueryRequest: history(0, 2)}
		builder := signals.NewSeries(signals.SeriesSpec{Source: hubtest.Source(hubtest.Alpha), Signal: "cpu"})
		_, err := builder.AddSubject(hubtest.Alpha, request.Subjects[0].Subject)
		require.NoError(t, err)
		builder.Point(0, math.MaxFloat64)
		builder.Point(tick, -math.MaxFloat64)
		builder.Gap(2 * tick)
		frame, err := builder.Frame()
		require.NoError(t, err)
		frame.Meta.Truncated = signals.Cut(signals.CauseBudget)
		f.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) { return respond(frame), nil })
		request.MaxBytes = frame.Size() - 1
		one := mustRead(t, h, host(), request)
		require.Equal(t, 2, one.Frames[0].Rows)
		require.LessOrEqual(t, one.Frames[0].Size(), request.MaxBytes)
		require.Equal(t, signals.Cut(signals.CauseBudget, signals.CauseBytes), one.Frames[0].Meta.Truncated)
		request.MaxBytes++
		full := mustRead(t, h, host(), request)
		require.Equal(t, frame, full.Frames[0])
		request.Mode = hub.ReadSummary
		request.MaxBytes = 0
		summary := mustRead(t, h, host(), request).Summaries[0]
		require.InDelta(t, 0, summary.Mean, 0)
		require.Equal(t, tick, summary.LastAt)
		for _, size := range []int{1, hub.ReadBytes + 1} {
			request.MaxBytes = size
			_, err = h.Read(t.Context(), host(), request)
			require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		}
		require.Len(t, f.Queries(), 1)
	})
}

func logPage(t *testing.T, times ...int64) signals.Frame {
	t.Helper()
	builder := signals.NewLogs(signals.LogsSpec{Source: hubtest.Source(hubtest.Alpha), Rows: len(times)})
	n, err := builder.AddSubject(hubtest.Alpha, pods("a")[0].Subject)
	require.NoError(t, err)
	source, err := builder.AddSource("log-1", n, true)
	require.NoError(t, err)
	for i, at := range times {
		line := signals.Line{Time: at, Source: source, Body: []byte(strconv.Itoa(i)), Replay: i%2 == 0}
		if i%2 == 1 {
			line.Severity = severity.Warning
		}
		builder.Line(line)
	}
	frame, err := builder.Frame()
	require.NoError(t, err)
	return frame
}

func TestReadNewestLogsAcrossSourcesThenCutsOldestForBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, catalog := readRows(signals.KindLogs)
		h, fake := setup(t)
		fake.SetCatalog(catalog)
		first, second := logPage(t, 3, 9, 5, 7), logPage(t, 6, 8, 7)
		first.Meta.Truncated = signals.Cut(signals.CauseUTF8)
		fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return respond(first, second), nil
		})
		q.MaxRows = 3
		page := mustRead(t, h, host(), q)
		require.Len(t, page.Frames, 2)
		require.Equal(t, []int64{9, 7}, page.Frames[0].Fields[0].Times)
		require.Equal(t, []int64{8}, page.Frames[1].Fields[0].Times)
		require.Equal(t, []byte("3"), page.Frames[0].Fields[1].Bytes(1))
		require.False(t, page.Frames[0].Fields[2].IsNull(0))
		require.False(t, page.Frames[0].Fields[5].Bool(1))
		require.Equal(t, signals.Cut(signals.CauseUTF8, signals.CauseRows), page.Truncated)
		q.MaxBytes = page.Frames[0].Size() + page.Frames[1].Size() - 1
		short := mustRead(t, h, host(), q)
		require.Equal(t, []int64{9}, short.Frames[0].Fields[0].Times)
		require.Equal(t, []int64{8}, short.Frames[1].Fields[0].Times)
		require.LessOrEqual(t, short.Frames[0].Size()+short.Frames[1].Size(), q.MaxBytes)
		for _, frame := range short.Frames {
			require.Equal(t, signals.Cut(signals.CauseBytes, signals.CauseRows, signals.CauseUTF8), frame.Meta.Truncated)
		}
		q.MaxRows, q.MaxBytes = 0, 0
		q.Window.Rows.Limit = 0
		q.Window.Rows.Order = signals.OrderOldestFirst
		forward := mustRead(t, h, host(), q)
		require.Equal(t, []int64{3, 5, 7, 9}, forward.Frames[0].Fields[0].Times)
		require.True(t, forward.Frames[0].Fields[5].Bool(1))
		require.True(t, forward.Frames[0].Fields[2].IsNull(1))
		require.Equal(t, hub.ReadRows, fake.Queries()[2].Window.Rows.Limit)
	})
}

func TestReadDefaultLogRetentionHasABoundaryAtFiveThousand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, catalog := readRows(signals.KindLogs)
		q.Window.Rows.Limit = hub.ReadRows + 1
		times := make([]int64, q.Window.Rows.Limit)
		for i := range times {
			times[i] = int64(i)
		}
		frame := logPage(t, times...)
		h, f := setup(t)
		f.SetCatalog(catalog)
		f.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) { return respond(frame), nil })
		page := mustRead(t, h, host(), q)
		require.Equal(t, hub.ReadRows, page.Frames[0].Rows)
		require.Equal(t, int64(1), page.Frames[0].Fields[0].TimeAt(hub.ReadRows-1))
		require.Equal(t, signals.Cut(signals.CauseRows), page.Frames[0].Meta.Truncated)
	})
}

func TestReadNewestEventsUsesLastOccurrenceAndKeepsNullableColumns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, catalog := readRows(signals.KindEvents)
		q.MaxRows = 2
		page := func(events ...signals.Event) signals.Frame {
			b := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(hubtest.Alpha)})
			_, err := b.AddSubject(hubtest.Alpha, q.Subjects[0].Subject)
			require.NoError(t, err)
			for _, event := range events {
				event.Severity = severity.Warning
				b.Event(event)
			}
			frame, err := b.Frame()
			require.NoError(t, err)
			return frame
		}
		a := page(signals.Event{Time: 1, Last: 10, ID: "repeat", Count: 2}, signals.Event{Time: 5, ID: "old"})
		b := page(signals.Event{Time: 9, ID: "new"}, signals.Event{Time: 4, ID: "old"})
		h, fake := setup(t)
		fake.SetCatalog(catalog)
		fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) { return respond(a, b), nil })
		out := mustRead(t, h, host(), q)
		require.Len(t, out.Frames, 2)
		require.Equal(t, []byte("repeat"), out.Frames[0].Fields[7].Bytes(0))
		require.Equal(t, []int64{2}, out.Frames[0].Fields[6].Ints)
		require.Equal(t, []byte("new"), out.Frames[1].Fields[7].Bytes(0))
		require.True(t, out.Frames[1].Fields[1].IsNull(0))
		require.True(t, out.Frames[1].Fields[6].IsNull(0))
		require.Equal(t, signals.Cut(signals.CauseRows), out.Truncated)
	})
}
