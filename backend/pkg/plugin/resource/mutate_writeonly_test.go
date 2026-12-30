package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// An update through the public Mutate is held to the rule of the host's apply: it never removes, replaces or moves a stored
// write-only value.

const wantUnchecked = "The stored object could not be read whole with its revision, so this write cannot be checked."

// update is the public update of the fixture's object with the body that input holds.
func (f *applyFixture) update(input actions.ApplyRequest, revision *string) resourcev2.MutationRequest {
	return resourcev2.MutationRequest{
		Route: input.Route, Reference: input.Reference, Operation: "update",
		Input: input.Input.Map["object"], ExpectedRevision: revision,
	}
}

func TestAnUpdateThatWouldWriteOverAWriteOnlyValueIsRefused(t *testing.T) {
	// An agent's call is admitted by the relay's authority alone, so its update is tested there.
	for _, kind := range []invocation.Kind{invocation.KindWindow, invocation.KindHost} {
		t.Run(string(kind), func(t *testing.T) {
			f, _, input := writeOnlyApply(t, applyModes{}, nil)

			_, err := f.ctrl.Mutate(invocation.NewScope(kind).Context(t.Context()), "p1", f.update(input, new("r1")))

			require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
			assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
			assert.Empty(t, f.mutations)
			assert.Equal(t, 1, f.gets)
			requireNoSecret(t, f, err.Error())
		})
	}
}

func TestAnUpdateFromAWindowThroughTheServiceIsGuarded(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)
	windows, open := newActionTestWindows(t.Context(), t, f.ctrl.RetireSourceOwner)
	wrapper := &ServiceWrapper{Ctrl: f.ctrl, Realm: windows.WindowRealm, MutationWindows: windows}

	_, err := wrapper.Mutate(open(1), "p1", encodeActionBaselineWails(t, f.update(input, new("r1"))))

	require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
	assert.Empty(t, f.mutations)
}

func TestAnUpdateOfATypeThatMarksNothingReadsNothingMore(t *testing.T) {
	for _, kind := range []invocation.Kind{invocation.KindWindow, invocation.KindHost} {
		t.Run(string(kind), func(t *testing.T) {
			f := newApplyFixture(t)
			input := f.request(t, "r1", nil)

			_, err := f.ctrl.Mutate(invocation.NewScope(kind).Context(t.Context()), "p1", f.update(input, new("r1")))

			require.NoError(t, err)
			assert.Len(t, f.mutations, 1)
			assert.Zero(t, f.gets)
		})
	}
}

func TestAnUpdateOfAnObjectThatHoldsNoWriteOnlyValueIsSentAtTheRevisionThatWasChecked(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)
	for _, name := range []string{"creds", "box", "accounts"} {
		delete(f.stored.Body.Map, name)
	}

	_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, nil))

	require.NoError(t, err)
	require.Len(t, f.mutations, 1)
	require.NotNil(t, f.mutations[0].ExpectedRevision)
	assert.Equal(t, "r1", *f.mutations[0].ExpectedRevision)
	assert.Equal(t, 1, f.gets)
}

// A value that appears after the check meets the plugin's own revision fence.
func TestAValueAddedAfterTheCheckConflicts(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)
	stored := f.stored.Body.Map
	for _, name := range []string{"creds", "box", "accounts"} {
		delete(stored, name)
	}
	get := f.provider.GetFunc
	f.provider.GetFunc = func(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record, err := get(ctx, request)
		f.stored.SourceRevision = new("r2")
		return record, err
	}

	_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, nil))

	require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
	require.Len(t, f.mutations, 1)
	assert.Equal(t, "r1", *f.mutations[0].ExpectedRevision)
}

func TestAnUpdateAtAnotherRevisionConflictsBeforeItIsSent(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)

	_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("older")))

	require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
	assert.Empty(t, f.mutations)
}

func TestAnUpdateIsRefusedWhenTheStoredObjectCannotBeChecked(t *testing.T) {
	for name, spoil := range map[string]func(f *applyFixture){
		"part of it": func(f *applyFixture) {
			f.stored.Coverage = resourcev2.Coverage{Kind: "partial", Reason: "projection", Paths: []string{}}
		},
		"no revision": func(f *applyFixture) { f.stored.SourceRevision = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f, _, input := writeOnlyApply(t, applyModes{}, nil)
			spoil(f)

			_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))

			require.ErrorContains(t, err, wantUnchecked)
			assert.Empty(t, f.mutations)
		})
	}
}

func TestAPatchChangesAWriteOnlyValueOnlyByANewValueAtItsPlace(t *testing.T) {
	for name, tc := range map[string]struct {
		change resourcev2.FieldChange
		sent   bool
	}{
		"set":     {resourcev2.FieldChange{Path: resourcev2.FieldPath{"box", "code"}, Value: new(text(applySecretNew))}, true},
		"removed": {resourcev2.FieldChange{Path: resourcev2.FieldPath{"box", "code"}, Remove: true}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, input := writeOnlyApply(t, applyModes{patch: true}, nil)
			var sent int
			f.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
				sent++
				record := f.stored
				record.Reference = request.Reference
				return record, nil
			}
			request := f.update(input, new("r1"))
			request.Input, request.Patch = resourcev2.Value{}, []resourcev2.FieldChange{tc.change}

			_, err := f.ctrl.Mutate(applyWindow(t), "p1", request)

			if tc.sent {
				require.NoError(t, err)
				assert.Equal(t, 1, sent)
				return
			}
			require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
			assert.Zero(t, sent)
		})
	}
}

