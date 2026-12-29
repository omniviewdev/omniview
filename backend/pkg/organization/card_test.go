package organization

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/systemdigest"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

func labels(card Card) []string {
	out := make([]string, len(card.Words))
	for i, word := range card.Words {
		out[i] = word.Label
	}
	return out
}

func TestACardSaysEachFieldWithWhoAndWhen(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "c", Name: "c"}})
	empty := r.Card("acme", "c")
	assert.Equal(t, CardField{}, empty.Owner)
	assert.Empty(t, empty.Tags)
	assert.Empty(t, empty.Locked)
	_, there := r.Snapshot().At("acme", "c")
	assert.False(t, there, "to look at a card makes none")

	first := r.must("ann", r.sets("c", "owner", "red"), Step{Do: AddTag, At: at("c"), Value: raw("Payments")}, Step{Do: AddTag, At: at("c"), Value: raw("billing")},
		Step{Do: PutLink, At: at("c"), Value: raw(map[string]string{"title": "Runbook", "address": "https://wiki.example/run"})})
	second := r.must("bob", r.sets("c", "note", "call Ann"), r.sets("c", "favourite", true))

	card := r.Card("acme", "c")
	assert.Equal(t, second.Revision, card.Revision)
	assert.Equal(t, CardField{Set: true, Value: "red", Revision: first.Revision, By: "ann", At: r.marks("c").Owner.Stamp.At}, card.Owner)
	assert.Equal(t, Actor("bob"), card.Note.By)
	assert.True(t, card.Favourite.Set)
	assert.Empty(t, card.Favourite.Value, "a place in the list is no value that a person reads")
	require.Len(t, card.Tags, 2)
	assert.Equal(t, "billing", card.Tags[0].Text)
	require.Len(t, card.Links, 1)
	assert.Equal(t, "https://wiki.example/run", card.Links[0].Address)
	assert.NotEmpty(t, card.Links[0].ID)

	r.must("ann", Step{Do: Clear, At: at("c"), Field: "note", Was: r.was("c", "note")})
	cleared := r.Card("acme", "c").Note
	assert.False(t, cleared.Set)
	assert.Equal(t, Actor("ann"), cleared.By, "a cleared field says who cleared it")
	assert.NotZero(t, cleared.Revision)
}

func TestTheUsualWordsAreThereFromTheStart(t *testing.T) {
	r := newRig(t)
	assert.Equal(t, []string{"Production", "Staging", "Development", "Testing"}, labels(r.Card("acme", "c")))
	assert.True(t, r.Card("acme", "c").Words[0].Production)
	assert.False(t, r.Card("acme", "c").Words[1].Production)

	one := r.must("ann", r.sets("c", "environment", "production"))
	r.must("ann", r.sets("d", "environment", "production"))
	r.restart()
	require.NoError(t, r.undoes("ann", one.Revision), "one card does not hold the word of another")
	assert.False(t, r.Card("acme", "c").Environment.Set)
	assert.Equal(t, "production", r.Card("acme", "d").Environment.Value)

	r.must("ann", word("live", "Live", true), r.sets("c", "environment", "live"))
	assert.Equal(t, []string{"Production", "Staging", "Development", "Testing", "Live"}, labels(r.Card("acme", "c")))
	for _, label := range []string{"live", " LIVE ", "production"} {
		_, err := r.change("ann", word("other", label, false))
		require.ErrorIs(t, err, errThere, label)
	}
	r.must("ann", word("production", "Prod", true))
	assert.Equal(t, []string{"Prod", "Staging", "Development", "Testing", "Live"}, labels(r.Card("acme", "c")), "a person may call it otherwise")
}

