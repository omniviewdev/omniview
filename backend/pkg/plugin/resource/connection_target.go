package resource

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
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

// lastMove is the last answered move of a connection as a run is held to it: also where a damaged file lost it, and [runs.MovedUnsaved] where nobody would
// know of it after a restart.
func (t *connectionTargets) lastMove(pluginID, connectionID string) string {
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	answered := t.answeredLocked(pluginID)
	if t.unsavedMoves[pluginID] {
		return runs.MovedUnsaved
	}
	return cmp.Or(answered[connectionID], answered[everyOtherConnection])
}

// noteMovesSaved keeps whether the answered moves of a plugin are on the disk. The caller holds targetsMu.
func (t *connectionTargets) noteMovesSaved(pluginID string, err error) {
	if t.unsavedMoves == nil {
		t.unsavedMoves = map[string]bool{}
	}
	t.unsavedMoves[pluginID] = err != nil
}

// connectionEnding counts the ends that are running of one connection's sessions and client; over is closed when none is.
type connectionEnding struct {
	running int
	over    chan struct{}
}

// OnConnectionMoved has what the host itself runs on a connection, which no plugin can know to end, ended when the connection reaches another
// system: port forwards and exec sessions. It is called at every listing while the connection waits for a person, from a goroutine of its own.
func (t *connectionTargets) OnConnectionMoved(end func(pluginID, connectionID string) error) {
	t.targetsMu.Lock()
	t.onMoved = end
	t.targetsMu.Unlock()
}

// OnConnectionStopped tells of each connection that is held or was disconnected, but not of one that the host ended because it moved. A hold is told before
// its stop, which can still fail.
func (t *connectionTargets) OnConnectionStopped(stopped func(pluginID, connectionID string)) {
	t.targetsMu.Lock()
	t.onStopped = stopped
	t.targetsMu.Unlock()
}

func (t *connectionTargets) tellStopped(pluginID, connectionID string) {
	t.targetsMu.Lock()
	stopped := t.onStopped
	t.targetsMu.Unlock()
	if stopped != nil {
		stopped(pluginID, connectionID)
	}
}

// OnConnectionAccepted has what was given for the system a connection reached before end when a person answers its move: agent access rules and
// data sources. The answer is taken only once revoke has succeeded.
func (t *connectionTargets) OnConnectionAccepted(revoke func(pluginID, connectionID string) error) {
	t.targetsMu.Lock()
	t.onAccepted = revoke
	t.targetsMu.Unlock()
}

// OnMoveAnswered has each answered move of a connection kept elsewhere: the first call after which something can run on the system it reaches now.
// No move whose answer is not taken is told, and none is taken that note could not keep. It is called with targetsMu held, and must not call
// back.
func (t *connectionTargets) OnMoveAnswered(note func(pluginID, connectionID string) error) {
	t.targetsMu.Lock()
	t.onMoveAnswered = note
	t.targetsMu.Unlock()
}

// systemWords says what a connection reaches, by what the host last heard of it.
type systemWords struct{ book *connectionBook }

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
	w.book.connsMu.RLock()
	defer w.book.connsMu.RUnlock()
	var known types.Connection
	if at := slices.IndexFunc(w.book.connections[pluginID], func(one types.Connection) bool { return one.ID == connectionID }); at >= 0 {
		known = w.book.connections[pluginID][at]
	}
	return known
}

