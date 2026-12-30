package checks_test

import (
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func wantOpenBadge(t *testing.T, got checks.Badge, count int, level severity.Severity) {
	t.Helper()
	want := checks.Badge{Count: count, Severity: level}
	if got != want {
		t.Fatalf("open badge = %+v, want %+v", got, want)
	}
}

func TestStoreOpenBadgeCountsConfirmedPartsAndRanksEffectiveSeverity(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "one")
	badge := func() checks.Badge {
		return fx.store.OpenBadge(subject.Connection, subject.Key, subject.Reference, subject.Version)
	}
	advice, failure, parts := storeCheck("advice"), storeCheck("failure"), storeCheck("parts")
	advice.Severity, advice.Declared = severity.Info, severity.Error
	failure.Severity = severity.Error
	left, right := partOf("unit", "left"), partOf("unit", "right")
	fx.apply(
		judged(subject, parts, firing(parts, left, "left"), firing(parts, right, "right")),
		fireOn(subject, advice, "advice"), fireOn(subject, failure, "failure"),
		fireOn(storeSubject(storeConnection, "two"), failure, "another subject"),
	)
	wantOpenBadge(t, badge(), 4, severity.Error)

	fx.store.SetSuppressions(storeConnection, []checks.Suppression{{
		ID: "hide", Scope: checks.SuppressByCheck, Check: failure.ID, Finding: "", Subject: "",
		Dimension: "", Value: "", Reason: checks.SuppressAcceptedRisk, Expires: time.Time{},
	}})
	wantOpenBadge(t, badge(), 3, severity.Warning)
	fx.apply(judged(subject, parts, clearing(parts, left), undecided(parts, right, check.ReasonUnavailable, "unavailable")))
	wantOpenBadge(t, badge(), 1, severity.Info)
	fx.apply(unknownOn(subject, advice, check.ReasonMissing, "missing"))
	wantOpenBadge(t, badge(), 0, "")
	subject.Version++
	fx.apply(fireOn(subject, failure, "failure"))
	wantOpenBadge(t, badge(), 0, "")
	fx.store.SetSuppressions(storeConnection, nil)
	wantOpenBadge(t, badge(), 1, severity.Error)
	fx.apply(clearOn(subject, failure))
	wantOpenBadge(t, badge(), 0, "")
}

func TestStoreOpenBadgeRequiresEachFindingToFireOnTheCurrentVersion(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "one")
	badge := func(version uint64) checks.Badge {
		return fx.store.OpenBadge(subject.Connection, subject.Key, subject.Reference, version)
	}
	first, second := storeCheck("first"), storeCheck("second")
	first.Severity = severity.Error
	fx.apply(fireOn(subject, first, "first"), fireOn(subject, second, "second"))
	previous := subject.Version
	wantOpenBadge(t, badge(previous), 2, severity.Error)

	// The source publishes its new version before the engine has judged it.
	subject.Version++
	wantOpenBadge(t, badge(subject.Version), 0, "")
	fx.apply(fireOn(subject, second, "second"))
	wantOpenBadge(t, badge(subject.Version), 1, severity.Warning)
	fx.apply(unknownOn(subject, first, check.ReasonUnavailable, "unavailable"))
	wantOpenBadge(t, badge(subject.Version), 1, severity.Warning)
	fx.apply(fireOn(subject, first, "first"))
	wantOpenBadge(t, badge(subject.Version), 2, severity.Error)
	wantOpenBadge(t, badge(previous), 0, "")
}

func TestStoreOpenBadgeWaitsForTheRelistedTypeToSettle(t *testing.T) {
	fx := newStoreFixture(t)
	subject, other := storeSubject(storeConnection, "one"), storeSubject(storeConnection, "two")
	other.Type = "type-b"
	other.Reference.Address.Type = other.Type
	badge := func(s *checks.Subject) checks.Badge {
		return fx.store.OpenBadge(s.Connection, s.Key, s.Reference, s.Version)
	}
	first, second := storeCheck("first"), storeCheck("second")
	second.Severity = severity.Error
	fx.apply(fireOn(subject, first, "one"), fireOn(subject, second, "two"), fireOn(other, first, "other"))
	fx.store.Relist(storeConnection, subject.Type)
	wantOpenBadge(t, badge(subject), 0, "")
	wantOpenBadge(t, badge(other), 1, severity.Warning)
	subject.Version++
	fx.apply(fireOn(subject, first, "confirmed"))
	wantOpenBadge(t, badge(subject), 0, "")
	fx.store.Settle(storeConnection, subject.Type)
	wantOpenBadge(t, badge(subject), 1, severity.Warning)
}

