package hostgraph

// Woken says that a wake is waiting that Run has not taken up yet. A test settles the host with it.
func (h *Host) Woken() bool { return len(h.poke) > 0 }
