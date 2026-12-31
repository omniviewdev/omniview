package runs

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestTheReferenceOpensAfterARestart(t *testing.T) {
	type side struct{ place, hint, system, moved, authority string }
	for name, c := range map[string]struct {
		then, now side
		want      Proof
	}{
		"place, both":                     {side{place: "x"}, side{place: "x"}, SameAccount},
		"place, both, all else differs":   {side{"x", "h1", "s1", "m1", "a1"}, side{"x", "h2", "s2", "m2", "a2"}, SameAccount},
		"place differs, all else equal":   {side{"x", "h", "s", "m", "a1"}, side{"y", "h", "s", "m", "a1"}, Another},
		"place only then":                 {side{"x", "h", "s", "", "a1"}, side{"", "h", "s", "", "a1"}, NotProven},
		"place only now":                  {side{"", "h", "s", "", "a1"}, side{"x", "h", "s", "", "a1"}, NotProven},
		"hint, both":                      {side{hint: "h", system: "s1"}, side{hint: "h", system: "s2"}, SameAccount},
		"hint, both, moved since":         {side{hint: "h", moved: "m1"}, side{hint: "h", moved: "m2"}, NotProven},
		"hint, both, first move since":    {side{hint: "h"}, side{hint: "h", moved: "m1"}, NotProven},
		"hint, both, after the same move": {side{hint: "h", moved: "m1"}, side{hint: "h", moved: "m1"}, SameAccount},
		"hint differs":                    {side{hint: "h1", system: "s"}, side{hint: "h2", system: "s"}, Another},
		"hint only then":                  {side{hint: "h", system: "s"}, side{system: "s"}, NotProven},
		"hint only now":                   {side{system: "s"}, side{hint: "h", system: "s"}, NotProven},
		"system, both":                    {side{system: "s"}, side{system: "s", authority: "a2"}, SameAccount},
		"system, rebuilt and accepted":    {side{system: "s"}, side{system: "s", moved: "m1"}, NotProven},
		"system differs proves nothing":   {side{system: "s1", authority: "a1"}, side{system: "s2", authority: "a1"}, NotProven},
		"system only then":                {side{system: "s", authority: "a1"}, side{authority: "a1"}, NotProven},
		"system only now":                 {side{authority: "a1"}, side{system: "s", authority: "a1"}, NotProven},
		"none, the same authority":        {side{authority: "a1"}, side{authority: "a1"}, SameAccount},
		"none, moved since":               {side{authority: "a1"}, side{authority: "a1", moved: "m1"}, NotProven},
		"none, a move that is not saved":  {side{authority: "a1"}, side{authority: "a1", moved: MovedUnsaved}, NotProven},
		"none, after a restart":           {side{authority: "a1"}, side{authority: "a2"}, NotProven},
		"nothing at all":                  {side{}, side{}, NotProven},
		"hint, a move that is not saved":  {side{hint: "h", moved: MovedUnsaved}, side{hint: "h", moved: MovedUnsaved}, NotProven},
		"place, a move that is not saved": {side{place: "x"}, side{place: "x", moved: MovedUnsaved}, SameAccount},
	} {
		t.Run(name, func(t *testing.T) {
			f := run("A", press1, LaneWrite)
			f.Head.Place, f.Hint, f.System, f.Moved, f.Head.Target.Authority = c.then.place, c.then.hint, c.then.system, c.then.moved, c.then.authority
			f.Reference = reference("db-1")
			ended(resourcev2.Succeeded, resourcev2.EffectAll, start)(&f)
			now := Now{Up: true, Place: c.now.place, Hint: c.now.hint, System: c.now.system, Moved: c.now.moved, Authority: c.now.authority}
			require.Equal(t, c.want, Same(f, now))
			now.Authority = "today"
			if c.then.authority != "" && c.then.authority == c.now.authority {
				now.Authority = c.now.authority
			}
			view := ViewOf(f, now, "", start)
			if c.want == SameAccount {
				require.Equal(t, now.Authority, view.Reference.Address.Authority)
				require.Equal(t, "a1", f.Reference.Address.Authority, "the file is not touched")
				require.Contains(t, view.Can, CanOpen)
			} else {
				require.Nil(t, view.Reference)
				require.NotContains(t, view.Can, CanOpen)
			}
			require.NotEmpty(t, view.Words)
			for _, closed := range []Now{{Moving: true, Up: true, Place: now.Place, Authority: "a"}, {Place: now.Place, Authority: "a"}} {
				require.Equal(t, NotProven, Same(f, closed), "not up, or a move waits")
				require.Nil(t, ViewOf(f, closed, "", start).Reference)
			}
		})
	}
}

