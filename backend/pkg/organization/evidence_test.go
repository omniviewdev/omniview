package organization

import (
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/systemdigest"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

const (
	spkiOne   = "1111111111111111111111111111111111111111111111111111111111111111"
	spkiTwo   = "2222222222222222222222222222222222222222222222222222222222222222"
	spkiThree = "3333333333333333333333333333333333333333333333333333333333333333"
)

func origin(url string) link.ConnectionKey {
	return link.ConnectionKey{Kind: link.KindHTTPOrigin, Value: url}
}

func spki(sum string) link.ConnectionKey {
	return link.ConnectionKey{Kind: link.KindX509SPKI, Value: sum}
}

func cluster(uid string) link.ConnectionKey {
	return link.ConnectionKey{Kind: link.KindK8sCluster, Value: uid}
}

// said is what a sighting holds, in the words of the test that made it. words are the texts that its digests may be of.
func said(s Sighting, words ...string) string {
	name := func(d systemdigest.Digest) string {
		for _, w := range words {
			if systemdigest.Of(w) == d {
				return w
			}
		}
		return "?"
	}
	out := []string{"target="}
	if !s.Target.IsZero() {
		out[0] += name(s.Target)
	}
	for _, k := range s.Keys {
		out = append(out, k.Kind+"="+name(k.Digest))
	}
	if s.Loopback {
		out = append(out, "loopback")
	}
	if s.Hidden {
		out = append(out, "hidden")
	}
	for _, k := range s.Exclusive {
		out = append(out, "id:"+k.Kind+"="+name(k.Digest))
	}
	if s.Last == 0 {
		out = append(out, "present")
	}
	return strings.Join(out, " ")
}

// saw is everything that is stored of a connection, in order.
func (r *rig) saw(connection string) []string {
	words := []string{"t1", "t2", "t3", "https://a.example.com", "https://b.example.com", spkiOne, spkiTwo, "u1", "u2", "012345678901", "arn:aws:iam::012345678901:role/x", "default"}
	var out []string
	for _, s := range r.doc().Addresses[*at(connection)].Seen {
		out = append(out, said(s, words...))
	}
	return out
}

// Each listing is told after the one before it. What is stored after the last one is all that a later build will ever know.
func TestWhatIsStoredForEachKindOfListing(t *testing.T) {
	const a, b = "https://a.example.com", "https://b.example.com"
	keyA, keyB := " http.origin="+a, " http.origin="+b
	one, two := " x509.spki="+spkiOne, " x509.spki="+spkiTwo
	lists := func(target string, keys ...link.ConnectionKey) func(*rig) {
		return func(r *rig) { r.Listed("acme", []Listed{{Connection: "c", Target: target, Keys: keys}}) }
	}
	hides := func(way string) func(*rig) {
		return func(r *rig) { r.Listed("acme", []Listed{{Connection: "c", Override: systemdigest.Of(way)}}) }
	}
	gone := func(r *rig) { r.Listed("acme", nil) }
	signIn := func(keys ...link.ConnectionKey) func(*rig) {
		return func(r *rig) { r.SystemSeen("acme", "c", keys) }
	}
	account, arn := link.ConnectionKey{Kind: link.KindAWSAccount, Value: "012345678901"}, link.ConnectionKey{Kind: link.KindAWSARN, Value: "arn:aws:iam::012345678901:role/x"}
	for name, c := range map[string]struct {
		do   []func(*rig)
		want []string
	}{
		"nothing said":               {[]func(*rig){lists("")}, []string{"target= present"}},
		"a target":                   {[]func(*rig){lists("t1")}, []string{"target=t1 present"}},
		"an authority and an origin": {[]func(*rig){lists("t1", spki(spkiOne), origin(a))}, []string{"target=t1" + keyA + one + " present"}},
		"every authority":            {[]func(*rig){lists("t1", spki(spkiTwo), spki(spkiOne))}, []string{"target=t1" + one + two + " present"}},
		"keys without a target":      {[]func(*rig){lists("", origin(a))}, []string{"target=" + keyA + " present"}},
		"an account of a profile":    {[]func(*rig){lists("", account)}, []string{"target= aws.account=012345678901 present"}},

		"an origin that its kind writes otherwise": {[]func(*rig){lists("t1", origin("HTTPS://A.example.com:443/path"))}, []string{"target=t1" + keyA + " present"}},
		"a value that its kind refuses":            {[]func(*rig){lists("t1", spki("abc"), origin("nothing"))}, []string{"target=t1 present"}},
		"a kind that nobody knows":                 {[]func(*rig){lists("t1", link.ConnectionKey{Kind: "acme.serial", Value: "7"})}, []string{"target=t1 present"}},

		"the same again":                         {[]func(*rig){lists("t1", spki(spkiOne)), lists("t1", spki(spkiOne))}, []string{"target=t1" + one + " present"}},
		"the same keys in another order":         {[]func(*rig){lists("t1", spki(spkiOne), origin(a)), lists("t1", origin(a), spki(spkiOne))}, []string{"target=t1" + keyA + one + " present"}},
		"another target":                         {[]func(*rig){lists("t1", spki(spkiOne)), lists("t2", spki(spkiOne))}, []string{"target=t1" + one, "target=t2" + one + " present"}},
		"another key":                            {[]func(*rig){lists("t1", spki(spkiOne)), lists("t1", spki(spkiTwo))}, []string{"target=t1" + one, "target=t1" + two + " present"}},
		"a key more":                             {[]func(*rig){lists("t1", spki(spkiOne)), lists("t1", spki(spkiOne), origin(b))}, []string{"target=t1" + one, "target=t1" + keyB + one + " present"}},
		"a target that is known later":           {[]func(*rig){lists("", origin(a)), lists("t1", origin(a))}, []string{"target=" + keyA, "target=t1" + keyA + " present"}},
		"a target that is no longer said":        {[]func(*rig){lists("t1", origin(a)), lists("", origin(a))}, []string{"target=t1" + keyA + " present"}},
		"keys that are no longer said":           {[]func(*rig){lists("t1", origin(a)), lists("t1")}, []string{"target=t1" + keyA + " present"}},
		"one of two keys that is no longer said": {[]func(*rig){lists("t1", spki(spkiOne), spki(spkiTwo)), lists("t1", spki(spkiOne))}, []string{"target=t1" + one + two + " present"}},
		"nothing said any more":                  {[]func(*rig){lists("t1", origin(a)), lists("")}, []string{"target=t1" + keyA + " present"}},
		"fewer keys, and no target":              {[]func(*rig){lists("", spki(spkiOne), spki(spkiTwo)), lists("", spki(spkiOne))}, []string{"target=" + one + two, "target=" + one + " present"}},
		"an origin on this machine":              {[]func(*rig){lists("t1", origin("https://127.0.0.1:41000"), spki(spkiOne)), lists("t1", spki(spkiOne)), lists("t1", origin("https://127.0.0.1:42000"), spki(spkiOne))}, []string{"target=t1" + one + " loopback present"}},
		"an origin that comes here":              {[]func(*rig){lists("t1", origin(a)), lists("t1", origin("https://localhost"))}, []string{"target=t1" + keyA, "target=t1 loopback present"}},
		"only an origin on this one":             {[]func(*rig){lists(""), lists("", origin("https://localhost"))}, []string{"target=", "target= loopback present"}},

		"a profile that hides the system":               {[]func(*rig){lists("t1", origin(a)), hides("one")}, []string{"target=t1" + keyA, "target= hidden present"}},
		"a sign-in behind a profile is of nobody known": {[]func(*rig){lists("t1", origin(a)), hides("one"), signIn(cluster("u2")), hides("one")}, []string{"target=t1" + keyA, "target= hidden", "target= hidden id:k8s.cluster=u2 present"}},
		"the same profile, with other secrets": {[]func(*rig){hides("one"), signIn(cluster("u2")), func(r *rig) {
			r.Listed("acme", []Listed{{Connection: "c", Override: systemdigest.Of("one"), Secrets: systemdigest.Of("other")}})
		}}, []string{"target= hidden", "target= hidden id:k8s.cluster=u2", "target= hidden present"}},
		"another profile after it":                      {[]func(*rig){lists("t1"), hides("one"), signIn(cluster("u2")), hides("two")}, []string{"target=t1", "target= hidden", "target= hidden id:k8s.cluster=u2", "target= hidden present"}},
		"the profile is taken back":                     {[]func(*rig){lists("t1"), signIn(cluster("u1")), hides("one"), signIn(cluster("u2")), lists("t1")}, []string{"target=t1", "target=t1 id:k8s.cluster=u1", "target= hidden", "target= hidden id:k8s.cluster=u2", "target=t1 present"}},
		"a profile over a connection that says nothing": {[]func(*rig){lists(""), hides("one"), signIn(cluster("u2")), lists("")}, []string{"target=", "target= hidden", "target= hidden id:k8s.cluster=u2", "target= present"}},

		"another key where the target is not said": {[]func(*rig){lists("t1", spki(spkiOne)), lists("", spki(spkiTwo))}, []string{"target=t1" + one, "target=" + two + " present"}},
		"gone":                             {[]func(*rig){lists("t1"), gone}, []string{"target=t1 present"}},
		"gone and back":                    {[]func(*rig){lists("t1"), gone, lists("t1")}, []string{"target=t1 present"}},
		"gone, and back at another system": {[]func(*rig){lists("t1"), gone, lists("t2")}, []string{"target=t1", "target=t2 present"}},
		"back at an earlier system":        {[]func(*rig){lists("t1"), lists("t2"), lists("t1")}, []string{"target=t1", "target=t2", "target=t1 present"}},
		"back at the second of three":      {[]func(*rig){lists("t1"), lists("t2"), lists("t3"), lists("t2")}, []string{"target=t1", "target=t2", "target=t3", "target=t2 present"}},

		"a sign-in":                                  {[]func(*rig){lists("t1"), signIn(cluster("u1"))}, []string{"target=t1", "target=t1 id:k8s.cluster=u1 present"}},
		"a sign-in again":                            {[]func(*rig){lists("t1"), signIn(cluster("u1")), signIn(cluster("u1"))}, []string{"target=t1", "target=t1 id:k8s.cluster=u1 present"}},
		"a sign-in, and the listing after it":        {[]func(*rig){lists("t1"), signIn(cluster("u1")), lists("t1")}, []string{"target=t1", "target=t1 id:k8s.cluster=u1 present"}},
		"a sign-in that reads another id":            {[]func(*rig){lists("t1"), signIn(cluster("u1")), signIn(cluster("u2"))}, []string{"target=t1", "target=t1 id:k8s.cluster=u1", "target=t1 id:k8s.cluster=u2 present"}},
		"a sign-in that reads nothing":               {[]func(*rig){lists("t1"), signIn(cluster("u1")), signIn()}, []string{"target=t1", "target=t1 id:k8s.cluster=u1 present"}},
		"a sign-in that reads one id more":           {[]func(*rig){lists("t1"), signIn(account), signIn(arn)}, []string{"target=t1", "target=t1 id:aws.account=012345678901", "target=t1 id:aws.account=012345678901 id:aws.arn=arn:aws:iam::012345678901:role/x present"}},
		"an id does not follow to another target":    {[]func(*rig){lists("t1"), signIn(cluster("u1")), lists("t2")}, []string{"target=t1", "target=t1 id:k8s.cluster=u1", "target=t2 present"}},
		"an id stays with its target":                {[]func(*rig){lists("t1", spki(spkiOne)), signIn(cluster("u1")), lists("t1", spki(spkiTwo))}, []string{"target=t1" + one, "target=t1" + one + " id:k8s.cluster=u1", "target=t1" + two + " id:k8s.cluster=u1 present"}},
		"an id is not of a system without a target":  {[]func(*rig){lists("", spki(spkiOne)), signIn(cluster("u1")), lists("", spki(spkiTwo))}, []string{"target=" + one, "target=" + one + " id:k8s.cluster=u1", "target=" + two + " present"}},
		"an id read before the first listing":        {[]func(*rig){signIn(cluster("u1")), lists("t1")}, []string{"target= id:k8s.cluster=u1", "target=t1 present"}},
		"an id read after a move is not of the past": {[]func(*rig){lists("t1"), lists("t2"), signIn(cluster("u2")), lists("t1")}, []string{"target=t1", "target=t2", "target=t2 id:k8s.cluster=u2", "target=t1 present"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			for _, do := range c.do {
				do(r)
			}
			assert.Equal(t, c.want, r.saw("c"))
			r.restart()
			assert.Equal(t, c.want, r.saw("c"), "after a restart")
		})
	}
}

// An origin on this machine names no system: whatever listens there today has it.
func TestAnOriginOnThisMachineIsNotStored(t *testing.T) {
	for url, kept := range map[string]bool{
		"https://127.0.0.1:41000": false, "https://127.8.8.8": false, "https://localhost:6443": false, "https://kind.localhost": false, "https://[::1]:6443": false,
		"https://0.0.0.0:6443": false, "https://[::]:6443": false, "https://[::ffff:127.0.0.1]:6443": false,
		"https://192.168.49.2:8443": true, "https://10.0.0.1": true, "https://localhost.example.com": true, "https://notlocalhost:1": true,
	} {
		digests, loopback := digestsOf([]link.ConnectionKey{origin(url)})
		assert.Len(t, digests, map[bool]int{false: 0, true: 1}[kept], url)
		assert.Equal(t, !kept, loopback, "%s: it is stored that it was one", url)
	}
}

func TestAListingThatSaysNothingNewWritesNothing(t *testing.T) {
	r := newRig(t)
	listing := []Listed{{Connection: "c", Name: "prod", Former: []string{"was-c"}, Target: "t1", Keys: []link.ConnectionKey{spki(spkiOne)}}}
	r.Listed("acme", listing)
	before := r.Snapshot()
	r.version = "2.0.0"
	r.Listed("acme", listing)
	r.Listed("acme", nil)
	r.Listed("acme", listing)
	assert.Same(t, before, r.Snapshot())
	assert.Equal(t, "1.0.0", r.doc().Addresses[*at("c")].Seen[0].PluginVersion)
}

func TestASightingSaysWhichVersionOfThePluginSaidItFirst(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "c", Target: "t1"}})
	r.version = "2.0.0"
	r.Listed("acme", []Listed{{Connection: "c", Target: "t1"}})
	r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u1")})
	r.version = "3.0.0"
	r.Listed("acme", []Listed{{Connection: "c", Target: "t2"}})
	r.restart()
	var versions []string
	for _, s := range r.doc().Addresses[*at("c")].Seen {
		versions = append(versions, s.PluginVersion)
	}
	assert.Equal(t, []string{"1.0.0", "2.0.0", "3.0.0"}, versions)
}