func TestStoreOpenBadgeRequiresTheAddressEvenWhenTheKeyMatches(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "one")
	zone := resourcev2.ScopeEntry{Dimension: "zone", Value: "a"}
	group := resourcev2.ScopeEntry{Dimension: "group", Value: "b"}
	subject.Reference.Address.Scope = []resourcev2.ScopeEntry{zone, group}
	fx.apply(fireOn(subject, storeCheck("rule"), "one"))
	badge := func(ref resourcev2.ResourceReference) checks.Badge {
		return fx.store.OpenBadge(subject.Connection, subject.Key, ref, subject.Version)
	}
	reordered := subject.Reference
	reordered.Address.Scope = []resourcev2.ScopeEntry{group, zone}
	wantOpenBadge(t, badge(reordered), 1, severity.Warning)
	wantOpenBadge(t, fx.store.OpenBadge(subject.Connection, "other", subject.Reference, subject.Version), 0, "")

	for _, tc := range []struct {
		name   string
		change func(*resourcev2.ResourceAddress)
	}{
		{"provider", func(a *resourcev2.ResourceAddress) { a.Provider = "other" }},
		{"authority", func(a *resourcev2.ResourceAddress) { a.Authority = "other" }},
		{"type", func(a *resourcev2.ResourceAddress) { a.Type = "other" }},
		{"id", func(a *resourcev2.ResourceAddress) { a.ID = "other" }},
		{"missing dimension", func(a *resourcev2.ResourceAddress) { a.Scope = []resourcev2.ScopeEntry{zone} }},
		{"scope value", func(a *resourcev2.ResourceAddress) {
			a.Scope = []resourcev2.ScopeEntry{zone, {Dimension: group.Dimension, Value: "other"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := subject.Reference
			tc.change(&ref.Address)
			wantOpenBadge(t, badge(ref), 0, "")
		})
	}
}

func TestStoreOpenBadgeDoesNotFollowAReusedKeyAcrossIncarnations(t *testing.T) {
	fx := newStoreFixture(t)
	subject := storeSubject(storeConnection, "one")
	old, next := "old", "next"
	subject.Reference.Incarnation = &old
	previous := subject.Reference
	first, second := storeCheck("first"), storeCheck("second")
	first.Severity = severity.Error
	badge := func(ref resourcev2.ResourceReference) checks.Badge {
		return fx.store.OpenBadge(subject.Connection, subject.Key, ref, subject.Version)
	}
	fx.apply(fireOn(subject, first, "first"), fireOn(subject, second, "second"))
	wantOpenBadge(t, badge(previous), 2, severity.Error)
	subject.Reference.Incarnation = nil
	wantOpenBadge(t, badge(subject.Reference), 0, "")
	subject.Reference.Incarnation = &next
	wantOpenBadge(t, badge(subject.Reference), 0, "")
	fx.store.Gone(subject.Connection, subject.Key)
	wantOpenBadge(t, badge(previous), 0, "")
	previousVersion := subject.Version
	subject.Version++
	fx.apply(fireOn(subject, second, "reopened"))
	wantOpenBadge(t, badge(previous), 0, "")
	wantOpenBadge(t, fx.store.OpenBadge(subject.Connection, subject.Key, subject.Reference, previousVersion), 0, "")
	wantOpenBadge(t, badge(subject.Reference), 1, severity.Warning)
	reopened := fx.one(t, checks.Query{})
	if reopened.ID != check.Fingerprint(second.Plugin, second.ID, second.Major, subject.Key, nil) || reopened.Count != 2 {
		t.Fatalf("lost finding history on recreation: id %q, opened %d times", reopened.ID, reopened.Count)
	}
}

func TestEngineOpenBadgeIsLocalToAnObservedConnection(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		ref := resourcev2.ResourceReference{
			Address:     resourcev2.ResourceAddress{Provider: demo, Authority: "", Type: widgetType, Scope: nil, ID: "shared"},
			Incarnation: nil,
		}
		versions := make(map[string]uint64)
		badge := func(c checks.Connection) checks.Badge {
			return r.engine.OpenBadge(c.ID, ref.Address.ID, ref, versions[c.ID])
		}
		for _, c := range []checks.Connection{connA(), connB()} {
			r.inputs.Replace(c, widgetType, object("shared", "failed"))
			err := r.inputs.Subjects(t.Context(), c, widgetType, func(batch []checks.Subject) bool {
				versions[c.ID] = batch[0].Version
				return false
			})
			if err != nil {
				t.Fatal(err)
			}
			wantOpenBadge(t, badge(c), 0, "")
			r.observe(t, c)
			wantOpenBadge(t, badge(c), 1, severity.Warning)
			wantOpenBadge(t, r.engine.OpenBadge(c.ID, ref.Address.ID, ref, versions[c.ID]+1), 0, "")
		}
		r.inputs.Reset(connA(), widgetType)
		wantOpenBadge(t, badge(connA()), 0, "")
		wantOpenBadge(t, badge(connB()), 1, severity.Warning)
		r.inputs.Replace(connA(), widgetType, object("shared", "failed"))
		wantOpenBadge(t, badge(connA()), 1, severity.Warning)
		r.engine.Forget(connA().ID)
		wantOpenBadge(t, badge(connA()), 0, "")
		wantOpenBadge(t, badge(connB()), 1, severity.Warning)
		if err := r.engine.Close(); err != nil {
			t.Fatal(err)
		}
		wantOpenBadge(t, badge(connB()), 0, "")
	})
}
