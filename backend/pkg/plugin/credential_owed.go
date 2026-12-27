package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The erasures that uninstalls left owed.
//
// An uninstall that finds the credential store in a state only a person can end (see CredentialRecords) completes
// without erasing, and the plugin's records stay in the store file as ciphertext this host cannot open. Ownership is by
// plugin ID, so the same ID installed again would own them once the store could be read. The list in the state root,
// beside the store, is what closes that: a plugin ID is recorded on it, durably, before such an uninstall completes, and
// an ID leaves it only after the store erased the ID's records.
//
// The file is owedFile. Plugin IDs are not secret, and it holds nothing else. It is text, so that a person can read what
// is owed, and it has one form, so that damage cannot pass for another list. This is version 1:
//
//	omniview-credentials-owed 1
//	flux
//	other
//	sha256 <the digest, 64 hex digits in lower case>
//
// Every line ends with a line feed. The owners are one to a line, each once and in byte order, and each is 1 to
// credentialstore.MaxOwnerBytes bytes of the letters, digits, '.', '_' and '-' that the store's own owners are made of;
// there are 1 to maxOwed of them. The last line holds the SHA-256 of every byte before it. A list is exactly what encodeOwed
// makes of the owners it names, and nothing else is one. So a bit turned anywhere in the file, in the middle of an ID
// above all, which would owe another ID, or a file cut short, is found, and not read as a list that owes something else.
// The digest finds damage; it is no defence against a writer, who can write a digest as well.
//
// The states of the file, and no others:
//
//   - There is no file: nothing is owed. A list that becomes empty is removed, and the host never writes one with no owner.
//   - A private regular file of the form above: the owners it names are owed.
//   - Anything else (a link, a directory, a FIFO or other file that is not a plain one, a file that is not private, or one
//     that is not the form above for whatever reason: damaged, cut short, with something after it, of another version,
//     naming an owner twice or out of order): the list is unreadable. What is owed is then unknown, and unknown is not
//     the same as nothing. It fails closed in the direction of erasing: no owner's records can be read or written
//     (ErrOwedListUnreadable), and no uninstall that owes an erasure completes, until the file is readable again or the store is
//     reset (CredentialService.ResetCredentialStore), which erases it with the store's files. The host never replaces or repairs it.
//
// The list is written the way the plugin inventory is: a temporary file, flushed, renamed over the list, and the directory
// flushed. A change of it is done only when the directory is flushed: if that fails, the next use of the list flushes it
// again before it trusts what it reads. Where there is no directory flush (Windows, as for the inventory and the
// recovery marker) the file is flushed before the rename, and the rename is the platform's. Nothing here is overwritten
// with zeros: an ID is not a secret.
//
// Where the host settles the list: when it starts, before any plugin loads (restoreUninstallRecoveries); when a plugin is
// installed under an ID on it (settleOwedBeforeInstall); and before any record of an owner is read or written
// (CredentialRecords.OwnerView), which is the one place a reader gets records from, and which settles as well the plugin that a
// recipe it reads, lists or writes names as its issuer (OwnerRecords), so that a plugin installed under an ID inherits no recipe
// that named the one that was uninstalled. An owner settles by EraseOwner, and leaves the list, durably, only after EraseOwner
// answered nil: for a store with no file, which has no record to erase, it answers nil, so a store that a person reset by hand
// owes nothing, and the owner may write at once. A store that cannot be read now (locked, or none could be had) leaves the list
// as it is.
//
// Where the host adds to the list besides an uninstall: a first installation that rolls back (eraseFailedInstall), when its
// erase cannot be made; a first installation whose rollback cannot stop its candidate, which cannot erase at all
// (oweFailedInstall); and the start, for a first installation that the host died in (settleInterruptedInstall).
//
// What the list defends against is damage and a crash: a bit turned in the file, a write cut short, a process that dies
// at any step between recording an ID and removing it. It does not defend against a writer that has the user's own rights,
// and two things follow from that, which nothing here can close:
//
//   - Such a writer can delete the file, or write another list. The obligation is then lost, and a plugin installed again
//     under an ID that was on the list reads the records the old plugin left, as soon as the store can be read. A person
//     who removes the file of a list that cannot be read does this knowingly: it is how a damaged list is given up. The way
//     out that the host gives for it is the reset of the store, which erases every record with the list.
//   - An ID leaves the list when the store has no record to erase, and a store with no file has none. A store file that
//     a person moves out of the state root, and puts back after the ID has left the list, brings the old records back to
//     the same ID. Closing that takes tying an entry to the identity of the store it was owed over, which the store does
//     not offer.
//
// Both need a writer of the state root, who can also read the store file and delete the key. The reset of the store (credential_reset.go)
// erases the list with the store's files, last, so that an owner is on the list for as long as the file that holds its records is.
//
// A second list, of the records of bindings that are owed a removal, is written in this form and kept beside this one
// (credential_unbind.go): what differs is the file, the first line and what an entry is (listForm).
const (
	// owedFile is the name of the list, in the state root.
	owedFile = "credentials.owed"
	// owedTemp is where the next list is written before it is renamed over the list.
	owedTemp = owedFile + ".new"
	// owedHeader is the first line of a list: what the file is, and the version of its format. A reader that does not
	// know the version cannot tell what is owed, which is not the same as nothing, so it takes the list for unreadable.
	owedHeader = "omniview-credentials-owed 1\n"
	// owedDigestLabel starts the last line of a list, which holds the digest of every byte before it in hex.
	owedDigestLabel = "sha256 "
	// owedDigestHex is the length of a SHA-256 digest in hex.
	owedDigestHex = 2 * sha256.Size
	// maxOwed is the most owners a list holds. The store holds records of at most credentialstore.MaxRecords owners.
	maxOwed = credentialstore.MaxRecords
	// maxOwedBytes is the size of the longest list there is: maxOwed owners of the longest ID each.
	maxOwedBytes = len(owedHeader) + maxOwed*(credentialstore.MaxOwnerBytes+1) + len(owedDigestLabel) + owedDigestHex + 1

	owedFileMode fs.FileMode = 0o600
)

// The steps that change the list, as the fault hook of an owedList sees them. A step is named before it is taken, so a
// failure injected at a name leaves the directory as it is when that step is about to run.
const (
	owedStepCreate  = "owed-create"
	owedStepWrite   = "owed-write"
	owedStepSync    = "owed-sync"
	owedStepRename  = "owed-rename"
	owedStepRemove  = "owed-remove"
	owedStepDirSync = "owed-dirsync"
)

