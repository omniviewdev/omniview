package plugin

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/themepack"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

const (
	userThemeOwnerID    = "user"
	userThemeCatalogKey = "\x00user" // Distinct from every installable plugin ID, including "user".

	themeModeSystem   = "system"
	themeSchemeDark   = "dark"
	themeSchemeLight  = "light"
	themeDefaultDark  = "system-dark"
	themeDefaultLight = "system-light"
	themeContrastHigh = "high"
)

// ThemeFamiliesSnapshot pairs the running families with the revision used to
// confirm renderer admission. Only a current revision can change native paint.
type ThemeFamiliesSnapshot struct {
	Revision     string             `json:"revision"`
	Owners       []ThemeFamilyOwner `json:"owners"`
	LastSelected *ThemeLastSelected `json:"lastSelected,omitempty"`
}

// ThemeLastSelected describes the last admitted fixed selection without its paint.
type ThemeLastSelected struct {
	ID     string `json:"id"`
	Scheme string `json:"scheme"`
}

// ThemeFamilyOwner holds original, structurally admitted JSON documents, not
// a palette computed by the backend. Its revision changes only with this owner.
type ThemeFamilyOwner struct {
	OwnerID          string                `json:"ownerID"`
	OwnerKind        string                `json:"ownerKind,omitempty"`
	Revision         string                `json:"revision"`
	Lifetime         string                `json:"lifetime"`
	Families         []json.RawMessage     `json:"families"`
	VariantLifetimes map[string]string     `json:"variantLifetimes"`
	LastAccepted     []AcceptedThemeFamily `json:"lastAccepted"`
}

// AcceptedThemeFamily recovers the selected variant's last admitted source in
// a new window. Variants are the unqualified IDs in this original document.
type AcceptedThemeFamily struct {
	Family   json.RawMessage `json:"family"`
	Variants []string        `json:"variants"`
}

type themeCandidate struct {
	family         *themepack.Family
	variant        *themepack.VariantPolicy
	lifetime       string
	parent         *themepack.VariantPolicy
	parentLifetime string
}

type runningThemeOwner struct {
	families   []themepack.Family
	candidates map[string]themeCandidate
	accepted   map[string]themeCandidate
	revision   string
	lifetime   string
	reported   map[string]string
}

// ThemeMaterialPolicy is the native backing policy after renderer admission.
type ThemeMaterialPolicy struct {
	Contrast, Material string
	// Scheme is light or dark, and empty while the theme is not known.
	Scheme  string
	Pending bool
}

func (pm *pluginManager) ThemeAppearance(id string) ThemeMaterialPolicy {
	switch id {
	case "high-contrast-dark", "high-contrast-light":
		return ThemeMaterialPolicy{Contrast: themeContrastHigh, Material: "", Scheme: builtinThemeScheme(id), Pending: false}
	}
	if scheme := builtinThemeScheme(id); scheme != "" {
		return ThemeMaterialPolicy{Contrast: "", Material: "", Scheme: scheme, Pending: false}
	}
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	current, accepted := pm.themeCandidatesLocked(id)
	if accepted.variant != nil {
		material := accepted.variant.Material
		if accepted.parent != nil && accepted.variant.Paint.Material == "" {
			material = accepted.parent.Material
		}
		return ThemeMaterialPolicy{Contrast: accepted.variant.Contrast, Material: material, Scheme: accepted.variant.Paint.Scheme, Pending: false}
	}
	return ThemeMaterialPolicy{Contrast: "", Material: "", Scheme: "", Pending: current.variant != nil}
}

func (pm *pluginManager) BuiltinTheme(id, scheme string) string {
	own, contrast := builtinThemeScheme(id), ""
	if own == "" {
		pm.recordsMu.RLock()
		current, accepted := pm.themeCandidatesLocked(id)
		if accepted.variant != nil {
			current = accepted
		}
		if current.variant != nil {
			own, contrast = current.variant.Paint.Scheme, current.variant.Contrast
		}
		pm.recordsMu.RUnlock()
	} else if scheme == "" || scheme == own {
		return id
	}
	if scheme == "" {
		scheme = own
	}
	switch {
	case contrast == themeContrastHigh && scheme == own:
		return "high-contrast-" + scheme
	case scheme == themeSchemeLight:
		return themeDefaultLight
	default:
		return themeDefaultDark
	}
}

