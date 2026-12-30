package resource

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/systemdigest"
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
	// connectionMovesStoreName holds, by connection, the id of the last move that a person answered: a window that was closed when it
	// was answered still learns of it.
	connectionMovesStoreName  = "connection-moves-v1"
	maxConnectionTargetsBytes = 1 << 20
	// everyOtherConnection is the entry of the targets written over a damaged file: where a connection with no entry of its own was is
	// not known, and one that something was given to waits (holdUnknown). No connection has an empty id.
	everyOtherConnection = ""
)

// The causes a move that waits is known by (ConnectionState.MoveCause).
const (
	moveReplaced  = "replaced"
	moveUnchecked = "unchecked"
)

type connectionTargets struct {
	mu sync.Mutex
	// listed is what each connection last said it reaches, native what the plugin last read of it itself, accepted what a
	// person last had it connected to: by plugin and connection. accepted is read from a plugin's store when first asked for.
	listed, native, accepted map[string]map[string]string
	// silent are the connections of which the last listing said no target: listed is then what was said before, which may be over.
	silent map[[2]string]bool
	// answered is the last answered move of each connection, by plugin and connection, read from a plugin's store when first asked for.
	answered map[string]map[string]string
	// moves are the moves that wait for a person, by plugin and connection.
	moves map[[2]string]connectionMove
	// ends ends what the host itself runs on a connection that moved (OnConnectionMoved), and revokes what was given for the
	// system it reached before (OnConnectionAccepted).
	ends    func(pluginID, connectionID string) error
	revokes func(pluginID, connectionID string) error
	// notes keeps that a move was answered (OnMoveAnswered).
	notes   func(pluginID, connectionID string) error
	stopped func(pluginID, connectionID string)
	// given says that something was given to a connection (SetGivenConnections).
	given func(pluginID, connectionID string) bool
	// replaced are the connections whose plugin found another system behind what they say they reach, until a person answers.
	replaced map[[2]string]bool
	// ending is, by connection, what is being ended of one that moved: no answer to its move is taken before that is over.
	ending map[[2]string]*connectionEnding
	// answering keeps the answers to the move of one connection one after the other.
	answering map[[2]string]*sync.Mutex
	// unsaved names the plugins whose accepted targets could not be saved; the next listing tries again.
	unsaved map[string]bool
}

// connectionEnding counts the ends that are running of one connection's sessions and client; over is closed when none is.
type connectionEnding struct {
	running int
	over    chan struct{}
}

// OnConnectionMoved has what the host itself runs on a connection, which no plugin can know to end, ended when the connection reaches another
// system: port forwards and exec sessions. It is called at every listing while the connection waits for a person, from a goroutine of its own.
func (c *controller) OnConnectionMoved(end func(pluginID, connectionID string) error) {
	c.targets.mu.Lock()
	c.targets.ends = end
	c.targets.mu.Unlock()
}

// OnConnectionStopped tells of each connection that is held or was disconnected, but not of one that the host ended because it moved. A hold is told before
// its stop, which can still fail.
func (c *controller) OnConnectionStopped(stopped func(pluginID, connectionID string)) {
	c.targets.mu.Lock()
	c.targets.stopped = stopped
	c.targets.mu.Unlock()
}

func (c *controller) tellStopped(pluginID, connectionID string) {
	c.targets.mu.Lock()
	stopped := c.targets.stopped
	c.targets.mu.Unlock()
	if stopped != nil {
		stopped(pluginID, connectionID)
	}
}

// OnConnectionAccepted has what was given for the system a connection reached before end when a person answers its move: agent access rules and
// data sources. The answer is taken only once revoke has succeeded.
func (c *controller) OnConnectionAccepted(revoke func(pluginID, connectionID string) error) {
	c.targets.mu.Lock()
	c.targets.revokes = revoke
	c.targets.mu.Unlock()
}

// OnMoveAnswered has each answered move of a connection kept elsewhere: the first call after which something can run on the system it reaches now.
// No move whose answer is not taken is told, and none is taken that note could not keep. It is called with the targets held, and must not call
// back.
func (c *controller) OnMoveAnswered(note func(pluginID, connectionID string) error) {
	c.targets.mu.Lock()
	c.targets.notes = note
	c.targets.mu.Unlock()
}

// systemWords says what a connection reaches, by what the host last heard of it.
type systemWords struct{ c *controller }

