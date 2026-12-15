package graphhistory

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAKeyNeedsAKindThatNoStoredFormCanBeMistakenFor(t *testing.T) {
	t.Parallel()
	require.NoError(t, Key{Kind: "aws.arn", Value: "arn:one", Relationship: ""}.Validate())
	require.NoError(t, Key{Kind: "aws.arn", Value: "arn:one", Relationship: "uses"}.Validate())
	require.ErrorIs(t, Key{Kind: "", Value: "arn:one", Relationship: ""}.Validate(), ErrInvalid)
	require.ErrorIs(t, Key{Kind: "@uses/aws.arn", Value: "arn:one", Relationship: ""}.Validate(), ErrInvalid, "a kind that looks like a reference")
	require.ErrorIs(t, Key{Kind: "aws.arn", Value: "arn:one", Relationship: "a/b"}.Validate(), ErrInvalid, "a relationship that holds the separator")
	assert.True(t, Key{Kind: "aws.arn", Value: "x", Relationship: "uses"}.Refers())
	assert.False(t, Key{Kind: "aws.arn", Value: "x", Relationship: ""}.Refers())
}

func TestRulesAreASetThatNamesEachJoinOnce(t *testing.T) {
	t.Parallel()
	rule := func(name, kind, relationship string) KeyLinkRule {
		return KeyLinkRule{Name: name, Join: JoinReference, Kind: kind, With: "", Agree: nil, Relationship: relationship, Sense: SenseForward, Strength: KeyStrong}
	}
	require.NoError(t, ValidateKeyLinkRules(nil), "an empty set leaves every key unlinked")
	require.NoError(t, ValidateKeyLinkRules([]KeyLinkRule{rule("a", "k1", "uses"), rule("b", "k2", "uses"), rule("c", "k1", "depends")}))
	require.ErrorIs(t, ValidateKeyLinkRules([]KeyLinkRule{rule("a", "k1", "uses"), rule("a", "k2", "uses")}), ErrInvalid, "a name twice")
	require.ErrorIs(t, ValidateKeyLinkRules([]KeyLinkRule{rule("a", "k1", "uses"), rule("b", "k1", "uses")}), ErrInvalid, "a join twice")
	weak := rule("a", "k1", "uses")
	weak.Strength = KeyStrength("maybe")
	require.ErrorIs(t, ValidateKeyLinkRules([]KeyLinkRule{weak}), ErrInvalid, "a strength that is none")
	sideways := rule("a", "k1", "uses")
	sideways.Sense = "sideways"
	require.ErrorIs(t, ValidateKeyLinkRules([]KeyLinkRule{sideways}), ErrInvalid, "a sense that is none")
	sideways.Sense = ""
	require.ErrorIs(t, ValidateKeyLinkRules([]KeyLinkRule{sideways}), ErrInvalid, "no sense")
	symmetric := rule("a", "k1", "uses")
	symmetric.Sense = SenseSymmetric
	require.NoError(t, ValidateKeyLinkRules([]KeyLinkRule{symmetric}), "a rule whose links read both ways")
	require.ErrorIs(t, ValidateKeyLinkRules([]KeyLinkRule{rule("a", "", "uses")}), ErrInvalid, "a rule of no kind")
	many := make([]KeyLinkRule, MaxKeyLinkRules+1)
	for i := range many {
		many[i] = rule("rule-"+strconv.Itoa(i), "kind-"+strconv.Itoa(i), "uses")
	}
	require.ErrorIs(t, ValidateKeyLinkRules(many), ErrInvalid, "more rules than the bound")
	require.NoError(t, ValidateKeyLinkRules(many[:MaxKeyLinkRules]))
}

