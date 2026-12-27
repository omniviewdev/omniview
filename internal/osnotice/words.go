package osnotice

import (
	"fmt"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

const (
	// manyID is the notice of many ends.
	manyID = "runs"
	// placeRunes bounds the name of a connection.
	placeRunes = 80

	runPrefix  = "run:"
	asksSuffix = ":asks"

	stateUnknown = "unknown"
)

func noticeID(run activity.AwayRun) string {
	id := runPrefix + run.ID
	if run.Question != "" {
		id += asksSuffix
	}
	return id
}

// titleOf is how a run stands. The words are the host's: what was done is a text of the plugin (AwayRun.Name), and a locked screen shows this.
func titleOf(run activity.AwayRun) string {
	switch {
	case run.Question != "":
		return "Needs an answer"
	case run.State == stateUnknown:
		return "Outcome unknown"
	default:
		return "Activity failed"
	}
}

func word(run activity.AwayRun, place string) Notice {
	return Notice{ID: noticeID(run), Title: titleOf(run), Body: placeOf(place)}
}

// wordMany counts ends, and says where only if all were in one place.
func wordMany(runs []activity.AwayRun, name func(plugin, connection string) string) Notice {
	failed, unknown, where, isOne := 0, 0, runs[0], true
	for _, run := range runs {
		if run.State == stateUnknown {
			unknown++
		} else {
			failed++
		}
		isOne = isOne && run.Plugin == where.Plugin && run.Connection == where.Connection
	}
	var parts []string
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}
	if unknown > 0 {
		parts = append(parts, fmt.Sprintf("%d unknown", unknown))
	}
	notice := Notice{ID: manyID, Title: strings.Join(parts, ", "), Body: ""}
	if isOne {
		notice.Body = placeOf(name(where.Plugin, where.Connection))
	}
	return notice
}

// placeOf is the name of a connection, or nothing where it may hold more than a name.
func placeOf(name string) string {
	place, ok := apperror.PublicText(name, placeRunes)
	if !ok {
		return ""
	}
	return place
}