// ConfirmThemeAppearance validates the effective paint for a committed slot.
// Only newly admitted plugin paint can change the catalog's last-good entry.
func (pm *pluginManager) ConfirmThemeAppearance(id, revision string, selection settings.ThemeSelection, admitted bool) bool {
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	if revision != pm.themeCatalogRevision {
		return false
	}
	current, accepted := pm.themeCandidatesLocked(id)
	if !admitted {
		// A user override can paint its same-scheme fallback without confirming
		// the installed parent's material or authorizing a startup cache write.
		fallback := accepted.variant
		if fallback == nil && current.variant != nil && current.variant.Paint.ThemeParent != "" {
			fallback = current.variant
		}
		return pm.themeChoiceAllowedLocked(selection.ID, id, selection.Scheme, selection.HighContrast, fallback)
	}
	if current.variant == nil || !pm.themeChoiceAllowedLocked(selection.ID, id, selection.Scheme, selection.HighContrast, current.variant) {
		return false
	}
	if accepted != current {
		owner := pm.themeOwners[themeOwnerFromID(id)]
		if owner.accepted == nil {
			owner.accepted = make(map[string]themeCandidate)
		}
		owner.accepted[id] = current
	}
	return true
}

func (pm *pluginManager) matchesThemeChoiceLocked(configured, effective, scheme string, highContrast bool) bool {
	current, _ := pm.themeCandidatesLocked(effective)
	return pm.themeChoiceAllowedLocked(configured, effective, scheme, highContrast, current.variant)
}

func (pm *pluginManager) themeChoiceAllowedLocked(configured, effective, scheme string, highContrast bool, variant *themepack.VariantPolicy) bool {
	if variant != nil && scheme != "" && variant.Paint.Scheme != scheme {
		return false
	}
	if configured == effective {
		builtin := builtinThemeScheme(effective)
		return variant != nil || (builtin != "" && (scheme == "" || scheme == builtin))
	}

	current, base := pm.themeCandidatesLocked(configured)
	if current == base && base.variant != nil && (scheme == "" || scheme == base.variant.Paint.Scheme) {
		// An admitted exact choice at this revision can only be superseded by
		// its high-contrast sibling. A new revision can change the exact scheme.
		if !highContrast || variant == nil || variant.Contrast != themeContrastHigh || base.variant.Contrast == themeContrastHigh {
			return false
		}
	}
	if variant != nil {
		// IDs use percent-encoded path segments. Comparing the full prefix fences
		// both owner and family, including owners whose IDs contain slashes.
		return configured[:strings.LastIndexByte(configured, '/')+1] == effective[:strings.LastIndexByte(effective, '/')+1]
	}

	// Only a scheme default can replace a missing variant without a sibling.
	if known := builtinThemeScheme(configured); known != "" && (scheme == "" || scheme == known) {
		return false
	}
	return (effective == themeDefaultDark && scheme != themeSchemeLight) || (effective == themeDefaultLight && scheme != themeSchemeDark)
}

func builtinThemeScheme(id string) string {
	switch id {
	case themeDefaultLight, "light", "solarized-light", "high-contrast-light":
		return themeSchemeLight
	case themeDefaultDark, "void", "dark", "obsidian", "carbon", "solarized-dark", "high-contrast-dark":
		return themeSchemeDark
	default:
		return ""
	}
}

func (pm *pluginManager) themeCandidatesLocked(id string) (themeCandidate, themeCandidate) {
	var absent themeCandidate
	owner := pm.themeOwners[themeOwnerFromID(id)]
	if owner == nil {
		return absent, absent
	}
	current, accepted := owner.candidates[id], owner.accepted[id]
	if current.variant != nil && current.variant.Paint.ThemeParent != "" {
		parent := pm.themeParentLocked(current.variant)
		current.parent, current.parentLifetime = parent.variant, parent.lifetime
	}
	if accepted.variant != nil && accepted.variant.Paint.ThemeParent != "" {
		parent := pm.themeParentLocked(accepted.variant)
		if accepted.parent != parent.variant || accepted.parentLifetime != parent.lifetime {
			accepted = absent
		}
	}
	return current, accepted
}

func (pm *pluginManager) themePluginRecordLocked(ownerID string) *plugintypes.PluginRecord {
	record := pm.records[ownerID]
	_, replacing := pm.pendingArchiveState[ownerID]
	if pm.themeWatchesClosed || replacing || record == nil || !record.Enabled || record.Phase != lifecycle.PhaseRunning {
		return nil
	}
	return record
}

func (pm *pluginManager) themeParentLocked(variant *themepack.VariantPolicy) themeCandidate {
	id := variant.Paint.ThemeParent
	if id != "" {
		ownerID := themeOwnerFromID(id)
		if owner := pm.themeOwners[ownerID]; owner != nil && pm.themePluginRecordLocked(ownerID) != nil {
			parent := owner.candidates[id]
			if parent.variant != nil && parent.variant.Paint.Scheme == variant.Paint.Scheme {
				return parent
			}
		}
	}
	var absent themeCandidate
	return absent
}

