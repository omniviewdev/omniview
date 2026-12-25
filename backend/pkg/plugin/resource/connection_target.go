package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"os"
	"sync"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A connection may say what it reaches (types.Connection.Target), opaque text that the host only compares. The same id with
// another target reaches another system than the one a person had it connected to. The client that runs is then ended, and
// none is started again, by itself or when asked, until a person has answered the notice of that move (AcceptConnectionTarget). No disconnect
// is that answer: it may have been asked for before the person was told. An empty target says nothing, on either side.

const (
	// connectionTargetsStoreName is the file of a plugin's store that holds what its connections reached when a person last
	// had them connected, so that a change made while the application was closed is seen too.
	connectionTargetsStoreName = "connection-targets-v1"
	maxConnectionTargetsBytes  = 1 << 20
)

type connectionTargets struct {
	mu sync.Mutex
	// listed is what each connection last said it reaches, native what the plugin last read of it itself, accepted what a
	// person last had it connected to: by plugin and connection. accepted is read from a plugin's store when first asked for.
	listed, native, accepted map[string]map[string]string
	// damaged names the plugins whose file of accepted targets could not be read: where a person had their connections is not known.
	damaged map[string]bool
	// moves is the move that each moved connection's notice names, by plugin and connection.
	moves map[[2]string]connectionMove
	// ends ends what the host itself runs on a connection that moved (OnConnectionMoved).
	ends func(pluginID, connectionID string)
}

// OnConnectionMoved has what the host itself runs on a connection, which no plugin can know to end, ended when the connection reaches another
// system: port forwards. It is called at every listing while the connection waits for a person, from a goroutine of its own.
func (c *controller) OnConnectionMoved(end func(pluginID, connectionID string)) {
	c.targets.mu.Lock()
	c.targets.ends = end
	c.targets.mu.Unlock()
}

func connectionMoved() error {
	return resourcev2.NewError("CONFLICT", "This connection now points at another cluster.")
}

// targetsOf is the targets that connections say, each as its digest: a target is treated as an address is, and the host
// only compares it.
func targetsOf(connections []types.Connection) map[string]string {
	out := make(map[string]string, len(connections))
	for i := range connections {
		if target := connections[i].Target; target != "" {
			sum := sha256.Sum256([]byte(target))
			out[connections[i].ID] = hex.EncodeToString(sum[:16])
		}
	}
	return out
}

// noteTargets takes what the connections of a listing reach: what the list says, and where it says nothing, as of a profile
// that changes a connection's client configuration, what the plugin reads itself (native). A publication may carry what the
// plugin read earlier, so only a change of it is news. What neither says leaves what was said.
func (c *controller) noteTargets(pluginID string, native, listed []types.Connection) {
	now, read := targetsOf(listed), targetsOf(native)
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	known := noted(&c.targets.listed, pluginID)
	before := noted(&c.targets.native, pluginID)
	for id, target := range read {
		if before[id] != target {
			known[id], before[id] = target, target
		}
	}
	maps.Copy(known, now)
}

func noted(of *map[string]map[string]string, pluginID string) map[string]string {
	if *of == nil {
		*of = map[string]map[string]string{}
	}
	if (*of)[pluginID] == nil {
		(*of)[pluginID] = map[string]string{}
	}
	return (*of)[pluginID]
}

