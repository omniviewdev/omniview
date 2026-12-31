package actions

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	createWarnings = "Warning"
	createWarns    = "Check"
	createNotTold  = "Not told"

	createReplaces       = "It can replace an object that exists."
	createIsThere        = "One of this name is there now."
	createFirstCanExist  = "The first one can still exist"
	createEarlierUnread  = "An earlier write cannot be read. It can have made this object."
	createStoresRestHint = "The server would store something else too."
)

// createQuestion is what the person is asked, in the consent window. A warning is only what somebody said. What nobody said is one quiet row, so that a warning
// in every question teaches nobody to press past it.
func (h *Hub) createQuestion(plan CreatePlan, plugin string, in CreateRequest, stored *resourcev2.Value, place CreatePlace) (access.Confirmation, error) {
	caller, _ := invocation.FromContext(plan.Context)
	target := caller.Target()
	var rows ApplyPlan
	rows.Privacy, rows.Covered, rows.Sensitive = plan.Privacy, plan.Covered, plan.Sensitive
	sent := rows.diff(emptyLike(in.Object), in.Object)
	if sent.refusal() != "" {
		return access.Confirmation{}, invalidApply(createTooLarge)
	}
	arguments, err := json.Marshal(struct {
		Route  resourcev2.AccessRoute      `json:"route"`
		Target resourcev2.TypeActionTarget `json:"target"`
		Name   string                      `json:"name,omitempty"`
	}{in.Route, in.Target, in.Name})
	if err != nil {
		return access.Confirmation{}, invalidApply("The create cannot be confirmed.")
	}
	effect := sdkaction.EffectWrite
	if plan.replaces() {
		effect = sdkaction.EffectDestructive
	}
	text := sdkaction.Confirmation{Title: createLabel, Message: "", Label: createLabel}
	confirmation := humanConfirmation(target, plan.Generation, plan.Digest, string(arguments), plan.Revision, effect, text, nil)
	confirmation.Subject = resourceSubject(target, plan.DisplayName, 1)
	SetCreateTitle(&confirmation, plan.DisplayName, in.Target.Type, in.Name)
	confirmation.PageOf = pageOf(plan.Context, target)
	if plan.IDDimension != "" {
		// That a list's scope takes any name says nothing of the object. The title has its name.
		confirmation.TypeTarget = &access.TypeTarget{Name: "", ID: "", IDDimension: plan.IDDimension}
	}
	if silent := createSilence(plan, place); len(silent) > 0 {
		confirmation.Facts = append(confirmation.Facts, notTold(h.PluginName(plugin), silent))
	}
	var reason access.RunContext
	reason.Changes, reason.PreviewedAt, reason.Unchecked = applyRows(sent.changes), new(time.Now().UTC()), stored == nil
	showEmpty(reason.Changes, in.Object)
	if stored != nil {
		added := rows.serverDiff(in.Object, *stored)
		reason.ServerChanges, reason.OmittedServerChanges = applyRows(added.changes), added.unlisted()
		if len(added.changes) > 0 || added.unlisted() > 0 {
			confirmation.Message = createStoresRestHint
		}
	}
	confirmation.Context = &reason
	return confirmation, nil
}

// withWarnings is the question with its warnings before the other facts.
func withWarnings(question access.Confirmation, warnings []string) access.Confirmation {
	question.Subject = new(*question.Subject) // The asking completes it.
	if len(warnings) == 0 {
		return question
	}
	values := make([]access.FactValue, len(warnings))
	for i, warning := range warnings {
		values[i].Text, values[i].Warn = warning, createWarns
	}
	question.Facts = append([]access.Fact{{Label: createWarnings, Values: values}}, question.Facts...)
	return question
}

// SetCreateTitle asks for a create in the host's words, of which the name is a value. The kind is a part of its own, so nothing in it is a placeholder.
func SetCreateTitle(confirmation *access.Confirmation, displayName, typ, name string) {
	words := func(text string) access.TitlePart { return access.TitlePart{Text: text, Value: false, Name: ""} }
	value := func(text string) access.TitlePart { return access.TitlePart{Text: text, Value: true, Name: ""} }
	title := []access.TitlePart{words(createLabel + " "), words(createKind(displayName, typ))}
	if name != "" {
		title = append(title, words(` "`), value(name), words(`"`))
	}
	setTitle(confirmation, append(title, words("?")))
	confirmation.Label = createLabel
}

// createKind is what a person calls the type, by the plugin's word where it can be shown.
func createKind(displayName, typ string) string {
	if kind, shown := apperror.PublicText(displayName, subjectLabelRunes); shown {
		return kind
	}
	kind := []rune(apperror.CleanDisplayText(typ))
	return string(kind[:min(len(kind), subjectLabelRunes)])
}

// showEmpty has the rows of empty values say so, also where values are hidden: there is nothing to hide, and a person looks for what they left out.
func showEmpty(rows []access.Change, object resourcev2.Value) {
	for i := range rows {
		if rows[i].After == "" {
			rows[i].After = emptyText(valueAt(object, rows[i].Path))
		}
	}
}

// hiddenValues are the values of a create that its rows, after [showEmpty], say nothing of. A map or a list whose own row says nothing can have rows for
// what is in it: those tell which of it is hidden.
func hiddenValues(rows []access.Change, object resourcev2.Value) []resourcev2.Value {
	var hidden []resourcev2.Value
	for _, row := range rows {
		inside := func(other access.Change) bool { return strings.HasPrefix(other.Path, row.Path+"/") }
		if row.After == "" && !slices.ContainsFunc(rows, inside) {
			hidden = append(hidden, valueAt(object, row.Path))
		}
	}
	return hidden
}

