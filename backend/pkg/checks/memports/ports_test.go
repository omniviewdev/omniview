package memports_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// recorder is an InputSink that notes what it was told.
type recorder struct {
	events []string
	mutate bool
}

func (r *recorder) Upsert(typ string, subjects []checks.Subject) {
	for i := range subjects {
		r.events = append(r.events, "upsert "+typ+" "+subjects[i].Key+" v"+string(rune('0'+subjects[i].Version)))
		if r.mutate {
			value, _ := subjects[i].Facts.Lookup("status")
			*value.String = "changed by the engine"
		}
	}
}

func (r *recorder) Remove(typ string, keys []string) {
	r.events = append(r.events, "remove "+typ+" "+keys[0])
}

func (r *recorder) Snapshot(typ string, subjects []checks.Subject) {
	r.events = append(r.events, "snapshot "+typ+" "+string(rune('0'+len(subjects))))
}

func (r *recorder) Reset(typ string) { r.events = append(r.events, "reset "+typ) }
func (r *recorder) Partial(typ string, subjects []checks.Subject) {
	r.Snapshot(typ, subjects)
	r.events[len(r.events)-1] = "part of " + r.events[len(r.events)-1]
}
func (r *recorder) Schema(typ string) { r.events = append(r.events, "schema "+typ) }

func conn() checks.Connection { return checks.Connection{ID: "c", Provider: "p"} }

func obj(key, status string) memports.Object {
	return memports.Object{
		Key: key, Durable: false, Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact(status)},
		Body: nil, BodyRevision: "", Sensitive: false,
	}
}

