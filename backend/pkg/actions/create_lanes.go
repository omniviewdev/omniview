package actions

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The lanes of a page's creates. The page shares the window's realm, so they are no boundary between pages: the loader binds the plugin, and the
// person is asked about every create in a window of the host's.
const (
	laneCreate = "create"
	// laneCreateWithdraw takes back a question. Cancelling the call of the create would lose its answer.
	laneCreateWithdraw = "create-withdraw"
	// laneRuns lists the runs of the page's plugin.
	laneRuns = "runs"
	// laneRunDo is what a person does with one of them.
	laneRunDo = "run-do"
)

// createError is the error of a create, whatever refused it. It never says that nothing was sent: only the file of the press can tell that, and an earlier
// call of the press can have been sent. What is known to have sent nothing is an answer, and no error.
func createError(err error) error {
	err = classifyRunError(err, false)
	var app *apperror.AppError
	if !errors.As(err, &app) || !app.NotDispatched {
		return err
	}
	unknown := *app
	unknown.NotDispatched = false
	return &unknown
}

// runCreate decodes a create. A page is answered with what became of it, also where nothing was sent; an error says that nothing is known
// ([createError]).
func (s *Service) runCreate(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	var in CreateRequest
	if err := decodeRunObject(ctx, createOperation, pluginID, laneCreate, encoded, runObject{
		{name: "press", destination: &in.Press, optional: false},
		{name: "call", destination: &in.Call, optional: true},
		{name: createRouteArgument, destination: &in.Route, optional: false},
		{name: "target", destination: &in.Target, optional: false},
		{name: createNameArgument, destination: &in.Name, optional: true},
		{name: "object", destination: &in.Object, optional: false},
		{name: "after", destination: &in.After, optional: true},
		{name: "known", destination: &in.Known, optional: true},
	}); err != nil {
		return RunResult{}, err
	}
	run := func() (RunResult, error) {
		answer, err := s.controller.RunCreate(withPageLane(ctx, laneRun, caller), pluginID, in)
		if err != nil {
			return RunResult{}, err
		}
		return createResult(&answer), nil
	}
	if in.Known {
		return run()
	}
	// A page served to a browser has no window of the host's to be asked in.
	if !s.windows.HostWindow(caller) {
		answer := createRefused("UNSUPPORTED", createNoWindow)
		return createResult(&answer), nil
	}
	release, err := s.pageRuns.enter(caller)
	if err != nil {
		in.Known = true // Of a press that was sent the page still hears.
		result, knownErr := run()
		if knownErr == nil && result.Create.Status == statusUnknownPress {
			*result.Create = createRefused("RESOURCE_LIMIT", createTooMany)
		}
		return result, knownErr
	}
	defer release()
	in.Sent = release
	return run()
}

func createResult(answer *CreateAnswer) RunResult {
	var result RunResult
	result.Create = answer
	return result
}

func runsResult(listed []PageRun) RunResult {
	var result RunResult
	result.Runs = listed
	return result
}

func (s *Service) runCreateWithdraw(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	var press, call string
	if err := decodeRunObject(ctx, createOperation, pluginID, laneCreateWithdraw, encoded, runObject{
		{name: "press", destination: &press, optional: false},
		{name: "call", destination: &call, optional: true},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	withdrawn, err := s.controller.WithdrawCreate(withPageLane(ctx, laneRun, caller), pluginID, press, call)
	if err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	return boolRunResult(withdrawn), nil
}

// listRuns takes one run, or a connection and a type.
func (s *Service) listRuns(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	var query PageRunsQuery
	var route resourcev2.AccessRoute
	err := decodeRunObject(ctx, "resource.Runs", pluginID, laneRuns, encoded, runObject{
		{name: "run", destination: &query.Run, optional: true},
		{name: createRouteArgument, destination: &route, optional: true},
		{name: "type", destination: &query.Type, optional: true},
	})
	query.Connection = route.Connection
	if err == nil && (query.Run == "") == (query.Connection == "" || query.Type == "") {
		err = invalidRun("Name one run, or a connection and a type.")
	}
	if err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	listed, err := s.controller.PageRuns(withPageLane(ctx, laneRead, caller), pluginID, query)
	return runsResult(listed), classifyRunError(err, true)
}

func (s *Service) doRun(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	var run, do string
	if err := decodeRunObject(ctx, "resource.Runs.Do", pluginID, laneRunDo, encoded, runObject{
		{name: "run", destination: &run, optional: false},
		{name: "do", destination: &do, optional: false},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	if do == doDismiss {
		err := s.controller.DismissRun(withPageLane(ctx, laneRun, caller), pluginID, run)
		return runsResult(nil), classifyRunError(err, true)
	}
	one, err := s.controller.DoRun(withPageLane(ctx, laneRun, caller), pluginID, run, do)
	if err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	return runsResult([]PageRun{one}), nil
}
