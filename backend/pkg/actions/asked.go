package actions

import (
	"cmp"
	"context"
	"crypto/sha256"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// accessGroup is the declared group of the actions that hand out access (`sdkaction.Descriptor.Group`).
const accessGroup = "access"

// handsOut reports an action whose yes no form, sheet or dialog of the window stands for: a read, which gives something out, and an action of the access group
// that declares no parameters or is closed to agents, as a token request. Another of the group, as running a command, is asked once, by its form's button.
func handsOut(descriptor *sdkaction.Descriptor) bool {
	return descriptor.Effect == sdkaction.EffectRead || descriptor.Group == accessGroup && (!hasParameters(descriptor) || closedToAgents(descriptor))
}

// closedToAgents reports a declaration that says no agent may run the action. One that says nothing is not taken to say it.
func closedToAgents(descriptor *sdkaction.Descriptor) bool {
	return descriptor.Presentation != nil && descriptor.Presentation.Agent != nil && !*descriptor.Presentation.Agent
}

func hasParameters(descriptor *sdkaction.Descriptor) bool {
	return descriptor.ParamsSchema != nil && len(descriptor.ParamsSchema.Properties) > 0
}

// mustAskApart reports an action that needs a yes and hands out ([handsOut]).
func mustAskApart(descriptor *sdkaction.Descriptor) bool {
	return DescriptorRequiresConfirmation(*descriptor) && handsOut(descriptor)
}

// Who is asked before an admitted action runs is decided here and nowhere else.
type asked uint8

const (
	// askNobody: the call runs. For a person, their press of a form's button or of the window's dialog was the yes, or the change needs none.
	askNobody asked = iota
	// askWindow: the person is asked by the window's own dialog ([Question]); nothing runs and nothing is recorded until [Service.RunApproved].
	askWindow
	// askApart: whoever answers for the caller is asked in a window of the host's, outside every page: an automation's approver, another plugin's connection, and a page's call that the person is not at.
	askApart
)

// whoIsAsked reads the admitted caller and the descriptor the registry resolved and pinned, never what the request says of either. An agent's call was asked by the relay before it reached the hub, and the host's
// own and a plugin's backend call are not asked here. A page's change counts towards its burst, so this is read once for each run.
func (h *Hub) whoIsAsked(ctx context.Context, descriptor *sdkaction.Descriptor) asked {
	request, ok := invocation.FromContext(ctx)
	if !ok {
		return askNobody
	}
	switch request.Principal().Kind() {
	case invocation.KindAutomation:
		return askApart
	case invocation.KindWindow:
	case invocation.KindHost, invocation.KindPluginUI, invocation.KindPlugin, invocation.KindAgent:
		return askNobody
	}
	// A borrowed connection is asked for every time: no descriptor turns that off, and no yes is kept.
	if borrows(descriptor) {
		return askApart
	}
	needsYes := originOf(ctx) != nil || retryAction(ctx) != "" || DescriptorRequiresConfirmation(*descriptor)
	// The rails hold on every lane, as script in the window can call any of them: a burst is asked apart, and so is what needs a yes while a plugin with no process of its own runs code in the window.
	// Where a rail holds, the person is asked once, apart: no dialog first. A change counts when it runs, not when it is only asked about.
	if needsYes && h.unbacked() {
		return askApart
	}
	// What hands something out is asked in the host's own window, which script in the window cannot press: a call that says it was approved is asked as any other.
	if needsYes && handsOut(descriptor) {
		return askApart
	}
	if descriptor.Effect != sdkaction.EffectRead {
		if runs := !needsYes || approvedFor(ctx, descriptor); runs && h.burst(ctx) || !runs && h.bursting(ctx) {
			return askApart
		}
	}
	mark, page := ctx.Value(pageLaneKey{}).(pageLaneMark)
	if page && !mark.front && !approvedCall(ctx) && (needsYes || descriptor.Effect != sdkaction.EffectRead) {
		// Away from the page the person is at, a page's change is asked apart, confirmation or not.
		return askApart
	}
	switch {
	case !needsYes || approvedFor(ctx, descriptor):
		return askNobody
	case hasDialog(ctx):
		return askWindow
	}
	// A call that no window's dialog can answer is asked apart.
	return askApart
}

// hasDialog says that the caller can be answered with a question: the call came through the window's run or run-approved.
func hasDialog(ctx context.Context) bool {
	_, ok := ctx.Value(questionSlotKey{}).(*questionSlot)
	return ok
}

// burst counts a change of the calling window and reports whether it is one of a burst.
func (h *Hub) burst(ctx context.Context) bool {
	window, ok := callingWindow(ctx)
	return ok && !h.bursts.count(window, h.registry.now())
}

// bursting reports whether the calling window's next change would be one of a burst.
func (h *Hub) bursting(ctx context.Context) bool {
	window, ok := callingWindow(ctx)
	return ok && h.bursts.full(window, h.registry.now())
}

func callingWindow(ctx context.Context) (invocation.Principal, bool) {
	request, ok := invocation.FromContext(ctx)
	if !ok || request.Principal().Kind() != invocation.KindWindow {
		return invocation.Principal{}, false
	}
	if mark, page := ctx.Value(pageLaneKey{}).(pageLaneMark); page {
		return mark.window, true
	}
	return request.Principal(), true
}

func (h *Hub) unbacked() bool { return h.unbackedUI != nil && h.unbackedUI() }

// SetUnbackedUI tells the hub how to know that an enabled plugin runs code in the window with no backend of its own: such code has no access of its own, so while one is there, what needs a yes is asked apart.
func (h *Hub) SetUnbackedUI(unbacked func() bool) { h.unbackedUI = unbacked }

// FormStands reports whether a press on a form of the host's own, in this window, may be taken as the person's yes: the rails of every lane hold. It counts one change of
// the window's burst. It is for the host's services that ask their own questions; the hub's own lanes hold the same rails in [Hub.whoIsAsked].
func (h *Hub) FormStands(window invocation.Principal) bool {
	return !h.unbacked() && h.bursts.count(window, h.registry.now())
}

type approvedDigestKey struct{}

type shownEvidenceKey struct{}

type askedStampKey struct{}

// resentKey marks a call that answers a question, live or not.
type resentKey struct{}

// apartKey marks a call that answers a question said to be asked apart.
type apartKey struct{}

// stampKey is what of a source's stamp says which connection, and which system behind it, a question about request was about. What came to its catalog or
// left it says nothing of that: the action and its type are compared themselves, and the type's authority with them. An action that names no type has no
// authority of its own to compare, so any change of the authorities counts.
func stampKey(stamp Stamp, request *resourcev2.ActionRequest) string {
	key := strconv.FormatUint(stamp.Epoch, 10) + "/" + stamp.Binding
	if typ, _ := registryTypeIdentity(*request); typ == "" {
		key += "/" + strconv.FormatUint(stamp.AuthorityChanges, 10)
	}
	return key
}

// sameSource says that a yes given under one stamp is about the same start of the plugin and the connection, and the same system, as another.
func sameSource(asked, now Stamp, request *resourcev2.ActionRequest) bool {
	return asked.Generation == now.Generation && stampKey(asked, request) == stampKey(now, request)
}

// approvedCall says that the window sent the call as the person's yes.
func approvedCall(ctx context.Context) bool { return approved(ctx) }

// approvedFor says that the yes holds for this declaration: a yes to a dialog was given to the action as it was declared when the dialog was shown.
func approvedFor(ctx context.Context, descriptor *sdkaction.Descriptor) bool {
	if !approved(ctx) {
		return false
	}
	bound, _ := ctx.Value(approvedDigestKey{}).(string)
	if bound == "" {
		// A yes to no question is a form's button, or a plugin's review sheet on the page in front: on the host's own lanes it needs a form to have been there.
		if _, page := ctx.Value(pageLaneKey{}).(pageLaneMark); page {
			return true
		}
		return hasParameters(descriptor)
	}
	digest, err := sdkaction.DescriptorDigest(*descriptor)
	return err == nil && digest == bound
}

// What the record of a change says of its yes where nobody was asked in a window apart: the window's dialog, a form's button, or a page.
const (
	confirmedInDialog = "Confirmed in the window"
	startedFromForm   = "Started from a form"
	confirmedOnSheet  = "Confirmed on the page's sheet"
	startedFromPage   = "Started from the page"
)

// isSaidYes reports whether a record's message is what the host wrote of the yes, and no words of anyone about the run.
func isSaidYes(message string) bool {
	switch message {
	case confirmedInDialog, startedFromForm, confirmedOnSheet, startedFromPage:
		return true
	}
	return false
}

func saidYes(ctx context.Context) string {
	bound, _ := ctx.Value(approvedDigestKey{}).(string)
	page := pageLaneOf(ctx) != ""
	switch {
	case approved(ctx) && bound != "":
		return confirmedInDialog
	case approved(ctx) && page:
		return confirmedOnSheet
	case approved(ctx):
		return startedFromForm
	case page:
		return startedFromPage
	}
	return ""
}

// askedAnew is on a question that takes the place of one the person said yes to: what it was about is declared otherwise now, or is on another system.
const askedAnew = "Changed since you were asked"

// askedReconnected is on one that comes again only because the connection was started anew.
const askedReconnected = "Reconnected since you were asked"

// whyAskedAgain compares the declarations and the stamps ([stampKey]) of two questions, which begin with the start of the connection.
func whyAskedAgain(sameDeclaration bool, before, now string) string {
	_, before, _ = strings.Cut(before, "/")
	_, now, _ = strings.Cut(now, "/")
	if sameDeclaration && before == now {
		return askedReconnected
	}
	return askedAnew
}

// errAsked is the refusal of a run that needs the person's yes and has none. The window reads the question beside it and not the error.
var errAsked = resourcev2.NewError(actionDeclinedCode, "The request was not approved.")

type questionSlotKey struct{}

// questionSlot carries the question of a call back to the Wails service past every layer that rewords an error.
type questionSlot struct {
	question *Question
	digest   string
	// shown is what a delete's question showed, which the yes is held to.
	shown []*DeleteEvidence
	// stamp is the connection the question was about ([stampKey]); empty where the question pins it otherwise.
	stamp string
	// apart says that the question is the host's window's to ask.
	apart bool
}

// putToWindow hands the question to the window and refuses the run.
func putToWindow(ctx context.Context, confirmation *access.Confirmation, typeName func(string) string) error {
	if slot, ok := ctx.Value(questionSlotKey{}).(*questionSlot); ok {
		slot.question, slot.digest = windowQuestion(confirmation, typeName), confirmation.DescriptorDigest
	}
	return errAsked
}

// manyTargets is the most things that are changed on one press with nothing typed.
const manyTargets = 20

// The most parameters a small dialog lists, and the most runes of one; more than that is asked apart, where all of it can be read.
const (
	questionRows      = 8
	questionRowLength = 120
)

// showable is the parameters of a confirmation that the small dialog can list whole, those the title already says left out; false where one of them cannot be listed.
func showable(confirmation *access.Confirmation) ([]access.Given, bool) {
	var rows []access.Given
	for _, given := range confirmation.Parameters {
		if given.Unset || slices.ContainsFunc(confirmation.TitleParts, func(part access.TitlePart) bool { return part.Value && part.Name == given.Name }) {
			continue
		}
		if len(rows) == questionRows || utf8.RuneCountInString(given.Value) > questionRowLength || strings.ContainsAny(given.Value, "\r\n") {
			return nil, false
		}
		rows = append(rows, given)
	}
	return rows, true
}

// windowQuestion says a confirmation as the window's small dialog does: a title, one line at most, the verb. typeName is what the catalog calls a type, or nil.
func windowQuestion(confirmation *access.Confirmation, typeName func(string) string) *Question {
	message, _, _ := strings.Cut(strings.TrimSpace(confirmation.Message), "\n")
	question := &Question{
		ID: "", Title: confirmation.Title, Message: message, Label: confirmation.Label,
		Destructive: confirmation.Effect == string(sdkaction.EffectDestructive), TypedName: confirmation.TypedName, Dependents: dependentsLine(confirmation.DependentCounts, typeName), Given: nil, Warning: "", Apart: false,
	}
	question.Given, _ = showable(confirmation)
	return question
}

// deleteWarning is what a delete's question warns of: what the evidence of its targets says, and that a record was not read, so that nothing is known of what may keep its object from going. Empty where
// there is neither. The finalizers a record names are no warning: claims and containers of a kind always have some.
func deleteWarning(evidence []*DeleteEvidence) string {
	unread, hidden := 0, false
	var said []string
	for _, target := range evidence {
		switch {
		case target == nil:
		case target.Unrecorded:
			// The host's note that not all was shown says less of such a target than the line below.
			unread++
		default:
			hidden = hidden || target.WarningsCut
			// The host's note that not all was listed is about its own limit or a graph not yet read, and no warning.
			for _, warning := range target.recordWarnings() {
				if !slices.Contains(said, warning) {
					said = append(said, warning)
				}
			}
		}
	}
	// What the host says itself is never cut: the provider's words have what is left.
	var own []string
	if hidden {
		own = append(own, hiddenWarning)
	}
	switch {
	case unread == 0:
	case len(evidence) == 1:
		own = append(own, "Its record could not be read, so what may keep it is not known.")
	default:
		own = append(own, strconv.Itoa(unread)+" of "+strconv.Itoa(len(evidence))+" records could not be read, so what may keep them is not known.")
	}
	host := strings.Join(own, " ")
	if len(said) == 0 {
		return host
	}
	line, shown := apperror.PublicText(strings.Join(said, " "), warningRunes-len(host)-1)
	switch {
	case shown:
	case hidden:
		return host
	default:
		line = hiddenWarning
	}
	return strings.TrimSpace(line + " " + host)
}

// hiddenWarning is said where the provider warned of more than can be shown.
const hiddenWarning = "The provider warned about this deletion, in words that cannot be shown."

const warningRunes = 300

// apartQuestion tells a window that the host's own window asks: there is nothing for it to draw.
func apartQuestion() *Question {
	return &Question{ID: "", Title: "", Message: "", Label: "", Destructive: false, TypedName: "", Dependents: "", Given: nil, Warning: "", Apart: true}
}

// dependentsNotKnown stands where a count was tried and did not come, or counted none of not all. It stops nothing and is no warning.
const dependentsNotKnown = "Dependents not known."

// dependentsLine is what else a destructive action takes with it, where the graph counted it; empty where nothing was counted or none depends. "Not known" is never said as none.
func dependentsLine(counts *access.DependentCounts, typeName func(string) string) string {
	switch {
	case counts == nil:
		return ""
	case counts.Total == nil || counts.Total.N <= 0 && (counts.Partial || counts.Total.AtLeast):
		return dependentsNotKnown
	case counts.Total.N <= 0:
		return ""
	}
	n, total := counts.Total.N, strconv.Itoa(counts.Total.N)
	if counts.Partial || counts.Total.AtLeast {
		total = "At least " + total
	}
	// One type that is all of them is said by its name; else they are resources.
	named := ""
	if typeName != nil && counts.OmittedTypes == 0 && len(counts.ByType) == 1 && counts.ByType[0].N == n {
		named = typeName(counts.ByType[0].Type)
	}
	switch {
	case n == 1:
		return total + " " + cmp.Or(named, "resource") + " depends on it."
	case named == "":
		return total + " resources depend on it."
	}
	return counted(total, named) + " depend on it."
}

// takesPlainS is a name that ends in a letter whose plural is a plain "s".
var takesPlainS = regexp.MustCompile(`(?i)[a-gi-rt-w]$`)

// counted is several of one type, said as the window says it (`counted.ts`; both are held to `testdata/counted.json`). A type gives the host no plural: a name that
// takes a plain "s" gets one, and every other is counted as it is.
func counted(count, noun string) string {
	if takesPlainS.MatchString(noun) {
		return count + " " + noun + "s"
	}
	return count + " × " + noun
}

// questionsPerWindow bounds the questions a window holds unanswered; the oldest goes first. A question older than questionLife is no longer answered.
const (
	questionsPerWindow = 32
	questionLife       = 2 * time.Minute
)

// totalDependents is the counts of several targets as one: partial where one of them was not counted.
func totalDependents(counts []*access.DependentCounts) *access.DependentCounts {
	total, partial, counted, atLeast := 0, false, false, false
	byType := map[string]access.DependentNumber{}
	omitted := 0
	for _, one := range counts {
		if one == nil || one.Total == nil {
			partial = true
			continue
		}
		counted = true
		total += one.Total.N
		atLeast = atLeast || one.Total.AtLeast
		partial = partial || one.Partial
		omitted += one.OmittedTypes
		for _, of := range one.ByType {
			sum := byType[of.Type]
			byType[of.Type] = access.DependentNumber{N: sum.N + of.N, AtLeast: sum.AtLeast || of.AtLeast}
		}
	}
	switch {
	case counted:
	case slices.ContainsFunc(counts, func(one *access.DependentCounts) bool { return one != nil }):
		// Tried, and none came.
		notKnown := access.NotCounted()
		return &notKnown
	default:
		return nil
	}
	sum := &access.DependentCounts{Total: &access.DependentNumber{N: total, AtLeast: atLeast}, ByType: nil, Partial: partial, OmittedTypes: omitted, Reason: "", EveryType: nil}
	for _, typ := range slices.Sorted(maps.Keys(byType)) {
		sum.ByType = append(sum.ByType, access.DependentCount{Type: typ, DependentNumber: byType[typ]})
	}
	return sum
}

type askedQuestion struct {
	window  invocation.Principal
	id      string
	plugin  string
	lane    string
	digest  string
	request [sha256.Size]byte
	at      time.Time
	shown   []*DeleteEvidence
	stamp   string
	apart   bool
}

// askedQuestions holds what was asked, so that a yes is good for that and once. The zero value is ready.
type askedQuestions struct {
	mu   sync.Mutex
	held []askedQuestion
	// now is the clock the life of a question is read by; nil is time.Now.
	now func() time.Time
}

func (q *askedQuestions) clock() time.Time {
	if q.now != nil {
		return q.now()
	}
	return time.Now()
}

func (q *askedQuestions) add(window invocation.Principal, plugin, lane, encoded string, slot *questionSlot) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	// What has expired can be answered by no window, so it is not kept for one that asks nothing more: it holds what its question showed.
	now := q.clock()
	q.held = slices.DeleteFunc(q.held, func(held askedQuestion) bool { return now.Sub(held.at) >= questionLife })
	mine, oldest := 0, -1
	for i := range q.held {
		if q.held[i].window == window {
			mine++
			if oldest < 0 {
				oldest = i
			}
		}
	}
	if mine >= questionsPerWindow {
		q.held = append(q.held[:oldest], q.held[oldest+1:]...)
	}
	id := uuid.NewString()
	q.held = append(q.held, askedQuestion{window: window, id: id, plugin: plugin, lane: lane, digest: slot.digest, shown: slot.shown, stamp: slot.stamp, apart: slot.apart, at: q.clock(), request: sha256.Sum256([]byte(encoded))})
	return id
}

// take spends a question: it answers what was asked only for the window, plugin, lane and request that were asked, and while it lives.
func (q *askedQuestions) take(window invocation.Principal, id, plugin, lane, encoded string) (askedQuestion, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.held {
		if held := q.held[i]; held.id == id && held.window == window {
			q.held = append(q.held[:i], q.held[i+1:]...)
			return held, held.plugin == plugin && held.lane == lane && held.request == sha256.Sum256([]byte(encoded)) && q.clock().Sub(held.at) < questionLife
		}
	}
	var none askedQuestion
	return none, false
}
