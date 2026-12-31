package resource

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// ConnectionState is the full state snapshot for a single connection,
// combining metadata, lifecycle, and source state. Returned by GetAllConnectionStates
// so the frontend can hydrate everything in a single call.
type ConnectionState struct {
	// Connection metadata (name, avatar, labels, etc.)
	Connection types.Connection `json:"connection"`

	// SourceName is the name the connection's source gave it, present only while a person's name is shown in Connection.Name's place (LH8): a
	// window's name field offers it where it is empty, and offers to give it back. It is a window's alone: the other answers, the events
	// and the MCP relay say the person's name and never this one.
	SourceName string `json:"sourceName,omitempty"`

	// Moved says that the connection now reaches another system than the one a person last had it connected to
	// (connection_target.go): it is not started until a person has seen that.
	Moved bool `json:"moved,omitempty"`
	// MoveID names the last move of the connection since the application started, at random: a person's answer to the notice says it
	// (AcceptConnectionTarget), and it stays after the answer, so that a window that did not give it sees that the connection moved.
	MoveID string `json:"moveID,omitempty"`
	// MoveCause says of a move that waits what the host knows of it: "replaced", another system was found behind the same address;
	// "unchecked", what the connection reached before is not known, so that it may be the same. Empty where only its target differs.
	MoveCause string `json:"moveCause,omitempty"`
	// Reaches is the host's word for the system that the connection reaches, for what is said of a move: cluster, account or system.
	Reaches string `json:"reaches"`

	// Registered native-client state, not network health. UNKNOWN is not stopped.
	// A connection whose last start failed reads FAILED here, whatever else the provider reports
	// for it, unless the provider reports it CONNECTED.
	Readiness types.ConnectionStatusCode `json:"readiness"`

	// Unanswered: the plugin did not say the state now (it was silent, or answered an error), and ReadinessError says why. No start
	// failed, the next read may have an answer, and a start that answered connected stands beside it.
	Unanswered bool `json:"unanswered,omitempty"`

	// Held: a person disconnected it, or its plugin keeps stopping (it then reads FAILED), and the host starts it for no one until a window asks with ConnectConnection (connection_life_held.go).
	Held bool `json:"held,omitempty"`

	// ListUnread: the host could not read the list of the plugin's connections. This one is known from before or was started since, and
	// there may be others: one that is not said is not known to be gone. The same for every connection of the plugin.
	ListUnread bool `json:"listUnread,omitempty"`

	// Why the connection is not ready. For a connection whose last start failed it is the error of
	// that start, in the public form every provider error is given to a user (the class's own words,
	// and the provider's sentence only after it was cleaned); for a start that ended without an error
	// and answered a failure status (UNAUTHORIZED, FORBIDDEN, FAILED and the like) it is the error of
	// that status's class alone, none of the status's own text. It is kept until a later start
	// answers without failing, the connection is stopped, or it leaves the plugin's list. Otherwise
	// it is why the provider could not report the registered state.
	ReadinessError *apperror.AppError `json:"readinessError,omitempty"`

	// When the host found the connection not answering (connection_life_health.go). Set only with a ReadinessError that is a loss of health, never for a failed start.
	ReadinessSince *time.Time `json:"readinessSince,omitempty"`

	// Pending: the connection is started, and its last check was not done, or its start runs and waits for a login: `login` where the plugin says that a login is under way, such as one that waits for a person in a browser, else `connecting` (connection_life_health.go).
	Pending string `json:"pending,omitempty"`

	// Per-resource source states (resource key → source state).
	Resources map[string]string `json:"resources"`

	// Observed cache membership, not source totals.
	ResourceCounts map[string]sdkresource.Count `json:"resourceCounts"`

	// Aggregate counts computed server-side.
	TotalResources int `json:"totalResources"`
	SyncedCount    int `json:"syncedCount"`
	ErrorCount     int `json:"errorCount"`

	// ISO 8601 timestamp of the last successful sync, or empty if never synced.
	// String instead of time.Time for Wails serialization compatibility.
	LastSyncTime string `json:"lastSyncTime,omitempty"`
}