func themeOwnerFromID(id string) string {
	if rest, user := strings.CutPrefix(id, "user:"); user {
		family, variant, ok := strings.Cut(rest, "/")
		if ok && family != "" && variant != "" && !strings.Contains(variant, "/") {
			return userThemeCatalogKey
		}
		return ""
	}
	qualified, ok := strings.CutPrefix(id, "plugin:")
	if !ok {
		return ""
	}
	encodedOwner, _, ok := strings.Cut(qualified, "/")
	if !ok {
		return ""
	}
	owner, err := url.PathUnescape(encodedOwner)
	if err != nil || owner == userThemeCatalogKey {
		return ""
	}
	return owner
}

func (pm *pluginManager) ListThemeFamilies() ThemeFamiliesSnapshot {
	return pm.listThemeFamilies(nil)
}

type themeCatalogTimes struct {
	wait, acquired, released, cloned time.Time
}

func (pm *pluginManager) listThemeFamilies(times *themeCatalogTimes) ThemeFamiliesSnapshot {
	// Only read the clock under the lock. Export spans after all catalog work.
	if times != nil {
		times.wait = time.Now()
	}
	pm.recordsMu.RLock()
	if times != nil {
		times.acquired = time.Now()
	}
	snapshot := ThemeFamiliesSnapshot{
		Revision:     pm.themeCatalogRevision,
		Owners:       make([]ThemeFamilyOwner, 0, len(pm.themeOwners)),
		LastSelected: nil,
	}
	for id, owner := range pm.themeOwners {
		out := themeFamilyOwnerSnapshot(id, owner, len(owner.families), len(owner.candidates))
		var earlier map[*themepack.Family]int
		for i := range owner.families {
			earlier = pm.appendThemeFamily(&out, &owner.families[i], earlier)
		}
		snapshot.Owners = append(snapshot.Owners, out)
	}
	pm.recordsMu.RUnlock()
	if times != nil {
		times.released = time.Now()
	}

	// Sources are immutable after publication. Copy outside the records lock.
	for _, owner := range snapshot.Owners {
		for i, family := range owner.Families {
			owner.Families[i] = bytes.Clone(family)
		}
		for i, accepted := range owner.LastAccepted {
			owner.LastAccepted[i].Family = bytes.Clone(accepted.Family)
		}
	}
	if times != nil {
		times.cloned = time.Now()
	}
	slices.SortFunc(snapshot.Owners, func(a, b ThemeFamilyOwner) int {
		return cmp.Or(cmp.Compare(a.OwnerID, b.OwnerID), cmp.Compare(a.OwnerKind, b.OwnerKind))
	})
	return snapshot
}

func themeFamilyOwnerSnapshot(id string, owner *runningThemeOwner, families, candidates int) ThemeFamilyOwner {
	out := ThemeFamilyOwner{
		OwnerID: id, OwnerKind: "", Revision: owner.revision, Lifetime: owner.lifetime,
		Families:         make([]json.RawMessage, 0, families),
		VariantLifetimes: make(map[string]string, candidates),
		LastAccepted:     []AcceptedThemeFamily{},
	}
	if id == userThemeCatalogKey {
		out.OwnerID, out.OwnerKind = userThemeOwnerID, userThemeOwnerID
	}
	return out
}

// appendThemeFamily includes only the retained sources needed for this family's
// variants. Both the live catalog and the focused boot snapshot use the same fences.
func (pm *pluginManager) appendThemeFamily(out *ThemeFamilyOwner, family *themepack.Family, earlier map[*themepack.Family]int) map[*themepack.Family]int {
	out.Families = append(out.Families, family.JSON)
	for i := range family.Variants {
		variant := &family.Variants[i]
		current, accepted := pm.themeCandidatesLocked(variant.ID)
		out.VariantLifetimes[variant.ID] = current.lifetime
		if accepted.variant == nil || accepted == current {
			continue
		}
		if earlier == nil {
			earlier = make(map[*themepack.Family]int)
		}
		index, exists := earlier[accepted.family]
		if !exists {
			index = len(out.LastAccepted)
			earlier[accepted.family] = index
			out.LastAccepted = append(out.LastAccepted, AcceptedThemeFamily{Family: accepted.family.JSON, Variants: nil})
		}
		out.LastAccepted[index].Variants = append(out.LastAccepted[index].Variants, accepted.variant.VariantID)
	}
	return earlier
}

type themeCatalogChange uint8

const (
	themeUnchanged themeCatalogChange = iota
	themeChanged
	themeRetired
)

