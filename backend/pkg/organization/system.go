package organization

import (
	"slices"

	"github.com/omniviewdev/omniview/internal/systemdigest"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// Doubt says that a word for an environment may not be of the system that is behind the connection now.
type Doubt string

const (
	// DoubtReplaced: it was said of another system.
	DoubtReplaced Doubt = "replaced"
	// DoubtUnconfirmed: nothing says that the system is the one that was there, or that it is another one.
	DoubtUnconfirmed Doubt = "unconfirmed"
)

// saidWord is a word for an environment that a plugin keeps itself, and the revision at which the host saw it first. The host keeps the digest of the word alone.
type saidWord struct {
	Word    systemdigest.Digest `json:"word"`
	Rev     uint64              `json:"rev"`
	Unknown Unknown             `json:",embed"`
}

// doubtSince compares the system that is behind the address now with the one that was there at a revision, or that came first after it.
//
// Ids of a kind that one system alone has settle it, whatever else changed. Without them the sightings are followed one by one: each that has a target or a key in common with those before
// it is of the same place. What has something in common with the first one is that system, what only has it with a later one is not confirmed. What has nothing in common with any of them and
// states another target is another one if both say what vouches for them, and is not confirmed else.
func (a Address) doubtSince(revision uint64) Doubt {
	at := a.present()
	was := slices.IndexFunc(a.Seen, func(s Sighting) bool { return s.Last == 0 || s.Last > revision })
	if at < 0 || was < 0 || was >= at {
		return ""
	}
	first, now := &a.Seen[was], &a.Seen[at]
	own, place := map[item]bool{}, map[item]bool{} // of the first system, and of all that is of the same place
	ids := slices.Clone(first.Exclusive)
	add := func(s *Sighting, to map[item]bool) { s.items(func(i item) { to[i] = true }) }
	add(first, own)
	add(first, place)
	for i := was + 1; i <= at; i++ {
		s := &a.Seen[i]
		same, known := sameIDs(ids, s.Exclusive)
		switch {
		case known && !same:
			if i == at {
				return DoubtReplaced
			}
		case known || s.hasOne(own):
			ids = sortedKeys(slices.Concat(ids, s.Exclusive))
			if i == at {
				return ""
			}
			add(s, place)
		case s.hasOne(place):
			if i == at {
				return DoubtUnconfirmed
			}
			add(s, place)
		}
	}
	if first.Form != now.Form || first.Target.IsZero() || now.Target.IsZero() || first.Target == now.Target {
		return ""
	}
	if bothVouched(first.Keys, now.Keys) {
		return DoubtReplaced
	}
	return DoubtUnconfirmed
}

// wayChanged says that the connection has another target, or without one other keys, or is hidden or reached another way, than at a revision or
// when it was seen first after it. Behind an override it also says so when the ids that were read then are gone: another login is in its place.
func (a Address) wayChanged(revision uint64) bool {
	at := a.present()
	was := slices.IndexFunc(a.Seen, func(s Sighting) bool { return s.Last == 0 || s.Last > revision })
	if at < 0 || was < 0 {
		return false
	}
	first, now := &a.Seen[was], &a.Seen[at]
	return first.Target != now.Target || first.Hidden != now.Hidden || first.Way != now.Way ||
		first.Target.IsZero() && !slices.Equal(first.Keys, now.Keys) || first.Hidden && !holds(now.Exclusive, first.Exclusive)
}

// sameIDs says whether two systems have the same ids, and whether that is known: only ids of one kind are compared.
func sameIDs(a, b []KeyDigest) (bool, bool) {
	known := false
	for _, one := range a {
		for _, other := range b {
			if one.Kind == other.Kind {
				if one.Digest != other.Digest {
					return false, true
				}
				known = true
			}
		}
	}
	return known, known
}

// bothVouched says that both have a key of one kind that is more than an address.
func bothVouched(a, b []KeyDigest) bool {
	return slices.ContainsFunc(a, func(one KeyDigest) bool {
		return one.Kind != link.KindHTTPOrigin && slices.ContainsFunc(b, func(other KeyDigest) bool { return other.Kind == one.Kind })
	})
}

// saying notes the words that a plugin keeps of its connections, by connection. A word that is still the same keeps the revision at which it was seen first.
func (e *notes) saying(plugin string, words map[string]WordID) {
	for key, address := range e.next.Addresses {
		if key.Plugin != plugin {
			continue
		}
		word, said := words[key.Connection]
		switch {
		case !said && address.Word.Rev == 0, said && address.Word.Rev != 0 && address.Word.Word == systemdigest.Of(string(word)):
			continue
		case !said:
			address.Word = saidWord{} //nolint:exhaustruct // Nothing is said.
		default:
			address.Word = saidWord{Word: systemdigest.Of(string(word)), Rev: e.revision, Unknown: nil}
		}
		e.addresses()[key] = address
	}
}

// noteWords keeps since when a plugin says the word of each connection. What it could not read is no word that is gone. The caller holds mu.
func (s *Service) noteWords(plugin string) {
	kept, itself := s.around.Load().laid[plugin]
	unread := slices.ContainsFunc(kept.report, func(one Kind) bool { return one.Name == KindCards && one.Refused != "" })
	if !itself || unread || s.closed || s.readOnly() {
		return
	}
	words := map[string]WordID{}
	for connection, marks := range kept.Marks {
		if marks.Environment.Set {
			words[connection] = marks.Environment.Value
		}
	}
	s.note(plugin, func(e *notes) { e.saying(plugin, words) })
}
