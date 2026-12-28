package desktop

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Fixes is what the service asks of the fixes of findings. [fix.Coordinator] implements it.
type Fixes interface {
	Offers(ctx context.Context, f fix.Finding) (fix.Answer, error)
	PreviewFix(ctx context.Context, f fix.Finding, fixID string) (fix.Previewed, error)
	ApplyFix(ctx context.Context, f fix.Finding, fixID, offerHash string) (fix.Applied, error)
	ApplyFixes(ctx context.Context, chosen []fix.Chosen, fixID string, aside fix.Aside) (fix.Several, error)
	Rollback(ctx context.Context, plugin, connection, runID string) (fix.Applied, error)
	Runs(ctx context.Context, f fix.Finding) ([]fix.Run, error)
	UnderWay(ctx context.Context, f fix.Finding) (fix.State, error)
}

// FixOffer is one fix of a finding as a window is told it. It holds no param: a window names the fix and the offer.
type FixOffer struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Kind is "action" or "manual".
	Kind   string `json:"kind"`
	Effect string `json:"effect,omitempty"`
	// Rollback is "bound", "none" where the check says why in RollbackReason, or "unavailable" where the host does.
	Rollback       string `json:"rollback,omitempty"`
	RollbackReason string `json:"rollbackReason,omitempty"`
	// Offer names what is offered, for an apply. It is empty when the fix cannot be applied, and Reason says why.
	Offer  string `json:"offer,omitempty"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	// VerifySeconds is how long the check has to clear after the fix ran.
	VerifySeconds int `json:"verifySeconds,omitempty"`
	// Several is how many findings of the check one question would fix, where the action runs on several objects and
	// more than one fires, and Firing how many fire.
	Several int `json:"several,omitempty"`
	Firing  int `json:"firing,omitempty"`
	// Steps is the Markdown of what a person does, of a manual fix.
	Steps string `json:"steps,omitempty"`
}

// OffersAnswer is what a finding offers now. There are no fixes when its check could not be asked, and State and
// Unproven say why.
type OffersAnswer struct {
	State    string     `json:"state"`
	Unproven string     `json:"unproven,omitempty"`
	Fixes    []FixOffer `json:"fixes"`
}

// PreviewAnswer is one offer with what its action would change.
type PreviewAnswer struct {
	Fix      FixOffer           `json:"fix"`
	Changes  []sdkaction.Change `json:"changes"`
	Warnings []string           `json:"warnings"`
	Blockers []string           `json:"blockers"`
	// Projected says what the finding's check would say after the changes, clears, still-fires or not-projected, and is
	// empty where nothing was previewed. Opens are the titles of the checks that would come to fire.
	Projected string   `json:"projected,omitempty"`
	Opens     []string `json:"opens"`
}

// ApplyAllAnswer is what came of a fix of several findings: the activity record of the run, or what the host says where
// nothing was asked about.
type ApplyAllAnswer struct {
	Record  string `json:"record,omitempty"`
	Message string `json:"message,omitempty"`
	// Done says that nothing is left to fix of what was chosen.
	Done bool `json:"done,omitempty"`
}

// ApplyAnswer is what came of an apply or a rollback: the activity record of the run, or what the finding offers now
// when the offer that was named is not the one that stands.
type ApplyAnswer struct {
	Record string        `json:"record,omitempty"`
	Fresh  *OffersAnswer `json:"fresh,omitempty"`
}

// FixRun is one run of a fix of a finding, and where it stands.
type FixRun struct {
	Fix string `json:"fix"`
	// Title is what the check calls the fix, empty until the run has read it and for a fix that has none.
	Title  string `json:"title,omitempty"`
	Record string `json:"record"`
	State  string `json:"state"`
	// OfRun is the record of the fix that this run undoes.
	OfRun       string `json:"ofRun,omitempty"`
	CanRollBack bool   `json:"canRollBack"`
	// Unanswered says that no answer came to the write of the run, which may still be made.
	Unanswered bool `json:"unanswered,omitempty"`
	// Stayed are the paths that the fix wrote and of which the preview of its rollback showed no change back.
	Stayed []string `json:"stayed,omitempty"`
	// StartedAt is when the run was asked for, and EndedAt when it ended.
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

// FixesAnswer is the runs of a finding that are remembered, oldest first.
type FixesAnswer struct {
	Runs []FixRun `json:"runs"`
}

type fixRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	ID         string `json:"id"`
	Fix        string `json:"fix"`
}

func (r *fixRequest) check() error {
	return checkNames(r.Plugin, r.Connection, r.ID, r.Fix)
}

type applyRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	ID         string `json:"id"`
	Fix        string `json:"fix"`
	Offer      string `json:"offer"`
}

func (r *applyRequest) check() error {
	return checkNames(r.Plugin, r.Connection, r.ID, r.Fix, r.Offer)
}

type applyAllRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	ID         string `json:"id"`
	Fix        string `json:"fix"`
	Token      string `json:"token"`
}

func (r *applyAllRequest) check() error {
	return checkNames(r.Plugin, r.Connection, r.ID, r.Fix, r.Token)
}

type rollbackRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Run        string `json:"run"`
}

func (r *rollbackRequest) check() error { return checkNames(r.Plugin, r.Connection, r.Run) }

// checkNames bounds what names a fix of a finding of a connection, every part of which is required.
func checkNames(pluginID, connection string, ids ...string) error {
	if len(pluginID) > maxNameBytes || len(connection) > ident.MaxConnectionIDBytes {
		return errTooLarge()
	}
	missing := pluginID == "" || connection == ""
	for _, id := range ids {
		if len(id) > maxIDBytes {
			return errTooLarge()
		}
		missing = missing || id == ""
	}
	if missing {
		return errInvalid()
	}
	return nil
}

// Offers answers what the fixes of a finding are now.
func (s *Service) Offers(ctx context.Context, request string) (*OffersAnswer, error) {
	var in findingRequest
	ctx, err := s.admitFix(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	answer, err := s.config.Fixes.Offers(ctx, fix.Finding{Plugin: in.Plugin, Connection: in.Connection, ID: in.ID})
	if err != nil {
		return nil, fixError(err)
	}
	out := offersAnswer(&answer)
	s.stepsOf(in, out)
	for i := range answer.Offers {
		if !answer.Offers[i].Bulk || answer.Offers[i].Hash == "" {
			continue
		}
		if all, _ := s.firing(in); len(all) > 1 {
			out.Fixes[i].Several, out.Fixes[i].Firing = min(len(all), actions.MaxFixes), len(all)
		}
	}
	return out, nil
}

// stepsOf puts on each manual fix what its check's pack says a person does.
func (s *Service) stepsOf(in findingRequest, out *OffersAnswer) {
	if !slices.ContainsFunc(out.Fixes, func(one FixOffer) bool { return one.Kind == string(fix.KindManual) }) {
		return
	}
	_, f, _, err := s.detail(in)
	if err != nil {
		return
	}
	steps := s.config.Packs.CheckPackReport(f.Plugin).Steps[f.Check]
	for i := range out.Fixes {
		if out.Fixes[i].Kind == string(fix.KindManual) {
			out.Fixes[i].Steps = steps[out.Fixes[i].ID]
		}
	}
}

// firing are the findings that fire now of the check of one finding, on its connection, that one first, and apart from
// them those that a person has snoozed. Both are nil where the finding is not held, or does not fire.
func (s *Service) firing(in findingRequest) ([]fix.Chosen, []fix.Chosen) {
	var chosen, snoozed []fix.Chosen
	_, named, of, err := s.detail(in)
	if err != nil || !fires(named) {
		return nil, nil
	}
	add := func(f *checks.Finding) {
		if s.config.Snoozed != nil && s.config.Snoozed(in.Plugin, in.Connection, f.ID) {
			snoozed = append(snoozed, chosenOf(in, f))
		} else {
			chosen = append(chosen, chosenOf(in, f))
		}
	}
	add(named)
	var query checks.Query
	query.Connection, query.Check = of.ID, named.Check
	for f := range s.config.Engine.Findings(query).All() {
		if f.ID != named.ID && f.Plugin == named.Plugin && fires(f) {
			add(f)
		}
	}
	return chosen, snoozed
}

// fires says that a finding is one that a fix of several takes: open, and read now. One that is suppressed was put aside.
func fires(f *checks.Finding) bool { return f.State == checks.StateOpen && f.Stale == nil }

func chosenOf(in findingRequest, f *checks.Finding) fix.Chosen {
	return fix.Chosen{Finding: fix.Finding{Plugin: in.Plugin, Connection: in.Connection, ID: f.ID}, Reference: f.Reference}
}

// ApplyFixAll applies a fix of every finding of the check of one finding, on its connection, after a person is asked
// once. One question takes at most as many as it can list. The press is named by a token, under which its window is told
// how far it is and stops it.
func (s *Service) ApplyFixAll(ctx context.Context, request string) (*ApplyAllAnswer, error) {
	var in applyAllRequest
	ctx, err := s.admitFix(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	chosen, snoozed := s.firing(findingRequest{Plugin: in.Plugin, Connection: in.Connection, ID: in.ID})
	if len(chosen) == 0 && len(snoozed) > 0 {
		return &ApplyAllAnswer{Record: "", Message: "Nothing can be fixed now. What fires is snoozed.", Done: false}, nil
	}
	if len(chosen) == 0 {
		return nil, refusal(codeNotFound, "The finding does not fire now.")
	}
	press, done, err := s.config.Press(ctx, in.Plugin, in.Token)
	if err != nil {
		return nil, fixError(err)
	}
	defer done()
	several, err := s.config.Fixes.ApplyFixes(press, chosen[:min(len(chosen), actions.MaxFixes)], in.Fix,
		fix.Aside{Snoozed: snoozed, Beyond: max(0, len(chosen)-actions.MaxFixes)})
	if err != nil {
		// A press that its person stopped before anything was written is over: there is no failure to tell of.
		if actions.PressStopped(press) {
			return &ApplyAllAnswer{Record: several.Record, Message: "", Done: false}, nil
		}
		refused := fixError(err)
		refused.Instance = several.Record
		if refused.Code == "TIMEOUT" {
			// Once the writes begin, the answer is what became of each.
			refused.Detail += " Nothing was written."
		}
		return nil, refused
	}
	return &ApplyAllAnswer{Record: several.Record, Message: several.Message, Done: several.Done}, nil
}

// PreviewFix answers what one fix of a finding would change.
func (s *Service) PreviewFix(ctx context.Context, request string) (*PreviewAnswer, error) {
	var in fixRequest
	ctx, err := s.admitFix(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	previewed, err := s.config.Fixes.PreviewFix(ctx, fix.Finding{Plugin: in.Plugin, Connection: in.Connection, ID: in.ID}, in.Fix)
	if err != nil {
		return nil, fixError(err)
	}
	return &PreviewAnswer{
		Fix:       fixOffer(&previewed.Offer),
		Changes:   append([]sdkaction.Change{}, previewed.Preview.Changes...),
		Warnings:  append([]string{}, previewed.Preview.Warnings...),
		Blockers:  append([]string{}, previewed.Preview.Blockers...),
		Projected: string(previewed.Projection.Finding),
		Opens:     append([]string{}, previewed.Projection.Opens...),
	}, nil
}

// ApplyFix runs the offer that was read, after a person is asked.
func (s *Service) ApplyFix(ctx context.Context, request string) (*ApplyAnswer, error) {
	var in applyRequest
	ctx, err := s.admitFix(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	of := fix.Finding{Plugin: in.Plugin, Connection: in.Connection, ID: in.ID}
	return applyAnswer(s.config.Fixes.ApplyFix(ctx, of, in.Fix, in.Offer))
}

// Rollback undoes a run of a fix, after a person is asked.
func (s *Service) Rollback(ctx context.Context, request string) (*ApplyAnswer, error) {
	var in rollbackRequest
	ctx, err := s.admitFix(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	return applyAnswer(s.config.Fixes.Rollback(ctx, in.Plugin, in.Connection, in.Run))
}

// Fixes answers what became of the runs of the fixes of a finding.
func (s *Service) Fixes(ctx context.Context, request string) (*FixesAnswer, error) {
	var in findingRequest
	ctx, err := s.admitFix(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	runs, err := s.config.Fixes.Runs(ctx, fix.Finding{Plugin: in.Plugin, Connection: in.Connection, ID: in.ID})
	if err != nil {
		return nil, fixError(err)
	}
	answer := &FixesAnswer{Runs: make([]FixRun, len(runs))}
	for i, run := range runs {
		answer.Runs[i] = FixRun{
			Fix: run.FixID, Title: run.Title, Record: run.Record, State: string(run.State), OfRun: run.OfRun, CanRollBack: run.CanRollBack,
			Unanswered: run.Unanswered, Stayed: redacted(run.Stayed),
			StartedAt: timeOf(run.Started), EndedAt: timeOf(run.Ended),
		}
	}
	return answer, nil
}

// admitFix is admit for a call of the fixes, which only a window that the host made may ask: in a server build the page
// of a browser is a window too.
func (s *Service) admitFix(ctx context.Context, encoded string, out request) (context.Context, error) {
	_, scope, err := s.config.Windows.AdmitCaller(ctx)
	if err == nil && !s.config.Windows.HostWindow(scope.Principal()) {
		return ctx, refusal(codeForbidden, "The call is not allowed.")
	}
	return s.admit(ctx, encoded, out)
}

func timeOf(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

// nameFixes puts on each finding the ids of the fixes of its check, and where a run of one that is under way stands.
// How a run ended is read from [Service.Fixes]: a finding that is open says nothing of it.
func (s *Service) nameFixes(ctx context.Context, loaded []checks.LoadedCheck, findings ...*Finding) {
	if len(findings) == 0 {
		return
	}
	type named struct{ plugin, check string }
	ids := make(map[named][]string)
	for i := range loaded {
		for _, declared := range loaded[i].Data.Fixes {
			key := named{loaded[i].Owner, loaded[i].Data.ID}
			ids[key] = append(ids[key], declared.ID)
		}
	}
	for _, f := range findings {
		// A check is its own plugin's, which on a lent type is not the connection's.
		if f.Fixes = ids[named{cmp.Or(f.By, f.Plugin), f.Check}]; f.Fixes == nil {
			continue
		}
		// One that may not be told of the runs is told of none.
		if state, err := s.config.Fixes.UnderWay(ctx, fix.Finding{Plugin: f.Plugin, Connection: f.Connection, ID: f.ID}); err == nil {
			f.FixState = string(state)
		}
	}
}

func offersAnswer(answer *fix.Answer) *OffersAnswer {
	out := &OffersAnswer{
		State: string(answer.State), Unproven: string(answer.Unproven), Fixes: make([]FixOffer, len(answer.Offers)),
	}
	for i := range answer.Offers {
		out.Fixes[i] = fixOffer(&answer.Offers[i])
	}
	return out
}

func fixOffer(offer *fix.Offer) FixOffer {
	return FixOffer{
		ID: offer.ID, Title: offer.Title, Kind: string(offer.Kind), Effect: string(offer.Effect),
		Rollback: string(offer.Rollback), RollbackReason: offer.RollbackReason, Offer: offer.Hash,
		Reason: string(offer.Reason), Detail: offer.Detail, VerifySeconds: int(offer.Verify / time.Second),
	}
}

// applyAnswer is what a window is told of an apply. One that was refused for what the finding offers now is answered
// with those offers.
func applyAnswer(applied fix.Applied, err error) (*ApplyAnswer, error) {
	switch {
	case applied.Fresh != nil:
		return &ApplyAnswer{Record: "", Fresh: offersAnswer(applied.Fresh)}, nil
	case err != nil:
		refused := fixError(err)
		// The run has a record, which says what became of it.
		refused.Instance = applied.Record
		return nil, refused
	}
	return &ApplyAnswer{Record: applied.Record, Fresh: nil}, nil
}

func redacted(paths []string) []string {
	if paths == nil {
		return nil
	}
	out := make([]string, len(paths))
	for i, path := range paths {
		out[i] = agentout.Redact(path)
	}
	return out
}

// blockedSentence names what blocked a fix. A rollback has no preview beside it that would show it. The blocker may be
// found by the dry run after the person's yes, so the sentence says only that nothing was written.
func blockedSentence(blockers []string) string {
	if said, safe := apperror.PublicText(strings.Join(blockers, " "), sdkaction.MaxPreviewTextBytes); safe {
		return "No write was sent. The preview found: " + said
	}
	return "The preview found blockers, so no write was sent."
}

// fixError is an error of a fix as a window is told it: its code, and a sentence of this service. What the hub and the
// plugin said is in the activity record.
func fixError(err error) *apperror.AppError {
	if actions.QuestionExpired(err) {
		return refusal(apperror.CodeDeclined, activity.QuestionExpired)
	}
	if errors.Is(err, fix.ErrNotLent) {
		return refusal("CONFLICT", "No write was sent. The other plugin may not suggest this change any more.")
	}
	if actions.FixUncompared(err) {
		return refusal("CONFLICT", "No write was sent. The preview could not be compared with the one you approved. Preview it again.")
	}
	if blockers, blocked := actions.FixBlocked(err); blocked {
		return refusal("CONFLICT", blockedSentence(blockers))
	}
	code := resourcev2.ErrorCode(err)
	// A no to a question of several is the broker's own error, whose code the SDK's list does not know.
	var classified *resourcev2.ResourceOperationError
	if errors.As(err, &classified) && classified.Code == apperror.CodeDeclined {
		code = apperror.CodeDeclined
	}
	var app *apperror.AppError
	if errors.As(err, &app) {
		code = app.Code
		// A refusal of a moment ago holds the question back, and says for how long.
		if code == apperror.CodeDeclined && app.RetryAfterSeconds > 0 {
			held := refusal(code, "Not asked: refused a moment ago.")
			held.RetryAfterSeconds = app.RetryAfterSeconds
			return held
		}
	}
	// A dry run that was answered as a run may have written: nothing here says that nothing was done.
	if lost := actions.ObservationLost(); code == lost.Code {
		return lost
	}
	sentence := "The fix could not be done."
	switch code {
	case codeForbidden, "PERMISSION_DENIED":
		sentence = "The fix was not allowed."
	case apperror.CodeDeclined:
		sentence = activity.QuestionDeclined
	case "TIMEOUT":
		sentence = "The provider did not answer in time."
	case codeNotFound:
		sentence = "The finding or the fix was not found."
	case codeInvalid:
		sentence = "The request is not valid."
	case codeLimit:
		sentence = "There are too many runs or requests. Try again."
	case "CONFLICT":
		sentence = "It is busy or changed. Read it again."
	case "UNSUPPORTED":
		sentence = "This host does not run the fix."
	}
	return refusal(code, sentence)
}
