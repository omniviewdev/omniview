package resource

import "github.com/omniviewdev/plugin-sdk/pkg/link"

// hostKind is what the host holds of a core kind of link key, beside what the SDK's table says of it.
type hostKind struct {
	// personSignsIn says that a value of the kind is a sign-in that a person does, and may be named to them. A role, an
	// account or an address is none: one is used by many sign-ins, and can carry what no answer may.
	personSignsIn bool
}

//nolint:gochecknoglobals // Immutable.
var hostKinds = map[string]hostKind{link.KindAWSProfile: {personSignsIn: true}}

// PersonSignsIn says that a value of the kind is a sign-in that a person does.
func PersonSignsIn(kind string) bool { return hostKinds[kind].personSignsIn }
