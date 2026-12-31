package runs

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// This file is the one table of what a person reads of a create. No page and no plugin words an outcome.

const (
	WordsNewer      = "Made by a newer Omniview"
	WordsUnreadable = "A write that Omniview cannot read"
	// WordsSameName is what "Look for it" says of an object that it finds by its name. It is no proof of the run.
	WordsSameName = "An object of this name is there"

	wordsUnsaved = "Omniview could not save this"
	wordsFound   = "Found again"

	// maxNamed is how many objects or waits a line names. The others are counted.
	maxNamed = 5
)

type ending struct {
	outcome resourcev2.Outcome
	effect  resourcev2.Effect
}

func endWords() map[ending]string {
	return map[ending]string{
		{resourcev2.Refused, resourcev2.EffectNone}:    "Not created",
		{resourcev2.Refused, resourcev2.EffectSome}:    "Not created. But part of it was seen",
		{resourcev2.Refused, resourcev2.EffectAll}:     "Not created. But it was seen",
		{resourcev2.Succeeded, resourcev2.EffectAll}:   wordCreated,
		{resourcev2.Succeeded, resourcev2.EffectNone}:  "It was there already",
		{resourcev2.Failed, resourcev2.EffectNone}:     "Failed. Nothing was created",
		{resourcev2.Failed, resourcev2.EffectSome}:     "Failed. Part of it was created",
		{resourcev2.Failed, resourcev2.EffectAll}:      "Failed, but it was created",
		{resourcev2.Failed, resourcev2.EffectUnknown}:  "Failed. Not known what was created",
		{resourcev2.Unknown, resourcev2.EffectUnknown}: "Not known if it was created",
		{resourcev2.Unknown, resourcev2.EffectSome}:    "Part of it was created. Final state not known",
		{resourcev2.Unknown, resourcev2.EffectAll}:     "Created. Final state not known",
	}
}

// leftWords stand after why nobody follows an unknown run any more.
func leftWords(effect resourcev2.Effect) string {
	switch effect {
	case resourcev2.EffectAll:
		return "It was created"
	case resourcev2.EffectSome:
		return "Part of it was created"
	case resourcev2.EffectNone, resourcev2.EffectUnknown: // An unknown end never says "none".
	}
	return "It may have been created"
}

// pauseWords have the name of the plugin or the time of the last contact in place of %s.
func pauseWords() map[string]string {
	return map[string]string{
		PausedRestart:                 "Checking if it was created",
		PausedLooking:                 "Checking if it was created",
		resourcev2.PausedSignIn:       "Sign in to see how it stands",
		resourcev2.PausedNotAllowed:   "No permission to check. It may still be running",
		resourcev2.PausedAnotherPlace: "The connection now reaches another account. Not checked",
		resourcev2.PausedNotConnected: "Not connected. It may still be running",
		resourcev2.PausedUnreadable:   "Update %s to check this",
		resourcev2.PausedNoContact:    "No contact since %s. It may still be running",
	}
}

// changeWords say what became of an object that was seen.
func changeWords() map[string]string {
	return map[string]string{"created": wordCreated, "updated": "Changed", "deleted": wordRemoved, "kept": "Kept"}
}

const (
	wordCreated = "Created"
	wordRemoved = "Removed"
)

type effectWord struct{ seen, possible string }

func effectWords() map[string]effectWord {
	return map[string]effectWord{
		"creates": {wordCreated, "Can have created"},
		"changes": {"Changed", "Can have changed"},
		"keeps":   {"Kept", "Can have kept"},
		"removes": {wordRemoved, "Can have removed"},
	}
}

// words are what a person reads. unsaid: no sentence of the plugin stands below them.
func (f File) words(plugin string, unsaid bool, at time.Time) string {
	var parts []string
	if f.Open {
		parts = append(parts, f.openWords(cmp.Or(plugin, f.Plugin), at))
	} else {
		parts = f.endedWords()
		if outcome, _ := f.end(); unsaid && f.Code != "" && (outcome == resourcev2.Failed || outcome == resourcev2.Refused) {
			parts = append(parts, strings.TrimSuffix(apperror.WriteSentence(resourcev2.VerbCreate, f.Code), "."))
		}
	}
	if f.unsaved {
		parts = append(parts, wordsUnsaved)
	}
	return strings.Join(parts, ". ")
}

// endedWords are the end and what else was touched. A refusal names in one sentence what was seen all the same.
func (f File) endedWords() []string {
	end, side := f.endWords(), f.sideWords()
	if f.Outcome == string(resourcev2.Refused) && len(f.Objects) > 0 {
		if f.seenEffect() == resourcev2.EffectNone {
			end += ". But this was seen"
		}
		end, side = end+": "+side[0], side[1:]
	}
	return append([]string{end}, side...)
}