// Every legal end, with who ended it: its words, each once, and none missing.
func TestEveryEndHasItsOwnWords(t *testing.T) {
	ends := map[string]string{
		"refused none":    "Not created",
		"refused some":    "Not created. But part of it was seen",
		"refused all":     "Not created. But it was seen",
		"succeeded all":   "Created",
		"succeeded none":  "It was there already",
		"failed none":     "Failed. Nothing was created",
		"failed some":     "Failed. Part of it was created",
		"failed all":      "Failed, but it was created",
		"failed unknown":  "Failed. Not known what was created",
		"unknown unknown": "Not known if it was created",
		"unknown some":    "Part of it was created. Final state not known",
		"unknown all":     "Created. Final state not known",
	}
	stopped := map[string]string{
		"unknown unknown": "It may have been created", "unknown some": "Part of it was created", "unknown all": "It was created",
	}
	f := withoutEffects(run("A", press1, LaneWrite))
	seen := map[string]string{}
	once := func(key, words string) {
		require.NotContains(t, seen, words, "%s and %s read the same", key, seen[words])
		seen[words] = key
	}
	walked := 0
	for _, o := range []resourcev2.Outcome{resourcev2.Refused, resourcev2.Succeeded, resourcev2.Failed, resourcev2.Unknown, "later"} {
		for _, e := range []resourcev2.Effect{resourcev2.EffectNone, resourcev2.EffectSome, resourcev2.EffectAll, resourcev2.EffectUnknown, "later"} {
			ended(o, e, start)(&f)
			view := ViewOf(f, Now{}, "", start)
			key := view.Outcome + " " + view.Effect
			require.Equal(t, ends[key], view.Words, key)
			require.NotEmpty(t, view.Words, "%s/%s", o, e)
			if key != string(o)+" "+string(e) {
				continue // It is not legal, and it was read as another one.
			}
			walked++
			once(key, view.Words)
			for by, before := range map[string]string{EndedByPerson: "You stopped checking. ", EndedByRemoved: "Its connection was removed. "} {
				f.EndedBy = by
				words := ViewOf(f, Now{}, "", start).Words
				if o == resourcev2.Unknown {
					require.Equal(t, before+stopped[key], words)
					once(key+by, words)
				} else {
					require.Equal(t, ends[key], words)
				}
			}
		}
	}
	require.Equal(t, len(ends), walked)
	ended(resourcev2.Unknown, resourcev2.EffectUnknown, start)(&f)
	f.EndedBy, f.Code = EndedByHost, CodeClosed
	require.Equal(t, "Omniview was closed. It may have been created", ViewOf(f, Now{}, "", start).Words)
	ended(resourcev2.Succeeded, resourcev2.EffectAll, start)(&f)
	f.Usable = true
	require.Equal(t, "Created, ready", ViewOf(f, Now{}, "The plugin says this.", start).Words)
	require.Equal(t, "The plugin says this.", ViewOf(f, Now{}, "The plugin says this.", start).Said)
}