// moved is the refusal of what is asked of a connection that moved.
func (w systemWords) moved(pluginID, connectionID string) error {
	return resourcev2.NewError("CONFLICT", MovedSentence(w.known(pluginID, connectionID)))
}

// MovedSentence is what is said of a connection that moved where its name is not said.
func MovedSentence(connection types.Connection) string {
	return "This connection now points at another " + reachedNoun(connection) + "."
}

// connectionKindLabel is the label by which a plugin says what its connections reach.
const connectionKindLabel = "connection.kind"

// reachedNoun is the host's word for what a connection reaches: none of the plugin's own text is said.
func reachedNoun(connection types.Connection) string {
	switch connection.Labels[connectionKindLabel] {
	case nil, "", "cluster":
		return "cluster"
	case "cloud-account":
		return "account"
	default:
		return "system"
	}
}

// known is the connection as the host last heard of it, empty for one that it does not know.
func (w systemWords) known(pluginID, connectionID string) types.Connection {
	w.c.connsMu.RLock()
	defer w.c.connsMu.RUnlock()
	var known types.Connection
	if at := slices.IndexFunc(w.c.connections[pluginID], func(one types.Connection) bool { return one.ID == connectionID }); at >= 0 {
		known = w.c.connections[pluginID][at]
	}
	return known
}

// rereadTargets has the accepted targets of a plugin read from its store again: an uninstall takes the store away. What could not be written
// stays: the file holds less than the host does.
func (c *controller) rereadTargets(pluginID string) {
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	if !c.targets.unsaved[pluginID] {
		delete(c.targets.accepted, pluginID)
	}
}

// targetsOf is the targets that connections say, each as its digest: a target is treated as an address is, and the host
// only compares it.
func targetsOf(connections []types.Connection) map[string]string {
	out := make(map[string]string, len(connections))
	for i := range connections {
		if target := connections[i].Target; target != "" {
			out[connections[i].ID] = systemdigest.Of(target).Hex()
		}
	}
	return out
}

// noteTargets takes what the connections of a listing reach: what the list says, and where it says nothing, as of a profile
// that changes a connection's client configuration, what the plugin reads itself (native). A publication may carry what the
// plugin read earlier, so only a change of it is news. What neither says leaves what was said.
func (c *controller) noteTargets(pluginID string, native, listed []types.Connection) {
	defer c.holdUnknown(pluginID)
	now, read := targetsOf(listed), targetsOf(native)
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	known := noted(&c.targets.listed, pluginID)
	before := noted(&c.targets.native, pluginID)
	if c.targets.silent == nil {
		c.targets.silent = map[[2]string]bool{}
	}
	for _, connection := range slices.Concat(native, listed) {
		c.targets.silent[[2]string{pluginID, connection.ID}] = now[connection.ID] == "" && read[connection.ID] == ""
	}
	for i := range native {
		if native[i].Target == "" {
			delete(before, native[i].ID) // What it reads next is news, also where it read the same before.
		}
	}
	for id, target := range read {
		if before[id] != target {
			known[id], before[id] = target, target
		}
	}
	maps.Copy(known, now)
	for id, accepted := range c.acceptedLocked(pluginID) {
		if left, unstated := strings.CutPrefix(accepted, unstatedTarget); unstated && known[id] != left {
			c.acceptTargetLocked(pluginID, id, known[id])
		}
	}
	if c.targets.unsaved[pluginID] {
		c.saveAcceptedLocked(pluginID)
	}
}

// SetGivenConnections says which connections something was given to: saved agent access rules or data sources. Set before plugins start.
func (c *controller) SetGivenConnections(given func(pluginID, connectionID string) bool) {
	c.targets.mu.Lock()
	c.targets.given = given
	c.targets.mu.Unlock()
}

// givenTo asks whether something was given to a connection; unasked, it may have been. Never with targets locked: the answer is
// kept by others, with locks of their own.
func (c *controller) givenTo(pluginID, connectionID string) bool {
	c.targets.mu.Lock()
	given := c.targets.given
	c.targets.mu.Unlock()
	return given == nil || given(pluginID, connectionID)
}

