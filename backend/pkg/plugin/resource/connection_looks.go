package resource

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"go.opentelemetry.io/otel/attribute"
	"golang.org/x/text/unicode/norm"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// How each connection looks. The host gives a connection a hue when it first lists it and keeps it, so that neither another connection nor
// a new name ever recolours it; its default letters follow the name that is shown. What a person chose instead lies beside the hue, and
// stands over every visual rule (derived.Engine.SetConnections).
//
// The file is connection-looks-v1 in the plugin's store; connection_store.go says how it is read and changed, and the order of the locks.
// A list that finds connections without a hue proposes one at once, in memory, and one goroutine for each plugin saves the proposals: a
// list never waits for the disk. What is saved wins over what is proposed.
//
// A connection that a plugin gives another id takes over the entry of the id it had, which stays beside its own for a plugin that goes back
// a version (connection_life_former_ids.go). The older entry says whose it is (Of), and the two say the same: a choice changes both and a removal
// takes both away, also when the plugin that runs knows of one id only. A look never goes to a connection that it was not chosen for, and
// that comes before keeping it: an id that nothing was listed under has no entry, one that a connection has taken over is no other's, one
// that two connections say they had is of neither, and one that is listed beside the connection that took it over is a new connection.
//
// The pictures are in the image store. Each plugin has a root there that holds those its file refers to, and the store collects nothing
// until KeepConnectionPictures has read the files of every plugin, those of plugins that do not start too.
const (
	connectionLooksStoreName = "connection-looks-v1"
	connectionLooksVersion   = 1
	// maxConnectionLooks is the most looks kept for one plugin, and maxConnectionLooksBytes the largest file of them. Every connection has a
	// look, so they are more than the names.
	maxConnectionLooks      = 32768
	maxConnectionLooksBytes = 16 << 20
	// maxConnectionLetters is the most letters of a connection, in characters as a person sees them, and maxConnectionLetterRunes in runes.
	maxConnectionLetters     = 2
	maxConnectionLetterRunes = 24
	// maxSavedConnectionName is the longest name kept beside a look, in bytes. Of a longer one no letters are known before the list.
	maxSavedConnectionName = 512
	// ownerlessLook is in place of an id in Of: the entry goes to no connection that says it had this one.
	ownerlessLook = "\x00"
	// unreadLooksWait is the time between two reads of looks that could not be used. No picture is collected until all of them could.
	unreadLooksWait = time.Hour

	lookNotAcceptedTitle = "Identity not accepted"
	lookNotSavedTitle    = "The identity could not be saved"
)

var (
	errConnectionLooksFile = errors.New("connection looks file is not what this version wrote")
	// errLookMoved says that the name or the look is not the one that a person changed.
	errLookMoved = errors.New("the name or the look of the connection was changed meanwhile")
)

// connectionLook is an entry of the file: the hue the host gave, and what a person chose.
type connectionLook struct {
	Hue visuals.Tone `json:"hue,omitempty"`
	// Offered is the color that the plugin kept for the connection before the host did. It is worn in place of Hue, under every rule, until
	// a person chooses one.
	Offered visuals.Tone `json:"offered,omitempty"`
	// Of is the id of the connection that took this entry over, or ownerlessLook. Empty: the entry is of the connection with its own id.
	Of string `json:"of,omitempty"`
	// Name is what the connection was called when it was listed last, for its letters and for the rules where its plugin does not list it, or
	// not yet. Absent in a file that was written before it was kept, and for a name that is not kept (savedName).
	Name string `json:"name,omitempty"`
	derived.ConnectionLook
}

type connectionLooksFile struct {
	Version int                       `json:"version"`
	Looks   map[string]connectionLook `json:"looks"`
}

// lookUse is what the list of a plugin's connections says of the entries of its file: which are of listed connections, and which connections
// say that they had an id, by that id. A connection that is alone in saying so of an id that none has now is its claimer; of the others it is
// not known whose they were: two say so, or the id is listed beside the one that says so.
type lookUse struct {
	listed    map[string]bool
	claimer   map[string]string
	contested map[string]bool
}

func lookUseOf(claims formerClaims) lookUse {
	use := lookUse{listed: claims.listed, claimer: map[string]string{}, contested: map[string]bool{}}
	for former := range claims.by {
		if claimer := claims.sole(former); claimer != "" {
			use.claimer[former] = claimer
		} else {
			use.contested[former] = true
		}
	}
	return use
}

func (use lookUse) equal(other lookUse) bool {
	return maps.Equal(use.listed, other.listed) && maps.Equal(use.claimer, other.claimer) && maps.Equal(use.contested, other.contested)
}

// heir is the connection that the entry of a former id goes to, or "": the one that alone claims the id, where no other has taken it over,
// or only one that is itself a former id of this one.
func (use lookUse) heir(looks map[string]connectionLook, former string) string {
	entry, had := looks[former]
	claimer := use.claimer[former]
	if !had || claimer == "" || (entry.Of != "" && entry.Of != claimer && use.claimer[entry.Of] != claimer) {
		return ""
	}
	return claimer
}

