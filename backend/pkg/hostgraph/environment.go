package hostgraph

import "github.com/omniviewdev/omniview/backend/pkg/graphhistory"

// The one fingerprint of the host environment. It is the host's own and no plugin's, and says only that this is the host.
const (
	// Scheme is the kind of fact the fingerprint is.
	Scheme = "omniview"
	// Value is the fact.
	Value = "host"
	// Prefix begins the name of every writer, and so the type of every population of the host environment.
	Prefix = "omniview/"
)

// EnvironmentSpec names the host environment to [graphhistory.Sink.EnsureEnvironment]: one fingerprint, strong and exclusive, so that the history gives the same handle in
// every run and never joins it to another environment.
func EnvironmentSpec() graphhistory.EnvironmentSpec {
	return graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: Scheme, Value: Value, Strong: true, Exclusive: true}},
		DisplayName:  "Omniview",
	}
}