// unrecorded are the connections of those named that a damaged file left without a record of where they were.
func (c *controller) unrecorded(pluginID string, connections map[string]string) []string {
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	var out []string
	for id, target := range connections {
		if target == "" {
			continue
		}
		if accepted := c.acceptedLocked(pluginID); accepted[everyOtherConnection] != "" && accepted[id] == "" {
			out = append(out, id)
		}
	}
	return out
}

// holdUnknown has each listed connection that a damaged file left without a record, and that something was given to, wait for a person:
// where it was is not known, and what was given would go to wherever it leads now. A connection nothing was given to is as a new one.
func (c *controller) holdUnknown(pluginID string) {
	c.targets.mu.Lock()
	listed := maps.Clone(c.targets.listed[pluginID])
	c.targets.mu.Unlock()
	for _, id := range c.unrecorded(pluginID, listed) {
		if c.givenTo(pluginID, id) {
			c.targets.mu.Lock()
			if c.acceptedLocked(pluginID)[id] == "" {
				c.acceptTargetLocked(pluginID, id, unknownTarget)
			}
			c.targets.mu.Unlock()
		}
	}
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
	if err := c.readConnectionTexts(pluginID, connectionTargetsStoreName, &accepted); err != nil {
		// Written over at the first answer or start, and still saying that nothing is known of the others.
		accepted = map[string]string{everyOtherConnection: unknownTarget}
		c.logger.Warnw(context.Background(), "what the connections reached could not be read",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
	if c.targets.accepted == nil {
		c.targets.accepted = map[string]map[string]string{}
	}
	c.targets.accepted[pluginID] = accepted
	return accepted
}

// answeredLocked is the last answered move of each connection of a plugin. A file that cannot be read names none: at worst a window that
// was closed is not told of a move that another one answered. The caller holds targets.mu.
func (c *controller) answeredLocked(pluginID string) map[string]string {
	if answered, read := c.targets.answered[pluginID]; read {
		return answered
	}
	answered := map[string]string{}
	if err := c.readConnectionTexts(pluginID, connectionMovesStoreName, &answered); err != nil {
		answered = map[string]string{}
		c.logger.Warnw(context.Background(), "the answered moves of the connections could not be read",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
	if c.targets.answered == nil {
		c.targets.answered = map[string]map[string]string{}
	}
	c.targets.answered[pluginID] = answered
	return answered
}

func (c *controller) readConnectionTexts(pluginID, name string, into *map[string]string) error {
	root, err := c.pluginStoreFn(pluginID)
	if err != nil {
		return err
	}
	file, err := root.OpenFile(name, os.O_RDONLY, 0)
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
	if err = json.Unmarshal(data, into); err == nil && *into == nil {
		err = errors.New("the file holds no targets")
	}
	return err
}

// targetMoved says that a connection reaches another system than the one a person last had it connected to.
func (c *controller) targetMoved(pluginID, connectionID string) bool {
	_, waits := c.move(pluginID, connectionID)
	return waits
}

// resolvedFor is what a send was resolved for: the start of the plugin, and the source epoch of the connection.
type resolvedFor struct {
	generation string
	epoch      uint64
}

// reach is what the write gate compares before and after its port is asked: what a send was resolved for, and the words
// of a move that waits.
func (c *controller) reach(pluginID, connectionID string) (any, string) {
	if connectionID == "" {
		return nil, ""
	}
	if c.targetMoved(pluginID, connectionID) {
		return nil, c.MovedWords(pluginID, connectionID)
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if generation := c.plugins[pluginID]; generation != nil {
		return resolvedFor{generation: generation.generationID, epoch: generation.sourceEpoch[connectionID]}, ""
	}
	return nil, ""
}

// ConnectionDisconnectedSentence is what an agent reads of a call on a connection that a person disconnected.
const ConnectionDisconnectedSentence = "The connection is disconnected."

// ErrConnectionDisconnected is what a start of such a connection answers.
var ErrConnectionDisconnected = resourcev2.NewError("CONNECTION_ERROR", ConnectionDisconnectedSentence)

// PluginKeepsStoppingSentence is what an agent reads of a call on a connection that the host holds, because its plugin kept stopping.
const PluginKeepsStoppingSentence = "The plugin keeps stopping, so its connection stays off. A person has to press Connect."

// ErrPluginKeepsStopping is what a start of such a connection answers.
var ErrPluginKeepsStopping = resourcev2.NewError("CONNECTION_ERROR", PluginKeepsStoppingSentence)

// mayStart is the one question of whether a connection may be started, whoever asks: a page, the start on discovery, an agent or the host.
func (c *controller) mayStart(pluginID, connectionID string) error {
	// A connection that moved says so also where a person disconnected it: its notice is what they are to answer.
	if c.targetMoved(pluginID, connectionID) {
		return systemWords{c}.moved(pluginID, connectionID)
	}
	if !c.connectionHeld(pluginID, connectionID) {
		return nil
	}
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()
	if failure := c.startFailures[pluginID][connectionID]; failure != nil && failure.Detail == pluginKeepsStopping {
		return ErrPluginKeepsStopping // A person's disconnect leaves no failure.
	}
	return ErrConnectionDisconnected
}

// connectionMove is a move that waits: to what, under the id that its notice says, and what the host knows of it (MoveCause).
type connectionMove struct{ target, id, cause string }

// unknownTarget stands for where a connection was, after the file that said it could not be read or another system was found behind its
// address: it is no digest of a target. After the mark stands the target that was stated last, as after unstatedTarget.
const unknownTarget = "?"

// unstatedTarget stands for what a connection reaches that a person answered for while its plugin stated no target. The next one it states is
// taken for that, as a new connection's first is: the plugin named nothing that it could be compared with. After the mark stands the target
// that the plugin stated before, which the person left with their answer: that one is asked about.
const unstatedTarget = "!"

// statedLast is the target that a plugin stated last, of what is kept of a connection: empty where it is not known.
func statedLast(accepted string) string {
	return strings.TrimLeft(accepted, unknownTarget+unstatedTarget)
}

// AcceptConnectionTarget is a person's answer to the notice of a moved connection: it accepts the move that the notice named, and no later one.
// One that another window has answered already is accepted.
func (c *controller) AcceptConnectionTarget(ctx context.Context, pluginID, connectionID, moveID string) error {
	ctx, end := h3StartOperation(ctx, "resource.AcceptConnectionTarget", attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
	target := invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil}
	ctx, err := c.admit(ctx, "resource.AcceptConnectionTarget", target)
	if err == nil {
		err = c.answerMove(ctx, pluginID, connectionID, moveID)
		if err == nil {
			c.viewOwners.connectionsChanged()
		}
		finishResource(ctx, &err)
	}
	end(&err)
	return err
}

func (c *controller) answerMove(ctx context.Context, pluginID, connectionID, moveID string) error {
	changed := resourcev2.NewError("CONFLICT", "This connection changed again. Read what it says now.")
	key := [2]string{pluginID, connectionID}
	// One answer at a time: what a second one of the same move finds is that it is answered, and it revokes nothing again.
	c.targets.mu.Lock()
	if c.targets.answering == nil {
		c.targets.answering = map[[2]string]*sync.Mutex{}
	}
	one := c.targets.answering[key]
	if one == nil {
		one = &sync.Mutex{}
		c.targets.answering[key] = one
	}
	c.targets.mu.Unlock()
	one.Lock()
	defer one.Unlock()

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
	// What the move ends is ended before a start is admitted: a late end would take the new connection's work with it.
	if err := c.awaitEnding(ctx, key); err != nil {
		return err
	}
	// Once more, for what did not end then: the person was told that it is stopped.
	ends := c.targets.ends
	c.targets.mu.Unlock()
	var left error
	if ends != nil {
		left = ends(pluginID, connectionID)
	}
	if err := c.awaitEnding(ctx, key); err != nil {
		return err
	}
	defer c.targets.mu.Unlock()
	if id, _ = c.moveLocked(pluginID, connectionID); id != moveID {
		return changed
	}
	if note := c.targets.notes; note != nil {
		if err := note(pluginID, connectionID); err != nil {
			c.logger.Errorw(ctx, "an answered move could not be kept", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			return resourcev2.NewError("CONNECTION_ERROR", "The answer could not be saved. Try again.")
		}
	}
	reached := c.targets.listed[pluginID][connectionID]
	if reached == "" || c.targets.replaced[key] && c.targets.silent[key] {
		// What was stated before is no word of what was found and answered for.
		reached = unstatedTarget + cmp.Or(reached, statedLast(c.acceptedLocked(pluginID)[connectionID]))
		delete(c.targets.listed[pluginID], connectionID)
	}
	delete(c.targets.replaced, key)
	c.acceptTargetLocked(pluginID, connectionID, reached)
	// Answered: the id stays, for the windows that have not dismissed it, and the next move is a new one, also one to the same target.
	c.answeredLocked(pluginID)[connectionID] = id
	delete(c.targets.moves, key)
	if err := c.writeConnectionTexts(pluginID, connectionMovesStoreName, c.targets.answered[pluginID]); err != nil {
		c.logger.Warnw(ctx, "the answered move could not be saved", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
	if left != nil {
		// The answer is taken: a forward that cannot be closed holds nobody, and it is listed with the others.
		return resourcev2.NewError("CONNECTION_ERROR", "A port forward could not be stopped. Stop it in Ports.")
	}
	return nil
}

// awaitEnding returns with the targets locked once no end of the connection runs, and unlocked with what ended the wait otherwise.
func (c *controller) awaitEnding(ctx context.Context, key [2]string) error {
	for {
		c.targets.mu.Lock()
		ending := c.targets.ending[key]
		if ending == nil {
			return nil
		}
		c.targets.mu.Unlock()
		select {
		case <-ending.over:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// noteReplaced takes what a check of a started connection answered. RESET_REQUIRED says that what the connection reaches was replaced behind
// the same address, which the plugin cannot say in the Target: it is a move like any other.
func (c *controller) noteReplaced(pluginID, connectionID string, checked error) {
	if resourcev2.ErrorCode(checked) != scopeCodeResetRequired || !c.connectionStarted(pluginID, connectionID) {
		return
	}
	key := [2]string{pluginID, connectionID}
	c.targets.mu.Lock()
	known := c.targets.replaced[key]
	if c.targets.replaced == nil {
		c.targets.replaced = map[[2]string]bool{}
	}
	c.targets.replaced[key] = true
	// Written as not known, so that quitting is no answer: the next run compares what is listed with this.
	c.acceptTargetLocked(pluginID, connectionID, unknownTarget+statedLast(c.acceptedLocked(pluginID)[connectionID]))
	c.targets.mu.Unlock()
	if !known {
		c.endMovedConnections(pluginID)
		c.emitConnectionSync(pluginID)
	}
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
	// mark is what the move that waits is to: empty where none does.
	mark, cause := "", ""
	if c.targets.replaced[key] {
		mark, cause = "replaced "+now, moveReplaced
	} else if now != "" {
		// What says nothing now is compared with nothing, and the store is not read for it.
		accepted := c.acceptedLocked(pluginID)
		was := accepted[connectionID]
		if was != "" && was != now {
			mark = now
			if strings.HasPrefix(was, unknownTarget) {
				cause = moveUnchecked
			}
		}
	}
	if mark == "" {
		// A move that is undone before anyone answered it leaves nothing: what a window may still have to tell is the answered one.
		delete(c.targets.moves, key)
		// The store is not read for a connection that says nothing of what it reaches.
		if _, read := c.targets.answered[pluginID]; !read && now == "" {
			return "", false
		}
		return c.answeredLocked(pluginID)[connectionID], false
	}
	move := c.targets.moves[key]
	if move.target != mark {
		move = connectionMove{target: mark, id: uuid.NewString(), cause: cause}
		if c.targets.moves == nil {
			c.targets.moves = map[[2]string]connectionMove{}
		}
		c.targets.moves[key] = move
	}
	return move.id, true
}

// moveCause is what the host knows of the move that waits.
func (c *controller) moveCause(pluginID, connectionID string) string {
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	return c.targets.moves[[2]string{pluginID, connectionID}].cause
}

// MovedWords is what is said of a connection that waits for a person, in one sentence; nothing of another.
func (c *controller) MovedWords(pluginID, connectionID string) string {
	name, noun := c.connectionNameOf(pluginID, connectionID), reachedNoun(systemWords{c}.known(pluginID, connectionID))
	if name == "" {
		name = connectionID
	}
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	if _, waits := c.moveLocked(pluginID, connectionID); !waits {
		return ""
	}
	if c.targets.moves[[2]string{pluginID, connectionID}].cause == moveUnchecked {
		return "Could not check whether " + name + " is the same " + noun + "."
	}
	return name + " now points at another " + noun + "."
}

// listedTarget is what the connection says it reaches now.
func (c *controller) listedTarget(pluginID, connectionID string) string {
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	return c.targets.listed[pluginID][connectionID]
}

// ConnectionReach says which system a connection reaches and how it signs in there, by what its last start or listing said. Each is a digest, for
// the host alone to compare, and empty where the plugin says nothing. The third is the word for what it reaches: cluster, account or system.
func (c *controller) ConnectionReach(pluginID, connectionID string) (string, string, string) {
	held := systemWords{c}.known(pluginID, connectionID)
	system := targetsOf([]types.Connection{held})[held.ID]
	if system == "" {
		system = c.listedTarget(pluginID, connectionID)
	}
	var login string
	if len(held.SignIn) != 0 {
		if encoded, err := json.Marshal(held.SignIn); err == nil {
			sum := sha256.Sum256(encoded)
			login = hex.EncodeToString(sum[:16])
		}
	}
	return system, login, reachedNoun(held)
}

// keepFirstTarget keeps what a connection reached when it was first started, as what a person has it connected to. Only their
// answer changes it: a start may be overtaken by a listing that says another target.
func (c *controller) keepFirstTarget(pluginID, connectionID, reached string) {
	// Nor where a damaged file left unknown where it was, and something was given to it.
	if len(c.unrecorded(pluginID, map[string]string{connectionID: reached})) > 0 && c.givenTo(pluginID, connectionID) {
		return
	}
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
	c.saveAcceptedLocked(pluginID)
}

// saveAcceptedLocked writes what a person has the connections of a plugin connected to. The caller holds targets.mu.
func (c *controller) saveAcceptedLocked(pluginID string) {
	err := c.writeConnectionTexts(pluginID, connectionTargetsStoreName, c.targets.accepted[pluginID])
	if c.targets.unsaved == nil {
		c.targets.unsaved = map[string]bool{}
	}
	c.targets.unsaved[pluginID] = err != nil
	if err != nil {
		c.logger.Warnw(context.Background(), "what the connection reaches could not be saved; the next listing tries again",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// endMovedConnections stops what runs of the connections that now reach another system. The plugin ends the clients of
// those whose configuration it lists; a saved one that keeps its own configuration runs on until the host stops it. The
// caller may hold the profiles' lock, which a stop takes.
func (c *controller) endMovedConnections(pluginID string) {
	for _, connection := range c.getConnections(pluginID) {
		c.endMovedConnection(pluginID, connection.ID)
	}
}

func (c *controller) endMovedConnection(pluginID, connectionID string) {
	key := [2]string{pluginID, connectionID}
	c.targets.mu.Lock()
	// Counted while the move is known to wait, so that an answer to it waits for this end.
	if _, waits := c.moveLocked(pluginID, connectionID); !waits {
		c.targets.mu.Unlock()
		return
	}
	ending := c.targets.ending[key]
	if ending == nil {
		ending = &connectionEnding{running: 0, over: make(chan struct{})}
		if c.targets.ending == nil {
			c.targets.ending = map[[2]string]*connectionEnding{}
		}
		c.targets.ending[key] = ending
	}
	ending.running++
	ends := c.targets.ends
	c.targets.mu.Unlock()
	over := func() {
		c.targets.mu.Lock()
		if ending.running--; ending.running == 0 {
			delete(c.targets.ending, key)
			close(ending.over)
		}
		c.targets.mu.Unlock()
	}
	started := c.background.start(func(quit context.Context) {
		defer over()
		if ends != nil {
			// What does not end here is logged by what ends it, and tried again at the answer.
			_ = ends(pluginID, connectionID)
		}
		if !c.connectionStarted(pluginID, connectionID) {
			return
		}
		if _, err := c.stopConnection(invocation.HostContext(quit), pluginID, connectionID); err != nil {
			c.logger.Warnw(quit, "a connection that reaches another system could not be stopped",
				"pluginID", pluginID, "connection_id", connectionID, "errorClass", telemetryutil.ErrorClass(err))
		}
	})
	if !started {
		over() // The quit ends the clients with their plugins.
	}
}

func (c *controller) writeConnectionTexts(pluginID, name string, texts map[string]string) error {
	root, err := c.pluginStoreFn(pluginID)
	if err != nil {
		return err
	}
	// A map of texts always encodes.
	data, _ := json.Marshal(texts)
	_, err = writeStoreFile(root, name, data)
	return err
}
