package signals_test

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// serverText is what a source writes about its failure, which nothing of the host keeps.
const serverText = "token ghp_0123456789abcdef0123456789abcdef refused at 10.0.0.7"

// health is a hub over one plugin whose signals are each of one datasource.
type health struct {
	broker
	// changed counts the tellings that the health changed.
	changed atomic.Int32
}

func datasourceOfSignal(id string) string { return "ds-" + id }

// sourceOf is the source of a signal. A source of a datasource is not native, and names the datasource's kind.
func sourceOf(id string) signals.Source {
	out := hubtest.Source(hubtest.Alpha)
	out.DatasourceUID, out.DatasourceKind, out.Native = datasourceOfSignal(id), "metrics", false
	return out
}

func newHealth(t *testing.T, ids ...string) *health {
	t.Helper()
	out := &health{broker: newBroker(t)}
	var catalog signals.Catalog
	for _, id := range ids {
		one := descriptor(hubtest.Alpha, id)
		one.Source = sourceOf(id)
		catalog.Descriptors = append(catalog.Descriptors, one)
	}
	out.alpha.SetCatalog(catalog)
	out.alpha.OnQuery(values1)
	out.hub.OnHealthChanged(func() { out.changed.Add(1) })
	return out
}

// values1 answers a current read with one value for each subject, from the datasource of its signal.
func values1(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
	var response signals.QueryResponse
	for _, id := range request.Signals {
		response.Frames = append(response.Frames, numeric(sourceOf(id), id, request.Subjects, time.Now().UnixMicro()))
	}
	return response, nil
}

// rows answers a current read with a row of the status for each subject, as a provider does for what it could not read.
func rows(why signals.Status) func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
	return func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		return rowsOf(sourceOf(request.Signals[0]), request, why)
	}
}

// read reads one signal of a pod that has not been read before, so that no cache answers, and lets the next start.
func (h *health) read(t *testing.T, pod, id string) {
	t.Helper()
	_, err := h.hub.Query(t.Context(), host(), current(pod, id))
	// A read that asks too much fails for its reader.
	if !errors.Is(err, hub.NewError(hub.ClassTooLarge)) {
		require.NoError(t, err)
	}
	advance(hub.DispatchInterval)
}

// native is a signal of a source of the connection's own, with no datasource.
func native(provider string) signals.Source {
	out := hubtest.Source(hubtest.Alpha)
	out.ProviderID, out.DatasourceKind, out.DatasourceUID = provider, "", ""
	return out
}

// rowsOf answers a current read with a row of the status for each subject, from a source.
func rowsOf(from signals.Source, request signals.QueryRequest, why signals.Status) (signals.QueryResponse, error) {
	builder := signals.NewNumeric(signals.NumericSpec{
		Source: from, Rows: len(request.Subjects), Signal: request.Signals[0], Unit: "", IdentityScope: signals.ScopeName,
	})
	for _, subject := range request.Subjects {
		n, err := builder.AddSubject(subject.PluginID, subject.Subject)
		if err != nil {
			return signals.QueryResponse{}, err
		}
		if why == signals.StatusOK {
			builder.Value(n, 1, time.Now().UnixMicro())
			continue
		}
		builder.NoValue(n, why, 0)
	}
	frame, err := builder.Frame()
	return respond(frame), err
}

// of is what a window is told of a datasource, and whether it is told anything.
func (h *health) of(t *testing.T, datasource string) (hub.SourceHealth, bool) {
	t.Helper()
	all, err := h.hub.SourceHealth(window())
	require.NoError(t, err)
	for _, one := range all {
		if one.Source == (hub.SourceID{Provider: alphaKey(), ProviderID: "", Datasource: datasource}) {
			return one, true
		}
	}
	return hub.SourceHealth{}, false
}

func failing(code codes.Code) func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
	return func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
		return signals.QueryResponse{}, status.Error(code, serverText)
	}
}