func TestTheNamesOfAConnectionAreKept(t *testing.T) {
	r := newRig(t)
	list := func(name string, former ...string) {
		r.Listed("acme", []Listed{{Connection: "c", Name: name, Former: former, Target: "t1"}})
	}
	given := func() []string { return r.doc().Addresses[*at("c")].Given }
	list("prod", "was-1")
	list("prod-eu", "was-1", "was-2")
	list("", "")
	list("\xff")
	assert.Equal(t, []string{"was-1", "prod", "was-2", "prod-eu"}, given())
	assert.Len(t, r.saw("c"), 1, "a name is no other system")
	for i := range 2 * keptNames {
		list(fmt.Sprint("name-", i))
	}
	assert.Len(t, given(), keptNames)
	assert.Equal(t, []string{"was-1", "prod", "was-2", "prod-eu", "name-0"}, given()[:5], "the first ones stay")
	full := r.Snapshot()
	list("one more")
	list("one more")
	assert.Same(t, full, r.Snapshot())
}

func TestEvidenceIsOfAPluginAndAConnection(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "x/y", Target: "t1"}, {Connection: "z", Target: "t1"}})
	r.Listed("other", []Listed{{Connection: "x/y", Target: "t2"}})
	r.restart()
	require.Len(t, r.doc().Addresses, 3)
	assert.Equal(t, systemdigest.Of("t2"), r.doc().Addresses[AddressKey{Plugin: "other", Connection: "x/y"}].Seen[0].Target)
	assert.Equal(t, systemdigest.Of("t1"), r.doc().Addresses[AddressKey{Plugin: "acme", Connection: "x/y"}].Seen[0].Target)
	assert.Empty(t, r.doc().Things, "evidence makes no card")
}