// The fixed reasons the host logs for an erasure that it could not settle at the start, or could not record.
const (
	owedReasonListUnreadable = "list-unreadable"
	owedReasonSettleFailed   = "settle-failed"
	owedReasonNotRecorded    = "not-recorded"
)

// failedInstallOwed is the log line of an installation that failed, whose erase of the plugin's records could not be made and
// is owed instead; its fields are the plugin's ID and the class of the error that kept the erase. failedInstallNotSettled is
// the line of the start, for an installation the host died in whose records could be neither erased nor recorded as owed.
const (
	failedInstallOwed       = "plugin installation failed; the erasure of its stored credentials is owed"
	failedInstallNotSettled = "plugin installation interrupted; its stored credentials could be neither erased nor recorded as owed"
)

var (
	// ErrErasureOwed refuses access to a plugin's credential records: an uninstall of the plugin left their erasure owed,
	// and it could not be settled just now. The cause that kept it (a store that is locked, an erase that failed) is
	// joined to it.
	ErrErasureOwed = errors.New("plugin: the erasure owed for the plugin's credential records is not settled")
	// ErrOwedListUnreadable refuses access to the credential records of every plugin: the list of erasures owed cannot
	// be read, or is not the form that the host writes, or what it says is not known to be on the disk, so what is owed is
	// not known.
	ErrOwedListUnreadable = errors.New("plugin: the list of erasures owed for credential records cannot be relied on")

	errOwedNotWritten = errors.New("plugin: the erasure owed for the plugin's credential records could not be recorded")
	errStoreNotReady  = errors.New("plugin: the credential store cannot be read now")
	// errOwedErasedByReset is the answer of record to an erasure that was decided over a store that a reset has erased since: nothing is
	// owed, and nothing was put on the list. It is no failure of the uninstall or of the rollback that asked.
	errOwedErasedByReset = errors.New("plugin: a reset of the credential store erased what the erasure was owed over")
)

// owedList is a list in the state root of what the host owes: the owners whose credential records are owed an erasure or, when
// bindings is set, the records of bindings that are owed a removal (credential_unbind.go). The two are written alike, and differ
// in the file, the first line, what an entry is and the error of a list that cannot be relied on (listForm). It does no locking: the
// holder, CredentialRecords, has a lock for each list (mu for the erasures and the settlements, unbindMu for the removals), and calls it
// with that lock held.
type owedList struct {
	root *appstate.ScopedRoot
	// fault is called before each step that changes a file, and may stop it there by returning an error. Tests use it
	// to fail a step, or to stop the process at it. It is nil in the host.
	fault func(step string) error
	// unsynced says that the directory may hold a change of the list that is not on the disk.
	unsynced bool
	// bindings says that the list is of the records of bindings that are owed a removal, and not of the owners that are owed an
	// erasure.
	bindings bool
}

// listForm is what a kind of list is: its file, the file that the next list is written to, its first line, what an entry is, the
// most entries and bytes that a list of the kind has, and the error that says that a list of the kind cannot be relied on.
type listForm struct {
	file, temp, header string
	valid              func(entry string) bool
	max, maxBytes      int
	unreadable         error
}

// ownersForm is the form of the list of the owners whose erasure is owed.
func ownersForm() listForm {
	return listForm{
		file: owedFile, temp: owedTemp, header: owedHeader, valid: validOwedOwner, max: maxOwed, maxBytes: maxOwedBytes,
		unreadable: ErrOwedListUnreadable,
	}
}

// form is the form of the list.
func (l *owedList) form() listForm {
	if l.bindings {
		return unbindForm()
	}
	return ownersForm()
}

func (l *owedList) step(name string) error {
	if l.fault == nil {
		return nil
	}
	return l.fault(name)
}

// read returns the owners on the list, in order and each once. A list that is not there is empty. A list whose last
// change is not known to be on the disk is flushed first, and is unreadable if that fails.
func (l *owedList) read() ([]string, error) {
	if l.unsynced && l.sync() != nil {
		return nil, l.form().unreadable
	}
	data, found, err := l.load()
	if err != nil || !found {
		return nil, err
	}
	return parseList(data, l.form())
}

// load returns the bytes of the list file, and says whether there is one. A name that is not a plain file is never
// opened: the open of a FIFO waits for a writer, and nothing can end that wait.
func (l *owedList) load() ([]byte, bool, error) {
	form := l.form()
	directory, err := l.root.OpenRoot(".")
	if err != nil {
		return nil, false, form.unreadable
	}
	info, err := directory.Lstat(form.file)
	_ = directory.Close()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case err != nil || !info.Mode().IsRegular():
		return nil, false, form.unreadable
	}
	file, _, err := l.root.OpenPrivateFile(form.file, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, form.unreadable
	}
	defer file.Close()
	// One byte more than the longest list is read, so that a file that goes on after a list as long as the longest is
	// not taken for the list: whatever is after the last byte of a list is more than the list is.
	data, err := io.ReadAll(io.LimitReader(file, int64(form.maxBytes)+1))
	if err != nil {
		return nil, false, form.unreadable
	}
	return data, true, nil
}

// parseOwed reads a list of owners: the owners it names, in order and each once (parseList).
func parseOwed(data []byte) ([]string, error) { return parseList(data, ownersForm()) }

// parseList reads a list of the form: the entries it names, in order and each once. The lines are parsed, and then the bytes are
// compared with what encodeList makes of the entries that were parsed, the digest included, so that nothing is a list
// that the host did not write in just this form: a bit turned anywhere, a cut, an entry out of order or named twice, a
// line end of another system, something after the digest.
func parseList(data []byte, form listForm) ([]string, error) {
	const digestLine = len(owedDigestLabel) + owedDigestHex + 1
	if len(data) < len(form.header)+digestLine || !bytes.HasPrefix(data, []byte(form.header)) {
		return nil, form.unreadable
	}
	text := string(data[len(form.header) : len(data)-digestLine])
	if strings.Count(text, "\n") > form.max {
		return nil, form.unreadable
	}
	entries := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i, entry := range entries {
		if !form.valid(entry) || (i > 0 && entries[i-1] >= entry) {
			return nil, form.unreadable
		}
	}
	if !bytes.Equal(encodeList(entries, form), data) {
		return nil, form.unreadable
	}
	return entries, nil
}

// encodeOwed is the bytes of the list of these owners, which must be valid, in order and each once.
func encodeOwed(owners []string) []byte { return encodeList(owners, ownersForm()) }

