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
		return KeyLinkRule{Name: name, Kind: kind, Relationship: relationship, Sense: SenseForward, Strength: KeyStrong}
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
