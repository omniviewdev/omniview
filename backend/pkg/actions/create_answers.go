package actions

import (
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/runs"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// Four looks that cannot tell, in at least two minutes, end a run.
	looksThatEnd = 4
	looksEndIn   = 2 * time.Minute
	// looksAfterEnd is how many answered looks follow an end that leaves something open.
	looksAfterEnd = 12

	firstLookIn   = 2 * time.Second
	longestLookIn = time.Minute
	soonestAgain  = time.Second
	latestAgain   = time.Hour
)

// lay lays one answer of the plugin into a run: the whole table of what a look can do. It answers when the plugin wants to be asked again, 0
// where it does not say.
func lay(f *runs.File, answer resourcev2.RunAnswer, now time.Time) time.Duration {
	if f.Outcome == string(resourcev2.Refused) {
		return 0 // Proof ends a run for good.
	}
	keepHandle(f, answer)
	if !f.Open && (answer.Report != nil || answer.Refused != nil) {
		f.Looks++
	}
	switch {
	case answer.Refused != nil:
		if f.Open || f.Outcome == string(resourcev2.Unknown) {
			f.Open, f.Outcome, f.Effect, f.EndedBy = false, string(resourcev2.Refused), refusedEffect(f.Effect), runs.EndedByPlugin
			f.Code, f.Paths, f.Paused, f.Waits = answer.Refused.Code, pathsOf(answer.Refused.Fields), "", nil
			f.Ended, f.Heard = now.UnixMilli(), now.UnixMilli()
		}
	case answer.Report == nil:
		if f.Open {
			f.Paused = pausedWord(answer.Paused)
		}
	case answer.Report.Going != nil:
		return layGoing(f, *answer.Report.Going, now)
	case answer.Report.End != nil:
		layEnd(f, *answer.Report.End, now)
	case answer.Report.Cannot != nil:
		layCannot(f, *answer.Report.Cannot, now)
	}
	return 0
}

func keepHandle(f *runs.File, answer resourcev2.RunAnswer) {
	if answer.Report != nil && len(answer.Report.Handle.Data) > 0 && (f.Handle == nil || f.Open) {
		f.TakeHandle(answer.Report.Handle)
	}
}

// refusedEffect: a refusal proves that nothing was made, but not against what was seen.
func refusedEffect(known string) string {
	if known == string(resourcev2.EffectSome) || known == string(resourcev2.EffectAll) {
		return known
	}
	return string(resourcev2.EffectNone)
}

func pausedWord(word string) string {
	switch word {
	case runs.PausedLooking, runs.PausedRestart, resourcev2.PausedSignIn, resourcev2.PausedNotAllowed, resourcev2.PausedAnotherPlace,
		resourcev2.PausedNotConnected, resourcev2.PausedUnreadable:
		return word
	}
	return resourcev2.PausedNoContact
}

// layGoing: work goes on. It opens a run that nobody could tell the end of, but not one whose plugin said that it is not known.
func layGoing(f *runs.File, going resourcev2.RunStatus, now time.Time) time.Duration {
	if !f.Open {
		if f.Outcome != string(resourcev2.Unknown) || f.EndedBy == runs.EndedByPlugin {
			return 0
		}
		f.Open, f.Outcome, f.EndedBy, f.Code, f.Paths = true, "", "", "", nil // Ended stays: "Found again".
	}
	putFacts(f, factsOf(f).Joined(resourcev2.RunEnd{
		Outcome: resourcev2.Unknown, Effect: going.Effect, Usable: false, Reason: nil, RunFacts: going.RunFacts,
	}))
	f.Paused, f.Waits, f.Looks, f.FirstLook, f.Heard = "", going.Waits, 0, 0, now.UnixMilli()
	if going.AgainMS == 0 {
		return 0
	}
	return min(max(time.Duration(going.AgainMS)*time.Millisecond, soonestAgain), latestAgain)
}