// acceptedLocked is what the connections of a plugin reached when a person last had them connected. The caller holds
// targets.mu.
func (c *controller) acceptedLocked(pluginID string) map[string]string {
	if accepted, read := c.targets.accepted[pluginID]; read {
		return accepted
	}
	accepted := map[string]string{}
	err := c.readAcceptedTargets(pluginID, &accepted)
	if c.targets.damaged == nil {
		c.targets.damaged = map[string]bool{}
	}
	c.targets.damaged[pluginID] = err != nil
	if err != nil {
		accepted = map[string]string{}
		c.logger.Warnw(context.Background(), "what the connections reached could not be read",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
	if c.targets.accepted == nil {
		c.targets.accepted = map[string]map[string]string{}
	}
	c.targets.accepted[pluginID] = accepted
	return accepted
}

func (c *controller) readAcceptedTargets(pluginID string, into *map[string]string) error {
	root, err := c.pluginStoreFn(pluginID)
	if err != nil {
		return err
	}
	file, err := root.OpenFile(connectionTargetsStoreName, os.O_RDONLY, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxConnectionTargetsBytes))
	h3Close(file, "connection_targets_store_close")
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

// targetMoved says that a connection reaches another system than the one a person last had it connected to.
func (c *controller) targetMoved(pluginID, connectionID string) bool {
	return c.moveID(pluginID, connectionID) != ""
}

// mayStart is the one question of whether a connection may be started, whoever asks: a page, the start on discovery, an agent or the host.
func (c *controller) mayStart(pluginID, connectionID string) error {
	// A connection that moved says so also where a person disconnected it: its notice is what they are to answer.
	if c.targetMoved(pluginID, connectionID) {
		return connectionMoved()
	}
	if c.connectionHeld(pluginID, connectionID) {
		return resourcev2.NewError("CONNECTION_ERROR", "The connection is disconnected.")
	}
	return nil
}

// connectionMove is a move to a target, under the id that its notice says.
type connectionMove struct{ target, id string }

// unknownTarget stands for where a connection was, after the file that said it could not be read: it is no digest of a target.
const unknownTarget = "?"

// AcceptConnectionTarget is a person's answer to the notice of a moved connection: it accepts the move that the notice named, and no later one.
func (c *controller) AcceptConnectionTarget(ctx context.Context, pluginID, connectionID, moveID string) error {
	ctx, end := h3StartOperation(ctx, "resource.AcceptConnectionTarget", attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
	target := invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil}
	ctx, err := c.admit(ctx, "resource.AcceptConnectionTarget", target)
	if err == nil {
		c.targets.mu.Lock()
		if moveID == "" || c.moveIDLocked(pluginID, connectionID) != moveID {
			err = resourcev2.NewError("CONFLICT", "This connection changed again. Read what it says now.")
		} else {
			c.acceptTargetLocked(pluginID, connectionID)
		}
		c.targets.mu.Unlock()
		finishResource(ctx, &err)
	}
	end(&err)
	return err
}

// moveID names the move of a connection that reaches another system than the one a person last had it connected to, and is empty for one that
// does not. A further move has another id.
func (c *controller) moveID(pluginID, connectionID string) string {
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	return c.moveIDLocked(pluginID, connectionID)
}

func (c *controller) moveIDLocked(pluginID, connectionID string) string {
	key := [2]string{pluginID, connectionID}
	now := c.targets.listed[pluginID][connectionID]
	was := c.acceptedLocked(pluginID)[connectionID]
	if was == "" && c.targets.damaged[pluginID] {
		was = unknownTarget
	}
	if now == "" || was == "" || was == now {
		delete(c.targets.moves, key)
		return ""
	}
	move := c.targets.moves[key]
	if move.target != now {
		move = connectionMove{target: now, id: uuid.NewString()}
		if c.targets.moves == nil {
			c.targets.moves = map[[2]string]connectionMove{}
		}
		c.targets.moves[key] = move
	}
	return move.id
}

// acceptTarget keeps what the connection reaches now as what a person has it connected to.
func (c *controller) acceptTarget(pluginID, connectionID string) {
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	c.acceptTargetLocked(pluginID, connectionID)
}

func (c *controller) acceptTargetLocked(pluginID, connectionID string) {
	now := c.targets.listed[pluginID][connectionID]
	if now == "" {
		return
	}
	accepted := c.acceptedLocked(pluginID)
	if accepted[connectionID] == now {
		return
	}
	accepted[connectionID] = now
	if c.targets.damaged[pluginID] {
		// The file is written anew: what it cannot say of the others stays said.
		for id := range c.targets.listed[pluginID] {
			if accepted[id] == "" {
				accepted[id] = unknownTarget
			}
		}
		c.targets.damaged[pluginID] = false
	}
	root, err := c.pluginStoreFn(pluginID)
	if err == nil {
		// A map of texts always encodes.
		data, _ := json.Marshal(accepted)
		_, err = writeStoreFile(root, connectionTargetsStoreName, data)
	}
	if err != nil {
		c.logger.Warnw(context.Background(), "what the connection reaches could not be saved; it is forgotten when the application quits",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// endMovedConnections stops what runs of the connections that now reach another system. The plugin ends the clients of
// those whose configuration it lists; a saved one that keeps its own configuration runs on until the host stops it.
func (c *controller) endMovedConnections(pluginID string) {
	c.targets.mu.Lock()
	ends := c.targets.ends
	c.targets.mu.Unlock()
	for _, connection := range c.getConnections(pluginID) {
		id := connection.ID
		if !c.targetMoved(pluginID, id) {
			continue
		}
		if ends != nil {
			go ends(pluginID, id)
		}
		if !c.connectionStarted(pluginID, id) {
			continue
		}
		// The caller holds the profiles' lock, which a stop takes.
		go func() {
			if _, err := c.StopConnection(invocation.HostContext(context.Background()), pluginID, id); err != nil {
				c.logger.Warnw(context.Background(), "a connection that reaches another system could not be stopped",
					"pluginID", pluginID, "connection_id", id, "errorClass", telemetryutil.ErrorClass(err))
			}
		}()
	}
}
