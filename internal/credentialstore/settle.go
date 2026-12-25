package credentialstore

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// class says what a name in the directory holds.
type class int

const (
	// classAbsent: nothing is there.
	classAbsent class = iota
	// classBlocked: something that is not a private regular file, or that cannot be
	// opened as one. Nothing here touches it.
	classBlocked
	// classUnsupported: a file of a format version this build does not know. An older
	// build never settles, moves or removes what a newer one wrote.
	classUnsupported
	// classJunk: a regular file that is not a whole generation and not the wipe signature:
	// torn, empty, damaged or larger than the format allows.
	classJunk
	// classZero: a regular file of zeros, not empty and no larger than the format allows. That
	// is what this package's own wipe leaves in a file, and every change overwrites the
	// generation it supersedes, so that a power loss that undoes the renames and not the
	// overwrite leaves zeros under the name that the generation had. As the store file it is
	// as good as absent for a whole temporary file, which is made the store's over it, and
	// not for a whole old file, beside which it locks the store as damaged; as the temporary
	// or the old file it is junk, and never made anything.
	classZero
	// classWhole: a regular file with the structure of a generation. Whether it is
	// one is for the file tag to say.
	classWhole
)

// candidate is what was found at one of the three names.
type candidate struct {
	name  string
	class class
	// data is what a whole candidate holds, for its tag; image is what it parses to.
	data  []byte
	image *fileImage
	// authentic says that the tag of a whole candidate verified with the store's key:
	// then it is a generation of the store.
	authentic bool
}

func absent(name string) *candidate {
	return &candidate{name: name, class: classAbsent, data: nil, image: nil, authentic: false}
}

// genuine says that the candidate is a generation of the store: its tag verified.
func (c *candidate) genuine() bool {
	return c != nil && c.class == classWhole && c.authentic
}

func (c *candidate) generation() uint64 { return c.image.header.generation }

// seen is what a look at a name found, without reading it.
type seen struct {
	present bool
	regular bool
}

// lstat is Lstat through the root of each of the names: a link is not followed, and
// nothing can lead out of the directory. A name that is not there is not present.
func (s *Store) lstat(names ...string) ([]seen, error) {
	directory, err := s.root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	found := make([]seen, len(names))
	for i, name := range names {
		info, statErr := directory.Lstat(name)
		switch {
		case errors.Is(statErr, fs.ErrNotExist):
		case statErr != nil:
			return nil, statErr
		default:
			found[i] = seen{present: true, regular: info.Mode().IsRegular()}
		}
	}
	return found, nil
}

// look says, without reading anything, what each of the three names is.
func (s *Store) look() ([slots]seen, error) {
	var all [slots]seen
	names := slotNames()
	found, err := s.lstat(names[:]...)
	if err != nil {
		return all, err
	}
	copy(all[:], found)
	return all, nil
}

// inspect reads the three names. It never reads more than the largest valid file from
// one of them, and it does not follow a link or open anything that is not a regular
// file, so that a FIFO cannot hold it.
func (s *Store) inspect() ([slots]*candidate, error) {
	var cands [slots]*candidate
	found, err := s.look()
	if err != nil {
		return cands, err
	}
	for slot, name := range slotNames() {
		if cands[slot], err = s.classify(name, found[slot]); err != nil {
			return cands, err
		}
	}
	return cands, nil
}

// classify reads what is at a name that look saw.
func (s *Store) classify(name string, found seen) (*candidate, error) {
	c := absent(name)
	if !found.present {
		return c, nil
	}
	if !found.regular {
		c.class = classBlocked
		return c, nil
	}
	file, _, err := s.root.OpenPrivateFile(name, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		c.class = classBlocked
		return c, nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(s.maxFile)+1))
	if err != nil {
		return nil, err
	}
	image, err := parseFile(data, s.maxFile)
	switch {
	case errors.Is(err, errUnsupportedVersion):
		c.class = classUnsupported
	case err != nil && isWipe(data, s.maxFile):
		c.class = classZero
	case err != nil:
		c.class = classJunk
	default:
		c.class, c.data, c.image = classWhole, data, image
	}
	return c, nil
}

