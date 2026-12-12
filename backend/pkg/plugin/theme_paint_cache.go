package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"runtime"
	"syscall"
	"time"

	"github.com/google/uuid"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

const (
	compiledThemeCacheFile   = "theme-paint-cache.json"
	compiledThemeReceiptFile = "theme-paint-cache.admitted"
	fixedThemePaintMode      = "fixed"

	// Allow a complete kit palette plus the family budget of plugin roles.
	maxCompiledThemeCacheBytes   = 384 << 10
	maxCompiledThemeReceiptBytes = 1024
)

var (
	errStaleThemePaint        = errors.New("theme selection or catalog revision is no longer current")
	errCompiledThemeCacheMiss = errors.New("no current admitted theme paint")
)

// CompiledThemeCache is selected first-paint data, never CSS or an authority to
// register a theme. Plugin color role keys use owner.role.
type CompiledThemeCache struct {
	ThemeID     string            `json:"themeId"`
	Contract    int               `json:"contract"`
	Colors      map[string]string `json:"colors"`
	Scheme      string            `json:"scheme"`
	Shape       string            `json:"shape"`
	Contrast    string            `json:"contrast"`
	Material    string            `json:"material"`
	SyntaxStyle map[string]string `json:"syntaxStyle,omitempty"`
}

type compiledThemeSourceKey struct {
	Install     appstate.FilesystemIdentity `json:"install"`
	InstalledAt time.Time                   `json:"installedAt,omitzero"`
	Content     [sha256.Size]byte           `json:"content"`
}

type compiledThemeKey struct {
	compiledThemeSourceKey
	Parent     compiledThemeSourceKey `json:"parent,omitzero"`
	Vocabulary [sha256.Size]byte      `json:"vocabulary"`
	Mode       string                 `json:"mode"`
}

type compiledThemeRecord struct {
	Key   compiledThemeKey   `json:"key"`
	Paint CompiledThemeCache `json:"paint"`
}

// A profile-private receipt proves the host admitted these bytes. Deriving
// exact colors alone cannot prove admission because contrast is checked in
// the kit. This does not defend against a local user who can rewrite both
// private host files; even then, Get revalidates source and exact paint.
type compiledThemeReceipt struct {
	ThemeID   string            `json:"themeId"`
	ParentID  string            `json:"parentId,omitempty"`
	Selection string            `json:"selection,omitempty"`
	Scheme    string            `json:"scheme,omitempty"`
	Digest    [sha256.Size]byte `json:"digest"`
}

func (r *compiledThemeReceipt) selectionID() string {
	if r.Selection != "" {
		return r.Selection
	}
	return r.ThemeID
}

func (r *compiledThemeReceipt) retired(ids map[string]struct{}) bool {
	_, themeRetired := ids[r.ThemeID]
	_, parentRetired := ids[r.ParentID]
	return themeRetired || parentRetired
}

type compiledThemeFiles struct {
	paint, receipt string
}

func paintFiles(mode string) compiledThemeFiles {
	if mode == fixedThemePaintMode {
		return compiledThemeFiles{compiledThemeCacheFile, compiledThemeReceiptFile}
	}
	return compiledThemeFiles{"theme-paint-cache-" + mode + ".json", "theme-paint-cache-" + mode + ".admitted"}
}

func paintMode(selection settings.ThemeSelection) string {
	switch selection.Scheme {
	case "":
		if !selection.HighContrast {
			return fixedThemePaintMode
		}
	case themeSchemeLight, themeSchemeDark:
		if selection.HighContrast {
			return selection.Scheme + "-high"
		}
		return selection.Scheme
	}
	return ""
}

// CompiledThemeStore binds each optional paint record to one committed appearance
// choice. System media from separate windows must not overwrite fixed paint or
// the other system variants.
type CompiledThemeStore struct {
	manager *pluginManager
	matches func(settings.ThemeSelection) bool
}

// NewCompiledThemeStore binds the manager returned by NewManager to its
// committed selection validator.
func NewCompiledThemeStore(manager Manager, matches func(settings.ThemeSelection) bool) *CompiledThemeStore {
	pm, ok := manager.(*pluginManager)
	if !ok {
		panic("theme paint requires the host plugin manager")
	}
	return &CompiledThemeStore{manager: pm, matches: matches}
}

