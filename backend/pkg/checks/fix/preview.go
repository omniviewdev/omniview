package fix

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/internal/devdiag"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const (
	// projectWithin is how long a projection is waited for: what a dry run shows does not wait for it longer.
	projectWithin = 5 * time.Second

	clearsNote = "Projected: this change clears the finding."
	firesNote  = "Projected: the check would still fire."
	opensNote  = "Projected to open: "
)

// project says what the checks would say of the finding's object after the changes that a dry run lists. Nothing is told
// where the dry run does not tell the whole change: with a warning, such as the host's own for values it took out or
// changes it left out, with a blocker, or with a value that is redacted. No run is held back or let through by it.
func (c *Coordinator) project(ctx context.Context, f Finding, preview sdkaction.Preview) checks.Projection {
	none := checks.Projection{Finding: checks.ProjectedNothing, Opens: nil}
	if len(preview.Warnings) != 0 || len(preview.Blockers) != 0 || slices.ContainsFunc(preview.Changes, takenOut) {
		return none
	}
	ctx, cancel := context.WithTimeout(ctx, projectWithin)
	defer cancel()
	told, err := c.judge.Project(ctx, f.Plugin, f.Connection, f.ID, preview.Changes)
	if err != nil {
		return none
	}
	for i, title := range told.Opens {
		told.Opens[i] = clean(title, maxTitleBytes)
	}
	return told
}

// takenOut says a change holds the mark of what was taken out of it.
func takenOut(change sdkaction.Change) bool {
	return slices.ContainsFunc([]string{change.Path, change.Before, change.After}, func(text string) bool {
		return strings.Contains(text, devdiag.Placeholder) || strings.Contains(text, resourcecatalog.Withheld)
	})
}

// projectionNotes is what the question of a fix says of a projection: nothing where nothing is told.
func projectionNotes(told checks.Projection) []access.Note {
	var notes []access.Note
	switch told.Finding {
	case checks.ProjectedClear:
		notes = append(notes, access.Note{Text: clearsNote, Source: access.NoteFromHost})
	case checks.ProjectedFires:
		notes = append(notes, access.Note{Text: firesNote, Source: access.NoteFromHost})
	case checks.ProjectedNothing:
	}
	if n := len(told.Opens); n != 0 {
		note := access.Note{Text: opensNote + strings.Join(told.Opens, ", "), Source: access.NoteFromCheck}
		// The hub refuses a run over a note that it does not take: titles that do not fit are counted.
		if !actions.RunNoteFits(note.Text) {
			counted := "1 check"
			if n > 1 {
				counted = strconv.Itoa(n) + " checks"
			}
			note = access.Note{Text: opensNote + counted, Source: access.NoteFromHost}
		}
		notes = append(notes, note)
	}
	return notes
}
