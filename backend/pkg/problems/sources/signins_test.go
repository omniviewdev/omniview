package sources_test

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/sources"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

const (
	digested = "prod@0123456789abcdef"
	origin   = "https://sso.example.com"
)

func profile(value string) resource.SignInValues {
	return resource.SignInValues{Refers: []link.ConnectionKey{{Kind: link.KindAWSProfile, Value: value}}}
}

func refusedAs(id string, status int, code string) resource.ConnectionState {
	out := connection(id, "FAILED")
	out.ReadinessError = &apperror.AppError{Status: status, Code: code}
	return out
}

func signedOut(id string) resource.ConnectionState { return refusedAs(id, 401, "UNAUTHORIZED") }

// signingIn is an account connection that holds value and three clusters that sign in with it, with a source over them.
type signingIn struct {
	list   *problems.Registry
	host   *states
	source *sources.Connections
}

func newSigningIn(t *testing.T, value string, account func(string) resource.ConnectionState, cluster func(string) resource.ConnectionState) signingIn {
	t.Helper()
	host := hostOf(map[string][]resource.ConnectionState{
		"cloud": {account("account")}, "clusters": {cluster("one"), cluster("two"), cluster("three")},
	})
	values := map[string]map[string]resource.SignInValues{
		"cloud":    {"account": {Holds: []link.ConnectionKey{{Kind: link.KindAWSProfile, Value: value}}}},
		"clusters": {"one": profile(value), "two": profile(value), "three": profile(value)},
	}
	r := list(t)
	source := sources.NewConnections(sources.ConnectionsConfig{
		Registry: r, Listed: host.listed, States: host.read, PluginName: func(id string) string { return id },
		SignIns: func() map[string]map[string]resource.SignInValues { return values },
	})
	t.Cleanup(source.Close)
	settle()
	return signingIn{list: r, host: host, source: source}
}

func arranged(r *problems.Registry) problems.Arrangement {
	return problems.Arrange(r.Snapshot(), func(*problems.Record) bool { return true }, 0)
}

// Connections that are refused and sign in with one thing are under one head, which says the profile by its name.
func TestConnectionsThatShareARefusedSignInAreUnderOneHead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := newSigningIn(t, digested, signedOut, signedOut)

		got := arranged(at.list)
		require.Len(t, got.Groups, 1)
		head := got.Groups[0]
		assert.Len(t, head.Members, 4)
		assert.Equal(t, "Needs sign-in", head.Head.Label)
		assert.Equal(t, "prod", head.Head.TargetName)
		require.NotNil(t, head.Thing)
		assert.Equal(t, "needs-sign-in", head.Thing.State)
		assert.NotContains(t, fmt.Sprintf("%+v %+v %s", *head.Head, *head.Thing, head.ID), "0123456789abcdef")
	})
}

// One connection with the sign-in that works says that the sign-in does.
func TestASignInThatWorksForOneConnectionHeadsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := newSigningIn(t, digested, func(id string) resource.ConnectionState { return connection(id, "CONNECTED") }, signedOut)

		assert.Empty(t, arranged(at.list).Groups)
	})
}

const role = "arn:aws:iam::111122223333:role/deploy"

// twoClusters are two refused clusters that sign in with a profile each and one role.
func twoClusters(t *testing.T, first, second string) *problems.Registry {
	t.Helper()
	host := hostOf(map[string][]resource.ConnectionState{"clusters": {signedOut("one"), signedOut("two")}})
	signsIn := func(value string) resource.SignInValues {
		out := profile(value)
		out.Refers = append(out.Refers, link.ConnectionKey{Kind: link.KindAWSARN, Value: role})
		return out
	}
	values := map[string]map[string]resource.SignInValues{"clusters": {"one": signsIn(first), "two": signsIn(second)}}
	r := list(t)
	source := sources.NewConnections(sources.ConnectionsConfig{
		Registry: r, Listed: host.listed, States: host.read, PluginName: func(id string) string { return id },
		SignIns: func() map[string]map[string]resource.SignInValues { return values },
	})
	t.Cleanup(source.Close)
	settle()
	return r
}

// A role is no sign-in that a person does: the head is the profile's, and the role is in no word of the list.
func TestARoleThatSharedProfileUsesIsNotAHead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := arranged(twoClusters(t, digested, digested))

		require.Len(t, got.Groups, 1)
		assert.Equal(t, "prod", got.Groups[0].Head.TargetName)
		assert.Len(t, got.Groups[0].Members, 2)
		assert.NotContains(t, fmt.Sprintf("%+v %+v %s", *got.Groups[0].Head, *got.Groups[0].Thing, got.Groups[0].ID), "arn:")
	})
}

// Two profiles that use one role are two sign-ins.
func TestOneRoleDoesNotGroupTwoProfiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		assert.Empty(t, arranged(twoClusters(t, digested, "stage@fedcba9876543210")).Groups)
	})
}