func TestEveryPauseHasItsWords(t *testing.T) {
	const noContact = "No contact since 10:00. It may still be running"
	for paused, want := range map[string]string{
		"":                            "Creating db-1, 3 min",
		PausedRestart:                 "Checking if it was created",
		PausedLooking:                 "Checking if it was created",
		resourcev2.PausedSignIn:       "Sign in to see how it stands",
		resourcev2.PausedNotAllowed:   "No permission to check. It may still be running",
		resourcev2.PausedAnotherPlace: "The connection now reaches another account. Not checked",
		resourcev2.PausedNotConnected: "Not connected. It may still be running",
		resourcev2.PausedUnreadable:   "Update Store to check this",
		resourcev2.PausedNoContact:    noContact,
		"later":                       noContact,
	} {
		f := run("A", press1, LaneWrite)
		f.Paused = paused
		view := ViewOf(f, Now{PluginName: "Store"}, "", start.Add(3*time.Minute))
		require.Equal(t, want, view.Words, paused)
		require.Empty(t, view.Outcome)
		can := []string{CanStopChecking}
		switch paused {
		case resourcev2.PausedSignIn:
			can = []string{CanSignIn, CanStopChecking}
		case resourcev2.PausedNotConnected:
			can = []string{CanConnect, CanStopChecking}
		}
		require.Equal(t, can, view.Can, paused)
	}
	f := run("A", press1, LaneMutate)
	require.Empty(t, ViewOf(f, Now{}, "", start).Can, "nobody checks an older call, so nobody can stop it")
	f.Waits = []string{"a disk", "an address"}
	require.Equal(t, "Creating db-1. Waiting: a disk, an address", ViewOf(f, Now{}, "", start).Words)
	f.Waits, f.Head.Name, f.Ended = nil, "", 1
	require.Equal(t, "Found again. Creating, 2 h 5 min", ViewOf(f, Now{}, "", start.Add(125*time.Minute)).Words)
	require.Equal(t, "Found again. Creating, 0 s", ViewOf(f, Now{}, "", start.Add(-time.Minute)).Words, "a clock that was set back")
	f.Paused = resourcev2.PausedNoContact
	require.Equal(t, "No contact since 2 Jan 10:00. It may still be running", ViewOf(f, Now{}, "", start.Add(48*time.Hour)).Words)
}

// Every word of a side effect with every change of an object, seen and not seen.
func TestEverySideEffectHasItsWords(t *testing.T) {
	does := map[string]string{"creates": "Created", "changes": "Changed", "keeps": "Kept", "removes": "Removed"}
	possible := map[string]string{
		"creates": "Can have created", "changes": "Can have changed", "keeps": "Can have kept", "removes": "Can have removed",
	}
	changes := map[string]string{"": "", "created": "Created", "updated": "Changed", "deleted": "Removed", "kept": "Kept", "later": ""}
	f := run("A", press1, LaneWrite)
	ended(resourcev2.Succeeded, resourcev2.EffectAll, start)(&f)
	words := func() string { return ViewOf(f, Now{}, "", start).Words }
	for do, seen := range does {
		f.Effects[0].Does = do
		f.Objects = nil
		require.Equal(t, "Created. "+possible[do]+": Final snapshot, costs money. Not checked", words())
		for change, wins := range changes {
			f.Objects = []resourcev2.RunObject{{Label: "Snapshot s-1", Change: change, Effect: "snap"}}
			want := seen
			if wins != "" {
				want = wins
			}
			costs := ", costs money"
			if want == "Removed" {
				costs = ""
			}
			require.Equal(t, "Created. "+want+": Snapshot s-1"+costs, words(), "%s, %s", do, change)
		}
	}
	f.Effects[0].Does = "creates"
	f.Objects, f.Complete = nil, true
	require.Equal(t, "Created", words(), "the plugin looked for all of them")

	f.Objects = []resourcev2.RunObject{{Label: "Disk d-1", Change: "deleted"}, {Label: "db-0"}}
	require.Equal(t, "Created. Not announced: Disk d-1, removed. Seen before: db-0", words())
	ended(resourcev2.Unknown, resourcev2.EffectUnknown, start)(&f)
	f.Objects = f.Objects[1:]
	require.Equal(t, "Not known if it was created. Seen: db-0", words())
	f.Objects, f.More = make([]resourcev2.RunObject, 7), 10
	require.Contains(t, words(), ". And 12 more")

	f.Objects, f.More, f.Complete = nil, 0, false
	ended(resourcev2.Refused, resourcev2.EffectNone, start)(&f)
	require.Equal(t, "Not created", words(), "nothing was touched, with proof")
	f.Complete = true
	f.Objects = []resourcev2.RunObject{{Label: "db-0"}, {Label: "db-2"}}
	require.Equal(t, "Not created. But this was seen: db-0. db-2", words())
	f.Objects = []resourcev2.RunObject{{Label: "Snapshot s-1", Change: "created", Effect: "snap"}}
	require.Equal(t, "Not created. But part of it was seen: Created: Snapshot s-1, costs money", words())
	require.Equal(t, "some", ViewOf(f, Now{}, "", start).Effect)
	ended(resourcev2.Refused, resourcev2.EffectAll, start)(&f)
	f.Objects, f.Complete = nil, false
	require.Equal(t, "Not created. But it was seen. Can have created: Final snapshot, costs money. Not checked", words())
	ended(resourcev2.Failed, resourcev2.EffectNone, start)(&f)
	require.Equal(t, "Failed. Nothing was created", words())
	ended(resourcev2.Succeeded, resourcev2.EffectNone, start)(&f)
	require.Equal(t, "It was there already. Can have created: Final snapshot, costs money. Not checked", words())
}