// valueAt is the value that a row of a create is of. Its path is a JSON pointer.
func valueAt(value resourcev2.Value, path string) resourcev2.Value {
	unescape := strings.NewReplacer("~1", "/", "~0", "~")
	for _, token := range strings.Split(path, "/")[1:] {
		if value.Kind == applyListKind {
			at, err := strconv.Atoi(token)
			if err != nil || at < 0 || at >= len(value.List) {
				return noValue()
			}
			value = value.List[at]
			continue
		}
		value = value.Map[unescape.Replace(token)]
	}
	return value
}

// emptyText is an empty value as a row shows it, and nothing for any other.
func emptyText(value resourcev2.Value) string {
	switch {
	case value.Kind == applyStringKind && value.String == "":
		return `""`
	case value.Kind == mcpMapKind && len(value.Map) == 0:
		return "{}"
	case value.Kind == applyListKind && len(value.List) == 0:
		return "[]"
	case value.Kind == nullValue().Kind:
		return valueKindNull
	}
	return ""
}

// notTold is the quiet row of what the plugin does not say.
func notTold(pluginName string, silent []string) access.Fact {
	var quiet access.FactValue
	quiet.Text = "Not told by " + pluginName + ": " + strings.Join(silent, ", ")
	return access.Fact{Label: createNotTold, Values: []access.FactValue{quiet}}
}

// NothingToldOfCreate is the quiet row of a create that is sent without a plan of the plugin, as an agent's is. placeState is what the connection says of its
// account, as in a [CreatePlace].
func NothingToldOfCreate(pluginName, placeState string) access.Fact {
	var plan CreatePlan
	var place CreatePlace
	place.State = placeState
	return notTold(pluginName, createSilence(plan, place))
}

// createSilence is what the plugin does not say of this create.
func createSilence(plan CreatePlan, place CreatePlace) []string {
	var silent []string
	if place.State != types.PlaceReached {
		silent = append(silent, "account")
	}
	if !plan.Writes {
		silent = append(silent, "side effects")
	}
	if plan.DryRun == nil {
		silent = append(silent, "preview")
	}
	return silent
}

// createWarnings are what the plugin says of the create, and what the host knows of an earlier one that can have made the same object.
func (h *Hub) createWarnings(plan CreatePlan, plugin string, in CreateRequest) []string {
	var warnings []string
	if plan.replaces() {
		said := createReplaces
		if plan.Exists {
			said += " " + createIsThere
		}
		warnings = append(warnings, said)
	}
	if plan.Writes {
		for _, effect := range shownEffects(plan.Facts.Effects) {
			warnings = append(warnings, effectLine(effect))
		}
	}
	files := h.follow.files
	for _, f := range files.Runs(plugin) {
		if canStillExist(f) && (f.RunID == in.After || f.Head.Route.Connection == in.Route.Connection && f.Head.Target.Type == in.Target.Type && f.Head.Name == in.Name) {
			warnings = append(warnings, firstCanExist(f.Called(), time.UnixMilli(f.Began)))
		}
	}
	unread := files.Unreadable(plugin)
	for _, newer := range files.Newer(plugin) {
		here := newer.Warns && newer.Connection == in.Route.Connection && newer.Type == in.Target.Type
		switch {
		case in.After != "" && newer.RunID == in.After, here && newer.Name == in.Name:
			warnings = append(warnings, firstCanExist(apperror.SpelledDisplayText(newer.Name), time.Time{}))
		case here && newer.Name == "": // It can be of this name.
			unread = true
		}
	}
	if unread {
		warnings = append(warnings, createEarlierUnread)
	}
	return warnings
}

// canStillExist says that nobody knows of a run that it made nothing, or that something of a refused one was seen.
func canStillExist(f runs.File) bool {
	if f.Open || f.Outcome == string(resourcev2.Unknown) {
		return true
	}
	// As the line of the run says it.
	seen := runs.ViewOf(f, zeroNow(), "", time.UnixMilli(f.Began)).Effect
	return f.Outcome == string(resourcev2.Refused) && (seen == string(resourcev2.EffectSome) || seen == string(resourcev2.EffectAll))
}

func zeroNow() runs.Now {
	var none runs.Now
	return none
}

func firstCanExist(name string, began time.Time) string {
	said := createFirstCanExist
	if name != "" {
		said += ": " + name
	}
	if !began.IsZero() {
		said += ", begun " + began.Format("2 Jan 15:04")
	}
	return said + "."
}

// shownEffects are the declared side effects with their labels as a person reads them, in the question and in the file of the run.
func shownEffects(declared []resourcev2.SideEffect) []resourcev2.SideEffect {
	out := slices.Clone(declared)
	for i := range out {
		if label, shown := apperror.PublicText(out[i].Label, subjectLabelRunes); shown {
			out[i].Label = label
		} else {
			out[i].Label = out[i].ID
		}
	}
	return out
}

// effectLine is a declared side effect as the question says it, such as "Creates: Final snapshot, costs money", with a full stop.
func effectLine(effect resourcev2.SideEffect) string {
	// The words of the contract are verbs already ([resourcev2.SideEffect]).
	line := strings.ToUpper(effect.Does[:1]) + effect.Does[1:] + ": " + effect.Label
	if effect.Costs == resourcev2.Yes {
		line += ", costs money"
	}
	return line + "."
}