// GetCompiledCache returns nil for a missing, stale, or untrusted record.
func (s *ThemeService) GetCompiledCache(selection settings.ThemeSelection) (*CompiledThemeCache, error) {
	return s.Cache.get(selection)
}

// SetCompiledCache verifies the exact, currently admitted palette before writing it.
func (s *ThemeService) SetCompiledCache(ctx context.Context, themeID, revision string, selection settings.ThemeSelection, colors map[string]string) error {
	if themeOwnerFromID(themeID) == userThemeCatalogKey || themeOwnerFromID(selection.ID) == userThemeCatalogKey {
		if err := s.authorizeUserThemes(ctx); err != nil {
			return err
		}
	}
	return s.Cache.set(ctx, themeID, revision, selection, colors)
}

// DropCompiledCache removes the paint record for a current selection request.
func (s *ThemeService) DropCompiledCache(ctx context.Context, themeID, revision string, selection settings.ThemeSelection) error {
	if themeOwnerFromID(selection.ID) == userThemeCatalogKey {
		if err := s.authorizeUserThemes(ctx); err != nil {
			return err
		}
	}
	return s.Cache.drop(ctx, themeID, revision, selection)
}

// LastSelected is only a fallback scheme hint. It cannot admit paint or a variant.
func (s *CompiledThemeStore) LastSelected() *ThemeLastSelected {
	receipt, err := readCompiledThemeReceipt(s.manager.stateRoot, compiledThemeReceiptFile)
	if err != nil || (receipt.Scheme != themeSchemeLight && receipt.Scheme != themeSchemeDark) {
		return nil
	}
	id := receipt.selectionID()
	if themeOwnerFromID(id) == "" {
		return nil
	}
	return &ThemeLastSelected{ID: id, Scheme: receipt.Scheme}
}

type compiledThemeTicket struct {
	current  themeCandidate
	accepted bool
	source   compiledThemeSource
	parent   compiledThemeSource
}

type compiledThemeSource struct {
	owner     string
	family    *themepack.Family
	record    *plugintypes.PluginRecord
	metadata  config.PluginMeta
	installed time.Time
	devPath   string
}

func (pm *pluginManager) compiledThemeSourceLocked(owner string, family *themepack.Family) compiledThemeSource {
	var source compiledThemeSource
	if owner != userThemeCatalogKey {
		record := pm.themePluginRecordLocked(owner)
		if record == nil {
			return source
		}
		source.record, source.metadata = record, record.Metadata
		source.installed, source.devPath = record.InstalledAt, record.DevPath
	}
	source.owner, source.family = owner, family
	return source
}

func (pm *pluginManager) compiledThemeTicketLocked(id string) compiledThemeTicket {
	var absent compiledThemeTicket
	if pm.themeWatchesClosed {
		return absent
	}
	current, accepted := pm.themeCandidatesLocked(id)
	if current.variant == nil {
		return absent
	}
	source := pm.compiledThemeSourceLocked(themeOwnerFromID(id), current.family)
	if source.family == nil {
		return absent
	}
	var parentSource compiledThemeSource
	if parentID := current.variant.Paint.ThemeParent; parentID != "" {
		parent := pm.themeParentLocked(current.variant)
		if parent.variant == nil {
			return absent
		}
		parentSource = pm.compiledThemeSourceLocked(themeOwnerFromID(parentID), parent.family)
	}
	return compiledThemeTicket{current: current, accepted: current == accepted, source: source, parent: parentSource}
}

func (source compiledThemeSource) same(other compiledThemeSource) bool {
	return source.family == other.family && source.record == other.record &&
		source.installed.Equal(other.installed) && source.devPath == other.devPath
}

func (ticket compiledThemeTicket) stillCurrent(pm *pluginManager, id string) bool {
	next := pm.compiledThemeTicketLocked(id)
	return next.current == ticket.current && next.source.same(ticket.source) && next.parent.same(ticket.parent)
}