func TestARemovalPutsACardAwayAndErasesNothing(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "c", Target: "t1"}, {Connection: "plain", Target: "t2"}})
	r.must("ann", word("prod", "Production", true))
	r.must("ann", r.sets("c", "environment", "prod"))
	seen, marks := r.saw("c"), r.marks("c")

	require.NoError(t, r.Removed("acme", "c")())
	require.NoError(t, r.Removed("acme", "plain")(), "one without a card")
	r.restart()

	thing, there := r.Snapshot().Thing(r.thing("c"))
	require.True(t, there, "the card keeps its address")
	assert.False(t, thing.PutAway.IsZero())
	assert.Equal(t, seen, r.saw("c"))
	assert.Equal(t, marks.Environment, r.marks("c").Environment)
	assert.Len(t, r.saw("plain"), 1)
	assert.Len(t, r.doc().Things, 1)
}

func presentAt(a Address, revision uint64) []string {
	var out []string
	for _, s := range a.Seen {
		if s.presentAt(revision) {
			out = append(out, s.Target.Hex())
		}
	}
	return out
}

// Nothing goes for its age, or because nobody seems to need it: neither of a connection that is listed, nor of one that is gone.
func TestEverythingStaysBelowTheLimits(t *testing.T) {
	r := newRig(t)
	for i := range 100 {
		r.Listed("acme", []Listed{{Connection: "c", Target: fmt.Sprint("system-", i)}, {Connection: fmt.Sprint("short-lived-", i), Target: "t1"}})
	}
	r.Listed("acme", many("then", 0, 1100))
	r.Listed("acme", nil)
	r.restart()
	assert.Len(t, r.saw("c"), 100)
	assert.Len(t, r.doc().Addresses, 1201)
	assert.Zero(t, r.doc().Dropped)
	assert.Empty(t, r.log.told())
}

func many(prefix string, from, to int) []Listed {
	out := make([]Listed, 0, to-from)
	for i := from; i < to; i++ {
		out = append(out, Listed{Connection: fmt.Sprintf("%s-%05d", prefix, i), Target: fmt.Sprint(prefix, i)})
	}
	return out
}

func TestTheTimeAwayIsNoTimeThere(t *testing.T) {
	r := newRig(t)
	list := func(target string) { r.Listed("acme", []Listed{{Connection: "c", Target: target}}) }
	list("dev")
	r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u1")})
	list("prod")
	r.must("ann", word("prod", "Production", true))
	marked := r.must("ann", r.sets("c", "environment", "prod"))
	list("dev")
	r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u1")})
	there := []string{systemdigest.Of("prod").Hex()}
	assert.Equal(t, there, presentAt(r.doc().Addresses[*at("c")], marked.Revision))
	assert.Contains(t, r.saw("c"), "target=? id:k8s.cluster=u1", "the id that was read is still known")
}

