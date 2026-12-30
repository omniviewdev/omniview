package devtools

import (
	"context"
	"encoding/json"
	"slices"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// An answer of a tool is the body of the result that the relay frames: it is written twice, as text and as structured content, and the person's size bounds both. A list in an answer is
// cut by whole entries to the room that is left of the size after the frame (see [agentout.BodyBytesFrom]), and the answer says in a member "omitted" how many entries it left out.
//
// The relay redacts the answer before it measures it, and redaction can make a text longer (a value of a few bytes becomes [REDACTED]). So the tools measure the answer as the relay
// will write it: redacted the way the relay redacts it (see [agentout.RedactJSON]).

// copies is how many times the relay writes the body of an answer: as the text block and as the structured content.
const copies = 2

const (
	// clipMarker ends a text that was cut to fit.
	clipMarker = " [cut]"
	// echoBytes is the most bytes of a string of the caller that a refusal says.
	echoBytes = 256
	// errorBytes is the most bytes of the text of an error that an answer keeps when it is cut to fit.
	errorBytes = 512
	// idBytes is the most bytes of the id of a plugin that the short answer to an action says.
	idBytes = 128
	// halve is the divisor of a binary search.
	halve = 2
	// noteProblems is what an answer says when it left problems out.
	noteProblems = "Problems were left out to fit the size of a reply. Read them with omniview_dev_problems."
)

// clip is text cut to at most n bytes, at the end of a character, with the marker at its end when it was cut.
func clip(text string, n int) string {
	if len(text) <= n {
		return text
	}
	n = max(n-len(clipMarker), 0)
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n] + clipMarker
}

// cost is what a value costs in the result of a call: its JSON as the relay writes it, redacted, in both copies.
func cost(v any) (int, error) {
	encoded, err := json.Marshal(v)
	if err != nil {
		return 0, err
	}
	return agentout.BodyCost(agentout.RedactJSON(encoded)), nil
}

// keep says how many of the first entries of a list fit in the room that ctx leaves, with the rest of the answer. shell makes the answer around the entries, with an "omitted" count: a
// list that is cut says so, and the answer pays for it. A list that fits whole is the answer as it was, and says nothing.
func keep[T any](ctx context.Context, entries []T, shell func(kept []T, omitted int) any) (int, error) {
	room := agentout.BodyBytesFrom(ctx)
	whole, err := cost(shell(entries, 0))
	if err != nil {
		return 0, err
	}
	if whole <= room {
		return len(entries), nil
	}
	used, err := cost(shell(nil, len(entries)))
	if err != nil {
		return 0, err
	}
	kept := 0
	for i := range entries {
		entryCost, costErr := cost(&entries[i])
		if costErr != nil {
			return 0, costErr
		}
		used += entryCost + copies*len(",")
		if used > room {
			break
		}
		kept++
	}
	return kept, nil
}

// The order of a text that is shown is canonical, then redacted, then measured, cut or clipped (see [agentout.Canonical]). A line of output that is JSON and is clipped in the middle
// no longer parses, and the credentials in it could not be found: so a message and the text of an error are redacted whole before anything is cut from them.

// redactedEntries is the lines of a page with their messages redacted.
func redactedEntries(entries []devserver.LogEntry) []devserver.LogEntry {
	out := slices.Clone(entries)
	for i := range out {
		out[i].Message = agentout.RedactText(out[i].Message)
	}
	return out
}

// redactedProblems is problems with the text of each redacted.
func redactedProblems(problems []devserver.Problem) []devserver.Problem {
	out := slices.Clone(problems)
	for i := range out {
		out[i].Message, out[i].File, out[i].Location = agentout.RedactText(out[i].Message), agentout.RedactText(out[i].File), agentout.RedactText(out[i].Location)
	}
	return out
}

// listedPlugin is a plugin of an answer that may leave its problems out: it says how many it left, and keeps the counts of errors and warnings.
type listedPlugin struct {
	Plugin
	Problems        []devserver.Problem `json:"problems"`
	ProblemsOmitted int                 `json:"problemsOmitted,omitempty"`
}

// compact is plugin without its problems, with its text of an error cut.
func compact(plugin *Plugin) listedPlugin {
	shown := listedPlugin{Plugin: *plugin, Problems: []devserver.Problem{}, ProblemsOmitted: len(plugin.Problems)}
	shown.Error = clip(agentout.RedactText(shown.Error), errorBytes)
	return shown
}

// listedAnswer is the answer of the plugins tool: the snapshot, and how many plugins of it the answer left out.
type listedAnswer struct {
	Snapshot
	Omitted int `json:"omitted,omitempty"`
}