func TestAFailedQuerySetsTheClassAndTheNextKeepsSince(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t, "cpu")
		_, told := h.of(t, "ds-cpu")
		require.False(t, told, "a source that nothing has read has no record")

		h.read(t, "a", "cpu")
		good, told := h.of(t, "ds-cpu")
		require.True(t, told)
		assert.False(t, good.LastGood.IsZero())
		assert.Zero(t, good.Since)
		assert.Empty(t, good.Class)
		assert.Zero(t, good.Failures)

		advance(time.Minute)
		h.alpha.OnQuery(failing(codes.Unavailable))
		h.read(t, "b", "cpu")
		first, _ := h.of(t, "ds-cpu")
		assert.Equal(t, hub.ClassUnavailable, first.Class)
		assert.False(t, first.Since.IsZero())
		assert.Equal(t, 1, first.Failures)
		assert.Equal(t, good.LastGood, first.LastGood)
		assert.Equal(t, []access.Key{alphaKey()}, first.Stopped)

		advance(time.Minute)
		h.alpha.OnQuery(failing(codes.PermissionDenied))
		h.read(t, "c", "cpu")
		next, _ := h.of(t, "ds-cpu")
		assert.Equal(t, hub.ClassDenied, next.Class, "the class is the last failure's")
		assert.Equal(t, first.Since, next.Since)
		assert.Equal(t, 2, next.Failures)

		advance(time.Minute)
		h.alpha.OnQuery(values1)
		h.read(t, "d", "cpu")
		again, _ := h.of(t, "ds-cpu")
		assert.Zero(t, again.Since)
		assert.Empty(t, again.Class)
		assert.Zero(t, again.Failures)
		assert.Empty(t, again.Stopped)
		assert.True(t, again.LastGood.After(good.LastGood))
	})
}

func TestOnlyAFailureOfTheSourceMarksIt(t *testing.T) {
	for name, c := range map[string]struct {
		answer func(context.Context, signals.QueryRequest) (signals.QueryResponse, error)
		want   hub.Class
	}{
		"not reached":          {failing(codes.Unavailable), hub.ClassUnavailable},
		"too slow":             {failing(codes.DeadlineExceeded), hub.ClassDeadline},
		"sign-in refused":      {failing(codes.PermissionDenied), hub.ClassDenied},
		"the plugin failed":    {failing(codes.Internal), hub.ClassFailed},
		"no stored sign-in":    {failing(codes.Unauthenticated), hub.ClassIncomplete},
		"rows sign-in refused": {rows(signals.StatusDenied), hub.ClassDenied},
		// What the caller did, and what the source rightly refuses of a query, says nothing of the source.
		"canceled":            {failing(codes.Canceled), ""},
		"a wrong query":       {failing(codes.InvalidArgument), ""},
		"not served":          {failing(codes.Unimplemented), ""},
		"not known":           {failing(codes.NotFound), ""},
		"too much asked":      {failing(codes.ResourceExhausted), ""},
		"rows that are wrong": {rows(signals.StatusInvalidMapping), ""},
		"nothing at all": {func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return signals.QueryResponse{}, nil
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHealth(t, "cpu")
				h.alpha.OnQuery(c.answer)

				h.read(t, "a", "cpu")

				got, told := h.of(t, "ds-cpu")
				if c.want == "" {
					assert.False(t, told, "%+v", got)
					return
				}
				require.True(t, told)
				assert.Equal(t, c.want, got.Class)
				assert.Zero(t, got.LastGood, "a failure is never a good read")
			})
		})
	}
}

func TestARowWithNoValueIsAGoodRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t, "cpu")
		h.alpha.OnQuery(rows(signals.StatusMissing))

		h.read(t, "a", "cpu")

		got, told := h.of(t, "ds-cpu")
		require.True(t, told, "the source answered that it holds nothing")
		assert.False(t, got.LastGood.IsZero())
		assert.Zero(t, got.Since)
	})
}

func TestACallerThatGivesUpSaysNothingOfTheSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t, "cpu")
		warm(t, h.hub)
		release := h.alpha.Hold()
		ctx, cancel := context.WithCancel(t.Context())
		read := start(ctx, h.hub, host(), current("a", "cpu"))
		advance(time.Second)
		require.Len(t, h.alpha.Queries(), 1)
		cancel()
		<-read
		release()
		advance(time.Minute)

		_, told := h.of(t, "ds-cpu")
		assert.False(t, told)
	})
}

func TestASourceThatDoesNotAnswerIsListedWithNoOtherRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t, "cpu")
		h.alpha.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			// Deaf to its context.
			<-time.After(time.Minute)
			return signals.QueryResponse{}, errors.New("late")
		})

		h.read(t, "a", "cpu")

		got, told := h.of(t, "ds-cpu")
		require.True(t, told)
		assert.Equal(t, hub.ClassDeadline, got.Class)
		assert.Equal(t, 1, got.Failures)
		advance(time.Hour)
		assert.Len(t, h.alpha.Queries(), 1, "the host reads no source to learn its health")
		assert.Empty(t, sent(h.alpha))
		same, _ := h.of(t, "ds-cpu")
		assert.Equal(t, got, same, "the late answer is not written")
	})
}