func TestAPluginThatKeepsItsCardsIsNotChangedHere(t *testing.T) {
	r := newRig(t)
	r.keepers = []string{"keeper"}
	r.restart()
	r.Listed("keeper", []Listed{{Connection: "c", Name: "c"}})
	group := r.must("ann", Step{Do: CreateGroup, Value: raw(map[string]any{"name": "Mine", "folder": true})}).Made[0]
	key := &AddressKey{Plugin: "keeper", Connection: "c"}
	require.NoError(t, r.PutAway(as("ann"), "keeper", "gone", true))
	r.Lay("keeper", Rows{Favourites: []string{"gone"}}, nil)
	require.NoError(t, r.PutAway(as("ann"), "keeper", "gone", true))
	thing, there := r.Snapshot().At("keeper", "gone")
	require.True(t, there, "that it was taken off Home is the host's to keep")

	before := asRead(t, r.doc())
	for name, step := range map[string]Step{
		"a field":            {Do: Set, At: key, Field: "owner", Value: raw("red"), Was: new(uint64(0))},
		"a tag":              {Do: AddTag, At: key, Value: raw("x")},
		"a link":             {Do: PutLink, At: key, Value: raw(map[string]string{"title": "x", "address": "https://x.example"})},
		"a favourite":        {Do: Set, At: key, Field: "favourite", Value: raw(true), Was: new(uint64(0))},
		"a member":           {Do: AddMember, Group: group, At: key},
		"one with an id":     {Do: AddTag, Thing: thing, Value: raw("x")},
		"a member by its id": {Do: AddMember, Group: group, Thing: thing},
	} {
		_, err := r.change("ann", Step{Do: AddTag, At: at("c"), Value: raw("with it")}, step)
		var refusal RefusalError
		require.ErrorAs(t, err, &refusal, name)
		assert.Contains(t, refusal.Error(), "keeper", name)
	}
	assert.Equal(t, before, asRead(t, r.doc()), "nothing of a change with such a step is made")

	assert.True(t, r.Card("keeper", "c").Kept)
	assert.False(t, r.Card("acme", "c").Kept)
	assert.Equal(t, []string{"keeper"}, r.Home().Page(0).Keepers)
}

func TestALinkIsAPageOfTheWeb(t *testing.T) {
	r := newRig(t)
	for _, address := range []string{
		"javascript:alert(1)", "JavaScript:alert(1)", " javascript:alert(1)", "java\nscript:alert(1)", "file:///etc/passwd", "https://user:pass@x.example/", "https://user@x.example/", "data:text/html,x", "vbscript:x", "//host/x", "host/x", "https:", "https:///x", "http:x", "blob:https://x", "",
	} {
		_, err := r.change("ann", Step{Do: PutLink, At: at("c"), Value: raw(map[string]string{"title": "x", "address": address})})
		var refusal RefusalError
		require.ErrorAs(t, err, &refusal, address)
	}
	assert.Empty(t, r.Card("acme", "c").Links)
	r.must("ann", Step{Do: PutLink, At: at("c"), Value: raw(map[string]string{"title": "x", "address": " HTTPS://x.example/a?b#c "})})
	assert.Equal(t, "HTTPS://x.example/a?b#c", r.Card("acme", "c").Links[0].Address)
}

// A window is told a card in one answer, which has a limit: a card that is over it could not be shown, and so not be made smaller.
func TestACardThatIsSavedCanBeShown(t *testing.T) {
	r := newRig(t)
	for i := range maxWords {
		r.must("ann", word(fmt.Sprint("w", i), fmt.Sprint(i, strings.Repeat("ü", 120)), true))
	}
	var err error
	for i := range maxLinks {
		_, err = r.change("ann", Step{Do: PutLink, At: at("c"), Value: raw(map[string]string{"title": strings.Repeat("\"", maxTextBytes), "address": "https://x.example/" + strings.Repeat("a", 2000)})})
		if err != nil {
			break
		}
		_, err = r.change("ann", r.sets("c", "note", strings.Repeat("\"", 250*(i+1))))
		if err != nil {
			break
		}
	}
	for i := range maxTags {
		_, _ = r.change("ann", Step{Do: AddTag, At: at("c"), Value: raw(fmt.Sprint(i, strings.Repeat("𝕏", 60)))})
	}
	card, marshalErr := jsonv2.Marshal(r.Card("acme", "c"))
	require.NoError(t, marshalErr)
	assert.Less(t, len(card), 64<<10)
	assert.Greater(t, len(card), 32<<10, "there is room for much")
	tag := r.Card("acme", "c").Tags
	if len(tag) != 0 {
		r.must("ann", Step{Do: DropTag, At: at("c"), Value: raw(tag[0].Text)})
	}
	r.must("ann", r.sets("c", "owner", "red"))
}