// compactListing is the answer of the plugins tool that left problems out.
type compactListing struct {
	Revision uint64         `json:"revision"`
	Plugins  []listedPlugin `json:"plugins"`
	Worst    Phase          `json:"worst,omitempty"`
	Omitted  int            `json:"omitted,omitempty"`
	Note     string         `json:"note,omitempty"`
}

// listAnswer is snapshot as the answer of the plugins tool. When it does not fit it lists every plugin without its problems, which it counts, and cuts the plugins by whole plugins
// only when that does not fit either. The tool takes no argument, so the answer says where the problems are read and does not ask for less.
func listAnswer(ctx context.Context, snapshot Snapshot) (any, error) {
	kept, err := keep(ctx, snapshot.Plugins, func(kept []Plugin, omitted int) any {
		shown := snapshot
		shown.Plugins = kept
		return listedAnswer{Snapshot: shown, Omitted: omitted}
	})
	if err != nil {
		return nil, err
	}
	if kept == len(snapshot.Plugins) {
		return listedAnswer{Snapshot: snapshot, Omitted: 0}, nil
	}
	shorter := make([]listedPlugin, len(snapshot.Plugins))
	note := ""
	for i := range snapshot.Plugins {
		shorter[i] = compact(&snapshot.Plugins[i])
		if shorter[i].ProblemsOmitted > 0 {
			note = noteProblems
		}
	}
	// The note is part of every size that is measured, so that the plugins are fitted with it in the answer.
	answerOf := func(plugins []listedPlugin, omitted int) compactListing {
		return compactListing{Revision: snapshot.Revision, Plugins: plugins, Worst: snapshot.Worst, Omitted: omitted, Note: note}
	}
	kept, err = keep(ctx, shorter, func(kept []listedPlugin, omitted int) any { return answerOf(kept, omitted) })
	if err != nil {
		return nil, err
	}
	return answerOf(shorter[:kept], len(shorter)-kept), nil
}

// problemsAnswer is the answer of the problems tool cut to the room by whole problems, the first ones kept.
func problemsAnswer(ctx context.Context, answer problemsResult) (problemsResult, error) {
	answer.Error, answer.Problems = agentout.RedactText(answer.Error), redactedProblems(answer.Problems)
	kept, err := keep(ctx, answer.Problems, func(kept []devserver.Problem, omitted int) any {
		shown := answer
		shown.Problems, shown.Omitted = kept, omitted
		return shown
	})
	if err != nil || kept == len(answer.Problems) || kept == 0 {
		return answer, err
	}
	shown := answer
	shown.Problems, shown.Omitted = answer.Problems[:kept], len(answer.Problems)-kept
	return shown, nil
}

// shownAction is the answer to an action that was cut: what actionResult says, with the problems of the plugin cut by whole problems.
type shownAction struct {
	OK     bool         `json:"ok"`
	Error  string       `json:"error,omitempty"`
	Plugin listedPlugin `json:"plugin"`
	Note   string       `json:"note,omitempty"`
}

// shortAction is the least that says an action ran: how it ended, which plugin and its phase, how many problems it left out and where to read them. It is small whatever the plugin says.
type shortAction struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Plugin struct {
		ID    string `json:"id"`
		Phase Phase  `json:"phase"`
	} `json:"plugin"`
	Omitted int    `json:"omitted"`
	Note    string `json:"note"`
}

// shortActionAnswer is the answer to an action that ran and whose plugin is more than a reply can hold even with its problems cut: the outcome and the plugin, and nothing else.
func shortActionAnswer(plugin Plugin, failure error) shortAction {
	short := shortAction{OK: failure == nil, Error: "", Plugin: struct {
		ID    string `json:"id"`
		Phase Phase  `json:"phase"`
	}{ID: "", Phase: ""}, Omitted: len(plugin.Problems), Note: noteProblems}
	if failure != nil {
		short.Error = clip(agentout.RedactText(summary(failure.Error())), echoBytes)
	}
	short.Plugin.ID, short.Plugin.Phase = clip(plugin.ID, idBytes), plugin.Phase
	return short
}