func TestAnAnswerThatComesAfterAChangeIsNotWritten(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, h *health){
		"a new sign-in":        func(_ *testing.T, h *health) { h.hub.Retire(hubtest.Alpha, "") },
		"a changed connection": func(_ *testing.T, h *health) { h.hub.Retire(hubtest.Alpha, connection) },
		"a saved datasource": func(t *testing.T, h *health) {
			_, err := h.do(t, signals.ConfigureRequest{Save: &signals.Datasource{
				ID: "ds-cpu", Name: "main", Values: settings("url", mainURL), CredentialSlot: "pinned",
			}})
			require.NoError(t, err)
		},
		"a deleted datasource": func(t *testing.T, h *health) {
			_, err := h.do(t, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-cpu"}})
			require.NoError(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHealth(t, "cpu")
				h.alpha.Datasources(stored(), signals.Datasource{ID: "ds-cpu", Name: "main", Values: settings("url", mainURL), CredentialSlot: "pinned"})
				gate := make(chan struct{})
				h.alpha.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
					<-gate
					return signals.QueryResponse{}, status.Error(codes.Unavailable, serverText)
				})
				read := start(t.Context(), h.hub, host(), current("a", "cpu"))
				advance(time.Second)
				require.Len(t, h.alpha.Queries(), 1)

				change(t, h)
				close(gate)
				advance(time.Second)
				<-read

				got, told := h.of(t, "ds-cpu")
				assert.False(t, told, "not read yet: %+v", got)
			})
		})
	}
}

func TestAChangeLeavesOnlyWhatItDidNotTouch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t, "cpu", "memory")
		h.read(t, "a", "cpu")
		h.read(t, "a", "memory")

		_, err := h.do(t, signals.ConfigureRequest{Save: &signals.Datasource{
			ID: "ds-1", Name: "renamed", Values: settings("url", mainURL), CredentialSlot: "pinned",
		}})
		require.NoError(t, err)
		_, cpu := h.of(t, "ds-cpu")
		_, memory := h.of(t, "ds-memory")
		assert.True(t, cpu && memory, "another datasource was saved")

		h.alpha.Datasources(signals.Datasource{ID: "ds-cpu", Name: "main", Values: settings("url", mainURL), CredentialSlot: "pinned"})
		_, err = h.do(t, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-cpu"}})
		require.NoError(t, err)
		_, cpu = h.of(t, "ds-cpu")
		_, memory = h.of(t, "ds-memory")
		assert.False(t, cpu, "a deleted source leaves nothing")
		assert.True(t, memory)

		require.NoError(t, h.hub.EraseSaved(hubtest.Alpha))
		all, err := h.hub.SourceHealth(window())
		require.NoError(t, err)
		assert.Empty(t, all, "an uninstalled plugin leaves nothing")
	})
}

func TestATestOfASavedDatasourceIsWritten(t *testing.T) {
	for name, c := range map[string]struct {
		issue signals.SettingIssueCode
		want  hub.Class
	}{
		"passed":       {"", ""},
		"not reached":  {signals.IssueUnreachable, hub.ClassUnavailable},
		"refused":      {signals.IssueUnauthorized, hub.ClassDenied},
		"failed":       {signals.IssueFailed, hub.ClassFailed},
		"wrong":        {signals.IssueInvalid, hub.ClassInvalid},
		"a value left": {signals.IssueRequired, hub.ClassIncomplete},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHealth(t)
				if c.issue != "" {
					h.alpha.OnConfigure(testFound(c.issue))
				}

				_, err := h.do(t, asked()["test saved"])
				require.NoError(t, err)

				got, told := h.of(t, "ds-1")
				require.True(t, told)
				assert.Equal(t, c.want, got.Class)
				assert.Equal(t, c.want == "", !got.LastGood.IsZero())
				assert.Empty(t, got.Stopped, "a test stops no connection")
				assert.Empty(t, h.alpha.Queries())
			})
		})
	}
}

// testFound answers a test with one issue, and leaves every other operation to the fake.
func testFound(code signals.SettingIssueCode) func(context.Context, signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	return func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		var out signals.ConfigureResponse
		if request.Test != nil {
			out.Test = &signals.TestResult{OK: false, Issues: []signals.SettingIssue{{Field: "", Code: code}}}
		}
		return out, nil
	}
}

