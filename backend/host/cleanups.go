package host

// cleanups is what the host closes when Run returns: last added, first run. Each entry is deferred on its own, so a panic
// in one does not skip the rest. An owner adds to it and never defers: a defer would close at the owner's return.
type cleanups []func()

func (c *cleanups) add(closer func()) { *c = append(*c, closer) }

func (c *cleanups) run() {
	for _, closer := range *c {
		defer closer()
	}
}
