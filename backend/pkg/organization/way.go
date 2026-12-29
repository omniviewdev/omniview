package organization

import "github.com/omniviewdev/omniview/internal/systemdigest"

// This file is all that sets or reads Sighting.Way, the one thing of an override that is stored. Without it a hidden sighting is the same one only for as
// long as the host runs, and each start adds two.

// hiddenBy is the sighting of a connection whose system a profile of a person hides.
func hiddenBy(listed *Listed) Sighting {
	return Sighting{Form: systemdigest.Form, Hidden: true, Way: listed.Override} //nolint:exhaustruct // Nothing else is known.
}

// sameWay says that two sightings are hidden by the same profile.
func (s Sighting) sameWay(other Sighting) bool {
	return s.Hidden && other.Hidden && s.Form == other.Form && s.Way == other.Way
}