func (source compiledThemeSource) key(pm *pluginManager) (compiledThemeSourceKey, error) {
	var install appstate.FilesystemIdentity
	var err error
	if source.owner == userThemeCatalogKey {
		install, err = pm.stateRoot.DirectoryIdentity(userThemeDirectory)
	} else {
		install, err = pm.pluginsRoot.DirectoryIdentity(source.owner)
	}
	if err != nil {
		return compiledThemeSourceKey{}, err
	}
	content := sha256.New()
	_, _ = io.WriteString(content, source.devPath)
	_, _ = io.WriteString(content, "\x00")
	_, _ = io.WriteString(content, source.family.Path)
	_, _ = io.WriteString(content, "\x00")
	_, _ = content.Write(source.family.JSON)
	var digest [sha256.Size]byte
	content.Sum(digest[:0])
	return compiledThemeSourceKey{Install: install, InstalledAt: source.installed.UTC(), Content: digest}, nil
}

func (ticket compiledThemeTicket) key(pm *pluginManager, mode string) (compiledThemeKey, error) {
	source, err := ticket.source.key(pm)
	if err != nil {
		return compiledThemeKey{}, err
	}
	var parent compiledThemeSourceKey
	if ticket.parent.family != nil {
		parent, err = ticket.parent.key(pm)
		if err != nil {
			return compiledThemeKey{}, err
		}
	}
	_, vocab := themepack.PaintContract()
	return compiledThemeKey{compiledThemeSourceKey: source, Parent: parent, Vocabulary: vocab, Mode: mode}, nil
}

// The live files may change before a linked watcher or user refresh sees them.
func (source compiledThemeSource) matchesFile(pm *pluginManager) bool {
	if source.owner == userThemeCatalogKey {
		root, err := openUserThemeDirectory(pm.stateRoot, false)
		if err != nil {
			return false
		}
		defer root.Close()
		data, _, err := readUserThemeFile(root, source.family.Path)
		return err == nil && bytes.Equal(data, source.family.JSON)
	}

	linked := source.devPath != ""
	root, err := pm.openPluginBundleRoot(source.owner, source.devPath, linked)
	if err != nil {
		return false
	}
	defer root.Close()
	return themepack.MatchesPaintSource(root, source.metadata, linked, source.family.Path, source.family.JSON)
}

func (ticket compiledThemeTicket) matchesSource(pm *pluginManager) bool {
	return ticket.source.matchesFile(pm) && (ticket.parent.family == nil || ticket.parent.matchesFile(pm))
}

func (ticket compiledThemeTicket) paint() CompiledThemeCache {
	variant := ticket.current.variant.Paint
	var parent *theme.Variant
	if ticket.current.parent != nil {
		parent = &ticket.current.parent.Paint
		variant.SyntaxStyle = overlayThemePaint(parent.SyntaxStyle, variant.SyntaxStyle)
		if variant.Shape == "" {
			variant.Shape = parent.Shape
		}
		if variant.Material == "" {
			variant.Material = parent.Material
		}
	}
	return compileThemePaint(variant, parent)
}

func overlayThemePaint(parent, user map[string]string) map[string]string {
	if len(parent) == 0 {
		return user
	}
	if len(user) == 0 {
		return parent
	}
	merged := make(map[string]string, len(parent)+len(user))
	maps.Copy(merged, parent)
	maps.Copy(merged, user)
	return merged
}

func compileThemePaint(variant theme.Variant, parent *theme.Variant) CompiledThemeCache {
	contract, _ := themepack.PaintContract()
	shape, material, contrast := variant.Shape, variant.Material, variant.Contrast
	if shape == "" {
		shape = "default"
	}
	if material == "" {
		material = "any"
	}
	if contrast == "" {
		contrast = "normal"
	}
	return CompiledThemeCache{
		ThemeID: variant.ID, Contract: contract, Colors: themepack.CacheColors(variant, parent), Scheme: variant.Scheme,
		Shape: shape, Material: material, Contrast: contrast, SyntaxStyle: variant.SyntaxStyle,
	}
}

