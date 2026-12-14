package graphhistorytest

// reopen is the reference that a host that starts opens over what a host that stopped closed. It keeps what a history keeps: the environments and what was recorded
// in them, the action runs, the rules that join keys and the caps of the environments, and a clock that goes on from where the one before it stopped, so that no stamp
// is given twice. It holds nothing that belongs to the process that ended: no frame that was not committed, no listing that was open, no hold and no handler, and the
// level of promptness is the default again, which the host sets when it opens the history. The reference it is called on is closed first, which has committed every frame
// it was given and ended the observation of every population, and it is not used again: what it held now belongs to the one that is returned.
//
// A reference that is broken to keep no rule, or no cap, opens without it.
func (r *Reference) reopen() *Reference {
	r.mu.Lock()
	defer r.mu.Unlock()
	reopened := newReference(r.mutation)
	reopened.now, reopened.last = r.now, r.last
	reopened.graph, reopened.actions = r.graph, r.actions
	if !r.is(mutRulesForgottenOnReopen) {
		reopened.rules, reopened.ruleBy = r.rules, r.ruleBy
	}
	if !r.is(mutCapForgottenOnReopen) {
		reopened.caps = r.caps
	}
	return reopened
}