// isWipe says that data is what this package's own wipe leaves in a file: zeros, at least one
// and no more than the format allows. An empty file is not a wipe (the wipe overwrites what
// there is and never truncates), and neither is a file larger than any the store wrote, which
// the wipe removes without overwriting.
func isWipe(data []byte, limit int) bool {
	if len(data) == 0 || len(data) > limit {
		return false
	}
	for _, b := range data {
		if b != 0 {
			return false
		}
	}
	return true
}

// errCleanUp is the answer of a settlement that put the newest generation in the store's
// name and could not remove what it supersedes. The store is Ready and the generation is
// authenticated (or nothing is a generation and the store is empty): only the leftover is not gone.
// That fails what writes and not what reads or opens.
var errCleanUp = errors.New("credentialstore: what the newest generation supersedes could not be removed")

// settle is settleFiles that remembers whether it finished. A settlement that fails part
// way (a leftover that could not be wiped, a move that could not be flushed) is owed again:
// the next operation of a live Store settles once more, though what a look at the directory
// shows is a layout the Store would otherwise accept, and not only the next Open.
func (s *Store) settle(ctx context.Context) error {
	s.owed = false
	err := s.settleFiles(ctx)
	if err != nil {
		s.owed = true
	}
	return err
}

// settleFiles looks at what is in the directory, decides which generation is the store's,
// puts it in the store's name and removes what it supersedes, and sets the state and
// the image from the result. The caller holds the directory's lock.
//
// The wipe signature is a file of zeros (isWipe): what this package's own wipe leaves, which
// every change makes of the generation it supersedes, and which a power loss that undoes the
// renames and not the overwrite leaves under the name that generation had. Nothing else this
// package does leaves one.
//
// What it does, and why it is safe, in order:
//
//   - A name that holds something that is not a private regular file locks the store
//     as damaged, and a name that holds a file of another format version locks it as
//     unsupported: nothing is touched.
//   - A store file that is there and is neither a generation nor the wipe signature (empty,
//     torn, garbage, larger than the format allows) locks the store as damaged: nothing is
//     touched, and nothing beside it is made the store's. No write of this package leaves
//     one: the store's name only ever receives a complete, flushed file by rename, and the
//     only file overwritten in place is one that is about to be removed.
//   - The files that have the structure of a generation are the candidates. If they
//     are not all of one store (store id, key id, custody), or the key is not there to
//     verify their tags (no custody, locked, no key, another kind of custody, a key
//     that is damaged), the store is locked for that cause and nothing at all is
//     touched, junk included: without the key, structure alone does not say which
//     file is the store's, so nothing is moved and nothing is removed. A later Open,
//     with the key, settles it.
//   - A store file with the structure of a generation whose tag does not verify locks the
//     store as damaged and nothing is touched: it is corruption, or someone's change, and
//     it is never replaced by another file.
//   - A whole, authenticated temporary file is made the store's when there is no store
//     file or the store file is the wipe signature: that is what a rewrite that stopped
//     between its two renames, a first write that stopped before its rename, or a change
//     whose renames a power loss undid, leaves. It rolls forward, and never back.
//   - An old file that is a whole, authenticated generation is made the store's only when
//     the store's name is absent and there is no temporary file at all. A crash of the
//     process between a change's two renames leaves the temporary file too, which rolls
//     forward; this shape is what a power loss leaves that keeps the first rename and
//     loses the temporary file's name, or that undoes the rename back of a failed change
//     and keeps the removal of its temporary file. A store file that is the wipe signature
//     beside a whole old file, and no whole temporary file, is not that shape: the store is
//     locked as damaged and nothing is touched. An old file beside a temporary file that is
//     not a generation (a failed change's, overwritten, where a power loss undid the rename
//     back and kept the overwrite) is not what a write leaves either: the same, and the
//     store is intact in the old file.
//   - The candidates whose tag verifies are the generations. They must not grow in
//     generation along the temporary file, the store file, the old file; a directory
//     where they do cannot have been made by a write, and the store is locked as
//     damaged, nothing touched. Otherwise the newest generation, the first of them in
//     that order, is the store's.
//   - A temporary file that is made the store's is synced first and read back against the
//     bytes that were authenticated, before anything is renamed or removed on its strength.
//   - If it is not in the store's name it is renamed there, after setting the
//     generation that is in the store's name aside as the old file, as the write that
//     made the temporary file would have. An old file that was there is overwritten and
//     removed first. A renamed file is never overwritten.
//   - What is left is removed, overwritten with zeros first: a file that is not a
//     generation (torn, zeros, damaged, failing its tag), and a generation that the
//     store's one supersedes, in either mode (where the store's name is not known to be on
//     the disk the store file has just been read from the disk and authenticated in this
//     settlement, which is the read back that a change makes).
//   - With no generation at all, the store is empty, and the temporary file, the store file
//     and the old file, which are junk or the wipe signature, are removed. The exception is
//     an old file that is junk and not the wipe signature: it is not what a write leaves,
//     and the store is locked as damaged with nothing touched.
func (s *Store) settleFiles(ctx context.Context) error {
	cands, err := s.inspect()
	if err != nil {
		return ErrIO
	}
	if state, found := lockedBy(&cands); found {
		s.state, s.image = state, nil
		return nil
	}
	if cands[slotStore].class == classJunk {
		s.state, s.image = LockedDamaged, nil
		return nil
	}
	wholes := wholeOnes(&cands)
	if len(wholes) == 0 {
		return s.settleWithoutGenerations(&cands)
	}
	if !sameStore(wholes) {
		s.state, s.image = LockedDamaged, nil
		return nil
	}
	state, err := s.authenticate(ctx, wholes)
	if err != nil {
		return err
	}
	if state != Ready {
		s.state, s.image = state, nil
		return nil
	}
	if !storeFileFits(&cands) {
		s.state, s.image = LockedDamaged, nil
		return nil
	}
	winner, ordered := newest(&cands)
	if !ordered {
		s.state, s.image = LockedDamaged, nil
		return nil
	}
	return s.arrange(&cands, winner)
}