func TestATestThatSaysNothingOfASavedSourceWritesNothing(t *testing.T) {
	for name, c := range map[string]func(t *testing.T, h *health){
		"of values that are not saved": func(t *testing.T, h *health) {
			h.alpha.OnConfigure(testFound(signals.IssueUnreachable))
			_, err := h.do(t, asked()["test unsaved"])
			require.NoError(t, err)
		},
		"refused by the person": func(t *testing.T, h *health) {
			h.person.yes = false
			_, err := h.do(t, asked()["test saved"])
			require.Error(t, err)
		},
		"given up by the caller": func(t *testing.T, h *health) {
			ctx, cancel := context.WithCancel(t.Context())
			h.alpha.OnConfigure(func(ctx context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
				if request.Test != nil {
					cancel()
					<-ctx.Done()
					return signals.ConfigureResponse{}, status.Error(codes.Canceled, serverText)
				}
				return signals.ConfigureResponse{}, nil
			})
			_, err := h.hub.Configure(ctx, window(), call(asked()["test saved"]))
			require.Error(t, err)
		},
		"answered after a change": func(t *testing.T, h *health) {
			h.alpha.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
				if request.Test != nil {
					h.hub.Retire(hubtest.Alpha, "")
				}
				return signals.ConfigureResponse{}, nil
			})
			_, err := h.do(t, asked()["test saved"])
			require.Error(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHealth(t)
				c(t, h)

				all, err := h.hub.SourceHealth(window())
				require.NoError(t, err)
				assert.Empty(t, all)
			})
		})
	}
}

func TestOnlyAWindowLearnsOfTheHealthAndOfWhatItMayRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t, "cpu")
		h.alpha.OnQuery(failing(codes.Unavailable))
		h.read(t, "a", "cpu")

		for name, caller := range map[string]invocation.Principal{
			"host":       host(),
			"plugin ui":  invocation.NewScope(invocation.KindPluginUI).Principal(),
			"plugin":     invocation.ForPlugin(hubtest.Alpha).Principal(),
			"agent":      invocation.ForAgent("session").Principal(),
			"automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", hubtest.Alpha, connection)).Principal(),
			"nobody":     {},
		} {
			all, err := h.hub.SourceHealth(caller)
			require.ErrorIs(t, err, hub.NewError(hub.ClassDenied), name)
			assert.Empty(t, all, name)
		}

		one, other := window(), window()
		mine, err := h.hub.SourceHealth(one)
		require.NoError(t, err)
		theirs, err := h.hub.SourceHealth(other)
		require.NoError(t, err)
		require.Len(t, mine, 1)
		assert.Equal(t, mine, theirs, "two windows are told the same")

		h.policy.refuse(one, alphaKey())
		gone, err := h.hub.SourceHealth(one)
		require.NoError(t, err)
		assert.Empty(t, gone, "what was shown goes when access ends")
	})
}

func TestAHundredFailuresAreToldOnceASecondAtMost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t)
		h.alpha.OnConfigure(testFound(signals.IssueUnreachable))
		for range 100 {
			_, err := h.do(t, asked()["test saved"])
			require.NoError(t, err)
		}
		synctest.Wait()
		assert.Zero(t, h.changed.Load(), "nothing is told before the interval has passed")

		advance(hub.HealthEventInterval)

		assert.Equal(t, int32(1), h.changed.Load())
		got, _ := h.of(t, "ds-1")
		assert.Equal(t, 100, got.Failures)

		h.hub.Close()
		advance(hub.HealthEventInterval)
		assert.Equal(t, int32(1), h.changed.Load())
	})
}

func TestOnlyAChangeOfWhatASourceIsAreTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t, "cpu")
		told := func(pod string, answer func(context.Context, signals.QueryRequest) (signals.QueryResponse, error)) int32 {
			before := h.changed.Load()
			h.alpha.OnQuery(answer)
			h.read(t, pod, "cpu")
			advance(hub.HealthEventInterval)
			return h.changed.Load() - before
		}

		assert.Equal(t, int32(1), told("a", values1), "it appears")
		assert.Zero(t, told("b", values1), "it still works")
		assert.Equal(t, int32(1), told("c", rows(signals.StatusFailed)), "it starts to give no answer")
		assert.Zero(t, told("d", rows(signals.StatusFailed)))
		assert.Equal(t, int32(1), told("e", failing(codes.Unavailable)), "it starts to fail")
		assert.Zero(t, told("f", failing(codes.Internal)), "it still fails")
		assert.Equal(t, int32(1), told("g", values1), "it works again")

		before := h.changed.Load()
		h.hub.Retire(hubtest.Alpha, "")
		advance(hub.HealthEventInterval)
		assert.Equal(t, before+1, h.changed.Load(), "it goes")
		h.hub.Retire(hubtest.Alpha, "")
		advance(hub.HealthEventInterval)
		assert.Equal(t, before+1, h.changed.Load(), "there was nothing to drop")
	})
}