// A name and a label are of somebody else: they neither break a line, nor turn it, nor hide a part of it.
func TestWordsSpellWhatIsNotOfTheHost(t *testing.T) {
	const raw, spelled = "a\nb\u202ec\u200b\\", `a\u000ab\u202ec\u200b\\`
	f := run("A", press1, LaneWrite)
	f.Head.Name = raw
	words := func() string { return ViewOf(f, Now{PluginName: raw}, "", start).Words }
	require.Equal(t, "Creating "+spelled+", 0 s", words())
	f.Waits = []string{raw}
	require.Equal(t, "Creating "+spelled+". Waiting: "+spelled, words())
	require.Equal(t, []string{raw}, f.Waits, "the file is not touched")
	f.Paused = resourcev2.PausedUnreadable
	require.Equal(t, "Update "+spelled+" to check this", words())
	ended(resourcev2.Succeeded, resourcev2.EffectAll, start)(&f)
	f.Effects[0].Label = raw
	require.Equal(t, "Created. Can have created: "+spelled+", costs money. Not checked", words())
	for _, o := range []resourcev2.RunObject{{Effect: "snap"}, {Effect: "snap", Change: "deleted"}, {Change: "created"}, {}} {
		o.Label = raw
		f.Objects = []resourcev2.RunObject{o}
		require.Contains(t, words(), ": "+spelled)
		require.NotContains(t, words(), raw)
	}
}

func TestALineNamesItsObject(t *testing.T) {
	f := run("A", press1, LaneWrite)
	view := func() View { return ViewOf(f, Now{}, "", start) }
	require.Equal(t, "db-1", view().Name)
	f.Named = "id-7"
	require.Equal(t, "db-1", view().Name)
	f.Head.Name = ""
	require.Equal(t, "id-7", view().Name)
	require.Equal(t, "Creating, 0 s", view().Words)
	f.Named = ""
	require.Empty(t, view().Name)
	require.NotContains(t, string(encode(t, view())), `"name"`)
	f.Head.Name = "a\nb"
	require.Equal(t, `a\u000ab`, view().Name)
	require.Equal(t, `Creating a\u000ab, 0 s`, view().Words)
	f.Head.Name = strings.Repeat("é", maxText)
	require.Equal(t, f.Head.Name, view().Name)
	f.Head.Name += "é"
	require.Equal(t, strings.Repeat("é", maxText-1)+"…", view().Name)
	require.Equal(t, "Creating "+view().Name+", 0 s", view().Words)
	require.Equal(t, `a\u000ab`, ViewOfNewer(Newer{ID: "x", Name: "a\nb"}).Name)
}

// The sentence of the plugin can be missing: it held a credential, or it was said to an earlier host.
func TestAFailureWithoutASentenceSaysThatOfItsCode(t *testing.T) {
	f := withoutEffects(run("A", press1, LaneWrite))
	f.Code = "INVALID_INPUT"
	words := func(said string) string { return ViewOf(f, Now{}, said, start).Words }
	require.Equal(t, "Creating db-1, 0 s", words(""))
	for end, want := range map[ending]string{
		{resourcev2.Failed, resourcev2.EffectNone}:     "Failed. Nothing was created",
		{resourcev2.Refused, resourcev2.EffectNone}:    "Not created",
		{resourcev2.Unknown, resourcev2.EffectUnknown}: "Not known if it was created",
		{resourcev2.Succeeded, resourcev2.EffectAll}:   "Created",
	} {
		ended(end.outcome, end.effect, start)(&f)
		require.Equal(t, want, words("The size is too large."))
		if end.outcome == resourcev2.Failed || end.outcome == resourcev2.Refused {
			want += ". The server refused this change"
		}
		require.Equal(t, want, words(""))
	}
}