// storeFileFits says that the directory is as a write of this package can have left it, as far
// as the store file goes: it is a generation of the store; or it is the wipe signature, and a
// whole, authenticated temporary file can be made the store's; or it is not there, and a whole,
// authenticated temporary file can, or there is no temporary file at all and a whole,
// authenticated old file can. A store file that fails its tag is never replaced, and a store
// file of zeros is never replaced by the old file.
func storeFileFits(cands *[slots]*candidate) bool {
	store := cands[slotStore]
	if store.class == classWhole {
		return store.authentic
	}
	if cands[slotNew].genuine() {
		return true
	}
	return store.class == classAbsent && cands[slotNew].class == classAbsent && cands[slotOld].genuine()
}

// lockedBy says whether something in the directory locks the store without a look at
// the key: a file of another version, or what is not a file.
func lockedBy(cands *[slots]*candidate) (State, bool) {
	blocked := false
	for _, c := range cands {
		switch c.class {
		case classUnsupported:
			return LockedUnsupportedVersion, true
		case classBlocked:
			blocked = true
		case classAbsent, classJunk, classZero, classWhole:
		}
	}
	if blocked {
		return LockedDamaged, true
	}
	return Ready, false
}

// wholeOnes returns the candidates that have the structure of a generation.
func wholeOnes(cands *[slots]*candidate) []*candidate {
	var wholes []*candidate
	for _, c := range cands {
		if c.class == classWhole {
			wholes = append(wholes, c)
		}
	}
	return wholes
}