// What was said of the system that was there before is marked: each of it is taken back or said again by a person.
func TestACardMarksWhatWasSaidOfAnEarlierSystem(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "c", Name: "c", Target: "one"}})
	r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u1")})
	r.must("ann", r.sets("c", "environment", "production"), r.sets("c", "owner", "red"), r.sets("c", "owner", "Ann"), Step{Do: AddTag, At: at("c"), Value: raw("x")})
	assert.Empty(t, r.Card("acme", "c").Environment.Doubt)
	r.Listed("acme", []Listed{{Connection: "c", Name: "c", Target: "two"}})
	r.SystemSeen("acme", "c", []link.ConnectionKey{cluster("u2")})

	card := r.Card("acme", "c")
	assert.Equal(t, DoubtReplaced, card.Environment.Doubt)
	assert.Equal(t, DoubtReplaced, card.Owner.Doubt)
	assert.Equal(t, DoubtReplaced, card.Tags[0].Doubt)

	r.must("ann", r.sets("c", "environment", "production"), Step{Do: AddTag, At: at("c"), Value: raw("x")}, Step{Do: Clear, At: at("c"), Field: "owner", Was: r.was("c", "owner")})
	card = r.Card("acme", "c")
	assert.Empty(t, card.Environment.Doubt)
	assert.Empty(t, card.Tags[0].Doubt)
	assert.Empty(t, card.Owner.Doubt)
}

// heard keeps all that is logged.
type heard struct {
	logging.Logger
	mu  sync.Mutex
	all strings.Builder
}

func (h *heard) note(message string, fields []any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fmt.Fprintf(&h.all, "%s %+v\n", message, fields)
}

func (h *heard) Debugw(_ context.Context, message string, fields ...any) { h.note(message, fields) }
func (h *heard) Infow(_ context.Context, message string, fields ...any)  { h.note(message, fields) }
func (h *heard) Warnw(_ context.Context, message string, fields ...any)  { h.note(message, fields) }
func (h *heard) Errorw(_ context.Context, message string, fields ...any) { h.note(message, fields) }

func TestNothingTypedIsLoggedOrInARefusal(t *testing.T) {
	r := newRig(t)
	r.Close()
	log := &heard{Logger: logging.NewNop()}
	in := files{dir: r.dir, sync: r.sync}
	service, err := open(Options{Dir: r.dir, Channel: "stable", Settings: r.settings, Logger: log, Keepers: []string{"keeper"}}, in, r.now)
	require.NoError(t, err)
	r.Service = service

	const typed = "SENTINEL"
	long := strings.Repeat(typed, 1000)
	link := func(address string) jsontext.Value { return raw(map[string]string{"title": typed, "address": address}) }
	r.must("ann", word("w1", typed, true), r.sets("c", "owner", typed), Step{Do: AddTag, At: at("c"), Value: raw(typed)}, Step{Do: PutLink, At: at("c"), Value: link("https://" + typed + ".example")})
	var said strings.Builder
	for _, steps := range [][]Step{
		{{Do: PutLink, At: at("c"), Value: link("javascript:" + typed)}},
		{{Do: PutLink, At: at("c"), Value: link("http://%" + typed)}},
		{r.sets("c", "note", long)},
		{{Do: AddTag, At: at("c"), Value: raw(long)}},
		{r.sets("c", "environment", typed)},
		{r.sets("c", "criticality", typed)},
		{word("w2", typed, false)},
		{{Do: AddTag, At: &AddressKey{Plugin: "keeper", Connection: typed}, Value: raw(typed)}},
		{{Do: Verb(typed), At: at("c")}},
	} {
		_, err = r.change("ann", steps...)
		require.Error(t, err)
		said.WriteString(err.Error())
	}
	r.flushes(func(*os.File) error { return &fs.PathError{Op: "sync", Path: typed, Err: syscall.ENOSPC} })
	_, err = r.change("ann", r.sets("c", "note", typed))
	require.Error(t, err)
	said.WriteString(err.Error())
	r.flushes(memoryOnly)
	r.Close()
	assert.NotContains(t, said.String(), typed)
	assert.NotContains(t, log.all.String(), typed)
}

// Every build since the first refuses a file with a mark whose word has no row, and a later one may know other usual words.
func TestAWordThatIsUsedHasARow(t *testing.T) {
	r := newRig(t)
	holds := func(because string) {
		t.Helper()
		for _, marks := range r.doc().Marks {
			if marks.Environment.Set {
				assert.Contains(t, r.doc().Words, rowKey[WordID]{ID: marks.Environment.Value, Source: Person}, because)
			}
		}
	}
	first := r.must("ann", r.sets("c", "environment", "production"))
	assert.Equal(t, "Production", r.doc().Words[rowKey[WordID]{ID: "production", Source: Person}].Label)
	r.must("ann", r.sets("d", "environment", "production"))
	r.restart()
	require.NoError(t, r.undoes("ann", first.Revision))
	holds("another card uses it")
	renamed := r.must("ann", word("production", "Prod", true))
	require.NoError(t, r.undoes("ann", renamed.Revision))
	holds("its other name was taken back")
	r.must("ann", Step{Do: DropWord, Field: "production"})
	holds("its row was dropped")
	assert.Equal(t, "Production", r.Card("acme", "d").Words[0].Label)
}