func TestARuleJoinsReferencesHoldersOrAPairAndSaysWhatItNeedsOfEach(t *testing.T) {
	t.Parallel()
	same := KeyLinkRule{
		Name: "same", Join: JoinHolders, Kind: "k1", With: "", Agree: []string{"k2"}, Relationship: "same_resource", Sense: SenseSymmetric, Strength: KeyStrong,
	}
	pair := KeyLinkRule{
		Name: "pair", Join: JoinPair, Kind: "k3", With: "k4", Agree: nil, Relationship: "same_resource", Sense: SenseSymmetric, Strength: KeyWeak,
	}
	reference := KeyLinkRule{Name: "uses", Join: JoinReference, Kind: "k1", With: "", Agree: nil, Relationship: "uses", Sense: SenseForward, Strength: KeyStrong}
	require.NoError(t, ValidateKeyLinkRules([]KeyLinkRule{same, pair, reference}), "a reference, holders and a pair of one set, the references of a kind and its holders being two joins")

	changed := func(rule KeyLinkRule, change func(*KeyLinkRule)) []KeyLinkRule {
		change(&rule)
		return []KeyLinkRule{rule}
	}
	tooMany := make([]string, MaxKeyKinds+1)
	for i := range tooMany {
		tooMany[i] = "kind-" + strconv.Itoa(i)
	}
	for what, set := range map[string][]KeyLinkRule{
		"a rule that joins nothing":                     changed(same, func(r *KeyLinkRule) { r.Join = "" }),
		"a join that is none of the three":              changed(same, func(r *KeyLinkRule) { r.Join = "sideways" }),
		"holders that read forward":                     changed(same, func(r *KeyLinkRule) { r.Sense = SenseForward }),
		"a pair that reads inverse":                     changed(pair, func(r *KeyLinkRule) { r.Sense = SenseInverse }),
		"holders that name a second kind":               changed(same, func(r *KeyLinkRule) { r.With = "k9" }),
		"references that name a second kind":            changed(reference, func(r *KeyLinkRule) { r.With = "k9" }),
		"a pair with no second kind":                    changed(pair, func(r *KeyLinkRule) { r.With = "" }),
		"a pair of one kind":                            changed(pair, func(r *KeyLinkRule) { r.With = r.Kind }),
		"a pair whose second kind is not one a key has": changed(pair, func(r *KeyLinkRule) { r.With = "@k4" }),
		"references that name kinds to agree on":        changed(reference, func(r *KeyLinkRule) { r.Agree = []string{"k2"} }),
		"a pair that names kinds to agree on":           changed(pair, func(r *KeyLinkRule) { r.Agree = []string{"k2"} }),
		"holders that agree on their own kind":          changed(same, func(r *KeyLinkRule) { r.Agree = []string{r.Kind} }),
		"holders that agree on a kind twice":            changed(same, func(r *KeyLinkRule) { r.Agree = []string{"k2", "k2"} }),
		"holders that agree on a kind no key has":       changed(same, func(r *KeyLinkRule) { r.Agree = []string{"@k2"} }),
		"holders that agree on more kinds than bound":   changed(same, func(r *KeyLinkRule) { r.Agree = tooMany }),
		"a rule of holders with no relationship":        changed(same, func(r *KeyLinkRule) { r.Relationship = "" }),
	} {
		require.ErrorIs(t, ValidateKeyLinkRules(set), ErrInvalid, what)
	}

	other := same
	other.Name = "another"
	require.ErrorIs(t, ValidateKeyLinkRules([]KeyLinkRule{same, other}), ErrInvalid, "two rules that join the holders of one kind")
	reversed := pair
	reversed.Name, reversed.Kind, reversed.With = "reversed", pair.With, pair.Kind
	require.ErrorIs(t, ValidateKeyLinkRules([]KeyLinkRule{pair, reversed}), ErrInvalid, "two rules that join one pair of kinds, in either order")

	sharedHolders := same
	sharedHolders.Name, sharedHolders.Kind, sharedHolders.Agree = "shared", "k3", nil
	require.ErrorIs(t, ValidateKeyLinkRules([]KeyLinkRule{sharedHolders, pair}), ErrInvalid, "holders of a kind that a pair joins, which many resources hold a value of")
	sharedAgreed := same
	sharedAgreed.Name, sharedAgreed.Agree = "agreeing", []string{"k4"}
	require.ErrorIs(t, ValidateKeyLinkRules([]KeyLinkRule{sharedAgreed, pair}), ErrInvalid, "holders that are compared on a kind that a pair joins")
}

func TestTwoSetsOfRulesAreTheSameWhenEveryRuleIsAndTheOrderIs(t *testing.T) {
	t.Parallel()
	same := KeyLinkRule{
		Name: "same", Join: JoinHolders, Kind: "k1", With: "", Agree: []string{"k2", "k3"}, Relationship: "same_resource", Sense: SenseSymmetric, Strength: KeyStrong,
	}
	uses := KeyLinkRule{Name: "uses", Join: JoinReference, Kind: "k1", With: "", Agree: nil, Relationship: "uses", Sense: SenseForward, Strength: KeyStrong}
	assert.True(t, EqualKeyLinkRules(nil, nil))
	assert.True(t, EqualKeyLinkRules([]KeyLinkRule{same, uses}, []KeyLinkRule{same, uses}))
	assert.False(t, EqualKeyLinkRules([]KeyLinkRule{same, uses}, []KeyLinkRule{uses, same}), "the order of a set is part of it")
	fewer := same
	fewer.Agree = []string{"k2"}
	assert.False(t, EqualKeyLinkRules([]KeyLinkRule{same}, []KeyLinkRule{fewer}), "the kinds that holders are compared on are part of a rule")
	pair := KeyLinkRule{Name: "pair", Join: JoinPair, Kind: "k1", With: "k2", Agree: nil, Relationship: "same_resource", Sense: SenseSymmetric, Strength: KeyStrong}
	other := pair
	other.With = "k3"
	assert.False(t, EqualKeyLinkRules([]KeyLinkRule{pair}, []KeyLinkRule{other}), "the second kind of a pair is part of a rule")
	assert.False(t, EqualKeyLinkRules([]KeyLinkRule{pair}, nil))
}

