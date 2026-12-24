package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The bindings of a plugin's connections (credential_binding.go) are kept in the host's credential records, through the one
// door to a plugin's records (CredentialRecords.OwnerView), as records of a kind of their own (credentialstore.KindBinding). They
// are sealed with the credentials they name, they are unreadable while the store cannot be read, and they are erased with the
// plugin: by its uninstall, and by the settlement of an erasure that the uninstall owed.
//
// The record. One record holds every binding of one connection of one plugin:
//
//	id        "bind-" and 48 lowercase hexadecimal digits of the SHA-256 of the plugin's ID and the connection's ID: the same record
//	          for the same connection whatever is bound to it, and no record of another kind or owner under that id
//	owner     the plugin
//	Meta      one entry, format "1": the layout of the record. A record of another layout is not read, and not changed
//	secret    sealed with the record: u8 layout, 1 | u16 connection length | connection | u8 slot count, 1 to 32 |
//	          for each slot, in byte order of the names: u8 name length | name | u8 credential length | credential ID
//
// The pin. A slot whose binding has been used by a consumer that reported a target is pinned to that target (credential_pin.go), and the
// pin is part of the record. A record that holds a pin is in format "2", whose layout is the one above with the pin of each slot after
// its credential ID: u8 origin count, 0 to 32 | for each origin, in byte order: u16 length | origin. A record that holds none is in
// format "1", byte for byte as it was before pins existed. So a host that does not know format "2" reads every binding that has no pin
// as it always did, and reads a pinned one as a record of a layout that it does not know, which it has always been able to meet: the
// start of that connection is refused as one that cannot be told what it is bound to, the record is not changed, and the other
// connections of the plugin and every other record of the store are read as before. A person who binds or clears the connection on that
// host writes it in format "1", with no pin, which is what it means for a person to bind a connection again.
//
// What names a connection or a slot is in the secret and not in Meta, which the store cannot wipe and which a dump may show; the
// secret holds no material and no reference, only the ids of what is bound to what. A connection with no binding has no record,
// and the store holds nothing for a host that never bound one: the first binding makes the store file, as the first credential
// does.
//
// What the store file says of a record in the clear (credentialstore, format.go): its id, its owner and its kind. So anyone who has the file
// sees, for each record of bindings, the plugin and a digest, and the number of them; and anyone who has the ID of a connection can make the
// digest of the plugin and the connection (bindingRecordID) and see whether a record of that connection's bindings is there, which is how a
// start is decided while the key is not available (credential_binding.go, startWithoutTheKey). The connection's ID is not in the clear, and
// neither are the slots and the credentials that it is bound to: they are in the secret, which only the key opens.
//
// What is read. A plugin's records are read once for each run of the host, all of them, before the first start of one of its
// connections asks what the connection is bound to and before the first change of one (readBindings), and are kept in the table that
// a start reads (credentialBinds.desired). A start never makes the read: the controller asks for it before it registers the start
// (resource.CredentialBinder), so that no start reads a table that was not read and no store call is made under a connection's
// registration. What a read could not tell is not guessed at. A record that the host holds and cannot read (another layout, a damaged
// secret, or the record of another connection than its id says) is remembered by its id, which is a function of the plugin and the
// connection, and the start of that connection is refused; a store that cannot be read is an error, and every start of the plugin's
// connections is refused, but for a store whose key is not available: there each start is decided for its connection from the clear index
// of the file, which is provisional and installs nothing in the table (credential_binding.go, startWithoutTheKey). A store with no file has
// nothing bound, and is read as such; and so is a plugin whose erasure is owed, for what the records hold is the previous installation's, and
// the door refuses it.

const (
	// bindingFormat is the layout of a record that holds no pin, in its meta and in its secret.
	bindingFormat = "1"
	// bindingMetaFormat is the one key of the meta of a record.
	bindingMetaFormat = "format"
	// bindingSecretLayout is the first byte of the secret of a record that holds no pin.
	bindingSecretLayout byte = 1
	// bindingFormatPinned and bindingSecretPinned are the layout of a record that holds the pin of at least one slot, in its meta and in
	// its secret.
	bindingFormatPinned      = "2"
	bindingSecretPinned byte = 2
	// maxPinOrigins and maxPinOriginBytes are the SDK's limits of the claims of a target (at most 32 of at most 512 bytes), which the
	// host cannot import: a pin is made of the claims of a target that the SDK admitted.
	maxPinOrigins     = 32
	maxPinOriginBytes = 512
	// bindingIDPrefix and bindingIDBytes make the id of a record: the prefix, and that many bytes of the digest in hexadecimal.
	// The prefix holds a character that the id of a credential (26 letters and digits) never has, so that the two never meet.
	bindingIDPrefix = "bind-"
	bindingIDBytes  = 24
	// bindingIDDigits is the number of hexadecimal digits that follow the prefix.
	bindingIDDigits = 2 * bindingIDBytes
	// bindingIDDomain is hashed in front of the plugin and the connection, so that the digest means this and nothing else.
	bindingIDDomain = "omniview-credential-binding"
	// maxBindingConnectionBytes is the longest connection ID that a bind remembers a revision for (credentialhost's limit).
	maxBindingConnectionBytes = 4096
	// bindingLenSize8 and bindingLenSize16 are the sizes of the lengths in the secret.
	bindingLenSize8  = 1
	bindingLenSize16 = 2
)

// validBindingConnection says whether the text can name a connection of a binding: the registry of a bind refuses any other.
func validBindingConnection(connection string) bool {
	return connection != "" && len(connection) <= maxBindingConnectionBytes && utf8.ValidString(connection)
}

