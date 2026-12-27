package sources

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// ActionsSource is the name of the source in the list.
const ActionsSource = "actions"

// runPrefix begins the key of a row of a run, before its id in the activity service.
const runPrefix = "run:"

const (
	// rollbackKind is the origin of a run that undoes a fix.
	rollbackKind = "rollback"
	// actorPerson is the actor of a run that a person started.
	actorPerson = "you"
	// objectUnknown is what a row is of where nobody can say.
	objectUnknown = "object not known"
)

// The states of a task that a row is worded by.
const (
	runFailed  = "failed"
	runUnknown = "unknown"
	runGoing   = "running"
)

// ActionsConfig is what the source of runs needs.
type ActionsConfig struct {
	Registry Registry
	// Runs is [activity.Service.TroubledRuns].
	Runs           func(held []string) (troubled []activity.Troubled, mended []string)
	PluginName     func(plugin string) string
	ConnectionName func(plugin, connection string) (string, bool)
	TypeNames      func(plugin, connection, typ string) [3]string
	// CheckTitle is the title of a loaded check, or "".
	CheckTitle func(check string) string
}

// Actions is the source of the runs of actions that failed, whose outcome is not known or that are stalled: a row for a
// run, and one for a batch. The row of a run of a fix or a rollback is linked under the row of its finding, so that the
// two count once while the list has the finding, and it stands by itself when the finding is snoozed or gone. The source
// holds nothing of the runs: each read says what the activity service holds then.
type Actions struct {
	config ActionsConfig
	run    *runner
}

// NewActions reads the runs now and after each Changed.
func NewActions(config ActionsConfig) *Actions {
	a := &Actions{config: config, run: newRunner()}
	a.run.serve(a.read)
	return a
}

// Changed says that a run, or a name a row says, may be another. It does not block.
func (a *Actions) Changed() { a.run.changed() }

// Close ends the source.
func (a *Actions) Close() { a.run.close() }

func (a *Actions) read(context.Context) {
	source := sourceOf(ActionsSource)
	keys := a.config.Registry.Keys(source)
	held := make([]string, len(keys))
	for i, key := range keys {
		held[i] = strings.TrimPrefix(key, runPrefix)
	}
	troubled, mended := a.config.Runs(held)
	records := make([]problems.Record, len(troubled))
	var links []problems.Link
	for i := range troubled {
		records[i] = a.row(&troubled[i])
		if link, ok := underFinding(&troubled[i].Record, records[i].Key); ok {
			links = append(links, link)
		}
	}
	well := make(map[string]bool, len(mended))
	for _, id := range mended {
		well[runPrefix+id] = true
	}
	// The links first: they wait for their rows, so that no reader finds a linked run as a row of its own.
	a.config.Registry.Link(source, links, nil)
	// One that got well cools down; any other that is said no more was cleared, replaced or forgotten.
	a.run.publish(a.config.Registry, source, records, func(key string) (bool, bool) { return well[key], true })
}

// underFinding links the row of a run of a fix or a rollback under the row of its finding.
func underFinding(run *activity.Record, key string) (problems.Link, bool) {
	origin := run.Origin
	if origin == nil {
		return problems.Link{}, false //nolint:exhaustruct // Of no link.
	}
	reason := "Fix run"
	if origin.Kind == rollbackKind {
		reason = "Rollback run"
	}
	return problems.Link{
		To: problems.Ref{Source: sourceOf(ActionsSource), Key: key},
		From: problems.Ref{
			Source: problems.Source{Name: problemsource.Name, Plugin: run.Source.PluginID, Connection: run.Source.ConnectionID, Window: ""},
			Key:    problemsource.FindingKey + origin.FindingID,
		},
		Thing: nil, Kind: problems.LinkPartOf, Weak: false, Reason: reason,
	}, true
}