func TestAMarkWithAWordThatIsNotThereCostsNothingElse(t *testing.T) {
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "c", Name: "c"}})
	r.must("ann", word("live", "Live", true), r.sets("c", "environment", "live"), r.sets("c", "owner", "Ann"))
	r.Close()
	d := r.doc().draftOf()
	delete(d.Words, rowKey[WordID]{ID: "live", Source: Person})
	file, err := encode(d)
	require.NoError(t, err)
	r.put(FileName, file)
	r.start()
	assert.Equal(t, StateSound, r.Opening().State)
	card := r.Card("acme", "c")
	assert.Equal(t, "Ann", card.Owner.Value)
	assert.Equal(t, "live", card.Environment.Value)
	assert.Equal(t, "Not known here", r.Home().Rows[0].Word)

	owner := r.must("ann", r.sets("c", "owner", "Bob"))
	require.NoError(t, r.undoes("ann", owner.Revision), "what else the card says can be undone")
	assert.Equal(t, "Ann", r.Card("acme", "c").Owner.Value)
	r.must("ann", r.sets("c", "environment", "live"))
	_, err = r.change("ann", r.sets("d", "environment", "live"))
	require.ErrorIs(t, err, errWord, "no other card gets it")
	cleared := r.must("ann", Step{Do: Clear, At: at("c"), Field: "environment", Was: r.was("c", "environment")})
	require.NoError(t, r.undoes("ann", cleared.Revision), "the card had it")
	assert.Equal(t, "live", r.Card("acme", "c").Environment.Value)
	r.restart()
	assert.Equal(t, StateSound, r.Opening().State)
	assert.Equal(t, "live", r.Card("acme", "c").Environment.Value)
}

func TestAnUndoDoesNotBringBackAWordThatWasTakenAwayLater(t *testing.T) {
	r := newRig(t)
	r.must("ann", word("live", "Live", true), r.sets("c", "environment", "live"))
	cleared := r.must("ann", Step{Do: Clear, At: at("c"), Field: "environment", Was: r.was("c", "environment")})
	dropped := r.must("bob", Step{Do: DropWord, Field: "live", Was: new(r.doc().Words[rowKey[WordID]{ID: "live", Source: Person}].Stamp.Rev)})
	require.ErrorContains(t, r.undoes("ann", cleared.Revision), "bob changed this again")
	require.NoError(t, r.undoes("bob", dropped.Revision))
	require.NoError(t, r.undoes("ann", cleared.Revision))
	assert.Equal(t, "live", r.Card("acme", "c").Environment.Value)
}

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
		result := ask(name, seen, set("favourite", true), step)
		require.Len(t, result.Conflicts, 1, name)
		assert.Equal(t, 1, result.Conflicts[0].Step, name)
		assert.Equal(t, DoubtReplaced, result.Conflicts[0].Doubt, name)
		assert.Equal(t, r.Snapshot().Revision(), result.Conflicts[0].Revision, name)
	}
	assert.Equal(t, before, asRead(t, r.doc()))
	assert.Empty(t, ask("look", seen, set("favourite", true)).Conflicts, "the look is of the place")
	again := ask("again", r.Snapshot().Revision(), set("owner", "Ann"))
	assert.Empty(t, again.Conflicts, "the person knows now")
	assert.Empty(t, r.Card("acme", "c").Owner.Doubt)
}