func TestTheSystemsOfOneConnectionAreBoundedAndThatIsTold(t *testing.T) {
	r := newRig(t)
	systems := 0
	list := func(n int) {
		for range n {
			r.Listed("acme", []Listed{{Connection: "c", Target: fmt.Sprint("t", systems)}})
			systems++
		}
	}
	names := func(revision uint64) []string { return presentAt(r.doc().Addresses[*at("c")], revision) }
	list(5)
	r.must("ann", word("prod", "Production", true))
	// The undo of the undo brings back a card that is in no row meanwhile, with the time at which its environment was said.
	marked := r.must("ann", r.sets("c", "environment", "prod"))
	require.NoError(t, r.undoes("ann", marked.Revision))
	undone := r.Snapshot().Revision()
	require.Empty(t, r.doc().Things)
	list(maxSightings - 5)
	assert.Zero(t, r.doc().Addresses[*at("c")].Dropped)
	list(20)
	a := r.doc().Addresses[*at("c")]
	assert.Len(t, a.Seen, maxSightings)
	assert.Equal(t, uint64(20), a.Dropped)
	require.NoError(t, r.undoes("ann", undone))
	require.Equal(t, marked.Revision, r.marks("c").Environment.Stamp.Said)
	assert.Equal(t, []string{systemdigest.Of("t4").Hex()}, names(marked.Revision))
	r.restart()
	assert.Equal(t, uint64(20), r.doc().Addresses[*at("c")].Dropped)
	r.Close()
	assert.Equal(t, []string{"acme " + overStored}, r.log.told())
}

// A profile of a person is there at each start, and says nothing new then.
func TestARestartAddsNothingToAProfileThatHidesItsSystem(t *testing.T) {
	r := newRig(t)
	hides := func(way string) {
		r.Listed("acme", []Listed{{Connection: "c", Override: systemdigest.Of(way), Secrets: systemdigest.Of("secret")}})
	}
	want := []string{"target= hidden", "target= hidden id:k8s.cluster=u1 present"}
	for range 3 {
		hides("one")
		r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u1")})
		assert.Equal(t, want, r.saw("c"))
		r.restart()
	}
	hides("two")
	hides("one")
	assert.Equal(t, []string{want[0], "target= hidden id:k8s.cluster=u1", "target= hidden", "target= hidden present"}, r.saw("c"), "the time between is no time there")
}

func (r *rig) held(plugin string) int {
	n := 0
	for key, a := range r.doc().Addresses {
		if plugin == "" || key.Plugin == plugin {
			n += len(a.Seen)
		}
	}
	return n
}

func (r *rig) holds(plugin, connection string) bool {
	_, there := r.doc().Addresses[AddressKey{Plugin: plugin, Connection: connection}]
	return there
}

func TestTheStoreIsBoundedAndThatIsTold(t *testing.T) {
	r := newRig(t)
	prod := Listed{Connection: "prod", Target: "t1"}
	r.Listed("acme", []Listed{{Connection: "alike", Target: "t1"}, {Connection: "a-card", Target: "x"}, {Connection: "other", Target: "y"}, {Connection: "later", Target: "z"}, prod})
	r.must("ann", word("prod", "Production", true))
	r.must("ann", r.sets("prod", "environment", "prod"))
	r.must("ann", r.sets("a-card", "note", "x"))
	rest := append(many("c", 0, maxStored-5), prod)
	r.Listed("acme", rest)
	require.Equal(t, maxStored, r.held(""))
	require.Zero(t, r.doc().Dropped)

	r.Listed("other", many("d", 0, 1))
	assert.False(t, r.holds("acme", "later"), "of what is gone and has nothing in common with a card, the oldest, and the first by name")
	r.Listed("other", many("d", 0, 2))
	assert.False(t, r.holds("acme", "other"))
	r.Listed("other", many("d", 0, 5))
	assert.Equal(t, 5, r.held("other"), "what the plugin over its share still lists goes for a plugin that is not")
	assert.True(t, r.holds("acme", "alike"), "of another plugin, nothing goes that has something in common with a card")
	assert.True(t, r.holds("acme", "a-card"))
	assert.Equal(t, uint64(5), r.doc().Dropped)
	assert.Equal(t, maxStored, r.held(""))

	// A plugin over its share takes from itself: for something new only what it lists no more, for what a card needs also what it lists.
	r.Listed("acme", slices.Clone(rest))
	assert.False(t, r.holds("acme", "alike"), "gone, and its own")
	assert.Equal(t, 5, r.held("other"))
	rest[100].Target = "moved"
	r.Listed("acme", slices.Clone(rest))
	assert.Equal(t, []string{"target=? present"}, r.saw("c-00100"), "one that grows gives its own oldest")
	assert.Equal(t, uint64(1), r.doc().Addresses[*at("c-00100")].Dropped)
	for i := range 3 {
		rest[len(rest)-1].Target = fmt.Sprint("moved-", i)
		r.Listed("acme", slices.Clone(rest))
	}
	assert.Len(t, r.saw("prod"), 4, "a card keeps all")
	assert.Equal(t, uint64(1), r.doc().Addresses[*at("prod")].Dropped, "for the one that was like it")
	assert.Equal(t, maxStored, r.held(""))

	// One that was not taken and gets a card is: a mark needs the system that was there when it was said.
	missing := slices.IndexFunc(rest, func(l Listed) bool { return !r.holds("acme", l.Connection) })
	require.GreaterOrEqual(t, missing, 0)
	marked := r.must("ann", r.sets(rest[missing].Connection, "environment", "prod"))
	assert.Len(t, presentAt(r.doc().Addresses[*at(rest[missing].Connection)], marked.Revision), 1)

	full := r.Snapshot()
	r.Listed("acme", slices.Clone(rest))
	r.Listed("acme", slices.Clone(rest))
	assert.Same(t, full, r.Snapshot())
	r.Uninstalled("other")
	r.Listed("acme", slices.Clone(rest))
	assert.Zero(t, r.held("other"), "they are taken when there is room, also by the same listing")
	dropped := r.doc().Dropped
	r.restart()
	assert.Equal(t, dropped, r.doc().Dropped)
	r.Close()
	assert.Equal(t, []string{"acme " + overStored, "acme " + overAddresses, "acme " + overAlike, "other " + overStored}, r.log.told(), "each once")
}