// encodeList is the bytes of the list of these entries, which must be valid, in order and each once.
func encodeList(entries []string, form listForm) []byte {
	size := len(form.header) + len(owedDigestLabel) + owedDigestHex + 1
	for _, entry := range entries {
		size += len(entry) + 1
	}
	data := make([]byte, 0, size)
	data = append(data, form.header...)
	for _, entry := range entries {
		data = append(data, entry...)
		data = append(data, '\n')
	}
	digest := sha256.Sum256(data)
	data = append(data, owedDigestLabel...)
	data = hex.AppendEncode(data, digest[:])
	return append(data, '\n')
}

// validOwedOwner says whether the name can be on the list: 1 to credentialstore.MaxOwnerBytes bytes of the letters, digits,
// '.', '_' and '-' that the store's own owners are made of, and not the host's own owner (credentialstore.HostOwner), which is no
// plugin and whose records, the host's credentials, no erasure may name. It is the store's own rule, written out because the list has
// to say it of what it reads as well as of what it writes: a line of another kind is not an owner, and none that the
// store would refuse is ever written. A list that holds the host's owner is as unreadable as one that holds such a line.
func validOwedOwner(owner string) bool {
	if owner == "" || owner == credentialstore.HostOwner || len(owner) > credentialstore.MaxOwnerBytes {
		return false
	}
	for i := range len(owner) {
		if !isOwedOwnerByte(owner[i]) {
			return false
		}
	}
	return true
}

// isOwedOwnerByte says whether c is a letter, a digit, '.', '_' or '-'.
func isOwedOwnerByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
}

// add puts an entry on the list. It answers nil only when the list, with the entry on it, is on the disk.
func (l *owedList) add(entry string) error {
	form := l.form()
	entries, err := l.read()
	if err != nil {
		return err
	}
	at, found := slices.BinarySearch(entries, entry)
	if found {
		return l.flush()
	}
	if len(entries) >= form.max || !form.valid(entry) {
		return errOwedNotWritten
	}
	return l.write(slices.Insert(entries, at, entry))
}

// remove takes an owner off the list. It answers nil only when the list, without the owner, is on the disk.
func (l *owedList) remove(owner string) error {
	owners, err := l.read()
	if err != nil {
		return err
	}
	at, found := slices.BinarySearch(owners, owner)
	if !found {
		return l.flush()
	}
	return l.write(slices.Delete(owners, at, at+1))
}

// removeIf takes off the list the entries that drop says go. It answers nil only when the list, without them, is on the disk.
func (l *owedList) removeIf(drop func(entry string) bool) error {
	entries, err := l.read()
	if err != nil {
		return err
	}
	kept := slices.DeleteFunc(entries, drop)
	if len(kept) == len(entries) {
		return nil
	}
	return l.write(kept)
}

// flush makes what the list says known to be on the disk: the flush that a change ends with, for the case where the
// list already says what the caller wants.
func (l *owedList) flush() error {
	if l.sync() != nil {
		return errOwedNotWritten
	}
	return nil
}

// write replaces the list with one of the owners, or removes it when there are none, and flushes the directory.
func (l *owedList) write(owners []string) error {
	var err error
	if len(owners) == 0 {
		err = l.erase()
	} else {
		err = l.replace(owners)
	}
	if err != nil || l.sync() != nil {
		return errOwedNotWritten
	}
	return nil
}

// replace writes the owners to the temporary file, flushes it, and renames it over the list. A temporary file that a
// write that did not finish left is removed first and never opened or followed.
func (l *owedList) replace(owners []string) error {
	form := l.form()
	data := encodeList(owners, form)
	err := l.step(owedStepCreate)
	if err != nil {
		return err
	}
	if err = l.root.Remove(form.temp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := l.root.OpenFile(form.temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, owedFileMode)
	if err != nil {
		return err
	}
	if err = l.step(owedStepWrite); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = l.step(owedStepSync)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = l.step(owedStepRename)
	}
	if err == nil {
		err = l.root.Rename(form.temp, form.file)
	}
	if err != nil {
		_ = l.root.Remove(form.temp)
		return err
	}
	l.unsynced = true
	return nil
}

