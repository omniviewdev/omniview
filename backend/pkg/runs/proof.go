package runs

// Now is what the live connection of a run says, and never the last target of a list.
type Now struct {
	Up     bool
	Moving bool // It noticed another target, and nobody has answered.
	Place  string
	Hint   string // A digest, as File.Hint.
	System string // A digest, as File.System.
	// Moved is the ID of the last answered move, or MovedUnsaved.
	Moved string
	// Authority is that of the type of the run, today.
	Authority string
	// PluginName is what a person calls the plugin.
	PluginName string
}

// MovedUnsaved is Now.Moved while the answer of a move could not be saved.
const MovedUnsaved = "unsaved"

// movedForgotten is File.Moved of a run whose plugin was removed. The answers of its moves went with the plugin, so nothing
// proves the account any more, also after the plugin is there again.
const movedForgotten = "forgotten"

// Forgotten says that the plugin of the run was removed since. Nothing proves its account any more.
func (f File) Forgotten() bool { return f.Moved == movedForgotten }

// Proof says if a connection reaches the account of a run.
type Proof int

const (
	NotProven Proof = iota
	SameAccount
	Another
)

// Same compares the account of a run with that of today. The first row that applies decides. Another account needs proof:
// what one side does not know proves nothing. Two empty values are never equal, but for the moves, since most connections
// never moved.
func Same(f File, now Now) Proof {
	if !now.Up || now.Moving {
		return NotProven
	}
	proof := same(f, now)
	if proof == SameAccount && f.Forgotten() {
		return NotProven
	}
	return proof
}

// Lost says that something was known of the account of a run when it began, and that today does not prove it to be the same one: it is not said any more, or
// it is said otherwise, which proves nothing of its own. What is found on the connection may then not be told of the run. Where nothing was ever known, nothing
// is lost.
func Lost(f File, now Now) bool {
	known := f.Head.Place != "" || f.Hint != "" || f.System != "" || !unmoved(f, now)
	return known && Same(f, now) != SameAccount
}

// unmoved says that no move of the connection was answered since the run began. One that could not be saved, or that a damaged file or a removed plugin took,
// proves nothing.
func unmoved(f File, now Now) bool { return now.Moved != MovedUnsaved && f.Moved == now.Moved }

func same(f File, now Now) Proof {
	switch {
	case f.Head.Place != "" || now.Place != "":
		return compare(f.Head.Place, now.Place)
	case f.Hint != "" || now.Hint != "":
		proof := compare(f.Hint, now.Hint)
		if proof == SameAccount && !unmoved(f, now) { // A restored backup keeps its identity.
			return NotProven
		}
		return proof
	case f.System != "" || now.System != "":
		if f.System == now.System && unmoved(f, now) {
			return SameAccount
		}
	case f.Head.Target.Authority != "" && f.Head.Target.Authority == now.Authority && unmoved(f, now):
		return SameAccount
	}
	return NotProven
}

func compare(then, today string) Proof {
	switch {
	case then == "" || today == "":
		return NotProven
	case then == today:
		return SameAccount
	}
	return Another
}