// bindingRecordID is the id of the record that holds the bindings of the plugin's connection.
func bindingRecordID(pluginID, connectionID string) string {
	sum := sha256.Sum256([]byte(bindingIDDomain + "\x00" + pluginID + "\x00" + connectionID))
	return bindingIDPrefix + hex.EncodeToString(sum[:bindingIDBytes])
}

// bindingRecordIDShaped says whether the id has the shape of one that bindingRecordID makes: the prefix, and then as many digits of lower case
// hexadecimal as the digest has. It says nothing of whose it is, which only the plugin and the connection tell.
func bindingRecordIDShaped(id string) bool {
	if len(id) != len(bindingIDPrefix)+bindingIDDigits || id[:len(bindingIDPrefix)] != bindingIDPrefix {
		return false
	}
	for i := len(bindingIDPrefix); i < len(id); i++ {
		if c := id[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// encodeBindingSecret is the secret of the record of a connection that is bound to slots, which must hold at least one and at
// most maxCredentialSources, each named and bound to a credential, a name and an ID of less than 256 bytes (a slot's name has at
// most 128, and the ID of a credential is 26 characters), and the pins of those of them that are pinned. A secret with no pin is in
// the first layout, and one with a pin is in the second, with the pin of every slot after its credential (appendBindingPin).
func encodeBindingSecret(connection string, slots map[string]credentialhost.CredentialID, pins bindingPins) []byte {
	names := slices.Sorted(maps.Keys(slots))
	layout := bindingSecretLayout
	if len(pins) != 0 {
		layout = bindingSecretPinned
	}
	size := bindingLenSize8 + bindingLenSize16 + len(connection) + bindingLenSize8
	for _, name := range names {
		size += bindingLenSize8 + len(name) + bindingLenSize8 + len(slots[name])
		if layout == bindingSecretPinned {
			size += bindingLenSize8
			for _, origin := range pins[name] {
				size += bindingLenSize16 + len(origin)
			}
		}
	}
	out := make([]byte, 0, size)
	out = append(out, layout)
	out = binary.BigEndian.AppendUint16(out, uint16(len(connection))) //nolint:gosec // G115: a connection has at most maxBindingConnectionBytes bytes.
	out = append(out, connection...)
	out = append(out, byte(len(names))) //nolint:gosec // G115: a connection has at most maxCredentialSources bindings.
	for _, name := range names {
		id := slots[name]
		out = append(out, byte(len(name))) //nolint:gosec // G115: a name is shorter than 256 bytes.
		out = append(out, name...)
		out = append(out, byte(len(id))) //nolint:gosec // G115: an ID is shorter than 256 bytes.
		out = append(out, id...)
		if layout == bindingSecretPinned {
			out = appendBindingPin(out, pins[name])
		}
	}
	return out
}

// appendBindingPin writes the pin of one slot in the second layout: its origins, counted, each with its length.
func appendBindingPin(out []byte, pin bindingPin) []byte {
	out = append(out, byte(len(pin))) //nolint:gosec // G115: a pin has at most maxPinOrigins origins.
	for _, origin := range pin {
		out = binary.BigEndian.AppendUint16(out, uint16(len(origin))) //nolint:gosec // G115: an origin has at most maxPinOriginBytes bytes.
		out = append(out, origin...)
	}
	return out
}

// connectionBindings is what the record of one connection holds: the connection, the credential that each of its slots is bound to
// and the pin of each slot that is pinned (none when no slot is).
type connectionBindings struct {
	connection string
	slots      map[string]credentialhost.CredentialID
	pins       bindingPins
}

// decodeBindingSecret reads the secret of a record, and is strict: it is a secret that encodeBindingSecret could have made, and
// nothing else is. A secret in the second layout holds a pin, and one in the first holds none. The connection, the slots and the pins
// are copies, so the secret may be wiped.
func decodeBindingSecret(secret []byte) (connectionBindings, bool) {
	none := connectionBindings{connection: "", slots: nil, pins: nil}
	cur := storedCursor{b: secret, bad: false}
	layout := cur.u8()
	connection := string(cur.take(bindingU16(&cur)))
	count := cur.u8()
	if cur.bad || (layout != int(bindingSecretLayout) && layout != int(bindingSecretPinned)) || !validBindingConnection(connection) ||
		count == 0 || count > maxCredentialSources {
		return none, false
	}
	slots := make(map[string]credentialhost.CredentialID, count)
	pins := make(bindingPins)
	previous := ""
	for range count {
		name := string(cur.take(cur.u8()))
		id := credentialhost.CredentialID(cur.take(cur.u8()))
		pin, readable := readBindingPin(&cur, layout == int(bindingSecretPinned))
		if cur.bad || name == "" || id == "" || !readable || (len(slots) > 0 && name <= previous) {
			return none, false
		}
		previous = name
		slots[name] = id
		if pin != nil {
			pins[name] = pin
		}
	}
	if cur.bad || len(cur.b) != 0 || (layout == int(bindingSecretPinned) && len(pins) == 0) {
		return none, false
	}
	if len(pins) == 0 {
		pins = nil
	}
	return connectionBindings{connection: connection, slots: slots, pins: pins}, true
}

// readBindingPin reads the pin of one slot from the cursor of a secret in the second layout, and none from one in the first. It is
// strict as the rest of the secret is: its origins are in the canonical form that the SDK admits for a target, in byte order and
// each once, so that what it reads is what a target compares with. It says no for a pin that encodeBindingSecret could not have made.
func readBindingPin(cur *storedCursor, present bool) (bindingPin, bool) {
	if !present {
		return nil, true
	}
	count := cur.u8()
	if cur.bad || count > maxPinOrigins {
		return nil, false
	}
	var pin bindingPin
	for range count {
		size := bindingU16(cur)
		origin := string(cur.take(size))
		if cur.bad || size == 0 || size > maxPinOriginBytes || (len(pin) > 0 && origin <= pin[len(pin)-1]) {
			return nil, false
		}
		if claim, err := credential.Origin(origin); err != nil || claim.Value != origin {
			return nil, false
		}
		pin = append(pin, origin)
	}
	return pin, true
}

// bindingU16 reads a length of two bytes from the cursor, as storedCursor reads one of one byte and one of four.
func bindingU16(cur *storedCursor) int {
	if b := cur.take(bindingLenSize16); len(b) == bindingLenSize16 {
		return int(binary.BigEndian.Uint16(b))
	}
	return 0
}

// slotAccepts says whether the slot that the declarations define takes a credential of the type. A slot takes exact type IDs
// and no other: no subtype is guessed at, and who issued a lease is not looked at (credential_binding.go).
func slotAccepts(inventory credential.Inventory, slot, typeID string) bool {
	return slices.ContainsFunc(inventory.Slots, func(declared credential.Slot) bool {
		return declared.Name == slot && slices.Contains(declared.Accepts, typeID)
	})
}

// slotDeclared says whether the declarations define a slot of the name.
func slotDeclared(inventory credential.Inventory, slot string) bool {
	return slices.ContainsFunc(inventory.Slots, func(declared credential.Slot) bool { return declared.Name == slot })
}

// credentialFinding says what the host found when it read the record under a credential's id.
type credentialFinding uint8

const (
	// credentialGone: there is no such credential: no record is held under the id, or the one that is is not one that this host reads (it
	// is in another layout, is not a credential, or is a recipe whose secret cannot be read), so that it can be bound to nothing.
	credentialGone credentialFinding = iota
	// credentialStored: a credential that a person entered.
	credentialStored
	// credentialRecipe: the recipe of a credential that a plugin issues (credential_issued.go).
	credentialRecipe
	// credentialDamaged: the record is there and fails authentication, so that nothing is known of it but its id.
	credentialDamaged
)

// hostCredential is what the host's record of a credential says of it, from its metadata (and, for a recipe, its secret, which holds
// the names of its inputs): what a binding, and the input of a recipe, are checked against. It holds no material.
type hostCredential struct {
	finding credentialFinding
	typeID  string
	// recipe is what the record of a recipe says, and is zero for any other finding.
	recipe issuedMeta
}

// credentialAt reads the host's record of the credential under the id, and says what it is: one read of the store, by id. The material
// that the read decrypts is wiped at once and never leaves it. A store that cannot be read is the error that it answered with: the
// credential's own state is no failure.
func credentialAt(ctx context.Context, view *OwnerRecords, id credentialhost.CredentialID) (hostCredential, error) {
	var none issuedMeta
	gone := hostCredential{finding: credentialGone, typeID: "", recipe: none}
	record, err := view.Get(ctx, string(id))
	switch {
	case errors.Is(err, credentialstore.ErrNotFound), errors.Is(err, credentialstore.ErrInvalid):
		return gone, nil
	case errors.Is(err, credentialstore.ErrRecordDamaged):
		return hostCredential{finding: credentialDamaged, typeID: "", recipe: none}, nil
	case err != nil:
		return gone, err
	}
	defer record.Wipe()
	if meta, ok := decodeStoredMeta(record.Kind, record.Meta); ok {
		return hostCredential{finding: credentialStored, typeID: meta.typeID, recipe: none}, nil
	}
	recipe, issued := decodeIssuedMeta(record.Kind, record.Meta)
	if !issued {
		return gone, nil
	}
	var readable bool
	if recipe.parameters, recipe.inputs, readable = decodeIssuedSecret(record.Secret(), recipe.parameterCount, recipe.inputCount); !readable {
		return gone, nil
	}
	return hostCredential{finding: credentialRecipe, typeID: recipe.typeID, recipe: recipe}, nil
}

// bindingsAdmitted says whether every credential that a set binds is one that the host has, of a type that its slot takes, by what the
// store says now, and, for a recipe, whose issuer still declares what it was made for, the names of its inputs included. A credential that
// is gone is a no: the start that asked is refused, and is not started on the set that was attached before. A credential that fails
// authentication is not a no, and is told apart: the error is credentialstore.ErrRecordDamaged, for the start to be refused as one whose
// credential is damaged. A recipe whose issuer plugin is not running is not a no either: the error is ErrCredentialIssuerNotBound, for
// the start to be refused as one whose issuer is unavailable, which a no of another credential of the set takes the place of. A store
// that cannot be read says nothing of the credentials: the error that it answered with comes back, for the start to be refused as one
// that cannot read it. Only the credentials that the set names are read (at most maxCredentialSources, one read each), and no other: the
// host holds the credentials of every plugin, and a start reads none that is not its own.
func (pm *pluginManager) bindingsAdmitted(
	ctx context.Context, stored *StoredCredentials, inventory credential.Inventory, desired map[string]credentialhost.CredentialID,
) (bool, error) {
	view, err := stored.records.HostView(ctx)
	if err != nil {
		return false, err
	}
	admitted, issuerDown := true, false
	for slot, id := range desired {
		found, readErr := credentialAt(ctx, view, id)
		switch {
		case readErr != nil:
			return false, readErr
		case found.finding == credentialDamaged:
			return false, credentialstore.ErrRecordDamaged
		case found.finding == credentialGone || !slotAccepts(inventory, slot, found.typeID):
			admitted = false
			continue
		case found.finding == credentialStored:
			continue
		}
		switch process, bound := pm.credentialBinds.processOf(found.recipe.issuerPlugin); {
		case !bound:
			issuerDown = true
		default:
			// The issuer renamed an input and kept their number: it serves no recipe that names the old one, which every lease would be
			// refused for, so that the start is refused as well.
			if declared, declares := issuerDeclared(process.declarations, found.recipe.issuer); !declares || !recipeServed(process, declared, found.recipe) {
				admitted = false
			}
		}
	}
	switch {
	case !admitted:
		return false, nil
	case issuerDown:
		return false, ErrCredentialIssuerNotBound
	}
	return true, nil
}

// errBindingsMoved says that a read of the plugin's bindings, or a change of them, was overtaken: an uninstall dropped the table, or
// a change was applied to it, between the moment the read or the change looked at it and the moment it put what it made.
var errBindingsMoved = errors.New("plugin: the bindings of the plugin moved")

const (
	// bindingReadAttempts is how many times a read of the plugin's records starts again when it was overtaken.
	bindingReadAttempts = 3
	// bindingChangeAttempts is how many times a change starts again when it was overtaken.
	bindingChangeAttempts = 3
)

// bindingRecord is what the host found when it read the record under an id.
type bindingRecord uint8

const (
	// bindingRecordGone: there is no such record (any more).
	bindingRecordGone bindingRecord = iota
	// bindingRecordRead: the record holds the bindings of a connection, and they were read.
	bindingRecordRead
	// bindingRecordUnreadable: the record is there and this host cannot read it: another layout, a secret that is not one that
	// encodeBindingSecret could have made, or the record of another connection than the one its id is made for.
	bindingRecordUnreadable
	// bindingRecordDamaged: the record is there and fails authentication, so that nothing of it is known. It is unreadable all
	// the same, and the start of its connection is refused as one whose record is damaged, which a person can remove (the change of
	// the connection's binding removes it) and not as one that needs a credential.
	bindingRecordDamaged
)

// bindingsRead says whether the table holds the plugin's bindings as the records have them.
func (b *credentialBinds) bindingsRead(pluginID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, read := b.read[pluginID]
	return read
}

// marks is how many times the plugin's table was dropped, by its uninstall or by a reset of the whole store, and how many times it was
// changed. A read or a change takes them before it looks at the records, and gives them back with what it made: the table is changed
// only if they are what they were.
func (b *credentialBinds) marks(pluginID string) (uint64, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dropped[pluginID] + b.reset, b.changed[pluginID]
}

// unreadableLocked says whether the host holds a record of the plugin's connection that it could not read. Caller holds mu.
func (b *credentialBinds) unreadableLocked(pluginID, connectionID string) bool {
	if len(b.read[pluginID]) == 0 {
		return false
	}
	_, unreadable := b.read[pluginID][bindingRecordID(pluginID, connectionID)]
	return unreadable
}

func (b *credentialBinds) unreadable(pluginID, connectionID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.unreadableLocked(pluginID, connectionID)
}

// damagedLocked says whether the host holds a record of the plugin's connection that fails authentication. Caller holds mu.
func (b *credentialBinds) damagedLocked(pluginID, connectionID string) bool {
	return b.read[pluginID][bindingRecordID(pluginID, connectionID)] == bindingRecordDamaged
}

func (b *credentialBinds) damaged(pluginID, connectionID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.damagedLocked(pluginID, connectionID)
}

// knownLocked says whether the table can be asked what the plugin's connection is bound to: the plugin's records were read, and the
// connection's is not one that could not be. Caller holds mu.
func (b *credentialBinds) knownLocked(pluginID, connectionID string) bool {
	_, read := b.read[pluginID]
	return read && !b.unreadableLocked(pluginID, connectionID)
}

// attachableLocked says whether the attach of the start of the plugin's connection may be made: the table holds what the connection is bound
// to (knownLocked), or the start decided, from the clear index of a store that could not be opened with its key, that the connection has no
// record of bindings (provisional), which only the plugin's bindings not being read allows: a grant is not made once they are, and is dropped by
// the read. Caller holds mu.
func (b *credentialBinds) attachableLocked(pluginID, connectionID string) bool {
	_, granted := b.provisional[pluginID][connectionID]
	return granted || b.knownLocked(pluginID, connectionID)
}

// grantProvisional says that the start of the plugin's connection was decided from the clear index of a store that could not be opened with its
// key, which lists no record of bindings for it: its attach is made with the empty set, and the next start decides again. The marks are the ones
// that were taken before the index was read (marks): it grants nothing, and answers false, once the plugin's bindings were read, or the table
// was changed or dropped, or the store was reset, since, which the table says and the index no longer does.
func (b *credentialBinds) grantProvisional(pluginID, connectionID string, dropped, changed uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, read := b.read[pluginID]; read || b.dropped[pluginID]+b.reset != dropped || b.changed[pluginID] != changed {
		return false
	}
	if b.provisional == nil {
		b.provisional = make(map[string]map[string]struct{})
	}
	if b.provisional[pluginID] == nil {
		b.provisional[pluginID] = make(map[string]struct{})
	}
	b.provisional[pluginID][connectionID] = struct{}{}
	return true
}

// revokeProvisional takes back what grantProvisional granted for the plugin's connection: a start that is decided otherwise leaves none.
func (b *credentialBinds) revokeProvisional(pluginID, connectionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.provisional[pluginID], connectionID)
	if len(b.provisional[pluginID]) == 0 {
		delete(b.provisional, pluginID)
	}
}

// holdsNoRecord says whether the table is known to hold no record of the plugin's connection: the plugin's records were read, the
// connection is bound to nothing in them, and none of its records is one that could not be read.
func (b *credentialBinds) holdsNoRecord(pluginID, connectionID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.knownLocked(pluginID, connectionID) && len(b.desired[pluginID][connectionID]) == 0
}

// owe says that the removal of the record of the plugin's connection is owed in this run, and written down: a start of the connection
// has it made first.
func (b *credentialBinds) owe(pluginID, connectionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.owing == nil {
		b.owing = make(map[string]map[string]struct{})
	}
	if b.owing[pluginID] == nil {
		b.owing[pluginID] = make(map[string]struct{})
	}
	b.owing[pluginID][connectionID] = struct{}{}
}

// owedLocked says whether the removal of the record of the plugin's connection is owed in this run. Caller holds mu.
func (b *credentialBinds) owedLocked(pluginID, connectionID string) bool {
	_, owed := b.owing[pluginID][connectionID]
	return owed
}

// owingOf is the connections of the plugin whose removal is owed in this run: what a settlement that begins now covers.
func (b *credentialBinds) owingOf(pluginID string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Collect(maps.Keys(b.owing[pluginID]))
}

// released says that the record of each of the plugin's connections was removed.
func (b *credentialBinds) released(pluginID string, connectionIDs ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, connectionID := range connectionIDs {
		delete(b.owing[pluginID], connectionID)
	}
	if len(b.owing[pluginID]) == 0 {
		delete(b.owing, pluginID)
	}
}

// boundTo is the credentials that the plugin's connection is bound to, a copy that the caller may change.
func (b *credentialBinds) boundTo(pluginID, connectionID string) map[string]credentialhost.CredentialID {
	b.mu.Lock()
	defer b.mu.Unlock()
	return maps.Clone(b.desired[pluginID][connectionID])
}

// pinsOf is the pins of the plugin's connection, by slot: a copy of the map, which the caller may change, holding the pins that the table
// holds, which are never changed in place.
func (b *credentialBinds) pinsOf(pluginID, connectionID string) bindingPins {
	b.mu.Lock()
	defer b.mu.Unlock()
	return maps.Clone(b.pins[pluginID][connectionID])
}

// runsOnAnotherSet says whether the plugin's process holds, for the connection, a set that is not the one that the table binds it to:
// what the plugin acknowledged is on record (credentialAttachment), and a connection that is bound to something and has none on record
// is taken to hold another, as one that is bound to nothing and holds nothing is not. A set that a change of the connection's bindings
// has ended since it was attached is another, though it binds the same credentials: the change was the approval of a server.
func (b *credentialBinds) runsOnAnotherSet(pluginID, connectionID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	desired := b.desired[pluginID][connectionID]
	held, attached := b.processes[pluginID].attached[connectionID]
	if len(desired) == 0 {
		return attached && len(held.slots) != 0
	}
	return !attached || !maps.Equal(held.slots, desired) || b.approvedAt[pluginID][connectionID] > held.generation
}

// setBoundLocked makes slots what the plugin's connection is bound to, and pins what its slots are pinned to: none binds nothing. The
// table is replaced, never changed in place, so that what a start read of it stays what it read. Caller holds mu.
func (b *credentialBinds) setBoundLocked(
	pluginID, connectionID string, slots map[string]credentialhost.CredentialID, pins bindingPins,
) {
	b.setPinsLocked(pluginID, connectionID, pins)
	if len(slots) == 0 {
		delete(b.desired[pluginID], connectionID)
		if len(b.desired[pluginID]) == 0 {
			delete(b.desired, pluginID)
		}
		return
	}
	if b.desired == nil {
		b.desired = make(map[string]map[string]map[string]credentialhost.CredentialID)
	}
	if b.desired[pluginID] == nil {
		b.desired[pluginID] = make(map[string]map[string]credentialhost.CredentialID)
	}
	b.desired[pluginID][connectionID] = slots
}

// setPinsLocked makes pins what the plugin's connection is pinned to: none pins nothing. As the bindings are, the pins are replaced and
// never changed in place. Caller holds mu.
func (b *credentialBinds) setPinsLocked(pluginID, connectionID string, pins bindingPins) {
	if len(pins) == 0 {
		delete(b.pins[pluginID], connectionID)
		if len(b.pins[pluginID]) == 0 {
			delete(b.pins, pluginID)
		}
		return
	}
	if b.pins == nil {
		b.pins = make(map[string]map[string]bindingPins)
	}
	if b.pins[pluginID] == nil {
		b.pins[pluginID] = make(map[string]bindingPins)
	}
	b.pins[pluginID][connectionID] = pins
}

// movedLocked counts a change of the plugin's table, and a drop of it when dropped. Caller holds mu.
func (b *credentialBinds) movedLocked(pluginID string, dropped bool) {
	if b.changed == nil {
		b.changed = make(map[string]uint64)
	}
	b.changed[pluginID]++
	if !dropped {
		return
	}
	if b.dropped == nil {
		b.dropped = make(map[string]uint64)
	}
	b.dropped[pluginID]++
}

// install makes the table hold what the records held when a read of them began, if that is still what the table's marks say it was.
// It answers false when the table was changed or dropped meanwhile, which a read that is not repeated would put back over. What the starts
// of the plugin's connections decided from the clear index of a store that could not be opened (provisional) is no longer asked once it holds.
func (b *credentialBinds) install(
	pluginID string, loaded map[string]map[string]credentialhost.CredentialID, pins map[string]bindingPins,
	unreadable map[string]bindingRecord, dropped, changed uint64,
) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dropped[pluginID]+b.reset != dropped || b.changed[pluginID] != changed {
		return false
	}
	if len(loaded) == 0 {
		delete(b.desired, pluginID)
	} else {
		if b.desired == nil {
			b.desired = make(map[string]map[string]map[string]credentialhost.CredentialID)
		}
		b.desired[pluginID] = loaded
	}
	if len(pins) == 0 {
		delete(b.pins, pluginID)
	} else {
		if b.pins == nil {
			b.pins = make(map[string]map[string]bindingPins)
		}
		b.pins[pluginID] = pins
	}
	if b.read == nil {
		b.read = make(map[string]map[string]bindingRecord)
	}
	b.read[pluginID] = unreadable
	delete(b.provisional, pluginID)
	return true
}

// apply makes slots what the plugin's connection is bound to, and pins what they are pinned to, after the records were made to say so. It
// is the place that a change of a binding reaches the table (the first use of a binding that records its pin is the other: setPins), and
// runs under the registration of the connection: it takes no lock but mu, and makes no call. The record is the host's own now, whether or
// not it could be read before. It moves the generation of the connection's bindings (approveLocked), so that the set that is attached to
// it is no longer current. It answers errBindingsMoved when the plugin's table was dropped since the change began.
func (b *credentialBinds) apply(
	pluginID, connectionID string, slots map[string]credentialhost.CredentialID, pins bindingPins, dropped uint64,
) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dropped[pluginID]+b.reset != dropped {
		return errBindingsMoved
	}
	b.setBoundLocked(pluginID, connectionID, slots, pins)
	b.approveLocked(pluginID, connectionID)
	delete(b.read[pluginID], bindingRecordID(pluginID, connectionID))
	b.movedLocked(pluginID, false)
	return nil
}

