package organization

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func placed(name, provider, account, region string) Listed {
	return Listed{Connection: "id-" + name, Name: name, Facts: Facts{Provider: provider, Account: account, Region: region}}
}

// sortedBy says each heading of a grouping: its name, or why it has none, what is beside it, and who is in it.
func (h *Home) sortedBy(by By) []string {
	var out []string
	for i := range h.Headings {
		if one := &h.Headings[i]; one.By == by {
			out = append(out, strings.TrimSpace(one.Name+string(one.Rest)+" "+one.Text)+": "+strings.Join(h.named(one.Rows), " "))
		}
	}
	return out
}

func (r *rig) heading(t *testing.T, id string) Heading {
	t.Helper()
	for _, one := range r.Home().Headings {
		if one.ID == id {
			return one
		}
	}
	require.Fail(t, "no such heading", id)
	return Heading{}
}

func TestConnectionsStandUnderWhatIsSaidOfThem(t *testing.T) {
	r := newRig(t)
	cloud := placed("main", "aws", "111", "eu-west-1")
	cloud.Facts.Kind = kindCloud
	r.Listed("acme", []Listed{cloud, placed("b", "aws", "222", "us-east-1"), placed("c", "gcp", "111", ""), placed("d", "", "", "")})
	r.Listed("beta", []Listed{placed("e", "aws", "111", "eu-west-1")})
	r.Listed("plain", listOf("f"))
	home := r.Home()
	assert.Equal(t, []string{"main AWS 111: main e", "others: b c", "unknown: d", "none: f"}, home.sortedBy(ByAccount), "one number of two providers is two accounts")
	assert.Equal(t, []string{"eu-west-1: main e", "us-east-1: b", "unknown: c d", "none: f"}, home.sortedBy(ByRegion))
	assert.Equal(t, []string{"unset: b c d main e f"}, home.sortedBy(ByEnvironment))
	assert.Equal(t, []By{ByEnvironment, ByAccount, ByRegion}, home.Offers)

	r.must("ann", word("live", "Live", true), r.sets("id-b", "environment", "live"), r.sets("id-c", "environment", "testing"), r.sets("id-d", "environment", "production"))
	assert.Equal(t, []string{"Production: d", "Testing: c", "Live: b", "unset: main e f"}, r.Home().sortedBy(ByEnvironment))
}

func TestAccountsOfOneConnectionEachAreNotPutTogetherWhereAllAre(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{placed("a", "aws", "1", ""), placed("b", "aws", "2", "")})
	assert.Equal(t, []string{"1 AWS: a", "2 AWS: b"}, r.Home().sortedBy(ByAccount))
}

func TestAFactIsOfferedWhereMostHaveItAndTheOneThatWasChosenStays(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{placed("a", "aws", "1", "x"), placed("b", "aws", "1", "y"), placed("c", "", "", ""), placed("d", "", "", "")})
	assert.Equal(t, []By{ByEnvironment}, r.Home().Offers, "one account, and half of the regions")
	r.looks(Look{By: ByAccount})
	assert.Equal(t, ByAccount, r.Home().By)
	assert.Equal(t, []By{ByEnvironment, ByAccount}, r.Home().Offers)
}

func TestAFactIsNoEvidenceAndIsThereBeforeAPluginRuns(t *testing.T) {
	r := newRig(t)
	one := placed("a", "aws", "1", "x")
	one.Target = "https://a"
	r.Listed("acme", []Listed{one})
	r.looks(Look{By: ByRegion})
	r.looks(closes("region:x", true))
	r.looks(closes("region/unknown", true))
	revision := r.Snapshot().Revision()
	one.Facts.Region = "y"
	r.Listed("acme", []Listed{one})
	assert.Equal(t, revision, r.Snapshot().Revision(), "another label writes nothing")
	assert.Equal(t, []string{"y: a"}, r.Home().sortedBy(ByRegion))
	one.Facts.Region = "x"
	r.Listed("acme", []Listed{one})

	r.restart()
	assert.Equal(t, ByRegion, r.Home().By)
	assert.Equal(t, []string{"x: a"}, r.Home().sortedBy(ByRegion))
	assert.True(t, r.heading(t, "region:x").Closed)
	assert.NotContains(t, string(r.read(FileName)), "region")
	for _, id := range []string{"region:", "region/", "region/else", "zone:x", "account"} {
		require.ErrorIs(t, r.SetLook(as("person"), closes(id, true)), errLook, id)
	}
}

func TestAFactThatNobodyCanReadIsNone(t *testing.T) {
	for _, text := range []string{"a\nb", strings.Repeat("a", 257), "\xff", "  ", "a\u202eb"} {
		assert.Empty(t, Facts{Region: text}.sound(), "%q", text)
	}
	assert.Equal(t, "eu", Facts{Region: " eu "}.sound().Region)
}

func TestARowHasTheTagsOfThePersonOrOfThePluginThatKeepsThem(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a"))
	r.Listed("laid", listOf("b"))
	r.must("ann", Step{Do: AddTag, At: at("id-a"), Value: raw("Billing")})
	r.Lay("laid", Rows{Tags: map[string][]string{"id-b": {"Old"}}}, nil)
	assert.Equal(t, []string{"Billing"}, r.Home().row(t, "a").Tags)
	assert.Equal(t, []string{"Old"}, r.Home().row(t, "b").Tags)
}