func TestInputsDeliverWhatChangedAndKeepTheVersionWhenOnlyTheBodyDid(t *testing.T) {
	in := memports.NewInputs()
	in.Replace(conn(), "t", obj("a", "ok"), obj("b", "ok"))
	sink := new(recorder)
	stop, err := in.Observe(context.Background(), conn(), []checks.Want{{Type: "t", Body: false}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	in.Put(conn(), "t", obj("a", "ok"))
	in.Put(conn(), "t", obj("a", "bad"))
	withBody := obj("a", "bad")
	withBody.Body = &resourcev2.Value{Kind: "string", String: "x"}
	withBody.BodyRevision = "1"
	in.Put(conn(), "t", withBody)
	in.Remove(conn(), "t", "b")
	in.Reset(conn(), "t")
	in.SetSchema(conn(), "t", eval.Env{}, nil)
	in.Put(conn(), "other", obj("z", "ok"))
	stop()
	in.Put(conn(), "t", obj("c", "ok"))
	want := []string{"snapshot t 2", "upsert t a v3", "upsert t a v3", "remove t b", "reset t", "schema t"}
	if !slices.Equal(sink.events, want) {
		t.Fatalf("events = %v, want %v", sink.events, want)
	}
	var keys []string
	scanErr := in.Subjects(context.Background(), conn(), "t", func(batch []checks.Subject) bool {
		for i := range batch {
			keys = append(keys, batch[i].Key)
		}
		return true
	})
	if scanErr != nil || !slices.Equal(keys, []string{"a", "c"}) {
		t.Fatalf("Subjects = %v, %v, want a and c", keys, scanErr)
	}
}

func TestInputsFindWhatTheEngineChanged(t *testing.T) {
	in := memports.NewInputs()
	sink := &recorder{mutate: true}
	if _, err := in.Observe(context.Background(), conn(), []checks.Want{{Type: "*", Body: false}}, sink); err != nil {
		t.Fatal(err)
	}
	in.Put(conn(), "t", obj("a", "ok"))
	if got := in.Violations(); len(got) != 1 {
		t.Fatalf("violations = %v, want one for the object a", got)
	}
	// The source's own copy was not touched: the next object is judged on what the test put.
	in.Put(conn(), "t", obj("a", "bad"))
	if got := in.Violations(); len(got) != 2 {
		t.Fatalf("violations = %v, want one for each call that changed an object", got)
	}
}

func TestSettingsFollowTheMaturityOfACheck(t *testing.T) {
	s := memports.NewSettings()
	ask := func(m check.Maturity) bool {
		got, err := s.Check(context.Background(), "c", checks.CheckInfo{ID: "x", Maturity: m})
		if err != nil {
			t.Fatal(err)
		}
		return got.Enabled
	}
	if !ask(check.MaturityStable) || ask(check.MaturityIncubating) || ask(check.MaturitySandbox) {
		t.Fatal("the defaults are not stable on, incubating and sandbox off")
	}
	var told []string
	stop, err := s.Watch(context.Background(), func(connection string) { told = append(told, connection) })
	if err != nil {
		t.Fatal(err)
	}
	s.SetDeveloperMode(true)
	if !ask(check.MaturitySandbox) || ask(check.MaturityIncubating) {
		t.Fatal("developer mode does not turn on sandbox checks alone")
	}
	s.Enable("c", "x", false)
	s.SetParams("c", "x", map[string]json.RawMessage{"n": json.RawMessage(`1`)})
	got, _ := s.Check(context.Background(), "c", checks.CheckInfo{ID: "x", Maturity: check.MaturityStable})
	if got.Enabled || string(got.Params["n"]) != "1" {
		t.Fatalf("settings = %+v, want off with the parameter", got)
	}
	stop()
	s.Touch("c")
	if !slices.Equal(told, []string{"", "c", "c"}) {
		t.Fatalf("watcher was told %q, want developer mode, then the two changes of c, and nothing after it stopped", told)
	}
	failure := errors.New("gone")
	s.Fail(failure)
	if _, failed := s.Check(context.Background(), "c", checks.CheckInfo{ID: "x", Maturity: check.MaturityStable}); !errors.Is(failed, failure) {
		t.Fatalf("Check after Fail = %v", failed)
	}
}

func TestRedactorWithholdsAndFailsByName(t *testing.T) {
	r := memports.NewRedactor()
	r.Withhold("secret")
	r.Fail("broken")
	if got, err := r.Redact(context.Background(), nil, "plain", json.RawMessage(`1`)); err != nil || string(got) != "1" {
		t.Fatalf("plain = %s, %v", got, err)
	}
	if _, err := r.Redact(context.Background(), nil, "secret", json.RawMessage(`1`)); !errors.Is(err, checks.ErrWithheld) {
		t.Fatalf("secret = %v, want ErrWithheld", err)
	}
	if _, err := r.Redact(context.Background(), nil, "broken", json.RawMessage(`1`)); err == nil || errors.Is(err, checks.ErrWithheld) {
		t.Fatalf("broken = %v, want an error that is not ErrWithheld", err)
	}
	if got := r.Asked(); !slices.Equal(got, []string{"plain", "secret", "broken"}) {
		t.Fatalf("asked = %v", got)
	}
}

// A version says that what a check reads of an object changed, and when it was made is part of that.
func TestAnObjectMadeAtAnotherTimeHasANewVersion(t *testing.T) {
	for name, deliver := range map[string]func(*memports.Inputs, memports.Object){
		"put":     func(in *memports.Inputs, o memports.Object) { in.Put(conn(), "t", o) },
		"replace": func(in *memports.Inputs, o memports.Object) { in.Replace(conn(), "t", o) },
	} {
		t.Run(name, func(t *testing.T) {
			in := memports.NewInputs()
			in.Replace(conn(), "t", obj("a", "ok"))
			versions := func() uint64 {
				var version uint64
				if err := in.Subjects(context.Background(), conn(), "t", func(batch []checks.Subject) bool {
					version = batch[0].Version
					return true
				}); err != nil {
					t.Fatal(err)
				}
				return version
			}
			before := versions()
			made := obj("a", "ok")
			made.Created = time.Date(2001, time.February, 3, 4, 5, 6, 0, time.UTC)

			deliver(in, made)

			if after := versions(); after == before {
				t.Errorf("version %d of an object made at another time", after)
			}
		})
	}
}