func TestAPluginThatIsNotInstalledHoldsNoRoom(t *testing.T) {
	r := newRig(t)
	filled := append(many("c", 0, maxStored-1), Listed{Connection: "prod", Target: "t1"})
	filled[7].Target = "t1"
	r.Listed("acme", filled)
	r.must("ann", word("prod", "Production", true))
	r.must("ann", r.sets("prod", "environment", "prod"))
	r.restart()
	r.Installed(func(plugin string) bool { return plugin == "other" })
	r.Listed("other", many("d", 0, maxStored))
	assert.Equal(t, 1, r.held("acme"))
	assert.True(t, r.holds("acme", "prod"), "what a mark names stays, and not what is like it")
	assert.Equal(t, maxStored, r.held(""))

	r.Listed("acme", filled[:3])
	r.Uninstalled("other")
	r.Listed("acme", filled)
	assert.Equal(t, maxStored, r.held("acme"))
}

// Another login once reached the server of a marked one. When that is forgotten, the marked one says that something is missing.
func TestWhatIsMissingIsCountedOnEachCardThatItWasLike(t *testing.T) {
	r := newRig(t)
	cards := []Listed{{Connection: "prod", Target: "t1"}, {Connection: "same", Target: "t1"}, {Connection: "far", Target: "t2"}}
	r.Listed("acme", append(slices.Clone(cards), Listed{Connection: "login", Target: "t1"}, Listed{Connection: "plain", Target: "x"}))
	for _, connection := range []string{"prod", "same", "far"} {
		r.must("ann", r.sets(connection, "note", "x"))
	}
	r.Listed("other", many("o", 0, maxStored-5))
	r.Uninstalled("acme")
	r.Listed("other", many("o", 0, maxStored-4))
	require.False(t, r.holds("acme", "plain"))
	assert.Equal(t, History{Complete: true}, r.Snapshot().History("acme", "prod"), "it was not like it")
	r.Listed("other", many("o", 0, maxStored-3))
	require.False(t, r.holds("acme", "login"))

	missing := r.Snapshot().History("acme", "prod")
	assert.Equal(t, uint64(1), missing.Dropped)
	assert.Positive(t, missing.At)
	assert.LessOrEqual(t, missing.At, r.Snapshot().Revision())
	assert.Equal(t, missing, r.Snapshot().History("acme", "same"))
	assert.Equal(t, History{Complete: true}, r.Snapshot().History("acme", "far"))
	r.restart()
	assert.Equal(t, missing, r.Snapshot().History("acme", "prod"))
	r.Close()
	assert.Contains(t, r.log.told(), "acme "+overAlike)
}

func TestASightingThatGoesIsCountedOnTheCardsThatItWasLike(t *testing.T) {
	r := newRig(t)
	prod := Listed{Connection: "prod", Target: "t1"}
	list := func(target string) { r.Listed("acme", []Listed{prod, {Connection: "login", Target: target}}) }
	list("t1")
	r.must("ann", r.sets("prod", "note", "x"))
	for i := range maxSightings - 1 {
		list(fmt.Sprint("y", i))
	}
	require.Equal(t, History{Complete: true}, r.Snapshot().History("acme", "prod"))
	list("one more")
	now := r.Snapshot().Revision()
	assert.Equal(t, History{Dropped: 1, At: now}, r.Snapshot().History("acme", "prod"))
	assert.Equal(t, History{Dropped: 1, At: now}, r.Snapshot().History("acme", "login"))
	list("another")
	assert.Equal(t, History{Dropped: 1, At: now}, r.Snapshot().History("acme", "prod"), "what went was not like it")
	assert.Equal(t, uint64(2), r.Snapshot().History("acme", "login").Dropped)
}

// A card moves to a system, and the one that makes room for that was like the system of now.
func TestWhatGoesForACardIsCountedOnIt(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "prod", Target: "t1"}})
	r.Listed("old", []Listed{{Connection: "login", Target: "t9"}})
	r.must("ann", r.sets("prod", "note", "x"))
	r.Listed("other", many("o", 0, maxStored-2))
	r.Uninstalled("old")
	r.Listed("acme", []Listed{{Connection: "prod", Target: "t9"}})
	require.False(t, r.holds("old", "login"))
	assert.Equal(t, History{Dropped: 1, At: r.Snapshot().Revision()}, r.Snapshot().History("acme", "prod"))
	assert.Len(t, r.saw("prod"), 2)
}

// A plugin may list its connections before the host knows which plugins there are.
func TestNothingGoesBeforeTheInstalledPluginsAreKnown(t *testing.T) {
	r := newRig(t)
	r.Listed("broken", many("b", 0, maxStored-101))
	r.Listed("removed", many("r", 0, 100))
	r.Listed("acme", many("a", 0, 1))
	r.Close()
	service, err := r.open()
	require.NoError(t, err)
	r.Service = service
	r.Listed("acme", many("a", 0, 31))
	moved := many("a", 0, 31)
	moved[0].Target = "moved"
	r.Listed("acme", moved)
	r.Uninstalled("removed")
	assert.Equal(t, uint64(30), r.doc().Dropped, "not taken")
	assert.Equal(t, maxStored-1, r.held("broken")+r.held("removed"), "and nothing went")
	assert.Zero(t, r.doc().Addresses[AddressKey{Plugin: "acme", Connection: "a-00000"}].Dropped)
	assert.Equal(t, 2, r.held("acme"))

	r.Installed(func(plugin string) bool { return plugin != "removed" })
	assert.Equal(t, 32, r.held("acme"), "they are taken without another listing")
	assert.Equal(t, maxStored-101, r.held("broken"))
	assert.Equal(t, 69, r.held("removed"))
}

func TestItIsKnownWhetherAConnectionIsListedNow(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "c"}, {Connection: "d"}})
	r.restart()
	assert.Equal(t, ListUnread, r.InList("acme", "c"), "what is stored is of an earlier run")
	r.Listed("acme", []Listed{{Connection: "c"}})
	assert.Equal(t, ListHas, r.InList("acme", "c"))
	assert.Equal(t, ListLacks, r.InList("acme", "d"))
	r.Removed("acme", "c")
	assert.Equal(t, ListLacks, r.InList("acme", "c"))
	r.Listed("full", many("f", 0, maxStored+1))
	last := fmt.Sprintf("f-%05d", maxStored)
	require.False(t, r.holds("full", last))
	assert.Equal(t, ListHas, r.InList("full", last), "also one that was not taken")
	r.Uninstalled("full")
	assert.Equal(t, ListLacks, r.InList("full", last))
	r.Installing("full")
	assert.Equal(t, ListUnread, r.InList("full", last), "installed again, and not read yet")

	r.Close()
	d := r.doc().draftOf()
	d.Format = format + 1
	file, err := encode(d)
	require.NoError(t, err)
	r.put(FileName, file)
	r.start()
	require.Equal(t, StateNewer, r.Opening().State)
	r.Listed("acme", []Listed{{Connection: "c"}})
	assert.Equal(t, ListHas, r.InList("acme", "c"), "nothing is written then, and it is known all the same")
}