// anew says that the entry of a listed connection is that of another, which took it over and is listed too: this one has none yet.
func (use lookUse) anew(looks map[string]connectionLook, connectionID string) bool {
	of := looks[connectionID].Of
	return use.listed[of] && use.listed[connectionID] && of != connectionID
}

// family are the other ids under which the connection has entries, listed ones left out: those are connections of their own.
func (use lookUse) family(looks map[string]connectionLook, connectionID string) []string {
	head := looks[connectionID].Of
	if head == "" || head == ownerlessLook {
		head = connectionID
	}
	var ids []string
	for id, look := range looks {
		if id != connectionID && !use.listed[id] && (id == head || look.Of == head) {
			ids = append(ids, id)
		}
	}
	return ids
}

// take makes look the entry of a connection that had none, and the entries that it is taken over from the connection's. anew says that the
// id was another connection's: two have had it now, so that it goes to no third one.
func (use lookUse) take(looks map[string]connectionLook, connectionID string, look connectionLook, anew bool) {
	look.Of = ""
	looks[connectionID] = look
	if anew {
		entry := look
		entry.Of = ownerlessLook
		looks[connectionID] = entry
	}
	for former := range use.claimer {
		// It may have another name now.
		entry := looks[former]
		entry.Of, entry.Name = "", look.Name
		if use.heir(looks, former) != connectionID || entry != look {
			continue
		}
		for _, id := range append(use.family(looks, former), former) {
			entry = looks[id]
			entry.Of = connectionID
			looks[id] = entry
		}
	}
}

// ownerless are the entries under former ids that go to no connection from now on, and are not marked so: more than one claims the id, or
// the one that does has an entry of its own already, so that it takes nothing over.
func (use lookUse) ownerless(looks map[string]connectionLook) []string {
	var ids []string
	free := func(former string) bool { entry, had := looks[former]; return had && entry.Of == "" }
	for former := range use.contested {
		if free(former) {
			ids = append(ids, former)
		}
	}
	for former, claimer := range use.claimer {
		if _, has := looks[claimer]; has && free(former) {
			ids = append(ids, former)
		}
	}
	return ids
}

func (use lookUse) markOwnerless(looks map[string]connectionLook) {
	for _, former := range use.ownerless(looks) {
		entry := looks[former]
		entry.Of = ownerlessLook
		looks[former] = entry
	}
}

type connectionLooks struct {
	*connectionStore[connectionLook]
	// proposing guards proposed, unsaved and saving, and is held for nothing else than reading and filling them.
	proposing sync.Mutex
	// proposed holds, by plugin, the entries of listed connections that are worn and not saved.
	proposed   map[string]map[string]connectionLook
	unsaved    map[string]unsavedLooks
	saving     map[string]bool
	unreadWait time.Duration
}

// unsavedLooks is what the last list of a plugin left to save: for which list, and the entries beside which there was no room for all of
// it. Until one of the two changes, another try would end the same.
type unsavedLooks struct {
	use  lookUse
	full *map[string]connectionLook
	// asked counts the lists that had something new to save.
	asked uint64
}

func newConnectionLooks(
	logger logging.Logger, storeFn func(pluginID string) (*appstate.ScopedRoot, error), hold func(pluginID string, looks ...map[string]connectionLook),
) *connectionLooks {
	return &connectionLooks{
		connectionStore: newConnectionStore(logger, storeFn, storeKind[connectionLook]{
			file: connectionLooksStoreName, entries: "looks", maxEntries: maxConnectionLooks, maxBytes: maxConnectionLooksBytes,
			encode: func(looks map[string]connectionLook) ([]byte, error) {
				return json.Marshal(connectionLooksFile{Version: connectionLooksVersion, Looks: looks})
			},
			decode: decodeConnectionLooks, notSaved: lookNotSaved, tooMany: tooManyLooks, hold: hold,
		}),
		proposing: sync.Mutex{}, proposed: map[string]map[string]connectionLook{}, unsaved: map[string]unsavedLooks{},
		saving: map[string]bool{}, unreadWait: unreadLooksWait,
	}
}

func lookNotAccepted(sentence string) error {
	return renameError("INVALID_REQUEST", lookNotAcceptedTitle, sentence, nil)
}

func pictureGone() error {
	return lookNotAccepted("The picture is no longer there. Choose it again.")
}

func lookNotSaved(cause error) error {
	if errors.Is(cause, errStoreUnread) {
		return renameError("UNAVAILABLE", lookNotSavedTitle,
			"The identities saved earlier could not be read, so none can be changed now. Check that Omniview's data folder can be read, then try again.", nil)
	}
	return renameError("UNAVAILABLE", lookNotSavedTitle,
		"Omniview could not save the identity in its data folder. Check that the disk has room and that the folder can be written to, then try again.", cause)
}

