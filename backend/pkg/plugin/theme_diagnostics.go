package plugin

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/internal/themecontract"
)

const maxThemeDiagnosticIssues = 8

// ThemeVariantRefusal reports admission failure for one original catalog candidate.
type ThemeVariantRefusal struct {
	ID     string              `json:"id"`
	Issues []ThemeVariantIssue `json:"issues"`
}

// ThemeVariantIssue carries a diagnostic code and an optional role, role pair, or field.
// No author text, CSS values, or error messages cross this boundary.
type ThemeVariantIssue struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

func (pm *pluginManager) ReportThemeRefusals(ownerID, revision string, refusals []ThemeVariantRefusal) {
	if len(ownerID) > 256 || len(revision) != 36 || len(refusals) == 0 {
		return
	}
	pm.recordsMu.Lock()
	owner := pm.themeOwners[ownerID]
	record := pm.records[ownerID]
	linked := record != nil && record.DevMode
	if owner == nil || owner.revision != revision || (!linked && pm.pluginLogMgr == nil) {
		pm.recordsMu.Unlock()
		return
	}

	var log []byte
	var timestamp string
	changed := false
	for _, refusal := range refusals[:min(len(refusals), len(owner.candidates))] {
		if len(refusal.ID) > 256 {
			continue
		}
		candidate := owner.candidates[refusal.ID]
		if candidate.variant == nil {
			continue
		}
		if _, seen := owner.reported[refusal.ID]; seen {
			continue
		}
		var issues [maxThemeDiagnosticIssues]ThemeVariantIssue
		n := 0
		for _, issue := range refusal.Issues[:min(len(refusal.Issues), maxThemeDiagnosticIssues)] {
			if issue = safeThemeIssue(issue); issue.Code != "" {
				issues[n] = issue
				n++
			}
		}
		if n == 0 {
			continue
		}
		var details strings.Builder
		for i, issue := range issues[:n] {
			if i != 0 {
				details.WriteString(", ")
			}
			details.WriteString(issue.Code)
			if issue.Detail != "" {
				details.WriteString(" (")
				details.WriteString(issue.Detail)
				details.WriteByte(')')
			}
		}
		if owner.reported == nil {
			owner.reported = make(map[string]string)
		}
		if linked {
			owner.reported[refusal.ID] = details.String()
			changed = true
		} else {
			owner.reported[refusal.ID] = ""
		}
		if pm.pluginLogMgr != nil {
			if timestamp == "" {
				timestamp = time.Now().UTC().Format(time.RFC3339)
			}
			// Path and variant are canonical values from the backend candidate, not the renderer.
			log = fmt.Appendf(log, "%s [WARN] Theme variant refused: %s (%s): %s\n",
				timestamp, candidate.family.Path, candidate.variant.ID, details.String())
		}
	}
	pm.recordsMu.Unlock()
	if len(log) > 0 {
		_, _ = pm.pluginLogMgr.Stream(ownerID).Write(log)
	}
	if changed && pm.themeProblemsChanged != nil {
		pm.themeProblemsChanged(ownerID)
	}
}

// linkedThemeProblems reports only the current linked source, never an
// installed archive. A parser refusal takes precedence over the last
// structurally valid snapshot's renderer results.
func (pm *pluginManager) linkedThemeProblems(id string) []devserver.Problem {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	watch := pm.linkedThemeWatches[id]
	if watch == nil || !pm.linkedThemeCurrentLocked(watch) {
		return nil
	}
	if watch.rejection != "" {
		return []devserver.Problem{{Source: "theme", Severity: devserver.SeverityError, Message: watch.rejection}}
	}
	owner := pm.themeOwners[id]
	if owner == nil || len(owner.reported) == 0 {
		return nil
	}
	problems := make([]devserver.Problem, 0, len(owner.reported))
	for variant, details := range owner.reported {
		if details == "" {
			continue
		}
		path := owner.candidates[variant].family.Path
		problems = append(problems, devserver.Problem{
			Source: "theme", Severity: devserver.SeverityError, Location: path,
			File:    filepath.Join(watch.source, filepath.FromSlash(path)),
			Message: "Theme variant refused (" + variant + "): " + details,
		})
	}
	return problems
}

func safeThemeIssue(issue ThemeVariantIssue) ThemeVariantIssue {
	code, detail := issue.Code, issue.Detail
	if len(detail) > 128 {
		detail = ""
	}
	switch code {
	case "contrast_failed":
		foreground, background, _ := strings.Cut(detail, "/")
		if theme.IsColorRole(foreground) && theme.IsColorRole(background) {
			return issue
		}
	case "metadata_invalid":
		switch detail {
		case "scheme", "contrast", "syntaxStyle", "presets.shape", "shape", "material":
			return issue
		}
	case "color_invalid", "role_unknown", "role_missing", "role_duplicate", "palette_unknown":
		if theme.IsColorRole(detail) {
			return issue
		}
	case "colors_invalid", "schema_unsupported", "contract_unsupported", "owner_invalid", "id_invalid",
		"duplicate_id", "variant_unknown", "variant_duplicate", "extends_unknown", "extends_scheme",
		"extends_cycle", "extends_depth", "stylesheets_unavailable":
	default:
		return ThemeVariantIssue{}
	}
	return ThemeVariantIssue{Code: code}
}