func alike(prefix string, from, to int) []Listed {
	out := many(prefix, from, to)
	for i := range out {
		out[i].Target = "t1"
	}
	return out
}

// A plugin that gives each connection a new id at each listing, all of the server that one with a card reaches.
func TestWhatIsLikeACardHasNoMoreThanTheShare(t *testing.T) {
	r := newRig(t)
	prod := Listed{Connection: "prod", Target: "t1"}
	r.Listed("acme", append(alike("c", 0, maxStored/2), prod))
	r.must("ann", word("prod", "Production", true))
	r.must("ann", r.sets("prod", "environment", "prod"))
	r.Listed("acme", append(alike("d", 0, maxStored/2), prod))
	require.Equal(t, maxStored, r.held("acme"))
	for i := range 3 {
		prod.Target = fmt.Sprint("m", i)
		r.Listed("acme", append(alike("e", i, i+maxStored/2), prod))
	}
	assert.Len(t, r.saw("prod"), 4)
	r.Listed("other", many("o", 0, 2*pluginShare))
	assert.GreaterOrEqual(t, r.held("other"), pluginShare)
	assert.Len(t, r.saw("prod"), 4)
	assert.Equal(t, maxStored, r.held(""))
}

func TestSeveralPluginsTakeNoRoomOfACard(t *testing.T) {
	r := newRig(t)
	prod := []Listed{{Connection: "prod", Target: "t1"}}
	r.Listed("acme", prod)
	r.must("ann", word("prod", "Production", true))
	r.must("ann", r.sets("prod", "environment", "prod"))
	for i := range 4 {
		r.Listed(fmt.Sprint("plugin-", i), alike("c", 0, pluginShare))
	}
	require.Equal(t, maxStored, r.held(""))
	for i := range 3 {
		prod = []Listed{{Connection: "prod", Target: fmt.Sprint("m", i)}}
		r.Listed("acme", prod)
	}
	assert.Len(t, r.saw("prod"), 4)
	r.pending = r.last + 1
	r.Listed("acme", []Listed{{Connection: "prod", Target: "during a change"}})
	r.pending = math.MaxUint64
	assert.Len(t, r.saw("prod"), 5)
	r.Listed("acme", []Listed{{Connection: "prod", Target: "after it"}})
	assert.Len(t, r.saw("prod"), 6)
	assert.Positive(t, r.doc().Addresses[*at("prod")].Dropped, "for others that were like it")
	assert.Equal(t, maxStored, r.held(""))
}

func TestAPluginKeepsItsShare(t *testing.T) {
	r := newRig(t)
	r.Listed("small", many("s", 0, 100))
	r.Listed("small", nil) // Gone, and still of its share.
	r.Listed("acme", many("c", 0, 2*maxStored))
	assert.Equal(t, 100, r.held("small"))
	for _, plugin := range []string{"one", "two"} {
		r.Listed(plugin, many("d", 0, 2*pluginShare))
		assert.GreaterOrEqual(t, r.held(plugin), pluginShare)
	}
	assert.Equal(t, 100, r.held("small"))
	assert.Equal(t, maxStored, r.held(""))
	assert.GreaterOrEqual(t, r.held("acme"), pluginShare)
}

// Once something is lost, nobody can show that a connection that is recorded later was not of it.
func TestAHistoryIsCompleteOnlyWhenThatCanBeShown(t *testing.T) {
	fill := func(r *rig) {
		r.Listed("other", many("o", 0, r.caps.stored-1))
		r.Listed("acme", []Listed{{Connection: "early", Target: "e"}})
	}
	of := func(r *rig, connection string) History { return r.Snapshot().History("acme", connection) }
	for name, lose := range map[string]func(*rig){
		"dropped": func(r *rig) {
			fill(r)
			r.Uninstalled("other")
			r.Listed("acme", []Listed{{Connection: "early", Target: "e"}, {Connection: "more", Target: "m"}})
		},
		"not taken, and taken after it moved": func(r *rig) {
			r.Listed("acme", many("a", 0, r.caps.stored-1))
			r.Listed("acme", append(many("a", 0, r.caps.stored-1), Listed{Connection: "early", Target: "e"}))
			r.Listed("acme", append(many("a", 0, r.caps.stored-1), Listed{Connection: "early", Target: "e"}, Listed{Connection: "late", Target: "t1"}))
			require.False(t, r.holds("acme", "late"))
			r.Listed("acme", []Listed{{Connection: "early", Target: "e"}})
		},
		"lost with a file": func(r *rig) {
			r.Listed("acme", []Listed{{Connection: "early", Target: "e"}})
			r.Close()
			for _, file := range r.names() {
				r.put(file, []byte("damaged"))
			}
			r.start()
			require.Equal(t, StateLost, r.Opening().State)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.Close()
			r.caps = limits{sightings: 8, stored: 20, share: 5}
			r.start()
			assert.True(t, of(r, "late").Complete, "nothing was lost, so the first listing shows all")
			lose(r)
			assert.False(t, of(r, "late").Complete, "one of which nothing is stored")
			r.Listed("acme", []Listed{{Connection: "early", Target: "e"}, {Connection: "late", Target: "y"}})
			late := of(r, "late")
			assert.False(t, late.Complete)
			assert.Positive(t, late.At)
			require.True(t, r.holds("acme", "late"))
			made := r.must("ann", r.sets("late", "note", "x"))
			require.NoError(t, r.undoes("ann", made.Revision))
			assert.Equal(t, late, of(r, "late"))
			r.restart()
			assert.Equal(t, late, of(r, "late"))
			r.Listed("acme", []Listed{{Connection: "early", Target: "t1"}, {Connection: "late", Target: "y"}})
			assert.False(t, of(r, "early").Complete, "it is like something now that may have gone")
		})
	}
}

func TestAnOlderCopyShowsNoHistory(t *testing.T) {
	r := protected(t)
	r.Listed("acme", []Listed{{Connection: "a", Target: "t1"}})
	r.Close()
	require.True(t, r.Snapshot().History("acme", "a").Complete)
	r.put(FileName, []byte("damaged"))
	r.start()
	require.Equal(t, StateRecovered, r.Opening().State)
	r.Listed("acme", []Listed{{Connection: "a", Target: "t1"}, {Connection: "b", Target: "t1"}})
	assert.False(t, r.Snapshot().History("acme", "a").Complete)
	assert.False(t, r.Snapshot().History("acme", "b").Complete)
}