func tooManyLooks() error {
	return renameError("RESOURCE_LIMIT", "Too many identities", "Omniview keeps at most 32,768 connection identities for one plugin, and there is no room for another. Remove a connection to make room.", nil)
}

// decodeConnectionLooks is decodeConnectionNames for looks: the file as a whole is what this version writes, and an entry that is not a
// look costs what is wrong of that entry and no other: a good hue stays.
func decodeConnectionLooks(data []byte, limit int) (map[string]connectionLook, int, error) {
	if len(data) > limit {
		return nil, 0, errConnectionLooksFile
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var doc struct {
		Version int                        `json:"version"`
		Looks   map[string]json.RawMessage `json:"looks"`
	}
	if err := decoder.Decode(&doc); err != nil {
		return nil, 0, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) || doc.Version != connectionLooksVersion || len(doc.Looks) > maxConnectionLooks {
		return nil, 0, errConnectionLooksFile
	}
	looks := make(map[string]connectionLook, len(doc.Looks))
	leftOut := 0
	for id, raw := range doc.Looks {
		if id == "" || !utf8.ValidString(id) {
			leftOut++
			continue
		}
		var look connectionLook
		var given struct {
			Hue     visuals.Tone `json:"hue"`
			Offered visuals.Tone `json:"offered"`
			Name    string       `json:"name"`
		}
		err := json.Unmarshal(raw, &look)
		_ = json.Unmarshal(raw, &given) // the hue is good or not whatever the rest is
		canonical, refused := canonicalConnectionLook(look.ConnectionLook)
		if err != nil || refused != nil || canonical != look.ConnectionLook || (given.Hue != "" && !slices.Contains(connectionHues[:], given.Hue)) {
			leftOut++
			look = connectionLook{Hue: "", Offered: "", Of: "", Name: "", ConnectionLook: derived.ConnectionLook{Letters: "", Icon: "", Asset: "", Mask: false, Tone: ""}}
		}
		if slices.Contains(connectionHues[:], given.Hue) {
			look.Hue = given.Hue
		}
		look.Offered = ""
		if isLookTone(given.Offered) {
			look.Offered = given.Offered
		}
		look.Name = savedName(given.Name)
		if look.Hue != "" || look.Offered != "" || !look.IsZero() {
			looks[id] = look
		}
	}
	return looks, leftOut, nil
}

func isLookTone(tone visuals.Tone) bool {
	_, err := canonicalConnectionLook(derived.ConnectionLook{Letters: "", Icon: "", Asset: "", Mask: false, Tone: tone})
	return tone != "" && err == nil
}

// savedName is a name as the file has it: none of one that is too long, or that JSON would change.
func savedName(name string) string {
	if len(name) > maxSavedConnectionName || !utf8.ValidString(name) {
		return ""
	}
	return name
}

// canonicalConnectionLook is what a person's choice is kept as, or why it cannot be. Letters, a glyph and an image are one choice: one of
// them at most is set. Letters are kept as upper case, and are held to what a name is held to.
func canonicalConnectionLook(look derived.ConnectionLook) (derived.ConnectionLook, error) {
	faces := 0
	for _, face := range []string{look.Letters, look.Icon, look.Asset} {
		if face != "" {
			faces++
		}
	}
	if faces > 1 || (look.Mask && look.Asset == "") {
		return look, lookNotAccepted("An identity shows letters, a glyph or a picture.")
	}
	if look.Letters != "" {
		letters, err := canonicalConnectionName(look.Letters)
		if err == nil {
			// Composed again: an upper-case letter and its mark may be one character where the lower-case ones were two.
			letters = norm.NFC.String(strings.ToUpper(letters))
		}
		if err != nil || utf8.RuneCountInString(letters) > maxConnectionLetterRunes || uniseg.GraphemeClusterCount(letters) > maxConnectionLetters {
			return look, lookNotAccepted("An identity has two letters at most.")
		}
		look.Letters = letters
	}
	if look.Icon == "" && look.Asset == "" && look.Tone == "" {
		return look, nil
	}
	// The glyph, the image id and the colour are held to what a person's visual rule is held to.
	rule := visuals.Rule{ //nolint:exhaustruct // Only the style is the person's.
		ID: "user/look", Target: visuals.Target{Connection: &visuals.PluginTarget{Plugin: "any"}}, //nolint:exhaustruct // A connection of any plugin.
		Style: visuals.Style{Icon: look.Icon, Asset: look.Asset, Tone: look.Tone, Identity: ""},
	}
	if err := visuals.ValidateRule(rule, visuals.RuleContext{User: true, Assets: nil}); err != nil {
		return look, lookNotAccepted("The glyph, the picture or the color is not one that Omniview knows.")
	}
	return look, nil
}

// entry is what a listed connection is drawn by, and whether that is saved: its own entry, with the proposed hue where it has none, else what
// is proposed for it.
func (use lookUse) entry(kept, proposed map[string]connectionLook, connectionID string) (connectionLook, bool) {
	look, saved := kept[connectionID]
	proposal := proposed[connectionID]
	if !saved || use.anew(kept, connectionID) {
		return proposal, false
	}
	look.Hue = cmp.Or(look.Hue, proposal.Hue)
	return look, true
}

// worn is how each of the connections that a plugin lists is drawn, in their order. A connection without a hue is given one, or takes over
// the look of the one former id that it alone claims. It waits for no disk.
func (l *connectionLooks) worn(pluginID string, displayed []types.Connection, claims formerClaims) []derived.NamedLook {
	out := make([]derived.NamedLook, len(displayed))
	faced := make([]facedConnection, len(displayed))
	offered := make([]visuals.Tone, len(displayed))
	unsaid := make([]bool, len(displayed)) // the name is not the saved one
	l.proposing.Lock()
	defer l.proposing.Unlock()
	// Read with proposing held: the saver installs what it saved before it takes the proposals away, so one of the two is always seen.
	shown := l.current(pluginID)
	var kept map[string]connectionLook
	if shown != nil {
		kept = *shown
	}
	proposed := l.proposed[pluginID]
	use := lookUseOf(claims)
	// What is proposed for a connection that is gone is of no use, and ids that come and go would fill the memory.
	maps.DeleteFunc(proposed, func(id string, _ connectionLook) bool { return !claims.listed[id] })
	missing := false
	for i := range displayed {
		id := displayed[i].ID
		look, saved := use.entry(kept, proposed, id)
		offered[i] = look.Offered
		faced[i] = facedConnection{id: id, name: displayed[i].Name, hue: look.Hue}
		out[i] = derived.NamedLook{Chosen: look.ConnectionLook, Letters: connectionLetters(connectionWords(displayed[i].Name)), Hue: look.Hue}
		name := savedName(displayed[i].Name)
		unsaid[i] = saved && kept[id].Name != name
		// A proposal may be on its way to the disk with the name before this one, also where the file still has this one.
		proposal, ok := proposed[id]
		missing = missing || look.Hue == "" || (ok && proposal.Name != name) || (!ok && unsaid[i])
	}
	if missing {
		if proposed == nil {
			proposed = map[string]connectionLook{}
			l.proposed[pluginID] = proposed
		}
		propose(proposed, formerLooks(kept, use), faced, out)
		for i := range out {
			if proposal, ok := proposed[faced[i].id]; ok || unsaid[i] {
				proposal.Hue = cmp.Or(proposal.Hue, out[i].Hue)
				proposal.Name = savedName(faced[i].name)
				proposed[faced[i].id] = proposal
			}
		}
	}
	for i := range out {
		out[i].Hue = cmp.Or(offered[i], proposed[faced[i].id].Offered, out[i].Hue)
	}
	l.saveLater(pluginID, use, shown, missing)
	return out
}

// saveLater starts the saving of what a list left to save, unless it is known that there is no room for it. fresh says that the list
// proposed something. The caller holds proposing.
func (l *connectionLooks) saveLater(pluginID string, use lookUse, shown *map[string]connectionLook, fresh bool) {
	if len(l.proposed[pluginID]) == 0 && (shown == nil || len(use.ownerless(*shown)) == 0) {
		delete(l.unsaved, pluginID)
		return
	}
	left := l.unsaved[pluginID]
	if fresh || !left.use.equal(use) {
		left = unsavedLooks{use: use, full: nil, asked: left.asked + 1}
		l.unsaved[pluginID] = left
	}
	if l.saving[pluginID] || (left.full != nil && left.full == shown) {
		return
	}
	l.saving[pluginID] = true
	go l.saveProposed(pluginID)
}

// propose gives each connection that has no hue one, in faced, in out and in proposed: with the whole look of its former id where there is
// one in former, else a hue of its own. The caller holds proposing.
func propose(proposed, former map[string]connectionLook, faced []facedConnection, out []derived.NamedLook) {
	for i := range faced {
		if taken, ok := former[faced[i].id]; ok && faced[i].hue == "" && out[i].Chosen.IsZero() {
			proposed[faced[i].id] = taken
			faced[i].hue, out[i].Hue, out[i].Chosen = taken.Hue, taken.Hue, taken.ConnectionLook
		}
	}
	giveConnectionHues(faced)
	for i := range faced {
		if out[i].Hue != "" {
			continue
		}
		out[i].Hue = faced[i].hue
		taken := proposed[faced[i].id]
		taken.Hue = faced[i].hue
		proposed[faced[i].id] = taken
	}
}

// formerLooks are the looks kept under an id that no connection has now, by the one connection that they go to (heir). That connection gets
// a copy: the entry of the former id stays, for a plugin that goes back to it (connection_life_former_ids.go), while there is room.
func formerLooks(kept map[string]connectionLook, use lookUse) map[string]connectionLook {
	out := map[string]connectionLook{}
	for _, former := range slices.Sorted(maps.Keys(use.claimer)) {
		if heir := use.heir(kept, former); heir != "" {
			look := kept[former]
			look.Of = ""
			out[heir] = look
		}
	}
	return out
}

// saveProposed saves what worn proposed for a plugin, and the entries under former ids, as much of it as there is room for. What is not
// saved now stays proposed while its connection is listed, and a later list tries again.
func (l *connectionLooks) saveProposed(pluginID string) {
	for l.saveProposedOnce(pluginID) {
	}
}

// saveProposedOnce saves what is proposed now, and says whether a list proposed something else meanwhile.
func (l *connectionLooks) saveProposedOnce(pluginID string) (again bool) { //nolint:nonamedreturns // Said where the saving ends.
	var left unsavedLooks
	done := false
	defer func() {
		l.proposing.Lock()
		defer l.proposing.Unlock()
		now, ok := l.unsaved[pluginID]
		again = done && ok && now.asked != left.asked && len(l.proposed[pluginID]) != 0
		if !again {
			delete(l.saving, pluginID)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), l.quitWait)
	defer cancel()
	var saved, kept map[string]connectionLook
	_, err := l.change(ctx, pluginID, func(looks map[string]connectionLook) (map[string]connectionLook, bool, error) {
		l.proposing.Lock()
		saved, left = maps.Clone(l.proposed[pluginID]), l.unsaved[pluginID]
		l.proposing.Unlock()
		next := maps.Clone(looks)
		for id, proposal := range saved {
			look, had := next[id]
			if !had || left.use.anew(next, id) {
				left.use.take(next, id, proposal, had)
			} else if look.Hue == "" || look.Name != proposal.Name {
				look.Hue, look.Name = cmp.Or(look.Hue, proposal.Hue), proposal.Name
				next[id] = look
			}
		}
		left.use.markOwnerless(next)
		l.makeRoom(next, looks, left.use)
		kept = next
		return next, !maps.Equal(next, looks), nil
	})
	if err != nil {
		if !errors.Is(err, errStoreStopped) {
			l.logger.Warnw(context.Background(), "the colors given to connections could not be saved; they are tried again with the next list",
				"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
		}
		return false
	}
	done = true
	l.proposing.Lock()
	defer l.proposing.Unlock()
	all := len(left.use.ownerless(kept)) == 0
	for id, proposal := range saved {
		if _, ok := kept[id]; !ok {
			all = false
		} else if l.proposed[pluginID][id] == proposal {
			delete(l.proposed[pluginID], id)
		}
	}
	if now, ok := l.unsaved[pluginID]; ok && !all && now.asked == left.asked {
		now.full = l.current(pluginID)
		l.unsaved[pluginID] = now
	}
	return false // The deferred look at the proposals says it.
}

// makeRoom takes entries out of looks until they are few and small enough to save: first the copies under former ids, then the hues of
// connections that are not listed, a source that lists other connections every day would fill the file, and last the hues of listed ones
// that are not in saved yet. What a person chose for a connection stays. The rest may still be too much, which the save refuses.
func (l *connectionLooks) makeRoom(looks, saved map[string]connectionLook, use lookUse) {
	size := len(`{"version":1,"looks":{}}`)
	for id, look := range looks {
		size += lookSize(id, look)
	}
	spare := []func(id string) bool{
		func(id string) bool { _, stands := looks[looks[id].Of]; return stands && !use.listed[id] },
		func(id string) bool { return !use.listed[id] && looks[id].IsZero() && looks[id].Offered == "" },
		func(id string) bool {
			_, had := saved[id]
			return !had && looks[id].IsZero() && looks[id].Offered == ""
		},
	}
	fits := func() bool { return len(looks) <= l.kind.maxEntries && size <= l.maxFileBytes }
	if fits() {
		return
	}
	ids := slices.Sorted(maps.Keys(looks))
	for _, spared := range spare {
		for _, id := range ids {
			if fits() {
				return
			}
			if _, there := looks[id]; there && spared(id) {
				size -= lookSize(id, looks[id])
				delete(looks, id)
			}
		}
	}
}

// lookSize is the bytes of an entry in the file, with a comma.
func lookSize(id string, look connectionLook) int {
	size := jsonTextSize(id) + len(`:{},`)
	fields := 0
	for _, field := range [...]struct{ name, value string }{
		{"hue", string(look.Hue)}, {"offered", string(look.Offered)}, {"of", look.Of}, {memberName, look.Name}, {"letters", look.Letters}, {"icon", look.Icon}, {"asset", look.Asset}, {"tone", string(look.Tone)},
	} {
		if field.value != "" {
			size += len(`"":`) + len(field.name) + jsonTextSize(field.value)
			fields++
		}
	}
	if look.Mask {
		size += len(`"mask":true`)
		fields++
	}
	return size + max(fields-1, 0)
}

// jsonTextSize is the bytes of a text as encoding/json writes it, with its quotes.
func jsonTextSize(text string) int {
	const short, long = 2, 6
	size := len(`""`)
	for _, r := range text {
		switch {
		case r == '"' || r == '\\' || r == '\b' || r == '\f' || r == '\n' || r == '\r' || r == '\t':
			size += short
		case r < ' ' || r == '<' || r == '>' || r == '&' || r == '\u2028' || r == '\u2029':
			size += long
		default:
			size += utf8.RuneLen(r)
		}
	}
	return size
}

// lookChoice makes a new choice, and a new offered color, of what is kept, or says why there is none.
type lookChoice func(was connectionLook) (connectionLook, error)

// choose keeps what a person chose for a connection that is listed, under all of its ids. The hue stays, whatever is chosen or reset.
func (l *connectionLooks) choose(
	ctx context.Context, pluginID, connectionID string, use func() lookUse, stored func(asset string) bool, choose lookChoice,
) (bool, error) {
	return l.change(ctx, pluginID, func(looks map[string]connectionLook) (map[string]connectionLook, bool, error) {
		used := use()
		if !used.listed[connectionID] {
			return nil, false, apperror.ConnectionNotFound(pluginID, connectionID)
		}
		look, kept := looks[connectionID]
		kept = kept && !used.anew(looks, connectionID)
		l.proposing.Lock()
		proposal := l.proposed[pluginID][connectionID]
		l.proposing.Unlock()
		if !kept {
			look = proposal
		} else if look.Hue == "" {
			look.Hue = proposal.Hue
		}
		chosen, err := choose(look)
		if err != nil || chosen == look {
			return nil, false, err
		}
		next := maps.Clone(looks)
		if kept {
			next[connectionID] = look
		} else {
			used.take(next, connectionID, look, used.anew(looks, connectionID))
		}
		for _, id := range append(used.family(next, connectionID), connectionID) {
			entry := next[id]
			entry.Hue, entry.Offered, entry.ConnectionLook = look.Hue, chosen.Offered, chosen.ConnectionLook
			next[id] = entry
		}
		l.makeRoom(next, looks, used)
		// Held before it is looked for, so that the store does not collect it in between.
		l.holding(pluginID, looks, next)
		if chosen.Asset != "" && !stored(chosen.Asset) {
			l.holding(pluginID, looks)
			return nil, false, pictureGone()
		}
		return next, true, nil
	})
}

// chosen is what a person chose for a connection, saved or about to be.
func (l *connectionLooks) chosen(pluginID, connectionID string, use lookUse) derived.ConnectionLook {
	l.proposing.Lock()
	defer l.proposing.Unlock()
	kept := l.of(pluginID)
	if look, ok := kept[connectionID]; ok && !use.anew(kept, connectionID) {
		return look.ConnectionLook
	}
	return l.proposed[pluginID][connectionID].ConnectionLook
}

// forget is connectionStore.forget, for what is proposed too and for every id of the connection.
func (l *connectionLooks) forget(pluginID, connectionID string, use lookUse) {
	kept := l.of(pluginID)
	l.proposing.Lock()
	delete(l.proposed[pluginID], connectionID)
	l.proposing.Unlock()
	ids := []string{connectionID}
	if !use.anew(kept, connectionID) {
		ids = append(ids, use.family(kept, connectionID)...)
	}
	for former := range use.claimer {
		if use.heir(kept, former) == connectionID {
			ids = append(append(ids, former), use.family(kept, former)...)
		}
	}
	for _, id := range ids {
		l.connectionStore.forget(pluginID, id)
	}
}

// erase is connectionStore.erase, for what is proposed and for the pictures too.
func (l *connectionLooks) erase(pluginID string) error {
	l.proposing.Lock()
	delete(l.proposed, pluginID)
	delete(l.unsaved, pluginID)
	l.proposing.Unlock()
	err := l.connectionStore.erase(pluginID)
	if err == nil {
		l.holding(pluginID)
	}
	return err
}

// keep is told every look that the file has, before a change of it and after: the image store keeps their images, and the visual store draws
// by the last of them the connections that no plugin lists.
func (i *connectionIdentities) keep(pluginID string, looks ...map[string]connectionLook) {
	i.holdPictures(pluginID, looks...)
	if i.book.visuals == nil {
		return
	}
	var saved []derived.NamedInput
	if len(looks) != 0 {
		last := looks[len(looks)-1]
		saved = make([]derived.NamedInput, 0, len(last))
		for id, look := range last {
			letters := ""
			if look.Name != "" {
				letters = connectionLetters(connectionWords(look.Name))
			}
			worn := derived.NamedLook{Chosen: look.ConnectionLook, Letters: letters, Hue: cmp.Or(look.Offered, look.Hue)}
			saved = append(saved, derived.NamedInput{ID: id, Name: look.Name, Labels: nil, Look: worn})
		}
	}
	i.book.visuals.SetSavedLooks(pluginID, saved)
}

// holdPictures has the image store keep the images that looks refer to.
func (i *connectionIdentities) holdPictures(pluginID string, looks ...map[string]connectionLook) {
	if i.book.visuals == nil {
		return
	}
	var ids []string
	for _, kept := range looks {
		for _, look := range kept {
			if look.Asset != "" {
				ids = append(ids, look.Asset)
			}
		}
	}
	i.book.visuals.HoldAssets(visualassets.LooksRoot+":"+pluginID, ids)
}

// KeepConnectionPictures reads the looks of every installed plugin and has the image store keep their pictures, those of plugins that do
// not start too; until then the store collects nothing. Called once, before a plugin starts. A file that is not one is moved aside, as a
// plugin's start does. When one is moved aside or cannot be read, the store collects nothing until a read, one each unreadWait, finds none
// that is so.
func KeepConnectionPictures(ctrl Controller, plugins *appstate.ScopedRoot) error {
	implementation, ok := ctrl.(*controller)
	if !ok || implementation.visuals == nil {
		return errors.New("connection pictures are kept by the host's resource controller")
	}
	err := implementation.identities.looks.holdSaved(plugins)
	if err != nil {
		time.AfterFunc(implementation.identities.looks.unreadWait, func() { _ = KeepConnectionPictures(ctrl, plugins) })
		return err
	}
	implementation.visuals.HoldAssets(visualassets.LooksRoot, nil)
	return nil
}

// holdSaved has the image store keep the pictures of every plugin whose looks no start has read.
func (l *connectionLooks) holdSaved(plugins *appstate.ScopedRoot) error {
	entries, err := plugins.ReadDir(".")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var failed error
	for _, entry := range entries {
		if entry.IsDir() {
			failed = errors.Join(failed, l.holdSavedOf(plugins, entry.Name()))
		}
	}
	return failed
}

func (l *connectionLooks) holdSavedOf(plugins *appstate.ScopedRoot, pluginID string) error {
	// With the lock of a plugin that the host has heard of: what its start reads and holds is newer than this.
	if p := l.existing(pluginID); p != nil {
		if err := l.lockFor(p, "the pictures of its connections"); err != nil {
			return err
		}
		defer p.release()
		if p.shown.Load() != nil {
			return nil
		}
	}
	name := pluginID + "/store/" + l.kind.file
	data, found, err := readStoredEntries(plugins, name, l.maxFileBytes)
	if err != nil || !found {
		return err
	}
	looks, _, err := l.kind.decode(data, l.maxFileBytes)
	if err != nil {
		_, moveErr := plugins.Quarantine(name)
		return errors.Join(err, moveErr)
	}
	l.holding(pluginID, looks)
	return nil
}

// lookClaims is what the connections of a plugin say of the ids they had before: also those that a person removed, which the plugin lists.
func (i *connectionIdentities) lookClaims(pluginID string) formerClaims {
	i.book.generations.pluginsMu.RLock()
	states, _ := i.book.generations.statesFormerIDsLocked(pluginID)
	i.book.generations.pluginsMu.RUnlock()
	own := i.book.profileNative.of(pluginID)
	known := make(map[string]bool, len(own))
	for at := range own {
		known[own[at].ID] = true
	}
	connections := slices.Clip(own)
	for _, connection := range i.book.getConnections(pluginID) {
		if !known[connection.ID] {
			connections = append(connections, connection)
		}
	}
	return claimsOfFormerIDs(connections, states)
}

// forgetLook is what the removal of a connection does: its look goes under every id, or a connection that comes back would take it. claims
// are those from before the removal: the host's list may be without the connection already, and has those that a person added.
func (i *connectionIdentities) forgetLook(pluginID, connectionID string, claims formerClaims) {
	claims.listed = maps.Clone(claims.listed)
	for _, connection := range i.book.getConnections(pluginID) {
		claims.listed[connection.ID] = true
	}
	i.looks.forget(pluginID, connectionID, lookUseOf(claims))
}

// style gives the visual store the list of a plugin's connections as a window reads it. The caller holds syncMu.
func (i *connectionIdentities) style(pluginID string, displayed []types.Connection) {
	if i.book.visuals == nil {
		return
	}
	inputs := visualConnections(displayed)
	for at, look := range i.looks.worn(pluginID, displayed, i.lookClaims(pluginID)) {
		inputs[at].Look = look
	}
	i.book.visuals.SetConnections(pluginID, inputs)
}

// restyle tells every window how the connections of a plugin look now.
func (i *connectionIdentities) restyle(pluginID string) {
	i.book.syncMu.Lock()
	defer i.book.syncMu.Unlock()
	i.style(pluginID, i.book.displayed(pluginID, i.book.getConnections(pluginID)))
}

// ConnectionLookState is what an editor of a connection's look starts from.
type ConnectionLookState struct {
	// Name is the name the person gave the connection, empty for none: what SetIdentity compares.
	Name string `json:"name,omitempty"`
	// Look is what the person chose, and Src is the address of its image.
	Look derived.ConnectionLook `json:"look"`
	Src  string                 `json:"src,omitempty"`
	// Default is how the connection is drawn when nothing is chosen, under the name that was asked about.
	Default *derived.VisualStyle `json:"default"`
	// Revision is another for every other Look: what SetIdentity compares.
	Revision string `json:"revision"`
}

// Look answers what a person chose for a connection, and how it is drawn without that under name, or under the source's own
// name when name is empty.
func (i *connectionIdentities) Look(ctx context.Context, pluginID, connectionID, name string) (ConnectionLookState, error) {
	ctx, end := h3StartOperation(ctx, "resource.GetConnectionLook", attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
	state := ConnectionLookState{}                                                                                   //nolint:exhaustruct // Filled when the call is admitted.
	err := i.withLook(ctx, "resource.GetConnectionLook", pluginID, connectionID, func(context.Context) (err error) { //nolint:nonamedreturns // state is the answer.
		state, err = i.lookState(pluginID, connectionID, name)
		return err
	})
	end(&err)
	return state, err
}

func (i *connectionIdentities) lookState(pluginID, connectionID, name string) (ConnectionLookState, error) {
	var none ConnectionLookState
	listed := i.book.getConnections(pluginID)
	at := slices.IndexFunc(listed, hasID(connectionID))
	if at < 0 || i.book.visuals == nil {
		return none, apperror.ConnectionNotFound(pluginID, connectionID)
	}
	if name == "" {
		name = listed[at].Name
	}
	if len(name) > maxConnectionNameBytes {
		return none, nameNotAccepted("A connection name is 120 characters at most.")
	}
	look, src, style, found := i.book.visuals.ConnectionDefault(pluginID, connectionID, name, connectionLetters(connectionWords(name)))
	if !found {
		return none, apperror.ConnectionNotFound(pluginID, connectionID)
	}
	return ConnectionLookState{Name: i.names.of(pluginID)[connectionID], Look: look, Src: src, Default: style, Revision: lookRevision(look)}, nil
}

// OfferTone hands over a color that a plugin kept for a connection before the host did, and says whether the host took it: the first one it
// is offered. It is no choice of a person's: what they choose here and every rule, of theirs or of a pack, stand over it, also later ones.
func (i *connectionIdentities) OfferTone(ctx context.Context, pluginID, connectionID string, tone visuals.Tone) (bool, error) {
	ctx, end := h3StartOperation(ctx, "resource.OfferConnectionTone", attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
	taken := false
	err := i.withLook(ctx, "resource.OfferConnectionTone", pluginID, connectionID, func(ctx context.Context) error {
		if !isLookTone(tone) {
			return lookNotAccepted("The color is not one that Omniview knows.")
		}
		var err error
		taken, err = i.chooseLook(ctx, pluginID, connectionID, func(was connectionLook) (connectionLook, error) {
			was.Offered = cmp.Or(was.Offered, tone)
			return was, nil
		})
		if taken {
			i.restyle(pluginID)
		}
		return err
	})
	end(&err)
	return taken, err
}

// withLook does what a window asks of the look of a connection, once the call is admitted. A failure is told as any other of a resource.
func (i *connectionIdentities) withLook(ctx context.Context, operation, pluginID, connectionID string, do func(ctx context.Context) error) error {
	ctx, err := i.book.generations.admit(ctx, operation, invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil})
	if err != nil {
		return err
	}
	if connectionID == "" || !utf8.ValidString(connectionID) {
		err = lookNotAccepted("A connection ID is required.")
	} else {
		err = do(ctx)
	}
	if err != nil { // as in RenameConnection: what took effect says so
		finishResource(ctx, &err)
	}
	return err
}

// chooseLook keeps a choice for a connection. The caller tells the windows.
func (i *connectionIdentities) chooseLook(
	ctx context.Context, pluginID, connectionID string, choose lookChoice,
) (bool, error) {
	if err := i.running(pluginID); err != nil {
		return false, err
	}
	use := func() lookUse { return lookUseOf(i.lookClaims(pluginID)) }
	changed, err := i.looks.choose(ctx, pluginID, connectionID, use, i.stored, choose)
	if errors.Is(err, errStoreStopped) {
		return false, pluginRestarting(pluginID)
	}
	return changed, err
}

func (i *connectionIdentities) stored(asset string) bool {
	return i.book.visuals != nil && i.book.visuals.HasAsset(asset)
}