func TestRowsThatAllSayFailedAreKeptApartFromAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t, "cpu")
		h.read(t, "a", "cpu")
		good, _ := h.of(t, "ds-cpu")

		advance(time.Minute)
		h.alpha.OnQuery(rows(signals.StatusFailed))
		h.read(t, "b", "cpu")
		first, _ := h.of(t, "ds-cpu")
		assert.Equal(t, 1, first.Unanswered)
		assert.False(t, first.UnansweredSince.IsZero())
		assert.Zero(t, first.Since, "it is not known to fail")
		assert.Empty(t, first.Class)
		assert.Equal(t, good.LastGood, first.LastGood)

		advance(time.Minute)
		h.read(t, "c", "cpu")
		next, _ := h.of(t, "ds-cpu")
		assert.Equal(t, 2, next.Unanswered)
		assert.Equal(t, first.UnansweredSince, next.UnansweredSince)

		h.alpha.OnQuery(values1)
		h.read(t, "d", "cpu")
		again, _ := h.of(t, "ds-cpu")
		assert.Zero(t, again.Unanswered)
		assert.Zero(t, again.UnansweredSince)
	})
}

func TestTheSourcesOfAConnectionWithNoDatasourceAreApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t)
		cpu, lines := descriptor(hubtest.Alpha, "cpu"), descriptor(hubtest.Alpha, "memory")
		cpu.Source, lines.Source = native("metrics-server"), native("events")
		h.alpha.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{cpu, lines}})
		h.alpha.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			if request.Signals[0] == "cpu" {
				return signals.QueryResponse{}, status.Error(codes.Unavailable, serverText)
			}
			return rowsOf(lines.Source, request, signals.StatusOK)
		})
		h.read(t, "a", "cpu")
		h.read(t, "a", "memory")

		all, err := h.hub.SourceHealth(window())

		require.NoError(t, err)
		require.Len(t, all, 2)
		assert.Equal(t, hub.SourceID{Provider: alphaKey(), ProviderID: "events", Datasource: ""}, all[0].Source)
		assert.Zero(t, all[0].Since)
		assert.Equal(t, "metrics-server", all[1].Source.ProviderID)
		assert.Equal(t, hub.ClassUnavailable, all[1].Class)
	})
}

func TestARowThatANativeSourceDeniesIsNotARefusedSignIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t)
		cpu := descriptor(hubtest.Alpha, "cpu")
		cpu.Source = native("events")
		h.alpha.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{cpu}})
		h.alpha.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			return rowsOf(cpu.Source, request, signals.StatusDenied)
		})

		h.read(t, "a", "cpu")
		h.alpha.OnQuery(failing(codes.PermissionDenied))
		h.read(t, "b", "cpu")

		all, err := h.hub.SourceHealth(window())
		require.NoError(t, err)
		assert.Empty(t, all, "a denied row, or call, is about what was asked for")
	})
}

func TestANewSignInDropsItsDatasourceAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t, "cpu", "memory")
		h.alpha.OnQuery(failing(codes.PermissionDenied))
		h.read(t, "a", "cpu")
		h.read(t, "a", "memory")
		gate := make(chan struct{})
		h.alpha.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			<-gate
			return signals.QueryResponse{}, status.Error(codes.PermissionDenied, serverText)
		})
		read := start(t.Context(), h.hub, host(), current("b", "cpu"))
		advance(time.Second)

		h.hub.SignInChanged(hubtest.Alpha, "", "ds-cpu")
		close(gate)
		<-read

		_, cpu := h.of(t, "ds-cpu")
		memory, told := h.of(t, "ds-memory")
		assert.False(t, cpu, "not read yet, and what was asked before writes nothing")
		require.True(t, told)
		assert.Equal(t, hub.ClassDenied, memory.Class)
		assert.Equal(t, []access.Key{alphaKey()}, memory.Stopped)
	})
}

func TestTheRecordsAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHealth(t)
		for i := range hub.MaxSourceRecords + 1 {
			id := "ds-" + strconv.Itoa(i)
			h.alpha.Datasources(signals.Datasource{ID: id, Name: id, Values: settings("url", mainURL), CredentialSlot: "pinned"})
			_, err := h.do(t, signals.ConfigureRequest{Test: &signals.Datasource{ID: id}})
			require.NoError(t, err)
		}

		all, err := h.hub.SourceHealth(window())

		require.NoError(t, err)
		assert.Len(t, all, hub.MaxSourceRecords)
		_, first := h.of(t, "ds-0")
		_, last := h.of(t, "ds-"+strconv.Itoa(hub.MaxSourceRecords))
		assert.False(t, first, "the one written longest ago goes")
		assert.True(t, last)
	})
}

func TestTheStoppedConnectionsAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		source := descriptor(hubtest.Beta, "cpu")
		source.Source.DatasourceUID, source.Source.DatasourceKind, source.Source.Native = "ds-cpu", "metrics", false
		source.Applies.Targets = []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}
		beta := hubtest.NewFake()
		beta.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{source}})
		beta.OnQuery(failing(codes.Unavailable))
		h := configured(t, hub.Config{
			Providers: hubtest.Providers{hubtest.Alpha: fake, hubtest.Beta: beta},
			Sources:   func(access.Key) []access.Key { return []access.Key{route(hubtest.Beta, "shared")} },
		})
		for i := range hub.MaxStoppedConnections + 1 {
			_, err := h.Query(t.Context(), host(), hub.QueryRequest{
				Subjects: []signals.QuerySubject{hubtest.Subject(hubtest.Alpha, "c"+strconv.Itoa(i), "pods", "a")},
				Signals:  []string{"cpu"}, Window: signals.ReadWindow{Current: &signals.CurrentRead{At: micro(0)}},
			})
			require.NoError(t, err)
			advance(hub.DispatchInterval)
		}

		all, err := h.SourceHealth(window())

		require.NoError(t, err)
		require.Len(t, all, 1)
		assert.Equal(t, hub.MaxStoppedConnections+1, all[0].Failures)
		assert.Len(t, all[0].Stopped, hub.MaxStoppedConnections)
		assert.True(t, all[0].StoppedCut)

		h.Retire(hubtest.Alpha, "c0")
		all, err = h.SourceHealth(window())
		require.NoError(t, err)
		require.Len(t, all, 1, "the source is another connection's")
		assert.NotContains(t, all[0].Stopped, route(hubtest.Alpha, "c0"), "a connection that is retired leaves nothing")
		assert.Len(t, all[0].Stopped, hub.MaxStoppedConnections-1)
	})
}

// A source that failed and then passes a test is read again at once by what watches it, and not at its next interval: its
// chart would show nothing until then. A test of one that did not fail ends nothing.
func TestAPassedTestReadsAgainWhatWatchesAFailingSource(t *testing.T) {
	for name, failed := range map[string]bool{"after a failure": true, "with no failure": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// The source is the stored datasource ds-1, which a test by its id is of.
				from := sourceOf("cpu")
				from.DatasourceUID = "ds-1"
				one := descriptor(hubtest.Alpha, "cpu")
				one.Source = from
				h := newHealth(t)
				var catalog signals.Catalog
				catalog.Descriptors = append(catalog.Descriptors, one)
				h.alpha.SetCatalog(catalog)
				h.alpha.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
					if failed {
						return failing(codes.Unavailable)(context.Background(), request)
					}

					return rowsOf(from, request, signals.StatusOK)
				})
				h.read(t, "a", "cpu")
				watch, err := h.hub.Observe(window(), hub.ObserveRequest{QueryRequest: ofThing("cpu")}, func(context.Context, hub.Answer) {})
				require.NoError(t, err)
				advance(hub.DispatchInterval)
				got, _ := h.of(t, "ds-1")
				require.Equal(t, failed, !got.Since.IsZero())

				_, err = h.do(t, signals.ConfigureRequest{Test: &signals.Datasource{ID: "ds-1", Name: "", Values: nil, CredentialSlot: ""}})
				require.NoError(t, err)
				synctest.Wait()

				select {
				case <-watch.Done():
					assert.True(t, failed)
					assert.Equal(t, hub.EndReconfigured, watch.Cause())
				default:
					assert.False(t, failed, "the watch waits for its next interval")
				}
				watch.Close()
			})
		})
	}
}
