package invocation

// grantLabelLength is how many bytes of a grant's id a record shows as the label of a run that the grant started, as it shows the first
// eight characters of an agent session. The id of a grant is at least that long.
const grantLabelLength = 8

// GrantHandle is the host's own name for one standing grant: its id, and the one connection it is for. Nothing outside the host holds one,
// and a plugin or a window cannot make one: its fields are not exported and [NewGrantHandle] is native host code, as every constructor of
// this package is. The principal of an automation holds the handle by pointer, so a [Principal] stays comparable, and a caller that holds
// the principal can read the grant's facts and cannot change them.
type GrantHandle struct {
	id         string
	plugin     string
	connection string
}

// NewGrantHandle names the grant with the given id, which is for the connection of plugin. It panics for an id shorter than eight bytes,
// the label that records show of a run the grant started, and for a plugin or a connection that is empty: a grant is for one connection.
func NewGrantHandle(id, plugin, connection string) *GrantHandle {
	if len(id) < grantLabelLength || plugin == "" || connection == "" {
		panic("invalid host invocation grant")
	}
	return &GrantHandle{id: id, plugin: plugin, connection: connection}
}

// ForAutomation issues the principal of the runs that one standing grant starts. Each scope is a principal of its own, as each scope of
// an agent session is, and every one of them holds the grant. It panics for a nil handle, so an automation is never a principal of no
// grant.
func ForAutomation(grant *GrantHandle) *Scope {
	if grant == nil {
		panic("invalid host invocation grant")
	}
	scope := issue(KindAutomation)
	scope.principal.grant = grant
	return scope
}

// Grant is the id, the plugin and the connection of the grant of an automation principal, in that order, and three empty strings for every
// other kind.
func (p Principal) Grant() (string, string, string) {
	if p.grant == nil {
		return "", "", ""
	}
	return p.grant.id, p.grant.plugin, p.grant.connection
}