// told is everything that was ever said of each connection, also of those that were not taken.
type told struct {
	*rig
	random *rand.Rand
	items  map[AddressKey]map[item]bool
	listed map[string]map[string]Listed
	made   []uint64
}

func (d *told) say(key AddressKey, s Sighting) {
	if d.items[key] == nil {
		d.items[key] = map[item]bool{}
	}
	s.items(func(i item) { d.items[key][i] = true })
}

func (d *told) step() {
	key := AddressKey{Plugin: fmt.Sprint("p", d.random.IntN(5)), Connection: fmt.Sprint("c", d.random.IntN(6))}
	switch d.random.IntN(12) {
	case 0:
		d.sign(key)
	case 1, 2:
		result, err := d.change("ann", Step{Do: Set, At: &key, Field: "environment", Value: raw("prod"), Was: d.wasOf(key)})
		if err == nil && len(result.Conflicts) == 0 {
			d.made = append(d.made, result.Revision)
		}
	case 3:
		if len(d.made) != 0 && d.undoes("ann", d.made[d.random.IntN(len(d.made))]) == nil {
			d.made = append(d.made, d.doc().Undo[len(d.doc().Undo)-1].Revision)
		}
	case 4:
		d.rare(key.Plugin)
	default:
		d.list(key)
	}
}

func (d *told) sign(key AddressKey) {
	id := cluster(fmt.Sprint("u", d.random.IntN(8)))
	d.SystemSeen(key.Plugin, key.Connection, []link.ConnectionKey{id})
	d.say(key, Sighting{Form: systemdigest.Form, Exclusive: []KeyDigest{{Kind: id.Kind, Digest: systemdigest.Of(id.Value)}}})
}

func (d *told) rare(plugin string) {
	switch d.random.IntN(6) {
	case 0:
		d.restart()
	case 1:
		d.Uninstalled(plugin)
		delete(d.listed, plugin)
	case 2:
		d.Installing(plugin)
	case 3:
		d.Close()
		d.put(FileName, []byte("damaged"))
		d.start()
	}
}

func (d *told) list(key AddressKey) {
	if d.listed[key.Plugin] == nil {
		d.listed[key.Plugin] = map[string]Listed{}
	}
	d.listed[key.Plugin][key.Connection] = Listed{
		Connection: key.Connection, Target: fmt.Sprint("t", d.random.IntN(30)), Keys: []link.ConnectionKey{spki(fmt.Sprintf("%064d", d.random.IntN(30)))},
	}
	if d.random.IntN(3) == 0 {
		delete(d.listed[key.Plugin], key.Connection)
	}
	listing := slices.Collect(maps.Values(d.listed[key.Plugin]))
	d.Listed(key.Plugin, listing)
	for i := range listing {
		d.say(AddressKey{Plugin: key.Plugin, Connection: listing[i].Connection}, sightingOf(&listing[i]))
	}
}

func (d *told) wasOf(key AddressKey) *uint64 {
	id, _ := d.Snapshot().At(key.Plugin, key.Connection)
	marks, _ := d.Snapshot().Marks(id)
	return new(marks.Environment.Stamp.Rev)
}

// missing are the relations to a marked connection that were said and that the store does not show, by the two that they are of.
func (d *told) missing() [][2]AddressKey {
	stored := map[AddressKey]map[item]bool{}
	for key, address := range d.doc().Addresses {
		stored[key] = map[item]bool{}
		for _, s := range address.Seen {
			s.items(func(i item) { stored[key][i] = true })
		}
	}
	var out [][2]AddressKey
	for id, thing := range d.doc().Things {
		marked := thing.address()
		if marks, _ := d.Snapshot().Marks(id); !marks.Environment.Set {
			continue
		}
		for key, items := range d.items {
			for i := range items {
				if key != marked && d.items[marked][i] && (!stored[key][i] || !stored[marked][i]) {
					out = append(out, [2]AddressKey{key, marked})
					break
				}
			}
		}
	}
	return out
}

// check wants no complete history of what is missing, and counts both: what is missing, and the complete ones.
func (d *told) check() (int64, int64) {
	whole := func(key AddressKey) bool { return d.Snapshot().History(key.Plugin, key.Connection).Complete }
	missing, complete := d.missing(), int64(0)
	for key := range d.doc().Addresses {
		if whole(key) {
			complete++
		}
	}
	for _, pair := range missing {
		require.False(d.t, whole(pair[0]) || whole(pair[1]), pair)
	}
	return int64(len(missing)), complete
}

func TestARelationThatIsGoneIsNeverOfACompleteHistory(t *testing.T) {
	t.Parallel()
	seeds := uint64(24)
	if testing.Short() {
		seeds = 2
	}
	missing, complete := atomic.Int64{}, atomic.Int64{}
	t.Cleanup(func() {
		assert.Positive(t, missing.Load(), "the run lost nothing")
		assert.Positive(t, complete.Load(), "and nothing was ever complete")
	})
	for seed := range seeds {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.Close()
			r.caps = limits{sightings: 6, stored: 30, share: 7}
			r.start()
			d := &told{rig: r, random: rand.New(rand.NewPCG(seed, 11)), items: map[AddressKey]map[item]bool{}, listed: map[string]map[string]Listed{}, made: nil}
			d.must("ann", word("prod", "Production", true))
			for range 400 {
				d.step()
				gone, whole := d.check()
				missing.Add(gone)
				complete.Add(whole)
			}
		})
	}
}

// account keeps what was the present sighting after each step of a random run. Nothing is ever taken out of it.
type account struct {
	*rig
	random *rand.Rand
	all    map[AddressKey][]Sighting
	listed map[string]Listed
	made   []uint64
}

func (a *account) step() {
	connection := fmt.Sprint("c", a.random.IntN(6))
	switch a.random.IntN(12) {
	case 0:
		delete(a.listed, connection)
	case 1:
		a.listed[fmt.Sprint("short-", a.random.IntN(400))] = Listed{}
	case 2, 3:
		a.SystemSeen("acme", connection, []link.ConnectionKey{cluster(fmt.Sprint("u", a.random.IntN(12)))})
	case 4:
		if result, err := a.change("ann", a.sets(connection, "environment", "prod")); err == nil && len(result.Conflicts) == 0 {
			a.made = append(a.made, result.Revision)
		}
	case 5, 6:
		if len(a.made) != 0 && a.undoes("ann", a.made[a.random.IntN(len(a.made))]) == nil {
			a.made = append(a.made, a.doc().Undo[len(a.doc().Undo)-1].Revision)
		}
	case 7:
		if a.random.IntN(20) == 0 {
			a.restart()
		}
	default:
		a.listed[connection] = Listed{Target: fmt.Sprint("t", a.random.IntN(12)), Keys: []link.ConnectionKey{spki(fmt.Sprintf("%064d", a.random.IntN(12)))}}
	}
}