// The relay asks this before it asks the person, on the agent's request, which may have no deadline: a plugin that answers no
// catalog must not hold the call there.
func TestKnowsWriteOnlyBoundsItsReadOfTheCatalog(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)
	_, err := f.preview(t, input)
	require.NoError(t, err)
	connection, typ := input.Route.Connection, input.Reference.Address.Type
	require.True(t, f.ctrl.KnowsWriteOnly(t.Context(), "p1", connection, typ))
	var reads, unbounded int
	catalog := f.provider.currentCatalog()
	f.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		reads++
		if _, bounded := ctx.Deadline(); !bounded {
			unbounded++
		}
		return catalog(ctx, request)
	})

	require.True(t, f.ctrl.KnowsWriteOnly(context.Background(), "p1", connection, typ))

	require.Positive(t, reads)
	require.Zero(t, unbounded)
}

// emptied removes the write-only values from the stored object, so that an update of it passes the rule.
func (f *applyFixture) emptied() {
	for _, name := range []string{"creds", "box", "accounts"} {
		delete(f.stored.Body.Map, name)
	}
}

// changeBinding edits what the host holds of the route's catalog, as another read or a saver of it would.
func (f *applyFixture) changeBinding(change func(state *catalogBindingState)) {
	f.ctrl.pluginsMu.Lock()
	defer f.ctrl.pluginsMu.Unlock()
	bindings := f.ctrl.plugins["p1"].catalogBindings
	state := bindings["conn-1"]
	change(&state)
	bindings["conn-1"] = state
}

func TestACatalogThatChangesWhileTheSchemaIsReadStopsTheUpdate(t *testing.T) {
	for name, stored := range map[string]func(f *applyFixture){"nothing marked": nil, "a place marked": (*applyFixture).emptied} {
		t.Run(name, func(t *testing.T) {
			f, _, input := writeOnlyApply(t, applyModes{}, nil)
			marked := f.provider.ResolveSchemaFunc
			if stored == nil {
				marked = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
					return inlineSchemaBinding(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object"}`), nil
				}
			} else {
				stored(f)
			}
			f.provider.ResolveSchemaFunc = func(ctx context.Context, request resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
				f.changeBinding(func(state *catalogBindingState) { state.revision, state.changes = "moved", state.changes+1 })
				return marked(ctx, request)
			}

			_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))

			require.Error(t, err)
			assert.Empty(t, f.mutations)
		})
	}
}

func TestASchemaPublishedWhileTheObjectIsReadStopsTheWrite(t *testing.T) {
	// The newer schema marks the name too, which holds a stored value.
	const more = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"name":{"type":"string","writeOnly":true}}}`
	publish := func(f *applyFixture) {
		time.Sleep(resourcecatalog.Freshness)
		f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			return inlineSchemaBinding(more), nil
		}
	}
	// The update reads the object after the schema; the apply asks the person after it.
	for name, write := range map[string]func(t *testing.T, f *applyFixture) error{
		"update": func(t *testing.T, f *applyFixture) error {
			get := f.provider.GetFunc
			f.provider.GetFunc = func(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
				publish(f)
				return get(ctx, request)
			}
			_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(f.request(t, "r1", nil), new("r1")))
			return err
		},
		"apply": func(t *testing.T, f *applyFixture) error {
			f.onAsk = func() { publish(f) }
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, _, _ := writeOnlyApply(t, applyModes{}, nil)
				f.emptied()

				err := write(t, f)

				require.Error(t, err)
				assert.Empty(t, f.mutations)
			})
		})
	}
}

func TestASchemaPublishedWhileTheCallerIsAuthorizedAgainStopsTheWrite(t *testing.T) {
	// The newer schema marks the name too, which holds a stored value.
	const more = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"name":{"type":"string","writeOnly":true}}}`
	// The second authorization of each lane is the recheck before the dispatch: after the read of the object for an update, whose first is the one
	// of that read, and after the person's answer for an apply, whose first is the one of the catalog read.
	for name, lane := range map[string]struct {
		held  int
		write func(t *testing.T, f *applyFixture, hold func()) error
	}{
		"update": {held: 2, write: func(t *testing.T, f *applyFixture, hold func()) error {
			get := f.provider.GetFunc
			f.provider.GetFunc = func(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
				hold()
				return get(ctx, request)
			}
			_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(f.request(t, "r1", nil), new("r1")))
			return err
		}},
		"apply": {held: 2, write: func(t *testing.T, f *applyFixture, hold func()) error {
			f.onAsk = hold
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, _, _ := writeOnlyApply(t, applyModes{}, nil)
				f.emptied()
				var read resourcev2.SchemaRequest
				resolve := f.provider.ResolveSchemaFunc
				f.provider.ResolveSchemaFunc = func(ctx context.Context, request resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
					read = request
					return resolve(ctx, request)
				}
				var left int
				f.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error {
					if left == 0 {
						return nil
					}
					if left--; left == 0 {
						// Another reader of the schema is answered while the recheck is held.
						time.Sleep(resourcecatalog.Freshness)
						f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
							return inlineSchemaBinding(more), nil
						}
						_, err := f.ctrl.ResolveSchema(applyWindow(t), "p1", read)
						require.NoError(t, err)
					}
					return nil
				}))

				err := lane.write(t, f, func() { left = lane.held })

				require.Error(t, err)
				assert.Zero(t, left, "the held step was not reached")
				assert.Empty(t, f.mutations)
			})
		})
	}
}

