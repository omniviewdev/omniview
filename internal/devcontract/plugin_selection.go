package devcontract

// PluginSelectionError survives install wrappers. Its text is local diagnostics,
// never the public control message.
type PluginSelectionError struct {
	ID     string
	Reason PluginSelectionReason
}

type PluginSelectionReason int

const (
	PluginNotSelected PluginSelectionReason = iota + 1
	PluginSourceMissing
	PluginSourceMismatch
	PluginInstalledMode
)

func (e *PluginSelectionError) Error() string {
	switch e.Reason {
	case PluginNotSelected:
		return "development plugin " + e.ID + " is not selected by this workspace; workspace edit required before link or start"
	case PluginSourceMissing:
		return "plugin " + e.ID + " has no selected development source; workspace edit/relink required"
	case PluginSourceMismatch:
		return "plugin " + e.ID + " development source differs from workspace selection; workspace edit/relink required"
	case PluginInstalledMode:
		fallthrough
	default:
		return "plugin " + e.ID + " is not linked in development mode"
	}
}
