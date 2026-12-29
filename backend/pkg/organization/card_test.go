package organization

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/systemdigest"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

func TestWhatWasSaidOfTheSystemThatWasSeenIsNotSaidOfAnother(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "c", Name: "c", Target: "one"}})
	r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u1")})
	seen := r.Snapshot().Revision()
	r.Listed("acme", []Listed{{Connection: "c", Name: "c", Target: "two"}})
	r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u2")})
	r.must("ann", word("live", "Live", true))
	before := asRead(t, r.doc())

	ask := func(id string, seen uint64, steps ...Step) Result {
		t.Helper()
		result, err := r.Change(as("ann"), Change{Operation: id, Seen: seen, Steps: steps})
		require.NoError(t, err)
		return result
	}
	set := func(field string, to any) Step {
		return Step{Do: Set, At: at("c"), Field: field, Value: raw(to), Was: new(uint64(0))}
	}
	for name, step := range map[string]Step{
		"owner": set("owner", "Ann"), "note": set("note", "x"), "environment": set("environment", "production"), "importance": set("criticality", "critical"),
		"tag": {Do: AddTag, At: at("c"), Value: raw("x")}, "link": {Do: PutLink, At: at("c"), Value: raw(map[string]string{"title": "x", "address": "https://x.example"})},
	} {
		result := ask(name, seen, set("colour", "red"), step)
		require.Len(t, result.Conflicts, 1, name)
		assert.Equal(t, 1, result.Conflicts[0].Step, name)
		assert.Equal(t, DoubtReplaced, result.Conflicts[0].Doubt, name)
		assert.Equal(t, r.Snapshot().Revision(), result.Conflicts[0].Revision, name)
	}
	assert.Equal(t, before, asRead(t, r.doc()))
	assert.Empty(t, ask("look", seen, set("colour", "red"), set("icon", "rocket"), set("favourite", true)).Conflicts, "the look is of the place")
	again := ask("again", r.Snapshot().Revision(), set("owner", "Ann"))
	assert.Empty(t, again.Conflicts, "the person knows now")
}

// Without ids and authority keys nothing says that another system is there. A mark of an earlier read is still asked about when the way to it changed.
func TestAMarkOfAnEarlierReadIsAskedAboutWhenTheWayChanged(t *testing.T) {
	listed := func(one Listed) func(*rig) {
		return func(r *rig) {
			one.Connection = "c"
			r.Listed("acme", []Listed{one})
		}
	}
	web := func(url string) []link.ConnectionKey { return []link.ConnectionKey{origin(url)} }
	usual := Listed{Name: "c", Target: "one", Keys: web("https://a.example")}
	untargeted := Listed{Name: "c", Keys: web("https://a.example")}
	hidden := Listed{Name: "c", Override: systemdigest.Of("way"), Secrets: systemdigest.Of("one login")}
	otherLogin := hidden
	otherLogin.Secrets = systemdigest.Of("another login")
	signsIn := func(r *rig) { r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u1")}) }
	for name, one := range map[string]struct {
		first Listed
		// fresh says that nobody had signed in when the caller read.
		fresh bool
		then  func(*rig)
		doubt Doubt
	}{
		"another target":                   {usual, false, listed(Listed{Name: "c", Target: "two"}), DoubtUnconfirmed},
		"another target and web origin":    {usual, false, listed(Listed{Name: "c", Target: "two", Keys: web("https://b.example")}), DoubtUnconfirmed},
		"another web origin and no target": {untargeted, false, listed(Listed{Name: "c", Keys: web("https://b.example")}), DoubtUnconfirmed},
		"an override that hides it":        {usual, false, listed(Listed{Name: "c", Override: systemdigest.Of("way")}), DoubtUnconfirmed},
		"the override with another login":  {hidden, false, listed(otherLogin), DoubtUnconfirmed},
		"a rename":                         {usual, false, listed(Listed{Name: "d", Target: "one", Keys: usual.Keys}), ""},
		"the same listing again":           {usual, false, listed(usual), ""},
		"a sign-in again":                  {usual, false, signsIn, ""},
		"a sign-in again behind it":        {hidden, false, signsIn, ""},
		"the first sign-in":                {usual, true, signsIn, ""},
		"the first sign-in behind it":      {hidden, true, signsIn, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			listed(one.first)(r)
			if !one.fresh {
				signsIn(r)
			}
			seen := r.Snapshot().Revision()
			one.then(r)
			result, err := r.Change(as("ann"), Change{Operation: "mark", Seen: seen, Steps: []Step{{Do: AddTag, At: at("c"), Value: raw("x")}}})
			require.NoError(t, err)
			var doubt Doubt
			if len(result.Conflicts) != 0 {
				doubt = result.Conflicts[0].Doubt
			}
			assert.Equal(t, one.doubt, doubt)
		})
	}
}