func TestAnAuthoritySaveDoesNotStopTheUpdateOfATypeThatMarksNothing(t *testing.T) {
	f := newApplyFixture(t)
	input := f.request(t, "r1", nil)
	saving := func(writing bool) {
		f.changeBinding(func(state *catalogBindingState) { state.authorityWriting = writing })
	}
	f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return inlineSchemaBinding(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object"}`), nil
	}
	catalog := f.provider.currentCatalog()
	f.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		saving(true)
		return catalog(ctx, request)
	})
	defer saving(false)

	_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))

	require.NoError(t, err)
	assert.Len(t, f.mutations, 1)
}

func TestAWarmUpdateOfATypeThatMarksNothingAsksThePluginForTheCatalogOnce(t *testing.T) {
	f := newApplyFixture(t)
	f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return inlineSchemaBinding(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object"}`), nil
	}
	input := f.request(t, "r1", nil)
	_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))
	require.NoError(t, err)
	var catalogs, schemas int
	catalog := f.provider.currentCatalog()
	f.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalogs++
		return catalog(ctx, request)
	})
	resolve := f.provider.ResolveSchemaFunc
	f.provider.ResolveSchemaFunc = func(ctx context.Context, request resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		schemas++
		return resolve(ctx, request)
	}

	_, err = f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))

	require.NoError(t, err)
	assert.Equal(t, 1, catalogs)
	assert.Zero(t, schemas)
	assert.Zero(t, f.gets)
}

func TestAnAbsentAnswerThatFailsValidationTakesBackNoMark(t *testing.T) {
	for name, write := range map[string]func(t *testing.T, f *applyFixture, input actions.ApplyRequest) error{
		"update": func(t *testing.T, f *applyFixture, input actions.ApplyRequest) error {
			_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))
			return err
		},
		"apply": func(t *testing.T, f *applyFixture, input actions.ApplyRequest) error {
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, _, input := writeOnlyApply(t, applyModes{}, nil)
				_, err := f.preview(t, input)
				require.NoError(t, err)
				time.Sleep(resourcecatalog.Freshness)
				f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
					revision := "schema:r2"
					return resourcev2.SchemaBinding{State: "absent", Revision: &revision}, nil
				}

				err = write(t, f, input)

				require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
				assert.Empty(t, f.mutations)
			})
		})
	}
}

func TestACancelledSchemaReadStaysACancellation(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)
	ctx, cancel := context.WithCancel(applyWindow(t))
	defer cancel()
	release := make(chan struct{})
	defer close(release)
	f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		cancel()
		<-release
		return resourcev2.SchemaBinding{}, resourcev2.NewError("UNAVAILABLE", "late")
	}

	_, err := f.ctrl.Mutate(ctx, "p1", f.update(input, new("r1")))

	require.Equal(t, "CANCELLED", resourcev2.ErrorCode(err))
	assert.Empty(t, f.mutations)
}

func TestASchemaThatIsBrokenForGoodDoesNotAskForARetry(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)
	f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return inlineSchemaBinding(`{`), nil
	}

	_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))

	require.ErrorContains(t, err, "The schema of this type cannot be read, so this write cannot be checked.")
	assert.NotContains(t, err.Error(), "Try again")
	assert.Empty(t, f.mutations)
}

func TestAnUpdateIsRefusedWhenItsSchemaCannotBeRead(t *testing.T) {
	const unread = "The schema could not be read, so this write cannot be checked. Try again."
	t.Run("never read", func(t *testing.T) {
		f, _, input := writeOnlyApply(t, applyModes{}, nil)
		f.provider.ResolveSchemaFunc = unreadableSchema

		_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))

		require.ErrorContains(t, err, unread)
		assert.Empty(t, f.mutations)
	})
	t.Run("marked before", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, _, input := writeOnlyApply(t, applyModes{}, nil)
			_, err := f.preview(t, input)
			require.NoError(t, err)
			time.Sleep(resourcecatalog.Freshness)
			f.provider.ResolveSchemaFunc = unreadableSchema

			_, err = f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))

			require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
			assert.Empty(t, f.mutations)
		})
	})
}