func TestTwoWindowsAndOneLink(t *testing.T) {
	r := newRig(t)
	link := func(address string) jsontext.Value { return raw(map[string]string{"title": "x", "address": address}) }
	id := r.must("ann", Step{Do: PutLink, At: at("c"), Value: link("https://a.example")}).Made[1]
	was := func() *uint64 { return new(r.Card("acme", "c").Links[0].Revision) }
	first := was()
	r.must("ann", Step{Do: PutLink, At: at("c"), Field: id, Value: link("https://b.example"), Was: first})
	result, err := r.change("bob", Step{Do: DropLink, At: at("c"), Field: id, Was: first})
	require.NoError(t, err)
	require.Len(t, result.Conflicts, 1, "it was edited")
	assert.True(t, result.Conflicts[0].Set)
	_, err = r.change("bob", Step{Do: DropLink, At: at("c"), Field: id})
	require.ErrorIs(t, err, errMissing)

	edit := Step{Do: PutLink, At: at("c"), Field: id, Value: link("https://c.example"), Was: was()}
	r.must("ann", Step{Do: DropLink, At: at("c"), Field: id, Was: was()})
	result, err = r.change("bob", edit)
	require.NoError(t, err)
	require.Len(t, result.Conflicts, 1, "it was removed")
	assert.False(t, result.Conflicts[0].Set)
	assert.Equal(t, Actor("ann"), result.Conflicts[0].By)
	assert.False(t, result.Conflicts[0].At.IsZero())
	r.must("bob", Step{Do: DropLink, At: at("c"), Field: id, Was: first})
	edit.Was = &result.Conflicts[0].Revision
	r.must("bob", edit)
	assert.Equal(t, "https://c.example", r.Card("acme", "c").Links[0].Address)
	assert.Equal(t, id, r.Card("acme", "c").Links[0].ID)
}

// A newer build may know more of them. One that is there is kept and said again, and no other is made here.
func TestAnImportanceThatThisBuildDoesNotKnowIsKept(t *testing.T) {
	r := newRig(t)
	r.must("ann", r.sets("c", "criticality", "critical"))
	r.Close()
	d := r.doc().draftOf()
	for key, marks := range d.Marks {
		marks.Criticality.Value = "high"
		d.Marks[key] = marks
	}
	file, err := encode(d)
	require.NoError(t, err)
	r.put(FileName, file)
	r.start()
	r.must("ann", r.sets("c", "owner", "Ann"))
	r.must("ann", r.sets("c", "criticality", "high"))
	assert.Equal(t, "high", r.Card("acme", "c").Criticality.Value)
	_, err = r.change("ann", r.sets("d", "criticality", "high"))
	require.ErrorIs(t, err, errValue)
}

func TestAnUndoThatIsRefusedSaysWhoAndWhenAsAPersonReadsIt(t *testing.T) {
	r := newRig(t)
	r.Close()
	at0 := time.Date(2026, 12, 28, 14, 2, 0, 0, time.Local)
	var hour atomic.Int64
	r.now = func() time.Time { return at0.Add(time.Duration(hour.Load()) * time.Hour) }
	r.start()
	first := r.must("person", r.sets("c", "owner", "Ann"))
	r.must("person", r.sets("c", "owner", "Bob"))
	for hours, sentence := range map[int64]string{
		1:   "You changed this again today 14:02. Undo that change first.",
		24:  "You changed this again yesterday 14:02. Undo that change first.",
		240: "You changed this again 2026-12-28. Undo that change first.",
	} {
		hour.Store(hours)
		require.EqualError(t, r.undoes("person", first.Revision), sentence)
	}
}

func TestATextOfOneLineShowsAllOfItself(t *testing.T) {
	r := newRig(t)
	link := func(title, address string) Step {
		return Step{Do: PutLink, At: at("c"), Value: raw(map[string]string{"title": title, "address": address})}
	}
	for name, step := range map[string]Step{
		"a zero-width space in a word": word("w", "Prod\u200buction", false), "a filler alone as a word": word("w", "\u3164", false), "a joiner in a word that is there": word("w", "Prod\u200duction", false),
		"a direction in a title": link("run\u202ebook", "https://x.example"), "a line in a title": link("a\nb", "https://x.example"), "a zero-width space in an address": link("x", "https://x.example/\u200ba"),
		"a joiner in an address": link("x", "https://x.example/\u200da"), "a tag": {Do: AddTag, At: at("c"), Value: raw("e\ufeffu")}, "an owner": r.sets("c", "owner", "A\u2066nn"),
	} {
		_, err := r.change("ann", step)
		var refusal RefusalError
		require.ErrorAs(t, err, &refusal, name)
	}
	r.must("ann", word("w", "Família 👩\u200d💻", false), link("نامه\u200cها", "https://x.example/é"), r.sets("c", "note", "two\nlines"))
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
			if doubt == "" {
				return
			}
			assert.Empty(t, r.Card("acme", "c").Tags, "a stale read writes nothing")
			again, err := r.Change(as("ann"), Change{Operation: "again", Seen: result.Conflicts[0].Revision, Steps: []Step{{Do: AddTag, At: at("c"), Value: raw("x")}}})
			require.NoError(t, err)
			assert.Empty(t, again.Conflicts, "who has seen the change can save")
			assert.Len(t, r.Card("acme", "c").Tags, 1)
		})
	}
}