// actionAnswer is the answer to an action, which ran, whatever the answer holds. It is the whole answer when that fits. When it does not, the plugin's problems are cut by whole problems
// and its text of an error is cut, with the count of the problems left out and where to read them; and when not even that fits, it is the short answer. An agent that asked for an action is
// always told that it ran and how it ended: a refusal of the size would hide it, and the agent might run it again.
func actionAnswer(ctx context.Context, plugin Plugin, failure error, whole actionResult) (any, error) {
	room := agentout.BodyBytesFrom(ctx)
	size, err := cost(whole)
	if err != nil {
		return nil, err
	}
	if size <= room {
		return whole, nil
	}
	problems, bare := redactedProblems(plugin.Problems), plugin
	bare.Problems = nil
	shownOf := func(kept []devserver.Problem, omitted int) shownAction {
		shown := shownAction{OK: whole.OK, Error: clip(agentout.RedactText(whole.Error), errorBytes), Plugin: compact(&bare), Note: ""}
		shown.Plugin.Problems, shown.Plugin.ProblemsOmitted = append([]devserver.Problem{}, kept...), omitted
		if omitted > 0 {
			shown.Note = noteProblems
		}
		return shown
	}
	kept, err := keep(ctx, problems, func(kept []devserver.Problem, omitted int) any { return shownOf(kept, omitted) })
	if err != nil {
		return nil, err
	}
	shown := shownOf(problems[:kept], len(problems)-kept)
	if size, err = cost(shown); err != nil {
		return nil, err
	}
	if size > room {
		return shortActionAnswer(plugin, failure), nil
	}
	return shown, nil
}

// loggedAnswer is the answer of the logs tool: the page, and how many lines of what the host read it left out.
type loggedAnswer struct {
	LogPage
	Omitted int `json:"omitted,omitempty"`
}

// clipEntry is entry with the text of its message cut to the most that leaves the answer within the room, which is what the answer around it leaves for one entry.
func clipEntry(entry devserver.LogEntry, space int) (devserver.LogEntry, error) {
	var failure error
	fits := func(n int) bool {
		shorter := entry
		shorter.Message = clip(entry.Message, n)
		size, err := cost(&shorter)
		failure = err
		return err == nil && size <= space
	}
	low, high := 0, len(entry.Message)
	for low < high {
		middle := low + (high-low+1)/halve
		if fits(middle) {
			low = middle
		} else {
			high = middle - 1
		}
	}
	entry.Message = clip(entry.Message, low)
	return entry, failure
}

// logsAnswer is page cut to the room: the newest lines when the read is of the end of the output, and the first lines after the cursor when it is a follow, with the cursor moved to the last
// line kept, so that the next read starts at the first line that was left out. A line that is more than the room alone is cut with a marker and kept, so that a line never stops the tool.
func logsAnswer(ctx context.Context, page LogPage, tail bool) (loggedAnswer, error) {
	page.Entries = redactedEntries(page.Entries)
	shell := func(kept []devserver.LogEntry, omitted int) any {
		shown := page
		shown.Entries = kept
		return loggedAnswer{LogPage: shown, Omitted: omitted}
	}
	order := page.Entries
	if tail {
		// The newest lines are the last ones of the page: cut from the front.
		order = slices.Clone(page.Entries)
		slices.Reverse(order)
	}
	kept, err := keep(ctx, order, shell)
	if err != nil {
		return loggedAnswer{}, err
	}
	if kept == 0 && len(order) > 0 {
		base, costErr := cost(shell(nil, len(order)))
		if costErr != nil {
			return loggedAnswer{}, costErr
		}
		order = slices.Clone(order) // the first entry is changed, and the page's is not
		if order[0], err = clipEntry(order[0], agentout.BodyBytesFrom(ctx)-base-copies*len(",")); err != nil {
			return loggedAnswer{}, err
		}
		if kept, err = keep(ctx, order, shell); err != nil {
			return loggedAnswer{}, err
		}
	}
	shown := page
	if kept == 0 {
		return loggedAnswer{LogPage: shown, Omitted: 0}, nil // not even a clipped line fits: the relay refuses it
	}
	if kept == len(order) {
		shown.Entries = clippedBack(order, tail)
		return loggedAnswer{LogPage: shown, Omitted: 0}, nil
	}
	if tail {
		shown.Entries = clippedBack(order[:kept], true)
		return loggedAnswer{LogPage: shown, Omitted: len(page.Entries) - kept}, nil
	}
	shown.Entries = order[:kept]
	shown.Next, shown.More = shown.Entries[kept-1].Seq, true
	return loggedAnswer{LogPage: shown, Omitted: len(page.Entries) - kept}, nil
}

// clippedBack is the entries in the order of the page: the entries of a tail were cut from the newest, so they are turned back.
func clippedBack(entries []devserver.LogEntry, tail bool) []devserver.LogEntry {
	if !tail {
		return entries
	}
	back := slices.Clone(entries)
	slices.Reverse(back)
	return back
}

// echoed is id as a refusal says it: redacted, cut to [echoBytes], and in the envelope, so that it is read as what the caller wrote and not as a word of the host.
func echoed(id string) string {
	return agentout.Quote(agentout.Source{Plugin: ident.HostPlugin, Kind: "input", Connection: ""}, clip(agentout.RedactShown(id), echoBytes))
}