func TestTheQueriesOfTheNewReadsRefuseWhatNoImplementationCanServe(t *testing.T) {
	t.Parallel()
	node := Ref{Environment: "env", Type: "widgets", Scope: "", Name: "w-0"}
	allow := []Population{{Environment: "env", Type: "widgets", Scope: ""}}
	path := PathQuery{From: node, To: node, Direction: PathDown, At: "", MaxHops: 0, Relationships: nil, Links: false, Allow: allow}
	require.NoError(t, path.Validate())
	path.Direction = ""
	require.ErrorIs(t, path.Validate(), ErrInvalid, "a path with no direction")
	path.Direction, path.MaxHops = PathAny, MaxPathHops+1
	require.ErrorIs(t, path.Validate(), ErrInvalid, "a path of more hops than the bound")

	later, earlier := InstantFromMicros(2), InstantFromMicros(1)
	diff := DiffQuery{Root: node, Up: 1, Down: 1, Relationships: nil, Links: false, From: earlier, To: later, Allow: allow}
	require.NoError(t, diff.Validate())
	diff.From = ""
	require.ErrorIs(t, diff.Validate(), ErrInvalid, "a diff that has no start")
	diff.From, diff.To = later, earlier
	require.ErrorIs(t, diff.Validate(), ErrInvalid, "a diff that starts after its end")

	feed := PopulationChangesQuery{Populations: allow, From: "", To: "", Limit: 0, Cursor: "", Allow: allow}
	require.NoError(t, feed.Validate())
	feed.Populations = nil
	require.ErrorIs(t, feed.Validate(), ErrInvalid, "a feed of no population")
	feed.Populations, feed.Limit = allow, MaxChangeEntries+1
	require.ErrorIs(t, feed.Validate(), ErrInvalid, "a page larger than the bound")

	keys := KeyChangesQuery{Kinds: []string{"aws.arn"}, From: "", To: "", Limit: 0, Cursor: "", Allow: allow}
	require.NoError(t, keys.Validate())
	keys.Kinds = make([]string, MaxKeyKinds+1)
	for i := range keys.Kinds {
		keys.Kinds[i] = "kind-" + strconv.Itoa(i)
	}
	require.ErrorIs(t, keys.Validate(), ErrInvalid, "more kinds than the bound")

	runs := PopulationActionRunsQuery{Populations: nil, From: "", To: "", Limit: 0, Cursor: "", Allow: allow}
	require.ErrorIs(t, runs.Validate(), ErrInvalid, "a read of runs of no population")

	require.NoError(t, CapRequest{Environment: "env", Bytes: 0}.Validate(), "a cap of zero removes it")
	require.NoError(t, CapRequest{Environment: "env", Bytes: 1}.Validate())
	require.ErrorIs(t, CapRequest{Environment: "", Bytes: 1}.Validate(), ErrInvalid)
	require.ErrorIs(t, CapRequest{Environment: "env", Bytes: -1}.Validate(), ErrInvalid)
}

func TestAHistoryThatIsUnavailableAnswersTheNewCallsAsItAnswersTheOthers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	backend := NewUnavailable(ReasonFile)
	node := Ref{Environment: "env", Type: "widgets", Scope: "", Name: "w-0"}

	_, err := backend.Path(ctx, PathQuery{From: node, To: node, Direction: PathDown, At: "", MaxHops: 0, Relationships: nil, Links: false, Allow: nil})
	require.ErrorIs(t, err, ErrUnavailable)
	_, err = backend.Diff(ctx, DiffQuery{Root: node, Up: 0, Down: 0, Relationships: nil, Links: false, From: InstantFromMicros(1), To: "", Allow: nil})
	require.ErrorIs(t, err, ErrUnavailable)
	_, err = backend.PopulationChanges(ctx, PopulationChangesQuery{
		Populations: []Population{{Environment: "env", Type: "widgets", Scope: ""}}, From: "", To: "", Limit: 0, Cursor: "", Allow: nil,
	})
	require.ErrorIs(t, err, ErrUnavailable)
	_, err = backend.KeyChanges(ctx, KeyChangesQuery{Kinds: nil, From: "", To: "", Limit: 0, Cursor: "", Allow: nil})
	require.ErrorIs(t, err, ErrUnavailable)
	_, err = backend.PopulationActionRuns(ctx, PopulationActionRunsQuery{
		Populations: []Population{{Environment: "env", Type: "widgets", Scope: ""}}, From: "", To: "", Limit: 0, Cursor: "", Allow: nil,
	})
	require.ErrorIs(t, err, ErrUnavailable)
	require.ErrorIs(t, backend.SetKeyLinkRules(ctx, nil), ErrUnavailable)
	require.ErrorIs(t, backend.SetCap(ctx, CapRequest{Environment: "env", Bytes: 1}), ErrUnavailable)
}