// row says a run, or a batch, in the words that its record shows.
func (a *Actions) row(troubled *activity.Troubled) problems.Record {
	run := &troubled.Record
	out := problems.Record{ //nolint:exhaustruct // The registry sets the rest.
		Key: runPrefix + troubled.Key, SourceName: hostName, Category: "",
	}
	// Of the members of a batch the worst names the row: a failure before an outcome nobody knows, before a stall.
	state := run.Task.State
	switch {
	case troubled.Failed > 0:
		state = runFailed
	case troubled.Unknown > 0:
		state = runUnknown
	case troubled.Stalled > 0:
		state = runGoing
	}
	switch state {
	case runFailed:
		out.Severity, out.Class, out.Label = severity.Error, "action.failed", "Failed"
	case runUnknown:
		out.Severity, out.Class, out.Label = severity.Warning, "action.unknown", "Outcome unknown"
	default:
		out.Severity, out.Class, out.Label = severity.Warning, "action.stuck", "Stalled"
		// What a stalled run says of its progress moves: a snooze is held to that it is stalled.
		out.Tie = &problems.Tie{Timed: out.Class, Open: out.Class, Shown: out.Class}
	}
	if finished, err := time.Parse(time.RFC3339Nano, run.FinishedAt); err == nil {
		out.FirstSeen, out.LastSeen = finished, finished
	}

	out.Title = clean(run.Presentation.Title)
	if said := a.said(troubled); said != "" {
		out.Title += ". " + said
	}

	labels := map[string]string{}
	if origin := run.Origin; origin != nil {
		word := "Fix "
		if origin.Kind == rollbackKind {
			word = "Rollback "
		}
		out.Label = word + strings.ToLower(out.Label[:1]) + out.Label[1:]
		labels["check"], labels["finding"] = origin.CheckID, origin.FindingID
		check := clean(a.config.CheckTitle(origin.CheckID))
		if check == "" {
			check = origin.CheckID
		}
		out.Title = check + ": " + out.Title
	}
	a.about(&out, run, labels)
	// An agent's and an automation's run keeps no object in its record.
	if actor := run.Actor; actor != nil && actor.Kind != actorPerson && run.Source.Resource == nil {
		out.TargetName = cmp.Or(clean(troubled.Object), objectUnknown)
	}
	out.Labels = labels
	return out
}

// said is what follows the name of the work: how many of a batch are each, or for one run the sentence that its record
// shows of it.
func (*Actions) said(troubled *activity.Troubled) string {
	if troubled.Failed+troubled.Unknown+troubled.Stalled > 1 {
		var counts []string
		for _, one := range [...]struct {
			count int
			word  string
		}{{troubled.Failed, "failed"}, {troubled.Unknown, "outcome unknown"}, {troubled.Stalled, "stalled"}} {
			if one.count > 0 {
				counts = append(counts, strconv.Itoa(one.count)+" "+one.word)
			}
		}
		return strings.Join(counts, ", ")
	}
	for _, said := range [...]string{troubled.Record.Presentation.Message, troubled.Record.Presentation.Details} {
		if said != "" && !activity.SaidYes(said) {
			return clean(said)
		}
	}
	return ""
}

// about says what the row is of: the object of the run where its connection is listed, else the connection or the
// plugin.
func (a *Actions) about(out *problems.Record, run *activity.Record, labels map[string]string) {
	plugin, connection := run.Source.PluginID, run.Source.ConnectionID
	if plugin == "" {
		return
	}
	out.SourceName = a.config.PluginName(plugin)
	out.Subject = problems.Subject{Kind: problems.SubjectPlugin, Plugin: plugin} //nolint:exhaustruct // Of a plugin.
	resource := run.Source.Resource
	if resource != nil {
		out.TargetName = clean(resource.Reference.Address.ID)
	}
	if connection == "" {
		return
	}
	name, known := a.config.ConnectionName(plugin, connection)
	if !known {
		out.Unlisted = connection
		return
	}
	out.ConnectionName = name
	out.Subject = problems.Subject{Kind: problems.SubjectConnection, Plugin: plugin, Connection: connection} //nolint:exhaustruct // Of a connection.
	if resource == nil {
		out.TargetName = name
		return
	}
	typ := resource.Reference.Address.Type
	out.TypeNames = a.config.TypeNames(plugin, connection, typ)
	labels["type"] = typ
	for _, entry := range resource.Reference.Address.Scope {
		labels["scope."+entry.Dimension] = entry.Value
	}
	// An address that names none has no key, and no page is of it.
	address, err := resourcev2.AddressKey(resource.Reference.Address)
	if err != nil {
		return
	}
	out.Subject = problems.Subject{ //nolint:exhaustruct // Of a resource.
		Kind: problems.SubjectResource, Plugin: plugin, Connection: connection, Reference: &resource.Reference, AddressKey: address,
	}
}
