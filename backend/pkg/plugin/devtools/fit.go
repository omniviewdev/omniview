package devtools

import (
	"context"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
)

// An answer of a tool is the body of the result that the relay frames: it is written twice, as text and as structured content, and the person's size bounds both. A list in an answer is
// cut by whole entries to the room that is left of the size after the frame (see [agentout.BodyBytesFrom]), and the answer says in a member "omitted" how many entries it left out.

// copies is how many times the relay writes the body of an answer: as the text block and as the structured content.
const copies = 2

// keep says how many of the first entries of a list fit in the room that ctx leaves, with the rest of the answer. shell makes the answer around the entries, with an "omitted" count: a
// list that is cut says so, and the answer pays for it. A list that fits whole is the answer as it was, and says nothing.
func keep[T any](ctx context.Context, entries []T, shell func(kept []T, omitted int) any) (int, error) {
	room := agentout.BodyBytesFrom(ctx)
	whole, err := costOf(shell(entries, 0))
	if err != nil {
		return 0, err
	}
	if whole <= room {
		return len(entries), nil
	}
	used, err := costOf(shell(nil, len(entries)))
	if err != nil {
		return 0, err
	}
	kept := 0
	for i := range entries {
		entry, marshalErr := json.Marshal(&entries[i])
		if marshalErr != nil {
			return 0, marshalErr
		}
		used += agentout.BodyCost(entry) + copies*len(",")
		if used > room {
			break
		}
		kept++
	}
	return kept, nil
}

// costOf is what an answer costs in the result of a call, written as the SDK writes the structured content of a tool.
func costOf(answer any) (int, error) {
	encoded, err := json.Marshal(answer)
	if err != nil {
		return 0, err
	}
	return agentout.BodyCost(encoded), nil
}

// listedAnswer is the answer of the plugins tool: the snapshot, and how many plugins of it the answer left out.
type listedAnswer struct {
	Snapshot
	Omitted int `json:"omitted,omitempty"`
}

// listAnswer is snapshot cut to the room by whole plugins, the first ones kept.
func listAnswer(ctx context.Context, snapshot Snapshot) (listedAnswer, error) {
	kept, err := keep(ctx, snapshot.Plugins, func(kept []Plugin, omitted int) any {
		shown := snapshot
		shown.Plugins = kept
		return listedAnswer{Snapshot: shown, Omitted: omitted}
	})
	if err != nil || kept == len(snapshot.Plugins) || kept == 0 {
		return listedAnswer{Snapshot: snapshot, Omitted: 0}, err
	}
	shown := snapshot
	shown.Plugins = snapshot.Plugins[:kept]
	return listedAnswer{Snapshot: shown, Omitted: len(snapshot.Plugins) - kept}, nil
}

// problemsAnswer is the answer of the problems tool cut to the room by whole problems, the first ones kept.
func problemsAnswer(ctx context.Context, answer problemsResult) (problemsResult, error) {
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

// loggedAnswer is the answer of the logs tool: the page, and how many lines of what the host read it left out.
type loggedAnswer struct {
	LogPage
	Omitted int `json:"omitted,omitempty"`
}

// logsAnswer is page cut to the room: the newest lines when the read is of the end of the output, and the first lines after the cursor when it is a follow, with the cursor moved to the last
// line kept, so that the next read starts at the first line that was left out. A page whose first line alone is more than the room is not cut: the relay refuses it.
func logsAnswer(ctx context.Context, page LogPage, tail bool) (loggedAnswer, error) {
	shell := func(kept []devserver.LogEntry, omitted int) any {
		shown := page
		shown.Entries = kept
		return loggedAnswer{LogPage: shown, Omitted: omitted}
	}
	if tail {
		// The newest lines are the last ones of the page: cut from the front.
		newest := make([]devserver.LogEntry, len(page.Entries))
		for i, entry := range page.Entries {
			newest[len(newest)-1-i] = entry
		}
		kept, err := keep(ctx, newest, shell)
		if err != nil || kept == len(newest) || kept == 0 {
			return loggedAnswer{LogPage: page, Omitted: 0}, err
		}
		shown := page
		shown.Entries = page.Entries[len(page.Entries)-kept:]
		return loggedAnswer{LogPage: shown, Omitted: len(page.Entries) - kept}, nil
	}
	kept, err := keep(ctx, page.Entries, shell)
	if err != nil || kept == len(page.Entries) || kept == 0 {
		return loggedAnswer{LogPage: page, Omitted: 0}, err
	}
	shown := page
	shown.Entries = page.Entries[:kept]
	shown.Next, shown.More = shown.Entries[kept-1].Seq, true
	return loggedAnswer{LogPage: shown, Omitted: len(page.Entries) - kept}, nil
}