// sameStore says that every candidate is a generation of one store, under one key.
func sameStore(wholes []*candidate) bool {
	head := &wholes[0].image.header
	for _, c := range wholes[1:] {
		h := &c.image.header
		if h.storeID != head.storeID || h.keyID != head.keyID || h.custody != head.custody {
			return false
		}
	}
	return true
}

// newest returns the slot of the newest generation, which is the first of them along
// the temporary file, the store file and the old file, and says whether their
// generations never grow along that order. The caller has checked that there is one.
func newest(cands *[slots]*candidate) (int, bool) {
	winner := -1
	var last uint64
	for slot, c := range cands {
		if !c.genuine() {
			continue
		}
		generation := c.generation()
		switch {
		case winner == -1:
			winner, last = slot, generation
		case generation > last:
			return winner, false
		default:
			last = generation
		}
	}
	return winner, true
}

// settleWithoutGenerations settles a directory in which nothing has the structure of a
// generation, and whose store file, if there is one, is not damaged: it is not there or it is
// the wipe signature. What is there is junk and the wipe signature, and is removed, and the
// store is empty (a first write that stopped, or a change that removed records whose
// generations were all overwritten when the power went), unless the old file is junk and not
// the wipe signature: that is not what a write leaves, and the store is locked as damaged and
// nothing is touched.
func (s *Store) settleWithoutGenerations(cands *[slots]*candidate) error {
	if cands[slotOld].class == classJunk {
		s.state, s.image = LockedDamaged, nil
		return nil
	}
	s.state, s.image = Empty, nil
	for _, c := range cands {
		if c.class == classAbsent {
			continue
		}
		if err := s.discard(c); err != nil {
			return errCleanUp
		}
	}
	return nil
}

// authenticate says whether the key of the store of the candidates is there, and
// marks the candidates whose tag it verifies. They are all of one store, so they
// share one key, and the custody is asked for it once. The order of the checks is the
// contract: the custody kind before the key, because a key of another custody is not
// this custody's to ask for, and the key before the tag. It returns an error only if
// ctx is done.
func (s *Store) authenticate(ctx context.Context, wholes []*candidate) (State, error) {
	head := &wholes[0].image.header
	s.advice = ""
	kind := s.custody.Kind()
	if kind == keycustody.KindUnavailable {
		return LockedNoCustody, nil
	}
	if head.custody != kind {
		return LockedKindMismatch, nil
	}
	key, err := s.custody.Open(ctx, head.keyID)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Empty, ctxErr
		}
		s.advice = keycustody.Advice(err)
		return stateOfCustodyError(err), nil
	}
	defer key.Destroy()
	genuine := false
	err = key.With(func(material []byte) error {
		keys, keyErr := newKeySet(material, head.storeID)
		if keyErr != nil {
			return keyErr
		}
		defer keys.wipe()
		for _, c := range wholes {
			split := len(c.data) - fileTagSize
			c.authentic = keys.verify(c.data[:split], c.data[split:])
			genuine = genuine || c.authentic
		}
		return nil
	})
	if err != nil || !genuine {
		return LockedDamaged, nil
	}
	return Ready, nil
}

// arrange puts the newest generation in the store's name and removes what it
// supersedes, and sets the state from it. The state is set before the leftovers are
// removed: the generation is in place and authenticated, and a leftover that cannot be
// removed is errCleanUp, which a read does not need to wait for.
func (s *Store) arrange(cands *[slots]*candidate, winner int) error {
	durable := false
	if winner != slotStore {
		var err error
		if durable, err = s.install(cands, winner); err != nil {
			return ErrIO
		}
	}
	s.state, s.image = Ready, cands[slotStore].image
	if err := s.cleanUp(cands, durable); err != nil {
		return errCleanUp
	}
	s.forgetFinishedFirstWrite()
	return nil
}