func (a *account) list() {
	listing := make([]Listed, 0, len(a.listed))
	for id, one := range a.listed {
		one.Connection = id
		listing = append(listing, one)
	}
	a.Listed("acme", listing)
}

func (a *account) note() {
	for key, address := range a.doc().Addresses {
		now, was := address.Seen[address.present()], a.all[key]
		if len(was) != 0 {
			if was[len(was)-1].First == now.First {
				continue
			}
			was[len(was)-1].Last = now.First
		}
		a.all[key] = append(was, now)
	}
}

// What is kept is all that ever was, whatever a person says, takes back and says again.
func TestBelowTheLimitsTheEvidenceIsAllThatEverWas(t *testing.T) {
	t.Parallel()
	seeds := uint64(36)
	if testing.Short() {
		seeds = 1
	}
	for seed := range seeds {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			a := &account{rig: newRig(t), random: rand.New(rand.NewPCG(seed, 7)), all: map[AddressKey][]Sighting{}, listed: map[string]Listed{}, made: nil}
			a.must("ann", word("prod", "Production", true))
			for range 1000 {
				a.step()
				a.note()
				if a.random.IntN(3) != 0 {
					a.list()
					a.note()
				}
			}
			require.Len(t, a.doc().Addresses, len(a.all))
			for key, seen := range a.all {
				require.Equal(t, seen, a.doc().Addresses[key].Seen, key.Connection)
			}
		})
	}
}

func TestAConnectionWithoutAUsableIdBlocksNothing(t *testing.T) {
	r := newRig(t)
	bad := []Listed{{Connection: ""}, {Connection: "\xff"}, {Connection: strings.Repeat("x", maxGivenBytes+1)}, {Connection: "c", Name: "\xff", Former: []string{"\xff"}, Target: "t1"}}
	r.Listed("acme", bad)
	r.Listed("acme", append(bad, Listed{Connection: "d"}))
	r.Listed("a/b", []Listed{{Connection: "c"}})
	r.SystemSeen("acme", "", []link.ConnectionKey{cluster("u1")})
	r.SystemSeen("acme", "c", []link.ConnectionKey{{Kind: "\xff", Value: "x"}, {Kind: "", Value: "x"}})
	r.version = "\xff"
	r.Listed("acme", []Listed{{Connection: "c", Target: "t2"}})
	r.must("ann", r.sets("c", "note", "saved"))
	r.Close()
	assert.Equal(t, []string{"acme " + unnamable, "a/b " + unnamable}, r.log.told())
	r.start()
	assert.Equal(t, StateSound, r.Opening().State)
	assert.Len(t, r.doc().Addresses, 2)
	assert.Equal(t, "saved", r.marks("c").Note.Value)
}

func TestACardComesBackWithItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		listed := []Listed{{Connection: "c", Target: "t1"}}
		away := func() bool { return !r.doc().Things[r.thing("c")].PutAway.IsZero() }
		r.Listed("acme", listed)
		r.must("ann", r.sets("c", "note", "x"))
		require.NoError(t, r.Removed("acme", "c")())
		require.True(t, away())
		r.Listed("acme", listed)
		synctest.Wait()
		assert.False(t, away())

		putAway := r.Removed("acme", "c")
		r.Listed("acme", nil)
		r.Listed("acme", listed)
		require.NoError(t, putAway())
		assert.False(t, away(), "it was back before the removal was written")

		require.NoError(t, r.Removed("acme", "c")())
		r.restart()
		require.True(t, away())
		r.Listed("acme", listed)
		synctest.Wait()
		r.restart()
		assert.False(t, away(), "also after a restart")
		r.Close()
	})
}

// Digests of two forms say nothing of one another: the same text is then neither the same system nor another one, so it is one sighting more, and no id
// is carried from the one to the other.
func TestSightingsOfTwoFormsAreNotCompared(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "c", Target: "t1"}})
	r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u1")})
	r.Close()
	d := *r.doc()
	d.Addresses = map[AddressKey]Address{}
	older := r.doc().Addresses[*at("c")]
	older.Seen = slices.Clone(older.Seen)
	for i := range older.Seen {
		older.Seen[i].Form = systemdigest.Form + 1
	}
	d.Addresses[*at("c")] = older
	file, err := encode(&d)
	require.NoError(t, err)
	r.put(FileName, file)
	r.start()

	r.Listed("acme", []Listed{{Connection: "c"}})
	require.Len(t, r.saw("c"), 2, "a listing that says nothing is no difference")
	r.Listed("acme", []Listed{{Connection: "c", Target: "t1"}})
	assert.Equal(t, []string{"target=t1", "target=t1 id:k8s.cluster=u1", "target=t1 present"}, r.saw("c"))
	r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u1")})
	seen := r.doc().Addresses[*at("c")].Seen
	require.Len(t, seen, 4)
	assert.Equal(t, systemdigest.Form, seen[3].Form)
}

// The locks of a listing are held while evidence is taken, and a disk may take seconds.
func TestEvidenceWaitsForNoDisk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.must("ann", word("prod", "Production", true))
		synctest.Wait()
		entered, release := make(chan struct{}, 8), make(chan struct{})
		r.flushes(syncThatWaits(entered, release))
		answered := make(chan Result, 1)
		go func() { answered <- r.must("ann", r.sets("c", "environment", "prod")) }()
		<-entered

		r.Listed("acme", []Listed{{Connection: "c", Target: "t1"}})
		r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u1")})
		assert.Len(t, r.saw("c"), 2, "it is known at once")
		_, there := r.Snapshot().At("acme", "c")
		assert.False(t, there, "the change is not made yet")

		r.flushes(memoryOnly)
		close(release)
		change := <-answered
		synctest.Wait()
		assert.Len(t, r.saw("c"), 2, "the change took no evidence away")
		assert.Greater(t, r.Snapshot().Revision(), change.Revision, "the evidence came after the change")
		r.restart()
		assert.Len(t, r.saw("c"), 2)
		assert.True(t, r.marks("c").Environment.Set)
	})
}
