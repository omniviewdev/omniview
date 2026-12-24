package agentcontext

import resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

// What a [View] asks of the host. Every method answers from memory: none starts a connection, asks a plugin or waits for
// one.

// Connections is what the host holds of its plugins and of their connections.
type Connections interface {
	// PluginName is the name of the plugin, and whether the host knows the plugin.
	PluginName(plugin string) (string, bool)
	// Name is the name of a connection of the plugin's own, and whether the plugin owns a connection of that id. A
	// connection that the plugin borrows is not its own.
	Name(plugin, connection string) (string, bool)
	// Owners are the plugins that own a connection of that id, also those that are switched off or not running: an owner
	// that is left out lets the others decide alone, so a plugin that has not listed its connections yet is among them.
	Owners(connection string) []string
}

// Types is the declarations that the host holds of the types of a connection.
type Types interface {
	// HeldType is the declaration of the type in the catalog that the host holds for the connection, and whether it holds
	// one. It says what is declared and not whether an agent may read the values ([Gate.Withholds]).
	HeldType(plugin, connection, typ string) (resourcev2.ResourceType, bool)
}

// Workspace is one window that shows pages.
type Workspace struct {
	// Name is the name that the host gave the window.
	Name string
	// Visible is false for a window that is hidden or minimised.
	Visible bool
}

// Windows is the windows that show pages: no settings, panel or report window.
type Windows interface {
	// Workspaces are the windows, the one that was focused last first.
	Workspaces() []Workspace
}