func TestAnAccountWithTwoConnectionsOfItsOwnIsCalledByItsNumber(t *testing.T) {
	r := newRig(t)
	one, two := placed("main", "aws", "111", ""), placed("audit", "aws", "111", "")
	one.Facts.Kind, two.Facts.Kind = kindCloud, kindCloud
	r.Listed("acme", []Listed{one, two})
	assert.Equal(t, []string{"111 AWS: audit main"}, r.Home().sortedBy(ByAccount))
}

func TestFactsOfTheCacheAreReadAsThoseOfAPlugin(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{placed("a", "aws", "1", "eu-west")})
	r.Close()
	r.put(CacheName, []byte(strings.Replace(string(r.read(CacheName)), "eu-west", `eu\u202ewest`, 1)))
	r.start()
	assert.Equal(t, []string{"none: a"}, r.Home().sortedBy(ByRegion))
}

func TestAConnectionThatIsGoneKeepsItsFacts(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{placed("a", "aws", "1", "eu"), placed("b", "aws", "1", "us")})
	r.must("ann", r.sets("id-a", "owner", "red"))
	r.Listed("acme", []Listed{placed("b", "aws", "1", "us")})
	require.Equal(t, PlaceNotListed, r.Home().row(t, "a").Place)
	assert.Equal(t, []string{"eu: a", "us: b"}, r.Home().sortedBy(ByRegion))
}

func TestHeadingsCountToTheSizeOfTheFirstPage(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{placed("a", "aws", "1", "eu")})
	home := *r.Home()
	with := home.weight()
	home.Headings = nil
	assert.Greater(t, with, home.weight()+blockBytes*3)
}

func TestAnEnvironmentThatCannotBeReadIsNotOneThatNobodySet(t *testing.T) {
	r := newRig(t)
	r.keepers = []string{"laid"}
	r.restart()
	r.Listed("laid", listOf("c", "d"))
	r.Listed("acme", listOf("a"))
	assert.Equal(t, []string{"unset: a", "unknown: c d"}, r.Home().sortedBy(ByEnvironment), "nothing was read of what the plugin keeps")
	r.Lay("laid", Rows{Words: StandardWords(), Marks: map[string]Marks{"id-c": {Environment: Field[WordID]{Set: true, Value: "production"}}}}, nil)
	assert.Equal(t, []string{"Production: c", "unset: a d"}, r.Home().sortedBy(ByEnvironment))
	r.Lay("laid", Rows{Words: StandardWords(), Marks: map[string]Marks{"id-c": {Environment: Field[WordID]{Set: true, Value: "production"}}, "id-d": {Environment: Field[WordID]{Set: true, Value: "w_gone"}}}}, nil)
	assert.Equal(t, []string{"Production: c", "unset: a", "unknown: d"}, r.Home().sortedBy(ByEnvironment), "a word that is not there")
	assert.Equal(t, UnknownWord, r.Home().row(t, "d").Word)
	assert.Equal(t, KeptWord{Word: UnknownWord}, *r.Card("laid", "id-d").Says)
	r.Lay("laid", Rows{Words: StandardWords(), Marks: map[string]Marks{"id-c": {Environment: Field[WordID]{Set: true, Value: "production"}}}}, nil)
	r.Lay("laid", Rows{}, Report{{Name: KindCards, Refused: "unreadable"}})
	assert.Equal(t, []string{"Production: c", "unset: a", "unknown: d"}, r.Home().sortedBy(ByEnvironment), "the word that was read last stays")
}

func TestAConnectionThatNobodyCanNameIsNotOneWhoseEnvironmentNobodySet(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a", "b"))
	r.must("ann", r.sets("id-a", "environment", "production"))
	r.Close()
	require.NoError(t, os.Remove(r.path(CacheName)))
	r.start()
	r.Listed("beta", listOf("c"))
	assert.Equal(t, []string{"unset: c", "unknown:"}, trimmed(r.Home().sortedBy(ByEnvironment)))
	unknown := r.heading(t, "environment/unknown")
	assert.Equal(t, 1, unknown.Waiting+unknown.Unlisted)
}

func trimmed(all []string) []string {
	for i := range all {
		all[i] = strings.TrimSpace(all[i])
	}
	return all
}

func TestTwoLongWordsAreTwoEnvironmentsThoughARowCutsThemAlike(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", listOf("a", "b"))
	const live, spare = "customer-facing-cluster-production", "customer-facing-cluster-sandbox"
	r.must("ann", word("one", live, true), word("two", spare, false), r.sets("id-a", "environment", "one"), r.sets("id-b", "environment", "two"))
	home := r.Home()
	assert.Equal(t, []string{live + ": a", spare + ": b"}, home.sortedBy(ByEnvironment))
	assert.Equal(t, home.row(t, "a").Word, home.row(t, "b").Word)
	assert.Equal(t, live, home.row(t, "a").Whole)
	assert.Equal(t, spare, home.row(t, "b").Whole)

	r.Listed("laid", listOf("c"))
	r.Lay("laid", Rows{Words: []Word{{ID: "w", Label: spare}}, Marks: map[string]Marks{"id-c": {Environment: Field[WordID]{Set: true, Value: "w"}}}}, nil)
	assert.Equal(t, []string{live + ": a", spare + ": b c"}, r.Home().sortedBy(ByEnvironment))
	r.must("ann", r.sets("id-b", "environment", "production"))
	assert.Empty(t, r.Home().row(t, "b").Whole, "nothing was cut")
}