// rereadTargets has the accepted targets of a plugin read from its store again: an uninstall takes the store away. What could not be written
// stays: the file holds less than the host does.
func (t *connectionTargets) rereadTargets(pluginID string) {
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	if !t.unsavedTargets[pluginID] {
		delete(t.acceptedTargets, pluginID)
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
func (t *connectionTargets) noteTargets(pluginID string, native, listed []types.Connection) {
	defer t.holdUnknown(pluginID)
	now, read := targetsOf(listed), targetsOf(native)
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	known := noted(&t.listedTargets, pluginID)
	before := noted(&t.nativeTargets, pluginID)
	if t.silentTargets == nil {
		t.silentTargets = map[[2]string]bool{}
	}
	for _, connection := range slices.Concat(native, listed) {
		t.silentTargets[[2]string{pluginID, connection.ID}] = now[connection.ID] == "" && read[connection.ID] == ""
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
	for id, accepted := range t.acceptedLocked(pluginID) {
		if left, unstated := strings.CutPrefix(accepted, unstatedTarget); unstated && known[id] != left {
			t.acceptTargetLocked(pluginID, id, known[id])
		}
	}
	if t.unsavedTargets[pluginID] {
		t.saveAcceptedLocked(pluginID)
	}
}

// SetGivenConnections says which connections something was given to: saved agent access rules or data sources. Set before plugins start.
func (t *connectionTargets) SetGivenConnections(given func(pluginID, connectionID string) bool) {
	t.targetsMu.Lock()
	t.isGiven = given
	t.targetsMu.Unlock()
}

// givenTo asks whether something was given to a connection; unasked, it may have been. Never call it with targetsMu held: the answer is
// kept by others, with locks of their own.
func (t *connectionTargets) givenTo(pluginID, connectionID string) bool {
	t.targetsMu.Lock()
	given := t.isGiven
	t.targetsMu.Unlock()
	return given == nil || given(pluginID, connectionID)
}

// unrecorded are the connections of those named that a damaged file left without a record of where they were.
func (t *connectionTargets) unrecorded(pluginID string, connections map[string]string) []string {
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	var out []string
	for id, target := range connections {
		if target == "" {
			continue
		}
		if accepted := t.acceptedLocked(pluginID); accepted[everyOtherConnection] != "" && accepted[id] == "" {
			out = append(out, id)
		}
	}
	return out
}

// holdUnknown has each listed connection that a damaged file left without a record, and that something was given to, wait for a person:
// where it was is not known, and what was given would go to wherever it leads now. A connection nothing was given to is as a new one.
func (t *connectionTargets) holdUnknown(pluginID string) {
	t.targetsMu.Lock()
	listed := maps.Clone(t.listedTargets[pluginID])
	t.targetsMu.Unlock()
	for _, id := range t.unrecorded(pluginID, listed) {
		if t.givenTo(pluginID, id) {
			t.targetsMu.Lock()
			if t.acceptedLocked(pluginID)[id] == "" {
				t.acceptTargetLocked(pluginID, id, unknownTarget)
			}
			t.targetsMu.Unlock()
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
// targetsMu.
func (t *connectionTargets) acceptedLocked(pluginID string) map[string]string {
	if accepted, read := t.acceptedTargets[pluginID]; read {
		return accepted
	}
	accepted := map[string]string{}
	if err := t.readConnectionTexts(pluginID, connectionTargetsStoreName, &accepted); err != nil {
		// Written over at the first answer or start, and still saying that nothing is known of the others.
		accepted = map[string]string{everyOtherConnection: unknownTarget}
		t.logger.Warnw(context.Background(), "what the connections reached could not be read",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
	if t.acceptedTargets == nil {
		t.acceptedTargets = map[string]map[string]string{}
	}
	t.acceptedTargets[pluginID] = accepted
	return accepted
}

// answeredLocked is the last answered move of each connection of a plugin. A damaged file counts as a move of every
// connection that nobody names: a run from before it proves nothing, and one from after it does. The caller holds targetsMu.
func (t *connectionTargets) answeredLocked(pluginID string) map[string]string {
	if answered, read := t.answeredMoves[pluginID]; read {
		return answered
	}
	answered := map[string]string{}
	err := t.readConnectionTexts(pluginID, connectionMovesStoreName, &answered)
	if err != nil {
		// Whether a connection moved is not known any more, so from now on each one did: what was made before proves nothing after it.
		answered = map[string]string{everyOtherConnection: actions.RunMovesLost + uuid.NewString()}
		t.logger.Warnw(context.Background(), "the answered moves of the connections could not be read",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
	if t.answeredMoves == nil {
		t.answeredMoves = map[string]map[string]string{}
	}
	t.answeredMoves[pluginID] = answered
	var unread *fs.PathError
	switch {
	case errors.As(err, &unread): // What it says can come back: nothing is written over it.
		t.noteMovesSaved(pluginID, err)
	case err != nil:
		t.noteMovesSaved(pluginID, t.writeConnectionTexts(pluginID, connectionMovesStoreName, answered))
	}
	return answered
}

func (t *connectionTargets) readConnectionTexts(pluginID, name string, into *map[string]string) error {
	root, err := t.pluginStoreFn(pluginID)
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
func (t *connectionTargets) targetMoved(pluginID, connectionID string) bool {
	_, waits := t.move(pluginID, connectionID)
	return waits
}

// resolvedFor is what a send was resolved for: the start of the plugin, and the source epoch of the connection.
type resolvedFor struct {
	generation string
	epoch      uint64
}

// reach is what the write gate compares before and after its port is asked: what a send was resolved for, and the words
// of a move that waits.
func (t *connectionTargets) reach(pluginID, connectionID string) (any, string) {
	if connectionID == "" {
		return nil, ""
	}
	if t.targetMoved(pluginID, connectionID) {
		return nil, t.MovedWords(pluginID, connectionID)
	}
	if start, ok := startOf(t.generations, pluginID, connectionID); ok {
		return start, ""
	}
	return nil, ""
}

// startOf is the start of a plugin and of its connection that runs now.
func startOf(g *generations, pluginID, connectionID string) (resolvedFor, bool) {
	g.pluginsMu.RLock()
	defer g.pluginsMu.RUnlock()
	generation := g.plugins[pluginID]
	if generation == nil {
		return resolvedFor{generation: "", epoch: 0}, false
	}
	return resolvedFor{generation: generation.generationID, epoch: generation.sourceEpoch[connectionID]}, true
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
func (l *connectionLife) mayStart(pluginID, connectionID string) error {
	// A connection that moved says so also where a person disconnected it: its notice is what they are to answer.
	if l.connectionTargets.targetMoved(pluginID, connectionID) {
		return systemWords{l.connectionBook}.moved(pluginID, connectionID)
	}
	if !l.connectionHeld(pluginID, connectionID) {
		return nil
	}
	l.connectionBook.connsMu.RLock()
	defer l.connectionBook.connsMu.RUnlock()
	if failure := l.connectionBook.startFailures[pluginID][connectionID]; failure != nil && failure.Detail == pluginKeepsStopping {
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
func (t *connectionTargets) AcceptConnectionTarget(ctx context.Context, pluginID, connectionID, moveID string) error {
	ctx, end := h3StartOperation(ctx, "resource.AcceptConnectionTarget", attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
	target := invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil}
	ctx, err := t.generations.admit(ctx, "resource.AcceptConnectionTarget", target)
	if err == nil {
		err = t.answerMove(ctx, pluginID, connectionID, moveID)
		if err == nil {
			t.viewOwners.connectionsChanged()
		}
		finishResource(ctx, &err)
	}
	end(&err)
	return err
}

//nolint:funlen // The steps of an answer, in the order they depend on.
func (t *connectionTargets) answerMove(ctx context.Context, pluginID, connectionID, moveID string) error {
	changed := resourcev2.NewError("CONFLICT", "This connection changed again. Read what it says now.")
	key := [2]string{pluginID, connectionID}
	// One answer at a time: what a second one of the same move finds is that it is answered, and it revokes nothing again.
	t.targetsMu.Lock()
	if t.answerLocks == nil {
		t.answerLocks = map[[2]string]*sync.Mutex{}
	}
	one := t.answerLocks[key]
	if one == nil {
		one = &sync.Mutex{}
		t.answerLocks[key] = one
	}
	t.targetsMu.Unlock()
	one.Lock()
	defer one.Unlock()

	id, waits := t.move(pluginID, connectionID)
	if moveID == "" || id != moveID {
		return changed
	}
	if !waits {
		return nil
	}
	t.targetsMu.Lock()
	revoke := t.onAccepted
	t.targetsMu.Unlock()
	// Without the lock: what is revoked is kept by others, with locks of their own.
	if revoke != nil {
		if err := revoke(pluginID, connectionID); err != nil {
			t.logger.Errorw(ctx, "what was given for a moved connection could not be revoked",
				"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			return resourcev2.NewError("CONNECTION_ERROR", "Agent access and data sources could not be reset.")
		}
	}
	// What the move ends is ended before a start is admitted: a late end would take the new connection's work with it.
	if err := t.awaitEnding(ctx, key); err != nil {
		return err
	}
	// Once more, for what did not end then: the person was told that it is stopped.
	ends := t.onMoved
	t.targetsMu.Unlock()
	var left error
	if ends != nil {
		left = ends(pluginID, connectionID)
	}
	if err := t.awaitEnding(ctx, key); err != nil {
		return err
	}
	defer t.targetsMu.Unlock()
	if id, _ = t.moveLocked(pluginID, connectionID); id != moveID {
		return changed
	}
	if note := t.onMoveAnswered; note != nil {
		if err := note(pluginID, connectionID); err != nil {
			t.logger.Errorw(ctx, "an answered move could not be kept", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			return resourcev2.NewError("CONNECTION_ERROR", "The answer could not be saved. Try again.")
		}
	}
	reached := t.listedTargets[pluginID][connectionID]
	if reached == "" || t.replacedTargets[key] && t.silentTargets[key] {
		// What was stated before is no word of what was found and answered for.
		reached = unstatedTarget + cmp.Or(reached, statedLast(t.acceptedLocked(pluginID)[connectionID]))
		delete(t.listedTargets[pluginID], connectionID)
	}
	delete(t.replacedTargets, key)
	t.acceptTargetLocked(pluginID, connectionID, reached)
	// Answered: the id stays, for the windows that have not dismissed it, and the next move is a new one, also one to the same target.
	t.answeredLocked(pluginID)[connectionID] = id
	delete(t.waitingMoves, key)
	err := t.writeConnectionTexts(pluginID, connectionMovesStoreName, t.answeredMoves[pluginID])
	t.noteMovesSaved(pluginID, err)
	if err != nil {
		t.logger.Warnw(ctx, "the answered move could not be saved", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
	if left != nil {
		// The answer is taken: a forward that cannot be closed holds nobody, and it is listed with the others.
		return resourcev2.NewError("CONNECTION_ERROR", "A port forward could not be stopped. Stop it in Ports.")
	}
	return nil
}

// awaitEnding returns with targetsMu held once no end of the connection runs, and unlocked with what ended the wait otherwise.
func (t *connectionTargets) awaitEnding(ctx context.Context, key [2]string) error {
	for {
		t.targetsMu.Lock()
		ending := t.movesEnding[key]
		if ending == nil {
			return nil
		}
		t.targetsMu.Unlock()
		select {
		case <-ending.over:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// noteReplaced takes what a check of a started connection answered. RESET_REQUIRED says that what the connection reaches was replaced behind
// the same address, which the plugin cannot say in the Target: it is a move like any other.
func (t *connectionTargets) noteReplaced(pluginID, connectionID string, checked error) {
	if resourcev2.ErrorCode(checked) != scopeCodeResetRequired || !t.generations.connectionStarted(pluginID, connectionID) {
		return
	}
	key := [2]string{pluginID, connectionID}
	t.targetsMu.Lock()
	known := t.replacedTargets[key]
	if t.replacedTargets == nil {
		t.replacedTargets = map[[2]string]bool{}
	}
	t.replacedTargets[key] = true
	// Written as not known, so that quitting is no answer: the next run compares what is listed with this.
	t.acceptTargetLocked(pluginID, connectionID, unknownTarget+statedLast(t.acceptedLocked(pluginID)[connectionID]))
	t.targetsMu.Unlock()
	if !known {
		t.stopMovedConnections(pluginID)
		t.connectionBook.emitConnectionSync(pluginID)
	}
}

// move answers the id of the last move of a connection since the application started, empty for one that has not moved, and whether it reaches
// another system than the one a person last had it connected to, so that it waits for them.
func (t *connectionTargets) move(pluginID, connectionID string) (string, bool) {
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	return t.moveLocked(pluginID, connectionID)
}

func (t *connectionTargets) moveLocked(pluginID, connectionID string) (string, bool) {
	key := [2]string{pluginID, connectionID}
	now := t.listedTargets[pluginID][connectionID]
	// mark is what the move that waits is to: empty where none does.
	mark, cause := "", ""
	if t.replacedTargets[key] {
		mark, cause = "replaced "+now, moveReplaced
	} else if now != "" {
		// What says nothing now is compared with nothing, and the store is not read for it.
		accepted := t.acceptedLocked(pluginID)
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
		delete(t.waitingMoves, key)
		// The store is not read for a connection that says nothing of what it reaches.
		if _, read := t.answeredMoves[pluginID]; !read && now == "" {
			return "", false
		}
		return t.answeredLocked(pluginID)[connectionID], false
	}
	move := t.waitingMoves[key]
	if move.target != mark {
		move = connectionMove{target: mark, id: uuid.NewString(), cause: cause}
		if t.waitingMoves == nil {
			t.waitingMoves = map[[2]string]connectionMove{}
		}
		t.waitingMoves[key] = move
	}
	return move.id, true
}

// moveCause is what the host knows of the move that waits.
func (t *connectionTargets) moveCause(pluginID, connectionID string) string {
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	return t.waitingMoves[[2]string{pluginID, connectionID}].cause
}

// MovedWords is what is said of a connection that waits for a person, in one sentence; nothing of another.
func (t *connectionTargets) MovedWords(pluginID, connectionID string) string {
	name, noun := t.connectionBook.connectionNameOf(pluginID, connectionID), reachedNoun(systemWords{t.connectionBook}.known(pluginID, connectionID))
	if name == "" {
		name = connectionID
	}
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	if _, waits := t.moveLocked(pluginID, connectionID); !waits {
		return ""
	}
	if t.waitingMoves[[2]string{pluginID, connectionID}].cause == moveUnchecked {
		return "Could not check whether " + name + " is the same " + noun + "."
	}
	return name + " now points at another " + noun + "."
}

// acceptedTarget is what a person last had the connection connected to, and whether a move of it waits. The target can carry the mark
// unknownTarget or unstatedTarget.
func (t *connectionTargets) acceptedTarget(pluginID, connectionID string) (string, bool) {
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	_, moved := t.waitingMoves[[2]string{pluginID, connectionID}]
	return t.acceptedLocked(pluginID)[connectionID], moved
}

// listedTarget is what the connection says it reaches now.
func (t *connectionTargets) listedTarget(pluginID, connectionID string) string {
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	return t.listedTargets[pluginID][connectionID]
}

// ConnectionReach says which system a connection reaches and how it signs in there, by what its last start or listing said. Each is a digest, for
// the host alone to compare, and empty where the plugin says nothing. The third is the word for what it reaches: cluster, account or system.
func (t *connectionTargets) ConnectionReach(pluginID, connectionID string) (string, string, string) {
	held := systemWords{t.connectionBook}.known(pluginID, connectionID)
	system := targetsOf([]types.Connection{held})[held.ID]
	if system == "" {
		system = t.listedTarget(pluginID, connectionID)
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
func (t *connectionTargets) keepFirstTarget(pluginID, connectionID, reached string) {
	// Nor where a damaged file left unknown where it was, and something was given to it.
	if len(t.unrecorded(pluginID, map[string]string{connectionID: reached})) > 0 && t.givenTo(pluginID, connectionID) {
		return
	}
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	if t.acceptedLocked(pluginID)[connectionID] == "" {
		t.acceptTargetLocked(pluginID, connectionID, reached)
	}
}

func (t *connectionTargets) acceptTargetLocked(pluginID, connectionID, target string) {
	if target == "" {
		return
	}
	accepted := t.acceptedLocked(pluginID)
	if accepted[connectionID] == target {
		return
	}
	accepted[connectionID] = target
	t.saveAcceptedLocked(pluginID)
}

// saveAcceptedLocked writes what a person has the connections of a plugin connected to. The caller holds targetsMu.
func (t *connectionTargets) saveAcceptedLocked(pluginID string) {
	err := t.writeConnectionTexts(pluginID, connectionTargetsStoreName, t.acceptedTargets[pluginID])
	if t.unsavedTargets == nil {
		t.unsavedTargets = map[string]bool{}
	}
	t.unsavedTargets[pluginID] = err != nil
	if err != nil {
		t.logger.Warnw(context.Background(), "what the connection reaches could not be saved; the next listing tries again",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// endMovedConnections stops what runs of the connections that now reach another system. The plugin ends the clients of
// those whose configuration it lists; a saved one that keeps its own configuration runs on until the host stops it. The
// caller may hold the profiles' lock, which a stop takes.
func (l *connectionLife) endMovedConnections(pluginID string) {
	for _, connection := range l.connectionBook.getConnections(pluginID) {
		l.endMovedConnection(pluginID, connection.ID)
	}
}

// beginEnding notes that a stop of a moved connection has begun, so that an answer to the move waits for it. It returns two functions:
// the onMoved hook, nil if none is set, and done, which the caller must call once when the stop is over.
// Both are nil if no move of the connection waits.
func (t *connectionTargets) beginEnding(pluginID, connectionID string) (func(pluginID, connectionID string) error, func()) {
	key := [2]string{pluginID, connectionID}
	t.targetsMu.Lock()
	defer t.targetsMu.Unlock()
	// Counted while the move is known to wait, so that an answer to it waits for this end.
	if _, waits := t.moveLocked(pluginID, connectionID); !waits {
		return nil, nil
	}
	ending := t.movesEnding[key]
	if ending == nil {
		ending = &connectionEnding{running: 0, over: make(chan struct{})}
		if t.movesEnding == nil {
			t.movesEnding = map[[2]string]*connectionEnding{}
		}
		t.movesEnding[key] = ending
	}
	ending.running++
	return t.onMoved, func() {
		t.targetsMu.Lock()
		defer t.targetsMu.Unlock()
		if ending.running--; ending.running == 0 {
			delete(t.movesEnding, key)
			close(ending.over)
		}
	}
}

// endMovedConnection stops, in the background, what runs on a connection whose move waits. It does nothing for any other.
func (l *connectionLife) endMovedConnection(pluginID, connectionID string) {
	onMoved, done := l.connectionTargets.beginEnding(pluginID, connectionID)
	if done == nil {
		return
	}
	l.tellRuns(pluginID, connectionID)
	started := l.backgroundWork.start(func(quit context.Context) {
		defer done()
		if onMoved != nil {
			// What does not end here is logged by what ends it, and tried again at the answer.
			_ = onMoved(pluginID, connectionID)
		}
		if !l.generations.connectionStarted(pluginID, connectionID) {
			return
		}
		if _, err := l.stopConnection(invocation.HostContext(quit), pluginID, connectionID); err != nil {
			l.logger.Warnw(quit, "a connection that reaches another system could not be stopped",
				"pluginID", pluginID, "connection_id", connectionID, "errorClass", telemetryutil.ErrorClass(err))
		}
	})
	if !started {
		done() // The quit ends the clients with their plugins.
	}
}

func (t *connectionTargets) writeConnectionTexts(pluginID, name string, texts map[string]string) error {
	root, err := t.pluginStoreFn(pluginID)
	if err != nil {
		return err
	}
	// A map of texts always encodes.
	data, _ := json.Marshal(texts)
	_, err = writeStoreFile(root, name, data)
	return err
}
