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
// is that answer: it may have been asked for before the person was told. What was given for the system it reached before ends with that
// answer (OnConnectionAccepted). An empty target says nothing, on either side.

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
	// moves is the last move of each connection that moved since the application started, by plugin and connection.
	moves map[[2]string]connectionMove
	// ends ends what the host itself runs on a connection that moved (OnConnectionMoved), and revokes what was given for the
	// system it reached before (OnConnectionAccepted).
	ends    func(pluginID, connectionID string)
	revokes func(pluginID, connectionID string) error
}

// OnConnectionMoved has what the host itself runs on a connection, which no plugin can know to end, ended when the connection reaches another
// system: port forwards and exec sessions. It is called at every listing while the connection waits for a person, from a goroutine of its own.
func (c *controller) OnConnectionMoved(end func(pluginID, connectionID string)) {
	c.targets.mu.Lock()
	c.targets.ends = end
	c.targets.mu.Unlock()
}

// OnConnectionAccepted has what was given for the system a connection reached before end when a person answers its move: agent access rules and
// data sources. The answer is taken only once revoke has succeeded.
func (c *controller) OnConnectionAccepted(revoke func(pluginID, connectionID string) error) {
	c.targets.mu.Lock()
	c.targets.revokes = revoke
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

// TargetMoved says that a connection reaches another system than the one a person last had it connected to.
func (c *controller) TargetMoved(pluginID, connectionID string) bool {
	_, waits := c.move(pluginID, connectionID)
	return waits
}

// mayStart is the one question of whether a connection may be started, whoever asks: a page, the start on discovery, an agent or the host.
func (c *controller) mayStart(pluginID, connectionID string) error {
	// A connection that moved says so also where a person disconnected it: its notice is what they are to answer.
	if c.TargetMoved(pluginID, connectionID) {
		return connectionMoved()
	}
	if c.connectionHeld(pluginID, connectionID) {
		return resourcev2.NewError("CONNECTION_ERROR", "The connection is disconnected.")
	}
	return nil
}

// connectionMove is a move to a target, under the id that its notice says. The target is empty once nothing waits for it.
type connectionMove struct{ target, id string }

// unknownTarget stands for where a connection was, after the file that said it could not be read: it is no digest of a target.
const unknownTarget = "?"

// AcceptConnectionTarget is a person's answer to the notice of a moved connection: it accepts the move that the notice named, and no later one.
// One that another window has answered already is accepted.
func (c *controller) AcceptConnectionTarget(ctx context.Context, pluginID, connectionID, moveID string) error {
	ctx, end := h3StartOperation(ctx, "resource.AcceptConnectionTarget", attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
	target := invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil}
	ctx, err := c.admit(ctx, "resource.AcceptConnectionTarget", target)
	if err == nil {
		err = c.answerMove(ctx, pluginID, connectionID, moveID)
		finishResource(ctx, &err)
	}
	end(&err)
	return err
}

func (c *controller) answerMove(ctx context.Context, pluginID, connectionID, moveID string) error {
	changed := resourcev2.NewError("CONFLICT", "This connection changed again. Read what it says now.")
	id, waits := c.move(pluginID, connectionID)
	if moveID == "" || id != moveID {
		return changed
	}
	if !waits {
		return nil
	}
	c.targets.mu.Lock()
	revoke := c.targets.revokes
	c.targets.mu.Unlock()
	// Without the lock: what is revoked is kept by others, with locks of their own.
	if revoke != nil {
		if err := revoke(pluginID, connectionID); err != nil {
			c.logger.Errorw(ctx, "what was given for a moved connection could not be revoked",
				"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			return resourcev2.NewError("CONNECTION_ERROR", "Agent access and data sources could not be reset.")
		}
	}
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	if id, waits = c.moveLocked(pluginID, connectionID); waits && id != moveID {
		return changed
	}
	c.acceptTargetLocked(pluginID, connectionID, c.targets.listed[pluginID][connectionID])
	return nil
}

// move answers the id of the last move of a connection since the application started, empty for one that has not moved, and whether it reaches
// another system than the one a person last had it connected to, so that it waits for them.
func (c *controller) move(pluginID, connectionID string) (string, bool) {
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	return c.moveLocked(pluginID, connectionID)
}

func (c *controller) moveLocked(pluginID, connectionID string) (string, bool) {
	key := [2]string{pluginID, connectionID}
	now := c.targets.listed[pluginID][connectionID]
	// What says nothing now is compared with nothing, and the store is not read for it.
	was := ""
	if now != "" {
		if was = c.acceptedLocked(pluginID)[connectionID]; was == "" && c.targets.damaged[pluginID] {
			was = unknownTarget
		}
	}
	move := c.targets.moves[key]
	if now == "" || was == "" || was == now {
		if move.target != "" {
			// The next move is a new one, also one to the same target.
			c.targets.moves[key] = connectionMove{target: "", id: move.id}
		}
		return move.id, false
	}
	if move.target != now {
		move = connectionMove{target: now, id: uuid.NewString()}
		if c.targets.moves == nil {
			c.targets.moves = map[[2]string]connectionMove{}
		}
		c.targets.moves[key] = move
	}
	return move.id, true
}

// listedTarget is what the connection says it reaches now.
func (c *controller) listedTarget(pluginID, connectionID string) string {
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	return c.targets.listed[pluginID][connectionID]
}

// keepFirstTarget keeps what a connection reached when it was first started, as what a person has it connected to. Only their
// answer changes it: a start may be overtaken by a listing that says another target.
func (c *controller) keepFirstTarget(pluginID, connectionID, reached string) {
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	if c.acceptedLocked(pluginID)[connectionID] == "" {
		c.acceptTargetLocked(pluginID, connectionID, reached)
	}
}

func (c *controller) acceptTargetLocked(pluginID, connectionID, target string) {
	if target == "" {
		return
	}
	accepted := c.acceptedLocked(pluginID)
	if accepted[connectionID] == target {
		return
	}
	accepted[connectionID] = target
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
		if !c.TargetMoved(pluginID, id) {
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
