package devcontract

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"
)

type ProcessIdentity struct {
	PID           int    `json:"pid"`
	StartIdentity string `json:"startIdentity"`
	Executable    string `json:"executable"`
	WorkspaceID   string `json:"workspaceID"`
	Generation    string `json:"generation"`
	Role          string `json:"role"`
	Source        string `json:"source,omitempty"`
}
type Endpoints struct {
	Browser *string `json:"browser"`
	Vite    *string `json:"vite"`
	HMR     *string `json:"hmr"`
	MCP     *string `json:"mcp"`
	Control *string `json:"control"`
	Health  *string `json:"health"`
}

// RepositoryResolution describes immutable workspace configuration, never the
// checkout HEAD or the source revision served by a running process.
type RepositoryResolution struct {
	ID            string `json:"id"`
	Path          string `json:"path"`
	ConfiguredRef string `json:"configuredRef"`
	BaseCommit    string `json:"baseCommit"`
}

// UnmarshalJSON accepts the original schema-v1 ref/commit pair in both private
// discovery and authenticated instance.inspect responses. Both writers used
// manifest values. Never mix schemas or infer missing values from the checkout.
// Marshal uses only the current field tags above.
func (r *RepositoryResolution) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if first, err := dec.Token(); err != nil || first != json.Delim('{') {
		return errors.New("expected repository object")
	}
	// Decode keys individually: unmarshalling into a struct or map would
	// silently accept duplicate keys, including escaped spellings.
	const repositoryFields = 4
	fields := make(map[string]string, repositoryFields)
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		name, valid := key.(string)
		if !valid {
			return errors.New("expected repository field name")
		}
		switch name {
		case "id", "path", "ref", "commit", "configuredRef", "baseCommit":
		default:
			return errors.New("unsupported repository field")
		}
		if _, exists := fields[name]; exists {
			return errors.New("duplicate repository field")
		}
		value, err := dec.Token()
		if err != nil {
			return err
		}
		text, ok := value.(string)
		if !ok {
			return errors.New("expected repository string")
		}
		fields[name] = text
	}
	id, hasID := fields["id"]
	path, hasPath := fields["path"]
	ref, hasRef := fields["configuredRef"]
	commit, hasCommit := fields["baseCommit"]
	if !hasRef && !hasCommit {
		ref, hasRef = fields["ref"]
		commit, hasCommit = fields["commit"]
	}
	if len(fields) != repositoryFields || !hasID || !hasPath || !hasRef || !hasCommit {
		return errors.New("incomplete or conflicting repository configuration")
	}
	*r = RepositoryResolution{ID: id, Path: path, ConfiguredRef: ref, BaseCommit: commit}
	return nil
}

type PluginState struct {
	ID               string `json:"id"`
	Version          string `json:"version"`
	Source           string `json:"source"`
	Generation       string `json:"generation"`
	Mode             string `json:"mode"`
	BuildStatus      string `json:"buildStatus"`
	ViteStatus       string `json:"viteStatus"`
	RPCStatus        string `json:"rpcStatus"`
	ControllerStatus string `json:"controllerStatus"`
	OperationID      string `json:"operationID,omitempty"`
	LastError        *Error `json:"lastError,omitempty"`
}

// InstanceDescriptor contains no credentials; the token value is never part of discovery.
type InstanceDescriptor struct {
	SchemaVersion int                    `json:"schemaVersion"`
	WorkspaceID   string                 `json:"workspaceID"`
	InstanceID    string                 `json:"instanceID"`
	Generation    string                 `json:"generation"`
	Kind          string                 `json:"kind"`
	Channel       string                 `json:"channel"`
	DisplayName   string                 `json:"displayName"`
	StateRoot     string                 `json:"stateRoot"`
	Process       ProcessIdentity        `json:"process"`
	Version       string                 `json:"version"`
	Commit        string                 `json:"commit"`
	Repositories  []RepositoryResolution `json:"repositories"`
	Endpoints     Endpoints              `json:"endpoints"`
	Plugins       []PluginState          `json:"plugins"`
	Readiness     string                 `json:"readiness"`
	LastError     *Error                 `json:"lastError,omitempty"`
	StartedAt     time.Time              `json:"startedAt"`
}
type Discovery struct {
	InstanceDescriptor
	TokenFile string `json:"tokenFile"`
}
type BootIdentity struct {
	SchemaVersion int    `json:"schemaVersion"`
	InstanceID    string `json:"instanceID"`
	DisplayName   string `json:"displayName"`
	Generation    string `json:"generation"`
	Kind          string `json:"kind"`
}

func (d InstanceDescriptor) BootIdentity() BootIdentity {
	return BootIdentity{SchemaVersion: d.SchemaVersion, InstanceID: d.InstanceID, DisplayName: d.DisplayName, Generation: d.Generation, Kind: d.Kind}
}
