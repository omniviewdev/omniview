package actions

import (
	"context"
	"crypto/sha256"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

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
func (h *Hub) whoIsAsked(ctx context.Context, plugin string, descriptor *sdkaction.Descriptor) asked {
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
	mark, page := ctx.Value(pageLaneKey{}).(pageLaneMark)
	if page {
		// A page's rails. Away from the page the person is at, a change is asked apart, confirmation or not, and so is one of a burst.
		front := mark.front || approvedCall(ctx)
		if descriptor.Effect != sdkaction.EffectRead && (!h.bursts.count(pageKey{window: mark.window, plugin: plugin}, h.registry.now()) || !front) {
			return askApart
		}
		if needsYes && !front {
			return askApart
		}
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

type approvedDigestKey struct{}

// approvedCall says that the window sent the call as the person's yes.
func approvedCall(ctx context.Context) bool { return approved(ctx) }

// approvedFor says that the yes holds for this declaration: a yes to a dialog was given to the action as it was declared when the dialog was shown.
func approvedFor(ctx context.Context, descriptor *sdkaction.Descriptor) bool {
	if !approved(ctx) {
		return false
	}
	bound, _ := ctx.Value(approvedDigestKey{}).(string)
	if bound == "" {
		return true
	}
	digest, err := sdkaction.DescriptorDigest(*descriptor)
	return err == nil && digest == bound
}

// startedFromPage is what the record of a page's change says where nobody was asked in a window.
const startedFromPage = "Started from the page"

// errAsked is the refusal of a run that needs the person's yes and has none. The window reads the question beside it and not the error.
var errAsked = resourcev2.NewError(actionDeclinedCode, "The request was not approved.")

type questionSlotKey struct{}

// questionSlot carries the question of a call back to the Wails service past every layer that rewords an error.
type questionSlot struct {
	question *Question
	digest   string
}

// putToWindow hands the question to the window and refuses the run.
func putToWindow(ctx context.Context, confirmation *access.Confirmation, targets int) error {
	if slot, ok := ctx.Value(questionSlotKey{}).(*questionSlot); ok {
		slot.question, slot.digest = windowQuestion(confirmation, targets), confirmation.DescriptorDigest
	}
	return errAsked
}

// manyTargets is the most things that are changed on one press with nothing typed.
const manyTargets = 20

// windowQuestion says a confirmation as the window's small dialog does: a title, one line at most, the verb.
func windowQuestion(confirmation *access.Confirmation, targets int) *Question {
	message, _, _ := strings.Cut(strings.TrimSpace(confirmation.Message), "\n")
	question := &Question{
		ID: "", Title: confirmation.Title, Message: message, Label: confirmation.Label,
		Destructive: confirmation.Effect == string(sdkaction.EffectDestructive), TypedName: "", Dependents: dependentsLine(confirmation.DependentCounts),
	}
	if targets > manyTargets {
		question.TypedName = strings.ToLower(confirmation.Label)
	}
	return question
}

// dependentsLine is what else a destructive action takes with it, where the graph counted it; empty where it gave no count or counted none. "Not known" is never said as none.
func dependentsLine(counts *access.DependentCounts) string {
	if counts == nil || counts.Total == nil || counts.Total.N <= 0 {
		return ""
	}
	total := strconv.Itoa(counts.Total.N)
	if counts.Partial {
		total = "At least " + total
	}
	if counts.Total.N == 1 && !counts.Partial {
		return "1 resource depends on it."
	}
	return total + " resources depend on it."
}

// questionsPerWindow bounds the questions a window holds unanswered; the oldest goes first.
const questionsPerWindow = 32

type askedQuestion struct {
	window  invocation.Principal
	id      string
	plugin  string
	lane    string
	digest  string
	request [sha256.Size]byte
}

// askedQuestions holds what was asked, so that a yes is good for that and once. The zero value is ready.
type askedQuestions struct {
	mu   sync.Mutex
	held []askedQuestion
}

func (q *askedQuestions) add(window invocation.Principal, plugin, lane, encoded, digest string) string {
	q.mu.Lock()
	defer q.mu.Unlock()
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
	q.held = append(q.held, askedQuestion{window: window, id: id, plugin: plugin, lane: lane, digest: digest, request: sha256.Sum256([]byte(encoded))})
	return id
}

// take spends a question: it answers its declaration's digest only for the window, plugin, lane and request that were asked.
func (q *askedQuestions) take(window invocation.Principal, id, plugin, lane, encoded string) (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.held {
		if held := q.held[i]; held.id == id && held.window == window {
			q.held = append(q.held[:i], q.held[i+1:]...)
			return held.digest, held.plugin == plugin && held.lane == lane && held.request == sha256.Sum256([]byte(encoded))
		}
	}
	return "", false
}