// replaceThemeFamiliesLocked replaces the whole owner when its source changes.
func (pm *pluginManager) replaceThemeFamiliesLocked(id string, families []themepack.Family) themeCatalogChange {
	if previous := pm.themeOwners[id]; previous != nil && slices.EqualFunc(previous.families, families, func(a, b themepack.Family) bool {
		return a.Path == b.Path && bytes.Equal(a.JSON, b.JSON)
	}) {
		return themeUnchanged
	}
	return pm.commitThemeFamiliesLocked(id, families)
}

// commitThemeFamiliesLocked advances the generation even for byte-identical
// archives. The caller holds recordsMu and transfers the admitted documents.
func (pm *pluginManager) commitThemeFamiliesLocked(id string, families []themepack.Family) themeCatalogChange {
	previous := pm.themeOwners[id]
	if previous == nil && len(families) == 0 {
		return themeUnchanged
	}
	var next *runningThemeOwner
	revision := uuid.NewString()
	if len(families) == 0 {
		delete(pm.themeOwners, id)
	} else {
		next = runningThemeOwnerFor(families, previous, revision)
		if pm.themeOwners == nil {
			pm.themeOwners = make(map[string]*runningThemeOwner)
		}
		pm.themeOwners[id] = next
	}
	pm.themeCatalogRevision = revision
	return pm.retireMissingThemeVariantsLocked(previous, next)
}

func runningThemeOwnerFor(families []themepack.Family, previous *runningThemeOwner, revision string) *runningThemeOwner {
	next := &runningThemeOwner{
		families: families, candidates: make(map[string]themeCandidate), accepted: nil,
		revision: revision, lifetime: revision, reported: nil,
	}
	var oldCandidates map[string]themeCandidate
	if previous != nil {
		next.lifetime, next.accepted = previous.lifetime, previous.accepted
		oldCandidates = previous.candidates
	}
	for i := range families {
		family := &families[i]
		for j := range family.Variants {
			variant := &family.Variants[j]
			lifetime := revision
			if prior := oldCandidates[variant.ID]; prior.variant != nil {
				lifetime = prior.lifetime
			}
			next.candidates[variant.ID] = themeCandidate{family: family, variant: variant, lifetime: lifetime, parent: nil, parentLifetime: ""}
		}
	}
	return next
}

func (pm *pluginManager) retireMissingThemeVariantsLocked(previous, next *runningThemeOwner) themeCatalogChange {
	change := themeChanged
	if previous == nil {
		return change
	}
	for variantID := range previous.candidates {
		if next != nil && next.candidates[variantID].variant != nil {
			continue
		}
		if next != nil {
			delete(next.accepted, variantID)
		}
		if !pm.themeWatchesClosed {
			if pm.retiredThemePaint == nil {
				pm.retiredThemePaint = make(map[string]struct{})
			}
			pm.retiredThemePaint[variantID] = struct{}{}
			change = themeRetired
		}
	}
	return change
}

func (pm *pluginManager) publishRunningThemesLocked(id string, families []themepack.Family, newInstallation bool) themeCatalogChange {
	if pm.themeWatchesClosed {
		return themeUnchanged
	}
	if record := pm.records[id]; record == nil || !record.Enabled || record.Phase != lifecycle.PhaseRunning {
		families = nil
	}
	if newInstallation {
		return pm.commitThemeFamiliesLocked(id, families)
	}
	return pm.replaceThemeFamiliesLocked(id, families)
}

func (pm *pluginManager) retireThemeFamiliesLocked(id string) themeCatalogChange {
	pm.stopLinkedThemeWatchLocked(id)
	// Archive replacement holds the previous snapshot until commit or rollback,
	// unless the host is shutting down and no owner can publish again.
	_, pending := pm.pendingArchiveState[id]
	if pending && !pm.themeWatchesClosed {
		return themeUnchanged
	}
	return pm.replaceThemeFamiliesLocked(id, nil)
}

func (pm *pluginManager) retireThemeFamilies(id string) {
	pm.recordsMu.Lock()
	changed := pm.retireThemeFamiliesLocked(id)
	pm.recordsMu.Unlock()
	pm.emitThemesChanged(id, changed)
}

func (pm *pluginManager) emitThemesChanged(id string, change themeCatalogChange) {
	if change == themeUnchanged {
		return
	}
	if change == themeRetired {
		pm.themePaintMu.Lock()
		err := pm.flushRetiredThemePaint()
		pm.themePaintMu.Unlock()
		if err != nil {
			telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelWarn, "could not invalidate retired theme paint", err)
		}
	}
	pm.emitter.Emit(EventThemesChanged, id)
}
