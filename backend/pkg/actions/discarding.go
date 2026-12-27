package actions

// namedQuestions is how many questions of one attempt name what they would discard. The one after them is about everything.
const namedQuestions = 2

// discarding is what one attempt at an end that loses unsaved changes has been told: one close of a window, or one end of the host. These are
// all the rules of a yes:
//   - the end is free to go when every draft that there is now was named in a question of this attempt that was answered yes (or a yes was about
//     everything); their order does not matter, nor do drafts that are gone;
//   - a no ends the attempt, and every yes of it: the value is dropped with the attempt and kept nowhere else;
//   - an attempt asks twice by name at most; the third question is about everything, so that a window that changes what it says is never a loop;
//   - where no window can ask, an end that must happen takes everything at once.
type discarding struct {
	named map[string]bool // The keys of the drafts that were named and answered yes.
	yeses int
	all   bool
}

func (d *discarding) free(drafts []Draft) bool {
	if d.all {
		return true
	}
	for _, draft := range drafts {
		if !d.named[draft.Key] {
			return false
		}
	}
	return true
}

// wholesale says that the next question is about everything.
func (d *discarding) wholesale() bool { return d.yeses >= namedQuestions }

// yes takes the answer to a question that named these drafts, or with wholesale everything.
func (d *discarding) yes(named []Draft, wholesale bool) {
	if wholesale {
		d.all = true
		return
	}
	if len(named) == 0 {
		return
	}
	d.yeses++
	if d.named == nil {
		d.named = make(map[string]bool, len(named))
	}
	for _, draft := range named {
		d.named[draft.Key] = true
	}
}