func (p CompiledThemeCache) matches(expected CompiledThemeCache) bool {
	return p.ThemeID == expected.ThemeID && p.Contract == expected.Contract && p.Scheme == expected.Scheme &&
		p.Shape == expected.Shape && p.Material == expected.Material && p.Contrast == expected.Contrast &&
		maps.Equal(p.SyntaxStyle, expected.SyntaxStyle) && maps.Equal(p.Colors, expected.Colors)
}

func (s *CompiledThemeStore) get(selection settings.ThemeSelection) (*CompiledThemeCache, error) {
	paint, err := s.lookup(selection)
	if errors.Is(err, errCompiledThemeCacheMiss) {
		return nil, nil //nolint:nilnil // The window and boot document treat missing or untrusted paint as an optional cache miss.
	}
	return paint, err
}

func (s *CompiledThemeStore) lookup(selection settings.ThemeSelection) (*CompiledThemeCache, error) {
	mode := paintMode(selection)
	if mode == "" || themeOwnerFromID(selection.ID) == "" || !s.matches(selection) {
		return nil, errCompiledThemeCacheMiss
	}
	pm := s.manager
	pm.themePaintMu.RLock()
	defer pm.themePaintMu.RUnlock()
	files := paintFiles(mode)
	receipt, err := readCompiledThemeReceipt(pm.stateRoot, files.receipt)
	if err != nil {
		return nil, err
	}
	if receipt.Digest == ([sha256.Size]byte{}) || receipt.selectionID() != selection.ID {
		return nil, errCompiledThemeCacheMiss
	}
	id := receipt.ThemeID
	pm.recordsMu.RLock()
	ticket := pm.compiledThemeTicketLocked(id)
	if receipt.retired(pm.retiredThemePaint) || ticket.current.variant == nil ||
		!pm.matchesThemeChoiceLocked(selection.ID, id, selection.Scheme, selection.HighContrast) {
		pm.recordsMu.RUnlock()
		return nil, errCompiledThemeCacheMiss
	}
	pm.recordsMu.RUnlock()

	record, err := readCompiledThemeRecord(pm.stateRoot, files.paint, receipt)
	if err != nil {
		return nil, err
	}
	if receipt.ParentID != ticket.current.variant.Paint.ThemeParent {
		return nil, errCompiledThemeCacheMiss
	}
	key, err := ticket.key(pm, mode)
	if err != nil || record.Key != key || !record.Paint.matches(ticket.paint()) || !ticket.matchesSource(pm) {
		return nil, errCompiledThemeCacheMiss
	}

	if !s.matches(selection) {
		return nil, errCompiledThemeCacheMiss
	}
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	if !ticket.stillCurrent(pm, id) || !pm.matchesThemeChoiceLocked(selection.ID, id, selection.Scheme, selection.HighContrast) {
		return nil, errCompiledThemeCacheMiss
	}
	return &record.Paint, nil
}

func readCompiledThemeRecord(state *appstate.ScopedRoot, name string, receipt compiledThemeReceipt) (*compiledThemeRecord, error) {
	data, err := readCompiledThemeFile(state, name, maxCompiledThemeCacheBytes)
	if err != nil {
		return nil, err
	}
	if data == nil || sha256.Sum256(data) != receipt.Digest {
		return nil, errCompiledThemeCacheMiss
	}
	var record compiledThemeRecord
	if json.Unmarshal(data, &record, json.RejectUnknownMembers(true)) != nil || record.Paint.ThemeID != receipt.ThemeID ||
		(receipt.Scheme != "" && receipt.Scheme != record.Paint.Scheme) {
		return nil, errCompiledThemeCacheMiss
	}
	return &record, nil
}