// setPins makes pins what the plugin's connection is pinned to, after the records were made to say so: the first use of a binding that
// carried a target records its pin (credential_pin.go). dropped is the mark of the plugin's table that the write was made under, and a
// table that was dropped since (its uninstall, or a reset) takes nothing: errBindingsMoved. It counts as a change of the table for the
// reads that began before it, which are made again and do not put back a table without the pin.
func (b *credentialBinds) setPins(pluginID, connectionID string, pins bindingPins, dropped uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dropped[pluginID]+b.reset != dropped {
		return errBindingsMoved
	}
	b.setPinsLocked(pluginID, connectionID, pins)
	b.movedLocked(pluginID, false)
	return nil
}

// drop forgets what the table holds of the plugin, and that it was read: its records were erased, and a plugin installed again
// under the ID reads its own, and none of what the one before it bound. What was owed a removal goes with the records, and so does what the
// starts of its connections decided from the clear index of a store that could not be opened (provisional).
func (b *credentialBinds) drop(pluginID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.desired, pluginID)
	delete(b.approvedAt, pluginID)
	delete(b.pins, pluginID)
	delete(b.targetRefused, pluginID)
	delete(b.unusable, pluginID)
	delete(b.read, pluginID)
	delete(b.owing, pluginID)
	delete(b.provisional, pluginID)
	b.movedLocked(pluginID, true)
}