// install renames the winner to the store's name. A generation that is in the store's
// name goes to the old name first, which is what the write that made the temporary
// file would have done; the file at the old name, which that rename replaces, is
// overwritten and removed first (retireOld): a rename would only unname it, with its
// content intact, under a name that a power loss can give back. Whatever else is in the
// store's name is not a generation, or is older than the winner, or is the wipe
// signature, and the rename replaces it. It says whether the winner's name is known to
// be on the disk.
func (s *Store) install(cands *[slots]*candidate, winner int) (bool, error) {
	if winner == slotNew {
		if err := s.syncRecovered(cands[slotNew]); err != nil {
			return false, err
		}
	}
	if winner == slotNew && cands[slotStore].genuine() {
		if err := s.retireOld(cands); err != nil {
			return false, err
		}
		if err := s.step(stepRecoverPark); err != nil {
			return false, err
		}
		if _, err := s.rename(storeName, oldName, stepRecoverSync); err != nil {
			return false, err
		}
		parked := cands[slotStore]
		parked.name = oldName
		cands[slotOld], cands[slotStore] = parked, absent(storeName)
	}
	if err := s.step(stepRecoverRestore); err != nil {
		return false, err
	}
	names := slotNames()
	installed, err := s.rename(names[winner], storeName, stepRecoverSync)
	if err != nil {
		return false, err
	}
	winning := cands[winner]
	winning.name = storeName
	cands[slotStore], cands[winner] = winning, absent(names[winner])
	return installed.durable, nil
}

// syncRecovered makes the bytes of a temporary file that recovery is about to make the store's
// durable, and checks that they are still the bytes that were authenticated, before anything is
// renamed or removed on their strength. A file that was written and not synced when the process died
// is authenticated from the page cache: a directory flush after the rename does not make its content
// durable, and the generation it replaces would then be wiped for a file that a power loss can leave
// without its data. The caller holds the directory's lock.
func (s *Store) syncRecovered(c *candidate) error {
	if err := s.step(stepRecoverFsync); err != nil {
		return err
	}
	file, _, err := s.root.OpenPrivateFile(tempName, os.O_RDWR)
	if err != nil {
		return err
	}
	defer file.Close()
	if err = file.Sync(); err != nil {
		return err
	}
	back := make([]byte, len(c.data)+1)
	read, err := file.ReadAt(back, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if !bytes.Equal(back[:read], c.data) {
		return errChanged
	}
	return nil
}

// retireOld overwrites and removes the old file, if there is one, before the store file is
// set aside over its name.
func (s *Store) retireOld(cands *[slots]*candidate) error {
	if cands[slotOld].class == classAbsent {
		return nil
	}
	if err := s.step(stepRecoverOld); err != nil {
		return err
	}
	if err := s.wipe(oldName); err != nil {
		return err
	}
	cands[slotOld] = absent(oldName)
	return nil
}

// cleanUp removes what is beside the store file, overwriting it with zeros first: what is
// not a generation at once, and a generation that the store's supersedes in either mode.
// Where the store's name is not known to be on the disk (durable says it is, and if it
// does not, the directory is flushed, which says) the store file was read from the disk
// and authenticated in this settlement, which is the read back that a change makes, and
// the overwrite does not wait for a proof that such a file system cannot give. If the power
// goes in that window the store can be lost, which is the price (see the package
// documentation); no generation older than the current one is kept.
func (s *Store) cleanUp(cands *[slots]*candidate, durable bool) error {
	var superseded *candidate
	for slot, c := range cands {
		if slot == slotStore || c.class == classAbsent {
			continue
		}
		if c.genuine() {
			superseded = c
			continue
		}
		if err := s.discard(c); err != nil {
			return err
		}
	}
	if superseded == nil {
		return nil
	}
	if !durable {
		if err := s.step(stepRecoverSync); err != nil {
			return err
		}
		if _, err := s.flushDir(); err != nil {
			return err
		}
	}
	if err := s.step(stepRecoverOld); err != nil {
		return err
	}
	return s.wipe(superseded.name)
}