func (s *CompiledThemeStore) set(ctx context.Context, id, revision string, selection settings.ThemeSelection, colors map[string]string) error {
	mode := paintMode(selection)
	if mode == "" || revision == "" || !s.matches(selection) {
		return errStaleThemePaint
	}
	pm := s.manager
	pm.recordsMu.RLock()
	ticket := pm.compiledThemeTicketLocked(id)
	if !ticket.accepted || pm.themeCatalogRevision != revision || !pm.matchesThemeChoiceLocked(selection.ID, id, selection.Scheme, selection.HighContrast) {
		pm.recordsMu.RUnlock()
		return errStaleThemePaint
	}
	pm.recordsMu.RUnlock()

	// Exact comparison with the closed kit role list plus the candidate's bounded,
	// validated plugin roles rejects both CSS inputs and plausible wrong hex values.
	paint := ticket.paint()
	if !maps.Equal(colors, paint.Colors) {
		return errors.New("compiled colors do not match the selected theme")
	}
	key, err := ticket.key(pm, mode)
	if err != nil || !ticket.matchesSource(pm) {
		return errStaleThemePaint
	}
	if err = ctx.Err(); err != nil {
		return err
	}

	data, receipt, err := marshalCompiledThemeRecord(compiledThemeRecord{Key: key, Paint: paint}, selection.ID, ticket.current.variant.Paint.ThemeParent)
	if err != nil {
		return err
	}
	files := paintFiles(mode)
	stage, err := stageCompiledThemeFile(pm.stateRoot, files.paint, data)
	if err != nil {
		return err
	}
	defer func() { _ = pm.stateRoot.Remove(stage) }()
	admission, err := stageCompiledThemeFile(pm.stateRoot, files.receipt, receipt)
	if err != nil {
		return err
	}
	defer func() { _ = pm.stateRoot.Remove(admission) }()
	pm.themePaintMu.Lock()
	defer pm.themePaintMu.Unlock()
	// Revoke earlier lifetimes before a fresh admission for the same ID.
	// No delayed retirement can then delete this publication.
	if err = pm.flushRetiredThemePaint(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if !s.matches(selection) {
		return errStaleThemePaint
	}
	pm.recordsMu.RLock()
	current := pm.themeCatalogRevision == revision && ticket.stillCurrent(pm, id) &&
		pm.matchesThemeChoiceLocked(selection.ID, id, selection.Scheme, selection.HighContrast)
	pm.recordsMu.RUnlock()
	if !current {
		return errStaleThemePaint
	}
	// An interrupted publication leaves either the old pair, the new
	// pair, or a receipt mismatch that reads as a miss.
	if err = pm.stateRoot.Rename(admission, files.receipt); err != nil {
		return err
	}
	if err = pm.stateRoot.Rename(stage, files.paint); err != nil {
		return err
	}
	return syncUninstallDirectory(pm.stateRoot, ".")
}

func marshalCompiledThemeRecord(record compiledThemeRecord, selectionID, parentID string) ([]byte, []byte, error) {
	data, err := json.Marshal(record)
	if err != nil {
		return nil, nil, err
	}
	if len(data) > maxCompiledThemeCacheBytes {
		return nil, nil, fmt.Errorf("compiled theme cache exceeds %d bytes", maxCompiledThemeCacheBytes)
	}
	if selectionID == record.Paint.ThemeID {
		selectionID = ""
	}
	receipt, err := json.Marshal(compiledThemeReceipt{
		ThemeID: record.Paint.ThemeID, ParentID: parentID, Selection: selectionID,
		Scheme: record.Paint.Scheme, Digest: sha256.Sum256(data),
	})
	return data, receipt, err
}

func (s *CompiledThemeStore) drop(ctx context.Context, id, revision string, selection settings.ThemeSelection) error {
	mode := paintMode(selection)
	pm := s.manager
	pm.themePaintMu.Lock()
	defer pm.themePaintMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if mode == "" || !s.matches(selection) {
		return errStaleThemePaint
	}
	pm.recordsMu.RLock()
	current := !pm.themeWatchesClosed && pm.themeCatalogRevision == revision &&
		(id == selection.ID || pm.matchesThemeChoiceLocked(selection.ID, id, selection.Scheme, selection.HighContrast))
	pm.recordsMu.RUnlock()
	if !current {
		return errStaleThemePaint
	}
	files := paintFiles(mode)
	return removeCompiledThemeRecord(pm.stateRoot, files, mode == fixedThemePaintMode && themeOwnerFromID(selection.ID) != "")
}

// The caller holds themePaintMu, never recordsMu. Claim the batch once: lookups
// cannot see an old receipt while it is being revoked, even if the variant
// returns with identical source bytes. Later retirements form a separate batch.
func (pm *pluginManager) flushRetiredThemePaint() error {
	pm.recordsMu.Lock()
	retired := pm.retiredThemePaint
	pm.retiredThemePaint = nil
	pm.recordsMu.Unlock()
	if len(retired) == 0 {
		return nil
	}
	var failed error
	for _, mode := range [...]string{fixedThemePaintMode, themeSchemeDark, themeSchemeLight, "dark-high", "light-high"} {
		files := paintFiles(mode)
		receipt, err := readCompiledThemeReceipt(pm.stateRoot, files.receipt)
		if err == nil && receipt.retired(retired) {
			err = removeCompiledThemeRecord(pm.stateRoot, files, mode == fixedThemePaintMode)
		}
		if err != nil && !errors.Is(err, errCompiledThemeCacheMiss) {
			failed = errors.Join(failed, err)
		}
	}
	if failed != nil {
		// A temporarily unreadable profile is not proof of revocation. Keep
		// the tombstones across reads and retry before the next publication.
		pm.recordsMu.Lock()
		maps.Copy(retired, pm.retiredThemePaint)
		pm.retiredThemePaint = retired
		pm.recordsMu.Unlock()
	}
	return failed
}

func readCompiledThemeReceipt(state *appstate.ScopedRoot, name string) (compiledThemeReceipt, error) {
	var absent compiledThemeReceipt
	data, err := readCompiledThemeFile(state, name, maxCompiledThemeReceiptBytes)
	if err != nil {
		return absent, err
	}
	var receipt compiledThemeReceipt
	if data == nil || json.Unmarshal(data, &receipt, json.RejectUnknownMembers(true)) != nil {
		return absent, errCompiledThemeCacheMiss
	}
	return receipt, nil
}

func readCompiledThemeFile(state *appstate.ScopedRoot, name string, limit int64) ([]byte, error) {
	root, err := state.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !privateCompiledThemeFile(info, limit) {
		return nil, nil
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !privateCompiledThemeFile(opened, limit) {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, err
	}
	return data, nil
}

func privateCompiledThemeFile(info fs.FileInfo, limit int64) bool {
	return info.Mode().IsRegular() && info.Size() <= limit && (runtime.GOOS == goosWindows || info.Mode().Perm()&0o077 == 0)
}

func stageCompiledThemeFile(state *appstate.ScopedRoot, name string, data []byte) (string, error) {
	stage := name + "." + uuid.NewString() + ".tmp"
	file, err := state.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateProfileFileMode)
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		_ = state.Remove(stage)
		return "", err
	}
	return stage, nil
}