func (f File) endWords() string {
	outcome, effect := f.end()
	if outcome == resourcev2.Unknown {
		switch {
		case f.EndedBy == EndedByPerson:
			return "You stopped checking. " + leftWords(effect)
		case f.EndedBy == EndedByRemoved:
			return "Its connection was removed. " + leftWords(effect)
		case f.EndedBy == EndedByHost && f.Code == CodeClosed:
			return "Omniview was closed. " + leftWords(effect)
		}
	}
	words := endWords()[ending{outcome, effect}]
	if outcome == resourcev2.Succeeded && effect == resourcev2.EffectAll && f.Usable {
		words += ", ready"
	}
	return words
}

func (f File) openWords(plugin string, at time.Time) string {
	switch words, ok := pauseWords()[f.Paused]; {
	case f.Paused == "":
	case f.Paused == resourcev2.PausedUnreadable:
		return fmt.Sprintf(words, apperror.SpelledDisplayText(plugin))
	case !ok || f.Paused == resourcev2.PausedNoContact:
		return fmt.Sprintf(pauseWords()[resourcev2.PausedNoContact], clock(max(f.Heard, f.Began), at))
	default:
		return words
	}
	creating := strings.TrimSpace("Creating " + nameText(f.Head.Name))
	if f.Ended != 0 {
		creating = wordsFound + ". " + creating
	}
	if len(f.Waits) == 0 {
		return creating + ", " + since(at.Sub(time.UnixMilli(f.Began)))
	}
	named := slices.Clone(f.Waits[:min(len(f.Waits), maxNamed)])
	for i, wait := range named {
		named[i] = apperror.SpelledDisplayText(wait)
	}
	waits := strings.Join(named, ", ")
	if others := len(f.Waits) - maxNamed; others > 0 {
		waits += fmt.Sprintf(" and %d more", others)
	}
	return creating + ". Waiting: " + waits
}

// nameText is a name as a line shows it: spelled, and cut where it is longer than a text of a plugin may be.
func nameText(name string) string {
	spelled := []rune(apperror.SpelledDisplayText(name))
	if len(spelled) <= maxText {
		return string(spelled)
	}
	return string(spelled[:maxText-1]) + "…"
}

// sideWords tell what else was touched, and what can have been.
func (f File) sideWords() []string {
	outcome, effect := f.end()
	if outcome == resourcev2.Refused && effect == resourcev2.EffectNone && len(f.Objects) == 0 {
		return nil
	}
	var parts []string
	settled := map[string]bool{}
	for i, o := range declaredFirst(f.Objects) {
		settled[o.Effect] = true
		if i < maxNamed {
			parts = append(parts, f.objectWords(o, outcome))
		}
	}
	if others := uint64(max(len(f.Objects)-maxNamed, 0)) + uint64(f.More) + uint64(f.Cut); others > 0 {
		more := "And %d more"
		if f.Cut > 0 { // Nobody knows which were cut, so a new object can be taken for one of them.
			more = "And at least %d more"
		}
		parts = append(parts, fmt.Sprintf(more, others))
	}
	if f.Complete || outcome == resourcev2.Failed && effect == resourcev2.EffectNone {
		return parts
	}
	for _, e := range f.Effects {
		if !settled[e.ID] {
			parts = append(parts, effectWords()[e.Does].possible+": "+apperror.SpelledDisplayText(e.Label)+costs(e)+". Not checked")
		}
	}
	return parts
}

func (f File) objectWords(o resourcev2.RunObject, outcome resourcev2.Outcome) string {
	effect, declared := f.declared(o.Effect)
	change, label := changeWords()[o.Change], apperror.SpelledDisplayText(o.Label)
	switch {
	case declared:
		word := cmp.Or(change, effectWords()[effect.Does].seen)
		if word == wordRemoved {
			return word + ": " + label
		}
		return word + ": " + label + costs(effect)
	case change != "":
		return "Not announced: " + label + ", " + strings.ToLower(change)
	case outcome == resourcev2.Refused:
		return label
	case outcome == resourcev2.Unknown:
		return "Seen: " + label // It can be the object, or one of the same name.
	}
	return "Seen before: " + label
}

func costs(e resourcev2.SideEffect) string {
	if e.Costs == resourcev2.Yes {
		return ", costs money"
	}
	return ""
}

// since is a time that went by, in one or two units.
func since(d time.Duration) string {
	const day = 24 * time.Hour
	switch d = max(d, 0); {
	case d < time.Minute:
		return fmt.Sprintf("%d s", d/time.Second)
	case d < time.Hour:
		return fmt.Sprintf("%d min", d/time.Minute)
	case d < day:
		return fmt.Sprintf("%d h %d min", d/time.Hour, d%time.Hour/time.Minute)
	}
	return fmt.Sprintf("%d d", d/day)
}

// clock is the time of a day, with the day where it is not that of at.
func clock(ms int64, at time.Time) string {
	then := time.UnixMilli(ms).In(at.Location())
	if then.Format(time.DateOnly) == at.Format(time.DateOnly) {
		return then.Format("15:04")
	}
	return then.Format("2 Jan 15:04")
}