func TestWhatCanBeDone(t *testing.T) {
	here := Now{Up: true, Place: "acct", Authority: "a2"}
	for name, c := range map[string]struct {
		change func(*File)
		now    Now
		want   []string
	}{
		"created":                 {ended("succeeded", "all", start), here, []string{CanOpen}},
		"it was there already":    {ended("succeeded", "none", start), here, []string{CanOpen}},
		"failed, but it is there": {ended("failed", "all", start), here, []string{CanOpen}},
		"failed":                  {ended("failed", "none", start), here, []string{}},
		"refused":                 {ended("refused", "none", start), here, []string{}},
		"created, not connected":  {ended("succeeded", "all", start), Now{}, []string{}},
		"failed, not known what":  {ended("failed", "unknown", start), here, []string{CanCheck}},
		"not known":               {ended("unknown", "unknown", start), here, []string{CanCheck, CanLook, CanCreateAgain}},
		"not known, it is there":  {ended("unknown", "all", start), here, []string{CanOpen, CanCheck, CanLook, CanCreateAgain}},
		"not known, no contact":   {ended("unknown", "unknown", start), Now{}, []string{CanCreateAgain}},
		"not known, elsewhere":    {ended("unknown", "unknown", start), Now{Up: true, Place: "other"}, []string{CanCreateAgain}},
		"not known, no name": {func(f *File) {
			ended("unknown", "unknown", start)(f)
			f.Head.Name = ""
		}, here, []string{CanCheck, CanCreateAgain}},
		"not known, by the older call": {func(f *File) {
			ended("unknown", "unknown", start)(f)
			f.Lane = LaneMutate
		}, here, []string{CanLook, CanCreateAgain}},
		"a side effect is open": {func(f *File) {
			ended("succeeded", "all", start)(f)
			f.Complete = false
		}, here, []string{CanOpen, CanCheck}},
		"still open, and it is there": {func(f *File) { f.Effect = "all" }, here, []string{CanOpen, CanStopChecking}},
	} {
		f := run("A", press1, LaneWrite)
		f.Head.Place, f.Reference, f.Complete = "acct", reference("db-1"), true
		c.change(&f)
		want := c.want
		if !f.Open {
			want = append(want, CanDismiss)
		}
		require.Equal(t, want, ViewOf(f, c.now, "", start).Can, name)
		f.Dismissed = true
		require.NotContains(t, ViewOf(f, c.now, "", start).Can, CanDismiss, name)
	}
	forgotten := run("A", press1, LaneWrite)
	ended("unknown", "unknown", start)(&forgotten)
	forgotten.forget()
	require.NotContains(t, ViewOf(forgotten, here, "", start).Can, CanLook, "nothing proves where it would look")
	f := run("A", press1, LaneWrite)
	f.Head.Place, f.Reference = "acct", reference("db-1")
	f.Reference.Address.Type = "table"
	require.Nil(t, ViewOf(f, here, "", start).Reference, "the authority of today is that of the type of the run")
}

// A page reads what the plugin warned of, also after a restart, and never what repeats the input.
func TestAPageReadsTheWarningsOfItsRun(t *testing.T) {
	input := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"password": {Kind: "string", String: "hunter2"}}}
	f := run("A", press1, LaneWrite)
	f.Warnings = []string{"It is not encrypted.", `The password "hunter2" is weak.`}
	f.StripInput(HeldOf(input, nil, f.Head.Name))
	at := time.UnixMilli(f.Began)
	view := ViewOf(f, Now{}, "", at)
	require.Equal(t, []string{"It is not encrypted."}, view.Warnings)
	view.Warnings[0] = "changed by who got it"
	require.Equal(t, []string{"It is not encrypted."}, f.Warnings)
	f.Warnings = nil
	require.Empty(t, ViewOf(f, Now{}, "", at).Warnings)
	require.Empty(t, ViewOfNewer(Newer{}).Warnings)
}
