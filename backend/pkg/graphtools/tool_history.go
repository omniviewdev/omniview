package graphtools

import (
	"encoding/json"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// pagedNote is what an answer that was cut to fit says of its cursor: the cursor of the hub continues after the whole page, so it would skip what was left out, and it is not given.
const pagedNote = "The cursor is withheld: it would skip these. Start again without the cursor and with a smaller limit."

func limitSchema(most int) sdkaction.SchemaProperty {
	return integer("The most entries in one answer, at most " + strconv.Itoa(most) + ". If a page is cut, start again without the cursor and with a smaller limit.")
}

func cursorSchema() sdkaction.SchemaProperty {
	return text("The cursor of an earlier answer of this tool, for its next page. The same arguments must come with it. It works in this session and in no other.")
}

func historySpec() spec {
	return spec{
		verb:  "history",
		label: "Read the history of a resource",
		description: "Read the recorded versions of one resource, newest first, with the labels each version held. " +
			"A version says when it began and, when it ended, when and why. Pass the cursor of an answer to read the older versions. " +
			"It can also return the recorded facts you name on each version, or count the versions in the window instead of listing them.",
		keywords:  []string{wordHistory, "versions", "timeline", wordChanges},
		operation: graphquery.OperationHistory,
		params: closed(map[string]sdkaction.SchemaProperty{
			argTarget:     targetSchema("The resource to read the history of."),
			argFrom:       instantSchema("The start of the window. Omit for the start of the history."),
			"to":          instantSchema("The end of the window, not included. Omit for now."),
			argLimit:      limitSchema(graphquery.MaxHistoryVersions),
			argCursor:     cursorSchema(),
			argAttributes: attributesSchema("each version"),
			"count": flag("Count the versions in the window instead of listing them. The count is exact up to a bound and says at_least past it. " +
				"A count takes no limit, cursor or attributes."),
		}, "target"),
		follows: false,
		prepare: prepareHistory,
	}
}

// historyArgs are the arguments of the tool.
type historyArgs struct {
	Target targetArg `json:"target"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Limit  int       `json:"limit"`
	Cursor string    `json:"cursor"`
	// Attributes name the recorded facts that each version holds in the answer, and Count asks for how many versions there are instead of the versions.
	Attributes []string `json:"attributes"`
	Count      bool     `json:"count"`
}

func prepareHistory(arguments json.RawMessage) (prepared, error) {
	var args historyArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if err := args.Target.check(); err != nil {
		return prepared{}, err
	}
	from, to, err := instantsOf(args.From, args.To)
	if err != nil {
		return prepared{}, err
	}
	if args.Count && (args.Limit != 0 || args.Cursor != "" || len(args.Attributes) > 0) {
		return prepared{}, invalid("A count of versions takes no limit, cursor or facts.")
	}
	// Runs are never part of the versions, and the hub trims them for any caller but a window of the host. The hub returns every recorded fact of a version when none is named, and the answer holds
	// the facts that the call named and no other.
	request := graphquery.HistoryRequest{Target: args.Target.hub(), From: from, To: to, Attributes: args.Attributes, Count: args.Count, Limit: args.Limit, Cursor: args.Cursor}
	return prepared{
		targets:   []invocation.Target{args.Target.admission()},
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.History(r.ctx, r.principal, request)
			if readErr != nil {
				return nil, readErr
			}
			if request.Count {
				if out.Count == nil {
					return nil, refused("INTERNAL", "Graph history could not complete the request.")
				}
				return &historyCountResult{Count: countOf(*out.Count), page: r.m.page(out.Page)}, nil
			}
			return &historyResult{Versions: versionsOf(r.m, out.Versions, len(request.Attributes) > 0), Omitted: nil, page: r.m.page(out.Page)}, nil
		},
	}, nil
}

// historyCountResult is the answer of the tool to a count: how many versions the resource has in the window, which is exact up to a bound.
type historyCountResult struct {
	Count count `json:"count"`
	page
}

// cut leaves nothing out: a count is the whole answer.
func (r *historyCountResult) cut(int) {}

// label is a label of a resource, as a version held it.
type label struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// version is one state of a resource, over the interval in which it was current.
type version struct {
	// From is when the version began as the host noticed it, and FromAfter, when it is there, says that the host noticed it only at a listing after a period in which nobody looked: it began after
	// that instant and no later than From.
	From      string `json:"from"`
	FromAfter string `json:"from_after,omitempty"`
	// To is when the version ended, and is not there while it is current. ToAfter says of it what FromAfter says of From.
	To      string `json:"to,omitempty"`
	ToAfter string `json:"to_after,omitempty"`
	// Incarnation is the plugin's identifier of the object, when it gave one.
	Incarnation string `json:"incarnation,omitempty"`
	// Labels are the labels whose values the history holds, by key. WithheldLabels are the keys of the labels the resource carried and whose values the history does not hold.
	Labels         []label  `json:"labels"`
	WithheldLabels []string `json:"withheld_labels,omitempty"`
	// Attributes are the recorded facts that the call named, as the version held them.
	Attributes json.RawMessage `json:"attributes,omitempty"`
	// EndReason says why the version ended: changed, removed, recreated or absent.
	EndReason string `json:"end_reason,omitempty"`
}

func versionsOf(m *mapper, versions []graphquery.Version, withFacts bool) []version {
	shown := make([]version, len(versions))
	for i := range versions {
		v := &versions[i]
		keys := make([]string, 0, len(v.Labels))
		for key := range v.Labels {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		labels := make([]label, len(keys))
		for j, key := range keys {
			labels[j] = label{Key: m.text(key), Value: m.text(v.Labels[key])}
		}
		shown[i] = version{
			From: rfc3339(v.From), FromAfter: rfc3339(v.FromGap), To: rfc3339(v.To), ToAfter: rfc3339(v.ToGap), Incarnation: "", Labels: labels, WithheldLabels: nil, EndReason: string(v.EndReason),
		}
		if m.reads(v.Incarnation) {
			shown[i].Incarnation = v.Incarnation
		}
		if withFacts {
			shown[i].Attributes = m.facts(v.Attributes)
		}
		for _, key := range v.WithheldLabels {
			shown[i].WithheldLabels = append(shown[i].WithheldLabels, m.text(key))
		}
	}
	return shown
}

// historyResult is the answer of the tool: a page of versions, newest first.
type historyResult struct {
	Versions []version `json:"versions"`
	Omitted  omitted   `json:"omitted,omitempty"`
	page
}

// cut keeps the first versions that fit. The cursor of the page is withheld: it would skip the versions that were left out.
func (r *historyResult) cut(budget int) {
	all := r.Versions
	r.Versions, r.Omitted, r.Cursor = []version{}, omission(pagedNote, map[string]int{listVersions: len(all)}), ""
	r.Versions = all[:prefix(sizesOf(all), room(budget, r))]
	r.Omitted = omission(pagedNote, map[string]int{listVersions: len(all) - len(r.Versions)})
}