func removeCompiledThemeRecord(state *appstate.ScopedRoot, files compiledThemeFiles, rememberScheme bool) error {
	var removed bool
	var errs error
	// Keeping the old digest would let a retired paint file become eligible
	// again if a linked author restored the exact earlier family bytes.
	if rememberScheme {
		removed, errs = clearCompiledThemeDigest(state, files.receipt)
		rememberScheme = errs == nil
	}
	for _, name := range [...]string{files.receipt, files.paint} {
		if rememberScheme && name == files.receipt {
			continue
		}
		err := state.Remove(name)
		if err == nil {
			removed = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			errs = errors.Join(errs, err)
		}
	}
	if removed {
		errs = errors.Join(errs, syncUninstallDirectory(state, "."))
	}
	return errs
}

func clearCompiledThemeDigest(state *appstate.ScopedRoot, name string) (bool, error) {
	receipt, err := readCompiledThemeReceipt(state, name)
	if errors.Is(err, errCompiledThemeCacheMiss) {
		return false, nil
	}
	if err != nil || receipt.Digest == ([sha256.Size]byte{}) {
		return false, err
	}
	receipt.Digest = [sha256.Size]byte{}
	data, err := json.Marshal(receipt)
	if err != nil {
		return false, err
	}
	stage, err := stageCompiledThemeFile(state, name, data)
	if err != nil {
		return false, err
	}
	if err = state.Rename(stage, name); err != nil {
		_ = state.Remove(stage)
		return false, err
	}
	return true, nil
}
