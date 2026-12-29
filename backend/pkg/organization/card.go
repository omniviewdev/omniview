package organization

// ofSystem is whether a step says something of the system behind a connection, and not of its place here.
func (s *Step) ofSystem() bool {
	if s.Do == Set || s.Do == Clear {
		return s.Group == "" && (s.Field == fieldOwner || s.Field == fieldNote || s.Field == fieldEnvironment || s.Field == fieldCriticality)
	}
	return s.Do == AddTag || s.Do == DropTag || s.Do == PutLink || s.Do == DropLink
}

// ofEarlier are the steps that say something of a system, where another one may be there since the caller read.
func (d *document) ofEarlier(seen uint64, steps []Step) []Conflict {
	var out []Conflict
	for i := range steps {
		s := &steps[i]
		if !s.ofSystem() {
			continue
		}
		key := d.Things[s.Thing].address()
		if s.At != nil {
			key = *s.At
		}
		address := d.Addresses[key]
		doubt := address.doubtSince(seen)
		if doubt == "" && address.wayChanged(seen) {
			doubt = DoubtUnconfirmed
		}
		if doubt != "" {
			out = append(out, Conflict{Step: i, Doubt: doubt, Revision: d.Revision}) //nolint:exhaustruct // No value of a field is in its way.
		}
	}
	return out
}