// dropAll forgets what the table holds of every plugin, and that any was read: a reset of the credential store erased every record,
// and the next start of a connection reads the plugin's records again, of which there are none. It counts as a drop of every plugin's
// table for the reads and the changes that began before it (marks), so that none of them puts back what it saw or lands on a record
// that is gone. What a connection holds, which the plugin acknowledged, is not the table's and stays. The removals that were owed in this
// run are gone with the records, and so is what the host remembered of them, and what its starts decided from the clear index of a store
// that could not be opened.
func (b *credentialBinds) dropAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reset++
	b.desired = nil
	b.approvedAt = nil
	b.pins = nil
	b.targetRefused = nil
	b.unusable = nil
	b.read = nil
	b.owing = nil
	b.provisional = nil
}

// readBindings reads the plugin's records of bindings into the table, all of them, unless that was done: the controller asks for it
// before it registers the start of a connection of the plugin (LoadCredentialBindings), and a change of a binding makes it before it
// writes, so that the table a start reads is complete before the first question is asked of it, and a start never makes the read.
// It does not take the gate of the writes: a read that a change or an uninstall overtook is made again, and the table is never put
// back to what the records held before it. It answers what the door or the store answered, and nothing is guessed at: a store that
// cannot be read is an error, a record that cannot be read is remembered by its id (the start of its connection is refused), and a
// plugin whose erasure is owed has nothing bound, because what the records hold is the previous installation's.
func (pm *pluginManager) readBindings(ctx context.Context, stored *StoredCredentials, pluginID string) error {
	b := &pm.credentialBinds
	for range bindingReadAttempts {
		if b.bindingsRead(pluginID) {
			return nil
		}
		dropped, changed := b.marks(pluginID)
		loaded, pins, unreadable, err := pm.loadBindingRecords(ctx, stored, pluginID)
		if err != nil {
			return err
		}
		if b.install(pluginID, loaded, pins, unreadable, dropped, changed) {
			return nil
		}
	}
	return errBindingsMoved
}