// layEnd joins an end to what is known, by the rule of the SDK: a plugin that was started again has forgotten its first answer.
func layEnd(f *runs.File, end resourcev2.RunEnd, now time.Time) {
	known := factsOf(f)
	joined := known.Joined(end)
	if f.Open || known.Outcome == resourcev2.Unknown && joined.Outcome != resourcev2.Unknown {
		f.Ended, f.EndedBy, f.Looks = now.UnixMilli(), runs.EndedByPlugin, 0
		if end.Reason != nil {
			f.Code, f.Paths = end.Reason.Code, pathsOf(end.Reason.Fields)
		} else {
			f.Code, f.Paths = "", nil
		}
	}
	f.Open, f.Outcome, f.Usable, f.Paused, f.Waits, f.FirstLook, f.Heard = false, string(joined.Outcome), joined.Usable, "", nil, 0, now.UnixMilli()
	putFacts(f, joined)
}

// layCannot counts a look that proves nothing. What it saw is kept, and never told as made by this run.
func layCannot(f *runs.File, cannot resourcev2.CannotReport, now time.Time) {
	known := factsOf(f)
	putFacts(f, known.Joined(resourcev2.RunEnd{
		Outcome: resourcev2.Unknown, Effect: resourcev2.EffectUnknown, Usable: false, Reason: nil,
		RunFacts: resourcev2.RunFacts{Reference: nil, Record: nil, Objects: cannot.Seen, More: 0, Complete: false, Warnings: nil},
	}))
	f.Heard = now.UnixMilli()
	if !f.Open {
		return
	}
	f.Paused = runs.PausedLooking
	if f.FirstLook == 0 {
		f.FirstLook = now.UnixMilli()
	}
	f.Looks = min(f.Looks+1, looksThatEnd) // More of them say no more, and each would be saved.
	if cannot.Final || f.Looks >= looksThatEnd && now.Sub(time.UnixMilli(f.FirstLook)) >= looksEndIn {
		endUnknown(f, runs.EndedByHost, now)
	}
}

// endUnknown ends a run that nobody can tell the end of. An effect that is known stays.
func endUnknown(f *runs.File, by string, now time.Time) {
	outcome, effect := resourcev2.LegalEnd(resourcev2.Unknown, resourcev2.Effect(f.Effect))
	f.Open, f.Outcome, f.Effect, f.EndedBy, f.Ended = false, string(outcome), string(effect), by, now.UnixMilli()
	f.Paused, f.Waits, f.Looks, f.FirstLook = "", nil, 0, 0
}

// factsOf is what is known of a run as an end that a later one can be joined to.
func factsOf(f *runs.File) resourcev2.RunEnd {
	outcome := resourcev2.Outcome(f.Outcome)
	if f.Open {
		outcome = resourcev2.Unknown
	}
	return resourcev2.RunEnd{
		Outcome: outcome, Effect: resourcev2.Effect(f.Effect), Usable: f.Usable, Reason: nil,
		RunFacts: resourcev2.RunFacts{Reference: f.Reference, Record: nil, Objects: f.Objects, More: f.More, Complete: f.Complete, Warnings: f.Warnings},
	}
}

func putFacts(f *runs.File, known resourcev2.RunEnd) {
	f.Effect, f.Reference, f.Objects, f.More, f.Complete, f.Warnings = string(known.Effect), known.Reference, known.Objects, known.More, known.Complete, known.Warnings
}

// looksOn says that the host looks at a run by itself: at one that goes on, and at one whose end leaves something open, but not where a person stopped it.
func looksOn(f runs.File) bool {
	if f.Lane != runs.LaneWrite {
		return false
	}
	if f.Open {
		return true
	}
	if slices.Contains([]string{runs.EndedByPerson, runs.EndedByRemoved}, f.EndedBy) || f.Outcome == string(resourcev2.Refused) || f.Looks >= looksAfterEnd {
		return false
	}
	return f.Outcome == string(resourcev2.Unknown) && f.EndedBy == runs.EndedByHost || f.Effect == string(resourcev2.EffectUnknown) ||
		len(f.Effects) > 0 && !f.Complete
}
