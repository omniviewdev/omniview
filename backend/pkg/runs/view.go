package runs

import (
	"cmp"
	"slices"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The words of View.Can.
const (
	CanOpen         = "open"
	CanSignIn       = "signIn"
	CanConnect      = "connect"
	CanCheck        = "check"
	CanLook         = "look"
	CanStopChecking = "stopChecking"
	CanCreateAgain  = "createAgain"
	CanDismiss      = "dismiss"
)

// View is what a page gets of a run.
type View struct {
	ID string `json:"id"`
	// Name is what the object is called, or the ID that it got.
	Name    string `json:"name,omitempty"`
	Open    bool   `json:"open"`
	Outcome string `json:"outcome,omitempty"`
	Effect  string `json:"effect"`
	Words   string `json:"words"`
	Said    string `json:"said,omitempty"`
	// Warnings are what the plugin warned of, without what repeats the input.
	Warnings  []string                      `json:"warnings,omitempty"`
	Reference *resourcev2.ResourceReference `json:"reference,omitempty"`
	Can       []string                      `json:"can"`
}

// ViewOf makes the view of a run. said is the sentence of the plugin, from the memory of the host, for the page whose
// person sent the input. Where there is none to show, the words say the host's own sentence for the code of a failure.
func ViewOf(f File, now Now, said string, at time.Time) View {
	outcome, effect := f.end()
	v := View{
		ID: f.RunID, Name: f.Called(), Open: f.Open, Outcome: "", Effect: string(effect), Words: f.words(now.PluginName, said == "", at), Said: said,
		Warnings: slices.Clone(f.Warnings), Reference: f.reference(now), Can: nil,
	}
	if !f.Open {
		v.Outcome = string(outcome)
	}
	v.Can = f.can(now, v.Reference != nil)
	return v
}

// ViewOfNewer is the view of a run that a newer Omniview made. Nothing can be done with it here, but for the warning of one
// whose name cannot be read: it is in each question of its type.
func ViewOfNewer(n Newer) View {
	id, can := cmp.Or(n.RunID, n.ID), []string{}
	if n.Warns && n.Name == "" {
		id, can = n.ID, []string{CanDismiss}
	}
	return View{
		ID: id, Name: nameText(n.Name), Open: false, Outcome: "", Effect: string(resourcev2.EffectUnknown), Words: WordsNewer, Said: "",
		Warnings: nil, Reference: nil, Can: can,
	}
}

// ViewOfUnread is the view of a file that warns. It names no type, so it is shown for each type of its plugin.
func ViewOfUnread(u Unread) View {
	words := WordsUnreadable
	if u.Newer {
		words = WordsNewer
	}
	return View{
		ID: u.ID, Name: "", Open: false, Outcome: "", Effect: string(resourcev2.EffectUnknown), Words: words, Said: "",
		Warnings: nil, Reference: nil, Can: []string{CanDismiss},
	}
}

// Called is what the object is called as a line shows it: as the person named it, or else as the server did. It is empty while nobody knows.
func (f File) Called() string { return nameText(cmp.Or(f.Head.Name, f.Named)) }

// end reads the two words of a run, also of a pair that makes no sense.
func (f File) end() (resourcev2.Outcome, resourcev2.Effect) {
	if !f.Open && f.Outcome == string(resourcev2.Refused) {
		return resourcev2.Refused, f.seenEffect()
	}
	return resourcev2.LegalEnd(resourcev2.Outcome(f.Outcome), resourcev2.Effect(f.Effect))
}

// seenEffect is what was known of a run before its refusal. A refusal is proof of the plugin, and hides nothing that was seen.
func (f File) seenEffect() resourcev2.Effect {
	switch effect := resourcev2.Effect(f.Effect); {
	case effect == resourcev2.EffectAll || effect == resourcev2.EffectSome:
		return effect
	case slices.ContainsFunc(f.Objects, func(o resourcev2.RunObject) bool { return o.Change != "" && o.Change != "kept" }):
		return resourcev2.EffectSome
	}
	return resourcev2.EffectNone
}

// reference is that of the run with the authority of today, only where the connection proves to reach the same account.
func (f File) reference(now Now) *resourcev2.ResourceReference {
	if f.Reference == nil || now.Authority == "" || f.Reference.Address.Type != f.Head.Target.Type || Same(f, now) != SameAccount {
		return nil
	}
	r := cloneReference(f.Reference)
	r.Address.Authority = now.Authority
	return r
}

func (f File) can(now Now, referenced bool) []string {
	outcome, effect := f.end()
	can := []string{}
	add := func(word string, when bool) {
		if when {
			can = append(can, word)
		}
	}
	reachable := now.Up && !now.Moving && Same(f, now) != Another
	unknown := !f.Open && outcome == resourcev2.Unknown
	unfinished := outcome != resourcev2.Refused &&
		(unknown || effect == resourcev2.EffectUnknown || len(f.Effects) > 0 && !f.Complete)
	add(CanOpen, referenced && (effect == resourcev2.EffectAll || outcome == resourcev2.Succeeded))
	add(CanSignIn, f.Open && f.Paused == resourcev2.PausedSignIn)
	add(CanConnect, f.Open && f.Paused == resourcev2.PausedNotConnected)
	add(CanCheck, !f.Open && f.Lane == LaneWrite && unfinished && reachable)
	add(CanLook, unknown && reachable && !f.Forgotten() && (f.Head.Name != "" || len(f.Objects) > 0))
	add(CanStopChecking, f.Open && f.Lane == LaneWrite)
	add(CanCreateAgain, unknown)
	add(CanDismiss, !f.Open && !f.Dismissed)
	return can
}