// erase removes the list.
func (l *owedList) erase() error {
	if err := l.step(owedStepRemove); err != nil {
		return err
	}
	if err := l.root.Remove(l.form().file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	l.unsynced = true
	return nil
}

// sync flushes the directory, so that the last change of the list survives a crash.
func (l *owedList) sync() error {
	if err := l.step(owedStepDirSync); err != nil {
		return err
	}
	if err := syncUninstallDirectory(l.root, "."); err != nil {
		return err
	}
	l.unsynced = false
	return nil
}

// owedSettler is what an UninstallObserver implements when it keeps erasures owed (CredentialRecords does): the
// manager asks it to settle them when the host starts and when a plugin is installed, and to owe one that a rolled-back
// installation could not erase, or whose candidate could not be stopped. settleOwed leaves what it could not settle on the
// list and says what went wrong, which is not that the store cannot be read; settleOwner says that with errStoreNotReady.
// Either answers a list that cannot be relied on with ErrOwedListUnreadable. record answers nil only when the owner is on the
// list on the disk, and errOwedErasedByReset when a reset of the store has erased what the erasure was owed over since resetCount
// was read (recordSince; record reads it itself): the owner is then not put on the list.
type owedSettler interface {
	settleOwed(ctx context.Context) error
	settleOwner(ctx context.Context, pluginID string) error
	resetCount() uint64
	record(pluginID string) error
	recordSince(pluginID string, since uint64) error
}

// settleOwedAtStart settles the erasures that earlier uninstalls left owed, with the budget of the start's pass over the
// pending uninstalls, before any plugin loads, and learns which plugins hold a record of bindings (learnBindingOwners). What cannot be
// settled stays owed. Nothing is logged for a store that cannot be read: the start logged why it is not usable.
func (pm *pluginManager) settleOwedAtStart(ctx context.Context) {
	for _, observer := range pm.uninstallObservers {
		settler, ok := observer.(owedSettler)
		if !ok {
			continue
		}
		if err := settler.settleOwed(ctx); err != nil {
			reason := owedReasonSettleFailed
			if errors.Is(err, ErrOwedListUnreadable) {
				reason = owedReasonListUnreadable
			}
			pm.installLogger().Warnw(ctx, "owed credential erasures could not be settled at startup",
				"reason", reason, "errorClass", telemetryutil.ErrorClass(err))
		}
		if learner, learns := observer.(interface{ learnBindingOwners(context.Context) }); learns {
			learner.learnBindingOwners(ctx)
		}
	}
}

// settleOwedBeforeInstall settles what an uninstall of the plugin left owed, before the plugin is installed again under
// its ID. A store that cannot be read now does not stop the install, because a plugin can read nothing from it; the
// erasure stays owed, and nothing hands the plugin a record of its owner until it is settled (CredentialRecords.OwnerView).
// A list that cannot be relied on does not stop it either: that refuses every owner already. An erase that fails in a
// store that can be read does: the plugin would own what its predecessor left.
func (pm *pluginManager) settleOwedBeforeInstall(ctx context.Context, pluginID string) error {
	var errs []error
	for _, observer := range pm.uninstallObservers {
		settler, ok := observer.(owedSettler)
		if !ok {
			continue
		}
		err := settler.settleOwner(ctx, pluginID)
		if err != nil && !errors.Is(err, errStoreNotReady) && !errors.Is(err, ErrOwedListUnreadable) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// eraseFailedInstall erases what a first installation that is rolling back left outside its directory, and answers nil only
// when none of it is left or what is left is owed. A plugin that does not end up installed owns no credential record: a user
// could enter a credential for it while its process ran, and an installation of the same ID that follows must not be served
// it. The observers are the ones an uninstall calls, with the same call (OnPluginUninstalled), so that what an observer erases
// and what it owes is decided by its one rule, which for the credential store's records is that of CredentialRecords.
//
// The caller runs it when the plugin's process is gone and its bind retired, and before any file of the installation is moved,
// so that a write under way lands first and is erased with the rest, no write lands after it, and a process that dies from here
// on leaves the recovery marker, which says that the installation never committed, with the erasure done or owed.
//
// A rollback cannot stay incomplete the way an uninstall does, to be retried from its marker: an observer that answers an error
// (a store that could not be had, a custody that did not answer, an erase that failed, a context that ended) has the erasure
// recorded as owed instead, and settleOwedBeforeInstall and OwnerView hold every installation of the ID back from the records
// until the store has erased them. An erasure that cannot be recorded either, and the error of an observer that keeps no list,
// are the error that ends the rollback as one that requires recovery, which keeps the ID from being installed. A reset of the store
// that has erased the store and the list since the observer was asked has erased what the erasure was owed over: it is not recorded
// (recordSince), and the rollback goes on.
func (pm *pluginManager) eraseFailedInstall(ctx context.Context, pluginID string) error {
	var errs []error
	for _, observer := range pm.uninstallObservers {
		settler, owes := observer.(owedSettler)
		var resets uint64
		if owes {
			// Before the observer looks at the store: a reset that has run by the time the erasure is recorded ran after that look.
			resets = settler.resetCount()
		}
		err := observer.OnPluginUninstalled(ctx, pluginID)
		if err == nil {
			continue
		}
		if !owes {
			errs = append(errs, err)
			continue
		}
		recordErr := settler.recordSince(pluginID, resets)
		if errors.Is(recordErr, errOwedErasedByReset) {
			continue // A reset erased the store, and everything of the plugin's in it: nothing is owed, and nothing is left to settle.
		}
		if recordErr != nil {
			errs = append(errs, err, recordErr)
			continue
		}
		pm.installLogger().Warnw(ctx, failedInstallOwed, "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
	return errors.Join(errs...)
}

// oweFailedInstall records the erasure of what a first installation left outside its directory as owed, for a rollback that cannot
// stop its candidate and so cannot erase: the plugin's process is gone and its bind retired, but a stop did not complete, and the
// ID is held as requiring recovery, which a person ends by hand. Nothing else answers for the plugin's records then. Without a
// record on the list the installation that follows the recovery is served what was entered while the first one loaded; with it,
// settleOwedBeforeInstall erases them first, before any installation of the ID, archive or development link, and OwnerView
// refuses them until then. The list needs neither the store nor the process. It answers nil when the erasure is owed, when no
// observer keeps a list, and when a reset of the store has erased the store and the list since the stop failed (nothing is owed any
// more: the plugin's bind is retired, and what it wrote went with the reset), and otherwise the error of the list that could not record
// it, which is the state that this leaves: the plugin's records in the store, neither erased nor owed.
func (pm *pluginManager) oweFailedInstall(ctx context.Context, pluginID string, cause error) error {
	var errs []error
	recorded := false
	for _, observer := range pm.uninstallObservers {
		settler, ok := observer.(owedSettler)
		if !ok {
			continue
		}
		err := settler.record(pluginID)
		if errors.Is(err, errOwedErasedByReset) {
			continue // A reset erased the store since the stop failed, and the plugin's bind is retired: nothing can be owed any more.
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		recorded = true
	}
	if recorded && len(errs) == 0 {
		pm.installLogger().Warnw(ctx, failedInstallOwed, "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(cause))
	}
	return errors.Join(errs...)
}

// settleInterruptedInstall is what the start does for a first installation that the host died in. Its recovery marker says that
// the installation never committed (the commit is the inventory and a committed marker), and an inventory with no entry for
// the plugin says that the commit did not begin, so the plugin is not installed and owns no credential record: they are erased
// or owed, as when the installation rolls back (eraseFailedInstall). An inventory that lists the plugin, or cannot be read,
// leaves the records as they are: the installation may have committed, which the marker alone does not say, and what is not
// known is not erased. What cannot be settled here is logged, and stays for the person who recovers the installation.
func (pm *pluginManager) settleInterruptedInstall(recovery *archiveRecovery) {
	// A marker of another copy of the home, or a plugin whose process may still run, gives nothing the authority to erase.
	if !recovery.firstInstall() || recovery.committed || recovery.foreign || pm.processMayRun(recovery.ID) != nil {
		return
	}
	states, err := pm.readPluginStateJSON()
	if err != nil {
		return
	}
	for _, state := range states {
		if state.ID == recovery.ID {
			return
		}
	}
	if err = pm.eraseInterruptedInstall(recovery); err != nil {
		pm.installLogger().Warnw(pm.installBaseContext(), failedInstallNotSettled, "pluginID", recovery.ID, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// eraseInterruptedInstall is eraseFailedInstall as a start makes it, within its budget for erasing.
func (pm *pluginManager) eraseInterruptedInstall(recovery *archiveRecovery) error {
	ctx, cancel := context.WithTimeout(pm.installBaseContext(), pm.startupUninstallBudget())
	defer cancel()
	return pm.eraseFailedInstall(ctx, recovery.ID)
}

// settleOwed erases what every owner on the list owes, and removes the records of bindings that are owed a removal, at the start of
// the host. An owner leaves the list when the store has erased it; the others stay, and the answer joins what went wrong with them.
// A store that cannot be read leaves the lists as they are, and is not an error here. What goes wrong with the removals is logged here
// (logRemovalsNotSettled) and is not part of the answer, which is the erasures': a list of removals that cannot be used says nothing
// about the erasures.
func (c *CredentialRecords) settleOwed(ctx context.Context) error {
	// Not a person's request: it never prompts, and what cannot be erased now stays owed (see CredentialRecords).
	ctx = keycustody.WithoutPrompts(ctx)
	if err := c.mu.enter(ctx); err != nil {
		return err
	}
	defer c.mu.leave()
	owners, err := c.owed.read()
	if err != nil {
		return err
	}
	removals, removalsErr := c.removalOwners()
	if removalsErr != nil {
		c.logRemovalsNotSettled(ctx, removalsErr)
	}
	if len(owners) == 0 && len(removals) == 0 || c.startUnanswered {
		return nil
	}
	store, err := c.storeFor(ctx)
	if err != nil {
		if len(owners) == 0 {
			return nil
		}
		return err
	}
	var errs []error
	for _, owner := range owners {
		err = c.settleLocked(ctx, store, owner)
		if errors.Is(err, errStoreNotReady) {
			break
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	if err = c.settleRemovalsLocked(ctx, store, removals); err != nil {
		c.logRemovalsNotSettled(ctx, err)
	}
	return errors.Join(errs...)
}

// learnBindingOwners lists the records of bindings of every owner once, when the host starts, and keeps the owners that hold one
// (knowsNoBindings). The listing is the store's: a store that cannot be used (a keychain that is locked) gives none, which leaves the
// host not knowing for the run. It never prompts, and it waits for nothing that a person holds that its own context does not end. A record
// that cannot be authenticated is listed as damaged, and its owner is one that holds a record.
func (c *CredentialRecords) learnBindingOwners(ctx context.Context) {
	if c.startUnanswered {
		return
	}
	ctx = keycustody.WithoutPrompts(ctx)
	if err := c.mu.enter(ctx); err != nil {
		return
	}
	defer c.mu.leave()
	store, err := c.storeFor(ctx)
	if err != nil {
		return
	}
	summaries, err := store.ListWithDamaged(ctx, "", credentialstore.KindBinding)
	if err != nil {
		return
	}
	c.unbindMu.Lock()
	defer c.unbindMu.Unlock()
	if c.holds == nil {
		c.holds = make(map[string]struct{})
	}
	for _, summary := range summaries {
		c.holds[summary.Owner] = struct{}{}
	}
	c.holdsKnown = true
}

// StoreDidNotAnswerAtStart tells the records, before the manager's Initialize, that the store did not answer within the budget
// of the start. The start's own reads of it are then not made: what is owed stays owed, and the owners of bindings stay unknown,
// as with a store that cannot be read. Every later use asks the store as it always does.
func (c *CredentialRecords) StoreDidNotAnswerAtStart() { c.startUnanswered = true }

// settleOwner erases what the owner owes, if it is on the list.
func (c *CredentialRecords) settleOwner(ctx context.Context, owner string) error {
	// Not a person's request: it never prompts, and an install goes on with the erasure left owed (see CredentialRecords).
	ctx = keycustody.WithoutPrompts(ctx)
	if err := c.mu.enter(ctx); err != nil {
		return err
	}
	defer c.mu.leave()
	owners, err := c.owed.read()
	if err != nil || !slices.Contains(owners, owner) {
		return err
	}
	store, err := c.storeFor(ctx)
	if err != nil {
		return errors.Join(errStoreNotReady, err)
	}
	return c.settleLocked(ctx, store, owner)
}

// settleLocked has the store erase what the owner owes, and takes the owner off the list when it has. The caller holds
// the lock, which is what keeps two settlements of one owner apart: the later one finds the owner gone from the list
// and does not erase what the plugin wrote in between. A store that is locked, or whose custody did not answer, is
// errStoreNotReady and changes nothing. An owner that the store cannot name owns no record, and leaves the list. The recipes of
// other plugins that name the owner as their issuer are erased with its records (eraseIssuedBy), so that the owner is not taken off
// the list while one is left: a plugin installed under its ID inherits none.
func (c *CredentialRecords) settleLocked(ctx context.Context, store recordStore, owner string) error {
	err := eraseOwnerOf(ctx, store, owner)
	if err == nil {
		err = eraseIssuedBy(ctx, store, owner)
	}
	// Only a settlement that succeeded is a change: one that fails is tried again by the next read, and a listener that reads
	// would wake itself for as long as it fails.
	if err == nil {
		c.noteChange()
	}
	switch {
	case err == nil, errors.Is(err, credentialstore.ErrInvalid):
		if err = c.owed.remove(owner); err != nil {
			return err
		}
		// The removals that the owner was owed end with its records: none is left to remove. An entry that cannot be taken off the list
		// is a duplicate, which the next settlement finds no record for.
		c.endUnbinds(owner)
		return nil
	case errors.Is(err, credentialstore.ErrLocked):
		return errors.Join(errStoreNotReady, err)
	default:
		return err
	}
}

// settled returns the store for a read or a write of the owner's records, once what an uninstall of the owner left owed has
// been erased, and refuses when it cannot be: with ErrOwedListUnreadable when the list cannot be relied on, whoever the
// owner is, and with ErrErasureOwed when the owner is on the list and the store could not erase it. The store is the one
// for this attempt: the one the host holds while it can be used, else one opened now, so that a store that became
// readable since an uninstall settles here before the first access. A read or a write of the owner's records of bindings
// (bindings) has the removals that the owner is owed made as well (credential_unbind.go), and refuses, with the store's own
// error or with ErrRemovalListUnusable, where they cannot be made: no record of a removed connection is read or written over,
// and no other record is held up by them.
func (c *CredentialRecords) settled(ctx context.Context, owner string, bindings bool) (recordStore, error) {
	store, _, err := c.settledOwing(ctx, owner, bindings)
	return store, err
}

// settledOwing is settled, and also returns the plugins that the list held when it was looked at, but for the owner, whose erasure
// it has made. A recipe of the owner's that names one of them as its issuer is read, listed or written only once the erasure of that
// plugin is made as well, and what was read before it was made is read again (OwnerRecords): the list is read first, so that an
// erasure that another caller makes meanwhile is not taken for one that was never owed.
func (c *CredentialRecords) settledOwing(ctx context.Context, owner string, bindings bool) (recordStore, []string, error) {
	if err := c.mu.enter(ctx); err != nil {
		return nil, nil, err
	}
	defer c.mu.leave()
	owners, err := c.owed.read()
	if err != nil {
		return nil, nil, err
	}
	store, err := c.storeFor(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err = c.legacyLocked(ctx, store); err != nil {
		return nil, nil, err
	}
	if slices.Contains(owners, owner) {
		if err = c.settleLocked(ctx, store, owner); err != nil {
			return nil, nil, errors.Join(ErrErasureOwed, err)
		}
		owners = slices.DeleteFunc(owners, func(owed string) bool { return owed == owner })
	}
	if bindings {
		if err = c.settleUnbindsLocked(ctx, store, owner); err != nil {
			return nil, nil, err
		}
	}
	return store, owners, nil
}

// ErrLegacyCredentialRecords refuses every use of a credential store that holds a credential owned by a plugin. Before the host owned
// the credentials, each was kept as a record of the plugin that it was entered for, and a host that owns them reads no such record: nothing
// of it is converted or read, and a person is told, in the same words every time, to reset the credential store, which erases it with
// the rest and leaves the host as a first run finds it (CredentialService.ResetCredentialStore).
var ErrLegacyCredentialRecords = errors.New("plugin: the credential store holds credentials of an earlier form that this version does not read")

// legacyLocked refuses a store that holds a record of kind credential whose owner is not the host's (ErrLegacyCredentialRecords), and
// answers nil for one that holds none. A store that cannot be listed now (Empty, which holds nothing, or one that is locked, which
// every other call of the records refuses in its own words) is not looked at, and is looked at again at its next use. A store that held
// no such record is not looked at again: nothing that this host writes is one, and the one that has none stays so until it is reset. One
// that holds one is looked at again at every use, so that the uninstall of the plugin that owned it, which erases it, ends the refusal.
// The caller holds mu.
func (c *CredentialRecords) legacyLocked(ctx context.Context, store recordStore) error {
	if c.legacyClean || store.State() != credentialstore.Ready {
		return nil
	}
	summaries, err := store.ListWithDamaged(ctx, "", credentialstore.KindCredential)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(summaries, func(summary credentialstore.Summary) bool { return summary.Owner != credentialstore.HostOwner }) {
		return ErrLegacyCredentialRecords
	}
	c.legacyClean = true
	return nil
}

// settleIssuer has the erasure that an uninstall of the plugin left owed made in the store of a read or a write of a recipe that names
// the plugin as its issuer, as settled does for the owner of the records: the plugin that is installed under the ID since inherits
// nothing of what the recipes of its predecessor were made for, and they are erased with its records (eraseIssuedBy). It does nothing
// when the plugin is not owed an erasure now, which is what a settlement that another caller made leaves, and refuses, with
// ErrErasureOwed, where it cannot make it.
func (c *CredentialRecords) settleIssuer(ctx context.Context, store recordStore, issuer string) error {
	if err := c.mu.enter(ctx); err != nil {
		return err
	}
	defer c.mu.leave()
	owners, err := c.owed.read()
	if err != nil || !slices.Contains(owners, issuer) {
		return err
	}
	if err = c.settleLocked(ctx, store, issuer); err != nil {
		return errors.Join(ErrErasureOwed, err)
	}
	return nil
}

// clearIndexLists says whether the file of the credential store, which cannot be opened with its key now, lists a record under the id: the one
// thing that the host asks of what the file says without its key (credentialstore.Store.UnauthenticatedIndex), and an answer that nothing
// authenticates (see startWithoutTheKey for what may be decided from it). It is a read that changes nothing, of the store that this attempt has, as
// the reads of an owner's records are: it settles no erasure and makes no removal. The index itself never asks the key custody; the store for the
// attempt is the one that storeFor gives, which for a held store that is locked is one opened again, and that asks the custody under the caller's
// context, which for a start does not wait for a person (LoadCredentialBindings), so it never prompts. It takes the entries of every owner and looks
// at the id alone, so that an entry of another owner or kind under it is a record that is there all the same. An index that has an entry that is not
// well formed is not taken for the store's, and is an error (indexTrusted).
func (c *CredentialRecords) clearIndexLists(ctx context.Context, id string) (bool, error) {
	if err := c.mu.enter(ctx); err != nil {
		return false, err
	}
	defer c.mu.leave()
	store, err := c.storeFor(ctx)
	if err != nil {
		return false, err
	}
	entries, err := store.UnauthenticatedIndex(ctx, "", "")
	if err != nil {
		return false, err
	}
	if !indexTrusted(entries) {
		return false, errIndexUntrusted
	}
	return slices.ContainsFunc(entries, func(entry credentialstore.IndexEntry) bool { return entry.ID == id }), nil
}

// errIndexUntrusted is the answer for a clear index that has an entry which the host's store could not have made.
var errIndexUntrusted = errors.New("plugin: the clear index of the credential store has an entry that is not well formed")

// indexTrusted says whether the clear index of a store that could not be opened with its key can be taken for the store's: every entry is well formed
// for its kind, its owner is a name that a plugin has, and the ids are in strictly ascending order, which is that no id is listed twice. The id of a
// record of bindings is one that the host makes itself, so it has exactly the shape of bindingRecordID, and damage to it that leaves a character that is
// not of that shape is found. What cannot be found is damage that leaves a well formed id: the digits are those of a digest that only the connection's
// own ID reproduces, and a flipped bit of a hexadecimal digit can leave another (startWithoutTheKey says what is accepted of that). It is the host's
// check of what the store lists: the store says what the file says and holds no opinion on the ids of the records that the host makes.
func indexTrusted(entries []credentialstore.IndexEntry) bool {
	for i := range entries {
		entry := &entries[i]
		if i > 0 && entries[i-1].ID >= entry.ID {
			return false
		}
		if !indexOwnerValid(entry.Owner) {
			return false
		}
		switch entry.Kind {
		case credentialstore.KindBinding:
			if !bindingRecordIDShaped(entry.ID) {
				return false
			}
		case credentialstore.KindCredential:
		default:
			return false
		}
	}
	return true
}

// indexOwnerValid says whether the owner is a name that a plugin's ID is: of the characters that the store allows an owner, and no longer than it allows.
func indexOwnerValid(owner string) bool {
	if owner == "" || len(owner) > credentialstore.MaxOwnerBytes {
		return false
	}
	for i := range len(owner) {
		c := owner[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// OwnerView returns the credential store as one plugin's records, once what an uninstall of the plugin left owed has been erased: the
// plugin's bindings, which are the grants that say which credentials it may read, and no record of any other kind. A credential is
// the host's and not the plugin's (HostView), so a plugin's view reaches no credential, whatever id it is given. It is the one function
// that hands a plugin's records to code that acts for a plugin: every read and every write of them goes through it, and it refuses
// (ErrErasureOwed, ErrOwedListUnreadable) where it cannot settle first. The owner that the host keeps its own credentials under
// (credentialstore.HostOwner) is no plugin's, whatever name a caller gives a plugin, and is refused as an empty owner is.
//
// How a later reader cannot get around it: OwnerRecords has no exported field and no constructor but this function and HostView, and
// every one of its methods settles again before it touches the store, so a view obtained before an uninstall and used
// after the plugin was installed again is checked again. The store itself is held only by CredentialRecords, in a field
// that is not exported, and nothing that this package exports returns it, or a custody: a test of the exported
// declarations fails when one mentions either. wireCredentialStore gives the store to NewCredentialRecords in a closure,
// keeps no other reference, and returns these records to the host, which is where a reader takes them from. A handle that
// other code opens with credentialstore.Open is not stopped by the compiler, and is not held to this door, so the set of
// packages that import the store or the custody is fixed by a test, which fails when a package is added to it.
func (c *CredentialRecords) OwnerView(ctx context.Context, owner string) (*OwnerRecords, error) {
	if owner == "" || owner == credentialstore.HostOwner {
		// An empty owner matches every owner in the store's List, and the host's owner is the host's own: no plugin acts as it.
		return nil, fmt.Errorf("%w: owner", credentialstore.ErrInvalid)
	}
	if _, err := c.settled(ctx, owner, false); err != nil {
		return nil, err
	}
	return &OwnerRecords{records: c, owner: owner, kind: credentialstore.KindBinding}, nil
}

// HostView returns the credential store as the host's credentials, which no plugin owns: the credentials that a person entered and the
// recipes of the credentials that plugins issue (credential_issued.go), the records of kind credential, and no record of any other
// kind. It settles what an uninstall of a plugin left owed before it hands out a view, as OwnerView does, and a recipe that names a
// plugin whose erasure is owed as its issuer is read, listed or written only once that erasure has been made (OwnerRecords), so that a
// plugin installed under its ID inherits none. It is host code's door: no call of a plugin reaches it, because a plugin is served only
// the leases of the credentials that its bindings name, through references that the host minted for those.
func (c *CredentialRecords) HostView(ctx context.Context) (*OwnerRecords, error) {
	if _, err := c.settled(ctx, credentialstore.HostOwner, false); err != nil {
		return nil, err
	}
	return &OwnerRecords{records: c, owner: credentialstore.HostOwner, kind: credentialstore.KindCredential}, nil
}

// OwnerRecords is the credential store as one owner sees it: the records of that owner and of one kind, and no other's. A plugin's
// view (OwnerView) holds its bindings, and the host's (HostView) the credentials, so that neither can touch the other kind: a record
// of the other kind is not found, and one is refused when it is written. Its methods are the store's, with the owner and the kind
// fixed, and each of them first settles an erasure that an uninstall of the owner left owed, or refuses; one that reads, lists or
// writes a recipe settles that of the recipe's issuer too. It does not keep a write from the erase that an uninstall of the
// owner makes: whoever reads a record to write it back takes the gate of the writes first (CredentialRecords.enterWrites), before it
// reads, and keeps it until it has written, which is what makes the erase wait for the write and what makes a later write find the
// owner gone.
type OwnerRecords struct {
	records *CredentialRecords
	owner   string
	kind    credentialstore.Kind
}

// binds says whether the view is of records of bindings, whose reads and writes have the removals that are owed made first.
func (o *OwnerRecords) binds() bool { return o.kind == credentialstore.KindBinding }

// List returns the view's records, in order of id, without their secrets.
func (o *OwnerRecords) List(ctx context.Context) ([]credentialstore.Summary, error) {
	store, owing, err := o.records.settledOwing(ctx, o.owner, o.binds())
	if err != nil {
		return nil, err
	}
	summaries, err := store.List(ctx, o.owner, o.kind)
	if err != nil {
		return nil, err
	}
	again, err := o.settleIssuersOf(ctx, store, owing, summaries)
	if err != nil {
		return nil, err
	}
	if again {
		return store.List(ctx, o.owner, o.kind)
	}
	return summaries, nil
}

// ListWithDamaged is List for a reader that has to see a record that cannot be authenticated, to say it is damaged and to remove it
// (Delete): such a record is listed with Damaged set, and with nothing else of it but its id and its kind, where List fails for it.
func (o *OwnerRecords) ListWithDamaged(ctx context.Context) ([]credentialstore.Summary, error) {
	store, owing, err := o.records.settledOwing(ctx, o.owner, o.binds())
	if err != nil {
		return nil, err
	}
	summaries, err := store.ListWithDamaged(ctx, o.owner, o.kind)
	if err != nil {
		return nil, err
	}
	again, err := o.settleIssuersOf(ctx, store, owing, summaries)
	if err != nil {
		return nil, err
	}
	if again {
		return store.ListWithDamaged(ctx, o.owner, o.kind)
	}
	return summaries, nil
}

// Get returns the view's record with the id. A record of another owner or of another kind is not found, and nothing of it is returned.
func (o *OwnerRecords) Get(ctx context.Context, id string) (credentialstore.Record, error) {
	store, owing, err := o.records.settledOwing(ctx, o.owner, o.binds())
	if err != nil {
		return credentialstore.Record{}, err
	}
	record, err := o.getIn(ctx, store, id)
	if err != nil {
		return credentialstore.Record{}, err
	}
	issuer, owed := o.issuerOwing(owing, record.Kind, record.Meta)
	if !owed {
		return record, nil
	}
	// The recipe names a plugin that was owed an erasure when this call began, which is made now unless another caller made it, and
	// the erasure takes the recipes that name the plugin: what was read before it was made is not what the store holds.
	record.Wipe()
	if err = o.records.settleIssuer(ctx, store, issuer); err != nil {
		return credentialstore.Record{}, err
	}
	return o.getIn(ctx, store, id)
}

// getIn is Get in a store that the owner's records have settled. A record that fails authentication cannot say whose it is, and is
// the view's if the store lists it among the view's records (it keeps the owner and the kind in the clear): otherwise it is not found.
func (o *OwnerRecords) getIn(ctx context.Context, store recordStore, id string) (credentialstore.Record, error) {
	record, err := store.Get(ctx, id)
	if errors.Is(err, credentialstore.ErrRecordDamaged) {
		damaged, listErr := o.listsDamaged(ctx, store, id)
		switch {
		case listErr != nil:
			return credentialstore.Record{}, listErr
		case !damaged:
			return credentialstore.Record{}, credentialstore.ErrNotFound
		}
		return credentialstore.Record{}, err
	}
	if err != nil {
		return credentialstore.Record{}, err
	}
	if record.Owner != o.owner || record.Kind != o.kind {
		record.Wipe()
		return credentialstore.Record{}, credentialstore.ErrNotFound
	}
	return record, nil
}

// listsDamaged says whether the store lists a record that fails authentication under the id among the view's records.
func (o *OwnerRecords) listsDamaged(ctx context.Context, store recordStore, id string) (bool, error) {
	listed, err := store.ListWithDamaged(ctx, o.owner, o.kind)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(listed, func(summary credentialstore.Summary) bool { return summary.Damaged && summary.ID == id }), nil
}

// Put stores a record as the view's, whatever owner the record names. A record of another kind than the view's is refused.
func (o *OwnerRecords) Put(ctx context.Context, record credentialstore.Record) error {
	if record.Kind != o.kind {
		return fmt.Errorf("%w: kind", credentialstore.ErrInvalid)
	}
	store, owing, err := o.records.settledOwing(ctx, o.owner, o.binds())
	if err != nil {
		return err
	}
	if issuer, owed := o.issuerOwing(owing, record.Kind, record.Meta); owed {
		// A recipe for a plugin that is owed an erasure is written once it is made: it would be erased with the rest, and the plugin
		// installed under the ID would have none.
		if err = o.records.settleIssuer(ctx, store, issuer); err != nil {
			return err
		}
	}
	if o.binds() {
		// After the settlement, which can end the owner's records and so take it out of the owners that hold one: noted before it, the
		// owner would be left out of them while the store holds the record that is written next.
		o.records.noteBindingOwner(o.owner)
	}
	record.Owner = o.owner
	err = store.Put(ctx, record)
	o.records.noteWrite(record.ID, err)
	return err
}

// issuerOwing says whether the metadata is that of a recipe, or of a lease of the lease journal, whose issuer is one of the plugins that
// were owed an erasure (settledOwing), and which. Only the host's view holds either.
func (o *OwnerRecords) issuerOwing(owing []string, kind credentialstore.Kind, meta map[string]string) (string, bool) {
	if len(owing) == 0 {
		return "", false
	}
	issuer, named := issuerNamedBy(kind, meta)
	if !named || !slices.Contains(owing, issuer) {
		return "", false
	}
	return issuer, true
}

// issuerNamedBy is the plugin whose issuer made what the metadata of a record is of: the credential that a recipe says, or the lease that
// an entry of the journal says. A record that is neither names none.
func issuerNamedBy(kind credentialstore.Kind, meta map[string]string) (string, bool) {
	if recipe, issued := decodeIssuedMeta(kind, meta); issued {
		return recipe.issuerPlugin, true
	}
	if entry, journaled := decodeJournalMeta(kind, meta); journaled {
		return entry.issuerPlugin, true
	}
	return "", false
}

// settleIssuersOf has the erasure made that each plugin is owed which a recipe among the summaries names as its issuer, and says whether
// there was one: the erasure takes the recipes that name the plugin, so that what was listed is listed again.
func (o *OwnerRecords) settleIssuersOf(
	ctx context.Context, store recordStore, owing []string, summaries []credentialstore.Summary,
) (bool, error) {
	var settled []string
	for _, summary := range summaries {
		issuer, owed := o.issuerOwing(owing, summary.Kind, summary.Meta)
		if !owed || slices.Contains(settled, issuer) {
			continue
		}
		if err := o.records.settleIssuer(ctx, store, issuer); err != nil {
			return false, err
		}
		settled = append(settled, issuer)
	}
	return len(settled) > 0, nil
}

// Delete removes the view's record with the id. A record of another owner or of another kind is not found, and none of it is removed:
// the store removes by id alone, so the owner and the kind are checked here, by reading the record first. The two calls are not one
// step. That does not let one view remove another's record, because an id is the view's until this removes it and the store refuses a
// record whose id it holds for another owner; it would, for an id that another owner could be given in the instant between the
// two calls, which an id that the host makes at random is not. A record that fails authentication cannot be read to say whose it is, and
// is the view's if the store lists it among the view's (it keeps the owner and the kind in the clear): it is removed all the same,
// which is the one way out of a record that nothing can read. A record that was deleted, with its last steps owed or not, is told to
// the records' deleted hook (CredentialRecords.deleted) before Delete returns, whoever deleted it, when it is a credential: a record
// that is still in the store, because the delete failed, is not.
func (o *OwnerRecords) Delete(ctx context.Context, id string) error {
	store, err := o.records.settled(ctx, o.owner, o.binds())
	if err != nil {
		return err
	}
	err = o.deleteIn(ctx, store, id)
	o.records.noteWrite(id, err)
	if o.kind == credentialstore.KindCredential && o.records.deleted != nil && (err == nil || errors.Is(err, credentialstore.ErrCommitIncomplete)) {
		o.records.deleted(id)
	}
	return err
}

// deleteIn is Delete in a store that the owner's records have settled.
func (o *OwnerRecords) deleteIn(ctx context.Context, store recordStore, id string) error {
	record, err := store.Get(ctx, id)
	if errors.Is(err, credentialstore.ErrRecordDamaged) {
		return o.deleteDamaged(ctx, store, id)
	}
	if err != nil {
		return err
	}
	owned := record.Owner == o.owner && record.Kind == o.kind
	record.Wipe()
	if !owned {
		return credentialstore.ErrNotFound
	}
	return store.Delete(ctx, id)
}

// deleteDamaged removes the record under the id, which failed authentication, if the store lists it as damaged among the view's.
func (o *OwnerRecords) deleteDamaged(ctx context.Context, store recordStore, id string) error {
	damaged, err := o.listsDamaged(ctx, store, id)
	if err != nil {
		return err
	}
	if !damaged {
		return credentialstore.ErrNotFound
	}
	return store.Delete(ctx, id)
}
