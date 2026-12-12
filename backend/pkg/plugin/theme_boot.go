package plugin

import (
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/internal/themepack"
)

// ThemeBoot is embedded only in the next UI's document. It contains validated
// cache records and the original families needed on a cache miss, not CSS.
type ThemeBoot struct {
	Appearance settings.AppearanceSnapshot    `json:"appearance"`
	Catalog    ThemeFamiliesSnapshot          `json:"catalog"`
	Paints     map[string]*CompiledThemeCache `json:"paints,omitempty"`
}

func (s *CompiledThemeStore) Boot(appearance settings.AppearanceSnapshot) ThemeBoot {
	p := appearance.Preferences
	system := p.ThemeMode == themeModeSystem
	ids := [2]string{p.Theme}
	if system {
		ids = [2]string{p.ThemeDark, p.ThemeLight}
	}
	result := ThemeBoot{Appearance: appearance, Catalog: s.manager.bootThemeFamilies(ids), Paints: nil}
	var selection settings.ThemeSelection
	if system {
		for i, scheme := range [2]string{themeSchemeDark, themeSchemeLight} {
			selection.ID, selection.Scheme = ids[i], scheme
			for _, high := range [2]bool{false, true} {
				selection.HighContrast = high
				result.addPaint(s, selection)
			}
		}
	} else {
		selection.ID = p.Theme
		result.addPaint(s, selection)
	}
	// A lifecycle change during source or cache reads invalidates both parts of
	// the snapshot, even when the last owner's cache was already absent.
	s.manager.recordsMu.RLock()
	current := s.manager.themeCatalogRevision == result.Catalog.Revision
	s.manager.recordsMu.RUnlock()
	if !current {
		result.Paints = nil
		result.Catalog = s.manager.bootThemeFamilies(ids)
	}
	if !system && themeOwnerFromID(p.Theme) != "" {
		result.Catalog.LastSelected = s.LastSelected()
	}
	return result
}

func (b *ThemeBoot) addPaint(store *CompiledThemeStore, selection settings.ThemeSelection) {
	paint, _ := store.get(selection) // Unreadable cache does not prevent source compilation.
	if paint == nil {
		return
	}
	for _, owner := range b.Catalog.Owners {
		if _, available := owner.VariantLifetimes[paint.ThemeID]; !available {
			continue
		}
		// The handoff needs the same live source even if an archive staged
		// and rolled back while this document was being constructed.
		if b.Paints == nil {
			b.Paints = make(map[string]*CompiledThemeCache)
		}
		b.Paints[paintMode(selection)] = paint
		return
	}
}

// Read only the selected families and the installed parents their variants
// can use. Include same-family siblings even if the selected variant vanished.
// The first full catalog refresh replaces this focused snapshot.
func (pm *pluginManager) bootThemeFamilies(ids [2]string) ThemeFamiliesSnapshot {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	result := ThemeFamiliesSnapshot{Revision: pm.themeCatalogRevision, Owners: []ThemeFamilyOwner{}, LastSelected: nil}
	if pm.themeWatchesClosed {
		return result
	}

	included := make(map[*themepack.Family]struct{})
	indexes := make(map[string]int)
	add := func(ownerID string, family *themepack.Family) {
		if _, exists := included[family]; exists {
			return
		}
		included[family] = struct{}{}
		index, exists := indexes[ownerID]
		if !exists {
			index = len(result.Owners)
			indexes[ownerID] = index
			result.Owners = append(result.Owners, themeFamilyOwnerSnapshot(ownerID, pm.themeOwners[ownerID], 1, len(family.Variants)))
		}
		pm.appendThemeFamily(&result.Owners[index], family, nil)
	}

	priorFamily, _ := familyOfTheme(ids[0])
	for i, id := range ids {
		ownerID := themeOwnerFromID(id)
		family, ok := familyOfTheme(id)
		if ownerID == "" || !ok || (i == 1 && family == priorFamily) {
			continue
		}
		current := pm.bootThemeFamilyLocked(ownerID, family)
		if current == nil {
			continue
		}
		add(ownerID, current)
		if ownerID == userThemeCatalogKey {
			pm.appendBootThemeParentsLocked(current, add)
		}
	}
	return result
}

func (pm *pluginManager) bootThemeFamilyLocked(ownerID, prefix string) *themepack.Family {
	owner := pm.themeOwners[ownerID]
	if owner == nil || (ownerID != userThemeCatalogKey && pm.themePluginRecordLocked(ownerID) == nil) {
		return nil
	}
	for i := range owner.families {
		family := &owner.families[i]
		if len(family.Variants) != 0 && strings.HasPrefix(family.Variants[0].ID, prefix) {
			return family
		}
	}
	return nil
}

func (pm *pluginManager) appendBootThemeParentsLocked(family *themepack.Family, add func(string, *themepack.Family)) {
	for i := range family.Variants {
		variant := &family.Variants[i]
		_, accepted := pm.themeCandidatesLocked(variant.ID)
		for _, choice := range [2]*themepack.VariantPolicy{variant, accepted.variant} {
			if choice == nil || choice.Paint.ThemeParent == "" {
				continue
			}
			if parent := pm.themeParentLocked(choice); parent.variant != nil {
				add(themeOwnerFromID(choice.Paint.ThemeParent), parent.family)
			}
		}
	}
}

func familyOfTheme(id string) (string, bool) {
	first, last := strings.IndexByte(id, '/'), strings.LastIndexByte(id, '/')
	if first < 0 || last == len(id)-1 || (!strings.HasPrefix(id, "user:") && last <= first+1) {
		return "", false
	}
	return id[:last+1], true
}