// Only a refused login is of a sign-in.
func TestOtherFailuresNeverGroup(t *testing.T) {
	for name, cluster := range map[string]func(string) resource.ConnectionState{
		"certificate":    func(id string) resource.ConnectionState { return refusedAs(id, 0, "CERTIFICATE_ERROR") },
		"not responding": func(id string) resource.ConnectionState { return refusedAs(id, 504, "TIMEOUT") },
		"access denied":  func(id string) resource.ConnectionState { return refusedAs(id, 403, "FORBIDDEN") },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				at := newSigningIn(t, digested, func(id string) resource.ConnectionState { return connection(id, "CONNECTED") }, cluster)
				assert.Empty(t, arranged(at.list).Groups)

				at = newSigningIn(t, digested, cluster, cluster)
				assert.Empty(t, arranged(at.list).Groups)
			})
		})
	}
}

// A read that fails says nothing new: a plugin that was read before is taken by its last answer, as its rows are.
func TestAFailedReadTakesNoHeadApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := newSigningIn(t, digested, signedOut, signedOut)
		require.Len(t, arranged(at.list).Groups, 1)
		id := arranged(at.list).Groups[0].ID

		for _, plugin := range []string{"cloud", "clusters"} {
			at.host.set(func() { at.host.fails[plugin] = true })
			at.source.Changed()
			settle()

			got := arranged(at.list)
			require.Len(t, got.Groups, 1, plugin)
			assert.Equal(t, id, got.Groups[0].ID)
			assert.Len(t, got.Groups[0].Members, 4)
		}
	})
}

// A plugin that was never read may have the one that is connected: nothing is said of the sign-in.
func TestASignInWithAConnectionThatWasNeverReadHeadsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := hostOf(map[string][]resource.ConnectionState{"cloud": {connection("account", "CONNECTED")}, "clusters": {signedOut("one"), signedOut("two")}})
		host.fails["cloud"] = true
		values := map[string]map[string]resource.SignInValues{
			"cloud": {"account": profile(digested)}, "clusters": {"one": profile(digested), "two": profile(digested)},
		}
		r := list(t)
		source := sources.NewConnections(sources.ConnectionsConfig{
			Registry: r, Listed: func() map[string][]string {
				return map[string][]string{"cloud": {"account"}, "clusters": {"one", "two"}}
			},
			States: host.read, PluginName: func(id string) string { return id },
			SignIns: func() map[string]map[string]resource.SignInValues { return values },
		})
		t.Cleanup(source.Close)
		settle()

		assert.Empty(t, arranged(r).Groups)
	})
}

// The sign-in works for one connection first: what was refused before stays under the head, so the list gets no longer,
// and what is refused after it stands alone.
func TestWhatWasRefusedBeforeTheSignInWorkedStaysUnderTheHead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := newSigningIn(t, digested, signedOut, signedOut)
		set := func(account, one, two, three resource.ConnectionState) {
			at.host.set(func() {
				at.host.value["cloud"] = []resource.ConnectionState{account}
				at.host.value["clusters"] = []resource.ConnectionState{one, two, three}
			})
			at.source.Changed()
			settle()
		}
		up := func(id string) resource.ConnectionState { return connection(id, "CONNECTED") }

		set(up("account"), signedOut("one"), signedOut("two"), signedOut("three"))
		got := arranged(at.list)
		require.Len(t, got.Groups, 1)
		assert.Len(t, got.Groups[0].Members, 4)

		set(up("account"), up("one"), connection("two", "PENDING"), signedOut("three"))
		got = arranged(at.list)
		require.Len(t, got.Groups, 1)
		assert.Len(t, got.Groups[0].Members, 4)

		set(up("account"), up("one"), signedOut("two"), signedOut("three"))
		got = arranged(at.list)
		require.Len(t, got.Groups, 1)
		var under []string
		for _, member := range got.Groups[0].Members {
			under = append(under, member.TargetName)
		}
		assert.ElementsMatch(t, []string{"name account", "name one", "name three"}, under)
	})
}

// The person signs in: the head cools down with what came back, and a connection that is still refused stands alone.
func TestAfterTheSignInAConnectionThatIsStillRefusedStandsAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := newSigningIn(t, digested, signedOut, signedOut)

		at.host.set(func() {
			at.host.value["cloud"] = []resource.ConnectionState{connection("account", "CONNECTED")}
			at.host.value["clusters"] = []resource.ConnectionState{connection("one", "CONNECTED"), connection("two", "CONNECTED"), signedOut("three")}
		})
		at.source.Changed()
		settle()
		time.Sleep(2 * time.Minute)
		synctest.Wait()

		assert.Empty(t, arranged(at.list).Groups)
		assert.Len(t, at.list.Snapshot().Records, 1)
	})
}