// loadBindingRecords is what the records hold of the plugin's bindings, by connection, with the pins of those that are pinned, and the
// ids of the records that could not be read, with why: a record that fails authentication is remembered as damaged, which refuses the
// start of its connection and no other.
func (pm *pluginManager) loadBindingRecords(
	ctx context.Context, stored *StoredCredentials, pluginID string,
) (map[string]map[string]credentialhost.CredentialID, map[string]bindingPins, map[string]bindingRecord, error) {
	view, err := stored.records.OwnerView(ctx, pluginID)
	if errors.Is(err, ErrErasureOwed) {
		return nil, nil, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	summaries, err := view.ListWithDamaged(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	loaded := make(map[string]map[string]credentialhost.CredentialID, len(summaries))
	pins := make(map[string]bindingPins)
	unreadable := make(map[string]bindingRecord)
	for _, summary := range summaries {
		if summary.Damaged {
			unreadable[summary.ID] = bindingRecordDamaged
			continue
		}
		read, state, readErr := readBinding(ctx, view, pluginID, summary.ID)
		if readErr != nil {
			return nil, nil, nil, readErr
		}
		switch state {
		case bindingRecordUnreadable, bindingRecordDamaged:
			unreadable[summary.ID] = state
		case bindingRecordRead:
			loaded[read.connection] = read.slots
			if read.pins != nil {
				pins[read.connection] = read.pins
			}
		case bindingRecordGone:
			// The record was removed since it was listed: nothing is bound by it.
		}
	}
	return loaded, pins, unreadable, nil
}

// listBindings is the plugin's bindings as the records hold them, by connection and slot, or those of one connection: ids and
// nothing else. A record that cannot be read is not listed, but for one that fails authentication: it is listed as damaged, with
// the connection that was asked for (the record of a connection is named by a digest, so that none is named when all are asked
// for), and with no slot and no credential, which nothing says.
func listBindings(ctx context.Context, view *OwnerRecords, pluginID, connectionID string) ([]CredentialBinding, error) {
	ids := []string{bindingRecordID(pluginID, connectionID)}
	var listed []CredentialBinding
	if connectionID == "" {
		summaries, err := view.ListWithDamaged(ctx)
		if err != nil {
			return nil, err
		}
		ids = ids[:0]
		for _, summary := range summaries {
			if summary.Damaged {
				listed = append(listed, damagedBinding(pluginID, connectionID))
				continue
			}
			ids = append(ids, summary.ID)
		}
	}
	for _, id := range ids {
		read, state, err := readBinding(ctx, view, pluginID, id)
		if err != nil {
			return nil, err
		}
		if state == bindingRecordDamaged {
			listed = append(listed, damagedBinding(pluginID, connectionID))
		}
		if state != bindingRecordRead {
			continue
		}
		for slot, credentialID := range read.slots {
			listed = append(listed, CredentialBinding{
				Plugin: pluginID, Connection: read.connection, Slot: slot, Credential: credentialID, Damaged: false,
			})
		}
	}
	slices.SortFunc(listed, func(x, y CredentialBinding) int {
		if byConnection := strings.Compare(x.Connection, y.Connection); byConnection != 0 {
			return byConnection
		}
		return strings.Compare(x.Slot, y.Slot)
	})
	return listed, nil
}

// damagedBinding is the listing of a record of bindings that fails authentication.
func damagedBinding(pluginID, connectionID string) CredentialBinding {
	return CredentialBinding{Plugin: pluginID, Connection: connectionID, Slot: "", Credential: "", Damaged: true}
}

// readBinding reads the record of the plugin under the id. A record that is not in a layout above, or whose id is not the one its
// connection makes, is unreadable: it is neither taken for the connection's bindings nor taken for no bindings. A record whose meta
// and secret do not name the same layout is one of those. A record that fails authentication is damaged, which is unreadable and is
// told apart. A record that is not there, or was removed since it was listed, is gone; one that the store could not read is the
// store's error.
func readBinding(ctx context.Context, view *OwnerRecords, pluginID, id string) (connectionBindings, bindingRecord, error) {
	none := connectionBindings{connection: "", slots: nil, pins: nil}
	record, err := view.Get(ctx, id)
	if errors.Is(err, credentialstore.ErrNotFound) {
		return none, bindingRecordGone, nil
	}
	if errors.Is(err, credentialstore.ErrRecordDamaged) {
		return none, bindingRecordDamaged, nil
	}
	if err != nil {
		return none, bindingRecordGone, err
	}
	defer record.Wipe()
	if record.Kind != credentialstore.KindBinding || len(record.Meta) != 1 {
		return none, bindingRecordUnreadable, nil
	}
	decoded, ok := decodeBindingSecret(record.Secret())
	if !ok || record.Meta[bindingMetaFormat] != bindingFormatOf(decoded.pins) || bindingRecordID(pluginID, decoded.connection) != id {
		return none, bindingRecordUnreadable, nil
	}
	return decoded, bindingRecordRead, nil
}

// bindingFormatOf is the layout of the record that holds pins: the second when it holds any, and the first when it holds none.
func bindingFormatOf(pins bindingPins) string {
	if len(pins) != 0 {
		return bindingFormatPinned
	}
	return bindingFormat
}

// bindingLocks orders the changes of the bindings of one connection: a change reads what the connection is bound to and writes the
// whole of its record, so that two that overlapped would lose one of them, and a removal of the record is one of them. A lock is
// taken before the gate of the writes and before the registration of the connection, and is held until the change is in the table; it
// is no lock of the controller, and the starts and stops of the connection never take it.
type bindingLocks struct {
	mu   sync.Mutex
	held map[string]*bindingLock
}

// bindingLock is the lock of one connection, with the number of those that hold it or wait for it.
type bindingLock struct {
	slot  chan struct{}
	users int
}

// lock waits for the lock of the plugin's connection, and gives it up when the context ends first.
func (l *bindingLocks) lock(ctx context.Context, pluginID, connectionID string) (func(), error) {
	key := connectionKey(pluginID, connectionID)
	l.mu.Lock()
	if l.held == nil {
		l.held = make(map[string]*bindingLock)
	}
	entry := l.held[key]
	if entry == nil {
		entry = &bindingLock{slot: make(chan struct{}, 1), users: 0}
		l.held[key] = entry
	}
	entry.users++
	l.mu.Unlock()
	select {
	case entry.slot <- struct{}{}:
		return func() {
			<-entry.slot
			l.release(key, entry)
		}, nil
	case <-ctx.Done():
		l.release(key, entry)
		return nil, ctx.Err()
	}
}

func (l *bindingLocks) release(key string, entry *bindingLock) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry.users--
	if entry.users == 0 {
		delete(l.held, key)
	}
}

// tryLock takes the writers' lock of the plugin's connection if no change holds it or waits for it, and says whether it did: a removal
// that has it reads the table and what the host knows of the plugin's records with no change of the connection able to alter either. An
// attempt that fails changes nothing: it is not one of those that hold the lock or wait for it.
func (l *bindingLocks) tryLock(pluginID, connectionID string) (func(), bool) {
	key := connectionKey(pluginID, connectionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held[key] != nil {
		return nil, false
	}
	if l.held == nil {
		l.held = make(map[string]*bindingLock)
	}
	entry := &bindingLock{slot: make(chan struct{}, 1), users: 1}
	entry.slot <- struct{}{}
	l.held[key] = entry
	return func() {
		<-entry.slot
		l.release(key, entry)
	}, true
}

// bindingTurn is the turn of a change at the writers' lock of its connection (bindingLocks). The change lets it go when it returns,
// or earlier, once the change is in the table and a restart of the connection that it asks for is to be made (let goes once, so that
// the return does not let it go again), unless its caller gave up while it waited for the registration of the connection: the goroutine
// that finishes the change has it then, and lets it go when the table is made, so that no other change of the connection reads the table
// before it. It is used by the goroutine that makes the change, until the change gives it away, and by the goroutine that is given it
// after that.
type bindingTurn struct {
	unlock func()
	left   bool
}

func (t *bindingTurn) let() {
	if !t.left {
		t.left = true
		t.unlock()
	}
}

// leave gives the turn to the goroutine that finishes the change, and returns what lets it go.
func (t *bindingTurn) leave() func() {
	t.left = true
	return t.unlock
}

// connectionKey is what names the plugin's connection in the maps of the table that are not nested by plugin.
func connectionKey(pluginID, connectionID string) string { return pluginID + "\x00" + connectionID }

// beginFinishing says that a goroutine is making the table of a change of the plugin's connection for a caller that gave up, and
// returns what says that it has: the starts of the connection that begin meanwhile wait for it (LoadCredentialBindings). The goroutine
// has the connection's writers' lock until then, so that there is never more than one for a connection.
func (b *credentialBinds) beginFinishing(pluginID, connectionID string) func() {
	key, done := connectionKey(pluginID, connectionID), make(chan struct{})
	b.mu.Lock()
	if b.finishing == nil {
		b.finishing = make(map[string]chan struct{})
	}
	b.finishing[key] = done
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		delete(b.finishing, key)
		b.mu.Unlock()
		close(done)
	}
}

// readRecords is what a start does to reach the credential records (LoadCredentialBindings): it takes the turn of the starts to
// read them, runs read with it, and answers what read answers, or the context's error as soon as the caller's context ends,
// whatever read waits for. The records are reached through two mutexes that no context can end the wait for, the door's
// (CredentialRecords.mu) and the store's own, and the one that has them waits for the directory's lock while another handle holds
// it: a start that came after it would wait behind it as long as the lock is held, with a deadline that ended long before. The
// starts do not meet there. The turn is a gate that a waiter leaves when its context ends, and read runs on a goroutine that has
// the turn and gives it back when read is done, so that the start that has the turn can leave as well. What is left behind when it
// does is that goroutine, and no other: it ends when the lock it waits for is let go, because the context that it is given is done
// and every call of the store that it makes then answers at once. What it read is put in the table only if nothing changed the table
// meanwhile (credentialBinds.install), as it is for a start that waited for it.
func (b *credentialBinds) readRecords(ctx context.Context, read func() error) error {
	if err := b.reading.enter(ctx); err != nil {
		return err
	}
	answered := make(chan error, 1)
	go func() {
		defer b.reading.leave()
		answered <- read()
	}()
	select {
	case err := <-answered:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// persistBinding makes the record of the plugin's connection hold slots and the pins of those of them that are pinned, or removes it when
// there are no slots, and answers what StoredCredentials.write answers: nil when the store has the change and owes nothing,
// ErrCredentialCommitIncomplete when it has the change and owes its last steps, and the store's error when it does not. A change that
// failed with a failure that does not say whether it was made (the store's ErrIO) is read back, and was made when the record is as
// asked. The caller holds the gate.
func persistBinding(
	ctx context.Context, view *OwnerRecords, pluginID, connectionID string, slots map[string]credentialhost.CredentialID, pins bindingPins,
) error {
	id := bindingRecordID(pluginID, connectionID)
	var err error
	if len(slots) == 0 {
		if err = owesSteps(view.Delete(ctx, id)); errors.Is(err, credentialstore.ErrNotFound) {
			return nil
		}
	} else {
		record := credentialstore.Record{
			ID: id, Owner: "", Kind: credentialstore.KindBinding, Meta: map[string]string{bindingMetaFormat: bindingFormatOf(pins)},
			Updated: time.Time{},
		}.WithSecret(encodeBindingSecret(connectionID, slots, pins))
		defer record.Wipe()
		err = owesSteps(view.Put(ctx, record))
	}
	if errors.Is(err, credentialstore.ErrIO) && recordHolds(ctx, view, pluginID, connectionID, slots, pins) {
		return nil
	}
	return err
}

// recordHolds says whether the store has the plugin's record of the connection as it is asked to be: holding exactly slots and pins,
// or, for no slots, not there.
func recordHolds(
	ctx context.Context, view *OwnerRecords, pluginID, connectionID string, slots map[string]credentialhost.CredentialID, pins bindingPins,
) bool {
	record, err := view.Get(ctx, bindingRecordID(pluginID, connectionID))
	if errors.Is(err, credentialstore.ErrNotFound) {
		return len(slots) == 0
	}
	if err != nil {
		return false
	}
	defer record.Wipe()
	held, ok := decodeBindingSecret(record.Secret())
	return ok && held.connection == connectionID && maps.Equal(held.slots, slots) && maps.EqualFunc(held.pins, pins, slices.Equal[bindingPin])
}
